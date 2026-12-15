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
			ReviewThreshold:     0.45,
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
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"media_item","confidence":0.92},"action_mode":{"choice":"auto_file","confidence":0.9},"media_kind":{"choice":"Movies","confidence":0.95},"has_schedule":{"choice":"no","confidence":0.95}}}`))
			case strings.Contains(lower, "sushi"):
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"budget_expense","confidence":0.89},"action_mode":{"choice":"auto_file","confidence":0.88},"media_kind":{"choice":"none","confidence":0.95},"has_schedule":{"choice":"no","confidence":0.95}}}`))
			case strings.Contains(lower, "oat milk"):
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"grocery","confidence":0.94},"action_mode":{"choice":"auto_file","confidence":0.94},"media_kind":{"choice":"none","confidence":0.98},"has_schedule":{"choice":"no","confidence":0.98}}}`))
			case strings.Contains(lower, "dentist"):
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"todo_reminder","confidence":0.91},"action_mode":{"choice":"needs_assistant","confidence":0.85},"media_kind":{"choice":"none","confidence":0.95},"has_schedule":{"choice":"yes","confidence":0.93}}}`))
			default:
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"unclear","confidence":0.30},"action_mode":{"choice":"needs_assistant","confidence":0.90},"media_kind":{"choice":"none","confidence":0.9},"has_schedule":{"choice":"no","confidence":0.9}}}`))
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

	// Write inbox notes: media, budget, grocery, scheduled reminder, hold note, and sync-conflict.
	writeInbox := func(name, content string) {
		if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeInbox("dune.md", "Watched dune last night 88/100")
	writeInbox("dinner.md", "Spent $42.50 at Sushi Spot tonight")
	writeInbox("groceries.md", "Need oat milk, eggs, and sourdough")
	writeInbox("dentist.md", "Call dentist tomorrow at 3pm")
	writeInbox("hold.md", "---\ntriage: hold\n---\nStill drafting this thought")
	writeInbox("note.sync-conflict-123.md", "conflict copy")

	count, err := triager.ScanInboxNow(context.Background())
	if err != nil {
		t.Fatalf("ScanInboxNow failed: %v", err)
	}
	if count != 4 {
		t.Fatalf("expected 4 eligible inbox items scanned (excluding hold & sync-conflict), got %d", count)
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

	// 4. Verify Scheduled reminder escalated and stayed in Inbox untouched.
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "dentist.md")); err != nil {
		t.Fatalf("expected escalated dentist.md to remain in Inbox: %v", err)
	}
	runs, _, err := triager.ListRuns(context.Background(), "", 20)
	if err != nil {
		t.Fatal(err)
	}
	var mediaRunID, groceryRunID string
	var sawDentistEscalated bool
	for _, r := range runs {
		switch r.SourcePath {
		case "Inbox/dune.md":
			mediaRunID = r.ID
		case "Inbox/groceries.md":
			groceryRunID = r.ID
		case "Inbox/dentist.md":
			if r.Status == TriageStatusEscalated && r.Reason == "scheduled_reminder" {
				sawDentistEscalated = true
			}
		}
	}
	if !sawDentistEscalated {
		t.Fatalf("expected dentist.md escalated with scheduled_reminder, runs=%+v", runs)
	}

	// 5. Verify SSE stream has events and supports replay from cursor=0.
	rec := httptest.NewRecorder()
	streamCtx, cancelStream := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancelStream()
	req := httptest.NewRequest(http.MethodGet, "/internal/stream/vault-inbox", nil).WithContext(streamCtx)
	triager.StreamHandler().ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "bigboi.vault.inbox.needs_review") {
		t.Fatalf("expected SSE stream to emit bigboi.vault.inbox.needs_review, got:\n%s", rec.Body.String())
	}

	// 6. Verify Undo restores Inbox/dune.md and removes target, and reverts grocery append.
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
			_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"budget_expense","confidence":0.9},"action_mode":{"choice":"auto_file","confidence":0.9},"media_kind":{"choice":"none","confidence":0.9},"has_schedule":{"choice":"no","confidence":0.9}}}`))
			return
		}
		// Budget item missing cost -> must escalate instead of creating invalid $0 item.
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
	// 3. Budget note with missing cost escalates.
	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "coffee.md"), []byte("Bought coffee earlier"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 4. Bare audio file with no sibling md escalates after grace.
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
	if bySource["Inbox/coffee.md"].Status != TriageStatusEscalated || bySource["Inbox/coffee.md"].Reason != "missing_budget_cost" {
		t.Fatalf("expected coffee.md escalated missing_budget_cost, got %+v", bySource["Inbox/coffee.md"])
	}
	if bySource["Inbox/memo.m4a"].Status != TriageStatusEscalated || bySource["Inbox/memo.m4a"].Reason != "untranscribed_audio" {
		t.Fatalf("expected memo.m4a escalated untranscribed_audio, got %+v", bySource["Inbox/memo.m4a"])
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
			_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"personal_note","confidence":0.9},"action_mode":{"choice":"auto_file","confidence":0.9},"media_kind":{"choice":"none","confidence":0.95},"has_schedule":{"choice":"no","confidence":0.95}}}`))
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

	// Retry after backend recovers -> replaces escalated error run with pending_review run.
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
			_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"media_item","confidence":0.95},"action_mode":{"choice":"auto_file","confidence":0.95},"media_kind":{"choice":"Manga","confidence":0.95},"has_schedule":{"choice":"no","confidence":0.95}}}`))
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

