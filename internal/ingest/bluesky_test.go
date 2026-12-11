package ingest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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

func TestPullBlueskyFeedExtractsEmbedImages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"feed": [
				{
					"post": {
						"uri": "at://did:plc:abc/app.bsky.feed.post/imgpost",
						"cid": "cidImg",
						"indexedAt": "2026-12-10T11:00:00Z",
						"author": {"handle": "example.bsky.social"},
						"record": {"text": "Photo post", "createdAt": "2026-12-10T11:00:00Z"},
						"embed": {
							"$type": "app.bsky.embed.images#view",
							"images": [
								{"thumb": "https://cdn.bsky.app/thumb1", "fullsize": "https://cdn.bsky.app/full1"},
								{"thumb": "https://cdn.bsky.app/thumb2", "fullsize": ""}
							]
						}
					}
				},
				{
					"post": {
						"uri": "at://did:plc:abc/app.bsky.feed.post/rwmpost",
						"cid": "cidRwm",
						"indexedAt": "2026-12-10T10:30:00Z",
						"author": {"handle": "example.bsky.social"},
						"record": {"text": "Quote with media", "createdAt": "2026-12-10T10:30:00Z"},
						"embed": {
							"$type": "app.bsky.embed.recordWithMedia#view",
							"media": {
								"$type": "app.bsky.embed.images#view",
								"images": [
									{"thumb": "https://cdn.bsky.app/rwm-thumb", "fullsize": "https://cdn.bsky.app/rwm-full"},
									{"thumb": "https://cdn.bsky.app/rwm-thumb", "fullsize": "https://cdn.bsky.app/rwm-full"}
								]
							}
						}
					}
				}
			]
		}`))
	}))
	defer srv.Close()

	res, err := PullBlueskyFeed(context.Background(), BlueskyPullConfig{
		BaseURL:    srv.URL,
		Handle:     "example.bsky.social",
		HTTPClient: srv.Client(),
	}, BlueskyPullRequest{})
	if err != nil {
		t.Fatalf("PullBlueskyFeed failed: %v", err)
	}
	if len(res.Events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(res.Events))
	}
	imgs0, ok0 := res.Events[0].Payload["images"].([]string)
	if !ok0 || len(imgs0) != 2 || imgs0[0] != "https://cdn.bsky.app/full1" || imgs0[1] != "https://cdn.bsky.app/thumb2" {
		t.Fatalf("unexpected images on event 0: %#v", res.Events[0].Payload["images"])
	}
	imgs1, ok1 := res.Events[1].Payload["images"].([]string)
	if !ok1 || len(imgs1) != 1 || imgs1[0] != "https://cdn.bsky.app/rwm-full" {
		t.Fatalf("unexpected deduplicated recordWithMedia images: %#v", res.Events[1].Payload["images"])
	}
}

func TestParseBlueskyPostATURIAndFetchImages(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"https://bsky.app/profile/datbdo.bsky.social/post/3n4ehxoojus26", "at://datbdo.bsky.social/app.bsky.feed.post/3n4ehxoojus26", true},
		{"https://www.bsky.app/profile/@datbdo.bsky.social/post/3n4ehxoojus26/?foo=1#bar", "at://datbdo.bsky.social/app.bsky.feed.post/3n4ehxoojus26", true},
		{"at://did:plc:pg5/app.bsky.feed.post/3n4ehxoojus26", "at://did:plc:pg5/app.bsky.feed.post/3n4ehxoojus26", true},
		{"https://x.com/user/status/123", "", false},
		{"not-a-url", "", false},
	}
	for _, tc := range cases {
		got, ok := ParseBlueskyPostATURI(tc.in)
		if ok != tc.wantOK || got != tc.want {
			t.Fatalf("ParseBlueskyPostATURI(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/xrpc/app.bsky.feed.getPostThread" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		uri := r.URL.Query().Get("uri")
		switch uri {
		case "at://datbdo.bsky.social/app.bsky.feed.post/multi":
			_, _ = w.Write([]byte(`{"thread":{"post":{"uri":"at://did:plc:x/app.bsky.feed.post/multi","embed":{"$type":"app.bsky.embed.images#view","images":[{"fullsize":"https://cdn.bsky.app/1"},{"fullsize":"https://cdn.bsky.app/2"},{"fullsize":"https://cdn.bsky.app/3"}]}}}}`))
		case "at://datbdo.bsky.social/app.bsky.feed.post/single":
			_, _ = w.Write([]byte(`{"thread":{"post":{"uri":"at://did:plc:x/app.bsky.feed.post/single","embed":{"$type":"app.bsky.embed.images#view","images":[{"fullsize":"https://cdn.bsky.app/only"}]}}}}`))
		case "at://datbdo.bsky.social/app.bsky.feed.post/textonly":
			_, _ = w.Write([]byte(`{"thread":{"post":{"uri":"at://did:plc:x/app.bsky.feed.post/textonly"}}}`))
		case "at://datbdo.bsky.social/app.bsky.feed.post/missing":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	cfg := BlueskyPullConfig{BaseURL: srv.URL, HTTPClient: srv.Client()}

	multi, err := FetchBlueskyPostImages(context.Background(), cfg, "https://bsky.app/profile/datbdo.bsky.social/post/multi")
	if err != nil || len(multi) != 3 {
		t.Fatalf("expected 3 images, got %+v err=%v", multi, err)
	}
	single, err := FetchBlueskyPostImages(context.Background(), cfg, "https://bsky.app/profile/datbdo.bsky.social/post/single")
	if err != nil || len(single) != 1 || single[0] != "https://cdn.bsky.app/only" {
		t.Fatalf("expected 1 image, got %+v err=%v", single, err)
	}
	none, err := FetchBlueskyPostImages(context.Background(), cfg, "https://bsky.app/profile/datbdo.bsky.social/post/textonly")
	if err != nil || len(none) != 0 {
		t.Fatalf("expected 0 images, got %+v err=%v", none, err)
	}
	missing, err := FetchBlueskyPostImages(context.Background(), cfg, "https://bsky.app/profile/datbdo.bsky.social/post/missing")
	if err != nil || missing != nil {
		t.Fatalf("expected nil, nil for 404, got %+v err=%v", missing, err)
	}
	if _, err := FetchBlueskyPostImages(context.Background(), cfg, "https://bsky.app/profile/datbdo.bsky.social/post/boom"); err == nil {
		t.Fatalf("expected error on HTTP 500")
	}
}

func TestDecodeBlueskyTIDTimestamp(t *testing.T) {
	ts, ok := ExtractBlueskyPostTimestamp("https://bsky.app/profile/sampleuser.bsky.social/post/3n4ehxoojus26")
	if !ok {
		t.Fatalf("expected valid TID timestamp for 3n4ehxoojus26")
	}
	if got := ts.UTC().Truncate(time.Second).Format(time.RFC3339); got != "2026-12-11T03:42:30Z" {
		t.Fatalf("ExtractBlueskyPostTimestamp = %q, want 2026-12-11T03:42:30Z", got)
	}

	if _, ok := DecodeBlueskyTIDTimestamp("short"); ok {
		t.Fatalf("expected short TID to return false")
	}
	if _, ok := DecodeBlueskyTIDTimestamp("0000000000000"); ok {
		t.Fatalf("expected invalid alphabet TID to return false")
	}
	if _, ok := ExtractBlueskyPostTimestamp("https://bsky.app/profile/sampleuser.bsky.social/post/post2"); ok {
		t.Fatalf("expected synthetic non-TID rkey to return false")
	}
}

func TestFetchBlueskyPostDetailsRichMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/xrpc/app.bsky.feed.getPostThread" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"thread": {
				"post": {
					"uri": "at://did:plc:sample/app.bsky.feed.post/3n4ehxoojus26",
					"likeCount": 19,
					"repostCount": 4,
					"replyCount": 2,
					"quoteCount": 1,
					"bookmarkCount": 6,
					"author": {
						"handle": "sampleuser.bsky.social",
						"displayName": "Sample User",
						"avatar": "https://cdn.bsky.app/img/avatar/sample.jpg"
					},
					"record": {
						"text": "Checking out Bluesky embeds",
						"createdAt": "2026-12-11T03:42:30Z",
						"langs": ["en"]
					},
					"embed": {
						"$type": "app.bsky.embed.recordWithMedia#view",
						"media": {
							"$type": "app.bsky.embed.images#view",
							"images": [
								{
									"fullsize": "https://cdn.bsky.app/img/feed_fullsize/photo1.jpg",
									"alt": "Sunset over skyline"
								}
							],
							"external": {
								"uri": "https://example.com/article",
								"title": "Sample External Article",
								"description": "External summary",
								"thumb": "https://cdn.bsky.app/img/thumb.jpg"
							}
						},
						"record": {
							"record": {
								"$type": "app.bsky.embed.record#viewRecord",
								"uri": "at://did:plc:quoted/app.bsky.feed.post/3kquoted12345",
								"author": {"handle": "other.bsky.social", "displayName": "Other User"},
								"value": {"text": "Original Bluesky thought", "createdAt": "2026-12-10T10:00:00Z"}
							}
						}
					}
				}
			}
		}`))
	}))
	defer srv.Close()

	details, err := FetchBlueskyPostDetails(
		context.Background(),
		BlueskyPullConfig{BaseURL: srv.URL, HTTPClient: srv.Client()},
		"https://bsky.app/profile/sampleuser.bsky.social/post/3n4ehxoojus26",
	)
	if err != nil {
		t.Fatalf("FetchBlueskyPostDetails failed: %v", err)
	}
	if details == nil || len(details.ImageURLs) != 1 || details.ImageURLs[0] != "https://cdn.bsky.app/img/feed_fullsize/photo1.jpg" {
		t.Fatalf("unexpected ImageURLs: %+v", details)
	}
	m := details.Meta
	if m == nil {
		t.Fatalf("expected non-nil Meta")
	}
	if m.AuthorName != "Sample User" || m.AuthorHandle != "sampleuser.bsky.social" || m.AuthorAvatarURL == "" || m.Language != "en" {
		t.Fatalf("unexpected author/lang meta: %+v", m)
	}
	if m.Likes != 19 || m.Reposts != 4 || m.Replies != 2 || m.Quotes != 1 || m.Bookmarks != 6 {
		t.Fatalf("unexpected reaction counts: %+v", m)
	}
	if len(m.MediaAlts) != 1 || m.MediaAlts[0] != "Sunset over skyline" {
		t.Fatalf("unexpected mediaAlts: %+v", m.MediaAlts)
	}
	if m.LinkCard == nil || m.LinkCard.Title != "Sample External Article" || m.LinkCard.Domain != "example.com" {
		t.Fatalf("unexpected linkCard: %+v", m.LinkCard)
	}
	if m.Quote == nil || m.Quote.AuthorHandle != "other.bsky.social" || m.Quote.Text != "Original Bluesky thought" {
		t.Fatalf("unexpected quote: %+v", m.Quote)
	}
}
