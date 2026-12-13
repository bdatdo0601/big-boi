// Package ingest scrapes URL metadata and enriches saved references.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
)

var (
	githubAPIBaseURL = "https://api.github.com"
	youtubeOEmbedURL = "https://www.youtube.com/oembed"
)

// URLMetadata holds extracted metadata, site info, and excerpt for a bookmarked URL.
type URLMetadata struct {
	CanonicalURL string
	Title        string
	Description  string
	ImageURL     string
	FaviconURL   string
	SiteName     string
	ContentKind  string
	Keywords     []string
	Excerpt      string
}

var (
	titleTagRe   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	metaTagRe    = regexp.MustCompile(`(?is)<meta\s+[^>]*>`)
	linkTagRe    = regexp.MustCompile(`(?is)<link\s+[^>]*>`)
	jsonLDRe     = regexp.MustCompile(`(?is)<script[^>]+type=["']application/ld\+json["'][^>]*>(.*?)</script>`)
	noiseBlockRe = regexp.MustCompile(`(?is)<(script|style|noscript|svg|nav|header|footer)[^>]*>.*?</(script|style|noscript|svg|nav|header|footer)>`)
	htmlTagRe    = regexp.MustCompile(`(?is)<[^>]+>`)
	wsRunRe      = regexp.MustCompile(`\s+`)
	attrQuoteRe  = regexp.MustCompile(`(?is)([a-z0-9:_-]+)\s*=\s*"([^"]*)"`)
	attrSingRe   = regexp.MustCompile(`(?is)([a-z0-9:_-]+)\s*=\s*'([^']*)'`)
	attrBareRe   = regexp.MustCompile(`(?is)([a-z0-9:_-]+)\s*=\s*([^\s"'=<>` + "`" + `]+)`)
)

var reservedGitHubOwners = map[string]bool{
	"about": true, "apps": true, "collections": true, "contact": true,
	"customer-stories": true, "enterprise": true, "events": true, "explore": true,
	"features": true, "issues": true, "login": true, "marketplace": true,
	"notifications": true, "orgs": true, "pricing": true, "pulls": true,
	"search": true, "security": true, "settings": true, "signup": true,
	"sponsors": true, "topics": true, "trending": true, "users": true,
}

// NormalizeURL canonicalizes a URL by trimming, lowercasing host, stripping tracking params, and dropping trailing slashes.
func NormalizeURL(rawURL string) string {
	return model.NormalizeReferenceURL(rawURL)
}

// ResolveURLMetadata fetches rawURL (using fast site adapters where applicable) and extracts metadata cleanly.
func ResolveURLMetadata(ctx context.Context, rawURL string, client *http.Client) URLMetadata {
	normalized := NormalizeURL(rawURL)
	if normalized == "" {
		return URLMetadata{}
	}
	if client == nil {
		client = newSafeURLMetaHTTPClient()
	}

	if parsed, err := url.Parse(normalized); err == nil {
		host := strings.ToLower(parsed.Hostname())
		if host == "github.com" {
			if ghMeta, ok := resolveGitHubRepoMetadata(ctx, parsed, client); ok {
				return ghMeta
			}
		} else if modelIsYouTubeHost(host) {
			if ytMeta, ok := resolveYouTubeMetadata(ctx, normalized, client); ok {
				return ytMeta
			}
		}
	}

	htmlMeta := fetchHTMLMetadata(ctx, normalized, client)
	applySiteHints(normalized, &htmlMeta)
	if htmlMeta.CanonicalURL == "" {
		htmlMeta.CanonicalURL = normalized
	}
	return htmlMeta
}

func modelIsYouTubeHost(host string) bool {
	return host == "youtu.be" || host == "youtube.com" || strings.HasSuffix(host, ".youtube.com")
}

