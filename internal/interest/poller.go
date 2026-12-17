package interest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

const (
	maxFeedBodyBytes    = 4 << 20 // 4 MiB
	maxItemsPerSource   = 200
	defaultPollTimeout  = 15 * time.Second
	pollConcurrency     = 4
	feedUserAgentHeader = "BigBoi-InterestStream/2.0"

	// EventTypeInterestSynced is emitted as a batched summary when RSS/Atom/JSON feeds deliver new or updated items.
	EventTypeInterestSynced = "bigboi.interest.synced"

	maxSyncSummaryBullets = 8
	maxSyncPayloadItems   = 20
	maxSyncSourceTitles   = 10
)

// SyncedEvent describes a batched, human-readable RSS sync event ready for the Fleet event bus.
type SyncedEvent struct {
	Type      string
	Source    string
	Subject   string
	Severity  string
	Title     string
	Summary   string
	DedupeKey string
	Payload   map[string]any
}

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

// Poller fetches external RSS/Atom/JSON feeds with conditional HTTP GET headers.
type Poller struct {
	Repo              *store.Repository
	HTTPClient        *http.Client
	HostPace          time.Duration
	AllowPrivateHosts bool
	Now               func() time.Time
	OnSynced          func(ctx context.Context, evt SyncedEvent) error

	lastFetchedMu sync.RWMutex
	lastFetched   map[string]string
}

// PollSourceResult captures the outcome of polling one feed source.
type PollSourceResult struct {
	SourceID    string `json:"sourceId"`
	Name        string `json:"name"`
	NotModified bool   `json:"notModified"`
	Upserted    int    `json:"upserted"`
	Added       int    `json:"added,omitempty"`
	Updated     int    `json:"updated,omitempty"`
	Unchanged   int    `json:"unchanged,omitempty"`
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

func (p *Poller) recordLastFetched(sourceID, ts string) {
	if p == nil || strings.TrimSpace(sourceID) == "" || strings.TrimSpace(ts) == "" {
		return
	}
	p.lastFetchedMu.Lock()
	defer p.lastFetchedMu.Unlock()
	if p.lastFetched == nil {
		p.lastFetched = make(map[string]string)
	}
	p.lastFetched[sourceID] = ts
}

// LastFetchedAt returns the most recent in-memory fetch timestamp recorded for sourceID.
func (p *Poller) LastFetchedAt(sourceID string) string {
	if p == nil || strings.TrimSpace(sourceID) == "" {
		return ""
	}
	p.lastFetchedMu.RLock()
	defer p.lastFetchedMu.RUnlock()
	return p.lastFetched[sourceID]
}

// OverlayLastFetched returns a shallow copy of sources with any newer in-memory lastFetchedAt applied.
func (p *Poller) OverlayLastFetched(sources []model.FeedSource) []model.FeedSource {
	if len(sources) == 0 {
		return sources
	}
	out := slices.Clone(sources)
	if p == nil {
		return out
	}
	p.lastFetchedMu.RLock()
	defer p.lastFetchedMu.RUnlock()
	if len(p.lastFetched) == 0 {
		return out
	}
	for i := range out {
		if ts := p.lastFetched[out[i].ID]; ts != "" && isNewerTimestamp(ts, out[i].LastFetchedAt) {
			out[i].LastFetchedAt = ts
		}
	}
	return out
}

func isNewerTimestamp(candidate, existing string) bool {
	if existing == "" {
		return true
	}
	ct, cErr := time.Parse(time.RFC3339Nano, candidate)
	et, eErr := time.Parse(time.RFC3339Nano, existing)
	if cErr == nil && eErr == nil {
		return ct.After(et)
	}
	return candidate > existing
}

type syncedFeedItem struct {
	Item   model.FeedItem
	Action string // "added" | "updated"
}

type sourceSyncBatch struct {
	Source model.FeedSource
	Result PollSourceResult
	Items  []syncedFeedItem
}

// PollSource fetches and persists items for one FeedSource using conditional HTTP GET headers.
func (p *Poller) PollSource(ctx context.Context, src model.FeedSource) (PollSourceResult, error) {
	res, changes, err := p.pollSource(ctx, src)
	if err == nil && len(changes) > 0 && p.OnSynced != nil {
		p.emitSyncBatch(ctx, []sourceSyncBatch{{
			Source: src,
			Result: res,
			Items:  changes,
		}}, 1)
	}
	return res, err
}

func (p *Poller) pollSource(ctx context.Context, src model.FeedSource) (PollSourceResult, []syncedFeedItem, error) {
	orig := src
	res := PollSourceResult{
		SourceID: src.ID,
		Name:     src.Name,
	}
	now := p.now()
	nowISO := now.Format(time.RFC3339)

	persistErr := func(err error) (PollSourceResult, []syncedFeedItem, error) {
		msg := err.Error()
		res.Error = msg
		p.recordLastFetched(src.ID, nowISO)
		if p.Repo != nil && orig.LastError != msg {
			src.LastFetchedAt = nowISO
			src.LastError = msg
			_, _ = p.Repo.UpsertFeedSource(ctx, src)
		}
		return res, nil, err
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
		p.recordLastFetched(src.ID, nowISO)
		if p.Repo != nil && orig.LastError != "" {
			src.LastFetchedAt = nowISO
			src.LastError = ""
			if _, upErr := p.Repo.UpsertFeedSource(ctx, src); upErr != nil {
				return res, nil, upErr
			}
		}
		return res, nil, nil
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
		p.recordLastFetched(src.ID, nowISO)
		res.Added = len(parsed.Items)
		res.Upserted = len(parsed.Items)
		return res, nil, nil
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
	var changes []syncedFeedItem
	added, updated, unchanged := 0, 0, 0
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
		action := "added"
		if prev, ok := existingByID[itemID]; ok {
			item.Muted = prev.Muted
			item.Read = prev.Read
			if (!entry.HasPublishedAt && prev.PublishedAt != "") || item.PublishedAt == "" {
				item.PublishedAt = prev.PublishedAt
			}
			if feedItemContentEqual(prev, item) {
				unchanged++
				continue
			}
			action = "updated"
		}
		saved, err := p.Repo.UpsertFeedItem(ctx, item)
		if err != nil {
			return persistErr(err)
		}
		if action == "added" {
			added++
		} else {
			updated++
		}
		changes = append(changes, syncedFeedItem{
			Item:   saved,
			Action: action,
		})
	}

	if added > 0 || len(existingItems) > maxItemsPerSource {
		allItems, err := p.Repo.ListFeedItems(ctx, src.ID)
		if err == nil && len(allItems) > maxItemsPerSource {
			for _, stale := range allItems[maxItemsPerSource:] {
				if delErr := p.Repo.DeleteFeedItem(ctx, stale.ID); delErr == nil {
					res.Pruned++
				}
			}
		}
	}

	p.recordLastFetched(src.ID, nowISO)
	if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" {
		src.ETag = etag
	}
	if lastMod := strings.TrimSpace(resp.Header.Get("Last-Modified")); lastMod != "" {
		src.LastModified = lastMod
	}
	src.LastItemCount = len(parsed.Items)
	src.LastError = ""
	if src.ETag != orig.ETag || src.LastModified != orig.LastModified || src.LastItemCount != orig.LastItemCount || orig.LastError != "" {
		src.LastFetchedAt = nowISO
		if _, err := p.Repo.UpsertFeedSource(ctx, src); err != nil {
			return res, changes, err
		}
	}

	res.Added = added
	res.Updated = updated
	res.Unchanged = unchanged
	res.Upserted = added + updated
	return res, changes, nil
}

