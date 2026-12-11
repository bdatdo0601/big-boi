package interest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
)

func TestNormalizeSubreddits(t *testing.T) {
	subs, err := NormalizeSubreddits([]string{"r/golang, /r/trmnl/", "SelfHosted", "GOLANG", "  anime + todayilearned "})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"golang", "trmnl", "SelfHosted", "anime", "todayilearned"}
	if strings.Join(subs, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", subs, want)
	}

	if _, err := NormalizeSubreddits([]string{"   "}); err == nil {
		t.Fatal("expected error for empty subreddit list")
	}
	if _, err := NormalizeSubreddits([]string{"bad/sub"}); err == nil {
		t.Fatal("expected error for invalid subreddit characters")
	}
}

func TestRedditClientOAuthTokenAndListings(t *testing.T) {
	ctx := context.Background()
	var tokenCalls atomic.Int32
	var listCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/access_token":
			user, pass, ok := r.BasicAuth()
			if !ok || user != "cid" || pass != "csecret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if !strings.Contains(r.Header.Get("User-Agent"), "by /u/datbdo") {
				t.Errorf("unexpected User-Agent: %q", r.Header.Get("User-Agent"))
			}
			n := tokenCalls.Add(1)
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "client_credentials" {
				t.Errorf("expected client_credentials, got %q", r.Form.Get("grant_type"))
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok-" + string(rune('0'+n)),
				"expires_in":   3600,
			})
		case "/r/golang/top.json":
			c := listCalls.Add(1)
			if c == 1 {
				// Simulate expired token -> client should invalidate and retry once.
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("Authorization") != "Bearer tok-2" {
				t.Errorf("expected refreshed bearer token tok-2, got %q", r.Header.Get("Authorization"))
			}
			if r.URL.Query().Get("t") != "day" || r.URL.Query().Get("raw_json") != "1" {
				t.Errorf("unexpected query params: %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"data": {
					"children": [
						{"data": {"id": "mod1", "subreddit": "golang", "title": "Sticky", "stickied": true}},
						{"data": {"id": "p1", "subreddit": "golang", "title": "Go & 1.27", "selftext": "Great release", "url": "https://go.dev/blog/127?utm_source=reddit", "permalink": "/r/golang/comments/p1/go_127/", "author": "gopher", "score": 140, "num_comments": 25, "created_utc": 1796986800, "link_flair_text": "Release"}}
					]
				}
			}`))
		case "/r/ratelimited/hot.json":
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewRedditClient(RedditConfig{
		ClientID:     "cid",
		ClientSecret: "csecret",
		Username:     "datbdo",
		TokenURL:     srv.URL + "/api/v1/access_token",
		APIBaseURL:   srv.URL,
		RequestPace:  -1,
	})

	posts, err := client.FetchSubreddit(ctx, "golang", "top", "day", 5)
	if err != nil {
		t.Fatalf("FetchSubreddit failed: %v", err)
	}
	if tokenCalls.Load() != 2 || len(posts) != 1 {
		t.Fatalf("expected 2 token calls (initial + 401 retry) and 1 non-sticky post, got tokens=%d posts=%+v", tokenCalls.Load(), posts)
	}
	if posts[0].ID != "p1" || posts[0].Score != 140 || posts[0].LinkFlairText != "Release" {
		t.Fatalf("unexpected post parsed: %+v", posts[0])
	}

	// Subsequent call should reuse cached tok-2 without hitting token endpoint.
	_, err = client.FetchSubreddit(ctx, "ratelimited", "hot", "", 5)
	if err == nil || !strings.Contains(err.Error(), "retry after 30s") {
		t.Fatalf("expected 429 retry-after error, got %v", err)
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("expected token cache reuse, got %d token calls", tokenCalls.Load())
	}
}

func TestPollerRedditSourceAndPerHostSerialization(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepo(t)

	var inFlight atomic.Int32
	var maxConcurrent atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/access_token":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "r-tok", "expires_in": 3600})
		case "/r/trmnl/top.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"children":[{"data":{"id":"tr1","subreddit":"trmnl","title":"E-ink dashboard","permalink":"/r/trmnl/comments/tr1/dash/","author":"ryan","score":88,"num_comments":12,"created_utc":1796986800}}]}}`))
		case "/r/golang/top.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"children":[{"data":{"id":"go1","subreddit":"golang","title":"Stdlib tips","url":"https://go.dev/tips","permalink":"/r/golang/comments/go1/tips/","author":"alice","score":42,"num_comments":7,"created_utc":1796983200}}]}}`))
		case "/rss1.xml", "/rss2.xml":
			cur := inFlight.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
			inFlight.Add(-1)
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>SameHost</title><item><guid>` + r.URL.Path + `</guid><title>Item ` + r.URL.Path + `</title><pubDate>Fri, 11 Dec 2026 10:00:00 +0000</pubDate></item></channel></rss>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Unconfigured Reddit client stores clear error.
	src, err := repo.UpsertFeedSource(ctx, model.FeedSource{
		ID:              "src-reddit-1",
		Name:            "Reddit Tech",
		URL:             RedditSourceURL([]string{"trmnl", "golang"}),
		Kind:            "reddit",
		Subreddits:      []string{"trmnl", "golang"},
		RedditSort:      "top",
		RedditTimeframe: "day",
		RedditLimit:     5,
		Enabled:         true,
		Tags:            []string{"reddit"},
	})
	if err != nil {
		t.Fatalf("upsert reddit source: %v", err)
	}

	unconfPoller := &Poller{Repo: repo}
	if _, err := unconfPoller.PollSource(ctx, src); err == nil || !strings.Contains(err.Error(), "BIGBOI_REDDIT_CLIENT_ID") {
		t.Fatalf("expected unconfigured error mentioning BIGBOI_REDDIT_CLIENT_ID, got %v", err)
	}

	redditClient := NewRedditClient(RedditConfig{
		ClientID:     "cid",
		ClientSecret: "csecret",
		Username:     "datbdo",
		TokenURL:     srv.URL + "/api/v1/access_token",
		APIBaseURL:   srv.URL,
		RequestPace:  -1,
	})
	poller := &Poller{
		Repo:              repo,
		RedditClient:      redditClient,
		AllowPrivateHosts: true,
	}

	res, err := poller.PollSource(ctx, src)
	if err != nil {
		t.Fatalf("poll reddit source: %v", err)
	}
	if res.Upserted != 2 {
		t.Fatalf("expected 2 reddit posts upserted, got %+v", res)
	}

	items, err := repo.ListFeedItems(ctx, src.ID)
	if err != nil || len(items) != 2 {
		t.Fatalf("expected 2 items in repo, got %d err=%v", len(items), err)
	}
	if items[0].SourceName != "r/trmnl" || !strings.Contains(items[0].Summary, "▲ 88 · 12 comments") {
		t.Fatalf("unexpected reddit feed item: %+v", items[0])
	}

	// Mute item and re-poll -> muted state persists.
	items[0].Muted = true
	_, _ = repo.UpsertFeedItem(ctx, items[0])
	_, _ = poller.PollSource(ctx, src)
	afterMute, _ := repo.GetFeedItem(ctx, items[0].ID)
	if !afterMute.Muted {
		t.Fatal("expected muted flag preserved across Reddit re-poll")
	}

	// Same-host RSS feeds in PollAll must serialize (maxConcurrent == 1).
	_, _ = repo.UpsertFeedSource(ctx, model.FeedSource{ID: "src-h1", Name: "H1", URL: srv.URL + "/rss1.xml", Enabled: true})
	_, _ = repo.UpsertFeedSource(ctx, model.FeedSource{ID: "src-h2", Name: "H2", URL: srv.URL + "/rss2.xml", Enabled: true})
	batch, err := poller.PollAll(ctx)
	if err != nil {
		t.Fatalf("PollAll: %v", err)
	}
	if batch.SourcesPolled != 3 {
		t.Fatalf("expected 3 enabled sources polled, got %+v", batch)
	}
	if maxConcurrent.Load() > 1 {
		t.Fatalf("expected same-host RSS requests serialized (maxConcurrent=1), got %d", maxConcurrent.Load())
	}
}
