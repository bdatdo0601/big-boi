package ingest

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // OAuth 1.0a (RFC 5849) requires HMAC-SHA1 per X API specification.
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
)

const (
	defaultXSyndicationBaseURL = "https://cdn.syndication.twimg.com"
	fallbackXSyndicationToken  = "4c2mmul6mnh"
	defaultXAPIBaseURL         = "https://api.x.com"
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

// XTimelinePullRequest holds optional cursor and identity parameters for Fleet plugin_pull.
type XTimelinePullRequest struct {
	Cursor string `json:"cursor,omitempty"`
	Handle string `json:"handle,omitempty"`
	UserID string `json:"userId,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// XTimelinePullResponse is returned to Fleet's plugin_pull poller.
type XTimelinePullResponse struct {
	Cursor string          `json:"cursor"`
	Events []FleetPullItem `json:"events"`
}

// XCachedUser stores a resolved X user ID and canonical username.
type XCachedUser struct {
	UserID   string `json:"userId"`
	Username string `json:"username"`
}

// XUserCache caches resolved X handle -> user ID mappings in memory and optionally on disk.
type XUserCache struct {
	mu    sync.RWMutex
	path  string
	users map[string]XCachedUser
}

// NewXUserCache initializes an XUserCache backed by dataDir/x-user-cache.json when dataDir is non-empty.
func NewXUserCache(dataDir string) *XUserCache {
	cleanDir := strings.TrimSpace(dataDir)
	var cachePath string
	if cleanDir != "" {
		cachePath = filepath.Join(cleanDir, "x-user-cache.json")
	}
	c := &XUserCache{
		path:  cachePath,
		users: make(map[string]XCachedUser),
	}
	if cachePath != "" {
		if raw, err := os.ReadFile(cachePath); err == nil {
			var persisted map[string]XCachedUser
			if json.Unmarshal(raw, &persisted) == nil && persisted != nil {
				for k, v := range persisted {
					cleanKey := strings.ToLower(strings.TrimSpace(k))
					if cleanKey != "" && isASCIIDigits(strings.TrimSpace(v.UserID)) {
						c.users[cleanKey] = XCachedUser{
							UserID:   strings.TrimSpace(v.UserID),
							Username: strings.TrimPrefix(strings.TrimSpace(v.Username), "@"),
						}
					}
				}
			}
		}
	}
	return c
}

// Get returns the cached X user record for key (case-insensitive) when present.
func (c *XUserCache) Get(key string) (XCachedUser, bool) {
	if c == nil {
		return XCachedUser{}, false
	}
	cleanKey := strings.ToLower(strings.TrimSpace(key))
	if cleanKey == "" {
		return XCachedUser{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	u, ok := c.users[cleanKey]
	return u, ok
}

// Set saves an X user mapping in memory and persists it atomically when backed by disk.
func (c *XUserCache) Set(key string, u XCachedUser) {
	if c == nil {
		return
	}
	cleanKey := strings.ToLower(strings.TrimSpace(key))
	cleanID := strings.TrimSpace(u.UserID)
	if cleanKey == "" || !isASCIIDigits(cleanID) {
		return
	}
	entry := XCachedUser{
		UserID:   cleanID,
		Username: strings.TrimPrefix(strings.TrimSpace(u.Username), "@"),
	}
	c.mu.Lock()
	c.users[cleanKey] = entry
	snapshot := make(map[string]XCachedUser, len(c.users))
	for k, v := range c.users {
		snapshot[k] = v
	}
	filePath := c.path
	c.mu.Unlock()

	if filePath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return
	}
	raw, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	tmpPath := filePath + ".tmp"
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmpPath, filePath)
}

// XTimelinePullConfig configures X API v2 own-timeline polling.
type XTimelinePullConfig struct {
	APIBaseURL        string
	Handle            string
	UserID            string
	BearerToken       string
	APIKey            string
	APISecret         string
	AccessToken       string
	AccessTokenSecret string
	UserCache         *XUserCache
	HTTPClient        *http.Client
	Now               func() time.Time
	Nonce             func() string
}

// AuthMode reports "oauth1", "bearer", or "" when no credentials are configured.
func (c XTimelinePullConfig) AuthMode() string {
	if strings.TrimSpace(c.APIKey) != "" &&
		strings.TrimSpace(c.APISecret) != "" &&
		strings.TrimSpace(c.AccessToken) != "" &&
		strings.TrimSpace(c.AccessTokenSecret) != "" {
		return "oauth1"
	}
	if strings.TrimSpace(c.BearerToken) != "" {
		return "bearer"
	}
	return ""
}

type xUserLookupResponse struct {
	Data struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"data"`
}

type xTimelineResponse struct {
	Data     []xTweet `json:"data"`
	Includes struct {
		Media []xMedia `json:"media"`
	} `json:"includes"`
	Meta struct {
		NewestID    string `json:"newest_id"`
		OldestID    string `json:"oldest_id"`
		ResultCount int    `json:"result_count"`
	} `json:"meta"`
}

type xTweet struct {
	ID              string `json:"id"`
	Text            string `json:"text"`
	CreatedAt       string `json:"created_at"`
	InReplyToUserID string `json:"in_reply_to_user_id"`
	ReferencedTweets []struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	} `json:"referenced_tweets"`
	Attachments struct {
		MediaKeys []string `json:"media_keys"`
	} `json:"attachments"`
	Entities  xTweetEntities `json:"entities"`
	NoteTweet *struct {
		Text     string         `json:"text"`
		Entities xTweetEntities `json:"entities"`
	} `json:"note_tweet"`
}

