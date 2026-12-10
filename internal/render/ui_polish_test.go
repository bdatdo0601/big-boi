package render

import (
	"context"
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
