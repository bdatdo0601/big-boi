package interest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/fleethttp"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/store"
)

// FleetBusEventItem represents one raw Fleet bus event (fleet.event.v1) fetched from /v1/events.
type FleetBusEventItem struct {
	SchemaVersion string         `json:"schema_version,omitempty"`
	ID            int64          `json:"id"`
	Type          string         `json:"type"`
	Kind          string         `json:"kind,omitempty"`
	Source        string         `json:"source"`
	Actor         string         `json:"actor,omitempty"`
	Subject       string         `json:"subject,omitempty"`
	Title         string         `json:"title,omitempty"`
	Summary       string         `json:"summary,omitempty"`
	Tags          []string       `json:"tags,omitempty"`
	Visibility    string         `json:"visibility,omitempty"`
	OccurredAt    string         `json:"occurred_at,omitempty"`
	Payload       map[string]any `json:"payload,omitempty"`
	CreatedAt     string         `json:"created_at"`
}

// FleetEventsFetcher lists recent events from the Fleet Event Bus.
type FleetEventsFetcher interface {
	ListFleetEvents(ctx context.Context, limit int) ([]FleetBusEventItem, error)
}

// HTTPFleetEventsFetcher queries Fleet's /v1/events endpoint using admin token auth.
type HTTPFleetEventsFetcher struct {
	FleetAPIURL string
	AdminToken  string
	TokenFile   string
	HTTPClient  *http.Client
}

// NewHTTPFleetEventsFetcher constructs a FleetEventsFetcher for fleetAPIURL.
func NewHTTPFleetEventsFetcher(fleetAPIURL, adminToken string) *HTTPFleetEventsFetcher {
	tokenFile := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN_FILE"))
	if tokenFile == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			tokenFile = filepath.Join(home, ".fleet", "admin.token")
		}
	}
	return &HTTPFleetEventsFetcher{
		FleetAPIURL: strings.TrimRight(strings.TrimSpace(fleetAPIURL), "/"),
		AdminToken:  strings.TrimSpace(adminToken),
		TokenFile:   tokenFile,
		HTTPClient:  &http.Client{Timeout: 10 * time.Second},
	}
}

