package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/fleetassistant"
	"github.com/bdatdo0601/big-boi/internal/ingest"
	"github.com/bdatdo0601/big-boi/internal/media"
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

func newLocalJSONPost(path, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	return req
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
	h.ServeHTTP(recPub, newLocalJSONPost("/internal/fleet-events", `{
		"id":101,
		"type":"bluesky.post",
		"source":"bluesky",
		"title":"Hello from Bluesky",
		"created_at":"2026-12-10T09:00:00Z",
		"payload":{"url":"https://bsky.app/profile/example.bsky.social/post/3kpost1"}
	}`))
	if recPub.Code != http.StatusOK || !strings.Contains(recPub.Body.String(), `"livePublished":true`) {
		t.Fatalf("expected livePublished auto_public response, got %d %s", recPub.Code, recPub.Body.String())
	}
	if len(appSyncSpy.channels) != 1 || appSyncSpy.channels[0] != "/public/events" {
		t.Fatalf("expected 1 AppSync publish on /public/events, got %+v", appSyncSpy.channels)
	}

	// 3. Receive private repo release -> stored in private_review (not public, no AppSync).
	recPriv := httptest.NewRecorder()
	h.ServeHTTP(recPriv, newLocalJSONPost("/internal/fleet-events", `{
		"id":102,
		"type":"github.release.published",
		"source":"github",
		"title":"Private Tool v0.1.0",
		"created_at":"2026-12-10T09:05:00Z",
		"payload":{"repo":"example-user/private-tool","repo_private":true}
	}`))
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
	h.ServeHTTP(recBsky, newLocalJSONPost("/internal/pull/bluesky", `{}`))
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

	// 6. Delete public event (emits AppSync public.event.removed) and delete rule.
	recDelEv := httptest.NewRecorder()
	h.ServeHTTP(recDelEv, httptest.NewRequest(http.MethodDelete, "/api/events/"+privID, nil))
	if recDelEv.Code != http.StatusOK {
		t.Fatalf("DELETE /api/events failed: %d", recDelEv.Code)
	}
	appSyncSpy.waitCount(t, 3)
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
	h.ServeHTTP(recBskyEv, newLocalJSONPost("/internal/fleet-events", `{
		"id":205,
		"type":"bluesky.post",
		"source":"bluesky",
		"title":"Thinking out loud on Bluesky",
		"summary":"Thinking out loud on Bluesky — full thread text",
		"created_at":"2026-12-10T11:00:00Z",
		"payload":{"url":"https://bsky.app/profile/example.bsky.social/post/3kthought"}
	}`))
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

type spyLiveS3Sync struct {
	mu      sync.Mutex
	objects map[string][]byte
	notified chan struct{}
}

func (s *spyLiveS3Sync) SyncDirectory(_ context.Context, _, _ string) (publish.SiteSyncResult, error) {
	return publish.SiteSyncResult{}, nil
}

func (s *spyLiveS3Sync) PutObject(_ context.Context, _, key, _, _ string, data []byte) error {
	s.mu.Lock()
	if s.objects == nil {
		s.objects = make(map[string][]byte)
	}
	cp := append([]byte(nil), data...)
	s.objects[key] = cp
	s.mu.Unlock()
	if s.notified != nil {
		select {
		case s.notified <- struct{}{}:
		default:
		}
	}
	return nil
}

func (s *spyLiveS3Sync) waitKey(t *testing.T, key string) []byte {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		val, ok := s.objects[key]
		s.mu.Unlock()
		if ok {
			return val
		}
		select {
		case <-s.notified:
		case <-deadline.C:
			t.Fatalf("timed out waiting for S3 PutObject key %q", key)
		}
	}
}

