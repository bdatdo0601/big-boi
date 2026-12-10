package render

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestBuildDeactivatedInstagramFallbackRendersLocalAssetsAndSkipsIframe(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	mediaDir := t.TempDir()
	imgPath := filepath.Join(mediaDir, "ig-photo-1.jpg")
	if err := os.WriteFile(imgPath, []byte("fake-jpeg-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "art-ig-1",
		AssetKey:   "asset://art-ig-1",
		Kind:       "image",
		Title:      "Instagram Archive Photo",
		FilePath:   imgPath,
		Visibility: "public",
		CreatedAt:  "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:             "post-ig-deactivated",
		Slug:           "ig-deactivated-snapshot",
		Title:          "Archived IG Snapshot",
		Kind:           "thought",
		Source:         "instagram",
		Status:         "published",
		Published:      true,
		ExternalURL:    "https://www.instagram.com/p/Cabc12345/",
		CoverAssetKey:  "asset://art-ig-1",
		MediaAssetKeys: []string{"asset://art-ig-1"},
		EmbedStatus:    "deactivated",
		Body:           "Throwing it back to an archived post.",
		PublishedAt:    "2026-12-10T10:00:00Z",
		UpdatedAt:      "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "out")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: filepath.Join(t.TempDir(), "cache"),
	}); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	postHTMLBytes, err := os.ReadFile(filepath.Join(outDir, "blogs", "ig-deactivated-snapshot", "index.html"))
	if err != nil {
		t.Fatalf("expected rendered post html: %v", err)
	}
	postHTML := string(postHTMLBytes)
	if strings.Contains(postHTML, "instagram.com/p/Cabc12345/embed") {
		t.Fatalf("deactivated Instagram post must not render broken iframe embed")
	}
	if !strings.Contains(postHTML, "/assets/ig-photo-1.jpg") {
		t.Fatalf("expected local asset fallback image in post HTML, got:\n%s", postHTML)
	}
	if strings.Contains(postHTML, "Archived Instagram snapshot") {
		t.Fatalf("post HTML must not render archived snapshot label")
	}
	if strings.Contains(postHTML, "https://www.instagram.com/p/Cabc12345/") {
		t.Fatalf("deactivated Instagram post detail must hide dead external Instagram link")
	}

	feedHTMLBytes, err := os.ReadFile(filepath.Join(outDir, "blogs", "index.html"))
	if err != nil {
		t.Fatalf("expected rendered blogs/index.html: %v", err)
	}
	feedHTML := string(feedHTMLBytes)
	if strings.Contains(feedHTML, "instagram.com/p/Cabc12345/embed") {
		t.Fatalf("deactivated Instagram post must not render broken iframe in feed")
	}
	if !strings.Contains(feedHTML, "/assets/ig-photo-1.jpg") {
		t.Fatalf("expected local asset fallback in blogs/index.html")
	}
	if strings.Contains(feedHTML, "Archived Instagram snapshot") {
		t.Fatalf("feed HTML must not render archived snapshot label")
	}
}

