package ingest

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

func TestXOAuth2PKCEFlowRefreshAndTimeline(t *testing.T) {
	// 1. Authorize URL formatting.
	authURL, err := BuildXOAuth2AuthorizeURL(XTimelinePullConfig{
		ClientID: "client-id-123",
	}, "https://bigboi.fleet.datbdo.com/api/events/x/oauth/callback", "st-1", "chal-1")
	if err != nil {
		t.Fatalf("BuildXOAuth2AuthorizeURL failed: %v", err)
	}
	if !strings.HasPrefix(authURL, "https://x.com/i/oauth2/authorize?") ||
		!strings.Contains(authURL, "response_type=code") ||
		!strings.Contains(authURL, "code_challenge_method=S256") ||
		!strings.Contains(authURL, "scope=tweet.read%20users.read%20offline.access") {
		t.Fatalf("unexpected authorize URL: %s", authURL)
	}

	// 2. Confidential vs Public client code exchange + refresh rotation + concurrent refresh serialization.
	var usersMeCalls atomic.Int32
	var refreshCalls atomic.Int32
	var seenQueries []string
	var seenQueryMu sync.Mutex
	var arm401 atomic.Bool
	var first401Fired atomic.Bool

	expectedBasic := "Basic " + base64.StdEncoding.EncodeToString([]byte("client-id-123:client-secret-xyz"))
	nowFixed := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/2/oauth2/token":
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			grant := r.Form.Get("grant_type")
			switch grant {
			case "authorization_code":
				if r.Form.Get("code") == "public-code" {
					if r.Header.Get("Authorization") != "" || r.Form.Get("client_id") != "public-client" {
						t.Fatalf("expected public client_id form param without Basic auth, hdr=%q form=%v", r.Header.Get("Authorization"), r.Form)
					}
					_, _ = w.Write([]byte(`{"token_type":"bearer","expires_in":7200,"access_token":"pub-access-1","refresh_token":"pub-refresh-1","scope":"tweet.read users.read offline.access"}`))
					return
				}
				if r.Header.Get("Authorization") != expectedBasic || r.Form.Get("client_secret") != "" {
					t.Fatalf("expected Basic auth and no client_secret in form body, hdr=%q form=%v", r.Header.Get("Authorization"), r.Form)
				}
				_, _ = w.Write([]byte(`{"token_type":"bearer","expires_in":7200,"access_token":"acc-1","refresh_token":"ref-1","scope":"tweet.read users.read offline.access"}`))
			case "refresh_token":
				if r.Header.Get("Authorization") != expectedBasic {
					t.Fatalf("expected Basic auth on refresh, got %q", r.Header.Get("Authorization"))
				}
				n := refreshCalls.Add(1)
				rt := r.Form.Get("refresh_token")
				switch rt {
				case "ref-1":
					_, _ = w.Write([]byte(`{"token_type":"bearer","expires_in":7200,"access_token":"acc-2","refresh_token":"ref-2","scope":"tweet.read users.read offline.access"}`))
				case "ref-2":
					_, _ = w.Write([]byte(`{"token_type":"bearer","expires_in":7200,"access_token":"acc-3","refresh_token":"ref-3","scope":"tweet.read users.read offline.access"}`))
				default:
					t.Fatalf("unexpected stale/reused refresh_token #%d: %q", n, rt)
				}
			default:
				t.Fatalf("unexpected grant_type: %q", grant)
			}

		case "/2/users/me":
			if r.Header.Get("Authorization") != "Bearer acc-1" {
				t.Fatalf("expected Bearer acc-1 on /2/users/me, got %q", r.Header.Get("Authorization"))
			}
			usersMeCalls.Add(1)
			_, _ = w.Write([]byte(`{"data":{"id":"424242","username":"exampleuser"}}`))

		case "/2/users/424242/tweets":
			authHdr := r.Header.Get("Authorization")
			if arm401.Load() && authHdr == "Bearer acc-2" && first401Fired.CompareAndSwap(false, true) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"title":"Unauthorized","status":401,"detail":"Unauthorized"}`))
				return
			}
			if authHdr != "Bearer acc-1" && authHdr != "Bearer acc-2" && authHdr != "Bearer acc-3" {
				t.Fatalf("unexpected Authorization header on timeline fetch: %q", authHdr)
			}
			seenQueryMu.Lock()
			seenQueries = append(seenQueries, r.URL.RawQuery)
			seenQueryMu.Unlock()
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

	// Public client exchange test.
	pubTok, err := ExchangeXOAuth2Code(context.Background(), XTimelinePullConfig{
		APIBaseURL: srv.URL,
		ClientID:   "public-client",
		HTTPClient: srv.Client(),
	}, "public-code", "https://example.com/cb", "ver-pub")
	if err != nil || pubTok.AccessToken != "pub-access-1" {
		t.Fatalf("public ExchangeXOAuth2Code failed: %+v err=%v", pubTok, err)
	}

	// Confidential client exchange + token store persistence.
	dataDir := t.TempDir()
	tokenStore := NewXOAuth2TokenStore(dataDir)
	userCache := NewXUserCache(dataDir)
	cfg := XTimelinePullConfig{
		APIBaseURL:   srv.URL,
		ClientID:     "client-id-123",
		ClientSecret: "client-secret-xyz",
		TokenStore:   tokenStore,
		UserCache:    userCache,
		HTTPClient:   srv.Client(),
		Now:          func() time.Time { return nowFixed },
	}
	if cfg.AuthMode() != "oauth2_unconnected" {
		t.Fatalf("expected oauth2_unconnected before token save, got %q", cfg.AuthMode())
	}
	// Unconnected OAuth 2.0 pull returns empty events without error.
	unconnRes, err := PullXTimeline(context.Background(), cfg, XTimelinePullRequest{Cursor: "100"})
	if err != nil || len(unconnRes.Events) != 0 || unconnRes.Cursor != "100" {
		t.Fatalf("expected graceful empty response when oauth2_unconnected, got %+v err=%v", unconnRes, err)
	}

	tok, err := ExchangeXOAuth2Code(context.Background(), cfg, "conf-code", "https://example.com/cb", "ver-conf")
	if err != nil || tok.AccessToken != "acc-1" || tok.RefreshToken != "ref-1" {
		t.Fatalf("confidential ExchangeXOAuth2Code failed: %+v err=%v", tok, err)
	}
	if err := tokenStore.Save(tok); err != nil {
		t.Fatal(err)
	}
	if cfg.AuthMode() != "oauth2" {
		t.Fatalf("expected oauth2 auth mode after token save, got %q", cfg.AuthMode())
	}

	first, err := PullXTimeline(context.Background(), cfg, XTimelinePullRequest{})
	if err != nil {
		t.Fatalf("first PullXTimeline failed: %v", err)
	}
	if len(first.Events) != 2 || first.Cursor != "2002" {
		t.Fatalf("expected 2 top-level/quote tweets and cursor=2002, got %+v", first)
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

	// Reload token store + user cache from disk and advance clock past expiry -> concurrent pulls must refresh ref-1 once to ref-2!
	reloadedTokens := NewXOAuth2TokenStore(dataDir)
	reloadedCache := NewXUserCache(dataDir)
	cfgExpired := cfg
	cfgExpired.TokenStore = reloadedTokens
	cfgExpired.UserCache = reloadedCache
	cfgExpired.Now = func() time.Time { return nowFixed.Add(119 * time.Minute) } // within 2m buffer -> triggers proactive refresh ref-1 -> acc-2/ref-2

	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, pErr := PullXTimeline(context.Background(), cfgExpired, XTimelinePullRequest{Cursor: first.Cursor})
			if pErr != nil {
				errs <- pErr
				return
			}
			if len(res.Events) != 0 || res.Cursor != "2002" {
				errs <- context.DeadlineExceeded
			}
		}()
	}
	wg.Wait()
	close(errs)
	for pErr := range errs {
		t.Fatalf("concurrent PullXTimeline failed: %v", pErr)
	}
	if refreshCalls.Load() != 1 {
		t.Fatalf("expected single serialized refresh call across concurrent pulls, got %d", refreshCalls.Load())
	}
	if usersMeCalls.Load() != 1 {
		t.Fatalf("expected /2/users/me called once across polls, got %d", usersMeCalls.Load())
	}

	// Force HTTP 401 on acc-2 -> triggers refresh ref-2 -> acc-3/ref-3 and retries timeline fetch.
	arm401.Store(true)
	cfgRetry := cfgExpired
	cfgRetry.Now = func() time.Time { return nowFixed.Add(125 * time.Minute) } // acc-2 expires at +240m, so proactive check won't fire; 401 forces refresh!
	retryRes, err := PullXTimeline(context.Background(), cfgRetry, XTimelinePullRequest{Cursor: first.Cursor})
	if err != nil || retryRes.Cursor != "2002" {
		t.Fatalf("401 retry PullXTimeline failed: %+v err=%v", retryRes, err)
	}
	if refreshCalls.Load() != 2 {
		t.Fatalf("expected 401 retry to trigger second refresh, got %d", refreshCalls.Load())
	}
	latestTok, ok := NewXOAuth2TokenStore(dataDir).Get()
	if !ok || latestTok.AccessToken != "acc-3" || latestTok.RefreshToken != "ref-3" || latestTok.UserID != "424242" {
		t.Fatalf("expected rotated acc-3/ref-3 persisted on disk, got %+v ok=%v", latestTok, ok)
	}
	if err := reloadedTokens.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, ok := NewXOAuth2TokenStore(dataDir).Get(); ok {
		t.Fatalf("expected cleared token store to be empty on disk")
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

func TestDecodeXSnowflakeTimestamp(t *testing.T) {
	cases := []struct {
		urlOrID string
		isURL   bool
		wantISO string
		wantOK  bool
	}{
		{"1885594574334103911", false, "2025-02-01T07:42:33Z", true},
		{"1642142075465478144", false, "2023-04-01T12:29:14Z", true},
		{"977960771241070594", false, "2018-03-25T17:29:52Z", true},
		{"https://x.com/sampleuser/status/981750977660424193", true, "2018-04-05T04:30:47Z", true},
		{"2002", false, "", false},
		{"987654", false, "", false},
		{"https://x.com/exampleuser/status/987654", true, "", false},
		{"not-a-snowflake", false, "", false},
	}
	for _, tc := range cases {
		var (
			got time.Time
			ok  bool
		)
		if tc.isURL {
			got, ok = ExtractXTweetTimestamp(tc.urlOrID)
		} else {
			got, ok = DecodeXSnowflakeTimestamp(tc.urlOrID)
		}
		if ok != tc.wantOK {
			t.Fatalf("decode(%q) ok=%v, want %v (got=%s)", tc.urlOrID, ok, tc.wantOK, got)
		}
		if ok && got.UTC().Truncate(time.Second).Format(time.RFC3339) != tc.wantISO {
			t.Fatalf("decode(%q) = %s, want %s", tc.urlOrID, got.UTC().Format(time.RFC3339), tc.wantISO)
		}
	}
}

func TestFetchXPostDetailsRichMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tweet-result" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"__typename": "Tweet",
			"favorite_count": 42,
			"conversation_count": 5,
			"retweet_count": 7,
			"quote_count": 3,
			"bookmark_count": 11,
			"views": {"count": "12500"},
			"lang": "en",
			"isEdited": true,
			"user": {
				"name": "Sample User",
				"screen_name": "sampleuser",
				"profile_image_url_https": "https://pbs.twimg.com/profile_images/sample/avatar.jpg",
				"verified": false,
				"is_blue_verified": true
			},
			"mediaDetails": [
				{
					"type": "photo",
					"media_url_https": "https://pbs.twimg.com/media/sample1.jpg",
					"ext_alt_text": "Terminal screenshot showing build pass"
				}
			],
			"card": {
				"name": "summary_large_image",
				"url": "https://t.co/short",
				"binding_values": {
					"card_url": {"type": "STRING", "string_value": "https://example.com/posts/release"},
					"title": {"type": "STRING", "string_value": "Example Release Notes"},
					"description": {"type": "STRING", "string_value": "Fast incremental static builds"},
					"domain": {"type": "STRING", "string_value": "example.com"},
					"summary_photo_image_large": {"type": "IMAGE", "image_value": {"url": "https://example.com/og.png"}}
				}
			},
			"quoted_tweet": {
				"id_str": "1700000000000000001",
				"text": "Quoted insight &amp; details",
				"created_at": "2024-09-01T10:00:00.000Z",
				"user": {"name": "Quote Author", "screen_name": "quoteauthor"}
			}
		}`))
	}))
	defer srv.Close()

	details, err := FetchXPostDetails(
		context.Background(),
		XPullConfig{BaseURL: srv.URL, HTTPClient: srv.Client()},
		"https://x.com/sampleuser/status/1885594574334103911",
	)
	if err != nil {
		t.Fatalf("FetchXPostDetails failed: %v", err)
	}
	if details == nil || len(details.ImageURLs) != 1 || details.ImageURLs[0] != "https://pbs.twimg.com/media/sample1.jpg" {
		t.Fatalf("unexpected ImageURLs: %+v", details)
	}
	m := details.Meta
	if m == nil {
		t.Fatalf("expected non-nil Meta")
	}
	if m.AuthorName != "Sample User" || m.AuthorHandle != "sampleuser" || !m.Verified || !m.Edited || m.Language != "en" {
		t.Fatalf("unexpected author/flags meta: %+v", m)
	}
	if m.Likes != 42 || m.Replies != 5 || m.Reposts != 7 || m.Quotes != 3 || m.Bookmarks != 11 || m.Views != 12500 {
		t.Fatalf("unexpected reaction counts: %+v", m)
	}
	if len(m.MediaAlts) != 1 || m.MediaAlts[0] != "Terminal screenshot showing build pass" {
		t.Fatalf("unexpected mediaAlts: %+v", m.MediaAlts)
	}
	if m.LinkCard == nil || m.LinkCard.Title != "Example Release Notes" || m.LinkCard.Domain != "example.com" || m.LinkCard.ImageURL != "https://example.com/og.png" {
		t.Fatalf("unexpected linkCard: %+v", m.LinkCard)
	}
	if m.Quote == nil || m.Quote.AuthorHandle != "quoteauthor" || m.Quote.Text != "Quoted insight & details" || m.Quote.URL != "https://x.com/quoteauthor/status/1700000000000000001" {
		t.Fatalf("unexpected quote: %+v", m.Quote)
	}
}
