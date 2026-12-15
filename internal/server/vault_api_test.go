package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/store"
	"github.com/bdatdo0601/big-boi/internal/vault"
)

func TestVaultConfigAndReloadEndpoints(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "note.md"), []byte("# Note\nHello Big Boi"), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	fleetDoc := json.RawMessage(`{}`)
	fleetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			mu.Lock()
			d := fleetDoc
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"config":` + string(d) + `}`))
		case http.MethodPut:
			var body struct {
				Config json.RawMessage `json:"config"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			fleetDoc = body.Config
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer fleetSrv.Close()

	cfgStore := vault.NewFleetConfigStore(fleetSrv.URL, "big-boi", "tok", filepath.Join(tmp, "fallback.json"))
	mgr, err := vault.NewManager(vault.ManagerOptions{
		Store:            cfgStore,
		DataDir:          filepath.Join(tmp, "data"),
		Debounce:         20 * time.Millisecond,
		FallbackInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mgr.Close() }()
	if err := mgr.Start(context.Background()); err != nil {
		t.Fatal(err)
	}

	h := NewHandler(Config{
		Auth:         auth.Config{DevBypassAuth: true},
		DataDir:      filepath.Join(tmp, "data"),
		MediaDir:     filepath.Join(tmp, "media"),
		VaultManager: mgr,
	})

	// 1. Non-loopback or forwarded /internal/config-reload is rejected with 403.
	nonLocalReq := httptest.NewRequest(http.MethodPost, "/internal/config-reload", nil)
	nonLocalReq.RemoteAddr = "10.213.0.9:55123"
	nonLocalRec := httptest.NewRecorder()
	h.ServeHTTP(nonLocalRec, nonLocalReq)
	if nonLocalRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback reload, got %d", nonLocalRec.Code)
	}

	fwdReq := httptest.NewRequest(http.MethodPost, "/internal/config-reload", nil)
	fwdReq.RemoteAddr = "127.0.0.1:55123"
	fwdReq.Header.Set("X-Forwarded-For", "10.0.0.5")
	fwdRec := httptest.NewRecorder()
	h.ServeHTTP(fwdRec, fwdReq)
	if fwdRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when X-Forwarded-For is set, got %d", fwdRec.Code)
	}

	// 2. PUT /api/config/vault enables vault and saves to FleetConfigStore.
	putBody, _ := json.Marshal(vault.VaultConfig{
		Enabled:        true,
		Path:           vaultDir,
		DraftsSubpath:  "Drafts",
		ArchiveSubpath: "Archive",
		MediaSubpath:   "Media",
		DocsSubpath:    "Docs",
		ReadOnly:       false,
		AutoWriteDirs:  []string{"Inbox", "Daily"},
	})
	putReq := httptest.NewRequest(http.MethodPut, "/api/config/vault", bytes.NewReader(putBody))
	putRec := httptest.NewRecorder()
	h.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT /api/config/vault, got %d: %s", putRec.Code, putRec.Body.String())
	}
	if !strings.Contains(putRec.Body.String(), `"source":"config"`) {
		t.Fatalf("expected config source in PUT response: %s", putRec.Body.String())
	}

	// 3. Simulate Fleet editing config out-of-band and notifying /internal/config-reload on loopback.
	mu.Lock()
	fleetDoc = json.RawMessage(`{"vault":{"enabled":true,"path":"` + filepath.ToSlash(vaultDir) + `","readOnly":true,"autoWriteDirs":[]}}`)
	mu.Unlock()

	reloadReq := httptest.NewRequest(http.MethodPost, "/internal/config-reload", nil)
	reloadReq.RemoteAddr = "127.0.0.1:55123"
	reloadRec := httptest.NewRecorder()
	h.ServeHTTP(reloadRec, reloadReq)
	if reloadRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on loopback reload, got %d: %s", reloadRec.Code, reloadRec.Body.String())
	}

	// 4. GET /api/vault/status reflects reloaded state and indexed file.
	stReq := httptest.NewRequest(http.MethodGet, "/api/vault/status", nil)
	stRec := httptest.NewRecorder()
	h.ServeHTTP(stRec, stReq)
	if stRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/vault/status, got %d", stRec.Code)
	}
	var st vault.Status
	if err := json.Unmarshal(stRec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Enabled || !st.Effective.ReadOnly || st.Index.FileCount < 1 {
		t.Fatalf("expected reloaded readOnly vault with >=1 indexed file, got %+v", st)
	}

	// 5. POST /api/vault/resync runs cleanly.
	resyncReq := httptest.NewRequest(http.MethodPost, "/api/vault/resync", nil)
	resyncRec := httptest.NewRecorder()
	h.ServeHTTP(resyncRec, resyncReq)
	if resyncRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on POST /api/vault/resync, got %d: %s", resyncRec.Code, resyncRec.Body.String())
	}
}

