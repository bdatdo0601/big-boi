package render

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/render/templates"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestComputeMediaGradeTiers(t *testing.T) {
	f95 := 9.5
	f85 := 85.0
	cases := []struct {
		name      string
		rating    string
		val       *float64
		wantTier  string
		wantScore int
	}{
		{name: "100", rating: "100", val: nil, wantTier: "S", wantScore: 100},
		{name: "95", rating: "95", val: nil, wantTier: "S", wantScore: 95},
		{name: "85_ptr", rating: "85", val: &f85, wantTier: "A", wantScore: 85},
		{name: "75", rating: "75", val: nil, wantTier: "B", wantScore: 75},
		{name: "65", rating: "65", val: nil, wantTier: "C", wantScore: 65},
		{name: "48", rating: "48", val: nil, wantTier: "D", wantScore: 48},
		{name: "9_5_out_of_10", rating: "9.5/10", val: &f95, wantTier: "S", wantScore: 95},
		{name: "4_5_out_of_5", rating: "4.5/5", val: nil, wantTier: "S", wantScore: 90},
		{name: "letter_S", rating: "S", val: nil, wantTier: "S", wantScore: 95},
		{name: "letter_A", rating: "A", val: nil, wantTier: "A", wantScore: 85},
		{name: "unrated", rating: "", val: nil, wantTier: "unrated", wantScore: -1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := templates.ComputeMediaGrade(tc.rating, tc.val)
			if got.Tier != tc.wantTier {
				t.Fatalf("Tier = %q, want %q", got.Tier, tc.wantTier)
			}
			if got.Score100 != tc.wantScore {
				t.Fatalf("Score100 = %d, want %d", got.Score100, tc.wantScore)
			}
		})
	}
}