// PollAll polls enabled FeedSources, serializing same-host RSS requests.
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

	batches := make([]sourceSyncBatch, len(enabled))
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
				r, changes, err := p.pollSource(ctx, entry.src)
				out.Results[entry.idx] = r
				if err == nil && len(changes) > 0 {
					batches[entry.idx] = sourceSyncBatch{
						Source: entry.src,
						Result: r,
						Items:  changes,
					}
				}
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
	if p.OnSynced != nil {
		p.emitSyncBatch(ctx, batches, len(enabled))
	}
	return out, nil
}

var volatileFeedSummaryStatsRe = regexp.MustCompile(`(?i)\s+Points:\s*\d+\s+#\s*Comments:\s*\d+\s*$`)

func normalizeFeedSummaryForComparison(summary string) string {
	return strings.TrimSpace(volatileFeedSummaryStatsRe.ReplaceAllString(strings.TrimSpace(summary), ""))
}

func feedItemContentEqual(prev, next model.FeedItem) bool {
	return prev.SourceID == next.SourceID &&
		prev.SourceName == next.SourceName &&
		prev.GUID == next.GUID &&
		prev.Title == next.Title &&
		prev.URL == next.URL &&
		normalizeFeedSummaryForComparison(prev.Summary) == normalizeFeedSummaryForComparison(next.Summary) &&
		prev.Author == next.Author &&
		prev.PublishedAt == next.PublishedAt &&
		slices.Equal(prev.Tags, next.Tags)
}