func TestStreamWebhookLiveS3SyncProxyAndBlueskyDiagnostics(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	bskySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"feed": [{
				"post": {
					"uri": "at://did:plc:abc/app.bsky.feed.post/3kdiag1",
					"cid": "ciddiag1",
					"indexedAt": "2026-12-10T12:00:00Z",
					"author": {"handle": "diag.bsky.social"},
					"record": {"text": "Diagnostic Bluesky post", "createdAt": "2026-12-10T12:00:00Z"}
				}
			}]
		}`))
	}))
	defer bskySrv.Close()

	// 1. Offline / local mode fallback when FleetAssistant is nil.
	offlineHandler := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
	})
	recOffline := httptest.NewRecorder()
	offlineHandler.ServeHTTP(recOffline, httptest.NewRequest(http.MethodGet, "/api/event-stream", nil))
	if recOffline.Code != http.StatusOK || !strings.Contains(recOffline.Body.String(), `"available":false`) {
		t.Fatalf("expected offline available:false response, got %d %s", recOffline.Code, recOffline.Body.String())
	}

	// 2. Connected Fleet mock + Live S3 PutObject + AppSync spy.
	var fleetCalls []string
	var fleetMu sync.Mutex
	fleetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fleetMu.Lock()
		fleetCalls = append(fleetCalls, r.Method+" "+r.URL.RequestURI())
		fleetMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/plugins/big-boi/event-stream":
			_, _ = w.Write([]byte(`{"plugin":"big-boi","config":{"exclude_private":true,"rules":[]},"has_override":false,"items":[]}`))
		case r.Method == http.MethodPut && r.URL.Path == "/v1/plugins/big-boi/event-stream":
			_, _ = w.Write([]byte(`{"plugin":"big-boi","has_override":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/plugins/big-boi/event-stream/preview":
			_, _ = w.Write([]byte(`{"evaluated":12,"projected":2,"items":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/assistant/status":
			_, _ = w.Write([]byte(`{"inbox":{"enabled":true,"pull_statuses":[{"name":"bluesky","kind":"plugin_pull","interval_minutes":5,"last_item_count":1,"cursor":"cur-1"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/pull-sources/bluesky/trigger":
			_, _ = w.Write([]byte(`{"ok":true,"fetched":1,"ingested":1}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	defer fleetSrv.Close()

	appSyncSpy := &spyAppSyncPublisher{notified: make(chan struct{}, 16)}
	s3Spy := &spyLiveS3Sync{notified: make(chan struct{}, 16)}
	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		BlueskyHandle:  "diag.bsky.social",
		BlueskyBaseURL: bskySrv.URL,
		FleetAssistant: fleetassistant.NewClient(fleetSrv.URL, "adm-token"),
		PublishConfig: publish.Config{
			SiteBucket: "test-public-bucket",
			S3Sync:     s3Spy,
			AppSync:    appSyncSpy,
		},
	})

	// Upsert Fleet StreamWebhookPayload with display metadata, bullets, and count.
	upsertBody := `{
		"op": "upsert",
		"plugin": "big-boi",
		"stream_item": {
			"id": "stream-digest-1",
			"kind": "code",
			"rawType": "github.pr.merged",
			"displayLabel": "Shipped Digest",
			"displaySource": "GitHub",
			"source": "github",
			"repo": "bdatdo0601/big-boi",
			"title": "Merged 2 PRs in big-boi",
			"summary": "Live stream + expr filter",
			"bullets": ["Add expr engine", "Add AppSync delete push"],
			"count": 2,
			"url": "https://github.com/bdatdo0601/big-boi/pulls",
			"ruleId": "public-github-pr-merged",
			"fleetEventId": 9001,
			"timestamp": "2026-12-10T12:10:00Z"
		}
	}`
	recUpsert := httptest.NewRecorder()
	h.ServeHTTP(recUpsert, newLocalJSONPost("/internal/fleet-events", upsertBody))
	if recUpsert.Code != http.StatusOK || !strings.Contains(recUpsert.Body.String(), `"livePublished":true`) {
		t.Fatalf("stream upsert failed: %d %s", recUpsert.Code, recUpsert.Body.String())
	}
	appSyncSpy.waitCount(t, 1)

	stored, err := repo.GetEvent(ctx, "stream-digest-1")
	if err != nil || stored == nil || stored.DisplayLabel != "Shipped Digest" || len(stored.Bullets) != 2 || stored.Count != 2 {
		t.Fatalf("unexpected stored stream event: %+v err=%v", stored, err)
	}

	page0 := s3Spy.waitKey(t, "data/events/page-0.json")
	if !bytes.Contains(page0, []byte(`"Shipped Digest"`)) || !bytes.Contains(page0, []byte(`"Add AppSync delete push"`)) {
		t.Fatalf("expected live S3 page-0.json to include formatted digest event, got %s", string(page0))
	}

	// Demote via PATCH /api/events/{id} -> emits public.event.removed.
	recDemote := httptest.NewRecorder()
	h.ServeHTTP(recDemote, httptest.NewRequest(http.MethodPatch, "/api/events/stream-digest-1", strings.NewReader(`{"public":false}`)))
	if recDemote.Code != http.StatusOK {
		t.Fatalf("demote PATCH failed: %d %s", recDemote.Code, recDemote.Body.String())
	}
	appSyncSpy.waitCount(t, 2)

	// Restore via PATCH public=true and delete via StreamWebhookPayload op="delete" -> emits public.event and then public.event.removed.
	recReup := httptest.NewRecorder()
	h.ServeHTTP(recReup, httptest.NewRequest(http.MethodPatch, "/api/events/stream-digest-1", strings.NewReader(`{"public":true}`)))
	if recReup.Code != http.StatusOK {
		t.Fatalf("re-promote PATCH failed: %d", recReup.Code)
	}
	appSyncSpy.waitCount(t, 3)

	recDel := httptest.NewRecorder()
	h.ServeHTTP(recDel, newLocalJSONPost("/internal/fleet-events", `{"op":"delete","plugin":"big-boi","item_id":"stream-digest-1"}`))
	if recDel.Code != http.StatusOK || !strings.Contains(recDel.Body.String(), `"deleted":true`) {
		t.Fatalf("stream delete failed: %d %s", recDel.Code, recDel.Body.String())
	}
	appSyncSpy.waitCount(t, 4)
	lastPayload, _ := json.Marshal(appSyncSpy.events[3])
	if !strings.Contains(string(lastPayload), `"kind":"public.event.removed"`) || !strings.Contains(string(lastPayload), `"id":"stream-digest-1"`) {
		t.Fatalf("expected AppSync public.event.removed payload, got %s", string(lastPayload))
	}

	// Proxy routes: GET /api/event-stream, PUT /api/event-stream?replay=true, POST /api/event-stream/preview.
	recStreamGet := httptest.NewRecorder()
	h.ServeHTTP(recStreamGet, httptest.NewRequest(http.MethodGet, "/api/event-stream", nil))
	if recStreamGet.Code != http.StatusOK || !strings.Contains(recStreamGet.Body.String(), `"available":true`) {
		t.Fatalf("GET /api/event-stream failed: %d %s", recStreamGet.Code, recStreamGet.Body.String())
	}
	recStreamPut := httptest.NewRecorder()
	h.ServeHTTP(recStreamPut, httptest.NewRequest(http.MethodPut, "/api/event-stream?replay=true", strings.NewReader(`{"rules":[]}`)))
	if recStreamPut.Code != http.StatusOK || !strings.Contains(recStreamPut.Body.String(), `"has_override":true`) {
		t.Fatalf("PUT /api/event-stream failed: %d %s", recStreamPut.Code, recStreamPut.Body.String())
	}
	recStreamPreview := httptest.NewRecorder()
	h.ServeHTTP(recStreamPreview, httptest.NewRequest(http.MethodPost, "/api/event-stream/preview", strings.NewReader(`{"rules":[]}`)))
	if recStreamPreview.Code != http.StatusOK || !strings.Contains(recStreamPreview.Body.String(), `"evaluated":12`) {
		t.Fatalf("POST /api/event-stream/preview failed: %d %s", recStreamPreview.Code, recStreamPreview.Body.String())
	}

	// Bluesky status and manual trigger endpoints.
	recBskyStatus := httptest.NewRecorder()
	h.ServeHTTP(recBskyStatus, httptest.NewRequest(http.MethodGet, "/api/events/bluesky/status", nil))
	if recBskyStatus.Code != http.StatusOK ||
		!strings.Contains(recBskyStatus.Body.String(), `"handle":"diag.bsky.social"`) ||
		!strings.Contains(recBskyStatus.Body.String(), `"cursor":"cur-1"`) {
		t.Fatalf("GET /api/events/bluesky/status failed: %d %s", recBskyStatus.Code, recBskyStatus.Body.String())
	}

	recBskyPull := httptest.NewRecorder()
	h.ServeHTTP(recBskyPull, httptest.NewRequest(http.MethodPost, "/api/events/bluesky/pull", nil))
	if recBskyPull.Code != http.StatusOK ||
		!strings.Contains(recBskyPull.Body.String(), `"directCount":1`) ||
		!strings.Contains(recBskyPull.Body.String(), `"fleetTriggered":true`) {
		t.Fatalf("POST /api/events/bluesky/pull failed: %d %s", recBskyPull.Code, recBskyPull.Body.String())
	}
}

func TestStreamWebhookPromoteThoughtTag(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
	})

	payload := `{
		"op": "upsert",
		"plugin": "big-boi",
		"stream_item": {
			"id": "stream-bsky-thought-1",
			"kind": "post",
			"rawType": "bluesky.post",
			"displayLabel": "Post",
			"displaySource": "Bluesky",
			"source": "bluesky",
			"title": "Short note from Bluesky",
			"summary": "Short note from Bluesky with full detail",
			"url": "https://bsky.app/profile/diag.bsky.social/post/3ktag",
			"tags": ["bluesky", "promote:thought"],
			"ruleId": "public-bluesky-post",
			"fleetEventId": 9002,
			"timestamp": "2026-12-10T12:20:00Z"
		}
	}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalJSONPost("/internal/fleet-events", payload))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"promotedPostId":"post-evt-`) {
		t.Fatalf("expected auto-promoted thought from promote:thought tag, got %d %s", rec.Code, rec.Body.String())
	}

	ev, err := repo.GetEvent(ctx, "stream-bsky-thought-1")
	if err != nil || ev == nil {
		t.Fatalf("expected stored stream event, got %+v err=%v", ev, err)
	}
	for _, tag := range ev.Tags {
		if tag == promoteThoughtStreamTag {
			t.Fatalf("internal control tag %q leaked into stored event tags: %+v", promoteThoughtStreamTag, ev.Tags)
		}
	}
	if len(ev.Tags) != 1 || ev.Tags[0] != "bluesky" {
		t.Fatalf("expected remaining public tag [bluesky], got %+v", ev.Tags)
	}

	posts, err := repo.ListPosts(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range posts {
		if p.Kind == "thought" && p.Source == "bluesky" && p.Published && strings.Contains(p.Body, "full detail") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected published bluesky thought post, got %+v", posts)
	}
}

func TestEventStreamProxyReturnsAvailableFalseOnUpstreamError(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	fleet404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"endpoint not found"}`))
	}))
	defer fleet404.Close()

	h := NewHandler(Config{
		Repo: store.NewRepository(st),
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		FleetAssistant: fleetassistant.NewClient(fleet404.URL, "adm-token"),
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/event-stream", nil))
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"available":false`) ||
		!strings.Contains(rec.Body.String(), `"Fleet HTTP 404: endpoint not found"`) {
		t.Fatalf("expected 200 available:false fallback on upstream 404, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestValidateStreamExprAndEndpoint(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	h := NewHandler(Config{
		Repo: store.NewRepository(st),
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
	})

	cases := []struct {
		name     string
		body     string
		wantOK   bool
		wantHint string
	}{
		{
			name:   "valid boolean expression",
			body:   `{"expr":"type == 'bluesky.post' && !repo_private"}`,
			wantOK: true,
		},
		{
			name:     "invalid single-quote backslash escape",
			body:     `{"expr":"actor matches '(?i)\\[bot\\]'"}`,
			wantOK:   false,
			wantHint: "Use backticks",
		},
		{
			name:   "valid backtick raw string regex",
			body:   "{\"expr\":\"actor matches `(?i)\\\\[bot\\\\]`\"}",
			wantOK: true,
		},
		{
			name:     "unknown field name",
			body:     `{"expr":"unknown_col == 'x'"}`,
			wantOK:   false,
			wantHint: "Available fields:",
		},
		{
			name:   "non-boolean result",
			body:   `{"expr":"type"}`,
			wantOK: false,
		},
		{
			name:   "invalid until timestamp",
			body:   `{"expr":"type == 'bluesky.post'","until":"not-a-timestamp"}`,
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/event-stream/validate", strings.NewReader(tc.body)))
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d %s", rec.Code, rec.Body.String())
			}
			var out struct {
				Valid bool   `json:"valid"`
				Error string `json:"error"`
				Hint  string `json:"hint"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if out.Valid != tc.wantOK {
				t.Fatalf("valid=%v want=%v (error=%q hint=%q)", out.Valid, tc.wantOK, out.Error, out.Hint)
			}
			if tc.wantHint != "" && !strings.Contains(out.Hint, tc.wantHint) {
				t.Fatalf("expected hint containing %q, got %q", tc.wantHint, out.Hint)
			}
		})
	}
}

func TestManifestStreamExprsValid(t *testing.T) {
	manifestPath := filepath.Join("..", "..", "fleet-plugin", "manifest.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var doc struct {
		Events struct {
			Stream struct {
				Rules []struct {
					ID   string `json:"id"`
					Expr string `json:"expr"`
				} `json:"rules"`
				Mutes []struct {
					ID   string `json:"id"`
					Expr string `json:"expr"`
				} `json:"mutes"`
			} `json:"stream"`
		} `json:"events"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if len(doc.Events.Stream.Rules) == 0 {
		t.Fatal("expected at least 1 stream rule in manifest")
	}
	for _, r := range doc.Events.Stream.Rules {
		if err := ValidateStreamExpr(r.Expr); err != nil {
			t.Fatalf("manifest rule %q expr %q failed validation: %v", r.ID, r.Expr, err)
		}
	}
	for _, m := range doc.Events.Stream.Mutes {
		if err := ValidateStreamExpr(m.Expr); err != nil {
			t.Fatalf("manifest mute %q expr %q failed validation: %v", m.ID, m.Expr, err)
		}
	}
}

type spyFleetEmitter struct {
	mu     sync.Mutex
	events []publish.FleetEventEnvelope
}

func (s *spyFleetEmitter) Emit(_ context.Context, evt publish.FleetEventEnvelope) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, evt)
	return nil
}

func (s *spyFleetEmitter) types() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.events))
	for _, ev := range s.events {
		out = append(out, ev.Type)
	}
	return out
}

func TestEventCatalogAndOutboundEmitToggle(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	tmpDir := t.TempDir()
	emitter := &spyFleetEmitter{}
	h := NewHandler(Config{
		Repo:    store.NewRepository(st),
		DataDir: tmpDir,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		FleetEmitter: emitter,
	})

	// 1. Catalog exposes outbound events and grouped knownTypes (including zero-count & bigboi.* types).
	recCat := httptest.NewRecorder()
	h.ServeHTTP(recCat, httptest.NewRequest(http.MethodGet, "/api/event-stream/catalog", nil))
	if recCat.Code != http.StatusOK ||
		!strings.Contains(recCat.Body.String(), `"bigboi.post.published"`) ||
		!strings.Contains(recCat.Body.String(), `"bigboi.github.pr.merged"`) ||
		strings.Contains(recCat.Body.String(), `"github.pr.merged"`) ||
		!strings.Contains(recCat.Body.String(), `"bluesky.post"`) ||
		!strings.Contains(recCat.Body.String(), `"x.post"`) {
		t.Fatalf("GET /api/event-stream/catalog unexpected response: %d %s", recCat.Code, recCat.Body.String())
	}

	// 2. Publishing a post emits bigboi.post.published while enabled.
	recPost1 := httptest.NewRecorder()
	h.ServeHTTP(recPost1, httptest.NewRequest(http.MethodPost, "/api/posts", strings.NewReader(`{
		"title":"Enabled Post",
		"kind":"article",
		"publish":true,
		"bodyMdx":"Hello world"
	}`)))
	if recPost1.Code != http.StatusCreated {
		t.Fatalf("POST /api/posts failed: %d %s", recPost1.Code, recPost1.Body.String())
	}
	if types := emitter.types(); len(types) != 1 || types[0] != "bigboi.post.published" {
		t.Fatalf("expected [bigboi.post.published], got %+v", types)
	}

	// 3. Disable bigboi.post.published via PUT /api/event-stream/outbound.
	recToggle := httptest.NewRecorder()
	h.ServeHTTP(recToggle, httptest.NewRequest(http.MethodPut, "/api/event-stream/outbound", strings.NewReader(`{
		"enabled":{"bigboi.post.published":false}
	}`)))
	if recToggle.Code != http.StatusOK || !strings.Contains(recToggle.Body.String(), `"type":"bigboi.post.published"`) {
		t.Fatalf("PUT /api/event-stream/outbound failed: %d %s", recToggle.Code, recToggle.Body.String())
	}

	// 4. Subsequent blog post is suppressed, while thought post and public reference still emit.
	recPost2 := httptest.NewRecorder()
	h.ServeHTTP(recPost2, httptest.NewRequest(http.MethodPost, "/api/posts", strings.NewReader(`{
		"title":"Suppressed Post",
		"kind":"article",
		"publish":true,
		"bodyMdx":"Muted"
	}`)))
	if recPost2.Code != http.StatusCreated {
		t.Fatalf("POST /api/posts failed: %d", recPost2.Code)
	}

	recThought := httptest.NewRecorder()
	h.ServeHTTP(recThought, httptest.NewRequest(http.MethodPost, "/api/posts", strings.NewReader(`{
		"title":"Allowed Thought",
		"kind":"thought",
		"publish":true,
		"bodyMdx":"Quick note"
	}`)))
	if recThought.Code != http.StatusCreated {
		t.Fatalf("POST thought failed: %d", recThought.Code)
	}

	recRef := httptest.NewRecorder()
	h.ServeHTTP(recRef, httptest.NewRequest(http.MethodPost, "/api/references", strings.NewReader(`{
		"url":"https://example.com",
		"title":"Allowed Ref",
		"visibility":"public"
	}`)))
	if recRef.Code != http.StatusCreated {
		t.Fatalf("POST /api/references failed: %d", recRef.Code)
	}

	gotTypes := emitter.types()
	wantTypes := []string{"bigboi.post.published", "bigboi.thought.posted", "bigboi.reference.saved", "bigboi.reference.published"}
	if len(gotTypes) != len(wantTypes) {
		t.Fatalf("emitted types=%+v want=%+v", gotTypes, wantTypes)
	}
	for i := range wantTypes {
		if gotTypes[i] != wantTypes[i] {
			t.Fatalf("emitted types[%d]=%q want=%q (all=%+v)", i, gotTypes[i], wantTypes[i], gotTypes)
		}
	}

	// 5. Persisted config reloads with bigboi.post.published still disabled.
	reloadedStore := NewEventEmitStore(tmpDir)
	if reloadedStore.IsEnabled("bigboi.post.published") {
		t.Fatalf("expected persisted disabled state for bigboi.post.published")
	}
	if !reloadedStore.IsEnabled("bigboi.thought.posted") {
		t.Fatalf("expected bigboi.thought.posted to remain enabled")
	}
}

func TestFleetBusEventsProxy(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	// 1. Offline / local mode fallback when FleetAssistant is nil.
	offlineHandler := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
	})
	recOffline := httptest.NewRecorder()
	offlineHandler.ServeHTTP(recOffline, httptest.NewRequest(http.MethodGet, "/api/event-stream/fleet-events", nil))
	if recOffline.Code != http.StatusOK {
		t.Fatalf("expected 200 offline fallback, got %d %s", recOffline.Code, recOffline.Body.String())
	}
	var offlineBody map[string]any
	if err := json.Unmarshal(recOffline.Body.Bytes(), &offlineBody); err != nil {
		t.Fatalf("decode offline response: %v", err)
	}
	if avail, _ := offlineBody["available"].(bool); avail {
		t.Fatalf("expected available=false offline, got %+v", offlineBody)
	}

	// 2. Connected mode forwards limit and type filter and returns available=true.
	var seenQuery string
	fleetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/events" {
			http.NotFound(w, r)
			return
		}
		seenQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"events": [
				{
					"id": 42,
					"type": "github.push",
					"severity": "info",
					"source": "github",
					"actor": "bdatdo0601",
					"subject": "big-boi",
					"dedupe_key": "gh:push:42",
					"title": "Pushed 2 commits",
					"created_at": "2026-12-10T10:00:00Z"
				}
			],
			"has_more": false
		}`))
	}))
	defer fleetSrv.Close()

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		FleetAssistant: fleetassistant.NewClient(fleetSrv.URL, "adm-token"),
	})

	recOnline := httptest.NewRecorder()
	h.ServeHTTP(recOnline, httptest.NewRequest(http.MethodGet, "/api/event-stream/fleet-events?limit=50&type=github.push", nil))
	if recOnline.Code != http.StatusOK {
		t.Fatalf("expected 200 online, got %d %s", recOnline.Code, recOnline.Body.String())
	}
	if !strings.Contains(seenQuery, "limit=50") || !strings.Contains(seenQuery, "type=github.push") {
		t.Fatalf("expected forwarded query params, got %q", seenQuery)
	}
	var onlineBody struct {
		Available bool             `json:"available"`
		Events    []map[string]any `json:"events"`
	}
	if err := json.Unmarshal(recOnline.Body.Bytes(), &onlineBody); err != nil {
		t.Fatalf("decode online response: %v", err)
	}
	if !onlineBody.Available || len(onlineBody.Events) != 1 || onlineBody.Events[0]["type"] != "github.push" {
		t.Fatalf("unexpected online response: %+v", onlineBody)
	}
}

func makeServerTestPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, c)
	img.Set(1, 1, c)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSocialMediaEnrichOnPromoteAndSyncEndpoint(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	mediaStore := media.NewLocalObjectStore(t.TempDir())

	pngBytes1 := makeServerTestPNG(t, color.RGBA{R: 255, A: 255})
	pngBytes2 := makeServerTestPNG(t, color.RGBA{B: 255, A: 255})

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bsky/xrpc/app.bsky.feed.getPostThread":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"thread":{"post":{"embed":{"$type":"app.bsky.embed.images#view","images":[{"fullsize":"` + srvURL + `/cdn/bsky1"},{"fullsize":"` + srvURL + `/cdn/bsky2"}]}}}}`))
		case "/x/tweet-result":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"__typename":"Tweet","mediaDetails":[{"type":"photo","media_url_https":"` + srvURL + `/cdn/x1.png"}]}`))
		case "/cdn/bsky1", "/cdn/x1.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes1)
		case "/cdn/bsky2":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes2)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	enricher := &ingest.SocialMediaEnricher{
		Repo:           repo,
		MediaStore:     mediaStore,
		HTTPClient:     srv.Client(),
		BlueskyBaseURL: srv.URL + "/bsky",
		XBaseURL:       srv.URL + "/x",
	}

	h := NewHandler(Config{
		Repo:                repo,
		MediaStore:          mediaStore,
		SocialMediaEnricher: enricher,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
	})

	// 1. Stream webhook promote:thought populates MediaAssetKeys + CoverAssetKey for Bluesky post.
	streamPayload := `{
		"op": "upsert",
		"plugin": "big-boi",
		"stream_item": {
			"id": "stream-bsky-imgs",
			"kind": "post",
			"rawType": "bluesky.post",
			"source": "bluesky",
			"title": "Spooky trip",
			"summary": "Spooky trip with frens",
			"url": "https://bsky.app/profile/datbdo.bsky.social/post/3n4ehxoojus26",
			"tags": ["bluesky", "promote:thought"],
			"timestamp": "2026-12-10T12:20:00Z"
		}
	}`
	recPromote := httptest.NewRecorder()
	h.ServeHTTP(recPromote, newLocalJSONPost("/internal/fleet-events", streamPayload))
	if recPromote.Code != http.StatusOK {
		t.Fatalf("stream webhook promote failed: %d %s", recPromote.Code, recPromote.Body.String())
	}
	var promoteResp struct {
		PromotedPostID string `json:"promotedPostId"`
	}
	if err := json.Unmarshal(recPromote.Body.Bytes(), &promoteResp); err != nil || promoteResp.PromotedPostID == "" {
		t.Fatalf("expected promotedPostId, got %s err=%v", recPromote.Body.String(), err)
	}
	promotedPost, err := repo.GetPost(ctx, promoteResp.PromotedPostID)
	if err != nil || promotedPost == nil {
		t.Fatalf("GetPost(%s): %v", promoteResp.PromotedPostID, err)
	}
	if len(promotedPost.MediaAssetKeys) != 2 || promotedPost.CoverAssetKey == "" || promotedPost.EmbedStatus != "resolved" {
		t.Fatalf("expected enriched Bluesky media on promoted post, got %+v", promotedPost)
	}

	// Re-promoting the same event preserves existing media fields.
	recRepromote := httptest.NewRecorder()
	h.ServeHTTP(recRepromote, httptest.NewRequest(http.MethodPost, "/api/events/stream-bsky-imgs/promote-thought", nil))
	if recRepromote.Code != http.StatusOK {
		t.Fatalf("re-promote failed: %d %s", recRepromote.Code, recRepromote.Body.String())
	}
	afterRepromote, err := repo.GetPost(ctx, promoteResp.PromotedPostID)
	if err != nil || afterRepromote == nil {
		t.Fatalf("GetPost after re-promote: %v", err)
	}
	if len(afterRepromote.MediaAssetKeys) != 2 || afterRepromote.CoverAssetKey != promotedPost.CoverAssetKey || afterRepromote.EmbedStatus != "resolved" {
		t.Fatalf("re-promote wiped or altered media: %+v", afterRepromote)
	}

	// 2. Existing X post without media is backfilled by POST /api/posts/sync-social-media.
	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:          "post-x-legacy",
		Slug:        "x-legacy-photo",
		Title:       "Comic Con",
		Kind:        "thought",
		Source:      "x",
		Status:      "published",
		Published:   true,
		Body:        "At comic con",
		ExternalURL: "https://x.com/datbacdo/status/1579127649900761088",
		PublishedAt: "2026-12-10T11:00:00Z",
		UpdatedAt:   "2026-12-10T11:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	recSync := httptest.NewRecorder()
	h.ServeHTTP(recSync, httptest.NewRequest(http.MethodPost, "/api/posts/sync-social-media", nil))
	if recSync.Code != http.StatusOK {
		t.Fatalf("POST /api/posts/sync-social-media failed: %d %s", recSync.Code, recSync.Body.String())
	}
	var report ingest.SocialMediaBackfillReport
	if err := json.Unmarshal(recSync.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode sync report: %v", err)
	}
	if report.Checked != 1 || report.Enriched != 1 || report.Failed != 0 {
		t.Fatalf("unexpected sync report: %+v", report)
	}
	xPost, err := repo.GetPost(ctx, "post-x-legacy")
	if err != nil || xPost == nil || len(xPost.MediaAssetKeys) != 1 || xPost.EmbedStatus != "resolved" {
		t.Fatalf("expected X post enriched by sync endpoint, got %+v err=%v", xPost, err)
	}
}

func TestXTimelinePullDiagnosticsAndThoughtPromotion(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	// 1. Unconfigured X handler returns authMode="" and graceful directError on POST /api/events/x/pull.
	unconfHandler := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
	})
	recUnconfStatus := httptest.NewRecorder()
	unconfHandler.ServeHTTP(recUnconfStatus, httptest.NewRequest(http.MethodGet, "/api/events/x/status", nil))
	if recUnconfStatus.Code != http.StatusOK || !strings.Contains(recUnconfStatus.Body.String(), `"authMode":""`) {
		t.Fatalf("expected unconfigured X status, got %d %s", recUnconfStatus.Code, recUnconfStatus.Body.String())
	}
	recUnconfPull := httptest.NewRecorder()
	unconfHandler.ServeHTTP(recUnconfPull, httptest.NewRequest(http.MethodPost, "/api/events/x/pull", nil))
	if recUnconfPull.Code != http.StatusOK || !strings.Contains(recUnconfPull.Body.String(), `"directError":"X API credentials are not configured`) {
		t.Fatalf("expected graceful directError when X unconfigured, got %d %s", recUnconfPull.Code, recUnconfPull.Body.String())
	}

	// 2. Configured X API (OAuth 2.0 PKCE + Fleet diagnostics + auto-promotion to Thought with Source="x").
	xSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/2/oauth2/token":
			_, _ = w.Write([]byte(`{"token_type":"bearer","expires_in":7200,"access_token":"x-oauth2-acc-1","refresh_token":"x-oauth2-ref-1","scope":"tweet.read users.read offline.access"}`))
		case "/2/users/me":
			if r.Header.Get("Authorization") != "Bearer x-oauth2-acc-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"data":{"id":"112233","username":"exampleuser"}}`))
		case "/2/users/112233/tweets":
			if r.Header.Get("Authorization") != "Bearer x-oauth2-acc-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{
				"data": [
					{
						"id": "987654",
						"text": "Fresh X thought from timeline",
						"created_at": "2026-12-11T11:00:00Z"
					}
				],
				"meta": {"newest_id": "987654"}
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer xSrv.Close()

	fleetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/assistant/status":
			_, _ = w.Write([]byte(`{"inbox":{"enabled":true,"pull_statuses":[{"name":"x","kind":"plugin_pull","interval_minutes":3,"last_item_count":1,"cursor":"987654"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/pull-sources/x/trigger":
			_, _ = w.Write([]byte(`{"ok":true,"fetched":1,"ingested":1}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer fleetSrv.Close()

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		DataDir:        t.TempDir(),
		XAPIBaseURL:    xSrv.URL,
		XAuthorizeURL:  "https://x.com/i/oauth2/authorize",
		XClientID:      "x-client-id-1",
		XClientSecret:  "x-client-secret-1",
		XRedirectURI:   "https://bigboi.fleet.datbdo.com/api/events/x/oauth/callback",
		FleetAssistant: fleetassistant.NewClient(fleetSrv.URL, "adm-token"),
	})

	// Before connecting OAuth 2.0, status is oauth2_unconnected and /internal/pull/x returns empty gracefully.
	recPreStatus := httptest.NewRecorder()
	h.ServeHTTP(recPreStatus, httptest.NewRequest(http.MethodGet, "/api/events/x/status", nil))
	if recPreStatus.Code != http.StatusOK ||
		!strings.Contains(recPreStatus.Body.String(), `"authMode":"oauth2_unconnected"`) ||
		!strings.Contains(recPreStatus.Body.String(), `"oauthConfigured":true`) ||
		!strings.Contains(recPreStatus.Body.String(), `"oauthConnected":false`) {
		t.Fatalf("expected oauth2_unconnected status, got %d %s", recPreStatus.Code, recPreStatus.Body.String())
	}

	// Start PKCE flow -> sets cookie and redirects to X authorize URL.
	recStart := httptest.NewRecorder()
	h.ServeHTTP(recStart, httptest.NewRequest(http.MethodGet, "/api/events/x/oauth/start", nil))
	if recStart.Code != http.StatusFound {
		t.Fatalf("expected 302 from /api/events/x/oauth/start, got %d %s", recStart.Code, recStart.Body.String())
	}
	loc := recStart.Header().Get("Location")
	parsedLoc, lErr := url.Parse(loc)
	if lErr != nil || parsedLoc.Query().Get("state") == "" || parsedLoc.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("unexpected OAuth authorize redirect location: %q err=%v", loc, lErr)
	}
	cookies := recStart.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected %s cookie from oauth/start", xOAuthPKCECookieName)
	}

	// Callback exchanges code, fetches /2/users/me, persists token, and redirects to /events?x_oauth=connected.
	cbReq := httptest.NewRequest(http.MethodGet, "/api/events/x/oauth/callback?code=auth-code-1&state="+url.QueryEscape(parsedLoc.Query().Get("state")), nil)
	for _, c := range cookies {
		cbReq.AddCookie(c)
	}
	recCB := httptest.NewRecorder()
	h.ServeHTTP(recCB, cbReq)
	if recCB.Code != http.StatusFound || recCB.Header().Get("Location") != "/events?x_oauth=connected" {
		t.Fatalf("expected 302 to /events?x_oauth=connected, got %d %q", recCB.Code, recCB.Header().Get("Location"))
	}

	recInternalPull := httptest.NewRecorder()
	h.ServeHTTP(recInternalPull, newLocalJSONPost("/internal/pull/x", `{}`))
	if recInternalPull.Code != http.StatusOK || !strings.Contains(recInternalPull.Body.String(), `"type":"x.post"`) {
		t.Fatalf("POST /internal/pull/x failed: %d %s", recInternalPull.Code, recInternalPull.Body.String())
	}

	recXStatus := httptest.NewRecorder()
	h.ServeHTTP(recXStatus, httptest.NewRequest(http.MethodGet, "/api/events/x/status", nil))
	if recXStatus.Code != http.StatusOK ||
		!strings.Contains(recXStatus.Body.String(), `"handle":"exampleuser"`) ||
		!strings.Contains(recXStatus.Body.String(), `"authMode":"oauth2"`) ||
		!strings.Contains(recXStatus.Body.String(), `"oauthConnected":true`) ||
		!strings.Contains(recXStatus.Body.String(), `"cursor":"987654"`) {
		t.Fatalf("GET /api/events/x/status failed: %d %s", recXStatus.Code, recXStatus.Body.String())
	}

	recXPull := httptest.NewRecorder()
	h.ServeHTTP(recXPull, httptest.NewRequest(http.MethodPost, "/api/events/x/pull", nil))
	if recXPull.Code != http.StatusOK ||
		!strings.Contains(recXPull.Body.String(), `"directCount":1`) ||
		!strings.Contains(recXPull.Body.String(), `"fleetTriggered":true`) {
		t.Fatalf("POST /api/events/x/pull failed: %d %s", recXPull.Code, recXPull.Body.String())
	}

	// Disconnect clears stored token and reverts authMode to oauth2_unconnected.
	recDisc := httptest.NewRecorder()
	h.ServeHTTP(recDisc, httptest.NewRequest(http.MethodPost, "/api/events/x/oauth/disconnect", nil))
	if recDisc.Code != http.StatusOK || !strings.Contains(recDisc.Body.String(), `"ok":true`) {
		t.Fatalf("POST /api/events/x/oauth/disconnect failed: %d %s", recDisc.Code, recDisc.Body.String())
	}
	recAfterDisc := httptest.NewRecorder()
	h.ServeHTTP(recAfterDisc, httptest.NewRequest(http.MethodGet, "/api/events/x/status", nil))
	if recAfterDisc.Code != http.StatusOK || !strings.Contains(recAfterDisc.Body.String(), `"authMode":"oauth2_unconnected"`) {
		t.Fatalf("expected oauth2_unconnected after disconnect, got %d %s", recAfterDisc.Code, recAfterDisc.Body.String())
	}

	// Stream webhook upsert with promote:thought tag stores public event and promotes Thought with source="x".
	streamPayload := `{
		"op": "upsert",
		"plugin": "big-boi",
		"stream_item": {
			"id": "stream-x-thought-1",
			"kind": "post",
			"rawType": "x.post",
			"displayLabel": "Post",
			"displaySource": "X",
			"source": "pull:x",
			"title": "Fresh X thought from timeline",
			"summary": "Fresh X thought from timeline",
			"url": "https://x.com/exampleuser/status/987654",
			"tags": ["x", "promote:thought"],
			"ruleId": "public-x-post",
			"fleetEventId": 9101,
			"timestamp": "2026-12-11T11:00:00Z"
		}
	}`
	recStream := httptest.NewRecorder()
	h.ServeHTTP(recStream, newLocalJSONPost("/internal/fleet-events", streamPayload))
	if recStream.Code != http.StatusOK || !strings.Contains(recStream.Body.String(), `"promotedPostId":"post-evt-`) {
		t.Fatalf("expected auto-promoted X thought, got %d %s", recStream.Code, recStream.Body.String())
	}

	ev, err := repo.GetEvent(ctx, "stream-x-thought-1")
	if err != nil || ev == nil || !ev.Public {
		t.Fatalf("expected public stored stream event, got %+v err=%v", ev, err)
	}
	for _, tag := range ev.Tags {
		if tag == promoteThoughtStreamTag {
			t.Fatalf("internal tag %q leaked into stored tags: %+v", promoteThoughtStreamTag, ev.Tags)
		}
	}

	posts, err := repo.ListPosts(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	foundThought := false
	for _, p := range posts {
		if p.Kind == "thought" && p.Source == "x" && p.Published && strings.Contains(p.Body, "Fresh X thought from timeline") {
			foundThought = true
			break
		}
	}
	if !foundThought {
		t.Fatalf("expected published X thought post with source=x, got %+v", posts)
	}
}