func TestInboxTriageProjectOrTripEscalationAndReconcile(t *testing.T) {
	t.Parallel()
	mockOR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"project_or_trip","confidence":0.94},"action_mode":{"choice":"needs_assistant","confidence":0.92},"media_kind":{"choice":"none","confidence":0.95},"has_schedule":{"choice":"yes","confidence":0.88}}}`))
	}))
	defer mockOR.Close()

	_, _, triager, vaultDir, _ := setupTestInboxTriager(t, mockOR.URL+"/api/v1", "auto", "", InboxRoutesConfig{})

	src := filepath.Join(vaultDir, "Inbox", "sample-trip.md")
	if err := os.WriteFile(src, []byte("Planning Sample Trip in October:\n- book flights\n- stay near station\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := triager.ScanInboxNow(context.Background()); err != nil {
		t.Fatal(err)
	}

	runs, _, err := triager.ListRuns(context.Background(), "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Status != TriageStatusEscalated || runs[0].Reason != "trip_or_project_planning" {
		t.Fatalf("expected trip_or_project_planning escalation, got %+v", runs)
	}

	// Simulate manual move or external resolution outside Inbox.
	travelDir := filepath.Join(vaultDir, "Guide", "Travel")
	if err := os.MkdirAll(travelDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(src, filepath.Join(travelDir, "Sample Trip.md")); err != nil {
		t.Fatal(err)
	}

	reconciledRuns, _, err := triager.ListRuns(context.Background(), TriageStatusResolvedExternally, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(reconciledRuns) != 1 || reconciledRuns[0].ID != runs[0].ID || reconciledRuns[0].Status != TriageStatusResolvedExternally {
		t.Fatalf("expected reconciled resolved_externally run, got %+v", reconciledRuns)
	}
}

func TestInboxTriageExecutePlanBundleUndoAndRollback(t *testing.T) {
	t.Parallel()
	mockOR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"project_or_trip","confidence":0.95},"action_mode":{"choice":"needs_assistant","confidence":0.95},"media_kind":{"choice":"none","confidence":0.95},"has_schedule":{"choice":"no","confidence":0.95}}}`))
	}))
	defer mockOR.Close()

	_, store, triager, vaultDir, _ := setupTestInboxTriager(t, mockOR.URL+"/api/v1", "suggest", "", InboxRoutesConfig{})

	todosPath := filepath.Join(vaultDir, "Lists", "Todos.md")
	if err := os.MkdirAll(filepath.Dir(todosPath), 0o755); err != nil {
		t.Fatal(err)
	}
	origTodos := "# Todos\n\n## Travel\n- [ ] Check passport\n\n## Errands\n- [ ] Buy stamps\n"
	if err := os.WriteFile(todosPath, []byte(origTodos), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "trip-dump.md"), []byte("Sample Trip notes + check hotels"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := triager.ScanInboxNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	runs, _, err := triager.ListRuns(context.Background(), TriageStatusEscalated, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("expected 1 escalated run, got %d (err=%v)", len(runs), err)
	}
	runID := runs[0].ID

	// Validation should reject partial bundle if any create_note target collides with an existing note.
	if _, err := triager.ExecutePlan(context.Background(), InboxPlanRequest{
		RunID:   runID,
		Summary: "Should fail upfront",
		Operations: []InboxPlanOperation{
			{Op: "create_note", TargetPath: "Guide/Travel/Should Not Exist.md", Content: "# Temp\n"},
			{Op: "create_note", TargetPath: "Lists/Todos.md", Content: "# Collision\n", Overwrite: false},
		},
	}); err == nil {
		t.Fatal("expected collision validation error")
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Guide", "Travel", "Should Not Exist.md")); !os.IsNotExist(err) {
		t.Fatal("failed validation should never create earlier bundle files")
	}

	// Valid multi-op bundle: Hub note + section append + new log file.
	applied, err := triager.ExecutePlan(context.Background(), InboxPlanRequest{
		RunID:   runID,
		Summary: "Created Sample Trip hub note and added linked travel todo.",
		Operations: []InboxPlanOperation{
			{Op: "create_note", TargetPath: "Guide/Travel/Sample Trip.md", Content: "# Sample Trip\n\n## Itinerary\n- Day 1\n"},
			{Op: "append_section", TargetPath: "Lists/Todos.md", Heading: "## Travel", Content: "- [ ] Research hotels [[Guide/Travel/Sample Trip]]"},
			{Op: "append_lines", TargetPath: "Personal/Notes/Trip Log.md", Content: "- Planned Sample Trip"},
		},
	})
	if err != nil {
		t.Fatalf("ExecutePlan failed: %v", err)
	}
	if applied.Status != TriageStatusApplied || applied.TargetMode != "bundle" || applied.ArchivePath == "" {
		t.Fatalf("unexpected applied run: %+v", applied)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "trip-dump.md")); !os.IsNotExist(err) {
		t.Fatal("expected Inbox/trip-dump.md to be archived")
	}
	todosAfter, err := os.ReadFile(todosPath)
	if err != nil {
		t.Fatal(err)
	}
	wantTodos := "# Todos\n\n## Travel\n- [ ] Check passport\n- [ ] Research hotels [[Guide/Travel/Sample Trip]]\n\n## Errands\n- [ ] Buy stamps\n"
	if string(todosAfter) != wantTodos {
		t.Fatalf("unexpected Lists/Todos.md after append_section:\ngot:\n%s\nwant:\n%s", string(todosAfter), wantTodos)
	}

	// Verify filed stream event emitted.
	streamRecs, _, err := store.ListStreamEventsAfter(context.Background(), 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	foundFiled := false
	for _, rec := range streamRecs {
		if rec.Event.Type == "bigboi.vault.inbox.filed" {
			foundFiled = true
		}
	}
	if !foundFiled {
		t.Fatalf("expected bigboi.vault.inbox.filed stream event, got %+v", streamRecs)
	}

	// Undo reverses all 3 operations and restores Inbox source.
	undone, err := triager.UndoRun(context.Background(), runID)
	if err != nil {
		t.Fatalf("UndoRun failed: %v", err)
	}
	if undone.Status != TriageStatusUndone {
		t.Fatalf("expected undone status, got %q", undone.Status)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Guide", "Travel", "Sample Trip.md")); !os.IsNotExist(err) {
		t.Fatal("expected created hub note deleted on undo")
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Personal", "Notes", "Trip Log.md")); !os.IsNotExist(err) {
		t.Fatal("expected newly created log file deleted on undo")
	}
	todosRestored, err := os.ReadFile(todosPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(todosRestored) != origTodos {
		t.Fatalf("expected Lists/Todos.md restored cleanly:\ngot:\n%s\nwant:\n%s", string(todosRestored), origTodos)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "trip-dump.md")); err != nil {
		t.Fatalf("expected Inbox/trip-dump.md restored: %v", err)
	}
}

