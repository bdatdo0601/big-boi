package vault

import (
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
)

func TestPathJailAndSymlinkEscape(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	outsideDir := filepath.Join(tmp, "outside")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(vaultDir, "escape-link")); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{
		"",
		"/etc/passwd",
		"../outside/secret.txt",
		"Inbox/../../secret.txt",
		".obsidian/app.json",
		".git/config",
		"Inbox/.hidden.md",
		"escape-link/secret.txt",
		"escape-link/new.md",
		"foo\x00bar.md",
	} {
		if _, _, err := ResolveJailedPath(vaultDir, bad); err == nil {
			t.Fatalf("expected ResolveJailedPath(%q) to fail", bad)
		}
	}

	norm, err := WriteFile(vaultDir, "Inbox/daily.md", "# Daily\nhello")
	if err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if norm != "Inbox/daily.md" {
		t.Fatalf("unexpected norm: %q", norm)
	}
	norm, err = AppendFile(vaultDir, "Inbox/daily.md", "world")
	if err != nil {
		t.Fatalf("AppendFile failed: %v", err)
	}
	_, body, truncated, err := ReadFile(vaultDir, norm, 1024)
	if err != nil || truncated || body != "# Daily\nhello\nworld" {
		t.Fatalf("unexpected ReadFile result: body=%q truncated=%v err=%v", body, truncated, err)
	}
	entries, err := ListFiles(vaultDir, "", 100)
	if err != nil || len(entries) != 1 || entries[0].Path != "Inbox/daily.md" {
		t.Fatalf("unexpected ListFiles result: entries=%+v err=%v", entries, err)
	}
	if _, err := DeleteFile(vaultDir, "Inbox/daily.md"); err != nil {
		t.Fatalf("DeleteFile failed: %v", err)
	}
}

func TestIsAutoWritablePolicies(t *testing.T) {
	t.Parallel()
	if !IsAutoWritable("Inbox/note.md", NormalizeAutoWriteDirs(nil)) {
		t.Fatal("default autoWriteDirs should allow Inbox/note.md")
	}
	if IsAutoWritable("Projects/note.md", NormalizeAutoWriteDirs(nil)) {
		t.Fatal("default autoWriteDirs must protect Projects/note.md")
	}
	if IsAutoWritable("Inbox/note.md", []string{}) {
		t.Fatal("empty autoWriteDirs slice must require approval everywhere")
	}
	if !IsAutoWritable("Deep/Sub/file.md", []string{"*"}) {
		t.Fatal("wildcard * should allow any relative path")
	}
}

func TestIndexIncrementalSyncAndSearch(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, ".obsidian"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vaultDir, "Notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, ".obsidian", "app.json"), []byte(`{"ignored":"telemetry-secret"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Notes", "lighthouse.md"), []byte("# Lighthouse Homelab\n## Networking\nNebula overlay connects Mac mini nodes.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Notes", "obsolete.md"), []byte("# Obsolete\nRemove me soon.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := OpenIndex(filepath.Join(tmp, "vault-index.db"))
	if err != nil {
		t.Fatalf("OpenIndex failed: %v", err)
	}
	defer func() { _ = idx.Close() }()

	res, err := idx.Sync(context.Background(), vaultDir)
	if err != nil {
		t.Fatalf("Sync 1 failed: %v", err)
	}
	if res.Scanned != 2 || res.Updated != 2 {
		t.Fatalf("unexpected sync 1 result: %+v", res)
	}

	// Second sync with unchanged files should do 0 updates.
	res2, err := idx.Sync(context.Background(), vaultDir)
	if err != nil {
		t.Fatalf("Sync 2 failed: %v", err)
	}
	if res2.Updated != 0 || res2.Removed != 0 {
		t.Fatalf("expected 0 updates on unchanged sync, got %+v", res2)
	}

	// Hidden .obsidian files must not appear in search.
	hiddenHits, err := idx.Search(context.Background(), "telemetry-secret", 5)
	if err != nil || len(hiddenHits) != 0 {
		t.Fatalf("expected .obsidian file excluded from FTS, got hits=%+v err=%v", hiddenHits, err)
	}

	hits, err := idx.Search(context.Background(), "Nebula overlay", 5)
	if err != nil || len(hits) == 0 || hits[0].Path != "Notes/lighthouse.md" || hits[0].Heading != "Networking" {
		t.Fatalf("unexpected search hits: %+v err=%v", hits, err)
	}

	// Deleting a file removes it on next sync.
	if err := os.Remove(filepath.Join(vaultDir, "Notes", "obsolete.md")); err != nil {
		t.Fatal(err)
	}
	res3, err := idx.Sync(context.Background(), vaultDir)
	if err != nil || res3.Removed != 1 {
		t.Fatalf("expected 1 removal on sync 3, got %+v err=%v", res3, err)
	}
}

