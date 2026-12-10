package ingest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
)

func TestPullBlueskyFeedCursorAndFiltering(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/xrpc/app.bsky.feed.getAuthorFeed" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Get("actor") != "example.bsky.social" {
			t.Fatalf("unexpected actor: %s", r.URL.Query().Get("actor"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"feed": [
				{
					"post": {
						"uri": "at://did:plc:abc/app.bsky.feed.post/post2",
						"cid": "cid2",
						"indexedAt": "2026-12-10T10:00:00Z",
						"author": {"handle": "example.bsky.social"},
						"record": {"text": "Newest post", "createdAt": "2026-12-10T10:00:00Z"}
					}
				},
				{
					"reason": {"$type": "app.bsky.feed.defs#reasonRepost"},
					"post": {
						"uri": "at://did:plc:other/app.bsky.feed.post/repost1",
						"cid": "cidR",
						"indexedAt": "2026-12-10T09:30:00Z",
						"author": {"handle": "other.bsky.social"},
						"record": {"text": "Reposted content", "createdAt": "2026-12-10T09:30:00Z"}
					}
				},
				{
					"post": {
						"uri": "at://did:plc:abc/app.bsky.feed.post/post1",
						"cid": "cid1",
						"indexedAt": "2026-12-10T08:00:00Z",
						"author": {"handle": "example.bsky.social"},
						"record": {"text": "Older post", "createdAt": "2026-12-10T08:00:00Z"}
					}
				}
			]
		}`))
	}))
	defer srv.Close()

	cfg := BlueskyPullConfig{
		BaseURL:    srv.URL,
		Handle:     "example.bsky.social",
		HTTPClient: srv.Client(),
	}

	first, err := PullBlueskyFeed(context.Background(), cfg, BlueskyPullRequest{})
	if err != nil {
		t.Fatalf("first pull failed: %v", err)
	}
	if len(first.Events) != 2 {
		t.Fatalf("expected 2 non-repost items, got %d: %+v", len(first.Events), first.Events)
	}
	if first.Events[0].Type != "bluesky.post" || first.Events[0].DedupeKey != first.Events[0].ExternalID || first.Events[0].Summary != "Newest post" {
		t.Fatalf("unexpected canonical pull fields: %+v", first.Events[0])
	}
	if first.Events[0].Payload["timestamp"] != "2026-12-10T10:00:00Z" {
		t.Fatalf("expected payload.timestamp populated, got %+v", first.Events[0].Payload)
	}
	if first.Events[0].URL != "https://bsky.app/profile/example.bsky.social/post/post2" {
		t.Fatalf("unexpected post URL: %s", first.Events[0].URL)
	}
	if first.Cursor != "2026-12-10T10:00:00Z" {
		t.Fatalf("unexpected cursor: %q", first.Cursor)
	}

	// Incremental pull with previous cursor should return only items strictly newer than cursor.
	second, err := PullBlueskyFeed(context.Background(), cfg, BlueskyPullRequest{Cursor: "2026-12-10T08:00:00Z"})
	if err != nil {
		t.Fatalf("second pull failed: %v", err)
	}
	if len(second.Events) != 1 || second.Events[0].ExternalID != "at://did:plc:abc/app.bsky.feed.post/post2" {
		t.Fatalf("expected only post2 after cursor, got %+v", second.Events)
	}

	// No new posts when cursor matches newest timestamp.
	third, err := PullBlueskyFeed(context.Background(), cfg, BlueskyPullRequest{Cursor: first.Cursor})
	if err != nil {
		t.Fatalf("third pull failed: %v", err)
	}
	if len(third.Events) != 0 || third.Cursor != first.Cursor {
		t.Fatalf("expected 0 items and preserved cursor, got %+v", third)
	}
}

func TestPullBlueskyFeedEmptyHandleAndPortfolioExtract(t *testing.T) {
	res, err := PullBlueskyFeed(context.Background(), BlueskyPullConfig{}, BlueskyPullRequest{})
	if err != nil || len(res.Events) != 0 {
		t.Fatalf("expected empty response without error, got %+v err=%v", res, err)
	}

	got := ExtractBlueskyHandle([]model.Profile{
		{Network: "GitHub", Username: "example-user", URL: "https://github.com/example-user"},
		{Network: "Bluesky", Username: "example.bsky.social", URL: "https://bsky.app/profile/example.bsky.social"},
	})
	if got != "example.bsky.social" {
		t.Fatalf("expected example.bsky.social, got %q", got)
	}
}
