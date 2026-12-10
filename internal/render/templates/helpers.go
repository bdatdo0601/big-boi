// Package templates holds templ HTML templates for the Big Boi public site.
package templates

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
)

// PageMeta configures the HTML shell and Swup/EmbedContext metadata.
type PageMeta struct {
	Title       string
	Description string
	CurrentPath string
	Wide        bool
	EmbedJSON   string
}

// SiteConfig carries optional public site configuration (AppSync + Giscus + Fleet).
type SiteConfig struct {
	AppSyncRealtimeDNS string
	AppSyncHTTPDNS     string
	AppSyncAPIKey      string
	GiscusRepo         string
	GiscusRepoID       string
	GiscusCategory     string
	GiscusCategoryID   string
	PingURL            string
	StudioURL          string
	FleetURL           string
}

// NavItem represents a header/drawer navigation entry.
type NavItem struct {
	Label string
	Path  string
}

// PrimaryNav lists top bar navigation items.
var PrimaryNav = []NavItem{
	{Label: "Home", Path: "/"},
	{Label: "Reference", Path: "/reference"},
	{Label: "Blogs & Thoughts", Path: "/blogs"},
	{Label: "Hall of Media", Path: "/hall-of-media"},
	{Label: "Resume", Path: "/resume"},
	{Label: "FAQ", Path: "/faq"},
}

// NerdNav lists secondary navigation items inside the drawer.
var NerdNav = []NavItem{
	{Label: "Documentations", Path: "/docs"},
	{Label: "Change Logs", Path: "/changelogs"},
	{Label: "Events", Path: "/events"},
	{Label: "Portfolio", Path: "/portfolio"},
}

// RenderedPost pairs a published post with pre-rendered HTML and metadata.
type RenderedPost struct {
	Post               model.Post
	HTML               string
	WordCount          int
	ReadingTimeMinutes int
	FormattedDate      string
	ThumbnailURL       string
	MediaURLs          []string
	IGShortcode        string
	CanonicalURL       string
}

func isVideoMediaURL(rawURL string) bool {
	lower := strings.ToLower(strings.TrimSpace(rawURL))
	if idx := strings.IndexByte(lower, '?'); idx >= 0 {
		lower = lower[:idx]
	}
	return strings.HasSuffix(lower, ".mp4") || strings.HasSuffix(lower, ".webm") || strings.HasSuffix(lower, ".mov")
}

// RenderedDoc pairs a doc with its pre-rendered HTML.
type RenderedDoc struct {
	Doc  model.Doc
	HTML string
}

// RenderedMediaReview pairs a MediaReview with its resolved poster URL and rendered Markdown review body.
type RenderedMediaReview struct {
	Review    model.MediaReview
	PosterURL string
	HTML      string
}

// CountMediaStatus returns the count of media items matching status.
func CountMediaStatus(items []RenderedMediaReview, status string) int {
	n := 0
	for _, item := range items {
		if item.Review.Status == status {
			n++
		}
	}
	return n
}

// UniqueMediaTypes returns sorted distinct media types across items.
func UniqueMediaTypes(items []RenderedMediaReview) []string {
	seen := make(map[string]bool)
	var out []string
	for _, item := range items {
		t := strings.TrimSpace(item.Review.MediaType)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}

// UniqueMediaGenres returns sorted distinct genres across items.
func UniqueMediaGenres(items []RenderedMediaReview) []string {
	seen := make(map[string]bool)
	var out []string
	for _, item := range items {
		for _, g := range item.Review.Genres {
			c := strings.TrimSpace(g)
			if c != "" && !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	sort.Strings(out)
	return out
}

// MediaStatusLabel returns a human-friendly status badge label.
func MediaStatusLabel(status string) string {
	switch status {
	case "consumed":
		return "Completed"
	case "started":
		return "In Progress"
	default:
		return "Watchlist"
	}
}

// FaqGroup groups FAQ entries by category.
type FaqGroup struct {
	Category string
	Items    []model.FaqEntry
}

// GraphNodePos stores SVG coordinates for one doc node.
type GraphNodePos struct {
	ID    string
	Slug  string
	Title string
	X     string
	Y     string
}

// GraphEdgePos stores SVG line coordinates for one doc graph edge.
type GraphEdgePos struct {
	Source string
	Target string
	X1     string
	Y1     string
	X2     string
	Y2     string
}

var (
	mdImgRe  = regexp.MustCompile(`!\[[^\]]*\]\(([^)\s]+)\)`)
	igCodeRe = regexp.MustCompile(`/(?:p|reel)/([A-Za-z0-9_-]+)`)
)

// FormatReadableDate formats ISO timestamps as "2-Jan-2006".
func FormatReadableDate(iso string) string {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		if len(iso) >= 10 {
			return iso[:10]
		}
		return iso
	}
	return t.UTC().Format("2-Jan-2006")
}

// FormatEventDate formats ISO timestamps into human-friendly dates for public streams.
func FormatEventDate(iso string) string {
	trimmed := strings.TrimSpace(iso)
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, trimmed); err == nil {
			return t.UTC().Format("Jan 2, 2006 · 15:04 UTC")
		}
	}
	if len(trimmed) >= 10 {
		return trimmed[:10]
	}
	return trimmed
}

// EventTypeLabel maps an internal event type into a friendly public pill label.
func EventTypeLabel(evtType string) string {
	return model.EventTypeDisplayLabel(evtType)
}

