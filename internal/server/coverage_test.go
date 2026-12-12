package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/fleetassistant"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/store"
)

type failingPosterFetcher struct{}

func (failingPosterFetcher) FetchPoster(_ context.Context, _, _, _ string) (content.PosterResult, error) {
	return content.PosterResult{}, errors.New("poster upstream unavailable")
}

func (failingPosterFetcher) SearchPosters(_ context.Context, _, _ string, _ int) ([]content.PosterOption, error) {
	return nil, errors.New("search upstream unavailable")
}

func (failingPosterFetcher) ApplyPosterURL(_ context.Context, _, _, _ string) (content.PosterResult, error) {
	return content.PosterResult{}, errors.New("apply upstream unavailable")
}

func openSeededServerTestRepo(t *testing.T, seeded bool) (*store.Repository, func()) {
	t.Helper()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	repo := store.NewRepository(st)
	if seeded {
		if err := store.SeedLocalStoreIfEmpty(context.Background(), repo); err != nil {
			_ = st.Close()
			t.Fatal(err)
		}
	}
	return repo, func() { _ = st.Close() }
}

func TestServerPortfolioHealthSearchDocsAndSSE(t *testing.T) {
	repo, cleanup := openSeededServerTestRepo(t, true)
	defer cleanup()

	emitter := &spyFleetEmitter{}
	broker := NewSSEBroker()
	tmpDir := t.TempDir()
	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		MediaDir:     tmpDir + "/media",
		DataDir:      tmpDir + "/data",
		FleetEmitter: emitter,
		SSEBroker:    broker,
		PublishConfig: publish.Config{
			OutDir:   tmpDir + "/out",
			CacheDir: tmpDir + "/cache",
		},
	})

	// GET /healthz
	recHealth := httptest.NewRecorder()
	h.ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recHealth.Code != http.StatusOK || !strings.Contains(recHealth.Body.String(), `"ok":true`) {
		t.Fatalf("GET /healthz failed: %d %s", recHealth.Code, recHealth.Body.String())
	}

	// GET /api/portfolio
	recGetPort := httptest.NewRecorder()
	h.ServeHTTP(recGetPort, httptest.NewRequest(http.MethodGet, "/api/portfolio", nil))
	if recGetPort.Code != http.StatusOK || !strings.Contains(recGetPort.Body.String(), `"portfolio"`) {
		t.Fatalf("GET /api/portfolio failed: %d %s", recGetPort.Code, recGetPort.Body.String())
	}

	// PUT /api/portfolio invalid JSON -> 400
	recBadPort := httptest.NewRecorder()
	h.ServeHTTP(recBadPort, httptest.NewRequest(http.MethodPut, "/api/portfolio", strings.NewReader("{bad")))
	if recBadPort.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad portfolio JSON, got %d", recBadPort.Code)
	}

	// PUT /api/portfolio valid update
	var portResp struct {
		Portfolio model.MasterPortfolio `json:"portfolio"`
	}
	if err := json.Unmarshal(recGetPort.Body.Bytes(), &portResp); err != nil {
		t.Fatal(err)
	}
	portResp.Portfolio.Basic.Name = "Sample User"
	portResp.Portfolio.Basic.Email = "user@example.com"
	portJSON, _ := json.Marshal(portResp.Portfolio)

	subCh, unsub := broker.Subscribe()
	defer unsub()

	recPutPort := httptest.NewRecorder()
	h.ServeHTTP(recPutPort, httptest.NewRequest(http.MethodPut, "/api/portfolio", bytes.NewReader(portJSON)))
	if recPutPort.Code != http.StatusOK || !strings.Contains(recPutPort.Body.String(), `"contentHash"`) {
		t.Fatalf("PUT /api/portfolio failed: %d %s", recPutPort.Code, recPutPort.Body.String())
	}
	select {
	case ev := <-subCh:
		if ev.Type != "portfolio.updated" {
			t.Fatalf("expected portfolio.updated SSE event, got %q", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for portfolio.updated SSE event")
	}

	// GET /api/docs
	if _, err := repo.UpsertDoc(context.Background(), model.Doc{
		ID:        "doc-arch",
		Slug:      "arch-note",
		Title:     "Architecture Note",
		Body:      "See [[other-note]] for details.",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	recDocs := httptest.NewRecorder()
	h.ServeHTTP(recDocs, httptest.NewRequest(http.MethodGet, "/api/docs", nil))
	if recDocs.Code != http.StatusOK || !strings.Contains(recDocs.Body.String(), "arch-note") || !strings.Contains(recDocs.Body.String(), `"graph"`) {
		t.Fatalf("GET /api/docs failed: %d %s", recDocs.Code, recDocs.Body.String())
	}

	// GET /api/search empty vs matching
	recSearchEmpty := httptest.NewRecorder()
	h.ServeHTTP(recSearchEmpty, httptest.NewRequest(http.MethodGet, "/api/search", nil))
	if recSearchEmpty.Code != http.StatusOK || !strings.Contains(recSearchEmpty.Body.String(), `"hits":[]`) {
		t.Fatalf("GET /api/search empty failed: %d %s", recSearchEmpty.Code, recSearchEmpty.Body.String())
	}
	recSearchHit := httptest.NewRecorder()
	h.ServeHTTP(recSearchHit, httptest.NewRequest(http.MethodGet, "/api/search?q=Architecture", nil))
	if recSearchHit.Code != http.StatusOK || !strings.Contains(recSearchHit.Body.String(), "Architecture Note") {
		t.Fatalf("GET /api/search hit failed: %d %s", recSearchHit.Code, recSearchHit.Body.String())
	}

	// GET /api/sse streams initial ready event + live published event
	sseCtx, cancelSSE := context.WithCancel(context.Background())
	sseReq := httptest.NewRequest(http.MethodGet, "/api/sse", nil).WithContext(sseCtx)
	recSSE := httptest.NewRecorder()
	doneSSE := make(chan struct{})
	go func() {
		defer close(doneSSE)
		h.ServeHTTP(recSSE, sseReq)
	}()
	time.Sleep(30 * time.Millisecond)
	broker.Publish("post.updated", `{"id":"p-sse"}`)
	time.Sleep(30 * time.Millisecond)
	cancelSSE()
	<-doneSSE
	sseBody := recSSE.Body.String()
	if !strings.Contains(sseBody, "event: ready") || !strings.Contains(sseBody, "event: post.updated") {
		t.Fatalf("expected ready and post.updated in SSE stream, got %q", sseBody)
	}
}

func TestServerAuthMeLogoutLoginCallbackAndUnauthorized(t *testing.T) {
	repo, cleanup := openSeededServerTestRepo(t, false)
	defer cleanup()

	// Production-mode handler without DevBypassAuth
	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			AllowedEmails: []string{"user@example.com"},
		},
		TokenVerifier: stubTokenVerifier{
			user: auth.SessionUser{
				Sub:   "sub-1",
				Email: "user@example.com",
				Name:  "Sample User",
			},
		},
		StudioFS: fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html></html>")}},
	})

	// Unauthenticated GET /auth/me -> 401
	recMeUnauth := httptest.NewRecorder()
	h.ServeHTTP(recMeUnauth, httptest.NewRequest(http.MethodGet, "/auth/me", nil))
	if recMeUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 from /auth/me, got %d", recMeUnauth.Code)
	}

	// Unauthenticated GET /api/portfolio -> 401
	recPortUnauth := httptest.NewRecorder()
	h.ServeHTTP(recPortUnauth, httptest.NewRequest(http.MethodGet, "/api/portfolio", nil))
	if recPortUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 from /api/portfolio, got %d", recPortUnauth.Code)
	}

	// Authenticated GET /auth/me with signed session cookie
	cookieVal, err := auth.SignSessionCookie(auth.SessionUser{
		Sub:   "sub-1",
		Email: "user@example.com",
		Name:  "Sample User",
		Exp:   time.Now().Add(time.Hour).Unix(),
	}, "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	reqMeAuth := httptest.NewRequest(http.MethodGet, "/auth/me", nil)
	reqMeAuth.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookieVal})
	recMeAuth := httptest.NewRecorder()
	h.ServeHTTP(recMeAuth, reqMeAuth)
	if recMeAuth.Code != http.StatusOK || !strings.Contains(recMeAuth.Body.String(), "user@example.com") {
		t.Fatalf("expected 200 from authenticated /auth/me, got %d %s", recMeAuth.Code, recMeAuth.Body.String())
	}

	// POST /auth/logout clears session cookie
	recLogout := httptest.NewRecorder()
	h.ServeHTTP(recLogout, httptest.NewRequest(http.MethodPost, "/auth/logout", nil))
	if recLogout.Code != http.StatusOK {
		t.Fatalf("POST /auth/logout failed: %d", recLogout.Code)
	}
	var foundCleared bool
	for _, c := range recLogout.Result().Cookies() {
		if c.Name == auth.SessionCookieName && c.MaxAge < 0 {
			foundCleared = true
		}
	}
	if !foundCleared {
		t.Fatalf("expected cleared session cookie on logout")
	}

	// GET /auth/login issues PKCE cookie and redirects to OIDC authorize endpoint
	recLogin := httptest.NewRecorder()
	h.ServeHTTP(recLogin, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	if recLogin.Code != http.StatusFound {
		t.Fatalf("expected 302 for OIDC login, got %d (%s)", recLogin.Code, recLogin.Body.String())
	}

	// GET /auth/callback error cases: missing params & invalid state
	recCbMissing := httptest.NewRecorder()
	h.ServeHTTP(recCbMissing, httptest.NewRequest(http.MethodGet, "/auth/callback", nil))
	if recCbMissing.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing callback params, got %d", recCbMissing.Code)
	}

	reqCbBadState := httptest.NewRequest(http.MethodGet, "/auth/callback?code=abc&state=wrong", nil)
	reqCbBadState.AddCookie(&http.Cookie{Name: auth.PKCECookieName, Value: url.QueryEscape(`{"state":"expected","verifier":"v"}`)})
	recCbBadState := httptest.NewRecorder()
	h.ServeHTTP(recCbBadState, reqCbBadState)
	if recCbBadState.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid OIDC state, got %d", recCbBadState.Code)
	}

	// Dev mode allows http://localhost:5173 origin via isLocalDevOrigin
	hDev := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{SessionSecret: "test-secret", DevBypassAuth: true},
	})
	reqDevOrigin := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	reqDevOrigin.Host = "bigboi.example.com"
	reqDevOrigin.Header.Set("Origin", "http://localhost:5173")
	recDevOrigin := httptest.NewRecorder()
	hDev.ServeHTTP(recDevOrigin, reqDevOrigin)
	if recDevOrigin.Code != http.StatusOK {
		t.Fatalf("expected dev localhost origin to be allowed, got %d %s", recDevOrigin.Code, recDevOrigin.Body.String())
	}
}

