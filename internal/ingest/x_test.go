package ingest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
)

func TestExtractTweetIDAndToken(t *testing.T) {
	cases := []struct {
		rawURL string
		wantID string
	}{
		{"https://x.com/datbacdo/status/1579127649900761088", "1579127649900761088"},
		{"https://twitter.com/datbacdo/status/1485379958029668354?s=20", "1485379958029668354"},
		{"https://mobile.twitter.com/i/web/status/1463884024607244298", "1463884024607244298"},
		{"https://www.x.com/user/status/999/photo/1", "999"},
		{"https://bsky.app/profile/user/post/3abc", ""},
		{"https://x.com/datbacdo/status/notanumber", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := ExtractTweetID(tc.rawURL); got != tc.wantID {
			t.Fatalf("ExtractTweetID(%q) = %q, want %q", tc.rawURL, got, tc.wantID)
		}
	}

	tok1 := ComputeSyndicationToken("1579127649900761088")
	tok2 := ComputeSyndicationToken("1579127649900761088")
	if tok1 == "" || tok1 != tok2 {
		t.Fatalf("expected deterministic non-empty syndication token, got %q / %q", tok1, tok2)
	}
}

func TestFetchXPostImages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tweet-result" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Get("token") == "" {
			t.Fatalf("expected non-empty token query param")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("id") {
		case "1001":
			_, _ = w.Write([]byte(`{
				"__typename": "Tweet",
				"mediaDetails": [
					{"type": "photo", "media_url_https": "https://pbs.twimg.com/media/one.jpg"},
					{"type": "video", "media_url_https": "https://pbs.twimg.com/media/thumb.jpg"},
					{"type": "photo", "media_url_https": "https://pbs.twimg.com/media/two.jpg"}
				],
				"photos": [
					{"url": "https://pbs.twimg.com/media/one.jpg"},
					{"url": "https://pbs.twimg.com/media/three.jpg"}
				]
			}`))
		case "1002":
			_, _ = w.Write([]byte(`{
				"__typename": "Tweet",
				"photos": [{"url": "https://pbs.twimg.com/media/fallback.jpg"}]
			}`))
		case "1003":
			_, _ = w.Write([]byte(`{"__typename": "TweetTombstone"}`))
		case "1004":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	cfg := XPullConfig{BaseURL: srv.URL, HTTPClient: srv.Client()}

	imgs, err := FetchXPostImages(context.Background(), cfg, "https://x.com/datbacdo/status/1001")
	if err != nil {
		t.Fatalf("FetchXPostImages(1001) failed: %v", err)
	}
	if len(imgs) != 3 || imgs[0] != "https://pbs.twimg.com/media/one.jpg" || imgs[1] != "https://pbs.twimg.com/media/two.jpg" || imgs[2] != "https://pbs.twimg.com/media/three.jpg" {
		t.Fatalf("unexpected deduplicated X images: %+v", imgs)
	}

	fallbackImgs, err := FetchXPostImages(context.Background(), cfg, "https://twitter.com/datbacdo/status/1002")
	if err != nil || len(fallbackImgs) != 1 || fallbackImgs[0] != "https://pbs.twimg.com/media/fallback.jpg" {
		t.Fatalf("unexpected photos fallback: %+v err=%v", fallbackImgs, err)
	}

	tombstone, err := FetchXPostImages(context.Background(), cfg, "https://x.com/datbacdo/status/1003")
	if err != nil || len(tombstone) != 0 {
		t.Fatalf("expected empty for tombstone, got %+v err=%v", tombstone, err)
	}

	notFound, err := FetchXPostImages(context.Background(), cfg, "https://x.com/datbacdo/status/1004")
	if err != nil || notFound != nil {
		t.Fatalf("expected nil, nil for 404, got %+v err=%v", notFound, err)
	}

	if _, err := FetchXPostImages(context.Background(), cfg, "https://x.com/datbacdo/status/1005"); err == nil {
		t.Fatalf("expected error on HTTP 500")
	}
}

func TestPullXTimelineOAuth1AndUserCache(t *testing.T) {
	var usersMeCalls atomic.Int32
	var seenQueries []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHdr := r.Header.Get("Authorization")
		if !strings.HasPrefix(authHdr, "OAuth ") ||
			!strings.Contains(authHdr, `oauth_signature_method="HMAC-SHA1"`) ||
			!strings.Contains(authHdr, `oauth_consumer_key="ckey"`) ||
			!strings.Contains(authHdr, `oauth_token="atoken"`) ||
			!strings.Contains(authHdr, `oauth_signature="`) {
			t.Fatalf("expected valid OAuth 1.0a Authorization header, got %q", authHdr)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/2/users/me":
			usersMeCalls.Add(1)
			_, _ = w.Write([]byte(`{"data":{"id":"424242","username":"exampleuser"}}`))
		case "/2/users/424242/tweets":
			seenQueries = append(seenQueries, r.URL.RawQuery)
			sinceID := r.URL.Query().Get("since_id")
			if sinceID == "2002" {
				_, _ = w.Write([]byte(`{"meta":{"result_count":0}}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"data": [
					{
						"id": "2002",
						"text": "Short preview https://t.co/link1 https://t.co/pic1",
						"created_at": "2026-12-11T10:00:00Z",
						"attachments": {"media_keys": ["3_1", "3_2"]},
						"entities": {
							"urls": [
								{"url": "https://t.co/link1", "expanded_url": "https://example.com/post", "unwound_url": "https://example.com/final"},
								{"url": "https://t.co/pic1", "expanded_url": "https://x.com/exampleuser/status/2002/photo/1"}
							]
						},
						"note_tweet": {
							"text": "Shipping OAuth &amp; X timeline pull https://t.co/link1 https://t.co/pic1",
							"entities": {
								"urls": [
									{"url": "https://t.co/link1", "expanded_url": "https://example.com/post", "unwound_url": "https://example.com/final"},
									{"url": "https://t.co/pic1", "expanded_url": "https://x.com/exampleuser/status/2002/photo/1"}
								]
							}
						}
					},
					{
						"id": "2001",
						"text": "Quoted something cool",
						"created_at": "2026-12-11T09:30:00Z",
						"referenced_tweets": [{"type": "quoted", "id": "1900"}]
					},
					{
						"id": "2000",
						"text": "@someone reply should be filtered",
						"created_at": "2026-12-11T09:00:00Z",
						"in_reply_to_user_id": "999",
						"referenced_tweets": [{"type": "replied_to", "id": "1899"}]
					},
					{
						"id": "1999",
						"text": "RT @someone retweet should be filtered",
						"created_at": "2026-12-11T08:30:00Z",
						"referenced_tweets": [{"type": "retweeted", "id": "1898"}]
					}
				],
				"includes": {
					"media": [
						{"media_key": "3_1", "type": "photo", "url": "https://pbs.twimg.com/media/photo1.jpg"},
						{"media_key": "3_2", "type": "video", "preview_image_url": "https://pbs.twimg.com/media/vid.jpg"}
					]
				},
				"meta": {"newest_id": "2002", "oldest_id": "1999", "result_count": 4}
			}`))
		default:
			t.Fatalf("unexpected X API path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	cache := NewXUserCache(cacheDir)
	cfg := XTimelinePullConfig{
		APIBaseURL:        srv.URL,
		APIKey:            "ckey",
		APISecret:         "csecret",
		AccessToken:       "atoken",
		AccessTokenSecret: "asecret",
		UserCache:         cache,
		HTTPClient:        srv.Client(),
		Now:               func() time.Time { return time.Unix(1765450000, 0).UTC() },
		Nonce:             func() string { return "fixednonce" },
	}
	if cfg.AuthMode() != "oauth1" {
		t.Fatalf("expected oauth1 auth mode, got %q", cfg.AuthMode())
	}

	first, err := PullXTimeline(context.Background(), cfg, XTimelinePullRequest{})
	if err != nil {
		t.Fatalf("first PullXTimeline failed: %v", err)
	}
	if len(first.Events) != 2 {
		t.Fatalf("expected 2 top-level/quote tweets, got %d: %+v", len(first.Events), first.Events)
	}
	if first.Cursor != "2002" {
		t.Fatalf("expected cursor=2002, got %q", first.Cursor)
	}
	ev0 := first.Events[0]
	if ev0.Type != "x.post" || ev0.EventType != "x.post" || ev0.Source != "x" || ev0.DedupeKey != "x:2002" || ev0.ExternalID != "2002" {
		t.Fatalf("unexpected FleetPullItem identity: %+v", ev0)
	}
	if ev0.URL != "https://x.com/exampleuser/status/2002" {
		t.Fatalf("unexpected tweet URL: %q", ev0.URL)
	}
	wantBody := "Shipping OAuth & X timeline pull https://example.com/final"
	if ev0.Body != wantBody || ev0.Summary != wantBody {
		t.Fatalf("expected expanded & unescaped body %q, got body=%q summary=%q", wantBody, ev0.Body, ev0.Summary)
	}
	imgs, ok := ev0.Payload["images"].([]string)
	if !ok || len(imgs) != 1 || imgs[0] != "https://pbs.twimg.com/media/photo1.jpg" {
		t.Fatalf("expected 1 photo in payload.images, got %#v", ev0.Payload["images"])
	}

	// Second poll with cursor="2002" should hit cache (no extra /2/users/me call) and preserve cursor on empty data.
	cfgReloaded := cfg
	cfgReloaded.UserCache = NewXUserCache(cacheDir)
	second, err := PullXTimeline(context.Background(), cfgReloaded, XTimelinePullRequest{Cursor: first.Cursor})
	if err != nil {
		t.Fatalf("second PullXTimeline failed: %v", err)
	}
	if len(second.Events) != 0 || second.Cursor != "2002" {
		t.Fatalf("expected empty events and preserved cursor=2002, got %+v", second)
	}
	if usersMeCalls.Load() != 1 {
		t.Fatalf("expected /2/users/me called once thanks to persisted user cache, got %d", usersMeCalls.Load())
	}
	if len(seenQueries) != 2 || !strings.Contains(seenQueries[1], "since_id=2002") {
		t.Fatalf("expected since_id=2002 on second poll, queries=%+v", seenQueries)
	}
}

func TestPullXTimelineBearerAndLimitClamping(t *testing.T) {
	var seenTimelineQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-bearer-token" {
			t.Fatalf("expected Bearer auth header, got %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/2/users/by/username/sampleuser":
			_, _ = w.Write([]byte(`{"data":{"id":"778899","username":"sampleuser"}}`))
		case "/2/users/778899/tweets":
			seenTimelineQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{
				"data": [
					{"id": "500", "text": "Old post", "created_at": "2026-12-11T08:00:00Z"},
					{"id": "501", "text": "New post", "created_at": "2026-12-11T09:00:00Z"}
				],
				"meta": {"newest_id": "501"}
			}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	cfg := XTimelinePullConfig{
		APIBaseURL:  srv.URL,
		Handle:      "@sampleuser",
		BearerToken: "test-bearer-token",
		UserCache:   NewXUserCache(""),
		HTTPClient:  srv.Client(),
	}
	res, err := PullXTimeline(context.Background(), cfg, XTimelinePullRequest{
		Cursor: "500",
		Limit:  1, // Clamped to X API minimum 5.
	})
	if err != nil {
		t.Fatalf("PullXTimeline bearer failed: %v", err)
	}
	if !strings.Contains(seenTimelineQuery, "exclude=retweets%2Creplies") || !strings.Contains(seenTimelineQuery, "max_results=5") {
		t.Fatalf("expected exclude=retweets,replies and max_results=5, got %q", seenTimelineQuery)
	}
	if len(res.Events) != 1 || res.Events[0].ExternalID != "501" || res.Cursor != "501" {
		t.Fatalf("expected only tweet 501 after cursor 500, got %+v", res)
	}
}

func TestPullXTimelineUnconfiguredAndExtractHandle(t *testing.T) {
	res, err := PullXTimeline(context.Background(), XTimelinePullConfig{}, XTimelinePullRequest{Cursor: "123"})
	if err != nil || len(res.Events) != 0 || res.Cursor != "123" {
		t.Fatalf("expected graceful empty response when unconfigured, got %+v err=%v", res, err)
	}

	cases := []struct {
		profiles []model.Profile
		want     string
	}{
		{
			profiles: []model.Profile{
				{Network: "GitHub", Username: "sampleuser", URL: "https://github.com/sampleuser"},
				{Network: "X", Username: "@sampleuser", URL: "https://x.com/sampleuser"},
			},
			want: "sampleuser",
		},
		{
			profiles: []model.Profile{
				{Network: "Website", URL: "https://twitter.com/handle_from_url"},
			},
			want: "handle_from_url",
		},
		{
			profiles: []model.Profile{
				{Network: "Twitter", Username: "@fallbackuser", URL: "https://x.com/i/flow/login"},
			},
			want: "fallbackuser",
		},
	}
	for _, tc := range cases {
		if got := ExtractXHandle(tc.profiles); got != tc.want {
			t.Fatalf("ExtractXHandle(%+v) = %q, want %q", tc.profiles, got, tc.want)
		}
	}
}