// ExtractThumbnailURL finds the first markdown image URL in body.
func ExtractThumbnailURL(body string) string {
	m := mdImgRe.FindStringSubmatch(body)
	if len(m) > 1 {
		return m[1]
	}
	return ""
}

// ExtractInstagramShortcode returns the post/reel code for Instagram embeds.
func ExtractInstagramShortcode(rawURL string) string {
	m := igCodeRe.FindStringSubmatch(rawURL)
	if len(m) > 1 {
		return m[1]
	}
	return ""
}

// ResolveArtifactURL resolves an asset://key to its published /assets/... or external URL.
func ResolveArtifactURL(pub model.PublicPortfolio, assetKey string) string {
	if assetKey == "" {
		return ""
	}
	for _, art := range pub.Artifacts {
		if art.AssetKey == assetKey {
			if art.URL != "" {
				return art.URL
			}
			return "/assets/" + art.ID
		}
	}
	return ""
}

// BuildEmbedJSON creates JSON metadata for <meta name="bigboi-embed-context">.
func BuildEmbedJSON(view, title, relURL, entityID, summary string) string {
	m := map[string]string{
		"plugin": "big-boi",
		"view":   view,
		"title":  title,
		"url":    "https://datbdo.com" + relURL,
	}
	if entityID != "" {
		m["entity_id"] = entityID
	}
	if summary != "" {
		m["summary"] = summary
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// ComputeGraphLayout arranges doc nodes on a circle for the SVG graph.
func ComputeGraphLayout(graph model.DocGraph) ([]GraphNodePos, []GraphEdgePos) {
	count := max(len(graph.Nodes), 1)
	const cx, cy, r = 200.0, 160.0, 120.0
	posByID := make(map[string]GraphNodePos, len(graph.Nodes))
	nodes := make([]GraphNodePos, 0, len(graph.Nodes))
	for i, n := range graph.Nodes {
		x, y := cx, cy
		if len(graph.Nodes) > 1 {
			angle := (2*math.Pi*float64(i))/float64(count) - math.Pi/2
			x = cx + r*math.Cos(angle)
			y = cy + r*math.Sin(angle)
		}
		shortTitle := n.Title
		if len(shortTitle) > 22 {
			shortTitle = shortTitle[:22]
		}
		gp := GraphNodePos{
			ID:    n.ID,
			Slug:  n.Slug,
			Title: shortTitle,
			X:     fmt.Sprintf("%.1f", x),
			Y:     fmt.Sprintf("%.1f", y),
		}
		posByID[n.ID] = gp
		nodes = append(nodes, gp)
	}
	edges := make([]GraphEdgePos, 0, len(graph.Edges))
	for _, e := range graph.Edges {
		from, okFrom := posByID[e.Source]
		to, okTo := posByID[e.Target]
		if !okFrom || !okTo {
			continue
		}
		edges = append(edges, GraphEdgePos{
			Source: e.Source,
			Target: e.Target,
			X1:     from.X,
			Y1:     from.Y,
			X2:     to.X,
			Y2:     to.Y,
		})
	}
	return nodes, edges
}

// GroupFaqs groups FAQ items by category preserving discovery order.
func GroupFaqs(faqs []model.FaqEntry) []FaqGroup {
	groups := make(map[string][]model.FaqEntry)
	var order []string
	for _, item := range faqs {
		cat := strings.TrimSpace(item.Category)
		if cat == "" {
			cat = "General"
		}
		if _, exists := groups[cat]; !exists {
			order = append(order, cat)
		}
		groups[cat] = append(groups[cat], item)
	}
	out := make([]FaqGroup, 0, len(order))
	for _, cat := range order {
		out = append(out, FaqGroup{Category: cat, Items: groups[cat]})
	}
	return out
}

// UniqueRefTags extracts sorted unique tags from public references.
func UniqueRefTags(refs []model.PublicReference) []string {
	seen := make(map[string]bool)
	var out []string
	for _, r := range refs {
		for _, t := range r.Tags {
			if t != "" && !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	sort.Strings(out)
	return out
}

// UniqueEventTypes extracts sorted unique event types.
func UniqueEventTypes(evts []model.PublicEvent) []string {
	seen := make(map[string]bool)
	var out []string
	for _, e := range evts {
		if e.Type != "" && !seen[e.Type] {
			seen[e.Type] = true
			out = append(out, e.Type)
		}
	}
	sort.Strings(out)
	return out
}

// MarshalJSONString marshals v to JSON string for inline data hydration.
func MarshalJSONString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// QueryEncode escapes a string for share URLs.
func QueryEncode(s string) string {
	return url.QueryEscape(s)
}

// GitHubUsername extracts the GitHub handle from portfolio profiles.
func GitHubUsername(pub model.PublicPortfolio) string {
	for _, p := range pub.Basic.Profiles {
		if p.Network == "GitHub" {
			return p.Username
		}
	}
	return ""
}

// CleanWebsite strips scheme and trailing slash from a URL.
func CleanWebsite(raw string) string {
	s := strings.TrimPrefix(raw, "https://")
	s = strings.TrimPrefix(s, "http://")
	return strings.TrimRight(s, "/")
}

// FormatSourceLabel turns a post source into a readable label.
func FormatSourceLabel(source string) string {
	switch source {
	case "instagram":
		return "Instagram"
	case "x":
		return "Twitter"
	case "notion":
		return "Notion"
	case "bluesky":
		return "Bluesky"
	case "linkedin":
		return "LinkedIn"
	case "github":
		return "GitHub"
	case "obsidian":
		return "Obsidian"
	default:
		return "Blog"
	}
}
