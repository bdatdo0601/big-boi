package content

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

type stubPosterFetcher struct {
	calls atomic.Int64
	miss  atomic.Bool
}

func (s *stubPosterFetcher) FetchPoster(_ context.Context, mediaID, title, _ string) (PosterResult, error) {
	s.calls.Add(1)
	if s.miss.Load() {
		return PosterResult{PosterStatus: "not_found"}, nil
	}
	return PosterResult{
		PosterAssetKey: "asset://media-poster-" + mediaID,
		PosterURL:      "/media/public/" + Slugify(title) + ".jpg",
		PosterStatus:   "found",
	}, nil
}

func TestParseAndSyncObsidianMediaFolder(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaVaultDir := filepath.Join(tmpDir, "Hall of Media")
	if err := os.MkdirAll(mediaVaultDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Exact YAML frontmatter schema matching the user's Obsidian vault.
	sampleNote := `---
tags:
  - TV-Series
  - Media
Genre:
  - Fantasy
Ended: true
Ratings:
Priority: 75
Added Date: 2025-07-15
Consumed: false
Started: false
---

Excited to watch this fantasy series with friends.
`
	notePath := filepath.Join(mediaVaultDir, "Frieren Beyond Journey's End.md")
	if err := os.WriteFile(notePath, []byte(sampleNote), 0o644); err != nil {
		t.Fatal(err)
	}

	consumedNote := `---
tags:
  - Movie
  - Media
Genre:
  - Sci-Fi
Ended: true
Ratings: 9.5/10
Priority: 90
Added Date: 2025-07-16
Consumed: true
Started: true
---

Rewatchable sci-fi classic.
`
	consumedPath := filepath.Join(mediaVaultDir, "Arrival.md")
	if err := os.WriteFile(consumedPath, []byte(consumedNote), 0o644); err != nil {
		t.Fatal(err)
	}

	summaryNote := "Summary for #Media and #Games\n\n```dataviewjs\ndv.pages('\"Hall of Media/items\"');\n```\n"
	summaryPath := filepath.Join(mediaVaultDir, "Media Summary.md")
	if err := os.WriteFile(summaryPath, []byte(summaryNote), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	if _, err := repo.UpsertMediaReview(ctx, model.MediaReview{
		ID:             "media-summary-stale",
		Slug:           "media-summary",
		Title:          "Media Summary",
		MediaType:      "Media",
		Status:         "queued",
		Body:           summaryNote,
		SourceFilePath: summaryPath,
		UpdatedAt:      "2026-12-10T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	mediaStore := media.NewLocalObjectStore(filepath.Join(tmpDir, "media-store"))
	fetcher := &stubPosterFetcher{}

	res1, err := SyncObsidianMediaFolder(ctx, mediaVaultDir, repo, mediaStore, fetcher)
	if err != nil || res1.Synced != 2 || res1.PostersLoaded != 2 || res1.Deleted != 1 {
		t.Fatalf("SyncObsidianMediaFolder #1: %+v err=%v", res1, err)
	}

	items, err := repo.ListMediaReviews(ctx)
	if err != nil || len(items) != 2 {
		t.Fatalf("ListMediaReviews: len=%d err=%v", len(items), err)
	}

	// Sorted AddedDate desc: Arrival (2025-07-16) first, Frieren (2025-07-15) second.
	arrival := items[0]
	frieren := items[1]
	if arrival.Title != "Arrival" || arrival.Status != "consumed" || arrival.MediaType != "Movie" || arrival.Rating != "9.5/10" || arrival.RatingValue == nil || *arrival.RatingValue != 9.5 {
		t.Fatalf("unexpected parsed Arrival item: %+v", arrival)
	}
	if frieren.Title != "Frieren Beyond Journey's End" ||
		frieren.MediaType != "TV-Series" ||
		frieren.Status != "queued" ||
		!frieren.Ended ||
		frieren.Priority == nil || *frieren.Priority != 75 ||
		frieren.AddedDate != "2025-07-15" ||
		frieren.Rating != "" ||
		frieren.RatingValue != nil ||
		len(frieren.Genres) != 1 || frieren.Genres[0] != "Fantasy" ||
		frieren.Body != "Excited to watch this fantasy series with friends." ||
		frieren.PosterStatus != "found" {
		t.Fatalf("unexpected parsed Frieren item: %+v", frieren)
	}

	// Second sync skips unchanged files and preserves cached poster without re-fetching.
	res2, err := SyncObsidianMediaFolder(ctx, mediaVaultDir, repo, mediaStore, fetcher)
	if err != nil || res2.Skipped != 2 || fetcher.calls.Load() != 2 {
		t.Fatalf("expected idempotent skip & 2 total poster calls, got res=%+v calls=%d err=%v", res2, fetcher.calls.Load(), err)
	}

	// Removing a note prunes it from the store.
	if err := os.Remove(notePath); err != nil {
		t.Fatal(err)
	}
	res3, err := SyncObsidianMediaFolder(ctx, mediaVaultDir, repo, mediaStore, fetcher)
	if err != nil || res3.Deleted != 1 {
		t.Fatalf("expected 1 deleted media item, got %+v err=%v", res3, err)
	}
	remaining, err := repo.ListMediaReviews(ctx)
	if err != nil || len(remaining) != 1 || remaining[0].Title != "Arrival" {
		t.Fatalf("expected only Arrival remaining, got %+v err=%v", remaining, err)
	}
}

func TestSyncObsidianMediaFolderRetryNotFound(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	mediaVaultDir := filepath.Join(tmpDir, "Hall of Media")
	if err := os.MkdirAll(mediaVaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(mediaVaultDir, "The Dark Knight.md")
	if err := os.WriteFile(notePath, []byte("---\ntags:\n  - Movie\n  - Media\nConsumed: true\n---\nClassic."), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	mediaStore := media.NewLocalObjectStore(filepath.Join(tmpDir, "media-store"))

	fetcher := &stubPosterFetcher{}
	fetcher.miss.Store(true)

	// 1. Initial sync records posterStatus="not_found".
	res1, err := SyncObsidianMediaFolder(ctx, mediaVaultDir, repo, mediaStore, fetcher)
	if err != nil || res1.Synced != 1 || res1.PostersLoaded != 0 {
		t.Fatalf("expected initial miss sync=1 posters=0, got %+v err=%v", res1, err)
	}

	// 2. Default sync without RetryNotFound skips previously not_found items even once fetcher works.
	fetcher.miss.Store(false)
	res2, err := SyncObsidianMediaFolderWithOptions(ctx, mediaVaultDir, repo, mediaStore, fetcher, MediaSyncOptions{RetryNotFound: false})
	if err != nil || res2.PostersLoaded != 0 || fetcher.calls.Load() != 1 {
		t.Fatalf("expected default sync to skip not_found item, got res=%+v calls=%d err=%v", res2, fetcher.calls.Load(), err)
	}

	// 3. RetryNotFound: true re-queues not_found items and populates poster.
	res3, err := SyncObsidianMediaFolderWithOptions(ctx, mediaVaultDir, repo, mediaStore, fetcher, MediaSyncOptions{RetryNotFound: true})
	if err != nil || res3.PostersLoaded != 1 || fetcher.calls.Load() != 2 {
		t.Fatalf("expected RetryNotFound sync to load 1 poster, got res=%+v calls=%d err=%v", res3, fetcher.calls.Load(), err)
	}
	items, err := repo.ListMediaReviews(ctx)
	if err != nil || len(items) != 1 || items[0].PosterStatus != "found" || items[0].PosterAssetKey == "" {
		t.Fatalf("expected poster updated to found, got %+v err=%v", items, err)
	}
}

func TestSyncObsidianMediaFolderPreservesManualPosterOnTitleOrTypeChange(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)
	mediaStore := media.NewLocalObjectStore(filepath.Join(t.TempDir(), "media"))

	mediaDir := filepath.Join(t.TempDir(), "Hall of Media")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(mediaDir, "Sample Show.md")
	if err := os.WriteFile(notePath, []byte("---\ntags:\n  - TV-Series\nConsumed: true\n---\nGreat."), 0o644); err != nil {
		t.Fatal(err)
	}

	fetcher := &stubPosterFetcher{}
	if _, err := SyncObsidianMediaFolder(ctx, mediaDir, repo, mediaStore, fetcher); err != nil {
		t.Fatal(err)
	}

	items, err := repo.ListMediaReviews(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("expected 1 synced media item, got %+v err=%v", items, err)
	}
	item := items[0]
	item.PosterAssetKey = "asset://media-poster-custom"
	item.PosterURL = "/media/uploads/custom.png"
	item.PosterStatus = "manual"
	if _, err := repo.UpsertMediaReview(ctx, item); err != nil {
		t.Fatal(err)
	}

	// Change title and mediaType in frontmatter without setting poster: frontmatter.
	if err := os.WriteFile(notePath, []byte("---\ntitle: Sample Show Renamed\ntags:\n  - Anime\nConsumed: true\n---\nGreat."), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := SyncObsidianMediaFolder(ctx, mediaDir, repo, mediaStore, fetcher); err != nil {
		t.Fatal(err)
	}

	updated, err := repo.GetMediaReview(ctx, item.ID)
	if err != nil || updated == nil {
		t.Fatalf("expected media review after sync, got %+v err=%v", updated, err)
	}
	if updated.Title != "Sample Show Renamed" || updated.MediaType != "Anime" {
		t.Fatalf("expected updated title/mediaType, got %+v", updated)
	}
	if updated.PosterStatus != "manual" || updated.PosterAssetKey != "asset://media-poster-custom" || updated.PosterURL != "/media/uploads/custom.png" {
		t.Fatalf("expected manual poster preserved across title/type change, got %+v", updated)
	}
}