func TestBuildInstagramCarouselRendersHorizontalSwipeWithoutDuplicateThumb(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	mediaDir := t.TempDir()
	posterPath := filepath.Join(mediaDir, "ig-poster.jpg")
	vidPath := filepath.Join(mediaDir, "ig-slide1.mp4")
	img2Path := filepath.Join(mediaDir, "ig-slide2.jpg")
	img3Path := filepath.Join(mediaDir, "ig-slide3.jpg")
	for p, b := range map[string]string{
		posterPath: "fake-poster-jpeg",
		vidPath:    "fake-mp4-video",
		img2Path:   "fake-jpg-2",
		img3Path:   "fake-jpg-3",
	} {
		if wErr := os.WriteFile(p, []byte(b), 0o644); wErr != nil {
			t.Fatal(wErr)
		}
	}

	artifacts := []model.Artifact{
		{ID: "art-poster", AssetKey: "asset://art-poster", Kind: "image", Title: "Poster", FilePath: posterPath, Visibility: "public", CreatedAt: "2026-12-10T10:00:00Z"},
		{ID: "art-s1", AssetKey: "asset://art-s1", Kind: "video", Title: "Slide 1", FilePath: vidPath, Visibility: "public", CreatedAt: "2026-12-10T10:00:00Z"},
		{ID: "art-s2", AssetKey: "asset://art-s2", Kind: "image", Title: "Slide 2", FilePath: img2Path, Visibility: "public", CreatedAt: "2026-12-10T10:00:00Z"},
		{ID: "art-s3", AssetKey: "asset://art-s3", Kind: "image", Title: "Slide 3", FilePath: img3Path, Visibility: "public", CreatedAt: "2026-12-10T10:00:00Z"},
	}
	for _, art := range artifacts {
		if _, sErr := repo.SaveArtifact(ctx, art); sErr != nil {
			t.Fatal(sErr)
		}
	}

	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:             "post-ig-carousel",
		Slug:           "ig-carousel-post",
		Title:          "Trip Carousel",
		Kind:           "thought",
		Source:         "instagram",
		Status:         "published",
		Published:      true,
		CoverAssetKey:  "asset://art-poster",
		MediaAssetKeys: []string{"asset://art-s1", "asset://art-s2", "asset://art-s3"},
		EmbedStatus:    "deactivated",
		Body:           "Trip Carousel",
		PublishedAt:    "2026-12-10T10:00:00Z",
		UpdatedAt:      "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertPost(ctx, model.Post{
		ID:          "post-regular-article",
		Slug:        "regular-article",
		Title:       "Regular Article",
		Kind:        "article",
		Source:      "obsidian",
		Status:      "published",
		Published:   true,
		Body:        "Regular Article",
		PublishedAt: "2026-12-10T11:00:00Z",
		UpdatedAt:   "2026-12-10T11:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "out")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: filepath.Join(t.TempDir(), "cache"),
	}); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	for _, rel := range []string{filepath.Join("blogs", "index.html"), filepath.Join("blogs", "ig-carousel-post", "index.html")} {
		raw, rErr := os.ReadFile(filepath.Join(outDir, rel))
		if rErr != nil {
			t.Fatalf("read %s: %v", rel, rErr)
		}
		html := string(raw)
		for _, want := range []string{
			"data-carousel",
			"data-carousel-track",
			"data-carousel-prev",
			"data-carousel-next",
			`poster="/assets/ig-poster.jpg"`,
			`src="/assets/ig-slide1.mp4"`,
			`src="/assets/ig-slide2.jpg"`,
			`src="/assets/ig-slide3.jpg"`,
		} {
			if !strings.Contains(html, want) {
				t.Fatalf("%s missing %q", rel, want)
			}
		}
		for _, unwanted := range []string{
			"data-carousel-counter",
			"1 / 3",
		} {
			if strings.Contains(html, unwanted) {
				t.Fatalf("%s should not contain %q", rel, unwanted)
			}
		}
		if strings.Contains(html, `<img src="/assets/ig-poster.jpg"`) {
			t.Fatalf("%s should not inject video poster as a duplicate image slide or duplicate thumbnail", rel)
		}
	}

	feedRaw, err := os.ReadFile(filepath.Join(outDir, "blogs", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	feedHTML := string(feedRaw)
	if strings.Contains(feedHTML, "<blockquote") {
		t.Fatalf("expected no redundant blockquote when body equals title")
	}
	if !strings.Contains(feedHTML, `data-blogs-masonry class="grid w-full grid-cols-1`) {
		t.Fatalf("expected blogs masonry container to render responsive 1-col SSR grid")
	}
	if strings.Count(feedHTML, "View Post") != 1 {
		t.Fatalf("expected View Post only for non-Instagram article (got count=%d)", strings.Count(feedHTML, "View Post"))
	}
}
