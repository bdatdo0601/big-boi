package ingest

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func makeTestPNGBytes(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSocialMediaEnricherBackfillAndFallback(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	png1 := makeTestPNGBytes(t, color.RGBA{R: 255, A: 255})
	png2 := makeTestPNGBytes(t, color.RGBA{G: 255, A: 255})
	png3 := makeTestPNGBytes(t, color.RGBA{B: 255, A: 255})

	var srvURL string
	bskyFail := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bsky/xrpc/app.bsky.feed.getPostThread":
			uri := r.URL.Query().Get("uri")
			if strings.HasSuffix(uri, "/trip") {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"thread":{"post":{"embed":{"$type":"app.bsky.embed.images#view","images":[{"fullsize":"` + srvURL + `/cdn/bsky-no-ext-1"},{"fullsize":"` + srvURL + `/cdn/bsky-no-ext-2"}]}}}}`))
				return
			}
			if strings.HasSuffix(uri, "/retry") {
				if bskyFail {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"thread":{"post":{"embed":{"$type":"app.bsky.embed.images#view","images":[{"fullsize":"` + srvURL + `/cdn/bsky-retry"}]}}}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"thread":{"post":{}}}`))
		case "/x/tweet-result":
			switch r.URL.Query().Get("id") {
			case "2001":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"__typename":"Tweet","mediaDetails":[{"type":"photo","media_url_https":"` + srvURL + `/cdn/x-ok.png"},{"type":"photo","media_url_https":"` + srvURL + `/cdn/x-fail.png"}]}`))
			case "2002":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"__typename":"Tweet"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		case "/cdn/bsky-no-ext-1":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(png1)
		case "/cdn/bsky-no-ext-2":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png2)
		case "/cdn/bsky-retry":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png3)
		case "/cdn/x-ok.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png3)
		case "/cdn/x-fail.png":
			w.WriteHeader(http.StatusBadGateway)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	posts := []model.Post{
		{
			ID: "p-bsky-trip", Slug: "bsky-trip", Title: "Trip", Kind: "thought", Source: "bluesky",
			Status: "published", Published: true, Body: "Trip",
			ExternalURL: "https://bsky.app/profile/datbdo.bsky.social/post/trip",
			UpdatedAt:   "2026-12-10T10:00:00Z",
		},
		{
			ID: "p-bsky-retry", Slug: "bsky-retry", Title: "Retry", Kind: "thought", Source: "bluesky",
			Status: "published", Published: true, Body: "Retry",
			ExternalURL: "https://bsky.app/profile/datbdo.bsky.social/post/retry",
			UpdatedAt:   "2026-12-10T10:00:00Z",
		},
		{
			ID: "p-x-media", Slug: "x-media", Title: "X Media", Kind: "thought", Source: "x",
			Status: "published", Published: true, Body: "X Media",
			ExternalURL: "https://x.com/datbacdo/status/2001",
			UpdatedAt:   "2026-12-10T10:00:00Z",
		},
		{
			ID: "p-x-nomedia", Slug: "x-nomedia", Title: "X No Media", Kind: "thought", Source: "x",
			Status: "published", Published: true, Body: "X No Media",
			ExternalURL: "https://x.com/datbacdo/status/2002",
			UpdatedAt:   "2026-12-10T10:00:00Z",
		},
		{
			ID: "p-ig-ignored", Slug: "ig-ignored", Title: "IG", Kind: "thought", Source: "instagram",
			Status: "published", Published: true, Body: "IG",
			ExternalURL: "https://www.instagram.com/p/C123/",
			UpdatedAt:   "2026-12-10T10:00:00Z",
		},
		{
			ID: "p-obsidian-ignored", Slug: "obs-ignored", Title: "Obs", Kind: "article", Source: "obsidian",
			Status: "published", Published: true, Body: "Obs",
			ExternalURL: "https://bsky.app/profile/datbdo.bsky.social/post/trip",
			UpdatedAt:   "2026-12-10T10:00:00Z",
		},
		{
			ID: "p-already-resolved", Slug: "already-resolved", Title: "Resolved", Kind: "thought", Source: "bluesky",
			Status: "published", Published: true, Body: "Resolved",
			ExternalURL: "https://bsky.app/profile/datbdo.bsky.social/post/trip",
			EmbedStatus: "resolved",
			UpdatedAt:   "2026-12-10T10:00:00Z",
		},
	}
	for _, p := range posts {
		if _, err := repo.UpsertPost(ctx, p); err != nil {
			t.Fatal(err)
		}
	}

	mediaStore := media.NewLocalObjectStore(t.TempDir())
	enricher := &SocialMediaEnricher{
		Repo:           repo,
		MediaStore:     mediaStore,
		HTTPClient:     srv.Client(),
		BlueskyBaseURL: srv.URL + "/bsky",
		XBaseURL:       srv.URL + "/x",
	}

	rep1, err := enricher.BackfillSocialPostMedia(ctx)
	if err != nil {
		t.Fatalf("Backfill #1 failed: %v", err)
	}
	if rep1.Checked != 4 || rep1.Enriched != 2 || rep1.NoMedia != 1 || rep1.Failed != 1 {
		t.Fatalf("unexpected Backfill #1 report: %+v", rep1)
	}

	// Verify Bluesky extensionless images were mirrored as asset://social-* artifacts.
	bskyTrip, err := repo.GetPost(ctx, "p-bsky-trip")
	if err != nil || bskyTrip == nil {
		t.Fatalf("GetPost(p-bsky-trip): %v", err)
	}
	if bskyTrip.EmbedStatus != "resolved" || len(bskyTrip.MediaAssetKeys) != 2 {
		t.Fatalf("unexpected bsky trip post: %+v", bskyTrip)
	}
	if !strings.HasPrefix(bskyTrip.MediaAssetKeys[0], "asset://social-") || bskyTrip.CoverAssetKey != bskyTrip.MediaAssetKeys[0] {
		t.Fatalf("expected mirrored asset://social- keys, got %+v cover=%q", bskyTrip.MediaAssetKeys, bskyTrip.CoverAssetKey)
	}
	art, err := repo.GetArtifactByKey(ctx, bskyTrip.MediaAssetKeys[0])
	if err != nil || art == nil || art.Visibility != "public" || art.Width != 4 || art.Height != 4 {
		t.Fatalf("unexpected mirrored artifact: %+v err=%v", art, err)
	}

	// Verify X post mirrored first image and fell back to HTTPS URL when second image failed.
	xMedia, err := repo.GetPost(ctx, "p-x-media")
	if err != nil || xMedia == nil {
		t.Fatalf("GetPost(p-x-media): %v", err)
	}
	if xMedia.EmbedStatus != "resolved" || len(xMedia.MediaAssetKeys) != 2 {
		t.Fatalf("unexpected X media post: %+v", xMedia)
	}
	if !strings.HasPrefix(xMedia.MediaAssetKeys[0], "asset://social-") || xMedia.MediaAssetKeys[1] != srvURL+"/cdn/x-fail.png" {
		t.Fatalf("expected asset + remote fallback, got %+v", xMedia.MediaAssetKeys)
	}

	// Verify 0-image post marked no_media and skipped on subsequent backfill, while failed post retries.
	xNoMedia, err := repo.GetPost(ctx, "p-x-nomedia")
	if err != nil || xNoMedia == nil || xNoMedia.EmbedStatus != "no_media" {
		t.Fatalf("expected no_media status, got %+v err=%v", xNoMedia, err)
	}
	retryPost, err := repo.GetPost(ctx, "p-bsky-retry")
	if err != nil || retryPost == nil || retryPost.EmbedStatus != "" {
		t.Fatalf("expected empty embedStatus after transient 500, got %+v err=%v", retryPost, err)
	}

	// Recover Bluesky endpoint -> second backfill only checks p-bsky-retry and enriches it.
	bskyFail = false
	rep2, err := enricher.BackfillSocialPostMedia(ctx)
	if err != nil {
		t.Fatalf("Backfill #2 failed: %v", err)
	}
	if rep2.Checked != 1 || rep2.Enriched != 1 || rep2.NoMedia != 0 || rep2.Failed != 0 {
		t.Fatalf("unexpected Backfill #2 report: %+v", rep2)
	}

	// Third backfill should have nothing left to check.
	rep3, err := enricher.BackfillSocialPostMedia(ctx)
	if err != nil || rep3.Checked != 0 {
		t.Fatalf("expected 0 checked on Backfill #3, got %+v err=%v", rep3, err)
	}
}

func TestResolveAndRepairSocialTimestamps(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	if ts, ok := ResolveCanonicalSocialTimestamp("x", "x.post", "https://x.com/sampleuser/status/1885594574334103911"); !ok || ts != "2025-02-01T07:42:33Z" {
		t.Fatalf("ResolveCanonicalSocialTimestamp(X) = (%q, %v), want 2025-02-01T07:42:33Z", ts, ok)
	}
	if ts, ok := ResolveCanonicalSocialTimestamp("bluesky", "bluesky.post", "https://bsky.app/profile/sampleuser.bsky.social/post/3n4ehxoojus26"); !ok || ts != "2026-12-11T03:42:30Z" {
		t.Fatalf("ResolveCanonicalSocialTimestamp(Bluesky) = (%q, %v), want 2026-12-11T03:42:30Z", ts, ok)
	}

	seedPosts := []model.Post{
		{
			ID: "p-x-bad", Slug: "x-bad", Title: "Old X", Kind: "thought", Source: "x",
			Status: "published", Published: true, Body: "Old X",
			ExternalURL: "https://x.com/sampleuser/status/1642142075465478144",
			PublishedAt: "2026-12-11T14:39:03Z", UpdatedAt: "2026-12-11T14:39:03Z",
		},
		{
			ID: "p-bsky-bad", Slug: "bsky-bad", Title: "Bsky", Kind: "thought", Source: "bluesky",
			Status: "published", Published: true, Body: "Bsky",
			ExternalURL: "https://bsky.app/profile/sampleuser.bsky.social/post/3n4ehxoojus26",
			PublishedAt: "2026-12-11T14:39:03Z", UpdatedAt: "2026-12-11T14:39:03Z",
		},
		{
			ID: "p-manual", Slug: "manual-ok", Title: "Manual", Kind: "article", Source: "manual",
			Status: "published", Published: true, Body: "Manual",
			PublishedAt: "2026-12-10T12:00:00Z", UpdatedAt: "2026-12-10T12:00:00Z",
		},
	}
	for _, p := range seedPosts {
		if _, err := repo.UpsertPost(ctx, p); err != nil {
			t.Fatal(err)
		}
	}

	seedEvents := []model.Event{
		{
			ID: "evt-x-bad", Kind: "post", RawType: "x.post", Source: "pull:x",
			Title: "Old X", URL: "https://x.com/sampleuser/status/977960771241070594",
			Public: true, Timestamp: "2026-12-11T14:39:03+00:00",
		},
		{
			ID: "evt-gh-ok", Kind: "code", RawType: "github.pr.merged", Source: "example-user/big-boi",
			Title: "PR #160", URL: "https://github.com/example-user/big-boi/pull/160",
			Public: true, Timestamp: "2026-12-10T18:03:29Z",
		},
	}
	for _, ev := range seedEvents {
		if _, err := repo.UpsertEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}

	rep1, err := RepairSocialTimestamps(ctx, repo)
	if err != nil {
		t.Fatalf("RepairSocialTimestamps #1 failed: %v", err)
	}
	if rep1.PostsRepaired != 2 || rep1.EventsRepaired != 1 {
		t.Fatalf("unexpected repair report #1: %+v", rep1)
	}

	xPost, _ := repo.GetPost(ctx, "p-x-bad")
	if xPost == nil || xPost.PublishedAt != "2023-04-01T12:29:14Z" {
		t.Fatalf("expected repaired X PublishedAt, got %+v", xPost)
	}
	bskyPost, _ := repo.GetPost(ctx, "p-bsky-bad")
	if bskyPost == nil || bskyPost.PublishedAt != "2026-12-11T03:42:30Z" {
		t.Fatalf("expected repaired Bluesky PublishedAt, got %+v", bskyPost)
	}
	manualPost, _ := repo.GetPost(ctx, "p-manual")
	if manualPost == nil || manualPost.PublishedAt != "2026-12-10T12:00:00Z" {
		t.Fatalf("expected manual post untouched, got %+v", manualPost)
	}
	xEvt, _ := repo.GetEvent(ctx, "evt-x-bad")
	if xEvt == nil || xEvt.Timestamp != "2018-03-25T17:29:52Z" {
		t.Fatalf("expected repaired X event timestamp, got %+v", xEvt)
	}

	rep2, err := RepairSocialTimestamps(ctx, repo)
	if err != nil || rep2.PostsRepaired != 0 || rep2.EventsRepaired != 0 {
		t.Fatalf("expected idempotent repair #2 (0/0), got %+v err=%v", rep2, err)
	}
}

func TestBackfillSocialMetadataAndSkipUnchanged(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/x/tweet-result":
			_, _ = w.Write([]byte(`{
				"__typename": "Tweet",
				"favorite_count": 15,
				"conversation_count": 2,
				"retweet_count": 3,
				"lang": "en",
				"user": {"name": "Sample User", "screen_name": "sampleuser"}
			}`))
		case "/bsky/xrpc/app.bsky.feed.getPostThread":
			_, _ = w.Write([]byte(`{
				"thread": {
					"post": {
						"likeCount": 8,
						"repostCount": 1,
						"author": {"handle": "sampleuser.bsky.social", "displayName": "Sample User"}
					}
				}
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Already media-resolved posts should still get SocialMeta backfilled.
	for _, p := range []model.Post{
		{
			ID: "p-x-meta", Slug: "x-meta", Title: "X Meta", Kind: "thought", Source: "x",
			Status: "published", Published: true, Body: "X Meta", EmbedStatus: "no_media",
			ExternalURL: "https://x.com/sampleuser/status/1885594574334103911",
			PublishedAt: "2025-02-01T07:42:33Z", UpdatedAt: "2025-02-01T07:42:33Z",
		},
		{
			ID: "p-bsky-meta", Slug: "bsky-meta", Title: "Bsky Meta", Kind: "thought", Source: "bluesky",
			Status: "published", Published: true, Body: "Bsky Meta", EmbedStatus: "no_media",
			ExternalURL: "https://bsky.app/profile/sampleuser.bsky.social/post/3n4ehxoojus26",
			PublishedAt: "2026-12-11T03:42:30Z", UpdatedAt: "2026-12-11T03:42:30Z",
		},
	} {
		if _, err := repo.UpsertPost(ctx, p); err != nil {
			t.Fatal(err)
		}
	}

	enricher := &SocialMediaEnricher{
		Repo:           repo,
		HTTPClient:     srv.Client(),
		XBaseURL:       srv.URL + "/x",
		BlueskyBaseURL: srv.URL + "/bsky",
	}

	rep1, err := enricher.BackfillSocialMetadata(ctx, 0)
	if err != nil {
		t.Fatalf("BackfillSocialMetadata #1 failed: %v", err)
	}
	if rep1.Checked != 2 || rep1.Updated != 2 || rep1.Failed != 0 {
		t.Fatalf("unexpected BackfillSocialMetadata #1 report: %+v", rep1)
	}

	xPost, _ := repo.GetPost(ctx, "p-x-meta")
	if xPost == nil || xPost.SocialMeta == nil || xPost.SocialMeta.Likes != 15 || xPost.SocialMeta.Reposts != 3 {
		t.Fatalf("expected updated X SocialMeta, got %+v", xPost)
	}
	bskyPost, _ := repo.GetPost(ctx, "p-bsky-meta")
	if bskyPost == nil || bskyPost.SocialMeta == nil || bskyPost.SocialMeta.Likes != 8 || bskyPost.SocialMeta.AuthorName != "Sample User" {
		t.Fatalf("expected updated Bluesky SocialMeta, got %+v", bskyPost)
	}

	// Second pass with minAge=6h skips recently synced posts without HTTP requests.
	rep2, err := enricher.BackfillSocialMetadata(ctx, 6*time.Hour)
	if err != nil || rep2.Checked != 0 || rep2.Updated != 0 {
		t.Fatalf("expected minAge to skip recently synced posts, got %+v err=%v", rep2, err)
	}

	// Force pass (minAge=0) with identical payload reports Checked=2, Updated=0.
	rep3, err := enricher.BackfillSocialMetadata(ctx, 0)
	if err != nil || rep3.Checked != 2 || rep3.Updated != 0 {
		t.Fatalf("expected unchanged metadata to skip writes (Updated=0), got %+v err=%v", rep3, err)
	}
}
