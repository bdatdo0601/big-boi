package ingest

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

const (
	maxSocialMediaBytes  = 10 << 20
	socialMediaUserAgent = "big-boi/2.0 (social-media-sync; +https://github.com/bdatdo0601/big-boi)"
)

// SocialMediaEnricher fetches and mirrors attached photos for Bluesky and X posts.
type SocialMediaEnricher struct {
	Repo           *store.Repository
	MediaStore     media.ObjectStore
	HTTPClient     *http.Client
	BlueskyBaseURL string
	XBaseURL       string
}

// SocialMediaBackfillReport summarizes one BackfillSocialPostMedia pass.
type SocialMediaBackfillReport struct {
	Checked  int `json:"checked"`
	Enriched int `json:"enriched"`
	NoMedia  int `json:"noMedia"`
	Failed   int `json:"failed"`
}

// SocialMetadataBackfillReport summarizes one BackfillSocialMetadata pass.
type SocialMetadataBackfillReport struct {
	Checked int `json:"checked"`
	Updated int `json:"updated"`
	Failed  int `json:"failed"`
}

func isSocialMediaPost(post model.Post) bool {
	src := strings.ToLower(strings.TrimSpace(post.Source))
	if src != "bluesky" && src != "x" && src != "twitter" {
		return false
	}
	return strings.TrimSpace(post.ExternalURL) != ""
}

// IsSocialMediaEnrichable reports whether post is an eligible Bluesky/X post needing media lookup.
func IsSocialMediaEnrichable(post model.Post) bool {
	if !isSocialMediaPost(post) {
		return false
	}
	if len(post.MediaAssetKeys) > 0 {
		return false
	}
	return post.EmbedStatus != "resolved" && post.EmbedStatus != "no_media"
}

func (e *SocialMediaEnricher) fetchSocialDetails(ctx context.Context, post model.Post) ([]string, *model.SocialMeta, error) {
	client := e.client()
	switch strings.ToLower(strings.TrimSpace(post.Source)) {
	case "bluesky":
		details, err := FetchBlueskyPostDetails(ctx, BlueskyPullConfig{
			BaseURL:    e.BlueskyBaseURL,
			HTTPClient: client,
		}, post.ExternalURL)
		if err != nil || details == nil {
			return nil, nil, err
		}
		return details.ImageURLs, details.Meta, nil
	case "x", "twitter":
		details, err := FetchXPostDetails(ctx, XPullConfig{
			BaseURL:    e.XBaseURL,
			HTTPClient: client,
		}, post.ExternalURL)
		if err != nil || details == nil {
			return nil, nil, err
		}
		return details.ImageURLs, details.Meta, nil
	default:
		return nil, nil, nil
	}
}

func mergeSocialMeta(existing, incoming *model.SocialMeta) *model.SocialMeta {
	if incoming == nil {
		return existing
	}
	if existing == nil {
		cp := *incoming
		return &cp
	}
	merged := *incoming
	merged.AuthorName = cmp.Or(incoming.AuthorName, existing.AuthorName)
	merged.AuthorHandle = cmp.Or(incoming.AuthorHandle, existing.AuthorHandle)
	merged.AuthorAvatarURL = cmp.Or(incoming.AuthorAvatarURL, existing.AuthorAvatarURL)
	merged.Verified = incoming.Verified || existing.Verified
	merged.Language = cmp.Or(incoming.Language, existing.Language)
	merged.Edited = incoming.Edited || existing.Edited
	if len(merged.MediaAlts) == 0 && len(existing.MediaAlts) > 0 {
		merged.MediaAlts = append([]string(nil), existing.MediaAlts...)
	}
	if merged.LinkCard == nil && existing.LinkCard != nil {
		cardCopy := *existing.LinkCard
		merged.LinkCard = &cardCopy
	}
	if merged.Quote == nil && existing.Quote != nil {
		quoteCopy := *existing.Quote
		merged.Quote = &quoteCopy
	}
	return &merged
}

func socialMetaContentEqual(a, b *model.SocialMeta) bool {
	if a == nil || b == nil {
		return a == b
	}
	ac := *a
	bc := *b
	ac.SyncedAt = ""
	bc.SyncedAt = ""
	return reflect.DeepEqual(ac, bc)
}