type xTweetEntities struct {
	URLs []xURLEntity `json:"urls"`
}

type xURLEntity struct {
	URL         string `json:"url"`
	ExpandedURL string `json:"expanded_url"`
	UnwoundURL  string `json:"unwound_url"`
}

type xMedia struct {
	MediaKey        string `json:"media_key"`
	Type            string `json:"type"`
	URL             string `json:"url"`
	PreviewImageURL string `json:"preview_image_url"`
	AltText         string `json:"alt_text"`
}

// ExtractXHandle finds an X/Twitter handle in portfolio social profiles if configured.
func ExtractXHandle(profiles []model.Profile) string {
	for _, prof := range profiles {
		network := strings.ToLower(strings.TrimSpace(prof.Network))
		rawURL := strings.TrimSpace(prof.URL)
		var host string
		var parsedURL *url.URL
		if rawURL != "" {
			if u, err := url.Parse(rawURL); err == nil {
				parsedURL = u
				host = strings.ToLower(strings.TrimSpace(u.Host))
			}
		}
		isXHost := host == "x.com" || host == "www.x.com" || host == "mobile.x.com" ||
			host == "twitter.com" || host == "www.twitter.com" || host == "mobile.twitter.com"
		if network != "x" && network != "twitter" && !isXHost {
			continue
		}
		if isXHost && parsedURL != nil {
			parts := strings.Split(strings.Trim(parsedURL.Path, "/"), "/")
			if len(parts) > 0 {
				seg := strings.TrimPrefix(strings.TrimSpace(parts[0]), "@")
				switch strings.ToLower(seg) {
				case "", "i", "home", "search", "explore", "intent", "share":
				default:
					return seg
				}
			}
		}
		if u := strings.TrimPrefix(strings.TrimSpace(prof.Username), "@"); u != "" && (network == "x" || network == "twitter") {
			return u
		}
	}
	return ""
}

