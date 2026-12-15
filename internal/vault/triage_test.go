package vault

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func setupTestInboxTriager(
	t *testing.T,
	openRouterURL string,
	defaultMode string,
	customInstructions string,
	routes InboxRoutesConfig,
) (*Manager, *TriageStore, *InboxTriager, string, *[]TriageRun) {
	t.Helper()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Inbox"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfgStore := NewLocalConfigStore(filepath.Join(tmp, "plugin-config.json"))
	mgr, err := NewManager(ManagerOptions{
		Store:            cfgStore,
		DataDir:          filepath.Join(tmp, "data"),
		Debounce:         20 * time.Millisecond,
		FallbackInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	triageStore, err := OpenTriageStore(filepath.Join(tmp, "data", "vault-triage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = triageStore.Close() })

	var updates []TriageRun
	var mu sync.Mutex
	triager := NewInboxTriager(TriageOptions{
		Manager:           mgr,
		Store:             triageStore,
		OpenRouterAPIKey:  "test-or-key",
		OpenRouterBaseURL: openRouterURL,
		SaveReference: func(_ context.Context, rawURL, title, _ string, _ []string) (string, error) {
			return "ref-" + rawURL + "-" + title, nil
		},
		OnTriageUpdate: func(run TriageRun) {
			mu.Lock()
			updates = append(updates, run)
			mu.Unlock()
		},
	})

	if err := mgr.UpdateVaultConfig(context.Background(), VaultConfig{
		Enabled:       true,
		Path:          vaultDir,
		DraftsSubpath: "Blog Post",
		MediaSubpath:  "Hall of Media",
		AutoWriteDirs: []string{"Inbox"},
		Inbox: InboxTriageConfig{
			Enabled:             true,
			InboxSubpath:        "Inbox",
			DebounceSeconds:     2,
			AudioGraceSeconds:   5,
			DefaultMode:         defaultMode,
			ConfidenceThreshold: 0.75,
			CustomInstructions:  customInstructions,
			Routes:              routes,
		},
	}); err != nil {
		t.Fatal(err)
	}
	return mgr, triageStore, triager, vaultDir, &updates
}

func TestInboxTriageJevAutoFileAndUndo(t *testing.T) {
	t.Parallel()
	var (
		mu              sync.Mutex
		sawGlobalPrompt bool
		sawRoutePrompt  bool
		sawZDR          bool
	)
	mockOR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/alpha/decisions"):
			var req struct {
				State struct {
					Filename string `json:"filename"`
					Excerpt  string `json:"excerpt"`
				} `json:"state"`
			}
			_ = json.Unmarshal(body, &req)
			lower := strings.ToLower(req.State.Excerpt)
			switch {
			case strings.Contains(lower, "dune"):
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"media_item","confidence":0.92},"media_kind":{"choice":"Movies","confidence":0.95}}}`))
			case strings.Contains(lower, "sushi"):
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"budget_expense","confidence":0.89},"media_kind":{"choice":"none","confidence":0.95}}}`))
			case strings.Contains(lower, "oat milk"):
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"grocery","confidence":0.94},"media_kind":{"choice":"none","confidence":0.98}}}`))
			case strings.Contains(lower, "dentist"):
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"todo_reminder","confidence":0.91},"media_kind":{"choice":"none","confidence":0.95}}}`))
			default:
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"unclear","confidence":0.30},"media_kind":{"choice":"none","confidence":0.9}}}`))
			}
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			rawStr := string(body)
			mu.Lock()
			if strings.Contains(rawStr, "Keep bullet notes crisp") {
				sawGlobalPrompt = true
			}
			if strings.Contains(rawStr, "Normalize film genres") {
				sawRoutePrompt = true
			}
			mu.Unlock()
			var req struct {
				Provider map[string]any      `json:"provider"`
				Messages []map[string]string `json:"messages"`
			}
			_ = json.Unmarshal(body, &req)
			if len(req.Provider) > 0 {
				mu.Lock()
				sawZDR = true
				mu.Unlock()
			}
			userMsg := req.Messages[len(req.Messages)-1]["content"]
			switch {
			case strings.Contains(userMsg, "Route: media"):
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"title\":\"Sample Sci-Fi Film\",\"mediaType\":\"Movies\",\"genres\":[\"Sci-Fi\",\"Adventure\"],\"started\":true,\"consumed\":true,\"ended\":true,\"rating\":88,\"body\":\"Great cinematography from Dune note.\"}"}}]}`))
			case strings.Contains(userMsg, "Route: budget"):
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"itemName\":\"Sushi Spot Dinner\",\"cost\":42.50,\"effectiveDurationDays\":1,\"budgetCategory\":\"Essentials\",\"isOneTime\":true,\"date\":\"2026-12-14\",\"body\":\"Dinner with friend.\"}"}}]}`))
			case strings.Contains(userMsg, "Route: grocery"):
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":[\"Oat milk\",\"Eggs\",\"Sourdough\"]}"}}]}`))
			case strings.Contains(userMsg, "Route: todo"):
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":[\"Call dentist\"],\"dueDate\":\"2026-12-15\"}"}}]}`))
			default:
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{}"}}]}`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockOR.Close()
	_ = sawZDR

	routes := InboxRoutesConfig{
		Media: InboxRouteConfig{
			Enabled:    boolPtr(true),
			Target:     "Hall of Media/items",
			PromptHint: "Normalize film genres",
		},
	}
	mgr, _, triager, vaultDir, _ := setupTestInboxTriager(t, mockOR.URL+"/api/v1", "auto", "Keep bullet notes crisp", routes)
	_ = mgr

	// Pre-populate Lists/Groceries.md with an existing unchecked item to verify dedupe.
	if err := os.MkdirAll(filepath.Join(vaultDir, "Lists"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Lists", "Groceries.md"), []byte("# Groceries\n- [ ] oat milk\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Write inbox notes: media, budget, grocery, todo, unclear, hold note, and sync-conflict.
	writeInbox := func(name, content string) {
		if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeInbox("dune.md", "Watched dune last night 88/100")
	writeInbox("dinner.md", "Spent $42.50 at Sushi Spot tonight")
	writeInbox("groceries.md", "Need oat milk, eggs, and sourdough")
	writeInbox("dentist.md", "Call dentist tomorrow at 3pm")
	writeInbox("vague.md", "Something for later maybe")
	writeInbox("hold.md", "---\ntriage: hold\n---\nStill drafting this thought")
	writeInbox("note.sync-conflict-123.md", "conflict copy")

	count, err := triager.ScanInboxNow(context.Background())
	if err != nil {
		t.Fatalf("ScanInboxNow failed: %v", err)
	}
	if count != 5 {
		t.Fatalf("expected 5 eligible inbox items scanned (excluding hold & sync-conflict), got %d", count)
	}

	mu.Lock()
	gotGlobal := sawGlobalPrompt
	gotRoute := sawRoutePrompt
	mu.Unlock()
	if !gotGlobal || !gotRoute {
		t.Fatalf("expected custom global & route prompt hints in LLM request, global=%v route=%v", gotGlobal, gotRoute)
	}

	// 1. Verify Media item created with Library.base-compatible frontmatter.
	mediaBytes, err := os.ReadFile(filepath.Join(vaultDir, "Hall of Media", "items", "Sample Sci-Fi Film.md"))
	if err != nil {
		t.Fatalf("expected auto-filed media file: %v", err)
	}
	mediaText := string(mediaBytes)
	if !strings.Contains(mediaText, "- Movies\n  - Media") || !strings.Contains(mediaText, "Ratings: 88") || !strings.Contains(mediaText, "Consumed: true") {
		t.Fatalf("unexpected media frontmatter:\n%s", mediaText)
	}

	// 2. Verify Budget item includes One-time tag & Budget Roll-ups link.
	budgetBytes, err := os.ReadFile(filepath.Join(vaultDir, "Budgeting", "items", "Sushi Spot Dinner.md"))
	if err != nil {
		t.Fatalf("expected auto-filed budget file: %v", err)
	}
	budgetText := string(budgetBytes)
	if !strings.Contains(budgetText, "Effective Duration Days: 1") || !strings.Contains(budgetText, "- One-time") || !strings.Contains(budgetText, "Aggregated to [[Budget Roll-ups]]") {
		t.Fatalf("unexpected budget frontmatter/body:\n%s", budgetText)
	}

	// 3. Verify Grocery dedupe preserved existing "- [ ] oat milk" and appended only Eggs + Sourdough.
	grocBytes, err := os.ReadFile(filepath.Join(vaultDir, "Lists", "Groceries.md"))
	if err != nil {
		t.Fatal(err)
	}
	grocText := string(grocBytes)
	if strings.Count(strings.ToLower(grocText), "oat milk") != 1 || !strings.Contains(grocText, "- [ ] Eggs") || !strings.Contains(grocText, "- [ ] Sourdough") {
		t.Fatalf("unexpected grocery content:\n%s", grocText)
	}

	// 4. Verify Todo (even with date/time) auto-filed cleanly to Lists/Todos.md, while unclear note stayed in Inbox.
	todoBytes, err := os.ReadFile(filepath.Join(vaultDir, "Lists", "Todos.md"))
	if err != nil {
		t.Fatalf("expected Lists/Todos.md created: %v", err)
	}
	if !strings.Contains(string(todoBytes), "- [ ] Call dentist") {
		t.Fatalf("unexpected Lists/Todos.md content:\n%s", string(todoBytes))
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "vague.md")); err != nil {
		t.Fatalf("expected unclear vague.md to remain untouched in Inbox: %v", err)
	}
	runs, _, err := triager.ListRuns(context.Background(), "", 20)
	if err != nil {
		t.Fatal(err)
	}
	var mediaRunID, groceryRunID string
	var sawDentistApplied, sawVagueLeft bool
	for _, r := range runs {
		switch r.SourcePath {
		case "Inbox/dune.md":
			mediaRunID = r.ID
		case "Inbox/groceries.md":
			groceryRunID = r.ID
		case "Inbox/dentist.md":
			if r.Status == TriageStatusApplied && r.Route == RouteTodo {
				sawDentistApplied = true
			}
		case "Inbox/vague.md":
			if r.Status == TriageStatusLeftInInbox && r.Reason == "unclear_intent" {
				sawVagueLeft = true
			}
		}
	}
	if !sawDentistApplied {
		t.Fatalf("expected dentist.md applied to todo, runs=%+v", runs)
	}
	if !sawVagueLeft {
		t.Fatalf("expected vague.md left_in_inbox with unclear_intent, runs=%+v", runs)
	}

	// 5. Verify Undo restores Inbox/dune.md and removes target, and reverts grocery append.
	if mediaRunID == "" || groceryRunID == "" {
		t.Fatalf("missing run IDs: media=%q grocery=%q", mediaRunID, groceryRunID)
	}
	if _, err := triager.UndoRun(context.Background(), mediaRunID); err != nil {
		t.Fatalf("UndoRun media failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "dune.md")); err != nil {
		t.Fatalf("expected Inbox/dune.md restored after Undo: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Hall of Media", "items", "Sample Sci-Fi Film.md")); !os.IsNotExist(err) {
		t.Fatalf("expected created media file removed after Undo")
	}

	if _, err := triager.UndoRun(context.Background(), groceryRunID); err != nil {
		t.Fatalf("UndoRun grocery failed: %v", err)
	}
	grocAfterUndo, err := os.ReadFile(filepath.Join(vaultDir, "Lists", "Groceries.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(grocAfterUndo) != "# Groceries\n- [ ] oat milk\n" {
		t.Fatalf("expected Groceries.md reverted cleanly after Undo, got:\n%q", string(grocAfterUndo))
	}
}

func TestInboxTriageSuggestModeDebounceAudioGraceAndMissingCost(t *testing.T) {
	t.Parallel()
	mockOR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/api/alpha/decisions") {
			_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"budget_expense","confidence":0.9},"media_kind":{"choice":"none","confidence":0.9}}}`))
			return
		}
		// Budget item missing cost -> must stay in Inbox instead of creating invalid $0 item.
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"itemName\":\"Coffee\",\"cost\":null,\"effectiveDurationDays\":1,\"budgetCategory\":\"Essentials\"}"}}]}`))
	}))
	defer mockOR.Close()

	_, store, triager, vaultDir, _ := setupTestInboxTriager(t, mockOR.URL+"/api/v1", "suggest", "", InboxRoutesConfig{})

	// 1. Explicit frontmatter blog draft in suggest mode creates pending_review without mutating vault.
	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "essay.md"), []byte("---\nroute: blog_draft\ntitle: Edge Caching Notes\n---\nSome thoughts on CDN invalidation."), 0o644); err != nil {
		t.Fatal(err)
	}
	// 2. Bare URL note routes to reference pending_review.
	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "link.md"), []byte("https://example.com/article"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 3. Budget note with missing cost stays in Inbox.
	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "coffee.md"), []byte("Bought coffee earlier"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 4. Bare audio file with no sibling md stays in Inbox after grace.
	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "memo.m4a"), []byte("audio-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := triager.ScanInboxNow(context.Background()); err != nil {
		t.Fatal(err)
	}

	runs, _, err := triager.ListRuns(context.Background(), "", 20)
	if err != nil {
		t.Fatal(err)
	}
	bySource := map[string]TriageRun{}
	for _, r := range runs {
		bySource[r.SourcePath] = r
	}
	if bySource["Inbox/essay.md"].Status != TriageStatusPendingReview || bySource["Inbox/essay.md"].Route != RouteBlogDraft {
		t.Fatalf("expected essay.md pending_review blog_draft, got %+v", bySource["Inbox/essay.md"])
	}
	if bySource["Inbox/link.md"].Status != TriageStatusPendingReview || bySource["Inbox/link.md"].Route != RouteReference {
		t.Fatalf("expected link.md pending_review reference, got %+v", bySource["Inbox/link.md"])
	}
	if bySource["Inbox/coffee.md"].Status != TriageStatusLeftInInbox || bySource["Inbox/coffee.md"].Reason != "missing_budget_cost" {
		t.Fatalf("expected coffee.md left_in_inbox missing_budget_cost, got %+v", bySource["Inbox/coffee.md"])
	}
	if bySource["Inbox/memo.m4a"].Status != TriageStatusLeftInInbox || bySource["Inbox/memo.m4a"].Reason != "untranscribed_audio" {
		t.Fatalf("expected memo.m4a left_in_inbox untranscribed_audio, got %+v", bySource["Inbox/memo.m4a"])
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "coffee.md")); err != nil {
		t.Fatalf("expected coffee.md to stay in Inbox: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "memo.m4a")); err != nil {
		t.Fatalf("expected memo.m4a to stay in Inbox: %v", err)
	}

	// Applying the pending reference run executes SaveReference and archives source.
	appliedRef, err := triager.ApplyRun(context.Background(), bySource["Inbox/link.md"].ID)
	if err != nil || appliedRef.Status != TriageStatusApplied {
		t.Fatalf("ApplyRun reference failed: run=%+v err=%v", appliedRef, err)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "link.md")); !os.IsNotExist(err) {
		t.Fatal("expected Inbox/link.md archived after ApplyRun")
	}
	_ = store
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestOpenRouterZDR404AutomaticFallbackAndCache(t *testing.T) {
	t.Parallel()
	var (
		mu       sync.Mutex
		sawFlags []bool
	)
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			raw, _ := io.ReadAll(r.Body)
			var payload map[string]any
			_ = json.Unmarshal(raw, &payload)
			_, hasProvider := payload["provider"]
			mu.Lock()
			sawFlags = append(sawFlags, hasProvider)
			mu.Unlock()

			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "application/json")
			if hasProvider {
				rec.WriteHeader(http.StatusNotFound)
				_, _ = rec.WriteString(`{"error":{"message":"No endpoints found matching your data policy (Zero data retention). Configure: https://openrouter.ai/settings/privacy","code":404}}`)
			} else {
				rec.WriteHeader(http.StatusOK)
				_, _ = rec.WriteString(`{"choices":[{"message":{"content":"{\"title\":\"Sample Movie\",\"mediaType\":\"Movies\",\"genres\":[\"Action\"],\"started\":true,\"consumed\":true,\"ended\":true}"}}]}`)
			}
			return rec.Result(), nil
		}),
	}

	parsed := ParseInboxMarkdown("Inbox/sample.md", "---\nroute: media\n---\nSample Movie")
	ext, _, err := ExtractInboxStructured(
		context.Background(),
		client,
		"test-key",
		"https://openrouter.ai/api/v1",
		"test/zdr-fallback-model",
		RouteMedia,
		"Movies",
		parsed,
		"",
		"",
	)
	if err != nil {
		t.Fatalf("expected ZDR 404 to fall back and succeed, got err=%v", err)
	}
	if ext.Title != "Sample Movie" {
		t.Fatalf("unexpected extracted title: %+v", ext)
	}

	// Second call with the same model must skip ZDR upfront thanks to cache.
	_, _, err = ExtractInboxStructured(
		context.Background(),
		client,
		"test-key",
		"https://openrouter.ai/api/v1",
		"test/zdr-fallback-model",
		RouteMedia,
		"Movies",
		parsed,
		"",
		"",
	)
	if err != nil {
		t.Fatalf("second ExtractInboxStructured failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(sawFlags) != 3 || !sawFlags[0] || sawFlags[1] || sawFlags[2] {
		t.Fatalf("expected provider.zdr call sequence [true, false, false], got %v", sawFlags)
	}
}