// PopulatePostMedia fetches remote Bluesky/X image URLs and social metadata for post, mirrors images
// as artifacts when possible, and updates post fields in memory. It returns true if post was modified.
func (e *SocialMediaEnricher) PopulatePostMedia(ctx context.Context, post *model.Post) (bool, error) {
	if e == nil || post == nil || !IsSocialMediaEnrichable(*post) {
		return false, nil
	}

	imageURLs, meta, err := e.fetchSocialDetails(ctx, *post)
	if err != nil {
		return false, err
	}
	if meta != nil {
		post.SocialMeta = mergeSocialMeta(post.SocialMeta, meta)
	}

	if len(imageURLs) == 0 {
		post.EmbedStatus = "no_media"
		if meta != nil {
			post.HasUnpublishedChanges = true
		}
		return true, nil
	}

	mediaKeys := make([]string, 0, len(imageURLs))
	seen := make(map[string]bool, len(imageURLs))
	artTitle := strings.TrimSpace(post.Title)
	if artTitle == "" {
		artTitle = "Social Post Image"
	}

	for _, rawURL := range imageURLs {
		key := rawURL
		if e.MediaStore != nil && e.Repo != nil {
			if mirroredKey, mErr := e.mirrorImageArtifact(ctx, artTitle, rawURL); mErr == nil && mirroredKey != "" {
				key = mirroredKey
			} else if mErr != nil {
				log.Printf("social media mirror warning (post=%s url=%s): %v", post.ID, rawURL, mErr)
			}
		}
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		mediaKeys = append(mediaKeys, key)
	}
	if len(mediaKeys) == 0 {
		post.EmbedStatus = "no_media"
		return true, nil
	}

	post.MediaAssetKeys = mediaKeys
	if strings.TrimSpace(post.CoverAssetKey) == "" {
		post.CoverAssetKey = mediaKeys[0]
	}
	post.EmbedStatus = "resolved"
	post.HasUnpublishedChanges = true
	return true, nil
}

// EnrichAndSavePost populates social media for post and persists changes to Repo if modified.
func (e *SocialMediaEnricher) EnrichAndSavePost(ctx context.Context, post model.Post) (model.Post, bool, error) {
	changed, err := e.PopulatePostMedia(ctx, &post)
	if err != nil || !changed {
		return post, false, err
	}
	if e.Repo == nil {
		return post, true, nil
	}
	post.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	saved, err := e.Repo.UpsertPost(ctx, post)
	if err != nil {
		return post, false, err
	}
	return saved, true, nil
}

// BackfillSocialPostMedia inspects all posts and enriches any Bluesky/X posts missing resolved media.
func (e *SocialMediaEnricher) BackfillSocialPostMedia(ctx context.Context) (SocialMediaBackfillReport, error) {
	var report SocialMediaBackfillReport
	if e == nil || e.Repo == nil {
		return report, nil
	}
	posts, err := e.Repo.ListPosts(ctx, false)
	if err != nil {
		return report, err
	}
	for _, p := range posts {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		if !IsSocialMediaEnrichable(p) {
			continue
		}
		report.Checked++
		updated, changed, err := e.EnrichAndSavePost(ctx, p)
		if err != nil {
			report.Failed++
			log.Printf("social media backfill warning (post=%s source=%s): %v", p.ID, p.Source, err)
			continue
		}
		if !changed {
			continue
		}
		if len(updated.MediaAssetKeys) > 0 {
			report.Enriched++
		} else if updated.EmbedStatus == "no_media" {
			report.NoMedia++
		}
	}
	return report, nil
}

