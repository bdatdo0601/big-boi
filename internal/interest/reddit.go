package interest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultRedditTokenURL   = "https://www.reddit.com/api/v1/access_token"
	defaultRedditAPIBaseURL = "https://oauth.reddit.com"
	defaultRedditPace       = 250 * time.Millisecond
	redditTokenRefreshGrace = 60 * time.Second
)

var redditSubredditPattern = regexp.MustCompile(`^[A-Za-z0-9_]{2,32}$`)

// RedditConfig configures the official Reddit OAuth2 API client.
type RedditConfig struct {
	ClientID     string
	ClientSecret string
	Username     string
	RefreshToken string
	TokenURL     string
	APIBaseURL   string
	HTTPClient   *http.Client
	RequestPace  time.Duration
	Now          func() time.Time
}

// RedditPost represents one normalized submission returned by oauth.reddit.com.
type RedditPost struct {
	ID            string
	Fullname      string
	Subreddit     string
	Title         string
	Selftext      string
	URL           string
	Permalink     string
	Author        string
	Score         int
	NumComments   int
	CreatedUTC    float64
	Stickied      bool
	Over18        bool
	LinkFlairText string
}

// RedditClient fetches subreddit listings from oauth.reddit.com using OAuth2 Bearer tokens.
type RedditClient struct {
	cfg RedditConfig

	mu          sync.Mutex
	accessToken string
	expiresAt   time.Time
}

// NewRedditClient creates a RedditClient from cfg, applying default endpoints and request pacing.
func NewRedditClient(cfg RedditConfig) *RedditClient {
	if strings.TrimSpace(cfg.TokenURL) == "" {
		cfg.TokenURL = defaultRedditTokenURL
	}
	if strings.TrimSpace(cfg.APIBaseURL) == "" {
		cfg.APIBaseURL = defaultRedditAPIBaseURL
	}
	if cfg.RequestPace == 0 {
		cfg.RequestPace = defaultRedditPace
	} else if cfg.RequestPace < 0 {
		cfg.RequestPace = 0
	}
	return &RedditClient{cfg: cfg}
}

// Configured reports whether Reddit OAuth client credentials are present.
func (c *RedditClient) Configured() bool {
	return c != nil && strings.TrimSpace(c.cfg.ClientID) != "" && strings.TrimSpace(c.cfg.ClientSecret) != ""
}

// RequestPace returns the configured pause duration between consecutive subreddit fetches.
func (c *RedditClient) RequestPace() time.Duration {
	if c == nil || c.cfg.RequestPace < 0 {
		return 0
	}
	return c.cfg.RequestPace
}

// UserAgent returns a Reddit-compliant User-Agent string identifying the app and operator.
func (c *RedditClient) UserAgent() string {
	username := "bigboi"
	if c != nil && strings.TrimSpace(c.cfg.Username) != "" {
		username = strings.TrimPrefix(strings.TrimSpace(c.cfg.Username), "u/")
		username = strings.TrimPrefix(username, "/u/")
	}
	return fmt.Sprintf("macos:big-boi-interest:v2.0 (by /u/%s)", username)
}

func (c *RedditClient) now() time.Time {
	if c != nil && c.cfg.Now != nil {
		return c.cfg.Now().UTC()
	}
	return time.Now().UTC()
}

func (c *RedditClient) httpClient() *http.Client {
	if c != nil && c.cfg.HTTPClient != nil {
		return c.cfg.HTTPClient
	}
	return &http.Client{Timeout: defaultPollTimeout}
}

func (c *RedditClient) tokenURL() string {
	if c != nil && strings.TrimSpace(c.cfg.TokenURL) != "" {
		return strings.TrimRight(strings.TrimSpace(c.cfg.TokenURL), "/")
	}
	return defaultRedditTokenURL
}

func (c *RedditClient) apiBaseURL() string {
	if c != nil && strings.TrimSpace(c.cfg.APIBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(c.cfg.APIBaseURL), "/")
	}
	return defaultRedditAPIBaseURL
}

func (c *RedditClient) invalidateToken() {
	c.mu.Lock()
	c.accessToken = ""
	c.expiresAt = time.Time{}
	c.mu.Unlock()
}

