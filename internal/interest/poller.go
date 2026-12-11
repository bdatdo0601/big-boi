package interest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

const (
	maxFeedBodyBytes    = 4 << 20 // 4 MiB
	maxItemsPerSource   = 200
	defaultPollTimeout  = 15 * time.Second
	pollConcurrency     = 4
	feedUserAgentHeader = "BigBoi-InterestStream/2.0"
)

// ValidateFeedURL validates that raw is an HTTP/HTTPS URL and blocks private/loopback targets unless allowPrivateHosts is true.
func ValidateFeedURL(raw string, allowPrivateHosts bool) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return errors.New("feed URL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return errors.New("feed URL must use http or https")
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return errors.New("feed URL must include a host")
	}
	if allowPrivateHosts {
		return nil
	}
	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".local") || strings.HasSuffix(lowerHost, ".internal") {
		return errors.New("private or local feed host is not allowed")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return errors.New("private or loopback IP address is not allowed")
		}
	}
	return nil
}

// Poller fetches external RSS/Atom/JSON feeds and Reddit OAuth subreddit streams.
type Poller struct {
	Repo              *store.Repository
	HTTPClient        *http.Client
	RedditClient      *RedditClient
	HostPace          time.Duration
	AllowPrivateHosts bool
	Now               func() time.Time
}

// PollSourceResult captures the outcome of polling one feed source.
type PollSourceResult struct {
	SourceID    string `json:"sourceId"`
	Name        string `json:"name"`
	NotModified bool   `json:"notModified"`
	Upserted    int    `json:"upserted"`
	Pruned      int    `json:"pruned"`
	Error       string `json:"error,omitempty"`
}

// PollBatchResult summarizes a poll pass across enabled sources.
type PollBatchResult struct {
	SourcesPolled int                `json:"sourcesPolled"`
	Changed       bool               `json:"changed"`
	Results       []PollSourceResult `json:"results"`
}

func (p *Poller) now() time.Time {
	if p != nil && p.Now != nil {
		return p.Now().UTC()
	}
	return time.Now().UTC()
}

func (p *Poller) client() *http.Client {
	if p != nil && p.HTTPClient != nil {
		return p.HTTPClient
	}
	return &http.Client{Timeout: defaultPollTimeout}
}