// BackfillSocialMetadata refreshes reactions, author details, link cards, and quotes for Bluesky/X posts.
// When minAge > 0, posts synced more recently than minAge are skipped.
func (e *SocialMediaEnricher) BackfillSocialMetadata(ctx context.Context, minAge time.Duration) (SocialMetadataBackfillReport, error) {
	var report SocialMetadataBackfillReport
	if e == nil || e.Repo == nil {
		return report, nil
	}
	posts, err := e.Repo.ListPosts(ctx, false)
	if err != nil {
		return report, err
	}
	now := time.Now().UTC()
	for _, p := range posts {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		if !isSocialMediaPost(p) {
			continue
		}
		if minAge > 0 && p.SocialMeta != nil && strings.TrimSpace(p.SocialMeta.SyncedAt) != "" {
			if syncedAt, sErr := time.Parse(time.RFC3339, strings.TrimSpace(p.SocialMeta.SyncedAt)); sErr == nil {
				if now.Sub(syncedAt.UTC()) < minAge {
					continue
				}
			}
		}
		report.Checked++
		_, incomingMeta, err := e.fetchSocialDetails(ctx, p)
		if err != nil {
			report.Failed++
			log.Printf("social metadata backfill warning (post=%s source=%s): %v", p.ID, p.Source, err)
			continue
		}
		if incomingMeta == nil {
			continue
		}
		merged := mergeSocialMeta(p.SocialMeta, incomingMeta)
		if p.SocialMeta != nil && socialMetaContentEqual(p.SocialMeta, merged) {
			continue
		}
		p.SocialMeta = merged
		p.UpdatedAt = now.Format(time.RFC3339)
		p.HasUnpublishedChanges = true
		if _, uErr := e.Repo.UpsertPost(ctx, p); uErr != nil {
			report.Failed++
			log.Printf("social metadata save warning (post=%s source=%s): %v", p.ID, p.Source, uErr)
			continue
		}
		report.Updated++
	}
	return report, nil
}

func (e *SocialMediaEnricher) client() *http.Client {
	if e.HTTPClient != nil {
		return e.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (e *SocialMediaEnricher) mirrorImageArtifact(ctx context.Context, title, rawURL string) (string, error) {
	data, mimeType, ext, err := e.downloadImage(ctx, rawURL)
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", fmt.Errorf("downloaded social image is empty")
	}

	var width, height int
	if cfgImg, _, decErr := image.DecodeConfig(bytes.NewReader(data)); decErr == nil {
		if cfgImg.Width > 0 && cfgImg.Height > 0 {
			width = cfgImg.Width
			height = cfgImg.Height
		}
	}

	sha := store.SHA256Hex(string(data))
	stored, err := e.MediaStore.Put(ctx, media.PutInput{
		Category:    media.CategoryUploads,
		Visibility:  "public",
		SHA256:      sha,
		Ext:         ext,
		ContentType: mimeType,
		Data:        data,
	})
	if err != nil {
		return "", err
	}

	artID := "social-" + sha[:12]
	assetKey := "asset://" + artID
	nowISO := time.Now().UTC().Format(time.RFC3339)
	existing, _ := e.Repo.GetArtifactByKey(ctx, assetKey)
	createdAt := nowISO
	if existing != nil && existing.CreatedAt != "" {
		createdAt = existing.CreatedAt
	}
	if _, err := e.Repo.SaveArtifact(ctx, model.Artifact{
		ID:         artID,
		AssetKey:   assetKey,
		Kind:       "image",
		Title:      title,
		URL:        stored.PublicURL,
		MimeType:   mimeType,
		FilePath:   stored.LocalPath,
		StorageKey: stored.StorageKey,
		SHA256:     "sha256:" + sha,
		Width:      width,
		Height:     height,
		Visibility: "public",
		Gallery:    false,
		CreatedAt:  createdAt,
	}); err != nil {
		return "", err
	}
	return assetKey, nil
}

func (e *SocialMediaEnricher) downloadImage(ctx context.Context, rawURL string) ([]byte, string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", "", err
	}
	req.Header.Set("User-Agent", socialMediaUserAgent)
	resp, err := e.client().Do(req)
	if err != nil {
		return nil, "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", "", fmt.Errorf("download image HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSocialMediaBytes))
	if err != nil || len(data) == 0 {
		return nil, "", "", err
	}

	ct := http.DetectContentType(data)
	if ct == "application/octet-stream" {
		if headerCT := strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]); headerCT != "" {
			ct = headerCT
		}
	}
	if !strings.HasPrefix(ct, "image/") {
		return nil, "", "", fmt.Errorf("unexpected content-type %q", ct)
	}
	var ext string
	switch ct {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	case "image/gif":
		ext = ".gif"
	default:
		ext = ".jpg"
	}
	return data, ct, ext, nil
}

