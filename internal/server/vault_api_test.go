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