func TestServerAssistantPublishAndVaultErrorPaths(t *testing.T) {
	repo, cleanup := openSeededServerTestRepo(t, true)
	defer cleanup()

	// Upstream returning 500 for all Fleet Assistant endpoints
	badFleet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "upstream error", http.StatusInternalServerError)
	}))
	defer badFleet.Close()

	fa := fleetassistant.NewClient(badFleet.URL, "tok")
	tmpDir := t.TempDir()
	var onPublishCalls atomic.Int32

	h := NewHandler(Config{
		Repo:           repo,
		Auth:           auth.Config{SessionSecret: "s", DevBypassAuth: true},
		FleetAssistant: fa,
		PublishConfig: publish.Config{
			OutDir:   tmpDir + "/out",
			CacheDir: tmpDir + "/cache",
		},
		OnPublish: func(_ context.Context) {
			onPublishCalls.Add(1)
		},
	})

	// Assistant 503 when nil tested elsewhere; here test 400s and 502s.
	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodGet, "/api/assistant/channels", "", http.StatusBadGateway},
		{http.MethodGet, "/api/assistant/messages?limit=10", "", http.StatusBadGateway},
		{http.MethodPost, "/api/assistant/messages", "{bad", http.StatusBadRequest},
		{http.MethodPost, "/api/assistant/messages", `{"content":"   "}`, http.StatusBadRequest},
		{http.MethodPost, "/api/assistant/messages", `{"channel":"other","content":"hello"}`, http.StatusBadGateway},
		{http.MethodPost, "/api/assistant/channels/general/cancel", `{"topic_id":"t1"}`, http.StatusBadGateway},
		{http.MethodGet, "/api/assistant/stream", "", http.StatusBadGateway},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != tc.want {
			t.Fatalf("%s %s: expected %d, got %d (%s)", tc.method, tc.path, tc.want, rec.Code, rec.Body.String())
		}
	}

	// Publish status without AutoPublisher -> enabled=false
	recStatus := httptest.NewRecorder()
	h.ServeHTTP(recStatus, httptest.NewRequest(http.MethodGet, "/api/publish/status", nil))
	if recStatus.Code != http.StatusOK || !strings.Contains(recStatus.Body.String(), `"enabled":false`) {
		t.Fatalf("GET /api/publish/status failed: %d %s", recStatus.Code, recStatus.Body.String())
	}

	// POST /api/publish without AutoPublisher runs PublishSite and OnPublish
	recPub := httptest.NewRecorder()
	h.ServeHTTP(recPub, httptest.NewRequest(http.MethodPost, "/api/publish", nil))
	if recPub.Code != http.StatusOK || onPublishCalls.Load() != 1 {
		t.Fatalf("POST /api/publish failed: %d calls=%d body=%s", recPub.Code, onPublishCalls.Load(), recPub.Body.String())
	}

	// Vault endpoints return 503 when VaultManager is nil; /internal/config-reload returns configured:false
	for _, tc := range []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodGet, "/api/config/vault", http.StatusServiceUnavailable},
		{http.MethodPut, "/api/config/vault", http.StatusServiceUnavailable},
		{http.MethodGet, "/api/vault/status", http.StatusServiceUnavailable},
		{http.MethodPost, "/api/vault/resync", http.StatusServiceUnavailable},
		{http.MethodPost, "/api/vault/sync/restart", http.StatusServiceUnavailable},
		{http.MethodPost, "/internal/config-reload", http.StatusForbidden},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.want {
			t.Fatalf("%s %s: expected %d, got %d (%s)", tc.method, tc.path, tc.want, rec.Code, rec.Body.String())
		}
	}
	reqReloadLocal := httptest.NewRequest(http.MethodPost, "/internal/config-reload", nil)
	reqReloadLocal.RemoteAddr = "127.0.0.1:12345"
	recReloadLocal := httptest.NewRecorder()
	h.ServeHTTP(recReloadLocal, reqReloadLocal)
	if recReloadLocal.Code != http.StatusOK {
		t.Fatalf("loopback POST /internal/config-reload expected 200, got %d (%s)", recReloadLocal.Code, recReloadLocal.Body.String())
	}
}

