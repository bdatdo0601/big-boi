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

func TestSiteSettingsValidationAndNonDestructiveUpdates(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	local := NewLocalConfigStore(filepath.Join(tmp, "plugin-config.json"))
	mgr, err := NewManager(ManagerOptions{
		Store:   local,
		DataDir: tmp,
	})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	if err := mgr.UpdateVaultConfig(context.Background(), VaultConfig{
		Enabled:       false,
		DraftsSubpath: "MyDrafts",
		AutoWriteDirs: []string{"Notes"},
	}); err != nil {
		t.Fatalf("UpdateVaultConfig failed: %v", err)
	}

	if err := mgr.UpdateSiteConfig(context.Background(), SiteSettings{
		OwnerName:              "Alice Example",
		SiteTitle:              "Alice Garden",
		SiteDescription:        "Notes from Alice",
		PublicOrigin:           "https://Alice.Example.COM/",
		EnableSubdomainRouting: true,
		ChangelogRepo:          "alice/garden",
		StudioURL:              "https://bigboi.fleet.alice.dev/",
		FleetURL:               "https://fleet.alice.dev/",
		AllowedOrigins:         []string{"https://Preview.Alice.Example.com/", "https://preview.alice.example.com"},
	}); err != nil {
		t.Fatalf("UpdateSiteConfig failed: %v", err)
	}

	// Vault config must survive Site update intact.
	got := mgr.PluginConfig()
	if got.Vault.DraftsSubpath != "MyDrafts" || len(got.Vault.AutoWriteDirs) != 1 || got.Vault.AutoWriteDirs[0] != "Notes" {
		t.Fatalf("expected Vault config preserved after UpdateSiteConfig, got %+v", got.Vault)
	}
	if got.Site.PublicOrigin != "https://alice.example.com" || got.Site.StudioURL != "https://bigboi.fleet.alice.dev" {
		t.Fatalf("expected normalized origins, got %+v", got.Site)
	}
	if len(got.Site.AllowedOrigins) != 1 || got.Site.AllowedOrigins[0] != "https://preview.alice.example.com" {
		t.Fatalf("expected deduplicated lowercase allowedOrigins, got %+v", got.Site.AllowedOrigins)
	}

	// Site config must survive subsequent Vault update intact.
	if err := mgr.UpdateVaultConfig(context.Background(), VaultConfig{
		Enabled:       false,
		DraftsSubpath: "DraftsV2",
		AutoWriteDirs: []string{"Inbox"},
	}); err != nil {
		t.Fatalf("second UpdateVaultConfig failed: %v", err)
	}
	got2 := mgr.PluginConfig()
	if got2.Site.OwnerName != "Alice Example" || !got2.Site.EnableSubdomainRouting {
		t.Fatalf("expected Site config preserved after UpdateVaultConfig, got %+v", got2.Site)
	}

	// Reject invalid origins and invalid changelogRepo.
	for _, bad := range []SiteSettings{
		{PublicOrigin: "ftp://example.com"},
		{PublicOrigin: "https://example.com/subpath"},
		{AllowedOrigins: []string{"https://example.com?q=1"}},
		{ChangelogRepo: "not-a-slug"},
	} {
		if err := mgr.UpdateSiteConfig(context.Background(), bad); err == nil {
			t.Fatalf("expected validation error for %+v", bad)
		}
	}
}

