package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
)

const defaultBlueskyBaseURL = "https://public.api.bsky.app"

// BlueskyPullRequest holds optional cursor and actor parameters for plugin_pull.
type BlueskyPullRequest struct {
	Cursor string `json:"cursor,omitempty"`
	Handle string `json:"handle,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// FleetPullItem matches Fleet's plugin_pull normalized item payload (fleet.event.v1).
type FleetPullItem struct {
	SchemaVersion string         `json:"schema_version,omitempty"`
	Type          string         `json:"type"`
	Kind          string         `json:"kind,omitempty"`
	DedupeKey     string         `json:"dedupe_key"`
	ExternalID    string         `json:"external_id"`
	EventType     string         `json:"event_type"`
	Source        string         `json:"source"`
	Title         string         `json:"title"`
	Summary       string         `json:"summary,omitempty"`
	Body          string                 `json:"body,omitempty"`
	URL           string                 `json:"url,omitempty"`
	Links         []model.FleetEventLink `json:"links,omitempty"`
	Actor         string                 `json:"actor,omitempty"`
	Visibility    string         `json:"visibility,omitempty"`
	Tags          []string       `json:"tags,omitempty"`
	Timestamp     string         `json:"timestamp,omitempty"`
	Payload       map[string]any `json:"payload,omitempty"`
}

// BlueskyPullResponse is returned to Fleet's plugin_pull poller.
type BlueskyPullResponse struct {
	Cursor string          `json:"cursor"`
	Events []FleetPullItem `json:"events"`
}

// BlueskyPullConfig configures the Bluesky author feed puller.
type BlueskyPullConfig struct {
	BaseURL    string
	Handle     string
	HTTPClient *http.Client
}

type bskyAuthorFeedResponse struct {
	Feed []bskyFeedViewPost `json:"feed"`
}

type bskyFeedViewPost struct {
	Post   bskyPostView    `json:"post"`
	Reason *bskyFeedReason `json:"reason,omitempty"`
}

type bskyFeedReason struct {
	Type string `json:"$type"`
}

type bskyPostView struct {
	URI           string             `json:"uri"`
	CID           string             `json:"cid"`
	IndexedAt     string             `json:"indexedAt"`
	Author        bskyAuthorView     `json:"author"`
	Record        bskyPostRecord     `json:"record"`
	Embed         *bskyPostEmbedView `json:"embed,omitempty"`
	LikeCount     int                `json:"likeCount"`
	RepostCount   int                `json:"repostCount"`
	ReplyCount    int                `json:"replyCount"`
	QuoteCount    int                `json:"quoteCount"`
	BookmarkCount int                `json:"bookmarkCount"`
}

type bskyEmbedExternalView struct {
	URI         string `json:"uri"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Thumb       string `json:"thumb"`
}

