package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/interest"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

type fakeInterestPutter struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (f *fakeInterestPutter) PutObject(_ context.Context, _, key, _, _ string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.objects == nil {
		f.objects = make(map[string][]byte)
	}
	f.objects[key] = append([]byte{}, data...)
	return nil
}

func TestInterestEndpointsAndFeedTokenAuth(t *testing.T) {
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

	rssSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Go Feed</title>
  <item><guid>go-a</guid><title>Article A</title><link>https://go.example/a</link><pubDate>Fri, 11 Dec 2026 11:00:00 +0000</pubDate></item>
  <item><guid>go-b</guid><title>Article B</title><link>https://go.example/b</link><pubDate>Fri, 11 Dec 2026 09:00:00 +0000</pubDate></item>
</channel></rss>`))
	}))
	defer rssSrv.Close()

	dataDir := t.TempDir()
	putter := &fakeInterestPutter{}
	tokStore := interest.NewLocalTokenStore(dataDir)
	syncer := interest.NewPrivateFeedSyncer(repo, putter, "big-private-backup-test", nil, "https://datbdo.com")

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-secret",
			DevBypassAuth: false,
		},
		DataDir:          dataDir,
		MediaDir:         dataDir,
		InterestPoller:   &interest.Poller{Repo: repo, AllowPrivateHosts: true},
		InterestSyncer:   syncer,
		InterestTokens:   tokStore,
		PublicSiteOrigin: "https://datbdo.com",
		StudioFS: fstest.MapFS{
			"index.html": {Data: []byte("<html>studio</html>")},
		},
	})

	// Helper to attach valid Studio session cookie.
	sessionCookie, err := auth.SignSessionCookie(auth.SessionUser{
		Sub:   "dat",
		Email: "dat@datbdo.com",
		Exp:   time.Now().Add(time.Hour).Unix(),
	}, "test-secret")
	if err != nil {
		t.Fatalf("sign session cookie: %v", err)
	}
	doStudio := func(method, target string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, target, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sessionCookie})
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

	// 2. Mute one RSS item and mark the other read.
	itemAID := interest.DeterministicItemID(addOut.Source.ID, "go-a")
	muteResp := doStudio(http.MethodPatch, "/api/interest/items/"+itemAID, map[string]any{
		"muted": true,
		"read":  true,
	})
	if muteResp.Code != http.StatusOK {
		t.Fatalf("expected 200 muting item, got %d: %s", muteResp.Code, muteResp.Body.String())
	}

	// 3. Rotate token -> returns secret URLs and syncs private S3 objects.
	rotResp := doStudio(http.MethodPost, "/api/interest/token/rotate", nil)
	if rotResp.Code != http.StatusOK {
		t.Fatalf("expected 200 rotating token, got %d: %s", rotResp.Code, rotResp.Body.String())
	}
	var rotOut struct {
		Token   string `json:"token"`
		RSSURL  string `json:"rssUrl"`
		JSONURL string `json:"jsonUrl"`
	}
	if err := json.Unmarshal(rotResp.Body.Bytes(), &rotOut); err != nil {
		t.Fatalf("decode rotResp: %v", err)
	}
	if rotOut.Token == "" || putter.objects[interest.PrivateFeedRSSKey] == nil || putter.objects[interest.PrivateFeedJSONKey] == nil {
		t.Fatalf("expected token and synced private S3 objects, got %+v", rotOut)
	}

	// 4. Unauthenticated /api/interest/rss.xml -> 401.
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/interest/rss.xml", nil)
	unauthRR := httptest.NewRecorder()
	h.ServeHTTP(unauthRR, unauthReq)
	if unauthRR.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token/session, got %d", unauthRR.Code)
	}

	// 5. Query ?token= works and omits muted Article A.
	qReq := httptest.NewRequest(http.MethodGet, "/api/interest/rss.xml?token="+rotOut.Token, nil)
	qRR := httptest.NewRecorder()
	h.ServeHTTP(qRR, qReq)
	if qRR.Code != http.StatusOK {
		t.Fatalf("expected 200 with query token, got %d", qRR.Code)
	}
	var rssDoc struct {
		Channel struct {
			Items []struct {
				Title string `xml:"title"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(qRR.Body.Bytes(), &rssDoc); err != nil {
		t.Fatalf("unmarshal RSS response: %v", err)
	}
	if len(rssDoc.Channel.Items) != 3 || rssDoc.Channel.Items[0].Title != "Private Repo Commit" {
		t.Fatalf("expected 3 unmuted items starting with Private Repo Commit, got %+v", rssDoc.Channel.Items)
	}

	// 6. Bearer auth + ?limit=1 on JSON feed.
	bReq := httptest.NewRequest(http.MethodGet, "/api/interest/feed.json?limit=1", nil)
	bReq.Header.Set("Authorization", "Bearer "+rotOut.Token)
	bRR := httptest.NewRecorder()
	h.ServeHTTP(bRR, bReq)
	if bRR.Code != http.StatusOK {
		t.Fatalf("expected 200 with Bearer token, got %d", bRR.Code)
	}
	var jfDoc interest.JSONFeedDocument
	if err := json.Unmarshal(bRR.Body.Bytes(), &jfDoc); err != nil {
		t.Fatalf("unmarshal JSON feed: %v", err)
	}
	if jfDoc.Count != 1 || len(jfDoc.Items) != 1 || jfDoc.Items[0].Title != "Private Repo Commit" {
		t.Fatalf("unexpected limited JSON feed: %+v", jfDoc)
	}

	// 7. Basic auth on /api/interest/json.
	basicReq := httptest.NewRequest(http.MethodGet, "/api/interest/json", nil)
	basicReq.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("trmnl:"+rotOut.Token)))
	basicRR := httptest.NewRecorder()
	h.ServeHTTP(basicRR, basicReq)
	if basicRR.Code != http.StatusOK {
		t.Fatalf("expected 200 with Basic auth, got %d", basicRR.Code)
	}

	// 8. Refresh endpoint & source delete cleanup.
	refResp := doStudio(http.MethodPost, "/api/interest/refresh", map[string]any{})
	if refResp.Code != http.StatusOK {
		t.Fatalf("expected 200 on refresh, got %d: %s", refResp.Code, refResp.Body.String())
	}
	delResp := doStudio(http.MethodDelete, "/api/interest/sources/"+addOut.Source.ID, nil)
	if delResp.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting source, got %d", delResp.Code)
	}
	itemsAfterDel, _ := repo.ListFeedItems(ctx, addOut.Source.ID)
	if len(itemsAfterDel) != 0 {
		t.Fatalf("expected source items deleted, got %d", len(itemsAfterDel))
	}
}