func TestVaultInboxTriageHTTPAPI(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "note.md"), []byte("---\nroute: note\ntitle: HTTP Triage Note\n---\nHello Inbox"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfgStore := vault.NewLocalConfigStore(filepath.Join(tmp, "plugin-config.json"))
	mgr, err := vault.NewManager(vault.ManagerOptions{
		Store:            cfgStore,
		DataDir:          filepath.Join(tmp, "data"),
		Debounce:         20 * time.Millisecond,
		FallbackInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	if err := mgr.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := mgr.UpdateVaultConfig(context.Background(), vault.VaultConfig{
		Enabled:       true,
		Path:          vaultDir,
		AutoWriteDirs: []string{"Inbox"},
		Inbox: vault.InboxTriageConfig{
			Enabled:     true,
			DefaultMode: "suggest",
		},
	}); err != nil {
		t.Fatal(err)
	}

	triageStore, err := vault.OpenTriageStore(filepath.Join(tmp, "data", "vault-triage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = triageStore.Close() })
	triager := vault.NewInboxTriager(vault.TriageOptions{
		Manager: mgr,
		Store:   triageStore,
	})

	h := NewHandler(Config{
		Auth:         auth.Config{DevBypassAuth: true},
		DataDir:      filepath.Join(tmp, "data"),
		MediaDir:     filepath.Join(tmp, "media"),
		VaultManager: mgr,
		InboxTriager: triager,
	})

	// 1. Scan inbox.
	scanRec := httptest.NewRecorder()
	h.ServeHTTP(scanRec, httptest.NewRequest(http.MethodPost, "/api/vault/inbox/scan", nil))
	if scanRec.Code != http.StatusOK {
		t.Fatalf("POST /api/vault/inbox/scan failed: %d %s", scanRec.Code, scanRec.Body.String())
	}

	// 2. List runs.
	listRec := httptest.NewRecorder()
	h.ServeHTTP(listRec, httptest.NewRequest(http.MethodGet, "/api/vault/inbox/triage", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/vault/inbox/triage failed: %d", listRec.Code)
	}
	var listResp struct {
		Runs    []vault.TriageRun `json:"runs"`
		Enabled bool              `json:"enabled"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if !listResp.Enabled || len(listResp.Runs) != 1 || listResp.Runs[0].Status != vault.TriageStatusPendingReview {
		t.Fatalf("unexpected triage list response: %+v", listResp)
	}
	runID := listResp.Runs[0].ID

	// 3. Apply -> Undo -> Dismiss -> Retry lifecycle, and confirm removed escalation/stream endpoints.
	applyRec := httptest.NewRecorder()
	h.ServeHTTP(applyRec, httptest.NewRequest(http.MethodPost, "/api/vault/inbox/triage/"+runID+"/apply", nil))
	if applyRec.Code != http.StatusOK {
		t.Fatalf("apply failed: %d %s", applyRec.Code, applyRec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Personal", "Notes", "HTTP Triage Note.md")); err != nil {
		t.Fatalf("expected target note created on apply: %v", err)
	}

	undoRec := httptest.NewRecorder()
	h.ServeHTTP(undoRec, httptest.NewRequest(http.MethodPost, "/api/vault/inbox/triage/"+runID+"/undo", nil))
	if undoRec.Code != http.StatusOK {
		t.Fatalf("undo failed: %d %s", undoRec.Code, undoRec.Body.String())
	}

	isUnregistered := func(rec *httptest.ResponseRecorder) bool {
		return rec.Code == http.StatusNotFound ||
			rec.Code == http.StatusMethodNotAllowed ||
			strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html")
	}

	escRec := httptest.NewRecorder()
	h.ServeHTTP(escRec, httptest.NewRequest(http.MethodPost, "/api/vault/inbox/triage/"+runID+"/escalate", strings.NewReader(`{"reason":"check manually"}`)))
	if !isUnregistered(escRec) {
		t.Fatalf("expected /escalate endpoint removed, got %d (%s)", escRec.Code, escRec.Header().Get("Content-Type"))
	}

	streamRec := httptest.NewRecorder()
	h.ServeHTTP(streamRec, httptest.NewRequest(http.MethodGet, "/internal/stream/vault-inbox", nil))
	if !isUnregistered(streamRec) {
		t.Fatalf("expected /internal/stream/vault-inbox removed, got %d (%s)", streamRec.Code, streamRec.Header().Get("Content-Type"))
	}

	disRec := httptest.NewRecorder()
	h.ServeHTTP(disRec, httptest.NewRequest(http.MethodPost, "/api/vault/inbox/triage/"+runID+"/dismiss", nil))
	if disRec.Code != http.StatusOK {
		t.Fatalf("dismiss failed: %d %s", disRec.Code, disRec.Body.String())
	}

	retryRec := httptest.NewRecorder()
	h.ServeHTTP(retryRec, httptest.NewRequest(http.MethodPost, "/api/vault/inbox/triage/"+runID+"/retry", nil))
	if retryRec.Code != http.StatusOK {
		t.Fatalf("retry failed: %d %s", retryRec.Code, retryRec.Body.String())
	}
}

func TestWikiFederationAndVaultSignalsRoutes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Inbox"), 0o755); err != nil {
		t.Fatal(err)
	}

	localStore := vault.NewLocalConfigStore(filepath.Join(tmp, "plugin-config.json"))
	mgr, err := vault.NewManager(vault.ManagerOptions{
		Store:   localStore,
		DataDir: filepath.Join(tmp, "data"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mgr.Close() }()

	if err := mgr.UpdateVaultConfig(context.Background(), vault.VaultConfig{
		Enabled:       true,
		Path:          vaultDir,
		AutoWriteDirs: []string{"Inbox", "Auto"},
		Signals: vault.VaultSignalsConfig{
			Enabled:            true,
			PromotionThreshold: 1,
		},
	}); err != nil {
		t.Fatal(err)
	}

	signalsStore, err := vault.OpenSignalsStore(filepath.Join(tmp, "data", "vault-signals.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signalsStore.Close() }()

	pipe := vault.NewSignalPipeline(vault.SignalPipelineOptions{
		Manager: mgr,
		Store:   signalsStore,
		Now:     func() time.Time { return time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC) },
	})

	localDB, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = localDB.Close() })

	h := NewHandler(Config{
		Repo:           store.NewRepository(localDB),
		Auth:           auth.Config{DevBypassAuth: true},
		DataDir:        filepath.Join(tmp, "data"),
		MediaDir:       filepath.Join(tmp, "media"),
		VaultManager:   mgr,
		SignalPipeline: pipe,
	})

	// 1. Wiki ingest writes into Inbox/ and search/index surface it.
	ingReq := httptest.NewRequest(http.MethodPost, "/internal/wiki/ingest", strings.NewReader(`{"title":"Alex Dinner Plan","content":"Meet Alex Chen at 7pm","source":"fleet"}`))
	ingReq.Header.Set("Content-Type", "application/json")
	ingReq.RemoteAddr = "127.0.0.1:4444"
	ingRec := httptest.NewRecorder()
	h.ServeHTTP(ingRec, ingReq)
	if ingRec.Code != http.StatusOK {
		t.Fatalf("POST /internal/wiki/ingest failed: %d %s", ingRec.Code, ingRec.Body.String())
	}

	searchReq := httptest.NewRequest(http.MethodPost, "/internal/wiki/search", strings.NewReader(`{"query":"Alex Chen","limit":5}`))
	searchReq.Header.Set("Content-Type", "application/json")
	searchReq.RemoteAddr = "127.0.0.1:4444"
	searchRec := httptest.NewRecorder()
	h.ServeHTTP(searchRec, searchReq)
	if searchRec.Code != http.StatusOK || !strings.Contains(searchRec.Body.String(), "Alex Dinner Plan.md") {
		t.Fatalf("POST /internal/wiki/search unexpected: %d %s", searchRec.Code, searchRec.Body.String())
	}

	idxReq := httptest.NewRequest(http.MethodGet, "/internal/wiki/index", nil)
	idxReq.RemoteAddr = "127.0.0.1:4444"
	idxRec := httptest.NewRecorder()
	h.ServeHTTP(idxRec, idxReq)
	if idxRec.Code != http.StatusOK || !strings.Contains(idxRec.Body.String(), `"wiki_id":"personal"`) {
		t.Fatalf("GET /internal/wiki/index unexpected: %d %s", idxRec.Code, idxRec.Body.String())
	}

	// 2. Fleet bus event -> signal buffer -> flush -> people -> undo.
	evtReq := httptest.NewRequest(http.MethodPost, "/internal/fleet-events", strings.NewReader(`{"type":"bigboi.imessage.message","source":"imessage","dedupe_key":"sig-http-1","summary":"Let us meet Friday","payload":{"sender":"+15550100333","sender_name":"Alex Chen","is_from_me":true}}`))
	evtReq.Header.Set("Content-Type", "application/json")
	evtReq.RemoteAddr = "127.0.0.1:4444"
	evtRec := httptest.NewRecorder()
	h.ServeHTTP(evtRec, evtReq)
	if evtRec.Code != http.StatusOK {
		t.Fatalf("POST /internal/fleet-events failed: %d %s", evtRec.Code, evtRec.Body.String())
	}

	flushRec := httptest.NewRecorder()
	h.ServeHTTP(flushRec, httptest.NewRequest(http.MethodPost, "/api/vault/signals/flush", nil))
	if flushRec.Code != http.StatusOK || !strings.Contains(flushRec.Body.String(), `"processed":1`) {
		t.Fatalf("POST /api/vault/signals/flush failed: %d %s", flushRec.Code, flushRec.Body.String())
	}

	peopleRec := httptest.NewRecorder()
	h.ServeHTTP(peopleRec, httptest.NewRequest(http.MethodGet, "/api/vault/people?q=Alex", nil))
	if peopleRec.Code != http.StatusOK || !strings.Contains(peopleRec.Body.String(), "Alex Chen") {
		t.Fatalf("GET /api/vault/people unexpected: %d %s", peopleRec.Code, peopleRec.Body.String())
	}
}
