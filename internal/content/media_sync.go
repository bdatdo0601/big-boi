package content

import (
	"context"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

const (
	maxAutoPosterFetchesPerSync  = 15
	maxRetryPosterFetchesPerSync = 100
)

// MediaSyncOptions controls poster retry behavior during Obsidian Hall of Media syncs.
type MediaSyncOptions struct {
	RetryNotFound    bool
	MaxPosterFetches int
}

// MediaSyncResult summarizes one Hall of Media Obsidian folder sync pass.
type MediaSyncResult struct {
	Synced        int `json:"synced"`
	Deleted       int `json:"deleted"`
	Skipped       int `json:"skipped"`
	PostersLoaded int `json:"postersLoaded"`
}

var knownMediaTypeTags = []struct {
	lower     string
	canonical string
}{
	{"tv-series", "TV-Series"},
	{"tv", "TV-Series"},
	{"series", "TV-Series"},
	{"movie", "Movie"},
	{"movies", "Movie"},
	{"film", "Movie"},
	{"anime", "Anime"},
	{"manga", "Manga"},
	{"book", "Book"},
	{"books", "Book"},
	{"game", "Game"},
	{"games", "Game"},
	{"video-game", "Game"},
	{"video-games", "Game"},
	{"videogame", "Game"},
	{"videogames", "Game"},
	{"gaming", "Game"},
	{"podcast", "Podcast"},
	{"music", "Music"},
	{"documentary", "Documentary"},
}

// ParseMediaReviewMarkdown parses a Hall of Media Obsidian note into a model.MediaReview.
func ParseMediaReviewMarkdown(raw, sourceFilePath, mediaDir, fallbackNowISO string) (model.MediaReview, string, error) {
	if fallbackNowISO == "" {
		fallbackNowISO = time.Now().UTC().Format(time.RFC3339)
	}
	fm, body, err := ParseFrontmatter(raw)
	if err != nil {
		return model.MediaReview{}, "", err
	}

	lowerFM := make(map[string]any, len(fm))
	for k, v := range fm {
		lowerFM[strings.ToLower(strings.TrimSpace(k))] = v
	}

	cleanPath := filepath.Clean(sourceFilePath)
	base := strings.TrimSuffix(filepath.Base(cleanPath), filepath.Ext(cleanPath))
	title := stringFieldAny(lowerFM, []string{"title", "name"}, base)
	slug := Slugify(stringFieldAny(lowerFM, []string{"slug"}, title))

	id := stringFieldAny(lowerFM, []string{"id"}, "")
	if id == "" {
		relPath := filepath.Base(cleanPath)
		if mediaDir != "" {
			if r, relErr := filepath.Rel(mediaDir, cleanPath); relErr == nil {
				relPath = r
			}
		}
		id = "media-" + store.SHA256Hex(filepath.ToSlash(relPath))[:12]
	}

	tags := stringSliceField(lowerFM, "tags")
	genres := stringSliceFieldAny(lowerFM, []string{"genre", "genres"})
	mediaType := stringFieldAny(lowerFM, []string{"mediatype", "type"}, deriveMediaType(tags))
	ended := boolField(lowerFM, "ended", false)
	consumed := boolField(lowerFM, "consumed", false)
	started := boolField(lowerFM, "started", false)
	ratingStr, ratingVal := parseRatingField(lowerFM, []string{"ratings", "rating"})
	priority := parseIntField(lowerFM, []string{"priority"})
	addedDate := parseDateField(lowerFM, []string{"added date", "addeddate", "added_date"})

	status := "queued"
	if consumed {
		status = "consumed"
	} else if started {
		status = "started"
	}

	posterRef := stringFieldAny(lowerFM, []string{"poster", "posterurl", "cover", "coverurl"}, "")

	updatedAt := stringFieldAny(lowerFM, []string{"updatedat"}, fallbackNowISO)
	if info, statErr := os.Stat(cleanPath); statErr == nil && stringFieldAny(lowerFM, []string{"updatedat"}, "") == "" {
		updatedAt = info.ModTime().UTC().Format(time.RFC3339)
	}

	mr := model.MediaReview{
		ID:             id,
		Slug:           slug,
		Title:          title,
		MediaType:      mediaType,
		Tags:           tags,
		Genres:         genres,
		Ended:          ended,
		Rating:         ratingStr,
		RatingValue:    ratingVal,
		Priority:       priority,
		AddedDate:      addedDate,
		Consumed:       consumed,
		Started:        started,
		Status:         status,
		Body:           body,
		SourceFilePath: cleanPath,
		ContentHash:    store.SHA256Hex(raw),
		UpdatedAt:      updatedAt,
	}
	return mr, posterRef, nil
}

// IsMediaDashboardNote reports whether a parsed MediaReview looks like an Obsidian Dataview dashboard/summary note rather than a media entry.
func IsMediaDashboardNote(mr model.MediaReview) bool {
	lowerBody := strings.ToLower(mr.Body)
	if !strings.Contains(lowerBody, "```dataview") {
		return false
	}
	return len(mr.Tags) == 0 &&
		len(mr.Genres) == 0 &&
		strings.TrimSpace(mr.Rating) == "" &&
		mr.RatingValue == nil &&
		mr.Priority == nil &&
		strings.TrimSpace(mr.AddedDate) == ""
}

func shouldQueuePosterFetch(mr model.MediaReview, retryNotFound bool) bool {
	if mr.PosterAssetKey != "" || mr.PosterURL != "" {
		return false
	}
	return mr.PosterStatus == "" || (retryNotFound && mr.PosterStatus == "not_found")
}

// SyncObsidianMediaFolder syncs Hall of Media notes, resolves posters, and prunes removed files.
func SyncObsidianMediaFolder(
	ctx context.Context,
	mediaDir string,
	repo *store.Repository,
	mediaStore media.ObjectStore,
	fetcher PosterFetcher,
) (MediaSyncResult, error) {
	return SyncObsidianMediaFolderWithOptions(ctx, mediaDir, repo, mediaStore, fetcher, MediaSyncOptions{})
}

// SyncObsidianMediaFolderWithOptions syncs Hall of Media notes with configurable poster retry behavior.
func SyncObsidianMediaFolderWithOptions(
	ctx context.Context,
	mediaDir string,
	repo *store.Repository,
	mediaStore media.ObjectStore,
	fetcher PosterFetcher,
	opts MediaSyncOptions,
) (MediaSyncResult, error) {
	var res MediaSyncResult
	cleanDir := strings.TrimSpace(mediaDir)
	if cleanDir == "" {
		return res, nil
	}
	info, err := os.Stat(cleanDir)
	if err != nil || !info.IsDir() {
		return res, nil
	}

	files, err := CollectMarkdownFiles(cleanDir)
	if err != nil {
		return res, err
	}

	existingList, err := repo.ListMediaReviews(ctx)
	if err != nil {
		return res, err
	}
	byPath := make(map[string]*model.MediaReview, len(existingList))
	byID := make(map[string]*model.MediaReview, len(existingList))
	for i := range existingList {
		item := &existingList[i]
		byID[item.ID] = item
		if item.SourceFilePath != "" {
			byPath[filepath.Clean(item.SourceFilePath)] = item
		}
	}

	maxFetches := opts.MaxPosterFetches
	if maxFetches <= 0 {
		if opts.RetryNotFound {
			maxFetches = maxRetryPosterFetchesPerSync
		} else {
			maxFetches = maxAutoPosterFetchesPerSync
		}
	}

	type fetchCandidate struct {
		item model.MediaReview
	}

	var fetchQueue []fetchCandidate
	seenPaths := make(map[string]bool, len(files))

	for _, path := range files {
		cleanPath := filepath.Clean(path)

		rawBytes, rErr := os.ReadFile(cleanPath)
		if rErr != nil {
			return res, rErr
		}
		item, posterRef, pErr := ParseMediaReviewMarkdown(string(rawBytes), cleanPath, cleanDir, "")
		if pErr != nil {
			return res, pErr
		}
		if IsMediaDashboardNote(item) {
			continue
		}
		seenPaths[cleanPath] = true

		existing := byPath[cleanPath]
		if existing == nil {
			existing = byID[item.ID]
		}

		manualPosterApplied := false
		if posterRef != "" {
			if strings.HasPrefix(posterRef, "http://") || strings.HasPrefix(posterRef, "https://") {
				item.PosterURL = posterRef
				item.PosterStatus = "manual"
				manualPosterApplied = true
			} else if target := extractMediaEmbedTarget(posterRef); target != "" && mediaStore != nil {
				if resolved := findAttachmentFile(target, cleanPath, cleanDir, ""); resolved != "" {
					if data, readErr := os.ReadFile(resolved); readErr == nil && len(data) > 0 {
						ext := strings.ToLower(filepath.Ext(resolved))
						mt := http.DetectContentType(data)
						if ext == ".svg" {
							mt = "image/svg+xml"
						}
						if stored, sErr := storePosterBytes(ctx, repo, mediaStore, item.ID, item.Title, data, mt, ext, "manual"); sErr == nil {
							item.PosterAssetKey = stored.PosterAssetKey
							item.PosterURL = stored.PosterURL
							item.PosterStatus = "manual"
							manualPosterApplied = true
						}
					}
				}
			}
		}

		if existing != nil {
			item.ID = existing.ID
			if !manualPosterApplied {
				titleOrTypeChanged := existing.Title != item.Title || existing.MediaType != item.MediaType
				if existing.PosterStatus == "manual" || !titleOrTypeChanged {
					item.PosterURL = existing.PosterURL
					item.PosterAssetKey = existing.PosterAssetKey
					item.PosterStatus = existing.PosterStatus
				}
			}
			// Preserve Studio-edited body only if the file itself hasn't changed on disk.
			if existing.ContentHash == item.ContentHash &&
				existing.Title == item.Title &&
				existing.MediaType == item.MediaType &&
				existing.Status == item.Status &&
				existing.PosterStatus == item.PosterStatus &&
				existing.PosterAssetKey == item.PosterAssetKey &&
				existing.PosterURL == item.PosterURL &&
				slices.Equal(existing.Tags, item.Tags) &&
				slices.Equal(existing.Genres, item.Genres) {
				if fetcher != nil &&
					shouldQueuePosterFetch(*existing, opts.RetryNotFound) &&
					len(fetchQueue) < maxFetches {
					fetchQueue = append(fetchQueue, fetchCandidate{item: *existing})
				}
				res.Skipped++
				continue
			}
		}

		saved, uErr := repo.UpsertMediaReview(ctx, item)
		if uErr != nil {
			return res, uErr
		}
		res.Synced++

		if fetcher != nil &&
			shouldQueuePosterFetch(saved, opts.RetryNotFound) &&
			len(fetchQueue) < maxFetches {
			fetchQueue = append(fetchQueue, fetchCandidate{item: saved})
		}
	}

	if fetcher != nil && len(fetchQueue) > 0 {
		var (
			wg sync.WaitGroup
			mu sync.Mutex
		)
		sem := make(chan struct{}, 4)
		for _, cand := range fetchQueue {
			wg.Add(1)
			go func(mr model.MediaReview) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				poster, fErr := fetcher.FetchPoster(ctx, mr.ID, mr.Title, mr.MediaType)
				if fErr != nil {
					return
				}
				mr.PosterAssetKey = poster.PosterAssetKey
				mr.PosterURL = poster.PosterURL
				mr.PosterStatus = poster.PosterStatus
				if len(mr.Genres) == 0 && len(poster.Genres) > 0 {
					mr.Genres = poster.Genres
				}
				if _, uErr := repo.UpsertMediaReview(ctx, mr); uErr == nil && poster.PosterStatus == "found" {
					mu.Lock()
					res.PostersLoaded++
					mu.Unlock()
				}
			}(cand.item)
		}
		wg.Wait()
	}

	for _, existing := range existingList {
		if existing.SourceFilePath == "" || !IsPathWithin(existing.SourceFilePath, cleanDir) {
			continue
		}
		if seenPaths[filepath.Clean(existing.SourceFilePath)] {
			continue
		}
		if dErr := repo.DeleteMediaReview(ctx, existing.ID); dErr != nil && !errors.Is(dErr, store.ErrNotFound) {
			return res, dErr
		}
		res.Deleted++
	}

	return res, nil
}