// AccessToken returns a valid OAuth2 Bearer token, refreshing when missing or near expiry.
func (c *RedditClient) AccessToken(ctx context.Context) (string, error) {
	if !c.Configured() {
		return "", errors.New("reddit OAuth is not configured (set BIGBOI_REDDIT_CLIENT_ID and BIGBOI_REDDIT_CLIENT_SECRET)")
	}

	now := c.now()
	c.mu.Lock()
	if c.accessToken != "" && now.Add(redditTokenRefreshGrace).Before(c.expiresAt) {
		tok := c.accessToken
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()

	form := url.Values{}
	if rt := strings.TrimSpace(c.cfg.RefreshToken); rt != "" {
		form.Set("grant_type", "refresh_token")
		form.Set("refresh_token", rt)
	} else {
		form.Set("grant_type", "client_credentials")
	}

	reqCtx, cancel := context.WithTimeout(ctx, defaultPollTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.tokenURL(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(strings.TrimSpace(c.cfg.ClientID), strings.TrimSpace(c.cfg.ClientSecret))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", c.UserAgent())

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("reddit token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("reddit token HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("decode reddit token: %w", err)
	}
	if parsed.Error != "" {
		return "", fmt.Errorf("reddit token error: %s", parsed.Error)
	}
	if strings.TrimSpace(parsed.AccessToken) == "" {
		return "", errors.New("reddit token response missing access_token")
	}

	ttl := time.Duration(parsed.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = time.Hour
	}

	c.mu.Lock()
	c.accessToken = parsed.AccessToken
	c.expiresAt = now.Add(ttl)
	c.mu.Unlock()
	return parsed.AccessToken, nil
}

// FetchSubreddit fetches posts from oauth.reddit.com/r/<subreddit>/<sort>.json.
func (c *RedditClient) FetchSubreddit(ctx context.Context, subreddit, sort, timeframe string, limit int) ([]RedditPost, error) {
	if !c.Configured() {
		return nil, errors.New("reddit OAuth is not configured (set BIGBOI_REDDIT_CLIENT_ID and BIGBOI_REDDIT_CLIENT_SECRET)")
	}
	cleanSub := strings.TrimPrefix(strings.TrimSpace(subreddit), "r/")
	if !redditSubredditPattern.MatchString(cleanSub) {
		return nil, fmt.Errorf("invalid subreddit name %q", subreddit)
	}
	cleanSort := NormalizeRedditSort(sort)
	cleanTF := NormalizeRedditTimeframe(timeframe)
	if limit < 1 {
		limit = 5
	} else if limit > 50 {
		limit = 50
	}

	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	q.Set("raw_json", "1")
	if cleanSort == "top" {
		q.Set("t", cleanTF)
	}
	endpoint := fmt.Sprintf("%s/r/%s/%s.json?%s", c.apiBaseURL(), url.PathEscape(cleanSub), cleanSort, q.Encode())

	for attempt := 0; attempt < 2; attempt++ {
		tok, err := c.AccessToken(ctx)
		if err != nil {
			return nil, err
		}

		reqCtx, cancel := context.WithTimeout(ctx, defaultPollTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
		if err != nil {
			cancel()
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("User-Agent", c.UserAgent())
		req.Header.Set("Accept", "application/json")

		resp, err := c.httpClient().Do(req)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("fetch r/%s: %w", cleanSub, err)
		}

		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			_ = resp.Body.Close()
			cancel()
			c.invalidateToken()
			continue
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			resetHint := formatRateLimitHint(resp.Header)
			_ = resp.Body.Close()
			cancel()
			return nil, fmt.Errorf("r/%s HTTP 429 rate-limited%s", cleanSub, resetHint)
		}

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxFeedBodyBytes))
		_ = resp.Body.Close()
		cancel()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("r/%s HTTP %d", cleanSub, resp.StatusCode)
		}

		return parseRedditListing(body)
	}

	return nil, fmt.Errorf("r/%s failed after token refresh", cleanSub)
}

func parseRedditListing(body []byte) ([]RedditPost, error) {
	var listing struct {
		Data struct {
			Children []struct {
				Data RedditPostRaw `json:"data"`
			} `json:"children"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &listing); err != nil {
		return nil, fmt.Errorf("decode reddit listing: %w", err)
	}
	out := make([]RedditPost, 0, len(listing.Data.Children))
	for _, child := range listing.Data.Children {
		raw := child.Data
		if raw.Stickied || strings.TrimSpace(raw.ID) == "" {
			continue
		}
		out = append(out, RedditPost{
			ID:            strings.TrimSpace(raw.ID),
			Fullname:      strings.TrimSpace(raw.Name),
			Subreddit:     strings.TrimSpace(raw.Subreddit),
			Title:         raw.Title,
			Selftext:      raw.Selftext,
			URL:           strings.TrimSpace(raw.URL),
			Permalink:     strings.TrimSpace(raw.Permalink),
			Author:        strings.TrimSpace(raw.Author),
			Score:         raw.Score,
			NumComments:   raw.NumComments,
			CreatedUTC:    raw.CreatedUTC,
			Stickied:      raw.Stickied,
			Over18:        raw.Over18,
			LinkFlairText: strings.TrimSpace(raw.LinkFlairText),
		})
	}
	return out, nil
}

// RedditPostRaw decodes snake_case Reddit API listing fields.
type RedditPostRaw struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Subreddit     string  `json:"subreddit"`
	Title         string  `json:"title"`
	Selftext      string  `json:"selftext"`
	URL           string  `json:"url"`
	Permalink     string  `json:"permalink"`
	Author        string  `json:"author"`
	Score         int     `json:"score"`
	NumComments   int     `json:"num_comments"`
	CreatedUTC    float64 `json:"created_utc"`
	Stickied      bool    `json:"stickied"`
	Over18        bool    `json:"over_18"`
	LinkFlairText string  `json:"link_flair_text"`
}

// NormalizeSubreddits parses, deduplicates, and validates subreddit names.
func NormalizeSubreddits(raw []string) ([]string, error) {
	seen := make(map[string]bool)
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		fields := strings.FieldsFunc(entry, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '+'
		})
		for _, part := range fields {
			s := strings.TrimSpace(part)
			s = strings.TrimPrefix(s, "/r/")
			s = strings.TrimPrefix(s, "r/")
			s = strings.Trim(s, "/")
			if s == "" {
				continue
			}
			if !redditSubredditPattern.MatchString(s) {
				return nil, fmt.Errorf("invalid subreddit name %q", s)
			}
			lower := strings.ToLower(s)
			if seen[lower] {
				continue
			}
			seen[lower] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("at least one subreddit is required")
	}
	return out, nil
}

// RedditSourceURL returns the canonical display URL for a Reddit subreddit group source.
func RedditSourceURL(subreddits []string) string {
	return "https://www.reddit.com/r/" + strings.Join(subreddits, "+")
}

// NormalizeRedditSort returns a valid Reddit listing sort mode, defaulting to "top".
func NormalizeRedditSort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "hot", "top", "new", "rising":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "top"
	}
}

// NormalizeRedditTimeframe returns a valid Reddit top timeframe, defaulting to "day".
func NormalizeRedditTimeframe(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "hour", "day", "week", "month", "year", "all":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "day"
	}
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