// PollSource fetches and persists items for one FeedSource using conditional HTTP GET headers.
func (p *Poller) PollSource(ctx context.Context, src model.FeedSource) (PollSourceResult, error) {
	res := PollSourceResult{
		SourceID: src.ID,
		Name:     src.Name,
	}
	now := p.now()
	nowISO := now.Format(time.RFC3339)

	persistErr := func(err error) (PollSourceResult, error) {
		msg := err.Error()
		res.Error = msg
		src.LastFetchedAt = nowISO
		src.LastError = msg
		if p.Repo != nil {
			_, _ = p.Repo.UpsertFeedSource(ctx, src)
		}
		return res, err
	}

	if strings.EqualFold(strings.TrimSpace(src.Kind), "reddit") {
		return p.pollRedditSource(ctx, src)
	}

	if err := ValidateFeedURL(src.URL, p.AllowPrivateHosts); err != nil {
		return persistErr(err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, defaultPollTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, src.URL, nil)
	if err != nil {
		return persistErr(err)
	}
	req.Header.Set("User-Agent", feedUserAgentHeader)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/feed+json, application/xml, text/xml, application/json;q=0.9, */*;q=0.1")
	if strings.TrimSpace(src.ETag) != "" {
		req.Header.Set("If-None-Match", strings.TrimSpace(src.ETag))
	}
	if strings.TrimSpace(src.LastModified) != "" {
		req.Header.Set("If-Modified-Since", strings.TrimSpace(src.LastModified))
	}

	resp, err := p.client().Do(req)
	if err != nil {
		return persistErr(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		res.NotModified = true
		src.LastFetchedAt = nowISO
		src.LastError = ""
		if p.Repo != nil {
			if _, upErr := p.Repo.UpsertFeedSource(ctx, src); upErr != nil {
				return res, upErr
			}
		}
		return res, nil
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return persistErr(fmt.Errorf("HTTP 429 rate-limited%s", formatRateLimitHint(resp.Header)))
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return persistErr(fmt.Errorf("HTTP %d from feed", resp.StatusCode))
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedBodyBytes))
	if err != nil {
		return persistErr(err)
	}

	parsed, err := ParseFeed(body, src.URL, now)
	if err != nil {
		return persistErr(fmt.Errorf("parse feed: %w", err))
	}

	if p.Repo == nil {
		res.Upserted = len(parsed.Items)
		return res, nil
	}

	existingItems, err := p.Repo.ListFeedItems(ctx, src.ID)
	if err != nil {
		return persistErr(err)
	}
	existingByID := make(map[string]model.FeedItem, len(existingItems))
	for _, ex := range existingItems {
		existingByID[ex.ID] = ex
	}

	seenThisBatch := make(map[string]bool, len(parsed.Items))
	upserted := 0
	for _, entry := range parsed.Items {
		itemID := DeterministicItemID(src.ID, entry.GUID)
		if seenThisBatch[itemID] {
			continue
		}
		seenThisBatch[itemID] = true

		tags := cleanTags(append(append([]string{}, src.Tags...), entry.Tags...))
		item := model.FeedItem{
			ID:          itemID,
			SourceID:    src.ID,
			SourceName:  src.Name,
			GUID:        entry.GUID,
			Title:       entry.Title,
			URL:         entry.URL,
			Summary:     entry.Summary,
			Author:      entry.Author,
			Tags:        tags,
			PublishedAt: entry.PublishedAt,
			FetchedAt:   nowISO,
		}
		if prev, ok := existingByID[itemID]; ok {
			item.Muted = prev.Muted
			item.Read = prev.Read
			if item.PublishedAt == "" {
				item.PublishedAt = prev.PublishedAt
			}
		}
		if _, err := p.Repo.UpsertFeedItem(ctx, item); err != nil {
			return persistErr(err)
		}
		upserted++
	}

	allItems, err := p.Repo.ListFeedItems(ctx, src.ID)
	if err == nil && len(allItems) > maxItemsPerSource {
		for _, stale := range allItems[maxItemsPerSource:] {
			if delErr := p.Repo.DeleteFeedItem(ctx, stale.ID); delErr == nil {
				res.Pruned++
			}
		}
	}

	if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" {
		src.ETag = etag
	}
	if lastMod := strings.TrimSpace(resp.Header.Get("Last-Modified")); lastMod != "" {
		src.LastModified = lastMod
	}
	src.LastFetchedAt = nowISO
	src.LastItemCount = len(parsed.Items)
	src.LastError = ""
	if _, err := p.Repo.UpsertFeedSource(ctx, src); err != nil {
		return res, err
	}

	res.Upserted = upserted
	return res, nil
}

// PollAll polls enabled FeedSources, serializing same-host RSS requests and Reddit OAuth polls.
func (p *Poller) PollAll(ctx context.Context) (PollBatchResult, error) {
	if p == nil || p.Repo == nil {
		return PollBatchResult{}, nil
	}
	sources, err := p.Repo.ListFeedSources(ctx)
	if err != nil {
		return PollBatchResult{}, err
	}
	enabled := make([]model.FeedSource, 0, len(sources))
	for _, src := range sources {
		if src.Enabled {
			enabled = append(enabled, src)
		}
	}
	out := PollBatchResult{
		SourcesPolled: len(enabled),
		Results:       make([]PollSourceResult, len(enabled)),
	}
	if len(enabled) == 0 {
		return out, nil
	}

	type indexedSource struct {
		idx int
		src model.FeedSource
	}
	groups := make(map[string][]indexedSource)
	var groupKeys []string
	for i, src := range enabled {
		groupKey := sourceHostGroupKey(src)
		if _, exists := groups[groupKey]; !exists {
			groupKeys = append(groupKeys, groupKey)
		}
		groups[groupKey] = append(groups[groupKey], indexedSource{idx: i, src: src})
	}

	sem := make(chan struct{}, pollConcurrency)
	var wg sync.WaitGroup
	for _, key := range groupKeys {
		items := groups[key]
		wg.Add(1)
		go func(batch []indexedSource) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				for _, entry := range batch {
					out.Results[entry.idx] = PollSourceResult{
						SourceID: entry.src.ID,
						Name:     entry.src.Name,
						Error:    ctx.Err().Error(),
					}
				}
				return
			}
			for j, entry := range batch {
				if j > 0 && p.HostPace > 0 {
					timer := time.NewTimer(p.HostPace)
					select {
					case <-ctx.Done():
						timer.Stop()
						out.Results[entry.idx] = PollSourceResult{
							SourceID: entry.src.ID,
							Name:     entry.src.Name,
							Error:    ctx.Err().Error(),
						}
						continue
					case <-timer.C:
					}
				}
				r, _ := p.PollSource(ctx, entry.src)
				out.Results[entry.idx] = r
			}
		}(items)
	}
	wg.Wait()

	for _, r := range out.Results {
		if r.Upserted > 0 || r.Pruned > 0 {
			out.Changed = true
			break
		}
	}
	return out, nil
}

func sourceHostGroupKey(src model.FeedSource) string {
	if strings.EqualFold(strings.TrimSpace(src.Kind), "reddit") {
		return "reddit-oauth"
	}
	if u, err := url.Parse(strings.TrimSpace(src.URL)); err == nil && u.Hostname() != "" {
		return "host:" + strings.ToLower(u.Hostname())
	}
	return "source:" + src.ID
}

func (p *Poller) pollRedditSource(ctx context.Context, src model.FeedSource) (PollSourceResult, error) {
	res := PollSourceResult{
		SourceID: src.ID,
		Name:     src.Name,
	}
	now := p.now()
	nowISO := now.Format(time.RFC3339)

	persistErr := func(err error) (PollSourceResult, error) {
		msg := err.Error()
		res.Error = msg
		src.LastFetchedAt = nowISO
		src.LastError = msg
		if p.Repo != nil {
			_, _ = p.Repo.UpsertFeedSource(ctx, src)
		}
		return res, err
	}

	if p.RedditClient == nil || !p.RedditClient.Configured() {
		return persistErr(errors.New("reddit OAuth is not configured (set BIGBOI_REDDIT_CLIENT_ID and BIGBOI_REDDIT_CLIENT_SECRET)"))
	}

	subs, err := NormalizeSubreddits(src.Subreddits)
	if err != nil {
		return persistErr(err)
	}
	sortMode := NormalizeRedditSort(src.RedditSort)
	timeframe := NormalizeRedditTimeframe(src.RedditTimeframe)
	limit := src.RedditLimit
	if limit < 1 {
		limit = 5
	} else if limit > 50 {
		limit = 50
	}

	var existingByID map[string]model.FeedItem
	if p.Repo != nil {
		existingItems, lErr := p.Repo.ListFeedItems(ctx, src.ID)
		if lErr != nil {
			return persistErr(lErr)
		}
		existingByID = make(map[string]model.FeedItem, len(existingItems))
		for _, ex := range existingItems {
			existingByID[ex.ID] = ex
		}
	}

	pace := p.RedditClient.RequestPace()
	var subErrors []string
	var collected []RedditPost
	seenIDs := make(map[string]bool)

	for i, sub := range subs {
		if i > 0 && pace > 0 {
			timer := time.NewTimer(pace)
			select {
			case <-ctx.Done():
				timer.Stop()
				return persistErr(ctx.Err())
			case <-timer.C:
			}
		}
		posts, fErr := p.RedditClient.FetchSubreddit(ctx, sub, sortMode, timeframe, limit)
		if fErr != nil {
			subErrors = append(subErrors, fErr.Error())
			continue
		}
		for _, post := range posts {
			if seenIDs[post.ID] {
				continue
			}
			seenIDs[post.ID] = true
			collected = append(collected, post)
		}
	}

	if len(collected) == 0 && len(subErrors) > 0 {
		return persistErr(errors.New(strings.Join(subErrors, "; ")))
	}

	upserted := 0
	if p.Repo != nil {
		for _, post := range collected {
			itemID := DeterministicItemID(src.ID, "reddit:"+post.ID)
			subName := strings.TrimSpace(post.Subreddit)
			if subName == "" {
				subName = "reddit"
			}
			itemURL := CanonicalizeURL(post.URL)
			if itemURL == "" || strings.HasPrefix(itemURL, "/") {
				if post.Permalink != "" {
					itemURL = CanonicalizeURL("https://www.reddit.com" + post.Permalink)
				}
			}

			stats := fmt.Sprintf("▲ %d · %d comments", post.Score, post.NumComments)
			bodySnippet := SanitizeSummary(post.Selftext, 340)
			summary := stats
			if bodySnippet != "" {
				summary = stats + " — " + bodySnippet
			}
			summary = SanitizeSummary(summary, 400)

			author := ""
			if post.Author != "" && post.Author != "[deleted]" && post.Author != "[removed]" {
				author = "u/" + post.Author
			}

			pubTime := now
			if post.CreatedUTC > 0 {
				pubTime = time.Unix(int64(post.CreatedUTC), 0).UTC()
			}

			rawTags := append([]string{}, src.Tags...)
			rawTags = append(rawTags, subName)
			if post.LinkFlairText != "" {
				rawTags = append(rawTags, post.LinkFlairText)
			}

			item := model.FeedItem{
				ID:          itemID,
				SourceID:    src.ID,
				SourceName:  "r/" + subName,
				GUID:        "reddit:" + post.ID,
				Title:       SanitizeSummary(post.Title, 240),
				URL:         itemURL,
				Summary:     summary,
				Author:      author,
				Tags:        cleanTags(rawTags),
				PublishedAt: pubTime.Format(time.RFC3339),
				FetchedAt:   nowISO,
			}
			if prev, ok := existingByID[itemID]; ok {
				item.Muted = prev.Muted
				item.Read = prev.Read
			}
			if _, upErr := p.Repo.UpsertFeedItem(ctx, item); upErr != nil {
				return persistErr(upErr)
			}
			upserted++
		}

		keepLimit := max(maxItemsPerSource, len(subs)*limit*3)
		allItems, aErr := p.Repo.ListFeedItems(ctx, src.ID)
		if aErr == nil && len(allItems) > keepLimit {
			for _, stale := range allItems[keepLimit:] {
				if delErr := p.Repo.DeleteFeedItem(ctx, stale.ID); delErr == nil {
					res.Pruned++
				}
			}
		}
	} else {
		upserted = len(collected)
	}

	src.LastFetchedAt = nowISO
	src.LastItemCount = len(collected)
	if len(subErrors) > 0 {
		src.LastError = strings.Join(subErrors, "; ")
		res.Error = src.LastError
	} else {
		src.LastError = ""
	}
	if p.Repo != nil {
		if _, upErr := p.Repo.UpsertFeedSource(ctx, src); upErr != nil {
			return res, upErr
		}
	}
	res.Upserted = upserted
	return res, nil
}