func TestXStreamCanonicalTimestampAndRepairOrder(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	// Seed a newer 2026 manual post and an older X post whose timestamp was wrongly stamped to 2026-12-11.
	if _, err := repo.UpsertPost(ctx, model.Post{
		ID: "post-manual-2026", Slug: "manual-2026", Title: "Manual 2026", Kind: "article", Source: "manual",
		Status: "published", Published: true, Body: "Manual",
		PublishedAt: "2026-12-10T12:00:00Z", UpdatedAt: "2026-12-10T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertPost(ctx, model.Post{
		ID: "post-x-stale", Slug: "x-stale", Title: "Stale X", Kind: "thought", Source: "x",
		Status: "published", Published: true, Body: "Stale X",
		ExternalURL: "https://x.com/sampleuser/status/1642142075465478144", // 2023-04-01T12:29:14Z
		PublishedAt: "2026-12-11T14:39:03Z", UpdatedAt: "2026-12-11T14:39:03Z",
		EmbedStatus: "no_media",
	}); err != nil {
		t.Fatal(err)
	}

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		DataDir: t.TempDir(),
	})

	// 1. Incoming historical X stream event with ingestion-time timestamp is stored with 2018 Snowflake timestamp.
	streamPayload := `{
		"op": "upsert",
		"plugin": "big-boi",
		"stream_item": {
			"id": "stream-x-2018",
			"kind": "post",
			"rawType": "x.post",
			"displayLabel": "Post",
			"displaySource": "X",
			"source": "pull:x",
			"title": "2018 tweet",
			"summary": "2018 tweet",
			"url": "https://x.com/sampleuser/status/981750977660424193",
			"tags": ["x", "promote:thought"],
			"ruleId": "public-x-post",
			"timestamp": "2026-12-11T14:39:03+00:00"
		}
	}`
	recStream := httptest.NewRecorder()
	h.ServeHTTP(recStream, newLocalJSONPost("/internal/fleet-events", streamPayload))
	if recStream.Code != http.StatusOK {
		t.Fatalf("POST /internal/fleet-events failed: %d %s", recStream.Code, recStream.Body.String())
	}

	ev, err := repo.GetEvent(ctx, "stream-x-2018")
	if err != nil || ev == nil || ev.Timestamp != "2018-04-05T04:30:47Z" {
		t.Fatalf("expected canonical 2018-04-05T04:30:47Z event timestamp, got %+v err=%v", ev, err)
	}

	// 2. POST /api/posts/sync-social-media repairs existing bad X timestamp and restores reverse-chronological order.
	recSync := httptest.NewRecorder()
	h.ServeHTTP(recSync, httptest.NewRequest(http.MethodPost, "/api/posts/sync-social-media", nil))
	if recSync.Code != http.StatusOK || !strings.Contains(recSync.Body.String(), `"postsRepaired":1`) {
		t.Fatalf("expected postsRepaired=1 from sync-social-media, got %d %s", recSync.Code, recSync.Body.String())
	}

	orderedPosts, err := repo.ListPosts(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(orderedPosts) != 3 ||
		orderedPosts[0].ID != "post-manual-2026" ||
		orderedPosts[1].ID != "post-x-stale" ||
		orderedPosts[2].ExternalURL != "https://x.com/sampleuser/status/981750977660424193" {
		t.Fatalf("expected strict reverse-chronological order [2026 manual, 2023 X, 2018 X], got %+v", orderedPosts)
	}
}