func (p *Poller) emitSyncBatch(ctx context.Context, batches []sourceSyncBatch, sourcesPolled int) {
	if p == nil || p.OnSynced == nil {
		return
	}
	evt, ok := buildSyncBatchEvent(batches, sourcesPolled)
	if !ok {
		return
	}
	_ = p.OnSynced(ctx, evt)
}

func buildSyncBatchEvent(batches []sourceSyncBatch, sourcesPolled int) (SyncedEvent, bool) {
	active := make([]sourceSyncBatch, 0, len(batches))
	totalNew := 0
	totalUpdated := 0
	totalPruned := 0
	for _, b := range batches {
		if len(b.Items) == 0 {
			continue
		}
		sortedItems := slices.Clone(b.Items)
		sortSyncedItems(sortedItems)
		b.Items = sortedItems
		active = append(active, b)
		totalNew += b.Result.Added
		totalUpdated += b.Result.Updated
		totalPruned += b.Result.Pruned
	}
	if len(active) == 0 || totalNew+totalUpdated == 0 {
		return SyncedEvent{}, false
	}

	sort.Slice(active, func(i, j int) bool {
		if len(active[i].Items) != len(active[j].Items) {
			return len(active[i].Items) > len(active[j].Items)
		}
		ni := strings.ToLower(active[i].Source.Name)
		nj := strings.ToLower(active[j].Source.Name)
		if ni != nj {
			return ni < nj
		}
		return active[i].Source.ID < active[j].Source.ID
	})

	var allItems []syncedFeedItem
	for _, b := range active {
		allItems = append(allItems, b.Items...)
	}
	sortSyncedItems(allItems)

	subject := "interest:rss"
	if len(active) == 1 {
		subject = "interest:source:" + active[0].Source.ID
	}

	title := formatSyncBatchTitle(active, allItems, totalNew, totalUpdated)
	summary := formatSyncBatchSummary(len(active) > 1, allItems)
	dedupeKey := computeSyncBatchDedupeKey(allItems)

	sourcesPayload := make([]map[string]any, 0, len(active))
	for _, b := range active {
		titles := make([]string, 0, min(len(b.Items), maxSyncSourceTitles))
		for i, entry := range b.Items {
			if i >= maxSyncSourceTitles {
				break
			}
			titles = append(titles, entry.Item.Title)
		}
		sourcesPayload = append(sourcesPayload, map[string]any{
			"id":           b.Source.ID,
			"name":         b.Source.Name,
			"url":          b.Source.URL,
			"tags":         b.Source.Tags,
			"newCount":     b.Result.Added,
			"updatedCount": b.Result.Updated,
			"prunedCount":  b.Result.Pruned,
			"itemTitles":   titles,
		})
	}

	itemsPayload := make([]map[string]any, 0, min(len(allItems), maxSyncPayloadItems))
	for i, entry := range allItems {
		if i >= maxSyncPayloadItems {
			break
		}
		it := entry.Item
		itemsPayload = append(itemsPayload, map[string]any{
			"id":          it.ID,
			"sourceId":    it.SourceID,
			"sourceName":  it.SourceName,
			"title":       it.Title,
			"url":         it.URL,
			"author":      it.Author,
			"summary":     it.Summary,
			"tags":        it.Tags,
			"publishedAt": it.PublishedAt,
			"action":      entry.Action,
		})
	}

	return SyncedEvent{
		Type:      EventTypeInterestSynced,
		Source:    "plugin:big-boi",
		Subject:   subject,
		Severity:  "info",
		Title:     title,
		Summary:   summary,
		DedupeKey: dedupeKey,
		Payload: map[string]any{
			"newCount":           totalNew,
			"updatedCount":       totalUpdated,
			"prunedCount":        totalPruned,
			"sourcesPolled":      sourcesPolled,
			"sourcesWithUpdates": len(active),
			"sources":            sourcesPayload,
			"items":              itemsPayload,
		},
	}, true
}

func sortSyncedItems(items []syncedFeedItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Action != items[j].Action {
			return items[i].Action == "added"
		}
		if items[i].Item.PublishedAt != items[j].Item.PublishedAt {
			return items[i].Item.PublishedAt > items[j].Item.PublishedAt
		}
		return items[i].Item.ID < items[j].Item.ID
	})
}

