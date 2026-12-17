package interest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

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
	FeedBaseURL  string
	FleetFetcher FleetEventsFetcher
	Now          time.Time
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
		evts, eErr := repo.ListEvents(ctx, false)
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

	// 3. Optional raw Fleet Event Bus events (Studio-only).
	if cfg.IncludeFleetBusEvents && opts.FleetFetcher != nil {
		busEvents, bErr := opts.FleetFetcher.ListFleetEvents(ctx, 100)
		if bErr == nil {
			for _, fe := range busEvents {
				if fe.ID > 0 && seenFleetEventIDs[fe.ID] {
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
		refs, rErr := repo.ListReferences(ctx, "")
		if rErr != nil {
			return model.MergedFeedStream{}, rErr
		}
		for _, r := range refs {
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
