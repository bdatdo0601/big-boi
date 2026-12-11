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

func TestBuildBlueskyAndXCarouselAndSingleImage(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	mediaDir := t.TempDir()
	files := []struct {
		id   string
		name string
	}{
		{"bsky-1", "bsky-1.jpg"},
		{"bsky-2", "bsky-2.jpg"},
		{"bsky-3", "bsky-3.jpg"},
		{"x-1", "x-1.jpg"},
		{"x-2", "x-2.jpg"},
		{"x-single", "x-single.jpg"},
	}
	for _, f := range files {
		p := filepath.Join(mediaDir, f.name)
		if wErr := os.WriteFile(p, []byte("fake-jpg-"+f.id), 0o644); wErr != nil {
			t.Fatal(wErr)
		}
		if _, sErr := repo.SaveArtifact(ctx, model.Artifact{
			ID:         "art-" + f.id,
			AssetKey:   "asset://art-" + f.id,
			Kind:       "image",
			Title:      f.id,
			FilePath:   p,
			Visibility: "public",
			CreatedAt:  "2026-12-10T10:00:00Z",
		}); sErr != nil {
			t.Fatal(sErr)
		}
	}

	posts := []model.Post{
		{
			ID:             "post-bsky-multi",
			Slug:           "bsky-spooky-trip",
			Title:          "Spooky trip with not so spooky frens",
			Kind:           "thought",
			Source:         "bluesky",
			Status:         "published",
			Published:      true,
			ExternalURL:    "https://bsky.app/profile/datbdo.bsky.social/post/3n4ehxoojus26",
			CoverAssetKey:  "asset://art-bsky-1",
			MediaAssetKeys: []string{"asset://art-bsky-1", "asset://art-bsky-2", "asset://art-bsky-3"},
			EmbedStatus:    "resolved",
			Body:           "Spooky trip with not so spooky frens",
			PublishedAt:    "2026-12-10T12:00:00Z",
			UpdatedAt:      "2026-12-10T12:00:00Z",
		},
		{
			ID:             "post-x-multi",
			Slug:           "x-multi-photo",
			Title:          "Weekend setup",
			Kind:           "thought",
			Source:         "x",
			Status:         "published",
			Published:      true,
			ExternalURL:    "https://x.com/datbacdo/status/1579127649900761088",
			CoverAssetKey:  "asset://art-x-1",
			MediaAssetKeys: []string{"asset://art-x-1", "asset://art-x-2"},
			EmbedStatus:    "resolved",
			Body:           "Weekend setup",
			PublishedAt:    "2026-12-10T11:00:00Z",
			UpdatedAt:      "2026-12-10T11:00:00Z",
		},
		{
			ID:             "post-x-single",
			Slug:           "x-single-photo",
			Title:          "Single comic con shot",
			Kind:           "thought",
			Source:         "x",
			Status:         "published",
			Published:      true,
			ExternalURL:    "https://x.com/datbacdo/status/1485379958029668354",
			CoverAssetKey:  "asset://art-x-single",
			MediaAssetKeys: []string{"asset://art-x-single"},
			EmbedStatus:    "resolved",
			Body:           "Single comic con shot",
			PublishedAt:    "2026-12-10T10:00:00Z",
			UpdatedAt:      "2026-12-10T10:00:00Z",
		},
		{
			ID:          "post-bsky-md",
			Slug:        "bsky-md-images",
			Title:       "Markdown multi image",
			Kind:        "thought",
			Source:      "bluesky",
			Status:      "published",
			Published:   true,
			ExternalURL: "https://bsky.app/profile/datbdo.bsky.social/post/3md",
			Body:        "Notes\n\n![one](https://cdn.example.com/md1.jpg)\n![two](https://cdn.example.com/md2.jpg)",
			PublishedAt: "2026-12-10T09:00:00Z",
			UpdatedAt:   "2026-12-10T09:00:00Z",
		},
	}
	for _, p := range posts {
		if _, pErr := repo.UpsertPost(ctx, p); pErr != nil {
			t.Fatal(pErr)
		}
	}

	outDir := filepath.Join(t.TempDir(), "out")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: filepath.Join(t.TempDir(), "cache"),
	}); err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	feedBytes, err := os.ReadFile(filepath.Join(outDir, "blogs", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	feedHTML := string(feedBytes)

	// Verify both Bluesky and X multi-image detail pages + feed contain carousel markup.
	for _, rel := range []string{
		filepath.Join("blogs", "index.html"),
		filepath.Join("blogs", "bsky-spooky-trip", "index.html"),
		filepath.Join("blogs", "x-multi-photo", "index.html"),
		filepath.Join("blogs", "bsky-md-images", "index.html"),
	} {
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
			"data-carousel-dot",
		} {
			if !strings.Contains(html, want) {
				t.Fatalf("%s missing %q", rel, want)
			}
		}
	}

	for _, imgWant := range []string{
		`src="/assets/bsky-1.jpg"`,
		`src="/assets/bsky-2.jpg"`,
		`src="/assets/bsky-3.jpg"`,
		`src="/assets/x-1.jpg"`,
		`src="/assets/x-2.jpg"`,
		`src="https://cdn.example.com/md1.jpg"`,
		`src="https://cdn.example.com/md2.jpg"`,
	} {
		if !strings.Contains(feedHTML, imgWant) {
			t.Fatalf("blogs/index.html missing %s", imgWant)
		}
	}

	// Verify card structure on blogs/index.html: header appears once and BEFORE data-carousel,
	// and data-carousel sits outside the external <a href=...> link.
	cards := strings.Split(feedHTML, "<article data-blog-card")
	if len(cards) < 5 {
		t.Fatalf("expected 4 cards, got %d", len(cards)-1)
	}
	bskyCard := cards[1]
	if strings.Count(bskyCard, "· @datbdo.bsky.social") != 1 {
		t.Fatalf("expected Bluesky handle badge once in card, got:\n%s", bskyCard)
	}
	carouselIdx := strings.Index(bskyCard, "data-carousel")
	linkIdx := strings.Index(bskyCard, `href="https://bsky.app/profile/datbdo.bsky.social/post/3n4ehxoojus26"`)
	handleIdx := strings.Index(bskyCard, "· @datbdo.bsky.social")
	if handleIdx < 0 || carouselIdx < 0 || linkIdx < 0 || handleIdx >= carouselIdx || carouselIdx >= linkIdx {
		t.Fatalf("expected handle (%d) < data-carousel (%d) < external link (%d)", handleIdx, carouselIdx, linkIdx)
	}

	xMultiCard := cards[2]
	if strings.Count(xMultiCard, "· @datbacdo") != 1 {
		t.Fatalf("expected X handle badge once in card, got:\n%s", xMultiCard)
	}
	xCarouselIdx := strings.Index(xMultiCard, "data-carousel")
	xLinkIdx := strings.Index(xMultiCard, `href="https://x.com/datbacdo/status/1579127649900761088"`)
	xHandleIdx := strings.Index(xMultiCard, "· @datbacdo")
	if xHandleIdx < 0 || xCarouselIdx < 0 || xLinkIdx < 0 || xHandleIdx >= xCarouselIdx || xCarouselIdx >= xLinkIdx {
		t.Fatalf("expected X handle (%d) < data-carousel (%d) < external link (%d)", xHandleIdx, xCarouselIdx, xLinkIdx)
	}

	// Single-image X post renders 1 image without carousel arrows/dots and without duplicate thumbnail.
	xSingleCard := cards[3]
	if strings.Contains(xSingleCard, "data-carousel-prev") || strings.Contains(xSingleCard, "data-carousel-next") {
		t.Fatalf("single-image X card should not render carousel arrows:\n%s", xSingleCard)
	}
	if strings.Count(xSingleCard, `src="/assets/x-single.jpg"`) != 1 {
		t.Fatalf("expected single-image X card to render image exactly once:\n%s", xSingleCard)
	}

	singleDetailBytes, err := os.ReadFile(filepath.Join(outDir, "blogs", "x-single-photo", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	singleDetailHTML := string(singleDetailBytes)
	if strings.Contains(singleDetailHTML, "data-carousel-prev") || strings.Count(singleDetailHTML, `src="/assets/x-single.jpg"`) != 1 {
		t.Fatalf("expected single-image X detail page without arrows or duplicate image")
	}
}
