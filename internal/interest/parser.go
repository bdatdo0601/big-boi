// Package interest provides RSS/Atom/JSON Feed parsing, polling, merged stream building, and token-gated sync.
package interest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"html"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// ParsedItem represents one normalized entry extracted from an external RSS/Atom/JSON feed.
type ParsedItem struct {
	GUID           string
	Title          string
	URL            string
	Summary        string
	Author         string
	Tags           []string
	PublishedAt    string
	HasPublishedAt bool
}

// ParsedFeed holds the parsed title and entries of an external feed.
type ParsedFeed struct {
	Title string
	Items []ParsedItem
}

var (
	scriptStyleBlockRe = regexp.MustCompile(`(?is)<(script|style)\b[^>]*>.*?</(script|style)>`)
	htmlTagRe          = regexp.MustCompile(`(?s)<[^>]+>`)
)

// ParseFeed parses RSS 2.0, Atom 1.0, RDF/RSS 1.0, or JSON Feed 1.0/1.1 bytes.
func ParseFeed(body []byte, baseURL string, now time.Time) (ParsedFeed, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return ParsedFeed{}, errors.New("empty feed response")
	}
	if trimmed[0] == '{' {
		return parseJSONFeed(trimmed, baseURL, now)
	}
	return parseXMLFeed(trimmed, baseURL, now)
}