// PullXTimeline fetches recent top-level posts newer than req.Cursor from the X API v2 user timeline.
func PullXTimeline(ctx context.Context, cfg XTimelinePullConfig, req XTimelinePullRequest) (XTimelinePullResponse, error) {
	if cfg.AuthMode() == "" {
		return XTimelinePullResponse{Cursor: req.Cursor, Events: []FleetPullItem{}}, nil
	}

	baseURL := strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/")
	if baseURL == "" {
		baseURL = defaultXAPIBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}

	userID, username, resolved, err := resolveXUser(ctx, cfg, req, baseURL, client)
	if err != nil {
		return XTimelinePullResponse{}, err
	}
	if !resolved || userID == "" {
		return XTimelinePullResponse{Cursor: req.Cursor, Events: []FleetPullItem{}}, nil
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 20
	} else if limit < 5 {
		limit = 5
	} else if limit > 100 {
		limit = 100
	}

	q := url.Values{}
	q.Set("exclude", "retweets,replies")
	q.Set("max_results", strconv.Itoa(limit))
	cursor := strings.TrimSpace(req.Cursor)
	if isASCIIDigits(cursor) {
		q.Set("since_id", cursor)
	}
	q.Set("tweet.fields", "created_at,entities,attachments,referenced_tweets,note_tweet,in_reply_to_user_id")
	q.Set("expansions", "attachments.media_keys")
	q.Set("media.fields", "type,url,preview_image_url,alt_text")

	endpoint := fmt.Sprintf("%s/2/users/%s/tweets?%s", baseURL, url.PathEscape(userID), q.Encode())
	var parsed xTimelineResponse
	if err := doXAPIGet(ctx, cfg, client, endpoint, &parsed); err != nil {
		return XTimelinePullResponse{}, err
	}

	mediaByKey := make(map[string]xMedia, len(parsed.Includes.Media))
	for _, m := range parsed.Includes.Media {
		if m.MediaKey != "" {
			mediaByKey[m.MediaKey] = m
		}
	}

	nextCursor := cursor
	if isASCIIDigits(parsed.Meta.NewestID) && (!isASCIIDigits(nextCursor) || compareNumericID(parsed.Meta.NewestID, nextCursor) > 0) {
		nextCursor = parsed.Meta.NewestID
	}

	items := make([]FleetPullItem, 0, len(parsed.Data))
	for _, tw := range parsed.Data {
		twID := strings.TrimSpace(tw.ID)
		if twID == "" {
			continue
		}
		if isASCIIDigits(twID) && (!isASCIIDigits(nextCursor) || compareNumericID(twID, nextCursor) > 0) {
			nextCursor = twID
		}
		if isASCIIDigits(cursor) && isASCIIDigits(twID) && compareNumericID(twID, cursor) <= 0 {
			continue
		}
		if !isTopLevelXTweet(tw) {
			continue
		}
		items = append(items, toXFleetPullItem(tw, username, mediaByKey))
	}

	return XTimelinePullResponse{
		Cursor: nextCursor,
		Events: items,
	}, nil
}

func resolveXUser(
	ctx context.Context,
	cfg XTimelinePullConfig,
	req XTimelinePullRequest,
	baseURL string,
	client *http.Client,
) (userID, username string, ok bool, err error) {
	handle := strings.TrimPrefix(strings.TrimSpace(cmp.Or(req.Handle, cfg.Handle)), "@")
	explicitID := strings.TrimSpace(cmp.Or(req.UserID, cfg.UserID))
	if explicitID != "" {
		if !isASCIIDigits(explicitID) {
			return "", "", false, fmt.Errorf("invalid X user ID %q: must be numeric", explicitID)
		}
		if handle == "" && cfg.UserCache != nil {
			if cached, found := cfg.UserCache.Get("id:" + explicitID); found && cached.Username != "" {
				handle = cached.Username
			}
		}
		return explicitID, handle, true, nil
	}

	cacheKey := strings.ToLower(handle)
	if cacheKey == "" && cfg.AuthMode() == "oauth1" {
		cacheKey = "me"
	}
	if cfg.UserCache != nil && cacheKey != "" {
		if cached, found := cfg.UserCache.Get(cacheKey); found && isASCIIDigits(cached.UserID) {
			return cached.UserID, cmp.Or(cached.Username, handle), true, nil
		}
	}

	var lookupURL string
	switch {
	case cfg.AuthMode() == "oauth1" && handle == "":
		lookupURL = baseURL + "/2/users/me"
	case handle != "":
		lookupURL = fmt.Sprintf("%s/2/users/by/username/%s", baseURL, url.PathEscape(handle))
	default:
		return "", "", false, nil
	}

	var resp xUserLookupResponse
	if err := doXAPIGet(ctx, cfg, client, lookupURL, &resp); err != nil {
		return "", "", false, err
	}
	resolvedID := strings.TrimSpace(resp.Data.ID)
	resolvedHandle := strings.TrimPrefix(strings.TrimSpace(cmp.Or(resp.Data.Username, handle)), "@")
	if !isASCIIDigits(resolvedID) {
		return "", "", false, fmt.Errorf("x user lookup returned invalid user id %q", resp.Data.ID)
	}

	if cfg.UserCache != nil {
		entry := XCachedUser{UserID: resolvedID, Username: resolvedHandle}
		if cacheKey != "" {
			cfg.UserCache.Set(cacheKey, entry)
		}
		if resolvedHandle != "" {
			cfg.UserCache.Set(strings.ToLower(resolvedHandle), entry)
		}
		cfg.UserCache.Set("id:"+resolvedID, entry)
	}
	return resolvedID, resolvedHandle, true, nil
}