func TestServerReferencesResumesMediaPostsArtifactsAndInterestErrors(t *testing.T) {
	repo, cleanup := openSeededServerTestRepo(t, false)
	defer cleanup()

	tmpDir := t.TempDir()
	h := NewHandler(Config{
		Repo:          repo,
		Auth:          auth.Config{SessionSecret: "s", DevBypassAuth: true},
		MediaDir:      tmpDir + "/media",
		DataDir:       tmpDir + "/data",
		PosterFetcher: failingPosterFetcher{},
		TypstRunner:   resume.NewCLITypstRunner("typst"),
	})

	// References: invalid JSON, invalid URL, not-found PATCH/DELETE/enrich, and valid CRUD
	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodGet, "/api/references", "", http.StatusOK},
		{http.MethodPost, "/api/references", "{bad", http.StatusBadRequest},
		{http.MethodPatch, "/api/references/missing", `{"title":"x"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/references/missing", "", http.StatusNotFound},
		{http.MethodPost, "/api/references/missing/enrich", "", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != tc.want {
			t.Fatalf("%s %s: expected %d, got %d (%s)", tc.method, tc.path, tc.want, rec.Code, rec.Body.String())
		}
	}

	// Create note reference, PATCH to public, DELETE
	recCreateRef := httptest.NewRecorder()
	h.ServeHTTP(recCreateRef, httptest.NewRequest(http.MethodPost, "/api/references", strings.NewReader(`{"title":"Sample Ref","note":"Notes here","tags":["go"],"visibility":"private"}`)))
	if recCreateRef.Code != http.StatusCreated {
		t.Fatalf("POST /api/references failed: %d %s", recCreateRef.Code, recCreateRef.Body.String())
	}
	var refOut struct {
		Reference model.StudioReference `json:"reference"`
	}
	if err := json.Unmarshal(recCreateRef.Body.Bytes(), &refOut); err != nil {
		t.Fatal(err)
	}
	recPatchRef := httptest.NewRecorder()
	h.ServeHTTP(recPatchRef, httptest.NewRequest(http.MethodPatch, "/api/references/"+refOut.Reference.ID, strings.NewReader(`{"title":"Updated Ref","note":"Updated","tags":["go","test"],"readState":"reading","visibility":"public"}`)))
	if recPatchRef.Code != http.StatusOK {
		t.Fatalf("PATCH /api/references failed: %d %s", recPatchRef.Code, recPatchRef.Body.String())
	}
	recEnrichAll := httptest.NewRecorder()
	h.ServeHTTP(recEnrichAll, httptest.NewRequest(http.MethodPost, "/api/references/enrich-untagged", nil))
	if recEnrichAll.Code != http.StatusOK {
		t.Fatalf("POST /api/references/enrich-untagged failed: %d %s", recEnrichAll.Code, recEnrichAll.Body.String())
	}
	recDelRef := httptest.NewRecorder()
	h.ServeHTTP(recDelRef, httptest.NewRequest(http.MethodDelete, "/api/references/"+refOut.Reference.ID, nil))
	if recDelRef.Code != http.StatusOK {
		t.Fatalf("DELETE /api/references failed: %d %s", recDelRef.Code, recDelRef.Body.String())
	}

	// Resumes: uninitialized portfolio errors & explicit document compile/html/svg/delete
	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodPost, "/api/resumes", "{bad", http.StatusBadRequest},
		{http.MethodPost, "/api/resumes", `{"name":"No Portfolio"}`, http.StatusBadRequest},
		{http.MethodPost, "/api/resumes/compile", "{bad", http.StatusBadRequest},
		{http.MethodPost, "/api/resumes/tailor", "{bad", http.StatusBadRequest},
		{http.MethodPost, "/api/resumes/tailor", `{}`, http.StatusBadRequest},
		{http.MethodPut, "/api/resumes/missing", `{"name":"x"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/resumes/missing", "", http.StatusNotFound},
		{http.MethodGet, "/api/resumes/missing/svg", "", http.StatusNotFound},
		{http.MethodGet, "/api/resumes/missing/html", "", http.StatusNotFound},
		{http.MethodGet, "/api/resumes/missing/pdf", "", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != tc.want {
			t.Fatalf("%s %s: expected %d, got %d (%s)", tc.method, tc.path, tc.want, rec.Code, rec.Body.String())
		}
	}

	// Create resume with explicit Document and fetch HTML, SVG, then DELETE
	docPayload := `{"name":"Direct Doc","document":{"schemaVersion":"1","header":{"name":"Sample User","email":"user@example.com"},"layout":{"density":"balanced","fitMode":"auto_density"},"sections":[]}}`
	recCreateRes := httptest.NewRecorder()
	h.ServeHTTP(recCreateRes, httptest.NewRequest(http.MethodPost, "/api/resumes", strings.NewReader(docPayload)))
	if recCreateRes.Code != http.StatusCreated {
		t.Fatalf("POST /api/resumes with doc failed: %d %s", recCreateRes.Code, recCreateRes.Body.String())
	}
	var resOut struct {
		Version struct {
			ID string `json:"id"`
		} `json:"version"`
	}
	if err := json.Unmarshal(recCreateRes.Body.Bytes(), &resOut); err != nil {
		t.Fatal(err)
	}
	recHTML := httptest.NewRecorder()
	h.ServeHTTP(recHTML, httptest.NewRequest(http.MethodGet, "/api/resumes/"+resOut.Version.ID+"/html", nil))
	if recHTML.Code != http.StatusOK || !strings.Contains(recHTML.Body.String(), "Sample User") {
		t.Fatalf("GET /api/resumes/{id}/html failed: %d %s", recHTML.Code, recHTML.Body.String())
	}
	recDelRes := httptest.NewRecorder()
	h.ServeHTTP(recDelRes, httptest.NewRequest(http.MethodDelete, "/api/resumes/"+resOut.Version.ID, nil))
	if recDelRes.Code != http.StatusOK {
		t.Fatalf("DELETE /api/resumes failed: %d %s", recDelRes.Code, recDelRes.Body.String())
	}

	// Media: empty list, 404/400/502 error paths, and valid PATCH with seeded review
	recMediaEmpty := httptest.NewRecorder()
	h.ServeHTTP(recMediaEmpty, httptest.NewRequest(http.MethodGet, "/api/media", nil))
	if recMediaEmpty.Code != http.StatusOK || !strings.Contains(recMediaEmpty.Body.String(), `"media":[]`) {
		t.Fatalf("GET /api/media empty failed: %d %s", recMediaEmpty.Code, recMediaEmpty.Body.String())
	}
	if _, err := repo.UpsertMediaReview(context.Background(), model.MediaReview{
		ID:        "med-1",
		Slug:      "sample-film",
		Title:     "Sample Film",
		MediaType: "movie",
		Status:    "queued",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodPatch, "/api/media/missing", `{"title":"x"}`, http.StatusNotFound},
		{http.MethodPatch, "/api/media/med-1", "{bad", http.StatusBadRequest},
		{http.MethodPost, "/api/media/missing/refresh-poster", "", http.StatusNotFound},
		{http.MethodPost, "/api/media/med-1/refresh-poster", "", http.StatusBadGateway},
		{http.MethodGet, "/api/media/poster-search", "", http.StatusBadRequest},
		{http.MethodGet, "/api/media/poster-search?q=dune&limit=99", "", http.StatusBadGateway},
		{http.MethodPost, "/api/media/missing/poster", `{"imageUrl":"https://example.com/p.jpg"}`, http.StatusNotFound},
		{http.MethodPost, "/api/media/med-1/poster", "{bad", http.StatusBadRequest},
		{http.MethodPost, "/api/media/med-1/poster", `{"imageUrl":"ftp://bad"}`, http.StatusBadRequest},
		{http.MethodPost, "/api/media/med-1/poster", `{"imageUrl":"https://example.com/p.jpg"}`, http.StatusBadGateway},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != tc.want {
			t.Fatalf("%s %s: expected %d, got %d (%s)", tc.method, tc.path, tc.want, rec.Code, rec.Body.String())
		}
	}
	recPatchMed := httptest.NewRecorder()
	h.ServeHTTP(recPatchMed, httptest.NewRequest(http.MethodPatch, "/api/media/med-1", strings.NewReader(`{"rating":"4.5/5","consumed":true,"priority":1,"genres":["sci-fi"],"tags":["favorite"],"posterUrl":"https://example.com/poster.jpg"}`)))
	if recPatchMed.Code != http.StatusOK || !strings.Contains(recPatchMed.Body.String(), `"status":"consumed"`) {
		t.Fatalf("PATCH /api/media failed: %d %s", recPatchMed.Code, recPatchMed.Body.String())
	}

	// Posts: GET list, POST missing title, PATCH 404/400, DELETE 404
	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodGet, "/api/posts", "", http.StatusOK},
		{http.MethodPost, "/api/posts", `{"title":"  "}`, http.StatusBadRequest},
		{http.MethodPatch, "/api/posts/missing", `{"title":"x"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/posts/missing", "", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != tc.want {
			t.Fatalf("%s %s: expected %d, got %d (%s)", tc.method, tc.path, tc.want, rec.Code, rec.Body.String())
		}
	}

	// Artifacts: list, bad multipart, empty file, SVG upload + sandbox file serve, PATCH errors, DELETE 404
	recArts := httptest.NewRecorder()
	h.ServeHTTP(recArts, httptest.NewRequest(http.MethodGet, "/api/artifacts", nil))
	if recArts.Code != http.StatusOK {
		t.Fatalf("GET /api/artifacts failed: %d", recArts.Code)
	}
	recBadMultipart := httptest.NewRecorder()
	h.ServeHTTP(recBadMultipart, httptest.NewRequest(http.MethodPost, "/api/artifacts", strings.NewReader("not-multipart")))
	if recBadMultipart.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad multipart, got %d", recBadMultipart.Code)
	}

	// Upload valid SVG artifact
	var svgBuf bytes.Buffer
	mw := multipart.NewWriter(&svgBuf)
	fw, err := mw.CreateFormFile("file", "diagram.svg")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`))
	_ = mw.WriteField("kind", "diagram")
	_ = mw.WriteField("visibility", "private")
	_ = mw.Close()

	reqSVG := httptest.NewRequest(http.MethodPost, "/api/artifacts", &svgBuf)
	reqSVG.Header.Set("Content-Type", mw.FormDataContentType())
	recSVG := httptest.NewRecorder()
	h.ServeHTTP(recSVG, reqSVG)
	if recSVG.Code != http.StatusCreated {
		t.Fatalf("POST /api/artifacts SVG failed: %d %s", recSVG.Code, recSVG.Body.String())
	}
	var artOut struct {
		Artifact model.Artifact `json:"artifact"`
	}
	if err := json.Unmarshal(recSVG.Body.Bytes(), &artOut); err != nil {
		t.Fatal(err)
	}
	recSVGFile := httptest.NewRecorder()
	h.ServeHTTP(recSVGFile, httptest.NewRequest(http.MethodGet, "/api/artifacts/"+artOut.Artifact.ID+"/file", nil))
	if recSVGFile.Code != http.StatusOK || recSVGFile.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("expected sandboxed SVG serve, got code=%d csp=%q", recSVGFile.Code, recSVGFile.Header().Get("Content-Security-Policy"))
	}
	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodGet, "/api/artifacts/missing/file", "", http.StatusNotFound},
		{http.MethodPatch, "/api/artifacts/missing", `{"title":"x"}`, http.StatusNotFound},
		{http.MethodPatch, "/api/artifacts/" + artOut.Artifact.ID, "{bad", http.StatusBadRequest},
		{http.MethodPatch, "/api/artifacts/" + artOut.Artifact.ID, `{"title":"   "}`, http.StatusBadRequest},
		{http.MethodPatch, "/api/artifacts/" + artOut.Artifact.ID, `{"visibility":"invalid"}`, http.StatusBadRequest},
		{http.MethodDelete, "/api/artifacts/missing", "", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != tc.want {
			t.Fatalf("%s %s: expected %d, got %d (%s)", tc.method, tc.path, tc.want, rec.Code, rec.Body.String())
		}
	}

	// Interest error paths
	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodPut, "/api/interest/config", "{bad", http.StatusBadRequest},
		{http.MethodPost, "/api/interest/sources", "{bad", http.StatusBadRequest},
		{http.MethodPatch, "/api/interest/sources/missing", `{"name":"x"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/interest/sources/missing", "", http.StatusInternalServerError},
		{http.MethodPost, "/api/interest/refresh", "", http.StatusOK},
		{http.MethodPatch, "/api/interest/items/missing", `{"read":true}`, http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != tc.want {
			t.Fatalf("%s %s: expected %d, got %d (%s)", tc.method, tc.path, tc.want, rec.Code, rec.Body.String())
		}
	}
}