func deriveMediaType(tags []string) string {
	for _, t := range tags {
		lt := strings.ToLower(strings.TrimSpace(t))
		for _, k := range knownMediaTypeTags {
			if lt == k.lower {
				return k.canonical
			}
		}
	}
	for _, t := range tags {
		trimmed := strings.TrimSpace(t)
		if trimmed != "" && !strings.EqualFold(trimmed, "media") {
			return trimmed
		}
	}
	return "Media"
}

func stringFieldAny(m map[string]any, keys []string, fallback string) string {
	for _, k := range keys {
		if v := stringField(m, k, ""); v != "" {
			return v
		}
	}
	return fallback
}

func stringSliceFieldAny(m map[string]any, keys []string) []string {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			vals := stringSliceField(m, k)
			if len(vals) > 0 {
				return vals
			}
			if s := stringField(m, k, ""); s != "" {
				return []string{s}
			}
		}
	}
	return []string{}
}

func parseRatingField(m map[string]any, keys []string) (string, *float64) {
	for _, k := range keys {
		val, ok := m[k]
		if !ok || val == nil {
			continue
		}
		switch v := val.(type) {
		case int:
			fv := float64(v)
			return strconv.Itoa(v), &fv
		case int64:
			fv := float64(v)
			return strconv.FormatInt(v, 10), &fv
		case float64:
			if math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			return strconv.FormatFloat(v, 'f', -1, 64), &v
		case string:
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				continue
			}
			head := trimmed
			if slash := strings.IndexByte(head, '/'); slash > 0 {
				head = strings.TrimSpace(head[:slash])
			}
			if fv, err := strconv.ParseFloat(head, 64); err == nil && !math.IsNaN(fv) && !math.IsInf(fv, 0) {
				return trimmed, &fv
			}
			return trimmed, nil
		}
	}
	return "", nil
}

func parseIntField(m map[string]any, keys []string) *int {
	for _, k := range keys {
		val, ok := m[k]
		if !ok || val == nil {
			continue
		}
		switch v := val.(type) {
		case int:
			out := v
			return &out
		case int64:
			out := int(v)
			return &out
		case float64:
			out := int(math.Round(v))
			return &out
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return &n
			}
		}
	}
	return nil
}

func parseDateField(m map[string]any, keys []string) string {
	for _, k := range keys {
		val, ok := m[k]
		if !ok || val == nil {
			continue
		}
		switch v := val.(type) {
		case time.Time:
			if !v.IsZero() {
				return v.Format("2006-01-02")
			}
		case string:
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func extractMediaEmbedTarget(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if m := imgEmbedTargetRe.FindStringSubmatch(trimmed); len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	if strings.HasPrefix(trimmed, "[[") && strings.HasSuffix(trimmed, "]]") {
		inner := strings.TrimSuffix(strings.TrimPrefix(trimmed, "[["), "]]")
		if pipe := strings.IndexByte(inner, '|'); pipe >= 0 {
			inner = inner[:pipe]
		}
		return strings.TrimSpace(inner)
	}
	return trimmed
}