func TestBuildHallOfMediaAndHomeGalleryScrollPolish(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	imgDir := t.TempDir()
	galPath := filepath.Join(imgDir, "trip.jpg")
	if err := os.WriteFile(galPath, []byte("fake-jpg"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "art-gal-1",
		AssetKey:   "asset://art-gal-1",
		Kind:       "image",
		Title:      "Sample Photo",
		FilePath:   galPath,
		Gallery:    true,
		Visibility: "public",
		CreatedAt:  "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	r96 := 96.0
	r82 := 82.0
	longThought := strings.Repeat("Sharp pacing, memorable worldbuilding, and standout music throughout the final act. ", 4)
	for _, mr := range []model.MediaReview{
		{
			ID:          "mr-1",
			Slug:        "sample-show",
			Title:       "Sample Show",
			MediaType:   "TV-Series",
			Genres:      []string{"Sci-Fi"},
			Rating:      "96",
			RatingValue: &r96,
			Status:      "consumed",
			Body:        "Tight sci-fi mystery with a rewarding finale.",
			UpdatedAt:   "2026-12-10T10:00:00Z",
		},
		{
			ID:          "mr-2",
			Slug:        "sample-film",
			Title:       "Sample Film",
			MediaType:   "Movie",
			Genres:      []string{"Drama"},
			Rating:      "82",
			RatingValue: &r82,
			Status:      "consumed",
			Body:        longThought,
			UpdatedAt:   "2026-12-10T10:00:00Z",
		},
		{
			ID:        "mr-summary",
			Slug:      "media-summary",
			Title:     "Media Summary",
			MediaType: "Media",
			Status:    "queued",
			Body:      "Summary for #Media\n```dataviewjs\ndv.pages('\"Hall of Media/items\"');\n```",
			UpdatedAt: "2026-12-10T10:00:00Z",
		},
	} {
		if _, err := repo.UpsertMediaReview(ctx, mr); err != nil {
			t.Fatal(err)
		}
	}

	outDir := filepath.Join(t.TempDir(), "out")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: filepath.Join(t.TempDir(), "cache"),
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	mediaBytes, err := os.ReadFile(filepath.Join(outDir, "hall-of-media", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	mediaHTML := string(mediaBytes)
	for _, want := range []string{
		"data-media-section",
		"data-media-search",
		"data-media-type-pill",
		"data-media-group",
		"media-grade-s",
		"media-grade-a",
		"media-grade-s-bar",
		"2xl:grid-cols-8",
		"data-media-thought-bubble",
		"data-media-thought-modal",
		"data-media-thought-trigger",
		"data-media-thought-html",
		`data-thought-long="false"`,
		`data-thought-long="true"`,
	} {
		if !strings.Contains(mediaHTML, want) {
			t.Fatalf("hall-of-media/index.html missing %q", want)
		}
	}
	if strings.Contains(mediaHTML, "Media Summary") {
		t.Fatalf("hall-of-media/index.html must exclude Dataview summary notes")
	}

	mediaJSONBytes, err := os.ReadFile(filepath.Join(outDir, "data", "media.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(mediaJSONBytes), "Media Summary") {
		t.Fatalf("data/media.json must exclude Dataview summary notes")
	}

	homeBytes, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	homeHTML := string(homeBytes)
	if !strings.Contains(homeHTML, "touch-action: pan-y") {
		t.Fatalf("expected touch-action: pan-y on home gallery/avatar elements")
	}
	if strings.Contains(homeHTML, "touch-action: none") {
		t.Fatalf("home index.html must not block vertical scroll with touch-action: none")
	}

	blogsBytes, err := os.ReadFile(filepath.Join(outDir, "blogs", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	blogsHTML := string(blogsBytes)
	for _, want := range []string{
		`<html lang="en" class="overflow-x-clip">`,
		"grid-cols-1",
		"md:grid-cols-2",
		"xl:grid-cols-3",
	} {
		if !strings.Contains(blogsHTML, want) {
			t.Fatalf("blogs/index.html missing %q", want)
		}
	}

	cssMatch := regexp.MustCompile(`/assets/site\.[0-9a-f]{12}\.css`).FindString(blogsHTML)
	if cssMatch == "" {
		t.Fatalf("blogs/index.html missing fingerprinted site.css reference")
	}
	if _, err := os.Stat(filepath.Join(outDir, filepath.FromSlash(strings.TrimPrefix(cssMatch, "/")))); err != nil {
		t.Fatalf("missing fingerprinted css file %s: %v", cssMatch, err)
	}

	jsMatch := regexp.MustCompile(`/assets/app\.[0-9a-f]{12}\.js`).FindString(blogsHTML)
	if jsMatch == "" {
		t.Fatalf("blogs/index.html missing fingerprinted app.js reference")
	}
	if _, err := os.Stat(filepath.Join(outDir, filepath.FromSlash(strings.TrimPrefix(jsMatch, "/")))); err != nil {
		t.Fatalf("missing fingerprinted js file %s: %v", jsMatch, err)
	}
}

func TestSummarizeMediaThought(t *testing.T) {
	empty := templates.SummarizeMediaThought("   \n\n  ")
	if empty.HasThoughts || empty.IsLong {
		t.Fatalf("expected empty body to have no thoughts: %+v", empty)
	}

	short := templates.SummarizeMediaThought("Great combat and **crisp** [[Sample Note|worldbuilding]].")
	if !short.HasThoughts || short.IsLong {
		t.Fatalf("expected short thought, got %+v", short)
	}
	if short.PlainText != "Great combat and crisp worldbuilding." {
		t.Fatalf("unexpected PlainText: %q", short.PlainText)
	}

	multiPara := templates.SummarizeMediaThought("First paragraph.\n\nSecond paragraph.")
	if !multiPara.HasThoughts || !multiPara.IsLong {
		t.Fatalf("expected multi-paragraph note to be long: %+v", multiPara)
	}

	richList := templates.SummarizeMediaThought("- Item one\n- Item two")
	if !richList.HasThoughts || !richList.IsLong {
		t.Fatalf("expected markdown list to be long: %+v", richList)
	}

	overLimit := templates.SummarizeMediaThought(strings.Repeat("word ", 50))
	if !overLimit.HasThoughts || !overLimit.IsLong {
		t.Fatalf("expected >160 rune note to be long: %+v", overLimit)
	}
	if !strings.HasSuffix(overLimit.Excerpt, "…") {
		t.Fatalf("expected truncated excerpt with ellipsis, got %q", overLimit.Excerpt)
	}
}

func TestUIKnickKnacksEventsReferencesAndSocialPosts(t *testing.T) {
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

	if _, err := repo.UpsertEvent(ctx, model.Event{
		ID:        "evt-gh-pr-1",
		Kind:      "github.pr.merged",
		Source:    "github",
		Repo:      "example-user/big-boi",
		Title:     "PR #42 merged (example-user/big-boi)",
		Summary:   "feat(ui): tighten card spacing",
		URL:       "https://github.com/example-user/big-boi/pull/42",
		Public:    true,
		Timestamp: "2026-12-10T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	for _, post := range []model.Post{
		{
			ID:          "post-bsky-1",
			Slug:        "bsky-update",
			Title:       "Shipping incremental builds",
			Kind:        "thought",
			Source:      "bluesky",
			Status:      "published",
			Published:   true,
			ExternalURL: "https://bsky.app/profile/example.bsky.social/post/3abc123",
			Body:        "Quick note on incremental static builds.",
			Tags:        []string{"bluesky"},
			PublishedAt: "2026-12-10T10:00:00Z",
			UpdatedAt:   "2026-12-10T10:00:00Z",
		},
		{
			ID:          "post-x-1",
			Slug:        "x-update",
			Title:       "Go templ tips",
			Kind:        "thought",
			Source:      "x",
			Status:      "published",
			Published:   true,
			ExternalURL: "https://x.com/example_dev/status/999999",
			Body:        "Keep templates declarative.",
			Tags:        []string{"go"},
			PublishedAt: "2026-12-10T09:00:00Z",
			UpdatedAt:   "2026-12-10T09:00:00Z",
		},
		{
			ID:          "post-ig-1",
			Slug:        "ig-photo-note",
			Title:       "Weekend hike",
			Kind:        "thought",
			Source:      "instagram",
			Status:      "published",
			Published:   true,
			ExternalURL: "https://www.instagram.com/p/Cxyz999/",
			EmbedStatus: "deactivated",
			Body:        "Mountain views.",
			Tags:        []string{"instagram"},
			PublishedAt: "2026-12-10T08:00:00Z",
			UpdatedAt:   "2026-12-10T08:00:00Z",
		},
	} {
		if _, err := repo.UpsertPost(ctx, post); err != nil {
			t.Fatal(err)
		}
	}

	outDir := filepath.Join(t.TempDir(), "out")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: filepath.Join(t.TempDir(), "cache"),
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	if _, err := os.Stat(filepath.Join(outDir, "events", "index.html")); !os.IsNotExist(err) {
		t.Fatalf("expected events/index.html to be removed, got err=%v", err)
	}

	homeBytes, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	homeHTML := string(homeBytes)
	for _, unwanted := range []string{`href="/events"`, "Full Stream", "public events", "events loaded"} {
		if strings.Contains(homeHTML, unwanted) {
			t.Fatalf("home index.html should not contain %q", unwanted)
		}
	}
	for _, want := range []string{
		"data-events-status",
		"data-events-status-ping",
		`title="github: @example-user"`,
		"<svg",
	} {
		if !strings.Contains(homeHTML, want) {
			t.Fatalf("home index.html missing %q", want)
		}
	}
	if strings.Contains(homeHTML, "<span>github:</span>") {
		t.Fatalf("Contact Me! should render compact icon instead of redundant key prefix")
	}

	refBytes, err := os.ReadFile(filepath.Join(outDir, "reference", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	refHTML := string(refBytes)
	if strings.Contains(refHTML, "@templ.Raw") {
		t.Fatalf("reference/index.html must not emit literal @templ.Raw inside script tag")
	}
	refRe := regexp.MustCompile(`<script type="application/json" data-references-json>(.*?)</script>`)
	m := refRe.FindStringSubmatch(refHTML)
	if len(m) != 2 {
		t.Fatalf("expected <script type=\"application/json\" data-references-json> in reference/index.html")
	}
	var decodedRefs []model.PublicReference
	if err := json.Unmarshal([]byte(m[1]), &decodedRefs); err != nil {
		t.Fatalf("failed to parse embedded references JSON: %v", err)
	}

	blogsBytes, err := os.ReadFile(filepath.Join(outDir, "blogs", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	blogsHTML := string(blogsBytes)
	for _, want := range []string{
		"social-card-bluesky",
		"social-card-x",
		"social-card-instagram",
		`href="https://bsky.app/profile/example.bsky.social/post/3abc123"`,
		`href="https://x.com/example_dev/status/999999"`,
		"@example.bsky.social",
		"@example_dev",
		`href="/blogs/ig-photo-note"`,
		"View on Bluesky",
		"View on X",
	} {
		if !strings.Contains(blogsHTML, want) {
			t.Fatalf("blogs/index.html missing %q", want)
		}
	}
	if strings.Contains(blogsHTML, `href="https://www.instagram.com/p/Cxyz999/"`) {
		t.Fatalf("blogs/index.html must not link Instagram cards directly to instagram.com")
	}

	postBytes, err := os.ReadFile(filepath.Join(outDir, "blogs", "bsky-update", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	postHTML := string(postBytes)
	for _, want := range []string{
		"data-share-copy",
		"data-share-native",
		"https://bsky.app/intent/compose",
		"social-detail-bluesky",
	} {
		if !strings.Contains(postHTML, want) {
			t.Fatalf("blogs/bsky-update/index.html missing %q", want)
		}
	}
}

func TestExperienceCardAndCollapsibleSearchLayouts(t *testing.T) {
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

	outDir := filepath.Join(t.TempDir(), "out")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: filepath.Join(t.TempDir(), "cache"),
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	homeBytes, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	homeHTML := string(homeBytes)
	expRe := regexp.MustCompile(`<div data-experience-entry[^>]*>[\s\S]*?<div class="flex items-start gap-3\.5">[\s\S]*?</div></div><ul class="list-disc space-y-1\.5 pl-4 text-sm leading-relaxed text-foreground">`)
	if !expRe.MatchString(homeHTML) {
		t.Fatalf("expected home index.html experience entry to place highlights <ul> directly after the header flex row")
	}

	blogsBytes, err := os.ReadFile(filepath.Join(outDir, "blogs", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	blogsHTML := string(blogsBytes)
	if strings.Contains(blogsHTML, `<div data-blogs-stream class="overflow-hidden rounded-[12px] border border-border-subtle bg-card/75 shadow-card">`) {
		t.Fatalf("blogs/index.html must display posts directly on background without encapsulating card/sheet")
	}
	for _, want := range []string{
		`<div data-blogs-stream class="space-y-5">`,
		"data-blogs-search-toggle",
		`id="blogs-search-panel" data-blogs-search-panel class="hidden"`,
		"data-blogs-search",
		"data-blogs-search-clear",
		"data-blogs-search-close",
		"data-blogs-search-dot",
		"grid-cols-1",
		"md:grid-cols-2",
		"xl:grid-cols-3",
	} {
		if !strings.Contains(blogsHTML, want) {
			t.Fatalf("blogs/index.html missing %q", want)
		}
	}

	mediaBytes, err := os.ReadFile(filepath.Join(outDir, "hall-of-media", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	mediaHTML := string(mediaBytes)
	if strings.Contains(mediaHTML, `<div class="overflow-hidden rounded-[12px] border border-border-subtle bg-card/75 shadow-card">`) {
		t.Fatalf("hall-of-media/index.html must not wrap sections in an encapsulating sheet")
	}
	for _, want := range []string{
		"data-media-toolbar",
		"data-media-filters-toggle",
		`id="media-filters-panel" data-media-filters-panel class="hidden`,
		"data-media-filters-close",
		"data-media-search-clear",
		"data-media-active-count",
		"data-media-reset",
		"data-media-reset-quick",
		"data-media-floating-trigger",
		"data-media-floating-count",
		"data-media-section",
		"data-media-search",
		"data-media-type-pill",
		"data-media-group",
	} {
		if !strings.Contains(mediaHTML, want) {
			t.Fatalf("hall-of-media/index.html missing %q", want)
		}
	}
}

func TestSocialReactionsLinkCardsAndQuotesRendering(t *testing.T) {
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

	for _, p := range []model.Post{
		{
			ID:          "p-x-rich",
			Slug:        "x-rich-post",
			Title:       "Rich X thought...",
			Kind:        "thought",
			Source:      "x",
			Status:      "published",
			Published:   true,
			Summary:     "Rich X thought with reactions, link preview, and quote.",
			Body:        "Rich X thought with reactions, link preview, and quote.",
			ExternalURL: "https://x.com/sampleuser/status/1885594574334103911",
			SocialMeta: &model.SocialMeta{
				AuthorName:      "Sample User",
				AuthorHandle:    "sampleuser",
				AuthorAvatarURL: "https://example.com/avatar-x.jpg",
				Verified:        true,
				Likes:           1250,
				Reposts:         42,
				Replies:         7,
				Quotes:          3,
				Bookmarks:       15,
				Views:           48200,
				Language:        "en",
				Edited:          true,
				LinkCard: &model.SocialLinkCard{
					URL:         "https://example.com/launch",
					Title:       "Example Launch Post",
					Description: "Shipping deterministic builds",
					Domain:      "example.com",
				},
				Quote: &model.SocialQuote{
					AuthorName:   "Quoted Author",
					AuthorHandle: "quoteduser",
					Text:         "Great release notes!",
					URL:          "https://x.com/quoteduser/status/1700000000000000001",
					CreatedAt:    "2025-01-31T12:00:00Z",
				},
				SyncedAt: "2026-12-11T15:00:00Z",
			},
			PublishedAt: "2025-02-01T07:42:33Z",
			UpdatedAt:   "2026-12-11T15:00:00Z",
		},
		{
			ID:          "p-bsky-rich",
			Slug:        "bsky-rich-post",
			Title:       "Rich Bluesky post",
			Kind:        "thought",
			Source:      "bluesky",
			Status:      "published",
			Published:   true,
			Summary:     "Rich Bluesky post with reactions",
			Body:        "Rich Bluesky post with reactions",
			ExternalURL: "https://bsky.app/profile/sampleuser.bsky.social/post/3n4ehxoojus26",
			SocialMeta: &model.SocialMeta{
				AuthorName:   "Sample User",
				AuthorHandle: "sampleuser.bsky.social",
				Likes:        19,
				Reposts:      4,
				Replies:      2,
				SyncedAt:     "2026-12-11T15:00:00Z",
			},
			PublishedAt: "2026-12-11T03:42:30Z",
			UpdatedAt:   "2026-12-11T15:00:00Z",
		},
	} {
		if _, err := repo.UpsertPost(ctx, p); err != nil {
			t.Fatal(err)
		}
	}

	outDir := filepath.Join(t.TempDir(), "out")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir: outDir,
		Config: templates.SiteConfig{},
	}); err != nil {
		t.Fatal(err)
	}

	blogsBytes, err := os.ReadFile(filepath.Join(outDir, "blogs", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	blogsHTML := string(blogsBytes)
	for _, want := range []string{
		"Sample User",
		"@sampleuser",
		"@sampleuser.bsky.social",
		"social-reaction-pill-like",
		"social-reaction-pill-repost",
		"social-reaction-pill-reply",
		"social-reaction-pill-quote",
		"social-reaction-pill-bookmark",
		"1.2K",
		"48K",
		"social-link-card",
		"Example Launch Post",
		"example.com",
		"social-quote-card",
		"Quoted Author",
		"@quoteduser",
		"Great release notes!",
		"Edited",
		"View on X",
		"View on Bluesky",
	} {
		if !strings.Contains(blogsHTML, want) {
			t.Fatalf("blogs/index.html missing %q", want)
		}
	}

	detailBytes, err := os.ReadFile(filepath.Join(outDir, "blogs", "x-rich-post", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	detailHTML := string(detailBytes)
	for _, want := range []string{
		"social-detail-x",
		"social-reaction-pill-like",
		"Example Launch Post",
		"Great release notes!",
	} {
		if !strings.Contains(detailHTML, want) {
			t.Fatalf("blogs/x-rich-post/index.html missing %q", want)
		}
	}
}

func TestPortfolioRouteRemovedAndRenderedOnHomePage(t *testing.T) {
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

	mp, _, err := repo.GetPortfolio(ctx)
	if err != nil || mp == nil {
		t.Fatalf("GetPortfolio: %v", err)
	}
	mp.Basic.Name = "Sample User"
	mp.Basic.Email = "user@example.com"
	mp.Artifacts = append(mp.Artifacts, model.Artifact{
		ID:         "art-public-1",
		AssetKey:   "asset://art-public-1",
		Kind:       "image",
		Title:      "System Architecture",
		Caption:    "High-level pipeline overview",
		URL:        "/media/uploads/arch-diagram.png",
		Visibility: "public",
		Gallery:    false,
		CreatedAt:  "2026-12-10T10:00:00Z",
	})
	if _, err := repo.SavePortfolio(ctx, *mp); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(t.TempDir(), "out")
	if _, err := NewBuilder(repo).Build(ctx, BuildOptions{
		OutDir:   outDir,
		CacheDir: filepath.Join(t.TempDir(), "cache"),
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}

	if _, err := os.Stat(filepath.Join(outDir, "portfolio", "index.html")); !os.IsNotExist(err) {
		t.Fatalf("expected portfolio/index.html to be removed, got err=%v", err)
	}

	homeBytes, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	homeHTML := string(homeBytes)
	if strings.Contains(homeHTML, `href="/portfolio"`) {
		t.Fatalf("index.html must not link to removed /portfolio route")
	}
	for _, want := range []string{
		"Experiences",
		"Projects",
		"Competencies",
	} {
		if !strings.Contains(homeHTML, want) {
			t.Fatalf("index.html missing %q", want)
		}
	}
	for _, unwanted := range []string{
		"data-public-artifacts",
		"Public Artifacts",
		"System Architecture",
		"High-level pipeline overview",
	} {
		if strings.Contains(homeHTML, unwanted) {
			t.Fatalf("index.html must not contain %q", unwanted)
		}
	}

	portfolioJSON, err := os.ReadFile(filepath.Join(outDir, "data", "portfolio.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(portfolioJSON), "/media/uploads/arch-diagram.png") {
		t.Fatalf("data/portfolio.json missing public artifact URL: %s", string(portfolioJSON))
	}
}