func formatSyncBatchTitle(active []sourceSyncBatch, allItems []syncedFeedItem, totalNew, totalUpdated int) string {
	if len(active) == 1 {
		srcName := firstNonEmpty(strings.TrimSpace(active[0].Source.Name), active[0].Source.ID)
		if len(allItems) == 1 {
			only := allItems[0]
			itemTitle := truncateSyncText(firstNonEmpty(only.Item.Title, only.Item.URL, only.Item.ID), 120)
			if only.Action == "updated" {
				return fmt.Sprintf("RSS [%s] (updated): %s", srcName, itemTitle)
			}
			return fmt.Sprintf("RSS [%s]: %s", srcName, itemTitle)
		}
		return fmt.Sprintf("RSS [%s]: %s", srcName, formatSyncCounts(totalNew, totalUpdated))
	}

	const maxNames = 3
	names := make([]string, 0, min(len(active), maxNames))
	for i, b := range active {
		if i >= maxNames {
			break
		}
		names = append(names, firstNonEmpty(strings.TrimSpace(b.Source.Name), b.Source.ID))
	}
	feedList := strings.Join(names, ", ")
	if len(active) > maxNames {
		feedList = fmt.Sprintf("%s, +%d more", feedList, len(active)-maxNames)
	}
	return fmt.Sprintf("RSS: %s across %d feeds (%s)", formatSyncCounts(totalNew, totalUpdated), len(active), feedList)
}

func formatSyncCounts(newCount, updatedCount int) string {
	switch {
	case newCount > 0 && updatedCount > 0:
		return fmt.Sprintf("%d new, %d updated items", newCount, updatedCount)
	case newCount == 1:
		return "1 new item"
	case newCount > 1:
		return fmt.Sprintf("%d new items", newCount)
	case updatedCount == 1:
		return "1 updated item"
	default:
		return fmt.Sprintf("%d updated items", updatedCount)
	}
}

func formatSyncBatchSummary(multiSource bool, allItems []syncedFeedItem) string {
	if len(allItems) == 1 && !multiSource {
		only := allItems[0].Item
		var parts []string
		if s := truncateSyncText(only.Summary, 280); s != "" {
			parts = append(parts, s)
		}
		if u := strings.TrimSpace(only.URL); u != "" {
			parts = append(parts, u)
		}
		return strings.Join(parts, "\n")
	}

	limit := min(len(allItems), maxSyncSummaryBullets)
	lines := make([]string, 0, limit+1)
	for i := 0; i < limit; i++ {
		entry := allItems[i]
		it := entry.Item
		title := truncateSyncText(firstNonEmpty(it.Title, it.URL, it.ID), 120)
		var line string
		if multiSource {
			srcName := firstNonEmpty(strings.TrimSpace(it.SourceName), it.SourceID)
			line = fmt.Sprintf("- [%s] %s", srcName, title)
		} else {
			line = fmt.Sprintf("- %s", title)
		}
		if entry.Action == "updated" {
			line += " [updated]"
		}
		if u := strings.TrimSpace(it.URL); u != "" {
			line += fmt.Sprintf(" (%s)", u)
		}
		lines = append(lines, line)
	}
	if len(allItems) > limit {
		lines = append(lines, fmt.Sprintf("- ... and %d more", len(allItems)-limit))
	}
	return strings.Join(lines, "\n")
}

func computeSyncBatchDedupeKey(allItems []syncedFeedItem) string {
	lines := make([]string, 0, len(allItems))
	for _, entry := range allItems {
		it := entry.Item
		lines = append(lines, fmt.Sprintf("%s|%s|%s|%s|%s|%s", it.SourceID, it.ID, entry.Action, it.Title, it.URL, it.PublishedAt))
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return EventTypeInterestSynced + ":" + hex.EncodeToString(sum[:])[:24]
}

func truncateSyncText(raw string, maxRunes int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || maxRunes <= 0 {
		return trimmed
	}
	if utf8.RuneCountInString(trimmed) <= maxRunes {
		return trimmed
	}
	runes := []rune(trimmed)
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return strings.TrimSpace(string(runes[:maxRunes-3])) + "..."
}

func sourceHostGroupKey(src model.FeedSource) string {
	if u, err := url.Parse(strings.TrimSpace(src.URL)); err == nil && u.Hostname() != "" {
		return "host:" + strings.ToLower(u.Hostname())
	}
	return "source:" + src.ID
}

func formatRateLimitHint(h http.Header) string {
	if ra := strings.TrimSpace(h.Get("Retry-After")); ra != "" {
		return fmt.Sprintf(" (retry after %ss)", ra)
	}
	if reset := strings.TrimSpace(h.Get("X-Ratelimit-Reset")); reset != "" {
		return fmt.Sprintf(" (reset in %ss)", reset)
	}
	return ""
}