func doXAPIGet(ctx context.Context, cfg XTimelinePullConfig, client *http.Client, endpoint string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "big-boi/2.0 (x-timeline-sync; https://datbdo.com)")

	switch cfg.AuthMode() {
	case "oauth1":
		now := time.Now().UTC()
		if cfg.Now != nil {
			now = cfg.Now().UTC()
		}
		var nonce string
		if cfg.Nonce != nil {
			nonce = cfg.Nonce()
		}
		if nonce == "" {
			var rnd [16]byte
			_, _ = rand.Read(rnd[:])
			nonce = hex.EncodeToString(rnd[:])
		}
		authHeader, err := signOAuth1Header(http.MethodGet, endpoint, cfg, now, nonce)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", authHeader)
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.BearerToken))
	default:
		return fmt.Errorf("x API credentials not configured")
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("x API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
		return fmt.Errorf("decode x API response: %w", err)
	}
	return nil
}

func signOAuth1Header(method, rawURL string, cfg XTimelinePullConfig, now time.Time, nonce string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	basePath := u.Path
	if basePath == "" {
		basePath = "/"
	}
	baseURL := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + basePath

	oauthParams := map[string]string{
		"oauth_consumer_key":     strings.TrimSpace(cfg.APIKey),
		"oauth_nonce":            nonce,
		"oauth_signature_method": "HMAC-SHA1",
		"oauth_timestamp":        strconv.FormatInt(now.Unix(), 10),
		"oauth_token":            strings.TrimSpace(cfg.AccessToken),
		"oauth_version":          "1.0",
	}

	type kvPair struct {
		k string
		v string
	}
	pairs := make([]kvPair, 0, len(oauthParams)+len(u.Query()))
	for k, v := range oauthParams {
		pairs = append(pairs, kvPair{k: oauthPercentEncode(k), v: oauthPercentEncode(v)})
	}
	for k, vals := range u.Query() {
		for _, v := range vals {
			pairs = append(pairs, kvPair{k: oauthPercentEncode(k), v: oauthPercentEncode(v)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].k != pairs[j].k {
			return pairs[i].k < pairs[j].k
		}
		return pairs[i].v < pairs[j].v
	})

	paramParts := make([]string, len(pairs))
	for i, p := range pairs {
		paramParts[i] = p.k + "=" + p.v
	}
	paramString := strings.Join(paramParts, "&")
	baseString := strings.ToUpper(method) + "&" + oauthPercentEncode(baseURL) + "&" + oauthPercentEncode(paramString)
	signingKey := oauthPercentEncode(strings.TrimSpace(cfg.APISecret)) + "&" + oauthPercentEncode(strings.TrimSpace(cfg.AccessTokenSecret))

	mac := hmac.New(sha1.New, []byte(signingKey))
	_, _ = mac.Write([]byte(baseString))
	oauthParams["oauth_signature"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))

	headerKeys := make([]string, 0, len(oauthParams))
	for k := range oauthParams {
		headerKeys = append(headerKeys, k)
	}
	sort.Strings(headerKeys)

	headerParts := make([]string, len(headerKeys))
	for i, k := range headerKeys {
		headerParts[i] = fmt.Sprintf(`%s="%s"`, oauthPercentEncode(k), oauthPercentEncode(oauthParams[k]))
	}
	return "OAuth " + strings.Join(headerParts, ", "), nil
}

func oauthPercentEncode(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	const hexDigits = "0123456789ABCDEF"
	for i := 0; i < len(s); i++ {
		c := s[i]
		isUnreserved := (c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '-' || c == '.' || c == '_' || c == '~'
		if isUnreserved {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0F])
		}
	}
	return b.String()
}

func isTopLevelXTweet(tw xTweet) bool {
	if strings.TrimSpace(tw.InReplyToUserID) != "" {
		return false
	}
	for _, ref := range tw.ReferencedTweets {
		switch strings.ToLower(strings.TrimSpace(ref.Type)) {
		case "retweeted", "replied_to":
			return false
		}
	}
	return true
}

