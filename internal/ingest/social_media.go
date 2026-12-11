package ingest

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

const (
	maxSocialMediaBytes  = 10 << 20
	socialMediaUserAgent = "big-boi/2.0 (social-media-sync; https://datbdo.com)"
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

// IsSocialMediaEnrichable reports whether post is an eligible Bluesky/X post needing media lookup.
func IsSocialMediaEnrichable(post model.Post) bool {
	src := strings.ToLower(strings.TrimSpace(post.Source))
	if src != "bluesky" && src != "x" && src != "twitter" {
		return false
	}
	if strings.TrimSpace(post.ExternalURL) == "" {
		return false
	}
	if len(post.MediaAssetKeys) > 0 {
		return false
	}
	return post.EmbedStatus != "resolved" && post.EmbedStatus != "no_media"
}

// PopulatePostMedia fetches remote Bluesky/X image URLs for post, mirrors them as artifacts when possible,
// and updates post fields in memory. It returns true if post was modified.
func (e *SocialMediaEnricher) PopulatePostMedia(ctx context.Context, post *model.Post) (bool, error) {
	if e == nil || post == nil || !IsSocialMediaEnrichable(*post) {
		return false, nil
	}

	client := e.client()
	var (
		imageURLs []string
		err       error
	)
	switch strings.ToLower(strings.TrimSpace(post.Source)) {
	case "bluesky":
		imageURLs, err = FetchBlueskyPostImages(ctx, BlueskyPullConfig{
			BaseURL:    e.BlueskyBaseURL,
			HTTPClient: client,
		}, post.ExternalURL)
	case "x", "twitter":
		imageURLs, err = FetchXPostImages(ctx, XPullConfig{
			BaseURL:    e.XBaseURL,
			HTTPClient: client,
		}, post.ExternalURL)
	}
	if err != nil {
		return false, err
	}

	if len(imageURLs) == 0 {
		post.EmbedStatus = "no_media"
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