// ListFleetEvents retrieves up to limit recent Fleet bus events.
func (f *HTTPFleetEventsFetcher) ListFleetEvents(ctx context.Context, limit int) ([]FleetBusEventItem, error) {
	if f == nil || f.FleetAPIURL == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 100
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.FleetAPIURL+"/v1/events?limit="+strconv.Itoa(limit), nil)
	if err != nil {
		return nil, err
	}
	tok := f.AdminToken
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN"))
	}
	if tok == "" && f.TokenFile != "" {
		if b, rErr := os.ReadFile(f.TokenFile); rErr == nil {
			tok = strings.TrimSpace(string(b))
		}
	}
	if tok != "" {
		req.Header.Set("X-Fleet-Admin-Token", tok)
	}
	fleethttp.AttachLoopbackEdgeHeaders(req, f.TokenFile)
	client := f.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fleet /v1/events HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var wrapped struct {
		Events []FleetBusEventItem `json:"events"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Events != nil {
		return wrapped.Events, nil
	}
	var direct []FleetBusEventItem
	if err := json.Unmarshal(raw, &direct); err == nil {
		return direct, nil
	}
	return nil, nil
}

// BuildOptions controls how BuildMergedStream aggregates items.
type BuildOptions struct {
	ForcePublicOnly bool
	FeedBaseURL     string
	FleetFetcher    FleetEventsFetcher
	Now             time.Time
}

// BuildMergedStream constructs the single merged, deduplicated, chronologically sorted Interest Stream.
func BuildMergedStream(ctx context.Context, repo *store.Repository, opts BuildOptions) (model.MergedFeedStream, error) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowISO := now.UTC().Format(time.RFC3339)

	cfg, err := repo.GetInterestConfig(ctx)
	if err != nil {
		return model.MergedFeedStream{}, err
	}
	publicOnly := opts.ForcePublicOnly || cfg.Visibility == "public"

	sources, err := repo.ListFeedSources(ctx)
	if err != nil {
		return model.MergedFeedStream{}, err
	}
	enabledSources := make(map[string]model.FeedSource, len(sources))
	for _, src := range sources {
		if src.Enabled {
			enabledSources[src.ID] = src
		}
	}

	items := make([]model.MergedFeedItem, 0, cfg.MaxItems*2)

	// 1. External RSS/Atom/JSON feed items from enabled sources.
	feedItems, err := repo.ListFeedItems(ctx, "")
	if err != nil {
		return model.MergedFeedStream{}, err
	}
	for _, fi := range feedItems {
		if fi.Muted {
			continue
		}
		src, ok := enabledSources[fi.SourceID]
		if !ok {
			continue
		}
		srcName := fi.SourceName
		if srcName == "" {
			srcName = src.Name
		}
		items = append(items, model.MergedFeedItem{
			ID:          fi.ID,
			GUID:        firstNonEmpty(fi.GUID, fi.URL, fi.ID),
			Origin:      "rss",
			Kind:        "feed",
			SourceID:    fi.SourceID,
			SourceName:  srcName,
			Title:       fi.Title,
			URL:         CanonicalizeURL(fi.URL),
			Summary:     fi.Summary,
			Author:      fi.Author,
			Tags:        cleanTags(fi.Tags),
			PublishedAt: fi.PublishedAt,
			Read:        fi.Read,
			Muted:       fi.Muted,
		})
	}

	// 2. Stored plugin events.
	seenFleetEventIDs := make(map[int64]bool)
	if cfg.IncludeStoredEvents {
		evts, eErr := repo.ListEvents(ctx, publicOnly)
		if eErr != nil {
			return model.MergedFeedStream{}, eErr
		}
		for _, ev := range evts {
			if ev.FleetEventID > 0 {
				seenFleetEventIDs[ev.FleetEventID] = true
			}
			if ev.RuleAction == "dismissed" || ev.RuleAction == model.EventRuleActionIgnore {
				continue
			}
			srcName := firstNonEmpty(ev.DisplaySource, ev.Source, "plugin")
			if !matchesEventFilters(cfg, ev.RawType, ev.Kind, srcName, ev.Source) {
				continue
			}
			summary := ev.Summary
			if summary == "" && len(ev.Bullets) > 0 {
				summary = strings.Join(ev.Bullets, " · ")
			}
			kind := firstNonEmpty(ev.DisplayLabel, ev.Kind, "event")
			items = append(items, model.MergedFeedItem{
				ID:          "evt-" + ev.ID,
				GUID:        "event:" + ev.ID,
				Origin:      "event",
				Kind:        kind,
				SourceID:    "events",
				SourceName:  srcName,
				Title:       ev.Title,
				URL:         CanonicalizeURL(ev.URL),
				Summary:     SanitizeSummary(summary, 400),
				Author:      ev.Actor,
				Tags:        cleanTags(ev.Tags),
				PublishedAt: normalizeISO(ev.Timestamp, nowISO),
			})
		}
	}

	// 3. Optional raw Fleet Event Bus events (Studio-only / private mode only).
	if !publicOnly && cfg.IncludeFleetBusEvents && opts.FleetFetcher != nil {
		busEvents, bErr := opts.FleetFetcher.ListFleetEvents(ctx, 100)
		if bErr == nil {
			for _, fe := range busEvents {
				if fe.ID > 0 && seenFleetEventIDs[fe.ID] {
					continue
				}
				if publicOnly && strings.EqualFold(strings.TrimSpace(fe.Visibility), "private") {
					continue
				}
				if len(cfg.EventTypes) == 0 && strings.EqualFold(strings.TrimSpace(fe.Type), EventTypeInterestSynced) {
					continue
				}
				if !matchesEventFilters(cfg, fe.Type, fe.Type, fe.Source, fe.Source) {
					continue
				}
				title := strings.TrimSpace(fe.Title)
				if title == "" {
					title = fe.Type
					if fe.Subject != "" {
						title += ": " + fe.Subject
					}
				}
				evURL := extractFleetPayloadURL(fe.Payload)
				items = append(items, model.MergedFeedItem{
					ID:          fmt.Sprintf("fleet-%d", fe.ID),
					GUID:        fmt.Sprintf("fleet-event:%d", fe.ID),
					Origin:      "fleet_event",
					Kind:        fe.Type,
					SourceID:    "fleet-bus",
					SourceName:  firstNonEmpty(fe.Source, "fleet"),
					Title:       title,
					URL:         CanonicalizeURL(evURL),
					Summary:     SanitizeSummary(fe.Summary, 400),
					Author:      fe.Actor,
					PublishedAt: normalizeISO(fe.CreatedAt, nowISO),
				})
			}
		}
	}

	// 4. Optional published posts.
	if cfg.IncludePosts {
		posts, pErr := repo.ListPosts(ctx, true)
		if pErr != nil {
			return model.MergedFeedStream{}, pErr
		}
		baseOrigin := strings.TrimRight(strings.TrimSpace(opts.FeedBaseURL), "/")
		for _, p := range posts {
			pubAt := firstNonEmpty(p.PublishedAt, p.UpdatedAt, nowISO)
			postURL := "/blogs/" + p.Slug
			if baseOrigin != "" {
				postURL = baseOrigin + postURL
			}
			if p.ExternalURL != "" {
				postURL = p.ExternalURL
			}
			items = append(items, model.MergedFeedItem{
				ID:          "post-" + p.ID,
				GUID:        "post:" + p.Slug,
				Origin:      "post",
				Kind:        firstNonEmpty(p.Kind, "article"),
				SourceID:    "posts",
				SourceName:  "Blog",
				Title:       p.Title,
				URL:         CanonicalizeURL(postURL),
				Summary:     SanitizeSummary(firstNonEmpty(p.Summary, p.Body), 400),
				Tags:        cleanTags(p.Tags),
				PublishedAt: normalizeISO(pubAt, nowISO),
			})
		}
	}

	// 5. Optional references.
	if cfg.IncludeReferences {
		visFilter := ""
		if publicOnly {
			visFilter = "public"
		}
		refs, rErr := repo.ListReferences(ctx, visFilter)
		if rErr != nil {
			return model.MergedFeedStream{}, rErr
		}
		for _, r := range refs {
			if publicOnly && r.Visibility != "public" {
				continue
			}
			pubAt := firstNonEmpty(r.CreatedAt, r.UpdatedAt, nowISO)
			items = append(items, model.MergedFeedItem{
				ID:          "ref-" + r.ID,
				GUID:        "reference:" + r.ID,
				Origin:      "reference",
				Kind:        "reference",
				SourceID:    "references",
				SourceName:  "References",
				Title:       r.Title,
				URL:         CanonicalizeURL(r.URL),
				Summary:     SanitizeSummary(firstNonEmpty(r.Description, r.Notes), 400),
				Tags:        cleanTags(r.Tags),
				PublishedAt: normalizeISO(pubAt, nowISO),
				Read:        r.Read,
			})
		}
	}

	// Sort newest-first before deduping so the newest canonical representation wins.
	sort.Slice(items, func(i, j int) bool {
		ti := ParseFeedTime(items[i].PublishedAt, now)
		tj := ParseFeedTime(items[j].PublishedAt, now)
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return items[i].ID < items[j].ID
	})

	deduped := make([]model.MergedFeedItem, 0, min(len(items), cfg.MaxItems))
	seenGUIDs := make(map[string]bool, len(items))
	seenURLs := make(map[string]bool, len(items))
	for _, it := range items {
		if it.GUID != "" {
			if seenGUIDs[it.GUID] {
				continue
			}
			seenGUIDs[it.GUID] = true
		}
		if it.URL != "" {
			if seenURLs[it.URL] {
				continue
			}
			seenURLs[it.URL] = true
		}
		deduped = append(deduped, it)
		if len(deduped) >= cfg.MaxItems {
			break
		}
	}

	return model.MergedFeedStream{
		Config:      cfg,
		GeneratedAt: nowISO,
		Items:       deduped,
	}, nil
}

func matchesEventFilters(cfg model.InterestConfig, rawType, kind, displaySource, rawSource string) bool {
	if len(cfg.EventTypes) > 0 {
		matched := false
		for _, want := range cfg.EventTypes {
			w := strings.ToLower(strings.TrimSpace(want))
			if w == "" {
				continue
			}
			if strings.EqualFold(rawType, w) || strings.EqualFold(kind, w) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(cfg.EventSources) > 0 {
		matched := false
		for _, want := range cfg.EventSources {
			w := strings.ToLower(strings.TrimSpace(want))
			if w == "" {
				continue
			}
			if strings.EqualFold(displaySource, w) || strings.EqualFold(rawSource, w) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func extractFleetPayloadURL(payload map[string]any) string {
	if len(payload) == 0 {
		return ""
	}
	for _, key := range []string{"url", "html_url"} {
		if raw, ok := payload[key]; ok {
			if s, isStr := raw.(string); isStr && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func normalizeISO(raw, fallback string) string {
	if strings.TrimSpace(raw) == "" {
		return fallback
	}
	t := ParseFeedTime(raw, time.Time{})
	if t.IsZero() {
		return fallback
	}
	return t.UTC().Format(time.RFC3339)
}

// LatestStreamTime returns the deterministic newest timestamp across stream config and items.
func LatestStreamTime(stream model.MergedFeedStream, fallback time.Time) time.Time {
	best := fallback
	check := func(raw string) {
		if t := ParseFeedTime(raw, time.Time{}); !t.IsZero() && (best.IsZero() || t.After(best)) {
			best = t.UTC()
		}
	}
	check(stream.Config.UpdatedAt)
	for _, it := range stream.Items {
		check(it.PublishedAt)
	}
	if best.IsZero() {
		return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return best.UTC()
}

type rss2Document struct {
	XMLName xml.Name    `xml:"rss"`
	Version string      `xml:"version,attr"`
	AtomNS  string      `xml:"xmlns:atom,attr"`
	Channel rss2Channel `xml:"channel"`
}

type rss2Channel struct {
	Title         string        `xml:"title"`
	Link          string        `xml:"link"`
	Description   string        `xml:"description"`
	LastBuildDate string        `xml:"lastBuildDate"`
	AtomLink      *rss2AtomLink `xml:"atom:link,omitempty"`
	Items         []rss2Item    `xml:"item"`
}

type rss2AtomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

type rss2Item struct {
	Title       string   `xml:"title"`
	Link        string   `xml:"link,omitempty"`
	GUID        rss2GUID `xml:"guid"`
	PubDate     string   `xml:"pubDate"`
	Author      string   `xml:"author,omitempty"`
	Categories  []string `xml:"category,omitempty"`
	Description string   `xml:"description"`
}

type rss2GUID struct {
	IsPermaLink string `xml:"isPermaLink,attr"`
	Value       string `xml:",chardata"`
}

// RenderRSSXML encodes stream into RSS 2.0 XML bytes, optionally capped by limit > 0.
func RenderRSSXML(stream model.MergedFeedStream, feedSelfURL string, limit int) ([]byte, error) {
	items := applyItemLimit(stream.Items, limit)
	genTime := ParseFeedTime(stream.GeneratedAt, time.Now().UTC())
	rssItems := make([]rss2Item, 0, len(items))
	for _, it := range items {
		t := ParseFeedTime(it.PublishedAt, genTime)
		cats := make([]string, 0, 1+len(it.Tags))
		if it.SourceName != "" {
			cats = append(cats, it.SourceName)
		}
		cats = append(cats, it.Tags...)
		cats = cleanTags(cats)

		guidVal := it.GUID
		if guidVal == "" {
			sum := sha256.Sum256([]byte(it.ID + it.Title))
			guidVal = hex.EncodeToString(sum[:12])
		}
		desc := it.Summary
		if desc == "" {
			desc = it.Title
		}
		rssItems = append(rssItems, rss2Item{
			Title: it.Title,
			Link:  it.URL,
			GUID: rss2GUID{
				IsPermaLink: "false",
				Value:       guidVal,
			},
			PubDate:     t.UTC().Format(time.RFC1123Z),
			Author:      it.Author,
			Categories:  cats,
			Description: desc,
		})
	}

	title := stream.Config.Title
	if title == "" {
		title = "Interest Stream"
	}
	desc := stream.Config.Description
	if desc == "" {
		desc = "Merged RSS feeds and curated plugin activity stream."
	}
	ch := rss2Channel{
		Title:         title,
		Link:          interestHomePageURL(feedSelfURL),
		Description:   desc,
		LastBuildDate: genTime.UTC().Format(time.RFC1123Z),
		Items:         rssItems,
	}
	if strings.TrimSpace(feedSelfURL) != "" {
		ch.AtomLink = &rss2AtomLink{
			Href: strings.TrimSpace(feedSelfURL),
			Rel:  "self",
			Type: "application/rss+xml",
		}
	}

	doc := rss2Document{
		Version: "2.0",
		AtomNS:  "http://www.w3.org/2005/Atom",
		Channel: ch,
	}
	raw, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), raw...), nil
}

// JSONFeedDocument represents JSON Feed 1.1 with compact TRMNL-friendly fields.
type JSONFeedDocument struct {
	Version     string         `json:"version"`
	Title       string         `json:"title"`
	Description string         `json:"description,omitempty"`
	HomePageURL string         `json:"home_page_url,omitempty"`
	FeedURL     string         `json:"feed_url,omitempty"`
	GeneratedAt string         `json:"generated_at"`
	Count       int            `json:"count"`
	Items       []JSONFeedItem `json:"items"`
}

// JSONFeedAuthor represents a JSON Feed 1.1 author entry.
type JSONFeedAuthor struct {
	Name string `json:"name"`
}

// JSONFeedItem represents a single entry in a JSON Feed 1.1 payload.
type JSONFeedItem struct {
	ID            string           `json:"id"`
	URL           string           `json:"url,omitempty"`
	Title         string           `json:"title"`
	ContentText   string           `json:"content_text,omitempty"`
	Summary       string           `json:"summary,omitempty"`
	DatePublished string           `json:"date_published"`
	Authors       []JSONFeedAuthor `json:"authors,omitempty"`
	Tags          []string         `json:"tags,omitempty"`
	Source        string           `json:"source"`
	Kind          string           `json:"kind"`
}

// RenderJSONFeed encodes stream into JSON Feed 1.1 bytes, optionally capped by limit > 0.
func RenderJSONFeed(stream model.MergedFeedStream, feedSelfURL string, limit int) ([]byte, error) {
	items := applyItemLimit(stream.Items, limit)
	outItems := make([]JSONFeedItem, 0, len(items))
	for _, it := range items {
		var authors []JSONFeedAuthor
		if strings.TrimSpace(it.Author) != "" {
			authors = []JSONFeedAuthor{{Name: strings.TrimSpace(it.Author)}}
		}
		summary := it.Summary
		if summary == "" {
			summary = it.Title
		}
		outItems = append(outItems, JSONFeedItem{
			ID:            firstNonEmpty(it.GUID, it.ID),
			URL:           it.URL,
			Title:         it.Title,
			ContentText:   summary,
			Summary:       summary,
			DatePublished: it.PublishedAt,
			Authors:       authors,
			Tags:          it.Tags,
			Source:        it.SourceName,
			Kind:          it.Kind,
		})
	}
	title := stream.Config.Title
	if title == "" {
		title = "Interest Stream"
	}
	doc := JSONFeedDocument{
		Version:     "https://jsonfeed.org/version/1.1",
		Title:       title,
		Description: stream.Config.Description,
		HomePageURL: interestHomePageURL(feedSelfURL),
		FeedURL:     strings.TrimSpace(feedSelfURL),
		GeneratedAt: stream.GeneratedAt,
		Count:       len(outItems),
		Items:       outItems,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func interestHomePageURL(feedSelfURL string) string {
	trimmed := strings.TrimSpace(feedSelfURL)
	if trimmed == "" {
		return "/interest/"
	}
	if idx := strings.LastIndex(trimmed, "/"); idx > len("https://") {
		return trimmed[:idx+1]
	}
	return trimmed
}

func applyItemLimit(items []model.MergedFeedItem, limit int) []model.MergedFeedItem {
	if limit <= 0 || limit >= len(items) {
		return items
	}
	return items[:limit]
}