func compareNumericID(a, b string) int {
	ca := strings.TrimLeft(strings.TrimSpace(a), "0")
	cb := strings.TrimLeft(strings.TrimSpace(b), "0")
	if ca == "" {
		ca = "0"
	}
	if cb == "" {
		cb = "0"
	}
	if len(ca) != len(cb) {
		if len(ca) < len(cb) {
			return -1
		}
		return 1
	}
	return strings.Compare(ca, cb)
}

func normalizeXTweetText(tw xTweet) string {
	rawText := tw.Text
	entities := tw.Entities
	if tw.NoteTweet != nil && strings.TrimSpace(tw.NoteTweet.Text) != "" {
		rawText = tw.NoteTweet.Text
		if len(tw.NoteTweet.Entities.URLs) > 0 {
			entities = tw.NoteTweet.Entities
		}
	}

	out := rawText
	for _, u := range entities.URLs {
		short := strings.TrimSpace(u.URL)
		if short == "" {
			continue
		}
		expanded := strings.TrimSpace(cmp.Or(u.UnwoundURL, u.ExpandedURL))
		if isOwnXMediaURL(tw.ID, cmp.Or(u.ExpandedURL, expanded)) {
			out = strings.ReplaceAll(out, short, "")
			continue
		}
		if expanded != "" {
			out = strings.ReplaceAll(out, short, expanded)
		}
	}
	out = html.UnescapeString(out)
	return strings.TrimSpace(out)
}

func isOwnXMediaURL(tweetID, rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Host))
	if host == "pic.x.com" || host == "pic.twitter.com" {
		return true
	}
	if tweetID != "" && (host == "x.com" || host == "www.x.com" || host == "twitter.com" || host == "www.twitter.com") {
		p := strings.ToLower(u.Path)
		if strings.Contains(p, "/status/"+strings.ToLower(tweetID)+"/photo/") ||
			strings.Contains(p, "/status/"+strings.ToLower(tweetID)+"/video/") {
			return true
		}
	}
	return false
}

func toXFleetPullItem(tw xTweet, username string, mediaByKey map[string]xMedia) FleetPullItem {
	handle := strings.TrimPrefix(strings.TrimSpace(username), "@")
	postURL := fmt.Sprintf("https://x.com/i/web/status/%s", url.PathEscape(tw.ID))
	if handle != "" {
		postURL = fmt.Sprintf("https://x.com/%s/status/%s", url.PathEscape(handle), url.PathEscape(tw.ID))
	}

	text := normalizeXTweetText(tw)
	title := strings.Join(strings.Fields(text), " ")
	if title == "" {
		if handle != "" {
			title = "X post by @" + handle
		} else {
			title = "X post"
		}
	}
	if len(title) > 120 {
		title = strings.TrimSpace(title[:117]) + "..."
	}

	tsStr := ""
	if rawTS := strings.TrimSpace(tw.CreatedAt); rawTS != "" {
		if ts, err := time.Parse(time.RFC3339Nano, rawTS); err == nil {
			tsStr = ts.UTC().Format(time.RFC3339)
		} else if ts, err := time.Parse(time.RFC3339, rawTS); err == nil {
			tsStr = ts.UTC().Format(time.RFC3339)
		}
	}

	var images []string
	seenImg := make(map[string]bool)
	for _, key := range tw.Attachments.MediaKeys {
		m, ok := mediaByKey[key]
		if !ok || !strings.EqualFold(strings.TrimSpace(m.Type), "photo") {
			continue
		}
		imgURL := strings.TrimSpace(m.URL)
		if !strings.HasPrefix(imgURL, "http://") && !strings.HasPrefix(imgURL, "https://") {
			continue
		}
		if !seenImg[imgURL] {
			seenImg[imgURL] = true
			images = append(images, imgURL)
		}
	}

	payload := map[string]any{
		"tweet_id": tw.ID,
		"handle":   handle,
		"text":     text,
		"url":      postURL,
	}
	if tsStr != "" {
		payload["timestamp"] = tsStr
	}
	if len(images) > 0 {
		payload["images"] = images
	}

	return FleetPullItem{
		Type:       "x.post",
		DedupeKey:  "x:" + tw.ID,
		ExternalID: tw.ID,
		EventType:  "x.post",
		Source:     "x",
		Title:      title,
		Summary:    text,
		Body:       text,
		URL:        postURL,
		Actor:      handle,
		Timestamp:  tsStr,
		Payload:    payload,
	}
}