func TestStreamManualHidePreservedAndReplayReconcilesLocalEvents(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	// Seed 3 public events:
	// 1) A PR merge event that is no longer in the Fleet allowlist (auto_public, fleetEventId=10).
	// 2) A PR merge event that was manually published by the user (manual_public, fleetEventId=11).
	// 3) A Bluesky post that will be manually hidden (dismissed) before replay.
	for _, ev := range []model.Event{
		{
			ID: "pub-evt-10", Kind: "github.pr.merged", RawType: "github.pr.merged",
			Source: "bdatdo0601/big-boi", Repo: "bdatdo0601/big-boi", Title: "Unwanted PR merge",
			Public: true, RuleAction: model.EventRuleActionAutoPublic, RuleID: "public-github-pr-merged",
			FleetEventID: 10, Timestamp: "2026-12-12T10:00:00Z",
		},
		{
			ID: "pub-evt-11", Kind: "github.pr.merged", RawType: "github.pr.merged",
			Source: "bdatdo0601/big-boi", Repo: "bdatdo0601/big-boi", Title: "Manual PR highlight",
			Public: true, RuleAction: model.EventRuleActionManualPublic,
			FleetEventID: 11, Timestamp: "2026-12-12T11:00:00Z",
		},
		{
			ID: "pub-evt-12", Kind: "thought.posted", RawType: "bluesky.post",
			Source: "bluesky", Title: "Hide me permanently",
			Public: true, RuleAction: model.EventRuleActionAutoPublic, RuleID: "public-bluesky-post",
			FleetEventID: 12, Timestamp: "2026-12-12T12:00:00Z",
		},
	} {
		if _, err := repo.UpsertEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}

	appSyncSpy := &spyAppSyncPublisher{notified: make(chan struct{}, 16)}
	fleetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut && r.URL.Path == "/v1/plugins/big-boi/event-stream" {
			_, _ = w.Write([]byte(`{
				"plugin": "big-boi",
				"has_override": true,
				"config": {
					"exclude_private": true,
					"rules": [
						{"id": "public-portfolio", "name": "Portfolio Updated", "enabled": true, "priority": 90, "action": "allow", "expr": "type == 'bigboi.portfolio.updated'"},
						{"id": "public-bluesky-post", "name": "Bluesky Posts", "enabled": true, "priority": 80, "action": "allow", "expr": "type == 'bluesky.post'"}
					]
				},
				"items": [
					{"id": "pub-evt-12", "kind": "thought.posted", "rawType": "bluesky.post", "source": "bluesky", "title": "Hide me permanently", "ruleId": "public-bluesky-post", "fleetEventId": 12, "timestamp": "2026-12-12T12:00:00Z"},
					{"id": "pub-evt-99", "kind": "portfolio.updated", "rawType": "bigboi.portfolio.updated", "displayLabel": "Portfolio", "displaySource": "Big Boi", "source": "plugin:big-boi", "title": "Updated master portfolio", "ruleId": "public-portfolio", "fleetEventId": 99, "timestamp": "2026-12-13T12:00:00Z"}
				],
				"replay": {"evaluated": 50, "projected": 2, "upserted": 1, "deleted": 1}
			}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer fleetSrv.Close()

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		FleetAssistant: fleetassistant.NewClient(fleetSrv.URL, "adm-token"),
		PublishConfig: publish.Config{
			AppSync: appSyncSpy,
		},
		DataDir: t.TempDir(),
	})

	// 1. Manually hide pub-evt-12 -> ruleAction must become "dismissed".
	recHide := httptest.NewRecorder()
	reqHide := httptest.NewRequest(http.MethodPatch, "/api/events/pub-evt-12", strings.NewReader(`{"public":false}`))
	reqHide.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(recHide, reqHide)
	if recHide.Code != http.StatusOK {
		t.Fatalf("PATCH /api/events/pub-evt-12 failed: %d %s", recHide.Code, recHide.Body.String())
	}
	ev12, err := repo.GetEvent(ctx, "pub-evt-12")
	if err != nil || ev12 == nil || ev12.Public || ev12.RuleAction != model.EventRuleActionDismissed {
		t.Fatalf("expected pub-evt-12 dismissed and hidden, got %+v err=%v", ev12, err)
	}

	// 2. Subsequent stream webhook upsert for pub-evt-12 must NOT resurrect it or push to AppSync.
	appSyncSpy.mu.Lock()
	callsBefore := len(appSyncSpy.events)
	appSyncSpy.mu.Unlock()
	recWebhook := httptest.NewRecorder()
	h.ServeHTTP(recWebhook, newLocalJSONPost("/internal/fleet-events", `{
		"op": "upsert",
		"plugin": "big-boi",
		"stream_item": {"id": "pub-evt-12", "kind": "thought.posted", "rawType": "bluesky.post", "source": "bluesky", "title": "Hide me permanently", "fleetEventId": 12, "timestamp": "2026-12-12T12:00:00Z"}
	}`))
	if recWebhook.Code != http.StatusOK || !strings.Contains(recWebhook.Body.String(), `"public":false`) {
		t.Fatalf("expected webhook upsert to preserve dismissed state, got %d %s", recWebhook.Code, recWebhook.Body.String())
	}
	appSyncSpy.mu.Lock()
	callsAfter := len(appSyncSpy.events)
	appSyncSpy.mu.Unlock()
	if callsAfter != callsBefore {
		t.Fatalf("expected no AppSync publish for dismissed event, got %d new calls", callsAfter-callsBefore)
	}

	// 3. PUT /api/event-stream?replay=true must upsert pub-evt-99, keep pub-evt-11 (manual_public) and keep pub-evt-12 hidden, while removing unallowed pub-evt-10.
	recReplay := httptest.NewRecorder()
	reqReplay := httptest.NewRequest(http.MethodPut, "/api/event-stream?replay=true", strings.NewReader(`{"rules":[]}`))
	reqReplay.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(recReplay, reqReplay)
	if recReplay.Code != http.StatusOK {
		t.Fatalf("PUT /api/event-stream?replay=true failed: %d %s", recReplay.Code, recReplay.Body.String())
	}

	if ev10, _ := repo.GetEvent(ctx, "pub-evt-10"); ev10 != nil {
		t.Fatalf("expected unallowed pub-evt-10 to be removed on replay, got %+v", ev10)
	}
	if ev11, _ := repo.GetEvent(ctx, "pub-evt-11"); ev11 == nil || !ev11.Public || ev11.RuleAction != model.EventRuleActionManualPublic {
		t.Fatalf("expected manual_public pub-evt-11 preserved as public, got %+v", ev11)
	}
	if ev12After, _ := repo.GetEvent(ctx, "pub-evt-12"); ev12After == nil || ev12After.Public || ev12After.RuleAction != model.EventRuleActionDismissed {
		t.Fatalf("expected dismissed pub-evt-12 to remain hidden after replay, got %+v", ev12After)
	}
	if ev99, _ := repo.GetEvent(ctx, "pub-evt-99"); ev99 == nil || !ev99.Public || ev99.RawType != "bigboi.portfolio.updated" {
		t.Fatalf("expected replayed portfolio event pub-evt-99 upserted and public, got %+v", ev99)
	}
}

func TestPortfolioPutEmitsFleetEventWithTimestampDedupeKey(t *testing.T) {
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
	mp, _, err := repo.GetPortfolio(ctx)
	if err != nil || mp == nil {
		t.Fatalf("GetPortfolio: %v", err)
	}
	mp.Basic.Name = "Sample User"
	mp.Basic.Email = "user@example.com"
	portBytes, err := json.Marshal(mp)
	if err != nil {
		t.Fatal(err)
	}

	emitter := &spyFleetEmitter{}

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: true,
		},
		FleetEmitter: emitter,
		DataDir:      t.TempDir(),
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/portfolio", strings.NewReader(string(portBytes)))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/portfolio failed: %d %s", rec.Code, rec.Body.String())
	}

	emitter.mu.Lock()
	defer emitter.mu.Unlock()
	if len(emitter.events) != 1 {
		t.Fatalf("expected 1 emitted portfolio event, got %d", len(emitter.events))
	}
	ev := emitter.events[0]
	if ev.Type != "bigboi.portfolio.updated" || !strings.HasPrefix(ev.DedupeKey, "portfolio:") || len(ev.DedupeKey) <= len("portfolio:")+64 {
		t.Fatalf("expected timestamped portfolio dedupe key, got %+v", ev)
	}
}
