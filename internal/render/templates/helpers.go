// Package templates holds templ HTML templates for the Big Boi public site.
package templates

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

// SiteConfig carries optional public site configuration (AppSync + Giscus + Fleet + site identity).
type SiteConfig struct {
	OwnerName          string
	SiteTitle          string
	SiteDescription    string
	PublicOrigin       string
	SubdomainRouting   bool
	ChangelogRepo      string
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
	SiteCSSPath        string
	AppJSPath          string
	BuildVersion       string
	InterestPublic     bool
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

// DocLinkRef describes an outgoing link or incoming backlink between documentation notes.
type DocLinkRef struct {
	ID       string `json:"id"`
	Slug     string `json:"slug"`
	Title    string `json:"title"`
	Category string `json:"category"`
	Excerpt  string `json:"excerpt,omitempty"`
}

// DocTreeNode represents a folder or document leaf in the documentation navigation tree.
type DocTreeNode struct {
	Name     string        `json:"name"`
	Path     string        `json:"path"`
	IsDir    bool          `json:"isDir"`
	Slug     string        `json:"slug,omitempty"`
	ID       string        `json:"id,omitempty"`
	Title    string        `json:"title,omitempty"`
	Format   string        `json:"format,omitempty"`
	Children []DocTreeNode `json:"children,omitempty"`
}

// RenderedDoc pairs a doc with its pre-rendered HTML, backlinks, outgoing links, and reading time.
type RenderedDoc struct {
	Doc                model.Doc
	HTML               string
	OutgoingLinks      []DocLinkRef
	Backlinks          []DocLinkRef
	ReadingTimeMinutes int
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

// MediaGradeInfo holds normalized visual tier metadata for a media rating.
type MediaGradeInfo struct {
	Tier     string
	Label    string
	Range    string
	Score100 int
	Display  string
	CSSClass string
	BarWidth string
}

// MediaThoughtBubbleMaxRunes is the rune threshold above which a media review shows a pop-up prompt.
const MediaThoughtBubbleMaxRunes = 160

// MediaThoughtInfo summarizes a media entry's thoughts for hover bubbles and long-thought modals.
type MediaThoughtInfo struct {
	HasThoughts bool
	IsLong      bool
	PlainText   string
	Excerpt     string
}

var (
	mdCodeFenceRe  = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~")
	mdLinkRe       = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	mdWikiPipeRe   = regexp.MustCompile(`\[\[([^|\]]+)\|([^\]]+)\]\]`)
	mdWikiPlainRe  = regexp.MustCompile(`\[\[([^\]]+)\]\]`)
	mdLinePrefixRe = regexp.MustCompile(`(?m)^[ \t]*(?:#{1,6}[ \t]+|>[ \t]*|[-*+][ \t]+|\d+\.[ \t]+)`)
	mdRichBlockRe  = regexp.MustCompile("(?m)^[ \\t]*(?:#{1,6}[ \\t]+|>[ \\t]+|[-*+][ \\t]+|\\d+\\.[ \\t]+|```|~~~|!\\[)")
	mdInlineCodeRe = regexp.MustCompile("`([^`]*)`")
)

// SummarizeMediaThought extracts plain text, a 160-rune excerpt, and whether the note warrants a full pop-up modal.
func SummarizeMediaThought(rawBody string) MediaThoughtInfo {
	normalized := strings.ReplaceAll(rawBody, "\r\n", "\n")
	trimmedRaw := strings.TrimSpace(normalized)
	if trimmedRaw == "" {
		return MediaThoughtInfo{}
	}

	hasRichBlock := mdRichBlockRe.MatchString(trimmedRaw)
	hasMultiPara := strings.Contains(trimmedRaw, "\n\n")
	nonEmptyLines := 0
	for _, line := range strings.Split(trimmedRaw, "\n") {
		if strings.TrimSpace(line) != "" {
			nonEmptyLines++
		}
	}

	cleaned := mdCodeFenceRe.ReplaceAllString(trimmedRaw, " ")
	cleaned = mdImgRe.ReplaceAllString(cleaned, " ")
	cleaned = mdLinkRe.ReplaceAllString(cleaned, "$1")
	cleaned = mdWikiPipeRe.ReplaceAllString(cleaned, "$2")
	cleaned = mdWikiPlainRe.ReplaceAllString(cleaned, "$1")
	cleaned = mdLinePrefixRe.ReplaceAllString(cleaned, "")
	cleaned = mdInlineCodeRe.ReplaceAllString(cleaned, "$1")
	cleaned = strings.NewReplacer("**", "", "__", "", "~~", "", "*", "", "_", "").Replace(cleaned)
	plainText := strings.Join(strings.Fields(cleaned), " ")
	if plainText == "" {
		return MediaThoughtInfo{}
	}

	runeCount := utf8.RuneCountInString(plainText)
	isLong := runeCount > MediaThoughtBubbleMaxRunes || hasMultiPara || nonEmptyLines >= 3 || hasRichBlock

	excerpt := plainText
	if runeCount > MediaThoughtBubbleMaxRunes {
		runes := []rune(plainText)
		cut := MediaThoughtBubbleMaxRunes
		for i := cut; i >= MediaThoughtBubbleMaxRunes/2; i-- {
			if runes[i] == ' ' {
				cut = i
				break
			}
		}
		excerpt = strings.TrimRight(string(runes[:cut]), " ,;:-") + "…"
	}

	return MediaThoughtInfo{
		HasThoughts: true,
		IsLong:      isLong,
		PlainText:   plainText,
		Excerpt:     excerpt,
	}
}

// MediaGradeSection groups media items under one visual grade tier.
type MediaGradeSection struct {
	Info  MediaGradeInfo
	Items []RenderedMediaReview
}

// OrderedMediaGradeTiers returns all visual grade tier descriptors from highest to unrated.
func OrderedMediaGradeTiers() []MediaGradeInfo {
	return []MediaGradeInfo{
		{Tier: "S", Label: "Masterpiece", Range: "90–100", Score100: 95, CSSClass: "media-grade-s"},
		{Tier: "A", Label: "Great", Range: "80–89", Score100: 85, CSSClass: "media-grade-a"},
		{Tier: "B", Label: "Good", Range: "70–79", Score100: 75, CSSClass: "media-grade-b"},
		{Tier: "C", Label: "Decent", Range: "60–69", Score100: 65, CSSClass: "media-grade-c"},
		{Tier: "D", Label: "Below Average", Range: "Below 60", Score100: 50, CSSClass: "media-grade-d"},
		{Tier: "unrated", Label: "Unrated", Range: "No Grade Yet", Score100: -1, CSSClass: "media-grade-unrated"},
	}
}

func clampScore100(raw float64) int {
	rounded := int(math.Round(raw))
	if rounded < 0 {
		return 0
	}
	if rounded > 100 {
		return 100
	}
	return rounded
}

func gradeTierDescriptor(score100 int) MediaGradeInfo {
	switch {
	case score100 >= 90:
		return MediaGradeInfo{Tier: "S", Label: "Masterpiece", Range: "90–100", CSSClass: "media-grade-s"}
	case score100 >= 80:
		return MediaGradeInfo{Tier: "A", Label: "Great", Range: "80–89", CSSClass: "media-grade-a"}
	case score100 >= 70:
		return MediaGradeInfo{Tier: "B", Label: "Good", Range: "70–79", CSSClass: "media-grade-b"}
	case score100 >= 60:
		return MediaGradeInfo{Tier: "C", Label: "Decent", Range: "60–69", CSSClass: "media-grade-c"}
	default:
		return MediaGradeInfo{Tier: "D", Label: "Below Average", Range: "Below 60", CSSClass: "media-grade-d"}
	}
}

// ComputeMediaGrade normalizes numeric, fractional, and letter ratings into visual grade metadata.
func ComputeMediaGrade(rating string, ratingValue *float64) MediaGradeInfo {
	trimmed := strings.TrimSpace(rating)
	score100 := -1
	display := ""

	if slash := strings.IndexByte(trimmed, '/'); slash > 0 {
		numPart := strings.TrimSpace(trimmed[:slash])
		denPart := strings.TrimSpace(trimmed[slash+1:])
		if num, err1 := strconv.ParseFloat(numPart, 64); err1 == nil && !math.IsNaN(num) && !math.IsInf(num, 0) {
			if den, err2 := strconv.ParseFloat(denPart, 64); err2 == nil && den > 0 && !math.IsNaN(den) && !math.IsInf(den, 0) {
				score100 = clampScore100((num / den) * 100)
				display = trimmed
			}
		}
	}

	if score100 < 0 && ratingValue != nil && !math.IsNaN(*ratingValue) && !math.IsInf(*ratingValue, 0) {
		val := *ratingValue
		if val <= 10 {
			score100 = clampScore100(val * 10)
		} else {
			score100 = clampScore100(val)
		}
		if trimmed != "" {
			display = trimmed
		} else {
			display = fmt.Sprintf("%d", score100)
		}
	}

	if score100 < 0 && trimmed != "" {
		if val, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(val) && !math.IsInf(val, 0) {
			if val <= 10 {
				score100 = clampScore100(val * 10)
			} else {
				score100 = clampScore100(val)
			}
			display = trimmed
		} else {
			upper := strings.ToUpper(trimmed)
			switch upper {
			case "S+", "S":
				score100 = 95
			case "A+", "A", "A-":
				score100 = 85
			case "B+", "B", "B-":
				score100 = 75
			case "C+", "C", "C-":
				score100 = 65
			case "D+", "D", "D-", "F":
				score100 = 50
			}
			if score100 >= 0 {
				display = upper
			}
		}
	}

	if score100 < 0 {
		return MediaGradeInfo{
			Tier:     "unrated",
			Label:    "Unrated",
			Range:    "No Grade Yet",
			Score100: -1,
			Display:  "",
			CSSClass: "media-grade-unrated",
			BarWidth: "0%",
		}
	}

	if display == "" {
		display = fmt.Sprintf("%d", score100)
	}
	desc := gradeTierDescriptor(score100)
	desc.Score100 = score100
	desc.Display = display
	desc.BarWidth = fmt.Sprintf("%d%%", score100)
	return desc
}

// CountMediaType returns the count of media items matching mediaType.
func CountMediaType(items []RenderedMediaReview, mediaType string) int {
	n := 0
	for _, item := range items {
		if strings.TrimSpace(item.Review.MediaType) == mediaType {
			n++
		}
	}
	return n
}

// CountMediaGradeTier returns the count of media items falling into tier.
func CountMediaGradeTier(items []RenderedMediaReview, tier string) int {
	n := 0
	for _, item := range items {
		if ComputeMediaGrade(item.Review.Rating, item.Review.RatingValue).Tier == tier {
			n++
		}
	}
	return n
}

// GroupMediaByGrade groups media items into ordered non-empty grade tiers sorted by score descending then title.
func GroupMediaByGrade(items []RenderedMediaReview) []MediaGradeSection {
	tiers := OrderedMediaGradeTiers()
	buckets := make(map[string][]RenderedMediaReview, len(tiers))
	for _, item := range items {
		grade := ComputeMediaGrade(item.Review.Rating, item.Review.RatingValue)
		buckets[grade.Tier] = append(buckets[grade.Tier], item)
	}

	sections := make([]MediaGradeSection, 0, len(tiers))
	for _, tierInfo := range tiers {
		bucket := buckets[tierInfo.Tier]
		if len(bucket) == 0 {
			continue
		}
		sort.SliceStable(bucket, func(i, j int) bool {
			gi := ComputeMediaGrade(bucket[i].Review.Rating, bucket[i].Review.RatingValue)
			gj := ComputeMediaGrade(bucket[j].Review.Rating, bucket[j].Review.RatingValue)
			if gi.Score100 != gj.Score100 {
				return gi.Score100 > gj.Score100
			}
			return strings.ToLower(bucket[i].Review.Title) < strings.ToLower(bucket[j].Review.Title)
		})
		sections = append(sections, MediaGradeSection{
			Info:  tierInfo,
			Items: bucket,
		})
	}
	return sections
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
		return truncateRunesPrefix(iso, 10)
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
	return truncateRunesPrefix(trimmed, 10)
}

func truncateRunesPrefix(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return s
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

// ExtractImageURLs finds all distinct markdown image URLs in body, preserving order.
func ExtractImageURLs(body string) []string {
	matches := mdImgRe.FindAllStringSubmatch(body, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		u := strings.TrimSpace(m[1])
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

// ExtractInstagramShortcode returns the post/reel code for Instagram embeds.
func ExtractInstagramShortcode(rawURL string) string {
	m := igCodeRe.FindStringSubmatch(rawURL)
	if len(m) > 1 {
		return m[1]
	}
	return ""
}

// ResolveArtifactURL resolves an asset://key or artifact ID to its published URL or /assets/<id> fallback.
func ResolveArtifactURL(pub model.PublicPortfolio, assetKey string) string {
	trimmed := strings.TrimSpace(assetKey)
	if trimmed == "" {
		return ""
	}
	trimmedNoPrefix := strings.TrimPrefix(trimmed, "asset://")
	for _, art := range pub.Artifacts {
		artKey := strings.TrimSpace(art.AssetKey)
		artID := strings.TrimSpace(art.ID)
		if artKey == trimmed || strings.TrimPrefix(artKey, "asset://") == trimmedNoPrefix || (artID != "" && (artID == trimmed || artID == trimmedNoPrefix)) {
			if art.URL != "" {
				return art.URL
			}
			return "/assets/" + art.ID
		}
	}
	return ""
}

// SiteBrandName returns the configured site title, owner name, or "Big Boi".
func SiteBrandName(cfg SiteConfig) string {
	if v := strings.TrimSpace(cfg.SiteTitle); v != "" {
		return v
	}
	if v := strings.TrimSpace(cfg.OwnerName); v != "" {
		return v
	}
	return "Big Boi"
}

// SiteOwnerName returns the configured owner name, site title, or "Big Boi".
func SiteOwnerName(cfg SiteConfig) string {
	if v := strings.TrimSpace(cfg.OwnerName); v != "" {
		return v
	}
	if v := strings.TrimSpace(cfg.SiteTitle); v != "" {
		return v
	}
	return "Big Boi"
}

func pageTitle(section string, cfg SiteConfig) string {
	return section + " — " + SiteBrandName(cfg)
}

func sitePublicOrigin(cfg SiteConfig) string {
	return strings.TrimRight(strings.TrimSpace(cfg.PublicOrigin), "/")
}

func siteSubdomainRoutingAttr(cfg SiteConfig) string {
	return strconv.FormatBool(cfg.SubdomainRouting)
}

func siteRSSLinkTitle(cfg SiteConfig) string {
	return SiteBrandName(cfg) + " RSS"
}

func shareHostLabel(cfg SiteConfig) string {
	if h := sitePublicHost(cfg); h != "" {
		return h
	}
	return "this site"
}

func shareAPIEndpointExample(cfg SiteConfig) string {
	if s := strings.TrimRight(strings.TrimSpace(cfg.StudioURL), "/"); s != "" {
		return s + "/api/references"
	}
	return "https://<your-studio-host>/api/references"
}

func sitePublicHost(cfg SiteConfig) string {
	origin := sitePublicOrigin(cfg)
	if origin == "" {
		return ""
	}
	u, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(u.Hostname()))
}

func heroAvatarURL(pub model.PublicPortfolio) string {
	if resolved := strings.TrimSpace(ResolveArtifactURL(pub, pub.Basic.PictureAssetKey)); resolved != "" {
		return resolved
	}
	pic := strings.TrimSpace(pub.Basic.Picture)
	if strings.HasPrefix(pic, "asset://") {
		return strings.TrimSpace(ResolveArtifactURL(pub, pic))
	}
	return pic
}

func ownerInitials(name string) string {
	fields := strings.Fields(strings.TrimSpace(name))
	if len(fields) == 0 {
		return "BB"
	}
	if len(fields) == 1 {
		r := []rune(fields[0])
		return strings.ToUpper(string(r[:min(2, len(r))]))
	}
	first := []rune(fields[0])
	last := []rune(fields[len(fields)-1])
	return strings.ToUpper(string(first[0]) + string(last[0]))
}

// BuildEmbedJSONForOrigin creates JSON metadata for <meta name="bigboi-embed-context">.
func BuildEmbedJSONForOrigin(publicOrigin, view, title, relURL, entityID, summary string) string {
	origin := strings.TrimRight(strings.TrimSpace(publicOrigin), "/")
	fullURL := relURL
	if origin != "" {
		fullURL = origin + relURL
	}
	m := map[string]string{
		"plugin": "big-boi",
		"view":   view,
		"title":  title,
		"url":    fullURL,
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

// BuildEmbedJSON creates JSON metadata for <meta name="bigboi-embed-context">.
func BuildEmbedJSON(view, title, relURL, entityID, summary string) string {
	return BuildEmbedJSONForOrigin("", view, title, relURL, entityID, summary)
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
		shortTitle := truncateRunesPrefix(n.Title, 22)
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

// MarshalJSONString marshals v to JSON string for inline data hydration.
func MarshalJSONString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// ReferencesJSONScript returns a complete <script type="application/json"> tag for /reference.
// Emitting the whole element avoids templ treating raw expressions inside <script> as literal text.
func ReferencesJSONScript(refs []model.PublicReference) string {
	return `<script type="application/json" data-references-json>` + MarshalJSONString(refs) + `</script>`
}

// DocGraphJSONScript returns a <script type="application/json"> tag containing the documentation graph.
func DocGraphJSONScript(graph model.DocGraph) string {
	return `<script type="application/json" data-doc-graph-data>` + MarshalJSONString(graph) + `</script>`
}

// DocCategoryRank returns sort priority for top-level doc sections (root < v2 < everything else < v1).
func DocCategoryRank(slugOrCat string) int {
	lower := strings.ToLower(strings.TrimSpace(slugOrCat))
	switch {
	case lower == "" || lower == "root" || !strings.Contains(lower, "/"):
		if lower == "v1" || strings.HasPrefix(lower, "v1/") {
			return 3
		}
		if lower == "v2" || strings.HasPrefix(lower, "v2/") {
			return 1
		}
		return 0
	case lower == "v2" || strings.HasPrefix(lower, "v2/"):
		return 1
	case lower == "v1" || strings.HasPrefix(lower, "v1/"):
		return 3
	default:
		return 2
	}
}

// SplitDocsBySeries splits docs into current (root/v2/other) and legacy v1 archive slices.
func SplitDocsBySeries(docs []model.Doc) (current, legacyV1 []model.Doc) {
	for _, d := range docs {
		if strings.HasPrefix(strings.ToLower(d.Slug), "v1/") || strings.EqualFold(d.Category, "v1") || strings.HasPrefix(strings.ToLower(d.Category), "v1/") {
			legacyV1 = append(legacyV1, d)
		} else {
			current = append(current, d)
		}
	}
	return current, legacyV1
}

// BuildDocTree constructs a sorted nested folder tree from docs using Category and Slug.
func BuildDocTree(docs []model.Doc) []DocTreeNode {
	type treeBuilder struct {
		dirs  map[string]*treeBuilder
		files []DocTreeNode
		name  string
		path  string
	}
	root := &treeBuilder{dirs: make(map[string]*treeBuilder)}

	for _, d := range docs {
		format := "markdown"
		if IsCanvasDoc(d) {
			format = "canvas"
		}
		cat := strings.TrimSpace(d.Category)
		if cat == "" || cat == "." || cat == "root" {
			root.files = append(root.files, DocTreeNode{
				Name:   d.Title,
				Path:   d.Slug,
				IsDir:  false,
				Slug:   d.Slug,
				ID:     d.ID,
				Title:  d.Title,
				Format: format,
			})
			continue
		}
		segments := strings.Split(strings.Trim(filepath.ToSlash(cat), "/"), "/")
		curr := root
		var acc []string
		for _, seg := range segments {
			if seg == "" || seg == "." {
				continue
			}
			acc = append(acc, seg)
			child, ok := curr.dirs[seg]
			if !ok {
				child = &treeBuilder{
					dirs: make(map[string]*treeBuilder),
					name: seg,
					path: strings.Join(acc, "/"),
				}
				curr.dirs[seg] = child
			}
			curr = child
		}
		curr.files = append(curr.files, DocTreeNode{
			Name:   d.Title,
			Path:   d.Slug,
			IsDir:  false,
			Slug:   d.Slug,
			ID:     d.ID,
			Title:  d.Title,
			Format: format,
		})
	}

	var finalize func(b *treeBuilder) []DocTreeNode
	finalize = func(b *treeBuilder) []DocTreeNode {
		sort.Slice(b.files, func(i, j int) bool {
			ai := strings.ToLower(b.files[i].Title)
			aj := strings.ToLower(b.files[j].Title)
			if ai == "big boi documentation" || ai == "overview" {
				return true
			}
			if aj == "big boi documentation" || aj == "overview" {
				return false
			}
			return ai < aj
		})

		dirList := make([]*treeBuilder, 0, len(b.dirs))
		for _, child := range b.dirs {
			dirList = append(dirList, child)
		}
		sort.Slice(dirList, func(i, j int) bool {
			ri := DocCategoryRank(dirList[i].path)
			rj := DocCategoryRank(dirList[j].path)
			if ri != rj {
				return ri < rj
			}
			return strings.ToLower(dirList[i].name) < strings.ToLower(dirList[j].name)
		})

		out := make([]DocTreeNode, 0, len(b.files)+len(dirList))
		out = append(out, b.files...)
		for _, d := range dirList {
			out = append(out, DocTreeNode{
				Name:     d.name,
				Path:     d.path,
				IsDir:    true,
				Children: finalize(d),
			})
		}
		return out
	}

	return finalize(root)
}

var (
	excerptWikiRe   = regexp.MustCompile(`!?\[\[([^\]|#]+)(?:#[^\]|]+)?(?:\|([^\]]+))?\]\]`)
	excerptMDLinkRe = regexp.MustCompile(`!?\[([^\]]+)\]\([^)]+\)`)
	excerptTagRe    = regexp.MustCompile(`<[^>]+>`)
)

// IsCanvasDoc reports whether d is an Obsidian Canvas document.
func IsCanvasDoc(d model.Doc) bool {
	return strings.EqualFold(strings.TrimSpace(d.Format), "canvas") ||
		strings.HasSuffix(strings.ToLower(strings.TrimSpace(d.SourceFilePath)), ".canvas")
}

// IsLegacyV1Doc reports whether d belongs to the legacy v1 archive folder.
func IsLegacyV1Doc(d model.Doc) bool {
	lowerSlug := strings.ToLower(strings.TrimSpace(d.Slug))
	lowerCat := strings.ToLower(strings.TrimSpace(d.Category))
	return strings.HasPrefix(lowerSlug, "v1/") || lowerCat == "v1" || strings.HasPrefix(lowerCat, "v1/")
}

// DocCategorySegments returns clean display segments for a doc category path.
func DocCategorySegments(category string) []string {
	trimmed := strings.TrimSpace(category)
	if trimmed == "" || trimmed == "." || trimmed == "root" {
		return nil
	}
	parts := strings.Split(strings.Trim(filepath.ToSlash(trimmed), "/"), "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, strings.TrimSpace(p))
		}
	}
	return out
}

// ExtractMentionExcerpt returns a clean ~140-char plain-text snippet around a wikilink mention.
func ExtractMentionExcerpt(body, targetTitle, targetSlug string) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	needleSlug := strings.ToLower(strings.TrimSpace(targetSlug))
	needleBase := strings.ToLower(filepath.Base(needleSlug))
	needleTitle := strings.ToLower(strings.TrimSpace(targetTitle))

	chosen := ""
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "```") {
			continue
		}
		lower := strings.ToLower(trimmed)
		if (needleTitle != "" && strings.Contains(lower, needleTitle)) ||
			(needleBase != "" && strings.Contains(lower, strings.ReplaceAll(needleBase, "-", " "))) ||
			(needleSlug != "" && strings.Contains(lower, needleSlug)) {
			chosen = trimmed
			break
		}
	}
	if chosen == "" {
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "```") {
				continue
			}
			chosen = trimmed
			break
		}
	}
	if chosen == "" {
		return ""
	}
	cleaned := excerptWikiRe.ReplaceAllStringFunc(chosen, func(m string) string {
		parts := excerptWikiRe.FindStringSubmatch(m)
		if len(parts) > 2 && strings.TrimSpace(parts[2]) != "" {
			return strings.TrimSpace(parts[2])
		}
		if len(parts) > 1 {
			return filepath.Base(strings.TrimSpace(parts[1]))
		}
		return m
	})
	cleaned = excerptMDLinkRe.ReplaceAllString(cleaned, "$1")
	cleaned = excerptTagRe.ReplaceAllString(cleaned, " ")
	cleaned = strings.NewReplacer("**", "", "__", "", "`", "", "*", "", "#", "").Replace(cleaned)
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	cleaned = strings.TrimLeft(cleaned, "-*• ")
	if len([]rune(cleaned)) > 140 {
		runes := []rune(cleaned)
		cleaned = strings.TrimSpace(string(runes[:137])) + "…"
	}
	return cleaned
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

// ResumeShowHeaderIcons returns whether compact contact icons should be shown in the header.
func ResumeShowHeaderIcons(doc model.ResumeDocument) bool {
	if doc.Layout.ShowHeaderIcons == nil {
		return true
	}
	return *doc.Layout.ShowHeaderIcons
}

// ResumeContactItems returns the ordered deduplicated contact links/items for the resume header.
func ResumeContactItems(h model.ResumeHeader) []model.ResumeLink {
	out := make([]model.ResumeLink, 0, len(h.Links)+3)
	if h.Email != "" {
		out = append(out, model.ResumeLink{Kind: "email", Label: h.Email, URL: "mailto:" + h.Email})
	}
	for _, l := range h.Links {
		if l.Label == "" {
			continue
		}
		if l.Kind == "email" && l.Label == h.Email {
			continue
		}
		if l.Kind == "phone" && l.Label == h.Phone {
			continue
		}
		if l.Kind == "location" && l.Label == h.Location {
			continue
		}
		out = append(out, l)
	}
	if h.Phone != "" {
		out = append(out, model.ResumeLink{Kind: "phone", Label: h.Phone})
	}
	if h.Location != "" {
		out = append(out, model.ResumeLink{Kind: "location", Label: h.Location})
	}
	return out
}

// ResumeSectionHasContent reports whether a visible resume section has renderable content.
func ResumeSectionHasContent(sec model.ResumeSection) bool {
	if !sec.Visible {
		return false
	}
	switch sec.Kind {
	case "text":
		return strings.TrimSpace(sec.Body) != ""
	case "key_value":
		return len(sec.KeyValues) > 0
	case "entries":
		return len(sec.Entries) > 0
	case "education":
		return len(sec.Education) > 0
	case "compact_list":
		return len(sec.CompactItems) > 0
	default:
		return false
	}
}

// FormatEducationDegree formats "StudyType: Area" cleanly when either or both are present.
func FormatEducationDegree(ed model.ResumeEducationItem) string {
	switch {
	case ed.StudyType != "" && ed.Area != "":
		return ed.StudyType + ": " + ed.Area
	case ed.StudyType != "":
		return ed.StudyType
	default:
		return ed.Area
	}
}

// FormatSourceLabel turns a post source into a readable label.
func FormatSourceLabel(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "instagram":
		return "Instagram"
	case "x":
		return "X"
	case "twitter":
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

// ExtractSocialHandle extracts a display @handle from Bluesky or X/Twitter external URLs.
func ExtractSocialHandle(source, externalURL string) string {
	src := strings.ToLower(strings.TrimSpace(source))
	if src == "instagram" {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(externalURL))
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.ToLower(strings.TrimPrefix(u.Host, "www."))
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch src {
	case "bluesky":
		if host == "bsky.app" && len(parts) >= 2 && parts[0] == "profile" && parts[1] != "" {
			return "@" + strings.TrimPrefix(parts[1], "@")
		}
	case "x", "twitter":
		if (host == "x.com" || host == "twitter.com") && len(parts) >= 1 && parts[0] != "" && parts[0] != "i" && parts[0] != "intent" {
			return "@" + strings.TrimPrefix(parts[0], "@")
		}
	}
	return ""
}

// FormatCompactCount formats engagement counts cleanly (e.g. 42, 1.2K, 2.4M).
func FormatCompactCount(n int) string {
	if n < 0 {
		n = 0
	}
	if n < 1000 {
		return strconv.Itoa(n)
	}
	if n < 1_000_000 {
		val := float64(n) / 1000.0
		if val >= 10 || n%1000 < 50 {
			return fmt.Sprintf("%.0fK", val)
		}
		return fmt.Sprintf("%.1fK", val)
	}
	val := float64(n) / 1_000_000.0
	if val >= 10 || n%1_000_000 < 50_000 {
		return fmt.Sprintf("%.0fM", val)
	}
	return fmt.Sprintf("%.1fM", val)
}

// SocialAuthorInfo resolves the author name, @handle, avatar URL, and verified status for a social post.
func SocialAuthorInfo(p model.Post) (name, handle, avatar string, verified bool) {
	if p.SocialMeta != nil {
		name = strings.TrimSpace(p.SocialMeta.AuthorName)
		if h := strings.TrimPrefix(strings.TrimSpace(p.SocialMeta.AuthorHandle), "@"); h != "" {
			handle = "@" + h
		}
		avatar = strings.TrimSpace(p.SocialMeta.AuthorAvatarURL)
		verified = p.SocialMeta.Verified
	}
	if handle == "" {
		handle = ExtractSocialHandle(p.Source, p.ExternalURL)
	}
	return name, handle, avatar, verified
}

// SocialMediaAlt returns image alt text for idx when present in SocialMeta, falling back to post title.
func SocialMediaAlt(rp RenderedPost, idx int) string {
	if rp.Post.SocialMeta != nil && idx >= 0 && idx < len(rp.Post.SocialMeta.MediaAlts) {
		if alt := strings.TrimSpace(rp.Post.SocialMeta.MediaAlts[idx]); alt != "" {
			return alt
		}
	}
	return rp.Post.Title
}

// SocialLinkDomain extracts a clean domain label for a SocialLinkCard.
func SocialLinkDomain(card model.SocialLinkCard) string {
	if d := strings.TrimSpace(card.Domain); d != "" {
		return d
	}
	u, err := url.Parse(strings.TrimSpace(card.URL))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Host), "www.")
}

// HasSocialReactionsBar reports whether a social post has synced reactions or metadata to render.
func HasSocialReactionsBar(p model.Post) bool {
	if p.SocialMeta == nil {
		return false
	}
	src := strings.ToLower(strings.TrimSpace(p.Source))
	if src != "x" && src != "twitter" && src != "bluesky" {
		return false
	}
	m := p.SocialMeta
	if m.SyncedAt != "" {
		return true
	}
	return m.Likes > 0 || m.Reposts > 0 || m.Replies > 0 || m.Quotes > 0 || m.Bookmarks > 0 || m.Views > 0
}

func siteCSSHref(cfg SiteConfig) string {
	if cfg.SiteCSSPath != "" {
		return cfg.SiteCSSPath
	}
	return "/assets/site.css"
}

func appJSSrc(cfg SiteConfig) string {
	if cfg.AppJSPath != "" {
		return cfg.AppJSPath
	}
	return "/assets/app.js"
}

// RenderedChangelog pairs a ChangelogEntry with pre-rendered HTML and a formatted date.
type RenderedChangelog struct {
	Entry         model.ChangelogEntry
	HTML          string
	FormattedDate string
}

// DisplayBuildVersion formats cfg.BuildVersion for compact display in the sidebar footer.
func DisplayBuildVersion(cfg SiteConfig) string {
	v := strings.TrimSpace(cfg.BuildVersion)
	if v == "" {
		return "v2.0.0"
	}
	if strings.HasPrefix(v, "develop-") {
		parts := strings.Split(v, "-")
		if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
			return "v2 · " + last
		}
	}
	if strings.HasPrefix(v, "ci-") {
		if sha := strings.TrimPrefix(v, "ci-"); sha != "" {
			return "v2 · " + sha
		}
	}
	return v
}

