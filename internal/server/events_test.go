package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/ingest"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/store"
)

type spyAppSyncPublisher struct {
	mu       sync.Mutex
	channels []string
	events   []any
	notified chan struct{}
}

func (s *spyAppSyncPublisher) Publish(_ context.Context, channel string, event any) error {
	s.mu.Lock()
	s.channels = append(s.channels, channel)
	s.events = append(s.events, event)
	s.mu.Unlock()
	if s.notified != nil {
		select {
		case s.notified <- struct{}{}:
		default:
		}
	}
	return nil
}

func (s *spyAppSyncPublisher) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.channels)
}

func (s *spyAppSyncPublisher) waitCount(t *testing.T, want int) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for s.count() < want {
		select {
		case <-s.notified:
		case <-deadline.C:
			t.Fatalf("timed out waiting for AppSync count=%d (got %d)", want, s.count())
		}
	}
}

func TestEventPipelineRoutesRulesAppSyncAndBlueskyPull(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	bskySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"feed": [{
				"post": {
					"uri": "at://did:plc:abc/app.bsky.feed.post/3kpost1",
					"cid": "cid1",
					"indexedAt": "2026-12-10T09:00:00Z",
					"author": {"handle": "example.bsky.social"},
					"record": {"text": "Hello from Bluesky", "createdAt": "2026-12-10T09:00:00Z"}
				}
			}]
		}`))
	}))
	defer bskySrv.Close()

	appSyncSpy := &spyAppSyncPublisher{notified: make(chan struct{}, 16)}
	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		BlueskyHandle:  "example.bsky.social",
		BlueskyBaseURL: bskySrv.URL,
		PublishConfig: publish.Config{
			AppSync: appSyncSpy,
		},
	})

	// 1. Create an auto_public rule for bluesky.* and an ignore rule for noisy pings.
	recRule := httptest.NewRecorder()
	h.ServeHTTP(recRule, httptest.NewRequest(http.MethodPost, "/api/event-rules", strings.NewReader(`{
		"id":"rule-bsky",
		"name":"Auto Publish Bluesky",
		"enabled":true,
		"source":"bluesky",
		"typePattern":"bluesky.*",
		"action":"auto_public",
		"priority":50
	}`)))
	if recRule.Code != http.StatusCreated {
		t.Fatalf("POST /api/event-rules failed: %d %s", recRule.Code, recRule.Body.String())
	}

	// 2. Receive matching public event -> stored as public + live-published to AppSync.
	recPub := httptest.NewRecorder()
	h.ServeHTTP(recPub, httptest.NewRequest(http.MethodPost, "/internal/fleet-events", strings.NewReader(`{
		"id":101,
		"type":"bluesky.post",
		"source":"bluesky",
		"title":"Hello from Bluesky",
		"created_at":"2026-12-10T09:00:00Z",
		"payload":{"url":"https://bsky.app/profile/example.bsky.social/post/3kpost1"}
	}`)))
	if recPub.Code != http.StatusOK || !strings.Contains(recPub.Body.String(), `"livePublished":true`) {
		t.Fatalf("expected livePublished auto_public response, got %d %s", recPub.Code, recPub.Body.String())
	}
	if len(appSyncSpy.channels) != 1 || appSyncSpy.channels[0] != "/public/events" {
		t.Fatalf("expected 1 AppSync publish on /public/events, got %+v", appSyncSpy.channels)
	}

	// 3. Receive private repo release -> stored in private_review (not public, no AppSync).
	recPriv := httptest.NewRecorder()
	h.ServeHTTP(recPriv, httptest.NewRequest(http.MethodPost, "/internal/fleet-events", strings.NewReader(`{
		"id":102,
		"type":"github.release.published",
		"source":"github",
		"title":"Private Tool v0.1.0",
		"created_at":"2026-12-10T09:05:00Z",
		"payload":{"repo":"example-user/private-tool","repo_private":true}
	}`)))
	if recPriv.Code != http.StatusOK || !strings.Contains(recPriv.Body.String(), `"action":"private_review"`) {
		t.Fatalf("expected private_review response, got %d %s", recPriv.Code, recPriv.Body.String())
	}
	if appSyncSpy.count() != 1 {
		t.Fatalf("private_review event must not publish to AppSync")
	}

	// 4. List events and promote private event -> triggers second AppSync publish.
	recList := httptest.NewRecorder()
	h.ServeHTTP(recList, httptest.NewRequest(http.MethodGet, "/api/events?public=false", nil))
	if recList.Code != http.StatusOK {
		t.Fatalf("GET /api/events failed: %d %s", recList.Code, recList.Body.String())
	}
	var listOut struct {
		Events []model.Event `json:"events"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &listOut); err != nil || len(listOut.Events) != 1 {
		t.Fatalf("expected 1 private review event, got %+v err=%v", listOut.Events, err)
	}
	privID := listOut.Events[0].ID

	recPatch := httptest.NewRecorder()
	h.ServeHTTP(recPatch, httptest.NewRequest(http.MethodPatch, "/api/events/"+privID, strings.NewReader(`{"public":true}`)))
	if recPatch.Code != http.StatusOK || appSyncSpy.count() != 2 {
		t.Fatalf("expected promote PATCH to trigger AppSync publish, code=%d channels=%d body=%s", recPatch.Code, appSyncSpy.count(), recPatch.Body.String())
	}

	// 5. Pull Bluesky plugin_pull endpoint.
	recBsky := httptest.NewRecorder()
	h.ServeHTTP(recBsky, httptest.NewRequest(http.MethodPost, "/internal/pull/bluesky", strings.NewReader(`{}`)))
	if recBsky.Code != http.StatusOK {
		t.Fatalf("POST /internal/pull/bluesky failed: %d %s", recBsky.Code, recBsky.Body.String())
	}
	var pullOut ingest.BlueskyPullResponse
	if err := json.Unmarshal(recBsky.Body.Bytes(), &pullOut); err != nil || len(pullOut.Events) != 1 {
		t.Fatalf("expected 1 bluesky pull item, got %+v err=%v", pullOut, err)
	}
	if !strings.Contains(recBsky.Body.String(), `"events":[`) || !strings.Contains(recBsky.Body.String(), `"type":"bluesky.post"`) {
		t.Fatalf("expected canonical events envelope and type field in JSON, got %s", recBsky.Body.String())
	}

	// 6. Delete event and rule.
	recDelEv := httptest.NewRecorder()
	h.ServeHTTP(recDelEv, httptest.NewRequest(http.MethodDelete, "/api/events/"+privID, nil))
	if recDelEv.Code != http.StatusOK {
		t.Fatalf("DELETE /api/events failed: %d", recDelEv.Code)
	}
	recDelRule := httptest.NewRecorder()
	h.ServeHTTP(recDelRule, httptest.NewRequest(http.MethodDelete, "/api/event-rules/rule-bsky", nil))
	if recDelRule.Code != http.StatusOK {
		t.Fatalf("DELETE /api/event-rules failed: %d", recDelRule.Code)
	}
	rules, err := repo.ListEventRules(ctx)
	if err != nil || len(rules) != 0 {
		t.Fatalf("expected 0 remaining rules, got %+v err=%v", rules, err)
	}

	// 7. Reject invalid regex rule with 400 Bad Request.
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, httptest.NewRequest(http.MethodPost, "/api/event-rules", strings.NewReader(`{
		"name":"Broken Regex",
		"enabled":true,
		"matchMode":"regex",
		"typePattern":"[broken",
		"action":"auto_public"
	}`)))
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid regex rule, got %d %s", recBad.Code, recBad.Body.String())
	}

	// 8. Re-apply regex rules across stored events (promote matching public-repo PR merge, ignore push).
	if _, err := repo.UpsertEvent(ctx, model.Event{
		ID:        "evt-pr-1",
		Kind:      "github.pr.merged",
		RawType:   "github.pr.merged",
		Source:    "example-user/extra-repo",
		Repo:      "example-user/extra-repo",
		Title:     "Merge regex rule support",
		Public:    false,
		Timestamp: "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertEvent(ctx, model.Event{
		ID:        "evt-push-1",
		Kind:      "github.push",
		RawType:   "github.push",
		Source:    "example-user/extra-repo",
		Repo:      "example-user/extra-repo",
		Title:     "Direct push commit",
		Public:    false,
		Timestamp: "2026-12-10T10:01:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	recIgnore := httptest.NewRecorder()
	h.ServeHTTP(recIgnore, httptest.NewRequest(http.MethodPost, "/api/event-rules?reapply=true", strings.NewReader(`{
		"id":"rule-ignore-push",
		"name":"Ignore Pushes",
		"enabled":true,
		"matchMode":"regex",
		"typePattern":"^github\\.push$",
		"action":"ignore",
		"priority":90
	}`)))
	if recIgnore.Code != http.StatusCreated || !strings.Contains(recIgnore.Body.String(), `"deleted":1`) {
		t.Fatalf("expected ?reapply=true to delete matching push event, got %d %s", recIgnore.Code, recIgnore.Body.String())
	}

	recAutoPR := httptest.NewRecorder()
	h.ServeHTTP(recAutoPR, httptest.NewRequest(http.MethodPost, "/api/event-rules", strings.NewReader(`{
		"id":"rule-auto-pr",
		"name":"Auto Merged PRs",
		"enabled":true,
		"matchMode":"regex",
		"typePattern":"^github\\.pr\\.merged$",
		"action":"auto_public",
		"priority":80
	}`)))
	if recAutoPR.Code != http.StatusCreated {
		t.Fatalf("POST /api/event-rules failed: %d %s", recAutoPR.Code, recAutoPR.Body.String())
	}

	recReapply := httptest.NewRecorder()
	h.ServeHTTP(recReapply, httptest.NewRequest(http.MethodPost, "/api/event-rules/reapply", nil))
	if recReapply.Code != http.StatusOK || !strings.Contains(recReapply.Body.String(), `"promoted":1`) {
		t.Fatalf("expected POST /api/event-rules/reapply to promote PR event, got %d %s", recReapply.Code, recReapply.Body.String())
	}
	if !strings.Contains(recReapply.Body.String(), `"events":[`) ||
		!strings.Contains(recReapply.Body.String(), `"rules":[`) ||
		!strings.Contains(recReapply.Body.String(), `"publicEvents":[`) ||
		!strings.Contains(recReapply.Body.String(), `"displayLabel":"Shipped"`) {
		t.Fatalf("expected inline events, rules, and formatted publicEvents in reapply response, got %s", recReapply.Body.String())
	}
	appSyncSpy.waitCount(t, 3)

	// 9. Immediate Event -> Thought promotion (both manual endpoint and rule auto-promotion).
	recPromoteThought := httptest.NewRecorder()
	h.ServeHTTP(recPromoteThought, httptest.NewRequest(http.MethodPost, "/api/events/evt-pr-1/promote-thought", nil))
	if recPromoteThought.Code != http.StatusOK || !strings.Contains(recPromoteThought.Body.String(), `"kind":"thought"`) || !strings.Contains(recPromoteThought.Body.String(), `"publish":true`) {
		t.Fatalf("POST /api/events/evt-pr-1/promote-thought failed: %d %s", recPromoteThought.Code, recPromoteThought.Body.String())
	}

	// Idempotent repeat does not duplicate posts.
	recPromoteRepeat := httptest.NewRecorder()
	h.ServeHTTP(recPromoteRepeat, httptest.NewRequest(http.MethodPost, "/api/events/evt-pr-1/promote-thought", nil))
	if recPromoteRepeat.Code != http.StatusOK {
		t.Fatalf("repeat promote-thought failed: %d %s", recPromoteRepeat.Code, recPromoteRepeat.Body.String())
	}

	// Create a rule with promoteToThought: true for Bluesky events.
	recThoughtRule := httptest.NewRecorder()
	h.ServeHTTP(recThoughtRule, httptest.NewRequest(http.MethodPost, "/api/event-rules", strings.NewReader(`{
		"id":"rule-bsky-thought",
		"name":"Bluesky to Thought",
		"enabled":true,
		"matchMode":"regex",
		"typePattern":"^bluesky\\.post$",
		"action":"auto_public",
		"promoteToThought":true,
		"priority":95
	}`)))
	if recThoughtRule.Code != http.StatusCreated {
		t.Fatalf("POST bluesky thought rule failed: %d %s", recThoughtRule.Code, recThoughtRule.Body.String())
	}

	recBskyEv := httptest.NewRecorder()
	h.ServeHTTP(recBskyEv, httptest.NewRequest(http.MethodPost, "/internal/fleet-events", strings.NewReader(`{
		"id":205,
		"type":"bluesky.post",
		"source":"bluesky",
		"title":"Thinking out loud on Bluesky",
		"summary":"Thinking out loud on Bluesky — full thread text",
		"created_at":"2026-12-10T11:00:00Z",
		"payload":{"url":"https://bsky.app/profile/example.bsky.social/post/3kthought"}
	}`)))
	if recBskyEv.Code != http.StatusOK || !strings.Contains(recBskyEv.Body.String(), `"promotedPostId":"post-evt-`) {
		t.Fatalf("expected auto-promoted thought post ID from bluesky rule, got %d %s", recBskyEv.Code, recBskyEv.Body.String())
	}

	posts, err := repo.ListPosts(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	foundThought := false
	for _, p := range posts {
		if p.Kind == "thought" && p.Source == "bluesky" && p.Published && strings.Contains(p.Body, "full thread text") {
			foundThought = true
		}
	}
	if !foundThought {
		t.Fatalf("expected auto-promoted published bluesky thought in posts, got %+v", posts)
	}
}