type bskyEmbedRecordAuthor struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"displayName"`
}

type bskyEmbedRecordValue struct {
	Text      string `json:"text"`
	CreatedAt string `json:"createdAt"`
}

type bskyEmbedRecordNode struct {
	Type   string                `json:"$type"`
	URI    string                `json:"uri"`
	Author bskyEmbedRecordAuthor `json:"author"`
	Value  bskyEmbedRecordValue  `json:"value"`
	Record *bskyEmbedRecordNode  `json:"record,omitempty"`
}

type bskyPostEmbedView struct {
	Type     string                 `json:"$type"`
	Images   []bskyEmbedImageView   `json:"images,omitempty"`
	Media    *bskyPostEmbedView     `json:"media,omitempty"`
	External *bskyEmbedExternalView `json:"external,omitempty"`
	Record   *bskyEmbedRecordNode   `json:"record,omitempty"`
}

type bskyEmbedImageView struct {
	Thumb    string `json:"thumb"`
	Fullsize string `json:"fullsize"`
	Alt      string `json:"alt,omitempty"`
}

type bskyPostThreadResponse struct {
	Thread struct {
		Post bskyPostView `json:"post"`
	} `json:"thread"`
}

type bskyAuthorView struct {
	Handle      string `json:"handle"`
	DisplayName string `json:"displayName"`
	Avatar      string `json:"avatar"`
}

type bskyPostRecord struct {
	Text      string   `json:"text"`
	CreatedAt string   `json:"createdAt"`
	Langs     []string `json:"langs,omitempty"`
}

// BlueskyPostDetails contains extracted media URLs and rich social metadata for a Bluesky post.
type BlueskyPostDetails struct {
	ImageURLs []string
	Meta      *model.SocialMeta
}

// PullBlueskyFeed fetches recent Bluesky posts newer than req.Cursor for the configured handle.
func PullBlueskyFeed(ctx context.Context, cfg BlueskyPullConfig, req BlueskyPullRequest) (BlueskyPullResponse, error) {
	handle := strings.TrimSpace(strings.TrimPrefix(req.Handle, "@"))
	if handle == "" {
		handle = strings.TrimSpace(strings.TrimPrefix(cfg.Handle, "@"))
	}
	if handle == "" {
		return BlueskyPullResponse{Cursor: req.Cursor, Events: []FleetPullItem{}}, nil
	}

	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultBlueskyBaseURL
	}
	limit := req.Limit
	if limit <= 0 || limit > 50 {
		limit = 25
	}

	endpoint := fmt.Sprintf(
		"%s/xrpc/app.bsky.feed.getAuthorFeed?actor=%s&filter=posts_no_replies&limit=%d",
		baseURL,
		url.QueryEscape(handle),
		limit,
	)

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return BlueskyPullResponse{}, err
	}
	httpReq.Header.Set("Accept", "application/json")

	resp, err := client.Do(httpReq)
	if err != nil {
		return BlueskyPullResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return BlueskyPullResponse{}, fmt.Errorf("bluesky API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}

	var parsed bskyAuthorFeedResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&parsed); err != nil {
		return BlueskyPullResponse{}, fmt.Errorf("decode bluesky response: %w", err)
	}

	cursorTime, hasCursor := parseBlueskyCursor(req.Cursor)
	newestTime := cursorTime
	nextCursor := req.Cursor
	items := make([]FleetPullItem, 0, len(parsed.Feed))

	for _, entry := range parsed.Feed {
		// Skip reposts so only self-authored posts are emitted.
		if entry.Reason != nil && strings.Contains(entry.Reason.Type, "reasonRepost") {
			continue
		}
		postTime, ok := parseBlueskyPostTime(entry.Post)
		if hasCursor && ok && !postTime.After(cursorTime) {
			continue
		}
		if hasCursor && !ok && entry.Post.URI == req.Cursor {
			continue
		}
		if ok && (newestTime.IsZero() || postTime.After(newestTime)) {
			newestTime = postTime
			nextCursor = postTime.UTC().Format(time.RFC3339Nano)
		} else if nextCursor == "" && entry.Post.URI != "" {
			nextCursor = entry.Post.URI
		}

		items = append(items, toFleetPullItem(entry.Post, handle, postTime))
	}

	return BlueskyPullResponse{
		Cursor: nextCursor,
		Events: items,
	}, nil
}

// ExtractBlueskyHandle finds a Bluesky handle in portfolio social profiles if configured.
func ExtractBlueskyHandle(profiles []model.Profile) string {
	for _, prof := range profiles {
		network := strings.ToLower(strings.TrimSpace(prof.Network))
		rawURL := strings.TrimSpace(prof.URL)
		if network != "bluesky" && network != "bsky" && !strings.Contains(strings.ToLower(rawURL), "bsky.app/profile/") {
			continue
		}
		if idx := strings.Index(strings.ToLower(rawURL), "bsky.app/profile/"); idx >= 0 {
			rest := rawURL[idx+len("bsky.app/profile/"):]
			rest = strings.Trim(rest, "/")
			if slash := strings.IndexByte(rest, '/'); slash >= 0 {
				rest = rest[:slash]
			}
			rest = strings.TrimPrefix(rest, "@")
			if rest != "" {
				return rest
			}
		}
		if u := strings.TrimPrefix(strings.TrimSpace(prof.Username), "@"); u != "" && (network == "bluesky" || network == "bsky") {
			return u
		}
	}
	return ""
}

func parseBlueskyCursor(raw string) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, false
	}
	if ts, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return ts, true
	}
	if ts, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return ts, true
	}
	return time.Time{}, false
}

func parseBlueskyPostTime(post bskyPostView) (time.Time, bool) {
	for _, raw := range []string{post.IndexedAt, post.Record.CreatedAt} {
		if ts, ok := parseBlueskyCursor(raw); ok {
			return ts, true
		}
	}
	return time.Time{}, false
}

func toFleetPullItem(post bskyPostView, fallbackHandle string, ts time.Time) FleetPullItem {
	authorHandle := strings.TrimSpace(post.Author.Handle)
	if authorHandle == "" {
		authorHandle = fallbackHandle
	}
	postURL := buildBlueskyPostURL(authorHandle, post.URI)
	text := strings.TrimSpace(post.Record.Text)
	title := text
	if title == "" {
		title = "Bluesky post by @" + authorHandle
	}
	if len(title) > 120 {
		title = strings.TrimSpace(title[:117]) + "..."
	}
	tsStr := ""
	if !ts.IsZero() {
		tsStr = ts.UTC().Format(time.RFC3339)
	}
	extID := strings.TrimSpace(post.URI)
	if extID == "" {
		extID = strings.TrimSpace(post.CID)
	}
	payload := map[string]any{
		"uri":    post.URI,
		"cid":    post.CID,
		"handle": authorHandle,
		"text":   text,
		"url":    postURL,
	}
	if tsStr != "" {
		payload["timestamp"] = tsStr
	}
	if images := extractBlueskyEmbedImageURLs(post.Embed); len(images) > 0 {
		payload["images"] = images
	}
	if post.LikeCount > 0 {
		payload["likes"] = post.LikeCount
	}
	if post.RepostCount > 0 {
		payload["reposts"] = post.RepostCount
	}
	if post.ReplyCount > 0 {
		payload["replies"] = post.ReplyCount
	}
	if post.QuoteCount > 0 {
		payload["quotes"] = post.QuoteCount
	}
	if post.BookmarkCount > 0 {
		payload["bookmarks"] = post.BookmarkCount
	}
	var links []model.FleetEventLink
	if postURL != "" {
		links = []model.FleetEventLink{{
			Rel:      "source",
			Provider: "bluesky",
			Label:    "Bluesky",
			URL:      postURL,
		}}
	}
	return FleetPullItem{
		SchemaVersion: "fleet.event.v1",
		Type:          "bluesky.post",
		Kind:          "custom",
		DedupeKey:     extID,
		ExternalID:    extID,
		EventType:     "bluesky.post",
		Source:        "bluesky",
		Title:         title,
		Summary:       text,
		Body:          text,
		URL:           postURL,
		Links:         links,
		Actor:         authorHandle,
		Visibility:    "public",
		Timestamp:     tsStr,
		Payload:       payload,
	}
}

func buildBlueskyPostURL(handle, uri string) string {
	// at://did:plc:xxx/app.bsky.feed.post/3k...
	const marker = "/app.bsky.feed.post/"
	idx := strings.LastIndex(uri, marker)
	if idx < 0 || handle == "" {
		return ""
	}
	rkey := strings.TrimSpace(uri[idx+len(marker):])
	if rkey == "" {
		return ""
	}
	return fmt.Sprintf("https://bsky.app/profile/%s/post/%s", url.PathEscape(handle), url.PathEscape(rkey))
}

func extractBlueskyEmbedImages(embed *bskyPostEmbedView) ([]string, []string, bool) {
	if embed == nil {
		return nil, nil, false
	}
	seen := make(map[string]bool)
	var out []string
	var alts []string
	hasAnyAlt := false
	var walk func(node *bskyPostEmbedView)
	walk = func(node *bskyPostEmbedView) {
		if node == nil {
			return
		}
		for _, img := range node.Images {
			raw := strings.TrimSpace(img.Fullsize)
			if raw == "" {
				raw = strings.TrimSpace(img.Thumb)
			}
			if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
				continue
			}
			if !seen[raw] {
				seen[raw] = true
				out = append(out, raw)
				cleanAlt := strings.TrimSpace(img.Alt)
				if cleanAlt != "" {
					hasAnyAlt = true
				}
				alts = append(alts, cleanAlt)
			}
		}
		if node.Media != nil {
			walk(node.Media)
		}
	}
	walk(embed)
	return out, alts, hasAnyAlt
}

func extractBlueskyEmbedImageURLs(embed *bskyPostEmbedView) []string {
	urls, _, _ := extractBlueskyEmbedImages(embed)
	return urls
}

func extractBlueskyLinkCard(embed *bskyPostEmbedView) *model.SocialLinkCard {
	if embed == nil {
		return nil
	}
	ext := embed.External
	if ext == nil && embed.Media != nil {
		ext = embed.Media.External
	}
	if ext == nil {
		return nil
	}
	targetURL := strings.TrimSpace(ext.URI)
	if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
		return nil
	}
	domain := ""
	if u, err := url.Parse(targetURL); err == nil {
		domain = strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	}
	thumb := strings.TrimSpace(ext.Thumb)
	if !strings.HasPrefix(thumb, "http://") && !strings.HasPrefix(thumb, "https://") {
		thumb = ""
	}
	return &model.SocialLinkCard{
		URL:         targetURL,
		Title:       strings.TrimSpace(ext.Title),
		Description: strings.TrimSpace(ext.Description),
		Domain:      domain,
		ImageURL:    thumb,
	}
}

func extractBlueskyQuote(embed *bskyPostEmbedView) *model.SocialQuote {
	if embed == nil || embed.Record == nil {
		return nil
	}
	rec := embed.Record
	if rec.Record != nil {
		rec = rec.Record
	}
	text := strings.TrimSpace(rec.Value.Text)
	handle := strings.TrimPrefix(strings.TrimSpace(rec.Author.Handle), "@")
	name := strings.TrimSpace(rec.Author.DisplayName)
	if text == "" && handle == "" && name == "" {
		return nil
	}
	return &model.SocialQuote{
		AuthorName:   name,
		AuthorHandle: handle,
		Text:         text,
		URL:          buildBlueskyPostURL(handle, rec.URI),
		CreatedAt:    strings.TrimSpace(rec.Value.CreatedAt),
	}
}

func extractBlueskyMeta(post bskyPostView, alts []string, hasAnyAlt bool) *model.SocialMeta {
	lang := ""
	for _, l := range post.Record.Langs {
		if trimmed := strings.TrimSpace(l); trimmed != "" {
			lang = trimmed
			break
		}
	}
	avatar := strings.TrimSpace(post.Author.Avatar)
	if !strings.HasPrefix(avatar, "http://") && !strings.HasPrefix(avatar, "https://") {
		avatar = ""
	}
	meta := &model.SocialMeta{
		AuthorName:      strings.TrimSpace(post.Author.DisplayName),
		AuthorHandle:    strings.TrimPrefix(strings.TrimSpace(post.Author.Handle), "@"),
		AuthorAvatarURL: avatar,
		Likes:           max(0, post.LikeCount),
		Reposts:         max(0, post.RepostCount),
		Replies:         max(0, post.ReplyCount),
		Quotes:          max(0, post.QuoteCount),
		Bookmarks:       max(0, post.BookmarkCount),
		Language:        lang,
		LinkCard:        extractBlueskyLinkCard(post.Embed),
		Quote:           extractBlueskyQuote(post.Embed),
		SyncedAt:        time.Now().UTC().Format(time.RFC3339),
	}
	if hasAnyAlt {
		meta.MediaAlts = alts
	}
	return meta
}

// ParseBlueskyPostATURI converts a bsky.app post URL or AT URI into a canonical AT URI.
func ParseBlueskyPostATURI(rawURL string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", false
	}
	if strings.HasPrefix(trimmed, "at://") {
		rest := strings.TrimPrefix(trimmed, "at://")
		parts := strings.Split(strings.Trim(rest, "/"), "/")
		if len(parts) == 3 && parts[0] != "" && parts[1] == "app.bsky.feed.post" && parts[2] != "" {
			return "at://" + parts[0] + "/app.bsky.feed.post/" + parts[2], true
		}
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", false
	}
	host := strings.ToLower(strings.TrimPrefix(u.Host, "www."))
	if host != "bsky.app" {
		return "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 4 || parts[0] != "profile" || parts[1] == "" || parts[2] != "post" || parts[3] == "" {
		return "", false
	}
	actor := strings.TrimPrefix(parts[1], "@")
	rkey := parts[3]
	if actor == "" || rkey == "" {
		return "", false
	}
	return "at://" + actor + "/app.bsky.feed.post/" + rkey, true
}

// DecodeBlueskyTIDTimestamp decodes an ATProto TID record key into its UTC creation time.
func DecodeBlueskyTIDTimestamp(rkey string) (time.Time, bool) {
	trimmed := strings.TrimSpace(rkey)
	if len(trimmed) != 13 {
		return time.Time{}, false
	}
	const alphabet = "234567abcdefghijklmnopqrstuvwxyz"
	var val uint64
	for i := 0; i < len(trimmed); i++ {
		digit := strings.IndexByte(alphabet, trimmed[i])
		if digit < 0 {
			return time.Time{}, false
		}
		if i == 0 && digit >= 16 {
			return time.Time{}, false
		}
		val = (val << 5) | uint64(digit)
	}
	micros := int64(val >> 10)
	ts := time.UnixMicro(micros).UTC()
	minTS := time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC)
	maxTS := time.Now().UTC().Add(24 * time.Hour)
	if ts.Before(minTS) || ts.After(maxTS) {
		return time.Time{}, false
	}
	return ts, true
}

// ExtractBlueskyPostTimestamp extracts and decodes the creation time from a bsky.app URL or AT URI.
func ExtractBlueskyPostTimestamp(postURL string) (time.Time, bool) {
	atURI, ok := ParseBlueskyPostATURI(postURL)
	if !ok {
		return time.Time{}, false
	}
	const marker = "/app.bsky.feed.post/"
	idx := strings.LastIndex(atURI, marker)
	if idx < 0 {
		return time.Time{}, false
	}
	rkey := strings.TrimSpace(atURI[idx+len(marker):])
	return DecodeBlueskyTIDTimestamp(rkey)
}

// FetchBlueskyPostImages fetches image URLs attached to a single Bluesky post.
func FetchBlueskyPostImages(ctx context.Context, cfg BlueskyPullConfig, postURL string) ([]string, error) {
	details, err := FetchBlueskyPostDetails(ctx, cfg, postURL)
	if err != nil || details == nil {
		return nil, err
	}
	return details.ImageURLs, nil
}

// FetchBlueskyPostDetails fetches attached image URLs, reaction counts, author details,
// link cards, and quoted posts for a single Bluesky post.
func FetchBlueskyPostDetails(ctx context.Context, cfg BlueskyPullConfig, postURL string) (*BlueskyPostDetails, error) {
	atURI, ok := ParseBlueskyPostATURI(postURL)
	if !ok {
		return nil, nil
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultBlueskyBaseURL
	}
	endpoint := fmt.Sprintf(
		"%s/xrpc/app.bsky.feed.getPostThread?uri=%s&depth=0",
		baseURL,
		url.QueryEscape(atURI),
	)
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("bluesky post lookup HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}

	var parsed bskyPostThreadResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode bluesky post thread: %w", err)
	}
	urls, alts, hasAnyAlt := extractBlueskyEmbedImages(parsed.Thread.Post.Embed)
	return &BlueskyPostDetails{
		ImageURLs: urls,
		Meta:      extractBlueskyMeta(parsed.Thread.Post, alts, hasAnyAlt),
	}, nil
}