func parseJSONFeed(body []byte, baseURL string, now time.Time) (ParsedFeed, error) {
	var jf struct {
		Version string `json:"version"`
		Title   string `json:"title"`
		Items   []struct {
			ID            string   `json:"id"`
			URL           string   `json:"url"`
			ExternalURL   string   `json:"external_url"`
			Title         string   `json:"title"`
			ContentText   string   `json:"content_text"`
			ContentHTML   string   `json:"content_html"`
			Summary       string   `json:"summary"`
			DatePublished string   `json:"date_published"`
			DateModified  string   `json:"date_modified"`
			Tags          []string `json:"tags"`
			Author        *struct {
				Name string `json:"name"`
			} `json:"author"`
			Authors []struct {
				Name string `json:"name"`
			} `json:"authors"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &jf); err != nil {
		return ParsedFeed{}, err
	}
	if !strings.HasPrefix(strings.TrimSpace(jf.Version), "https://jsonfeed.org/version/") {
		return ParsedFeed{}, errors.New("unsupported JSON feed version")
	}
	out := ParsedFeed{
		Title: strings.TrimSpace(jf.Title),
		Items: make([]ParsedItem, 0, len(jf.Items)),
	}
	for _, it := range jf.Items {
		link := firstNonEmpty(it.URL, it.ExternalURL)
		link = resolveAndCanonicalize(link, baseURL)
		guid := strings.TrimSpace(it.ID)
		if guid == "" {
			guid = link
		}
		title := SanitizeSummary(it.Title, 240)
		if title == "" {
			title = link
		}
		if title == "" && guid == "" {
			continue
		}
		if guid == "" {
			guid = title
		}
		rawSummary := firstNonEmpty(it.Summary, it.ContentText, it.ContentHTML)
		author := ""
		if len(it.Authors) > 0 {
			author = strings.TrimSpace(it.Authors[0].Name)
		} else if it.Author != nil {
			author = strings.TrimSpace(it.Author.Name)
		}
		pubTime, hasPubTime := parseFeedTime(firstNonEmpty(it.DatePublished, it.DateModified), now)
		out.Items = append(out.Items, ParsedItem{
			GUID:           guid,
			Title:          title,
			URL:            link,
			Summary:        SanitizeSummary(rawSummary, 400),
			Author:         author,
			Tags:           cleanTags(it.Tags),
			PublishedAt:    pubTime.UTC().Format(time.RFC3339),
			HasPublishedAt: hasPubTime,
		})
	}
	return out, nil
}

type xmlGenericFeed struct {
	XMLName xml.Name
	Channel struct {
		Title string       `xml:"title"`
		Items []xmlRSSItem `xml:"item"`
	} `xml:"channel"`
	// RDF / RSS 1.0 puts <item> as direct child of <RDF>.
	RDFItems []xmlRSSItem `xml:"item"`
	// Atom 1.0 fields.
	Title   xmlAtomText    `xml:"title"`
	Entries []xmlAtomEntry `xml:"entry"`
}

type xmlRSSItem struct {
	About          string   `xml:"about,attr"`
	Title          string   `xml:"title"`
	Link           string   `xml:"link"`
	GUID           string   `xml:"guid"`
	Description    string   `xml:"description"`
	ContentEncoded string   `xml:"encoded"`
	PubDate        string   `xml:"pubDate"`
	DCDate         string   `xml:"date"`
	Author         string   `xml:"author"`
	DCCreator      string   `xml:"creator"`
	Categories     []string `xml:"category"`
}

type xmlAtomText struct {
	Type string `xml:"type,attr"`
	Body string `xml:",chardata"`
}

type xmlAtomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

type xmlAtomCategory struct {
	Term  string `xml:"term,attr"`
	Label string `xml:"label,attr"`
	Text  string `xml:",chardata"`
}

type xmlAtomEntry struct {
	ID         string            `xml:"id"`
	Title      xmlAtomText       `xml:"title"`
	Links      []xmlAtomLink     `xml:"link"`
	Published  string            `xml:"published"`
	Updated    string            `xml:"updated"`
	Summary    xmlAtomText       `xml:"summary"`
	Content    xmlAtomText       `xml:"content"`
	Author     struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Categories []xmlAtomCategory `xml:"category"`
}

func parseXMLFeed(body []byte, baseURL string, now time.Time) (ParsedFeed, error) {
	dec := xml.NewDecoder(bytes.NewReader(body))
	dec.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) {
		return input, nil
	}
	var raw xmlGenericFeed
	if err := dec.Decode(&raw); err != nil {
		return ParsedFeed{}, err
	}

	rootLocal := strings.ToLower(raw.XMLName.Local)
	switch {
	case rootLocal == "feed" || len(raw.Entries) > 0:
		out := ParsedFeed{
			Title: SanitizeSummary(raw.Title.Body, 200),
			Items: make([]ParsedItem, 0, len(raw.Entries)),
		}
		for _, entry := range raw.Entries {
			link := pickAtomLink(entry.Links)
			link = resolveAndCanonicalize(link, baseURL)
			guid := strings.TrimSpace(entry.ID)
			if guid == "" {
				guid = link
			}
			title := SanitizeSummary(entry.Title.Body, 240)
			if title == "" {
				title = link
			}
			if title == "" && guid == "" {
				continue
			}
			if guid == "" {
				guid = title
			}
			rawSummary := firstNonEmpty(entry.Summary.Body, entry.Content.Body)
			tags := make([]string, 0, len(entry.Categories))
			for _, cat := range entry.Categories {
				tags = append(tags, firstNonEmpty(cat.Term, cat.Label, cat.Text))
			}
			pubTime, hasPubTime := parseFeedTime(firstNonEmpty(entry.Published, entry.Updated), now)
			out.Items = append(out.Items, ParsedItem{
				GUID:           guid,
				Title:          title,
				URL:            link,
				Summary:        SanitizeSummary(rawSummary, 400),
				Author:         strings.TrimSpace(entry.Author.Name),
				Tags:           cleanTags(tags),
				PublishedAt:    pubTime.UTC().Format(time.RFC3339),
				HasPublishedAt: hasPubTime,
			})
		}
		return out, nil
	case rootLocal == "rss" || rootLocal == "rdf" || len(raw.Channel.Items) > 0 || len(raw.RDFItems) > 0:
		rssItems := raw.Channel.Items
		if len(rssItems) == 0 {
			rssItems = raw.RDFItems
		}
		out := ParsedFeed{
			Title: SanitizeSummary(raw.Channel.Title, 200),
			Items: make([]ParsedItem, 0, len(rssItems)),
		}
		for _, it := range rssItems {
			link := resolveAndCanonicalize(it.Link, baseURL)
			guid := firstNonEmpty(it.GUID, link, it.About)
			title := SanitizeSummary(it.Title, 240)
			if title == "" {
				title = link
			}
			if title == "" && guid == "" {
				continue
			}
			if guid == "" {
				guid = title
			}
			rawSummary := firstNonEmpty(it.Description, it.ContentEncoded)
			pubTime, hasPubTime := parseFeedTime(firstNonEmpty(it.PubDate, it.DCDate), now)
			out.Items = append(out.Items, ParsedItem{
				GUID:           guid,
				Title:          title,
				URL:            link,
				Summary:        SanitizeSummary(rawSummary, 400),
				Author:         strings.TrimSpace(firstNonEmpty(it.DCCreator, it.Author)),
				Tags:           cleanTags(it.Categories),
				PublishedAt:    pubTime.UTC().Format(time.RFC3339),
				HasPublishedAt: hasPubTime,
			})
		}
		return out, nil
	default:
		return ParsedFeed{}, errors.New("unrecognized XML feed root element: " + raw.XMLName.Local)
	}
}

func pickAtomLink(links []xmlAtomLink) string {
	fallback := ""
	for _, l := range links {
		href := strings.TrimSpace(l.Href)
		if href == "" {
			continue
		}
		rel := strings.ToLower(strings.TrimSpace(l.Rel))
		if rel == "" || rel == "alternate" {
			return href
		}
		if fallback == "" && rel != "self" && rel != "replies" {
			fallback = href
		}
	}
	return fallback
}

// ParseFeedTime parses common RSS/Atom/JSON Feed timestamps and falls back to fallback on failure.
func ParseFeedTime(raw string, fallback time.Time) time.Time {
	t, _ := parseFeedTime(raw, fallback)
	return t
}

func parseFeedTime(raw string, fallback time.Time) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback.UTC(), false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		time.RFC1123Z,
		time.RFC1123,
		time.RFC822Z,
		time.RFC822,
		time.RFC850,
		time.ANSIC,
		time.RubyDate,
		"Mon, 2 Jan 2006 15:04:05 -0700",
		"Mon, 2 Jan 2006 15:04:05 MST",
		"2 Jan 2006 15:04:05 -0700",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, trimmed); err == nil {
			return t.UTC(), true
		}
	}
	return fallback.UTC(), false
}

// SanitizeSummary strips HTML markup, unescapes entities, collapses whitespace, and truncates cleanly.
func SanitizeSummary(raw string, maxChars int) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	cleaned := scriptStyleBlockRe.ReplaceAllString(raw, " ")
	cleaned = htmlTagRe.ReplaceAllString(cleaned, " ")
	cleaned = html.UnescapeString(cleaned)
	// Some feeds double-encode markup inside CDATA; strip any resulting tags once more.
	if strings.Contains(cleaned, "<") && strings.Contains(cleaned, ">") {
		cleaned = htmlTagRe.ReplaceAllString(cleaned, " ")
		cleaned = html.UnescapeString(cleaned)
	}
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	if maxChars <= 0 {
		return cleaned
	}
	runes := []rune(cleaned)
	if len(runes) <= maxChars {
		return cleaned
	}
	cut := maxChars
	for cut > maxChars/2 && !unicode.IsSpace(runes[cut-1]) {
		cut--
	}
	if cut <= maxChars/2 {
		cut = maxChars
	}
	return strings.TrimSpace(string(runes[:cut])) + "..."
}

// CanonicalizeURL strips common tracking query parameters while keeping meaningful query args intact.
func CanonicalizeURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	q := u.Query()
	changed := false
	for key := range q {
		lower := strings.ToLower(key)
		if strings.HasPrefix(lower, "utm_") ||
			lower == "fbclid" ||
			lower == "gclid" ||
			lower == "mc_cid" ||
			lower == "mc_eid" ||
			lower == "ref_src" {
			q.Del(key)
			changed = true
		}
	}
	if changed {
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func resolveAndCanonicalize(rawURL, baseURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	if baseURL != "" {
		if base, err := url.Parse(baseURL); err == nil {
			if ref, rErr := url.Parse(trimmed); rErr == nil {
				trimmed = base.ResolveReference(ref).String()
			}
		}
	}
	return CanonicalizeURL(trimmed)
}

// DeterministicItemID produces a store-safe deterministic ID for a feed item.
func DeterministicItemID(sourceID, guidOrURL string) string {
	sum := sha256.Sum256([]byte(sourceID + "\x00" + guidOrURL))
	return "fi-" + hex.EncodeToString(sum[:])[:16]
}

// DeterministicSourceID produces a store-safe deterministic ID for a feed source URL.
func DeterministicSourceID(feedURL string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(feedURL)))
	return "src-" + hex.EncodeToString(sum[:])[:12]
}

func cleanTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(tags))
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if seen[lower] {
			continue
		}
		seen[lower] = true
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