func TestInboxTriageCompleteRunAndUndo(t *testing.T) {
	t.Parallel()
	mockOR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"todo_reminder","confidence":0.95},"action_mode":{"choice":"needs_assistant","confidence":0.9},"media_kind":{"choice":"none","confidence":0.95},"has_schedule":{"choice":"yes","confidence":0.96}}}`))
	}))
	defer mockOR.Close()

	_, _, triager, vaultDir, _ := setupTestInboxTriager(t, mockOR.URL+"/api/v1", "auto", "", InboxRoutesConfig{})

	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "dentist.md"), []byte("Dentist appointment Oct 18 2pm"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := triager.ScanInboxNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	runs, _, err := triager.ListRuns(context.Background(), TriageStatusEscalated, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("expected 1 escalated run, got %d (err=%v)", len(runs), err)
	}

	completed, err := triager.CompleteRun(context.Background(), InboxPlanRequest{
		RunID:   runs[0].ID,
		Summary: "Scheduled calendar event for Oct 18 at 14:00",
		ExternalOutputs: []InboxExternalOutput{
			{Kind: "calendar_event", Summary: "Dentist appointment", Ref: "evt-sample-123"},
		},
	})
	if err != nil {
		t.Fatalf("CompleteRun failed: %v", err)
	}
	if completed.Status != TriageStatusApplied || completed.TargetMode != "complete" || !strings.Contains(completed.PreviewContent, "evt-sample-123") {
		t.Fatalf("unexpected completed run: %+v", completed)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "dentist.md")); !os.IsNotExist(err) {
		t.Fatal("expected Inbox/dentist.md archived after CompleteRun")
	}

	undone, err := triager.UndoRun(context.Background(), completed.ID)
	if err != nil || undone.Status != TriageStatusUndone {
		t.Fatalf("UndoRun after CompleteRun failed: run=%+v err=%v", undone, err)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "dentist.md")); err != nil {
		t.Fatalf("expected Inbox/dentist.md restored after UndoRun: %v", err)
	}
}

func TestInboxTriageActionModeGateAndConfidence(t *testing.T) {
	t.Parallel()
	mockOR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/api/alpha/decisions") {
			var req struct {
				State struct {
					Filename string `json:"filename"`
				} `json:"state"`
			}
			_ = json.Unmarshal(body, &req)
			switch req.State.Filename {
			case "clear-media.md":
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"media_item","confidence":0.96},"action_mode":{"choice":"needs_assistant","confidence":0.85},"media_kind":{"choice":"Movies","confidence":0.95},"has_schedule":{"choice":"no","confidence":0.95}}}`))
			case "budget-no-cost.md":
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"budget_expense","confidence":0.92},"action_mode":{"choice":"needs_assistant","confidence":0.85},"media_kind":{"choice":"none","confidence":0.95},"has_schedule":{"choice":"no","confidence":0.95}}}`))
			case "note-weak-assist.md":
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"personal_note","confidence":0.88},"action_mode":{"choice":"needs_assistant","confidence":0.42},"media_kind":{"choice":"none","confidence":0.95},"has_schedule":{"choice":"no","confidence":0.95}}}`))
			case "note-strong-assist.md":
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"personal_note","confidence":0.88},"action_mode":{"choice":"needs_assistant","confidence":0.88},"media_kind":{"choice":"none","confidence":0.95},"has_schedule":{"choice":"no","confidence":0.95}}}`))
			case "mid-media.md":
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"media_item","confidence":0.60},"action_mode":{"choice":"needs_assistant","confidence":0.85},"media_kind":{"choice":"Movies","confidence":0.90},"has_schedule":{"choice":"no","confidence":0.95}}}`))
			default:
				_, _ = w.Write([]byte(`{"answers":{"intent":{"choice":"unclear","confidence":0.30},"action_mode":{"choice":"needs_assistant","confidence":0.90}}}`))
			}
			return
		}

		var req struct {
			Messages []map[string]string `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		userMsg := req.Messages[len(req.Messages)-1]["content"]
		switch {
		case strings.Contains(userMsg, "Route: media"):
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"title\":\"Sample Clear Film\",\"mediaType\":\"Movies\",\"genres\":[\"Action\"],\"started\":true,\"consumed\":true,\"ended\":true,\"rating\":80,\"body\":\"Pretty good 80/100\"}"}}]}`))
		case strings.Contains(userMsg, "Route: budget"):
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"itemName\":\"Coffee\",\"cost\":null,\"effectiveDurationDays\":1,\"budgetCategory\":\"Essentials\"}"}}]}`))
		default:
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"title\":\"Quick Note\",\"tags\":[\"note\"],\"body\":\"Cleaned personal note.\"}"}}]}`))
		}
	}))
	defer mockOR.Close()

	_, _, triager, vaultDir, _ := setupTestInboxTriager(t, mockOR.URL+"/api/v1", "auto", "", InboxRoutesConfig{})

	writeInbox := func(name, content string) {
		if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeInbox("clear-media.md", "Pretty good 80/100")
	writeInbox("budget-no-cost.md", "Bought coffee")
	writeInbox("note-weak-assist.md", "Random thought about architecture")
	writeInbox("note-strong-assist.md", "Please research options and reply")
	writeInbox("mid-media.md", "Maybe a movie or podcast?")

	if _, err := triager.ScanInboxNow(context.Background()); err != nil {
		t.Fatalf("ScanInboxNow failed: %v", err)
	}

	runs, _, err := triager.ListRuns(context.Background(), "", 20)
	if err != nil {
		t.Fatal(err)
	}
	bySource := make(map[string]TriageRun, len(runs))
	for _, r := range runs {
		bySource[r.SourcePath] = r
	}

	// 1. Clear media (96%) with needs_assistant still auto-files into Hall of Media/items and records ActionModeConfidence.
	clearMedia := bySource["Inbox/clear-media.md"]
	if clearMedia.Status != TriageStatusApplied || clearMedia.Route != RouteMedia {
		t.Fatalf("expected clear-media.md applied media, got %+v", clearMedia)
	}
	if !strings.Contains(clearMedia.JevJSON, `"actionModeConfidence":0.85`) {
		t.Fatalf("expected actionModeConfidence in JevJSON, got %s", clearMedia.JevJSON)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Hall of Media", "items", "Sample Clear Film.md")); err != nil {
		t.Fatalf("expected auto-filed media note: %v", err)
	}

	// 2. Clear budget (92%) with needs_assistant reaches Stage 2 and escalates on missing_budget_cost.
	budgetRun := bySource["Inbox/budget-no-cost.md"]
	if budgetRun.Status != TriageStatusEscalated || budgetRun.Reason != "missing_budget_cost" {
		t.Fatalf("expected budget-no-cost.md escalated missing_budget_cost, got %+v", budgetRun)
	}

	// 3a. Personal note with weak needs_assistant (0.42 < 0.65) does not escalate and auto-files.
	weakNote := bySource["Inbox/note-weak-assist.md"]
	if weakNote.Status != TriageStatusApplied || weakNote.Route != RouteNote {
		t.Fatalf("expected note-weak-assist.md applied note, got %+v", weakNote)
	}

	// 3b. Personal note with strong needs_assistant (0.88 >= 0.65) escalates with assistant_requested.
	strongNote := bySource["Inbox/note-strong-assist.md"]
	if strongNote.Status != TriageStatusEscalated || strongNote.Reason != "assistant_requested" {
		t.Fatalf("expected note-strong-assist.md escalated assistant_requested, got %+v", strongNote)
	}

	// 4. Mid-confidence media (0.60 < 0.75) with confident needs_assistant still escalates with assistant_requested.
	midMedia := bySource["Inbox/mid-media.md"]
	if midMedia.Status != TriageStatusEscalated || midMedia.Reason != "assistant_requested" {
		t.Fatalf("expected mid-media.md escalated assistant_requested, got %+v", midMedia)
	}
}