// SocialTimestampRepairReport summarizes one RepairSocialTimestamps pass.
type SocialTimestampRepairReport struct {
	PostsChecked   int `json:"postsChecked"`
	PostsRepaired  int `json:"postsRepaired"`
	EventsChecked  int `json:"eventsChecked"`
	EventsRepaired int `json:"eventsRepaired"`
}

// ResolveCanonicalSocialTimestamp derives the authoritative UTC RFC3339 timestamp from
// deterministic post identifiers (X Snowflake IDs or Bluesky TID rkeys) when available.
func ResolveCanonicalSocialTimestamp(source, rawType, externalURL string) (string, bool) {
	ls := strings.ToLower(strings.TrimSpace(source))
	lt := strings.ToLower(strings.TrimSpace(rawType))
	urlStr := strings.TrimSpace(externalURL)
	if urlStr == "" {
		return "", false
	}
	isX := ls == "x" || ls == "twitter" || ls == "pull:x" ||
		strings.HasPrefix(lt, "x.") || strings.Contains(ls, "twitter") ||
		ExtractTweetID(urlStr) != ""
	if isX {
		if ts, ok := ExtractXTweetTimestamp(urlStr); ok {
			return ts.UTC().Truncate(time.Second).Format(time.RFC3339), true
		}
	}
	_, isBskyURI := ParseBlueskyPostATURI(urlStr)
	isBsky := strings.Contains(ls, "bluesky") || strings.Contains(ls, "bsky") ||
		strings.Contains(lt, "bluesky") || isBskyURI
	if isBsky {
		if ts, ok := ExtractBlueskyPostTimestamp(urlStr); ok {
			return ts.UTC().Truncate(time.Second).Format(time.RFC3339), true
		}
	}
	return "", false
}

func sameUTCSecond(existingRaw, canonicalRFC3339 string) bool {
	if strings.TrimSpace(existingRaw) == canonicalRFC3339 {
		return true
	}
	canonTS, err := time.Parse(time.RFC3339, canonicalRFC3339)
	if err != nil {
		return false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if existingTS, eErr := time.Parse(layout, strings.TrimSpace(existingRaw)); eErr == nil {
			return existingTS.UTC().Truncate(time.Second).Equal(canonTS.UTC().Truncate(time.Second))
		}
	}
	return false
}

// RepairSocialTimestamps repairs social posts and events whose stored timestamps reflect
// ingestion time instead of the canonical creation timestamp encoded in their X/Bluesky IDs.
func RepairSocialTimestamps(ctx context.Context, repo *store.Repository) (SocialTimestampRepairReport, error) {
	var report SocialTimestampRepairReport
	if repo == nil {
		return report, nil
	}

	posts, err := repo.ListPosts(ctx, false)
	if err != nil {
		return report, err
	}
	for _, p := range posts {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		report.PostsChecked++
		canonicalTS, ok := ResolveCanonicalSocialTimestamp(p.Source, "", p.ExternalURL)
		if !ok || sameUTCSecond(p.PublishedAt, canonicalTS) {
			continue
		}
		p.PublishedAt = canonicalTS
		p.HasUnpublishedChanges = true
		if _, err := repo.UpsertPost(ctx, p); err != nil {
			return report, err
		}
		report.PostsRepaired++
	}

	events, err := repo.ListEvents(ctx, false)
	if err != nil {
		return report, err
	}
	for _, ev := range events {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		report.EventsChecked++
		canonicalTS, ok := ResolveCanonicalSocialTimestamp(ev.Source, ev.RawType, ev.URL)
		if !ok || sameUTCSecond(ev.Timestamp, canonicalTS) {
			continue
		}
		ev.Timestamp = canonicalTS
		if _, err := repo.UpsertEvent(ctx, ev); err != nil {
			return report, err
		}
		report.EventsRepaired++
	}
	return report, nil
}