// ChangelogCategoryLabel returns the human-readable heading for a changelog category key.
func ChangelogCategoryLabel(cat string) string {
	switch cat {
	case "feat":
		return "Features"
	case "fix":
		return "Bug Fixes"
	case "perf":
		return "Performance"
	case "improve":
		return "Improvements"
	case "chore":
		return "Maintenance"
	default:
		return cat
	}
}

// ChangelogCategoryBadgeClass returns the semantic badge CSS classes for a changelog category key.
func ChangelogCategoryBadgeClass(cat string) string {
	switch cat {
	case "feat":
		return "badge badge-ok"
	case "fix":
		return "badge badge-warn"
	case "perf":
		return "badge badge-info"
	default:
		return "badge badge-neutral"
	}
}

// SplitChangelogsBySeries splits rendered changelog entries into v2 (current) and v1 (legacy) slices.
func SplitChangelogsBySeries(items []RenderedChangelog) (v2, v1 []RenderedChangelog) {
	for _, item := range items {
		if item.Entry.Series == "v1" {
			v1 = append(v1, item)
		} else {
			v2 = append(v2, item)
		}
	}
	return v2, v1
}

// UniqueChangelogCategories returns distinct category keys present across items in canonical order.
func UniqueChangelogCategories(items []RenderedChangelog) []string {
	seen := make(map[string]bool)
	for _, item := range items {
		for _, cat := range item.Entry.Categories {
			if cat != "" {
				seen[cat] = true
			}
		}
	}
	order := []string{"feat", "fix", "perf", "improve", "chore"}
	out := make([]string, 0, len(seen))
	for _, cat := range order {
		if seen[cat] {
			out = append(out, cat)
			delete(seen, cat)
		}
	}
	for cat := range seen {
		out = append(out, cat)
	}
	return out
}

// TotalChangelogCommits sums CommitCount across items (counting 1 when CommitCount is unset).
func TotalChangelogCommits(items []RenderedChangelog) int {
	total := 0
	for _, item := range items {
		if item.Entry.CommitCount > 0 {
			total += item.Entry.CommitCount
		} else {
			total++
		}
	}
	return total
}

// UniqueInterestSources returns sorted distinct source names across merged interest items.
func UniqueInterestSources(items []model.MergedFeedItem) []string {
	seen := make(map[string]bool)
	var out []string
	for _, item := range items {
		name := strings.TrimSpace(item.SourceName)
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i]) < strings.ToLower(out[j])
	})
	return out
}