func TestConfigStoresValidationAndEnvFallback(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()

	// 1. LocalConfigStore round-trip including empty autoWriteDirs ([]).
	local := NewLocalConfigStore(filepath.Join(tmp, "plugin-config.json"))
	cfg := PluginConfig{
		Vault: VaultConfig{
			Enabled:        true,
			Path:           "~/PersonalVault",
			DraftsSubpath:  "BlogDrafts",
			ArchiveSubpath: "Published",
			MediaSubpath:   "Media",
			DocsSubpath:    "Docs",
			ReadOnly:       false,
			AutoWriteDirs:  []string{}, // explicit empty slice must survive round-trip
			ObsidianSync:   ObsidianSyncConfig{Enabled: true, OBBin: "/opt/homebrew/bin/ob"},
		},
	}
	if err := local.Save(context.Background(), cfg); err != nil {
		t.Fatalf("LocalConfigStore.Save failed: %v", err)
	}
	loaded, err := local.Load(context.Background())
	if err != nil {
		t.Fatalf("LocalConfigStore.Load failed: %v", err)
	}
	if loaded.Vault.AutoWriteDirs == nil || len(loaded.Vault.AutoWriteDirs) != 0 {
		t.Fatalf("expected non-nil empty autoWriteDirs slice, got %#v", loaded.Vault.AutoWriteDirs)
	}
	eff := ResolveEffective(loaded, func(string) string { return "" })
	if eff.Source != "config" || !eff.Enabled || !strings.HasSuffix(eff.DraftsDir, filepath.Join("PersonalVault", "BlogDrafts")) {
		t.Fatalf("unexpected effective config: %+v", eff)
	}

	// 2. Env fallback when plugin config is unset/disabled.
	envEff := ResolveEffective(PluginConfig{}, func(k string) string {
		if k == "BIGBOI_OBSIDIAN_VAULT_DIR" {
			return filepath.Join(tmp, "EnvVault")
		}
		return ""
	})
	if envEff.Source != "env" || !envEff.Enabled || envEff.DraftsDir != filepath.Join(tmp, "EnvVault", "Drafts") {
		t.Fatalf("unexpected env fallback effective config: %+v", envEff)
	}

	// 3. FleetConfigStore against mock Fleet API + FLEET_PLUGIN_CONFIG_PATH fallback.
	var mu sync.Mutex
	stored := json.RawMessage(`{}`)
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("X-Fleet-Admin-Token")
		switch r.Method {
		case http.MethodGet:
			mu.Lock()
			cur := stored
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"config":` + string(cur) + `}`))
		case http.MethodPut:
			var body struct {
				Config json.RawMessage `json:"config"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			stored = body.Config
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	fallbackPath := filepath.Join(tmp, "fleet-config-fallback.json")
	fleetStore := NewFleetConfigStore(srv.URL, "big-boi", "secret-tok", fallbackPath)
	if err := fleetStore.Save(context.Background(), cfg); err != nil {
		t.Fatalf("FleetConfigStore.Save failed: %v", err)
	}
	if gotAuth != "secret-tok" {
		t.Fatalf("expected X-Fleet-Admin-Token header, got %q", gotAuth)
	}
	gotCfg, err := fleetStore.Load(context.Background())
	if err != nil || gotCfg.Vault.DraftsSubpath != "BlogDrafts" {
		t.Fatalf("FleetConfigStore.Load failed: got=%+v err=%v", gotCfg, err)
	}

	// Simulate Fleet outage -> reads FLEET_PLUGIN_CONFIG_PATH fallback.
	if err := os.WriteFile(fallbackPath, []byte(`{"vault":{"enabled":true,"path":"/tmp/fallback-v"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	deadStore := NewFleetConfigStore("http://127.0.0.1:1", "big-boi", "secret-tok", fallbackPath)
	fbCfg, err := deadStore.Load(context.Background())
	if err != nil || !fbCfg.Vault.Enabled || fbCfg.Vault.Path != "/tmp/fallback-v" {
		t.Fatalf("expected FLEET_PLUGIN_CONFIG_PATH fallback, got %+v err=%v", fbCfg, err)
	}
}

func TestSyncSupervisorLifecycleWithMockScript(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, ".obsidian"), 0o755); err != nil {
		t.Fatal(err)
	}
	mockOB := filepath.Join(tmp, "mock-ob.sh")
	script := "#!/bin/sh\necho \"mock ob $@\"\ntrap 'exit 0' TERM\nwhile true; do sleep 1; done\n"
	if err := os.WriteFile(mockOB, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	sup := NewSyncSupervisor(nil)
	defer sup.Stop()
	sup.Configure(true, vaultDir, mockOB)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := sup.Status()
		if st.Running && st.HasDotObsidian && st.OBFound && len(st.RecentLogs) > 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	st := sup.Status()
	if !st.Running || st.LastError != "" {
		t.Fatalf("expected supervisor running cleanly, got %+v", st)
	}

	sup.Configure(false, vaultDir, mockOB)
	stAfter := sup.Status()
	if stAfter.Running || stAfter.Enabled {
		t.Fatalf("expected supervisor stopped after disable, got %+v", stAfter)
	}
}
