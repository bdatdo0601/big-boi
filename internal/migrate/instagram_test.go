package migrate

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestImportInstagramBundleCreatesDeactivatedPostsAndArtifacts(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	bundleDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(bundleDir, "media"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "media", "photo1.jpg"), []byte("jpeg-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "manifest.json"), []byte(`{
		"generatedAt": "2026-12-10T10:00:00Z",
		"handle": "exampleuser",
		"posts": [
			{
				"id": "ig-1001",
				"title": "Coffee & Type Systems",
				"caption": "Morning espresso before deploying the new event pipeline.",
				"timestamp": "2026-12-01T08:00:00Z",
				"published": true,
				"embedStatus": "deactivated",
				"externalUrl": "https://www.instagram.com/p/Cabc123/",
				"mediaFiles": [
					{
						"relativePath": "media/photo1.jpg",
						"kind": "image",
						"title": "Coffee shot"
					}
				]
			}
		]
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	mediaDest := t.TempDir()
	postsDir := t.TempDir()

	summary, err := ImportInstagramBundle(ctx, InstagramImportOptions{
		Repo:             repo,
		BundleDir:        bundleDir,
		MediaDir:         mediaDest,
		ObsidianPostsDir: postsDir,
	})
	if err != nil {
		t.Fatalf("ImportInstagramBundle failed: %v", err)
	}
	if summary.PostsImported != 1 || summary.ArtifactsImported != 1 {
		t.Fatalf("unexpected import summary: %+v", summary)
	}

	post, err := repo.GetPost(ctx, "post-ig-1001")
	if err != nil || post == nil {
		t.Fatalf("expected imported post, got %+v err=%v", post, err)
	}
	if post.EmbedStatus != "deactivated" || len(post.MediaAssetKeys) != 1 || post.CoverAssetKey != "asset://art-ig-1001-1" {
		t.Fatalf("unexpected imported post metadata: %+v", post)
	}
	if _, err := os.Stat(filepath.Join(mediaDest, "instagram", "photo1.jpg")); err != nil {
		t.Fatalf("expected copied media file: %v", err)
	}
	art, err := repo.GetArtifactByKey(ctx, "asset://art-ig-1001-1")
	if err != nil || art == nil || art.Visibility != "public" {
		t.Fatalf("expected public artifact, got %+v err=%v", art, err)
	}
}

func TestImportInstagramZipImportsPostsReelsAndDecodesMojibake(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	zipPath := filepath.Join(t.TempDir(), "instagram-export.zip")
	writeTestInstagramZip(t, zipPath)

	mediaDir := t.TempDir()
	mediaStore := media.NewLocalObjectStore(mediaDir)
	published := true

	opts := InstagramImportOptions{
		Repo:                repo,
		ZipPath:             zipPath,
		MediaStore:          mediaStore,
		DefaultPublished:    &published,
		IncludeReels:        true,
		ExtractVideoPosters: false,
	}

	summary, err := ImportInstagramZip(ctx, opts)
	if err != nil {
		t.Fatalf("ImportInstagramZip failed: %v", err)
	}
	if summary.PostsImported != 4 || summary.FeedPostsImported != 3 || summary.ReelsImported != 1 || summary.ArtifactsImported != 5 {
		t.Fatalf("unexpected zip summary: %+v", summary)
	}

	posts, err := repo.ListPosts(ctx, true)
	if err != nil {
		t.Fatalf("ListPosts failed: %v", err)
	}
	if len(posts) != 4 {
		t.Fatalf("expected 4 published posts (ignoring posts.json duplicate), got %d", len(posts))
	}

	var mojibakeFound, carouselFound, captionlessFound, reelFound bool
	for _, p := range posts {
		if strings.Contains(p.Body, "🇮🇹🇨🇭") {
			mojibakeFound = true
			if !slices.Contains(p.Tags, "travel") || !slices.Contains(p.Tags, "instagram") {
				t.Fatalf("expected extracted hashtags in %v", p.Tags)
			}
			if !strings.Contains(p.Title, "🇮🇹🇨🇭") {
				t.Fatalf("expected decoded emojis in title, got %q", p.Title)
			}
		}
		if len(p.MediaAssetKeys) == 2 {
			carouselFound = true
			if p.CoverAssetKey != p.MediaAssetKeys[0] {
				t.Fatalf("expected first slide %s as cover, got %s", p.MediaAssetKeys[0], p.CoverAssetKey)
			}
			firstArt, aErr := repo.GetArtifactByKey(ctx, p.MediaAssetKeys[0])
			secondArt, bErr := repo.GetArtifactByKey(ctx, p.MediaAssetKeys[1])
			if aErr != nil || bErr != nil || firstArt == nil || secondArt == nil {
				t.Fatalf("expected both carousel artifacts: %v %v", aErr, bErr)
			}
			if firstArt.Kind != "image" || secondArt.Kind != "video" {
				t.Fatalf("unexpected carousel order kinds: %s, %s", firstArt.Kind, secondArt.Kind)
			}
		}
		if strings.HasPrefix(p.Title, "Instagram Moment — ") {
			captionlessFound = true
			if p.Summary != "" {
				t.Fatalf("expected empty summary for captionless post, got %q", p.Summary)
			}
		}
		if strings.HasPrefix(p.Title, "Instagram Reel — ") {
			reelFound = true
			if !slices.Contains(p.Tags, "reel") {
				t.Fatalf("expected reel tag on reel post, got %v", p.Tags)
			}
		}
	}
	if !mojibakeFound || !carouselFound || !captionlessFound || !reelFound {
		t.Fatalf("missing expected imported posts: mojibake=%v carousel=%v captionless=%v reel=%v",
			mojibakeFound, carouselFound, captionlessFound, reelFound)
	}

	// Re-run to verify idempotency.
	if _, err := ImportInstagramZip(ctx, opts); err != nil {
		t.Fatalf("second ImportInstagramZip failed: %v", err)
	}
	postsAfter, err := repo.ListPosts(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(postsAfter) != 4 {
		t.Fatalf("expected idempotent 4 posts after re-import, got %d", len(postsAfter))
	}
}

func writeTestInstagramZip(t *testing.T, zipPath string) {
	t.Helper()
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	zw := zip.NewWriter(f)
	addEntry := func(name string, content []byte) {
		w, wErr := zw.Create(name)
		if wErr != nil {
			t.Fatal(wErr)
		}
		if _, wErr := w.Write(content); wErr != nil {
			t.Fatal(wErr)
		}
	}

	// Meta Latin-1 mojibake for "Trip to Italy and Switzerland 🇮🇹🇨🇭 #travel"
	mojibakeCaption := "Trip to Italy and Switzerland \u00f0\u009f\u0087\u00ae\u00f0\u009f\u0087\u00b9\u00f0\u009f\u0087\u00a8\u00f0\u009f\u0087\u00ad #travel"
	posts1JSON := `[
		{
			"media": [
				{"uri": "media/posts/img1.jpg", "creation_timestamp": 1735689600, "title": ""}
			],
			"title": "` + mojibakeCaption + `"
		},
		{
			"media": [
				{"uri": "media/posts/slide1.webp", "creation_timestamp": 1733011200, "title": "Carousel post"},
				{"uri": "media/posts/slide2.mp4", "creation_timestamp": 1733011200, "title": ""}
			]
		},
		{
			"media": [
				{"uri": "media/other/nocap.jpg", "creation_timestamp": 1730419200, "title": ""}
			]
		}
	]`
	reelsJSON := `{
		"ig_reels_media": [
			{
				"media": [
					{"uri": "media/reels/reel1.mp4", "creation_timestamp": 1718313754, "title": ""}
				]
			}
		]
	}`

	addEntry("your_instagram_activity/media/posts_1.json", []byte(posts1JSON))
	addEntry("your_instagram_activity/media/posts.json", []byte(`[{"timestamp": 1735689600, "media": []}]`))
	addEntry("your_instagram_activity/media/reels.json", []byte(reelsJSON))
	addEntry("media/posts/img1.jpg", []byte("jpeg-img1"))
	addEntry("media/posts/slide1.webp", []byte("webp-slide1"))
	addEntry("media/posts/slide2.mp4", []byte("mp4-slide2"))
	addEntry("media/other/nocap.jpg", []byte("jpeg-nocap"))
	addEntry("media/reels/reel1.mp4", []byte("mp4-reel1"))

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}
