package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultXSyndicationBaseURL = "https://cdn.syndication.twimg.com"
	fallbackXSyndicationToken  = "4c2mmul6mnh"
)

// XPullConfig configures public X/Twitter post media lookup.
type XPullConfig struct {
	BaseURL    string
	HTTPClient *http.Client
}

type xSyndicationResult struct {
	TypeName     string `json:"__typename"`
	MediaDetails []struct {
		Type          string `json:"type"`
		MediaURLHTTPS string `json:"media_url_https"`
	} `json:"mediaDetails"`
	Photos []struct {
		URL string `json:"url"`
	} `json:"photos"`
}

// ExtractTweetID extracts the numeric status ID from an x.com or twitter.com status URL.
func ExtractTweetID(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(u.Host))
	switch host {
	case "x.com", "www.x.com", "mobile.x.com", "twitter.com", "www.twitter.com", "mobile.twitter.com":
	default:
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "status" && isASCIIDigits(parts[i+1]) {
			return parts[i+1]
		}
	}
	return ""
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ComputeSyndicationToken computes the deterministic token expected by X's syndication endpoint.
func ComputeSyndicationToken(tweetID string) string {
	trimmed := strings.TrimSpace(tweetID)
	if !isASCIIDigits(trimmed) {
		return fallbackXSyndicationToken
	}
	val, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || val <= 0 || math.IsNaN(val) || math.IsInf(val, 0) {
		return fallbackXSyndicationToken
	}
	num := (val / 1e15) * math.Pi
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	intPart := uint64(math.Floor(num))
	frac := num - float64(intPart)

	var b strings.Builder
	if intPart > 0 {
		b.WriteString(strconv.FormatUint(intPart, 36))
	}
	if frac > 0 {
		for range 12 {
			frac *= 36
			d := int(math.Floor(frac))
			if d < 0 {
				d = 0
			} else if d >= 36 {
				d = 35
			}
			b.WriteByte(digits[d])
			frac -= float64(d)
		}
	}
	tok := strings.ReplaceAll(b.String(), "0", "")
	if tok == "" {
		return fallbackXSyndicationToken
	}
	return tok
}

// FetchXPostImages fetches attached photo URLs for a single X/Twitter status URL.
func FetchXPostImages(ctx context.Context, cfg XPullConfig, postURL string) ([]string, error) {
	tweetID := ExtractTweetID(postURL)
	if tweetID == "" {
		return nil, nil
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultXSyndicationBaseURL
	}
	token := ComputeSyndicationToken(tweetID)
	endpoint := fmt.Sprintf(
		"%s/tweet-result?id=%s&token=%s",
		baseURL,
		url.QueryEscape(tweetID),
		url.QueryEscape(token),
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
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; big-boi/2.0)")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("x syndication lookup HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}

	var parsed xSyndicationResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode x syndication response: %w", err)
	}
	if parsed.TypeName == "TweetTombstone" {
		return nil, nil
	}

	seen := make(map[string]bool)
	var out []string
	addURL := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
			return
		}
		if !seen[trimmed] {
			seen[trimmed] = true
			out = append(out, trimmed)
		}
	}
	for _, md := range parsed.MediaDetails {
		if strings.EqualFold(strings.TrimSpace(md.Type), "photo") {
			addURL(md.MediaURLHTTPS)
		}
	}
	for _, ph := range parsed.Photos {
		addURL(ph.URL)
	}
	return out, nil
}