func resolveGitHubRepoMetadata(ctx context.Context, parsed *url.URL, client *http.Client) (URLMetadata, bool) {
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) != 2 {
		return URLMetadata{}, false
	}
	owner := strings.TrimSpace(parts[0])
	repo := strings.TrimSuffix(strings.TrimSpace(parts[1]), ".git")
	if owner == "" || repo == "" || reservedGitHubOwners[strings.ToLower(owner)] {
		return URLMetadata{}, false
	}

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	endpoint := strings.TrimRight(githubAPIBaseURL, "/") + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return URLMetadata{}, false
	}
	req.Header.Set("User-Agent", "BigBoiBot/2.0 (+https://github.com/bdatdo0601/big-boi)")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return URLMetadata{}, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return URLMetadata{}, false
	}

	var payload struct {
		FullName    string   `json:"full_name"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		HTMLURL     string   `json:"html_url"`
		Language    string   `json:"language"`
		Topics      []string `json:"topics"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&payload); err != nil {
		return URLMetadata{}, false
	}
	title := firstNonEmpty(strings.TrimSpace(payload.FullName), strings.TrimSpace(payload.Name))
	if title == "" {
		return URLMetadata{}, false
	}
	keywords := make([]string, 0, len(payload.Topics)+1)
	if lang := strings.TrimSpace(payload.Language); lang != "" {
		keywords = append(keywords, lang)
	}
	for _, t := range payload.Topics {
		if trimmed := strings.TrimSpace(t); trimmed != "" {
			keywords = append(keywords, trimmed)
		}
	}
	canonical := NormalizeURL(payload.HTMLURL)
	if canonical == "" {
		canonical = NormalizeURL(parsed.String())
	}
	return URLMetadata{
		CanonicalURL: canonical,
		Title:        title,
		Description:  strings.TrimSpace(payload.Description),
		FaviconURL:   "https://github.githubassets.com/favicons/favicon.svg",
		SiteName:     "GitHub",
		ContentKind:  "repo",
		Keywords:     dedupeStrings(keywords),
	}, true
}

