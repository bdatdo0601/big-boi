package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/interest"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestInterestEndpoints(t *testing.T) {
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

	_, _ = repo.UpsertEvent(ctx, model.Event{
		ID:        "evt-priv-1",
		Kind:      "code",
		Source:    "GitHub",
		Title:     "Private Repo Commit",
		Public:    false,
		Timestamp: "2026-12-11T10:30:00Z",
	})

	var rssBody atomic.Value
	rssBody.Store(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Go Feed</title>
  <item><guid>go-a</guid><title>Article A</title><link>https://go.example/a</link><pubDate>Fri, 11 Dec 2026 11:00:00 +0000</pubDate></item>
  <item><guid>go-b</guid><title>Article B</title><link>https://go.example/b</link><pubDate>Fri, 11 Dec 2026 09:00:00 +0000</pubDate></item>
</channel></rss>`)
	rssSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(rssBody.Load().(string)))
	}))
	defer rssSrv.Close()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	emitter := &spyFleetEmitter{}
	liveS3 := &spyLiveS3Sync{
		objects:  make(map[string][]byte),
		notified: make(chan struct{}, 16),
	}
	var pubCalls atomic.Int32
	autoPub := publish.NewAutoPublisher(publish.AutoPublishConfig{
		Enabled:  true,
		Debounce: 15 * time.Millisecond,
		MaxWait:  30 * time.Millisecond,
		PublishFunc: func(_ context.Context, _ publish.Config) (publish.Outcome, error) {
			pubCalls.Add(1)
			return publish.Outcome{}, nil
		},
	})
	autoPub.Start(ctx)
	defer autoPub.Stop()

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			IdentityPubKey: base64.RawURLEncoding.EncodeToString(pub),
			SessionSecret:  "test-secret",
			DevBypassAuth:  false,
		},
		DataDir:          dataDir,
		MediaDir:         dataDir,
		FleetEmitter:     emitter,
		AutoPublisher:    autoPub,
		InterestPoller:   &interest.Poller{Repo: repo, AllowPrivateHosts: true},
		PublicSiteOrigin: "https://example.com",
		PublishConfig: publish.Config{
			SiteBucket: "test-bucket",
			S3Sync:     liveS3,
		},
		StudioFS: fstest.MapFS{
			"index.html": {Data: []byte("<html>studio</html>")},
		},
	})

	identityJWT, err := auth.SignTestIdentityJWT(priv, auth.IdentityIssuer, "human", "alice", "alice@example.com", []string{"big_boi_admin"}, 0)
	if err != nil {
		t.Fatalf("sign identity jwt: %v", err)
	}
	doStudio := func(method, target string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, target, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(auth.HeaderIdentity, identityJWT)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}

	// 1. Add external RSS source (triggers immediate poll).
	addResp := doStudio(http.MethodPost, "/api/interest/sources", map[string]any{
		"name": "Go Feed",
		"url":  rssSrv.URL,
		"tags": []string{"golang"},
	})
	if addResp.Code != http.StatusCreated {
		t.Fatalf("expected 201 adding source, got %d: %s", addResp.Code, addResp.Body.String())
	}
	var addOut struct {
		Source model.FeedSource `json:"source"`
		Poll   struct {
			Upserted int `json:"upserted"`
		} `json:"poll"`
		State struct {
			MergedItems []model.MergedFeedItem `json:"mergedItems"`
		} `json:"state"`
	}
	if err := json.Unmarshal(addResp.Body.Bytes(), &addOut); err != nil {
		t.Fatalf("decode addResp: %v", err)
	}
	if addOut.Poll.Upserted != 2 || len(addOut.State.MergedItems) != 4 {
		t.Fatalf("expected 2 upserted RSS + 1 private event + 1 seeded event = 4 merged items, got %+v", addOut)
	}
	if types := emitter.types(); len(types) != 1 || types[0] != interest.EventTypeInterestSynced {
		t.Fatalf("expected 1 batched %s event on source add, got %+v", interest.EventTypeInterestSynced, types)
	}
	if gotEvt := emitter.events[0]; gotEvt.Title != "RSS [Go Feed]: 2 new items" || !strings.Contains(gotEvt.Summary, "Article A") {
		t.Fatalf("unexpected batched event title/summary: %+v", gotEvt)
	}

	// 2. Mute one RSS item and mark it read.
	itemAID := interest.DeterministicItemID(addOut.Source.ID, "go-a")
	muteResp := doStudio(http.MethodPatch, "/api/interest/items/"+itemAID, map[string]any{
		"muted": true,
		"read":  true,
	})
	if muteResp.Code != http.StatusOK {
		t.Fatalf("expected 200 muting item, got %d: %s", muteResp.Code, muteResp.Body.String())
	}

	// 3. Update config to public: preserves visibility, returns public feedUrls, and triggers 1 full publish for shell/nav.
	cfgResp := doStudio(http.MethodPut, "/api/interest/config", map[string]any{
		"title":               "Custom Stream",
		"visibility":          "public",
		"maxItems":            30,
		"pollIntervalMinutes": 20,
		"includeStoredEvents": true,
	})
	if cfgResp.Code != http.StatusOK {
		t.Fatalf("expected 200 updating config, got %d: %s", cfgResp.Code, cfgResp.Body.String())
	}
	var cfgOut struct {
		Config   model.InterestConfig `json:"config"`
		FeedURLs struct {
			PublicRSS  string `json:"publicRss"`
			PublicJSON string `json:"publicJson"`
			PublicPage string `json:"publicPage"`
		} `json:"feedUrls"`
	}
	if err := json.Unmarshal(cfgResp.Body.Bytes(), &cfgOut); err != nil {
		t.Fatalf("decode cfgResp: %v", err)
	}
	if cfgOut.Config.Visibility != "public" {
		t.Fatalf("expected visibility public, got %q", cfgOut.Config.Visibility)
	}
	if cfgOut.FeedURLs.PublicRSS != "https://example.com/interest/rss.xml" || cfgOut.FeedURLs.PublicJSON != "https://example.com/interest/feed.json" {
		t.Fatalf("unexpected feedUrls: %+v", cfgOut.FeedURLs)
	}
	time.Sleep(60 * time.Millisecond)
	pubAfterPublicToggle := pubCalls.Load()
	if pubAfterPublicToggle != 1 {
		t.Fatalf("expected 1 full site publish when flipping visibility private->public, got %d", pubAfterPublicToggle)
	}

	// 4. Refresh with a new RSS item in public mode updates live S3 feeds WITHOUT triggering another site publish.
	rssBody.Store(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Go Feed</title>
  <item><guid>go-a</guid><title>Article A</title><link>https://go.example/a</link><pubDate>Fri, 11 Dec 2026 11:00:00 +0000</pubDate></item>
  <item><guid>go-b</guid><title>Article B</title><link>https://go.example/b</link><pubDate>Fri, 11 Dec 2026 09:00:00 +0000</pubDate></item>
  <item><guid>go-c</guid><title>Article C Live</title><link>https://go.example/c</link><pubDate>Fri, 11 Dec 2026 12:00:00 +0000</pubDate></item>
</channel></rss>`)
	refNewResp := doStudio(http.MethodPost, "/api/interest/refresh", map[string]any{})
	if refNewResp.Code != http.StatusOK {
		t.Fatalf("expected 200 on refresh with new item, got %d: %s", refNewResp.Code, refNewResp.Body.String())
	}
	rssBytes := liveS3.waitKey(t, "interest/rss.xml")
	jsonBytes := liveS3.waitKey(t, "interest/feed.json")
	if !strings.Contains(string(rssBytes), "Article C Live") || !strings.Contains(string(jsonBytes), "Article C Live") {
		t.Fatalf("expected live S3 interest feeds to contain Article C Live")
	}
	if strings.Contains(string(rssBytes), "Private Repo Commit") || strings.Contains(string(rssBytes), "Article A") {
		t.Fatalf("expected private/muted items to be excluded from public live feeds")
	}
	time.Sleep(60 * time.Millisecond)
	if pubCalls.Load() != pubAfterPublicToggle {
		t.Fatalf("expected 0 additional site publishes on RSS refresh, got %d -> %d", pubAfterPublicToggle, pubCalls.Load())
	}

	// 5. Removed private feed & token rotation endpoints fall through (not served as RSS/JSON/401).
	feedResp := doStudio(http.MethodGet, "/api/interest/rss.xml", nil)
	if strings.Contains(feedResp.Header().Get("Content-Type"), "rss+xml") || strings.Contains(feedResp.Body.String(), "<rss") {
		t.Fatalf("expected removed /api/interest/rss.xml to not serve RSS XML, got %d (%s)", feedResp.Code, feedResp.Body.String())
	}
	rotResp := doStudio(http.MethodPost, "/api/interest/token/rotate", nil)
	if strings.Contains(rotResp.Header().Get("Content-Type"), "application/json") || strings.Contains(rotResp.Body.String(), "rssUrl") {
		t.Fatalf("expected removed /api/interest/token/rotate to not serve JSON token, got %d (%s)", rotResp.Code, rotResp.Body.String())
	}

	// 6. Refresh endpoint (unchanged feed emits 0 additional events & overlays in-memory lastFetchedAt) & source delete cleanup.
	countBeforeRefresh := len(emitter.types())
	time.Sleep(1100 * time.Millisecond)
	refResp := doStudio(http.MethodPost, "/api/interest/refresh", map[string]any{})
	if refResp.Code != http.StatusOK {
		t.Fatalf("expected 200 on refresh, got %d: %s", refResp.Code, refResp.Body.String())
	}
	if len(emitter.types()) != countBeforeRefresh {
		t.Fatalf("expected 0 additional events on unchanged refresh, got %+v", emitter.types())
	}
	var refOut struct {
		State struct {
			Sources []model.FeedSource `json:"sources"`
		} `json:"state"`
	}
	if err := json.Unmarshal(refResp.Body.Bytes(), &refOut); err != nil {
		t.Fatalf("decode refResp: %v", err)
	}
	if len(refOut.State.Sources) != 1 || refOut.State.Sources[0].LastFetchedAt <= addOut.Source.LastFetchedAt {
		t.Fatalf("expected overlaid LastFetchedAt > %q after unchanged refresh, got %+v", addOut.Source.LastFetchedAt, refOut.State.Sources)
	}
	delResp := doStudio(http.MethodDelete, "/api/interest/sources/"+addOut.Source.ID, nil)
	if delResp.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting source, got %d", delResp.Code)
	}
	itemsAfterDel, _ := repo.ListFeedItems(ctx, addOut.Source.ID)
	if len(itemsAfterDel) != 0 {
		t.Fatalf("expected source items deleted, got %d", len(itemsAfterDel))
	}
	time.Sleep(60 * time.Millisecond)
	if pubCalls.Load() != pubAfterPublicToggle {
		t.Fatalf("expected source delete to trigger 0 full site publishes, got %d -> %d", pubAfterPublicToggle, pubCalls.Load())
	}
}
