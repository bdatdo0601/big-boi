// Package ingest polls SQS mobile-share/webhook queues and scrapes URL metadata.
package ingest

import (
	"context"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// URLMetadata holds extracted title, description, and preview image for a bookmarked URL.
type URLMetadata struct {
	Title       string
	Description string
	ImageURL    string
}

var (
	titleTagRe  = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	metaTagRe   = regexp.MustCompile(`(?is)<meta\s+[^>]*>`)
	attrQuoteRe = regexp.MustCompile(`(?is)([a-z0-9:_-]+)\s*=\s*"([^"]*)"`)
	attrSingRe  = regexp.MustCompile(`(?is)([a-z0-9:_-]+)\s*=\s*'([^']*)'`)
)

// ResolveURLMetadata fetches rawURL and extracts HTML title/description/og:image cleanly.
func ResolveURLMetadata(ctx context.Context, rawURL string, client *http.Client) URLMetadata {
	if rawURL == "" {
		return URLMetadata{}
	}
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return URLMetadata{}
	}
	req.Header.Set("User-Agent", "BigBoiBot/2.0 (+https://datbdo.com)")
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
	return ExtractHTMLMetadata(string(bodyBytes))
}

// ExtractHTMLMetadata parses title, description, and og:image from an HTML string.
func ExtractHTMLMetadata(body string) URLMetadata {
	var out URLMetadata
	if m := titleTagRe.FindStringSubmatch(body); len(m) > 1 {
		out.Title = strings.TrimSpace(html.UnescapeString(m[1]))
	}
	for _, tag := range metaTagRe.FindAllString(body, 64) {
		attrs := parseAttrs(tag)
		key := strings.ToLower(firstNonEmpty(attrs["property"], attrs["name"]))
		content := strings.TrimSpace(html.UnescapeString(attrs["content"]))
		if content == "" {
			continue
		}
		switch key {
		case "og:title", "twitter:title":
			if out.Title == "" {
				out.Title = content
			}
		case "og:description", "description", "twitter:description":
			if out.Description == "" {
				out.Description = content
			}
		case "og:image", "twitter:image":
			if out.ImageURL == "" {
				out.ImageURL = content
			}
		}
	}
	return out
}

func parseAttrs(tag string) map[string]string {
	attrs := make(map[string]string)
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
