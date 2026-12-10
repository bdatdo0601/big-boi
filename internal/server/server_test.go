package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestServerAuthCRUDTailorAndPingCORS(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()
	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		ObsidianPostsDir: tmpDir + "/posts",
		MediaDir:         tmpDir + "/media",
		TypstRunner:      resume.NewCLITypstRunner("typst"),
		PublishConfig: publish.Config{
			OutDir:   tmpDir + "/out",
			CacheDir: tmpDir + "/cache",
		},
		StudioFS: fstest.MapFS{
			"index.html": &fstest.MapFile{Data: []byte("<html><body>Studio</body></html>")},
		},
	})

	// /healthz & /api/ping CORS.
	reqPing := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	reqPing.Header.Set("Origin", "https://datbdo.com")
	recPing := httptest.NewRecorder()
	h.ServeHTTP(recPing, reqPing)
	if recPing.Code != http.StatusOK || recPing.Header().Get("Access-Control-Allow-Private-Network") != "true" {
		t.Fatalf("unexpected ping response: code=%d headers=%+v", recPing.Code, recPing.Header())
	}

	// Studio SPA served on /.
	recRoot := httptest.NewRecorder()
	h.ServeHTTP(recRoot, httptest.NewRequest(http.MethodGet, "/", nil))
	if recRoot.Code != http.StatusOK || !strings.Contains(recRoot.Body.String(), "Studio") {
		t.Fatalf("expected Studio HTML on /, got %d %s", recRoot.Code, recRoot.Body.String())
	}

	// Create post via POST /api/posts.
	recPost := httptest.NewRecorder()
	h.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/api/posts", strings.NewReader(`{"title":"Go Cutover","kind":"article","bodyMdx":"Hello"}`)))
	if recPost.Code != http.StatusCreated {
		t.Fatalf("POST /api/posts failed: %d %s", recPost.Code, recPost.Body.String())
	}

	// Tailor 1-page US Letter resume + fetch PDF.
	recTailor := httptest.NewRecorder()
	h.ServeHTTP(recTailor, httptest.NewRequest(http.MethodPost, "/api/resumes/tailor", strings.NewReader(`{"company":"Vercel","roleTitle":"Systems","jdText":"Go TypeScript AWS"}`)))
	if recTailor.Code != http.StatusCreated {
		t.Fatalf("POST /api/resumes/tailor failed: %d %s", recTailor.Code, recTailor.Body.String())
	}
	var tailorOut struct {
		Version struct {
			ID        string `json:"id"`
			PageCount int    `json:"pageCount"`
		} `json:"version"`
	}
	if err := json.Unmarshal(recTailor.Body.Bytes(), &tailorOut); err != nil {
		t.Fatal(err)
	}
	if tailorOut.Version.PageCount != 1 {
		t.Fatalf("expected 1 page tailored PDF, got %d", tailorOut.Version.PageCount)
	}

	recPDF := httptest.NewRecorder()
	h.ServeHTTP(recPDF, httptest.NewRequest(http.MethodGet, "/api/resumes/"+tailorOut.Version.ID+"/pdf", nil))
	if recPDF.Code != http.StatusOK || !bytes.HasPrefix(recPDF.Body.Bytes(), []byte("%PDF-")) {
		t.Fatalf("GET resume PDF failed: code=%d len=%d", recPDF.Code, recPDF.Body.Len())
	}

	// Verify /api/publish builds static site.
	recPub := httptest.NewRecorder()
	h.ServeHTTP(recPub, httptest.NewRequest(http.MethodPost, "/api/publish", nil))
	if recPub.Code != http.StatusOK {
		t.Fatalf("POST /api/publish failed: %d %s", recPub.Code, recPub.Body.String())
	}
}