func TestMoveArchiveRestoreAndInboxConfigValidation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Inbox"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := WriteFile(vaultDir, "Inbox/sample.md", "# Sample\nhello"); err != nil {
		t.Fatal(err)
	}
	src, dst, err := MoveFile(vaultDir, "Inbox/sample.md", "Personal/Notes/sample.md", false)
	if err != nil || src != "Inbox/sample.md" || dst != "Personal/Notes/sample.md" {
		t.Fatalf("MoveFile failed: src=%q dst=%q err=%v", src, dst, err)
	}
	if _, _, _, err := ReadFile(vaultDir, "Inbox/sample.md", 1024); err == nil {
		t.Fatal("expected source file removed after MoveFile")
	}
	if _, _, _, err := ReadFile(vaultDir, "Personal/Notes/sample.md", 1024); err != nil {
		t.Fatalf("expected destination file readable after MoveFile: %v", err)
	}

	archRel, err := ArchiveInboxFile(vaultDir, "Personal/Notes/sample.md", "run-123", time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("ArchiveInboxFile failed: %v", err)
	}
	if !strings.HasPrefix(archRel, ".bigboi-inbox-archive/2026-12/run-123-sample.md") {
		t.Fatalf("unexpected archive path: %q", archRel)
	}
	if _, err := RestoreArchivedFile(vaultDir, archRel, "Inbox/sample.md"); err != nil {
		t.Fatalf("RestoreArchivedFile failed: %v", err)
	}
	if _, body, _, err := ReadFile(vaultDir, "Inbox/sample.md", 1024); err != nil || body != "# Sample\nhello" {
		t.Fatalf("restored body mismatch: body=%q err=%v", body, err)
	}

	// Inbox config validation + preserving explicit false on a route.
	falseVal := false
	cfg := PluginConfig{
		Vault: VaultConfig{
			Enabled:       true,
			Path:          vaultDir,
			DraftsSubpath: "Blog Post",
			MediaSubpath:  "Hall of Media",
			AutoWriteDirs: []string{"Inbox"},
			Inbox: InboxTriageConfig{
				Enabled:            true,
				DefaultMode:        "auto",
				DebounceSeconds:    15,
				AudioGraceSeconds:  40,
				CustomInstructions: "Prefer concise bullet points.",
				Routes: InboxRoutesConfig{
					Grocery: InboxRouteConfig{
						Enabled:    &falseVal,
						Mode:       "suggest",
						Target:     "Lists/Groceries.md",
						PromptHint: "Group produce together.",
					},
					Note: InboxRouteConfig{
						Mode: "assistant",
					},
				},
				CustomRoutes: []InboxCustomRouteConfig{
					{
						Name:        "Travel",
						Target:      "Guide/Travel",
						Description: "Trip notes and itineraries",
					},
				},
			},
		},
	}
	if err := ValidatePluginConfig(cfg); err != nil {
		t.Fatalf("ValidatePluginConfig failed with inbox config: %v", err)
	}
	eff := ResolveEffective(cfg, func(string) string { return "" })
	if eff.InboxDir != filepath.Join(vaultDir, "Inbox") {
		t.Fatalf("unexpected InboxDir: %q", eff.InboxDir)
	}
	if eff.Inbox.Routes.Grocery.IsEnabled() {
		t.Fatal("expected explicit grocery.enabled=false to be preserved")
	}
	if eff.Inbox.Routes.Note.Mode != "" {
		t.Fatalf("expected legacy assistant mode to normalize to empty inherit, got %q", eff.Inbox.Routes.Note.Mode)
	}
	if len(eff.Inbox.CustomRoutes) != 1 || eff.Inbox.CustomRoutes[0].ID != "travel" || eff.Inbox.CustomRoutes[0].Target != "Guide/Travel" {
		t.Fatalf("unexpected normalized customRoutes: %+v", eff.Inbox.CustomRoutes)
	}
	if !eff.Inbox.Routes.Media.IsEnabled() || eff.Inbox.Routes.Media.Target != "Hall of Media/items" {
		t.Fatalf("unexpected default media route: %+v", eff.Inbox.Routes.Media)
	}
	if eff.Inbox.Routes.BlogDraft.Target != "Blog Post" {
		t.Fatalf("expected blogDraft target to inherit draftsSubpath, got %+v", eff.Inbox.Routes.BlogDraft)
	}

	// Path traversal in custom route target must fail validation.
	badCfg := cfg
	badCfg.Vault.Inbox.CustomRoutes = []InboxCustomRouteConfig{{Name: "Bad", Target: "../escape"}}
	if err := ValidatePluginConfig(badCfg); err == nil {
		t.Fatal("expected ValidatePluginConfig to reject traversal in custom route target")
	}

	// Legacy persisted config fields (assistantChannel, reviewThreshold, mode: assistant) unmarshal and migrate cleanly.
	legacyJSON := `{"vault":{"enabled":true,"path":"` + filepath.ToSlash(vaultDir) + `","inbox":{"enabled":true,"assistantChannel":"inbox","reviewThreshold":0.45,"routes":{"note":{"mode":"assistant"}}}}}`
	var legacyCfg PluginConfig
	if err := json.Unmarshal([]byte(legacyJSON), &legacyCfg); err != nil {
		t.Fatalf("unmarshal legacy config: %v", err)
	}
	if err := ValidatePluginConfig(legacyCfg); err != nil {
		t.Fatalf("ValidatePluginConfig failed on legacy config: %v", err)
	}
	if norm := NormalizeInboxTriageConfig(legacyCfg.Vault.Inbox, "", ""); norm.Routes.Note.Mode != "" {
		t.Fatalf("expected legacy assistant mode to normalize cleanly, got %q", norm.Routes.Note.Mode)
	}
}