func TestEmptyNoteDeferralPruneUntitledAndRetry(t *testing.T) {
	t.Parallel()
	var (
		mu       sync.Mutex
		failJev  = true
		curClock = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	)
	mockOR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		shouldFail := failJev
		mu.Unlock()
		if shouldFail {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"temporary failure"}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/api/alpha/decisions") {
			_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"personal_note","confidence":0.9},"media_kind":{"choice":"none","confidence":0.95}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"title\":\"Recovered Note\",\"tags\":[\"note\"],\"body\":\"Finished note content.\"}"}}]}`))
	}))
	defer mockOR.Close()

	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Inbox"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfgStore := NewLocalConfigStore(filepath.Join(tmp, "plugin-config.json"))
	mgr, err := NewManager(ManagerOptions{
		Store:            cfgStore,
		DataDir:          filepath.Join(tmp, "data"),
		Debounce:         20 * time.Millisecond,
		FallbackInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	triageStore, err := OpenTriageStore(filepath.Join(tmp, "data", "vault-triage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = triageStore.Close() })

	triager := NewInboxTriager(TriageOptions{
		Manager:           mgr,
		Store:             triageStore,
		OpenRouterAPIKey:  "test-key",
		OpenRouterBaseURL: mockOR.URL + "/api/v1",
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return curClock
		},
	})

	ttl := 10
	if err := mgr.UpdateVaultConfig(context.Background(), VaultConfig{
		Enabled:       true,
		Path:          vaultDir,
		AutoWriteDirs: []string{"Inbox"},
		Inbox: InboxTriageConfig{
			Enabled:                    true,
			DefaultMode:                "suggest",
			EmptyUntitledDeleteMinutes: &ttl,
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Create empty Untitled notes, empty named note, non-empty Untitled 3, and a retryable note.
	writeAt := func(name, content string, mtime time.Time) {
		p := filepath.Join(vaultDir, "Inbox", name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	staleTime := curClock.Add(-15 * time.Minute)
	freshTime := curClock.Add(-2 * time.Minute)
	writeAt("Untitled.md", "", staleTime)
	writeAt("Untitled 2.md", "---\ntags: []\n---\n   \n", freshTime)
	writeAt("Untitled 3.md", "Actual thoughts worth keeping", staleTime)
	writeAt("NamedEmpty.md", "", staleTime)
	writeAt("retry-me.md", "Quick thought to triage later", freshTime)

	// ScanInboxNow should prune stale empty Untitled.md (15m > 10m), keep fresh Untitled 2.md,
	// keep non-empty Untitled 3.md, keep NamedEmpty.md, and never create runs for empty files!
	if _, err := triager.ScanInboxNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "Untitled.md")); !os.IsNotExist(err) {
		t.Fatal("expected stale empty Untitled.md to be auto-deleted")
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "Untitled 2.md")); err != nil {
		t.Fatal("expected fresh empty Untitled 2.md to still exist")
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "Untitled 3.md")); err != nil {
		t.Fatal("expected non-empty Untitled 3.md to be preserved")
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "NamedEmpty.md")); err != nil {
		t.Fatal("expected empty named note NamedEmpty.md to be preserved")
	}

	runs, _, err := triager.ListRuns(context.Background(), "", 20)
	if err != nil {
		t.Fatal(err)
	}
	var retryRunID string
	for _, r := range runs {
		if r.SourcePath == "Inbox/Untitled.md" || r.SourcePath == "Inbox/Untitled 2.md" || r.SourcePath == "Inbox/NamedEmpty.md" {
			t.Fatalf("empty note should never have produced a triage run: %+v", r)
		}
		if r.SourcePath == "Inbox/retry-me.md" {
			retryRunID = r.ID
		}
	}
	if retryRunID == "" {
		t.Fatalf("expected run for Inbox/retry-me.md, got %+v", runs)
	}

	// Retry after backend recovers -> replaces left_in_inbox error run with pending_review run.
	mu.Lock()
	failJev = false
	mu.Unlock()
	retried, err := triager.RetryRun(context.Background(), retryRunID)
	if err != nil {
		t.Fatalf("RetryRun failed: %v", err)
	}
	if retried.Status != TriageStatusPendingReview || retried.Route != RouteNote || retried.ID == retryRunID {
		t.Fatalf("unexpected retried run: %+v", retried)
	}
}

func TestInboxTriageMediaCatalogOverridesLLMGenres(t *testing.T) {
	t.Parallel()
	mockOR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/api/alpha/decisions") {
			_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"media_item","confidence":0.95},"media_kind":{"choice":"Manga","confidence":0.95}}}`))
			return
		}
		// Simulate LLM guessing wrong genres ("Horror", "Psychological") for an action manga.
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"title\":\"Sample Action Manga\",\"mediaType\":\"Manga\",\"genres\":[\"Horror\",\"Psychological\"],\"started\":true,\"consumed\":false,\"ended\":false,\"body\":\"Great fight scenes.\"}"}}]}`))
	}))
	defer mockOR.Close()

	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgStore := NewLocalConfigStore(filepath.Join(tmp, "plugin-config.json"))
	mgr, err := NewManager(ManagerOptions{
		Store:            cfgStore,
		DataDir:          filepath.Join(tmp, "data"),
		Debounce:         20 * time.Millisecond,
		FallbackInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	triageStore, err := OpenTriageStore(filepath.Join(tmp, "data", "vault-triage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = triageStore.Close() })

	var lookedUpTitle, lookedUpType string
	triager := NewInboxTriager(TriageOptions{
		Manager:           mgr,
		Store:             triageStore,
		OpenRouterAPIKey:  "test-key",
		OpenRouterBaseURL: mockOR.URL + "/api/v1",
		LookupMediaMetadata: func(_ context.Context, title, mediaType string) ([]string, string, string, error) {
			lookedUpTitle = title
			lookedUpType = mediaType
			return []string{"Action", "Adventure"}, title, "anilist", nil
		},
	})

	if err := mgr.UpdateVaultConfig(context.Background(), VaultConfig{
		Enabled:       true,
		Path:          vaultDir,
		MediaSubpath:  "Hall of Media",
		AutoWriteDirs: []string{"Inbox"},
		Inbox: InboxTriageConfig{
			Enabled:     true,
			DefaultMode: "auto",
		},
	}); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "manga-note.md"), []byte("Reading Sample Action Manga, great fight scenes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := triager.ScanInboxNow(context.Background()); err != nil {
		t.Fatal(err)
	}

	if lookedUpTitle != "Sample Action Manga" || lookedUpType != "Manga" {
		t.Fatalf("unexpected catalog lookup call: title=%q type=%q", lookedUpTitle, lookedUpType)
	}

	outBytes, err := os.ReadFile(filepath.Join(vaultDir, "Hall of Media", "items", "Sample Action Manga.md"))
	if err != nil {
		t.Fatalf("expected auto-filed manga file: %v", err)
	}
	outText := string(outBytes)
	if !strings.Contains(outText, "Genre:\n  - Action\n  - Adventure\n") {
		t.Fatalf("expected catalog genres Action/Adventure in markdown, got:\n%s", outText)
	}
	if strings.Contains(outText, "Horror") || strings.Contains(outText, "Psychological") {
		t.Fatalf("expected catalog lookup to override LLM-guessed Horror/Psychological genres, got:\n%s", outText)
	}
}

func TestInboxTriageCustomFolderMappingsAndFileTarget(t *testing.T) {
	t.Parallel()
	var (
		mu          sync.Mutex
		sawCriteria map[string]string
	)
	mockOR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/api/alpha/decisions") {
			var req struct {
				State struct {
					Filename string `json:"filename"`
				} `json:"state"`
				Questions map[string]struct {
					Criteria map[string]string `json:"criteria"`
				} `json:"questions"`
			}
			_ = json.Unmarshal(body, &req)
			mu.Lock()
			if q, ok := req.Questions["intent"]; ok {
				sawCriteria = q.Criteria
			}
			mu.Unlock()
			switch req.State.Filename {
			case "trip-note.md":
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"custom:travel","confidence":0.91}}}`))
			case "reading-idea.md":
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"custom:reading-ideas","confidence":0.89}}}`))
			default:
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"personal_note","confidence":0.40}}}`))
			}
			return
		}
		var req struct {
			Messages []map[string]string `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		userMsg := req.Messages[len(req.Messages)-1]["content"]
		switch {
		case strings.Contains(userMsg, "Source filename: frontmatter-travel.md"):
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"title\":\"Travel Note\",\"tags\":[\"travel\"],\"body\":\"Frontmatter routed trip note.\"}"}}]}`))
		case strings.Contains(userMsg, "Route: custom:travel"):
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"title\":\"Sample Trip\",\"tags\":[\"travel\"],\"body\":\"Book train and hotel near station.\"}"}}]}`))
		case strings.Contains(userMsg, "Route: custom:reading-ideas"):
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":[\"Read distributed systems textbook\",\"Check queueing theory notes\"]}"}}]}`))
		default:
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"title\":\"Travel Note\",\"tags\":[\"travel\"],\"body\":\"Frontmatter routed trip note.\"}"}}]}`))
		}
	}))
	defer mockOR.Close()

	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vaultDir, "Lists"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Lists", "Reading Ideas.md"), []byte("# Reading Ideas\n- Existing entry\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfgStore := NewLocalConfigStore(filepath.Join(tmp, "plugin-config.json"))
	mgr, err := NewManager(ManagerOptions{
		Store:            cfgStore,
		DataDir:          filepath.Join(tmp, "data"),
		Debounce:         20 * time.Millisecond,
		FallbackInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	triageStore, err := OpenTriageStore(filepath.Join(tmp, "data", "vault-triage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = triageStore.Close() })

	triager := NewInboxTriager(TriageOptions{
		Manager:           mgr,
		Store:             triageStore,
		OpenRouterAPIKey:  "test-key",
		OpenRouterBaseURL: mockOR.URL + "/api/v1",
	})

	if err := mgr.UpdateVaultConfig(context.Background(), VaultConfig{
		Enabled:       true,
		Path:          vaultDir,
		AutoWriteDirs: []string{"Inbox"},
		Inbox: InboxTriageConfig{
			Enabled:             true,
			DefaultMode:         "auto",
			ConfidenceThreshold: 0.75,
			CustomRoutes: []InboxCustomRouteConfig{
				{
					Name:        "Travel",
					Mode:        "auto",
					Target:      "Guide/Travel",
					Description: "Trip itineraries, flights, and hotel notes",
				},
				{
					Name:        "Reading Ideas",
					Mode:        "auto",
					Target:      "Lists/Reading Ideas.md",
					Description: "Books or topics to study later",
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	writeInbox := func(name, content string) {
		if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeInbox("trip-note.md", "Sample trip plan: book train and hotel near station")
	writeInbox("frontmatter-travel.md", "---\nroute: travel\n---\nPack light for weekend trip")
	writeInbox("reading-idea.md", "Read distributed systems textbook and check queueing theory notes")
	unclearSrc := filepath.Join(vaultDir, "Inbox", "unclear.md")
	writeInbox("unclear.md", "Not sure where this belongs")

	if _, err := triager.ScanInboxNow(context.Background()); err != nil {
		t.Fatalf("ScanInboxNow failed: %v", err)
	}

	mu.Lock()
	gotCriteria := sawCriteria
	mu.Unlock()
	if _, ok := gotCriteria["custom:travel"]; !ok {
		t.Fatalf("expected custom:travel in Jev criteria, got %+v", gotCriteria)
	}
	if _, ok := gotCriteria["custom:reading-ideas"]; !ok {
		t.Fatalf("expected custom:reading-ideas in Jev criteria, got %+v", gotCriteria)
	}

	// 1. Directory target created note and archived source.
	tripBytes, err := os.ReadFile(filepath.Join(vaultDir, "Guide", "Travel", "Sample Trip.md"))
	if err != nil {
		t.Fatalf("expected Guide/Travel/Sample Trip.md created: %v", err)
	}
	if !strings.Contains(string(tripBytes), "Book train and hotel near station.") {
		t.Fatalf("unexpected custom folder note content:\n%s", string(tripBytes))
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "trip-note.md")); !os.IsNotExist(err) {
		t.Fatal("expected Inbox/trip-note.md archived")
	}

	// 2. Frontmatter route: travel routed directly to Guide/Travel/.
	if _, err := os.Stat(filepath.Join(vaultDir, "Guide", "Travel", "Travel Note.md")); err != nil {
		t.Fatalf("expected frontmatter-routed custom note in Guide/Travel: %v", err)
	}

	// 3. Markdown file target appended lines cleanly.
	readingBytes, err := os.ReadFile(filepath.Join(vaultDir, "Lists", "Reading Ideas.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readingBytes), "- Existing entry\n- Read distributed systems textbook\n- Check queueing theory notes\n") {
		t.Fatalf("unexpected appended content in Lists/Reading Ideas.md:\n%s", string(readingBytes))
	}

	// 4. Low-confidence note remained untouched in Inbox with left_in_inbox status.
	if _, err := os.Stat(unclearSrc); err != nil {
		t.Fatalf("expected unclear.md to remain in Inbox: %v", err)
	}
	runs, _, err := triager.ListRuns(context.Background(), "", 20)
	if err != nil {
		t.Fatal(err)
	}
	bySource := make(map[string]TriageRun, len(runs))
	for _, r := range runs {
		bySource[r.SourcePath] = r
	}
	if bySource["Inbox/unclear.md"].Status != TriageStatusLeftInInbox || bySource["Inbox/unclear.md"].Reason != "low_confidence" {
		t.Fatalf("expected unclear.md left_in_inbox low_confidence, got %+v", bySource["Inbox/unclear.md"])
	}

	// 5. Undo custom directory and custom markdown file runs cleanly.
	if _, err := triager.UndoRun(context.Background(), bySource["Inbox/trip-note.md"].ID); err != nil {
		t.Fatalf("UndoRun trip-note failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Guide", "Travel", "Sample Trip.md")); !os.IsNotExist(err) {
		t.Fatal("expected Sample Trip.md deleted on undo")
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "trip-note.md")); err != nil {
		t.Fatalf("expected Inbox/trip-note.md restored on undo: %v", err)
	}
	if _, err := triager.UndoRun(context.Background(), bySource["Inbox/reading-idea.md"].ID); err != nil {
		t.Fatalf("UndoRun reading-idea failed: %v", err)
	}
	readingAfterUndo, err := os.ReadFile(filepath.Join(vaultDir, "Lists", "Reading Ideas.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(readingAfterUndo) != "# Reading Ideas\n- Existing entry\n" {
		t.Fatalf("expected Lists/Reading Ideas.md reverted cleanly, got:\n%q", string(readingAfterUndo))
	}

	// 6. Moving an unsure file out of Inbox reconciles left_in_inbox -> resolved_externally.
	if err := os.Rename(unclearSrc, filepath.Join(vaultDir, "Lists", "Moved Manually.md")); err != nil {
		t.Fatal(err)
	}
	reconciled, _, err := triager.ListRuns(context.Background(), TriageStatusResolvedExternally, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(reconciled) != 1 || reconciled[0].ID != bySource["Inbox/unclear.md"].ID {
		t.Fatalf("expected unclear.md reconciled to resolved_externally, got %+v", reconciled)
	}
}

func TestInboxTriageDisabledRouteAndLegacyAssistantMode(t *testing.T) {
	t.Parallel()
	var (
		mu          sync.Mutex
		sawCriteria map[string]string
	)
	mockOR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/api/alpha/decisions") {
			var req struct {
				Questions map[string]struct {
					Criteria map[string]string `json:"criteria"`
				} `json:"questions"`
			}
			_ = json.Unmarshal(body, &req)
			mu.Lock()
			sawCriteria = req.Questions["intent"].Criteria
			mu.Unlock()
			_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"personal_note","confidence":0.92}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"title\":\"Note From Legacy Mode\",\"tags\":[\"note\"],\"body\":\"Normalized mode inherits auto.\"}"}}]}`))
	}))
	defer mockOR.Close()

	falseVal := false
	routes := InboxRoutesConfig{
		Budget: InboxRouteConfig{Enabled: &falseVal},
		Todo:   InboxRouteConfig{Enabled: &falseVal},
		Note:   InboxRouteConfig{Enabled: boolPtr(true), Mode: "assistant", Target: "Personal/Notes"},
	}
	_, _, triager, vaultDir, _ := setupTestInboxTriager(t, mockOR.URL+"/api/v1", "auto", "", routes)

	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "legacy-note.md"), []byte("Quick personal reflection"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "disabled-budget.md"), []byte("---\nroute: budget\n---\nSpent $10"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := triager.ScanInboxNow(context.Background()); err != nil {
		t.Fatalf("ScanInboxNow failed: %v", err)
	}

	mu.Lock()
	gotCriteria := sawCriteria
	mu.Unlock()
	if _, ok := gotCriteria["budget_expense"]; ok {
		t.Fatalf("expected disabled budget_expense omitted from Jev criteria, got %+v", gotCriteria)
	}
	if _, ok := gotCriteria["todo_reminder"]; ok {
		t.Fatalf("expected disabled todo_reminder omitted from Jev criteria, got %+v", gotCriteria)
	}

	runs, _, err := triager.ListRuns(context.Background(), "", 20)
	if err != nil {
		t.Fatal(err)
	}
	bySource := make(map[string]TriageRun, len(runs))
	for _, r := range runs {
		bySource[r.SourcePath] = r
	}
	if bySource["Inbox/legacy-note.md"].Status != TriageStatusApplied {
		t.Fatalf("expected legacy assistant mode note to normalize and auto-file, got %+v", bySource["Inbox/legacy-note.md"])
	}
	if bySource["Inbox/disabled-budget.md"].Status != TriageStatusLeftInInbox || bySource["Inbox/disabled-budget.md"].Reason != "route_disabled" {
		t.Fatalf("expected disabled route note left_in_inbox with route_disabled, got %+v", bySource["Inbox/disabled-budget.md"])
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "disabled-budget.md")); err != nil {
		t.Fatalf("expected disabled-budget.md to remain untouched in Inbox: %v", err)
	}
}