func resolveYouTubeMetadata(ctx context.Context, rawURL string, client *http.Client) (URLMetadata, bool) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return URLMetadata{}, false
	}
	path := strings.Trim(parsed.Path, "/")
	if host := strings.ToLower(parsed.Hostname()); host != "youtu.be" &&
		path != "watch" &&
		!strings.HasPrefix(path, "shorts/") &&
		!strings.HasPrefix(path, "live/") {
		return URLMetadata{}, false
	}

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	endpoint := strings.TrimRight(youtubeOEmbedURL, "/") + "?url=" + url.QueryEscape(rawURL) + "&format=json"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return URLMetadata{}, false
	}
	req.Header.Set("User-Agent", "BigBoiBot/2.0 (+https://github.com/bdatdo0601/big-boi)")
	resp, err := client.Do(req)
	if err != nil {
		return URLMetadata{}, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return URLMetadata{}, false
	}

	var payload struct {
		Title        string `json:"title"`
		AuthorName   string `json:"author_name"`
		ThumbnailURL string `json:"thumbnail_url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 128*1024)).Decode(&payload); err != nil {
		return URLMetadata{}, false
	}
	title := strings.TrimSpace(payload.Title)
	if title == "" {
		return URLMetadata{}, false
	}
	desc := ""
	if author := strings.TrimSpace(payload.AuthorName); author != "" {
		desc = "Video by " + author
	}
	return URLMetadata{
		CanonicalURL: rawURL,
		Title:        title,
		Description:  desc,
		ImageURL:     sanitizeHTTPURL(strings.TrimSpace(payload.ThumbnailURL)),
		FaviconURL:   "https://www.youtube.com/favicon.ico",
		SiteName:     "YouTube",
		ContentKind:  "video",
	}, true
}

func fetchHTMLMetadata(ctx context.Context, rawURL string, client *http.Client) URLMetadata {
	fetchURL := rawURL
	if parsed, err := url.Parse(rawURL); err == nil {
		if strings.EqualFold(parsed.Hostname(), "arxiv.org") && strings.HasPrefix(parsed.Path, "/pdf/") {
			idPart := strings.TrimSuffix(strings.TrimPrefix(parsed.Path, "/pdf/"), ".pdf")
			if idPart != "" {
				parsed.Path = "/abs/" + idPart
				fetchURL = parsed.String()
			}
		}
	}

	if parsed, err := url.Parse(fetchURL); err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Hostname()) == "" {
		return URLMetadata{}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fetchURL, nil)
	if err != nil {
		return URLMetadata{}
	}
	req.Header.Set("User-Agent", "BigBoiBot/2.0 (+https://github.com/bdatdo0601/big-boi)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")
	resp, err := client.Do(req)
	if err != nil {
		return URLMetadata{}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return URLMetadata{}
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if ct != "" && !strings.Contains(ct, "text/html") && !strings.Contains(ct, "application/xhtml") {
		return URLMetadata{}
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return URLMetadata{}
	}
	finalURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return ExtractHTMLMetadataWithURL(string(bodyBytes), finalURL)
}

func applySiteHints(rawURL string, meta *URLMetadata) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "arxiv.org" {
		if meta.SiteName == "" {
			meta.SiteName = "arXiv"
		}
		if meta.ContentKind == "" {
			meta.ContentKind = "paper"
		}
		if meta.FaviconURL == "" {
			meta.FaviconURL = "https://arxiv.org/favicon.ico"
		}
	}
}

// ExtractHTMLMetadata parses title, description, preview image, favicon, keywords, and excerpt from HTML.
func ExtractHTMLMetadata(body string) URLMetadata {
	return ExtractHTMLMetadataWithURL(body, "")
}

// ExtractHTMLMetadataWithURL parses HTML metadata and resolves relative canonical, image, and icon URLs against pageURL.
func ExtractHTMLMetadataWithURL(body, pageURL string) URLMetadata {
	var out URLMetadata
	var rawTitle string
	if m := titleTagRe.FindStringSubmatch(body); len(m) > 1 {
		rawTitle = cleanInlineText(m[1])
	}

	var ogTitle string
	var citationTitle string
	var keywords []string

	for _, tag := range metaTagRe.FindAllString(body, 96) {
		attrs := parseAttrs(tag)
		key := strings.ToLower(firstNonEmpty(attrs["property"], attrs["name"]))
		content := strings.TrimSpace(html.UnescapeString(attrs["content"]))
		if content == "" {
			continue
		}
		switch key {
		case "og:title", "twitter:title":
			if ogTitle == "" {
				ogTitle = cleanInlineText(content)
			}
		case "citation_title":
			if citationTitle == "" {
				citationTitle = cleanInlineText(content)
			}
		case "og:description", "description", "twitter:description", "citation_abstract":
			if out.Description == "" {
				out.Description = cleanInlineText(content)
			}
		case "og:image", "twitter:image":
			if out.ImageURL == "" {
				if safeImg := sanitizeHTTPURL(resolveRelativeURL(pageURL, content)); safeImg != "" {
					out.ImageURL = safeImg
				}
			}
		case "og:site_name", "application-name":
			if out.SiteName == "" {
				out.SiteName = cleanInlineText(content)
			}
		case "keywords":
			for _, part := range strings.Split(content, ",") {
				if kw := strings.TrimSpace(part); kw != "" {
					keywords = append(keywords, kw)
				}
			}
		case "article:tag":
			if kw := strings.TrimSpace(content); kw != "" {
				keywords = append(keywords, kw)
			}
		}
	}
	out.Title = firstNonEmpty(citationTitle, ogTitle, rawTitle)

	var fallbackIcon string
	for _, tag := range linkTagRe.FindAllString(body, 64) {
		attrs := parseAttrs(tag)
		rel := strings.ToLower(strings.TrimSpace(attrs["rel"]))
		href := strings.TrimSpace(html.UnescapeString(attrs["href"]))
		if rel == "" || href == "" {
			continue
		}
		if rel == "canonical" && out.CanonicalURL == "" {
			resolved := resolveRelativeURL(pageURL, href)
			if norm := NormalizeURL(resolved); norm != "" {
				out.CanonicalURL = norm
			}
		}
		for _, tok := range strings.Fields(rel) {
			switch tok {
			case "icon":
				out.FaviconURL = resolveRelativeURL(pageURL, href)
			case "shortcut", "apple-touch-icon":
				if fallbackIcon == "" {
					fallbackIcon = resolveRelativeURL(pageURL, href)
				}
			}
		}
	}
	if out.FaviconURL == "" {
		out.FaviconURL = fallbackIcon
	}
	if out.FaviconURL == "" && pageURL != "" {
		if parsed, err := url.Parse(pageURL); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			out.FaviconURL = parsed.Scheme + "://" + parsed.Host + "/favicon.ico"
		}
	}

	ldKeywords, ldKind := extractJSONLDMetadata(body)
	keywords = append(keywords, ldKeywords...)
	if out.ContentKind == "" {
		out.ContentKind = ldKind
	}
	out.Keywords = dedupeStrings(keywords)
	out.Excerpt = extractHTMLTextExcerpt(body, 1500)
	return out
}

func extractJSONLDMetadata(body string) ([]string, string) {
	var keywords []string
	var contentKind string

	for _, m := range jsonLDRe.FindAllStringSubmatch(body, 8) {
		if len(m) < 2 {
			continue
		}
		raw := strings.TrimSpace(m[1])
		if raw == "" {
			continue
		}
		var decoded any
		if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
			continue
		}
		walkJSONLD(decoded, &keywords, &contentKind)
	}
	return keywords, contentKind
}

func walkJSONLD(v any, keywords *[]string, contentKind *string) {
	switch node := v.(type) {
	case []any:
		for _, item := range node {
			walkJSONLD(item, keywords, contentKind)
		}
	case map[string]any:
		if *contentKind == "" {
			if t, ok := node["@type"].(string); ok {
				*contentKind = mapJSONLDType(t)
			}
		}
		switch kw := node["keywords"].(type) {
		case string:
			for _, part := range strings.Split(kw, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					*keywords = append(*keywords, trimmed)
				}
			}
		case []any:
			for _, item := range kw {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					*keywords = append(*keywords, strings.TrimSpace(s))
				}
			}
		}
		if graph, ok := node["@graph"]; ok {
			walkJSONLD(graph, keywords, contentKind)
		}
	}
}

func mapJSONLDType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "article", "newsarticle", "blogposting", "techarticle":
		return "article"
	case "softwaresourcecode":
		return "repo"
	case "videoobject":
		return "video"
	case "scholarlyarticle":
		return "paper"
	default:
		return ""
	}
}

func extractHTMLTextExcerpt(body string, maxRunes int) string {
	cleaned := noiseBlockRe.ReplaceAllString(body, " ")
	cleaned = htmlTagRe.ReplaceAllString(cleaned, " ")
	cleaned = html.UnescapeString(cleaned)
	cleaned = strings.TrimSpace(wsRunRe.ReplaceAllString(cleaned, " "))
	if cleaned == "" {
		return ""
	}
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

func cleanInlineText(raw string) string {
	unescaped := html.UnescapeString(raw)
	return strings.TrimSpace(wsRunRe.ReplaceAllString(unescaped, " "))
}

func resolveRelativeURL(baseURL, rawRef string) string {
	ref := strings.TrimSpace(rawRef)
	if ref == "" {
		return ""
	}
	if strings.HasPrefix(ref, "data:") {
		return ""
	}
	parsedRef, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	if parsedRef.IsAbs() {
		return parsedRef.String()
	}
	if baseURL == "" {
		return ref
	}
	parsedBase, err := url.Parse(baseURL)
	if err != nil {
		return ref
	}
	return parsedBase.ResolveReference(parsedRef).String()
}

func parseAttrs(tag string) map[string]string {
	attrs := make(map[string]string)
	for _, m := range attrBareRe.FindAllStringSubmatch(tag, -1) {
		attrs[strings.ToLower(m[1])] = m[2]
	}
	for _, m := range attrQuoteRe.FindAllStringSubmatch(tag, -1) {
		attrs[strings.ToLower(m[1])] = m[2]
	}
	for _, m := range attrSingRe.FindAllStringSubmatch(tag, -1) {
		attrs[strings.ToLower(m[1])] = m[2]
	}
	return attrs
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func dedupeStrings(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, trimmed)
	}
	return out
}

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

func isBlockedSSRFIP(stdIP net.IP) bool {
	addr, ok := netip.AddrFromSlice(stdIP)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	if !addr.IsValid() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		addr.IsInterfaceLocalMulticast() ||
		!addr.IsGlobalUnicast() ||
		cgnatPrefix.Contains(addr) {
		return true
	}
	return false
}

func newSafeURLMetaHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("invalid dial address %q: %w", addr, err)
			}
			if ip := net.ParseIP(host); ip != nil {
				if isBlockedSSRFIP(ip) {
					return nil, fmt.Errorf("ssrf blocked ip %s", ip.String())
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("no IP addresses resolved for %s", host)
			}
			for _, ip := range ips {
				if isBlockedSSRFIP(ip.IP) {
					return nil, fmt.Errorf("ssrf blocked resolved ip %s for %s", ip.IP.String(), host)
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	return &http.Client{
		Timeout:   8 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if req.URL == nil {
				return errors.New("missing redirect URL")
			}
			scheme := strings.ToLower(req.URL.Scheme)
			if scheme != "http" && scheme != "https" {
				return fmt.Errorf("ssrf blocked redirect scheme %q", req.URL.Scheme)
			}
			host := strings.TrimSpace(req.URL.Hostname())
			if host == "" {
				return errors.New("missing redirect host")
			}
			if ip := net.ParseIP(host); ip != nil && isBlockedSSRFIP(ip) {
				return fmt.Errorf("ssrf blocked redirect ip %s", ip.String())
			}
			return nil
		},
	}
}

func sanitizeHTTPURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\x00") {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return ""
	}
	return u.String()
}