func TestHybridIndexSearchPathPrefixAndFallback(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Auto", "People"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vaultDir, "Personal", "Notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Auto", "People", "Alex Chen.md"), []byte("# Alex Chen\nDiscussed payment gateway migration.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Personal", "Notes", "Ideas.md"), []byte("# Ideas\nRandom recipe and vacation notes.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Mock Ollama embeddings server that returns orthogonal unit vectors for different topics.
	embedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Prompt string `json:"prompt"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		low := strings.ToLower(req.Prompt)
		vec := []float32{0.1, 0.9, 0.0}
		if strings.Contains(low, "alex") || strings.Contains(low, "payment") || strings.Contains(low, "billing") {
			vec = []float32{1.0, 0.0, 0.0}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"embedding": vec})
	}))
	defer embedSrv.Close()

	idx, err := OpenIndex(filepath.Join(tmp, "vault-index.db"))
	if err != nil {
		t.Fatalf("OpenIndex failed: %v", err)
	}
	defer func() { _ = idx.Close() }()
	idx.SetEmbedder(NewOllamaEmbedder(embedSrv.URL, "nomic-embed-text"))

	if _, err := idx.Sync(context.Background(), vaultDir); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}
	n, err := idx.BackfillEmbeddings(context.Background(), 20)
	if err != nil || n != 2 {
		t.Fatalf("expected 2 embedded chunks, got n=%d err=%v", n, err)
	}
	stats, err := idx.Stats(context.Background())
	if err != nil || stats.EmbeddedChunks != 2 {
		t.Fatalf("expected EmbeddedChunks=2, got %+v err=%v", stats, err)
	}

	// Semantic query "billing" (not present verbatim) should match Alex Chen via vector similarity.
	hits, err := idx.SearchWithOptions(context.Background(), "billing", 5, SearchOptions{})
	if err != nil || len(hits) == 0 || hits[0].Path != "Auto/People/Alex Chen.md" {
		t.Fatalf("expected semantic vector hit for Alex Chen, got hits=%+v err=%v", hits, err)
	}

	// PathPrefix scoping must exclude Auto/People when searching Personal/Notes.
	scoped, err := idx.SearchWithOptions(context.Background(), "vacation", 5, SearchOptions{PathPrefix: "Personal"})
	if err != nil || len(scoped) != 1 || scoped[0].Path != "Personal/Notes/Ideas.md" {
		t.Fatalf("expected scoped hit in Personal/Notes, got %+v err=%v", scoped, err)
	}

	// Offline embedder must degrade cleanly to FTS5.
	idx.SetEmbedder(NewOllamaEmbedder("http://127.0.0.1:1", "nomic-embed-text"))
	ftsHits, err := idx.SearchWithOptions(context.Background(), "payment", 5, SearchOptions{PathPrefix: "Auto"})
	if err != nil || len(ftsHits) == 0 || ftsHits[0].Path != "Auto/People/Alex Chen.md" {
		t.Fatalf("expected FTS5 fallback hit when embedder offline, got %+v err=%v", ftsHits, err)
	}
}

func TestSignalsAndEmbeddingsConfigValidation(t *testing.T) {
	t.Parallel()
	cfg := PluginConfig{
		Vault: VaultConfig{
			Enabled: true,
			Path:    "/tmp/test-vault",
			Signals: VaultSignalsConfig{
				Enabled:               true,
				AutoSubpath:           "Auto",
				DailySubpath:          "Auto/Daily",
				PeopleSubpath:         "Auto/People",
				BatchIntervalMinutes:  15,
				CoalesceWindowSeconds: 120,
				PromotionThreshold:    3,
				AllowedPrefixes:       []string{"bigboi.imessage.", "slack."},
				MutedSenders:          []string{"bot@example.com"},
			},
			Embeddings: VaultEmbeddingsConfig{
				Enabled: true,
				BaseURL: "http://127.0.0.1:11434/",
				Model:   "nomic-embed-text",
			},
		},
	}
	if err := ValidatePluginConfig(cfg); err != nil {
		t.Fatalf("ValidatePluginConfig failed: %v", err)
	}
	eff := ResolveEffective(cfg, func(string) string { return "" })
	if eff.AutoPeopleDir != "/tmp/test-vault/Auto/People" || eff.AutoDailyDir != "/tmp/test-vault/Auto/Daily" {
		t.Fatalf("unexpected resolved Auto dirs: %+v", eff)
	}
	if eff.Embeddings.BaseURL != "http://127.0.0.1:11434" {
		t.Fatalf("expected trimmed BaseURL, got %q", eff.Embeddings.BaseURL)
	}
}
