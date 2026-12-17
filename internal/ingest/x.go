package ingest

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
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
	defaultXAuthorizeURL       = "https://x.com/i/oauth2/authorize"
	// XOAuth2Scopes requests read-only timeline, profile, and refresh-token scopes for X API v2.
	XOAuth2Scopes     = "tweet.read users.read offline.access"
	xSnowflakeEpochMs = int64(1288834974657)
)

// XPullConfig configures public X/Twitter post media lookup.
type XPullConfig struct {
	BaseURL    string
	HTTPClient *http.Client
}

type xSyndicationBindingValue struct {
	Type        string `json:"type"`
	StringValue string `json:"string_value"`
	ImageValue  struct {
		URL string `json:"url"`
	} `json:"image_value"`
}

type xSyndicationCard struct {
	Name          string                              `json:"name"`
	URL           string                              `json:"url"`
	BindingValues map[string]xSyndicationBindingValue `json:"binding_values"`
}

type xSyndicationQuotedTweet struct {
	IDStr     string `json:"id_str"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
	User      struct {
		Name       string `json:"name"`
		ScreenName string `json:"screen_name"`
	} `json:"user"`
}

type xSyndicationResult struct {
	TypeName          string `json:"__typename"`
	FavoriteCount     int    `json:"favorite_count"`
	ConversationCount int    `json:"conversation_count"`
	RetweetCount      int    `json:"retweet_count"`
	QuoteCount        int    `json:"quote_count"`
	BookmarkCount     int    `json:"bookmark_count"`
	Views             *struct {
		Count string `json:"count"`
	} `json:"views"`
	Lang     string `json:"lang"`
	IsEdited bool   `json:"isEdited"`
	User     struct {
		Name                 string `json:"name"`
		ScreenName           string `json:"screen_name"`
		ProfileImageURLHTTPS string `json:"profile_image_url_https"`
		Verified             bool   `json:"verified"`
		IsBlueVerified       bool   `json:"is_blue_verified"`
	} `json:"user"`
	MediaDetails []struct {
		Type          string `json:"type"`
		MediaURLHTTPS string `json:"media_url_https"`
		ExtAltText    string `json:"ext_alt_text"`
	} `json:"mediaDetails"`
	Photos []struct {
		URL string `json:"url"`
	} `json:"photos"`
	Card        *xSyndicationCard        `json:"card"`
	QuotedTweet *xSyndicationQuotedTweet `json:"quoted_tweet"`
}

// XPostDetails contains extracted media URLs and rich social metadata for an X post.
type XPostDetails struct {
	ImageURLs []string
	Meta      *model.SocialMeta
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

// DecodeXSnowflakeTimestamp decodes an X/Twitter Snowflake status ID into its UTC creation time.
func DecodeXSnowflakeTimestamp(tweetID string) (time.Time, bool) {
	trimmed := strings.TrimSpace(tweetID)
	if !isASCIIDigits(trimmed) {
		return time.Time{}, false
	}
	val, err := strconv.ParseUint(trimmed, 10, 64)
	if err != nil || val < (1<<22) {
		return time.Time{}, false
	}
	ms := int64(val>>22) + xSnowflakeEpochMs
	ts := time.UnixMilli(ms).UTC()
	minTS := time.Date(2011, 1, 1, 0, 0, 0, 0, time.UTC)
	maxTS := time.Now().UTC().Add(24 * time.Hour)
	if ts.Before(minTS) || ts.After(maxTS) {
		return time.Time{}, false
	}
	return ts, true
}

// ExtractXTweetTimestamp extracts and decodes the creation time from an x.com or twitter.com status URL.
func ExtractXTweetTimestamp(postURL string) (time.Time, bool) {
	tweetID := ExtractTweetID(postURL)
	if tweetID == "" {
		return time.Time{}, false
	}
	return DecodeXSnowflakeTimestamp(tweetID)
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
	details, err := FetchXPostDetails(ctx, cfg, postURL)
	if err != nil || details == nil {
		return nil, err
	}
	return details.ImageURLs, nil
}

// FetchXPostDetails fetches attached photo URLs, reaction counts, author info, link cards,
// and quoted tweets for a single X/Twitter status URL.
func FetchXPostDetails(ctx context.Context, cfg XPullConfig, postURL string) (*XPostDetails, error) {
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
	var alts []string
	hasAnyAlt := false
	addURL := func(raw, alt string) {
		trimmed := strings.TrimSpace(raw)
		if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
			return
		}
		if !seen[trimmed] {
			seen[trimmed] = true
			out = append(out, trimmed)
			cleanAlt := strings.TrimSpace(alt)
			if cleanAlt != "" {
				hasAnyAlt = true
			}
			alts = append(alts, cleanAlt)
		}
	}
	for _, md := range parsed.MediaDetails {
		if strings.EqualFold(strings.TrimSpace(md.Type), "photo") {
			addURL(md.MediaURLHTTPS, md.ExtAltText)
		}
	}
	for _, ph := range parsed.Photos {
		addURL(ph.URL, "")
	}

	views := 0
	if parsed.Views != nil {
		if v, vErr := strconv.Atoi(strings.TrimSpace(parsed.Views.Count)); vErr == nil && v > 0 {
			views = v
		}
	}
	meta := &model.SocialMeta{
		AuthorName:      strings.TrimSpace(parsed.User.Name),
		AuthorHandle:    strings.TrimPrefix(strings.TrimSpace(parsed.User.ScreenName), "@"),
		AuthorAvatarURL: strings.TrimSpace(parsed.User.ProfileImageURLHTTPS),
		Verified:        parsed.User.Verified || parsed.User.IsBlueVerified,
		Likes:           max(0, parsed.FavoriteCount),
		Reposts:         max(0, parsed.RetweetCount),
		Replies:         max(0, parsed.ConversationCount),
		Quotes:          max(0, parsed.QuoteCount),
		Bookmarks:       max(0, parsed.BookmarkCount),
		Views:           views,
		Language:        strings.TrimSpace(parsed.Lang),
		Edited:          parsed.IsEdited,
		LinkCard:        extractXLinkCard(parsed.Card),
		Quote:           extractXQuotedTweet(parsed.QuotedTweet),
		SyncedAt:        time.Now().UTC().Format(time.RFC3339),
	}
	if hasAnyAlt {
		meta.MediaAlts = alts
	}
	return &XPostDetails{
		ImageURLs: out,
		Meta:      meta,
	}, nil
}

func extractXLinkCard(card *xSyndicationCard) *model.SocialLinkCard {
	if card == nil {
		return nil
	}
	bindingStr := func(keys ...string) string {
		for _, k := range keys {
			if bv, ok := card.BindingValues[k]; ok {
				if v := strings.TrimSpace(bv.StringValue); v != "" {
					return v
				}
			}
		}
		return ""
	}
	bindingImg := func(keys ...string) string {
		for _, k := range keys {
			if bv, ok := card.BindingValues[k]; ok {
				if v := strings.TrimSpace(bv.ImageValue.URL); v != "" && (strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://")) {
					return v
				}
			}
		}
		return ""
	}

	targetURL := cmp.Or(bindingStr("card_url"), strings.TrimSpace(card.URL))
	if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
		return nil
	}
	title := bindingStr("title")
	desc := bindingStr("description")
	domain := bindingStr("domain", "vanity_url")
	if domain == "" {
		if u, err := url.Parse(targetURL); err == nil {
			domain = strings.TrimPrefix(strings.ToLower(u.Host), "www.")
		}
	}
	imgURL := bindingImg(
		"summary_photo_image_large",
		"photo_image_full_size_large",
		"thumbnail_image_large",
		"summary_photo_image",
		"thumbnail_image",
		"summary_photo_image_original",
	)
	if title == "" && desc == "" && domain == "" {
		return nil
	}
	return &model.SocialLinkCard{
		URL:         targetURL,
		Title:       title,
		Description: desc,
		Domain:      domain,
		ImageURL:    imgURL,
	}
}

func extractXQuotedTweet(qt *xSyndicationQuotedTweet) *model.SocialQuote {
	if qt == nil {
		return nil
	}
	text := strings.TrimSpace(html.UnescapeString(qt.Text))
	handle := strings.TrimPrefix(strings.TrimSpace(qt.User.ScreenName), "@")
	name := strings.TrimSpace(qt.User.Name)
	idStr := strings.TrimSpace(qt.IDStr)
	if text == "" && handle == "" && name == "" {
		return nil
	}
	qtURL := ""
	if idStr != "" {
		if handle != "" {
			qtURL = fmt.Sprintf("https://x.com/%s/status/%s", url.PathEscape(handle), url.PathEscape(idStr))
		} else {
			qtURL = fmt.Sprintf("https://x.com/i/web/status/%s", url.PathEscape(idStr))
		}
	}
	return &model.SocialQuote{
		AuthorName:   name,
		AuthorHandle: handle,
		Text:         text,
		URL:          qtURL,
		CreatedAt:    strings.TrimSpace(qt.CreatedAt),
	}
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

// XOAuth2Token stores X OAuth 2.0 PKCE user tokens and optional resolved identity.
type XOAuth2Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Scope        string    `json:"scope,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
	UserID       string    `json:"user_id,omitempty"`
	Username     string    `json:"username,omitempty"`
	UpdatedAt    time.Time `json:"updated_at,omitempty"`
}

// XOAuth2TokenStore persists X OAuth 2.0 tokens and serializes single-use refresh rotations.
type XOAuth2TokenStore struct {
	mu        sync.RWMutex
	refreshMu sync.Mutex
	path      string
	token     XOAuth2Token
}

// NewXOAuth2TokenStore initializes an XOAuth2TokenStore backed by dataDir/x-oauth2-token.json when dataDir is non-empty.
func NewXOAuth2TokenStore(dataDir string) *XOAuth2TokenStore {
	cleanDir := strings.TrimSpace(dataDir)
	var tokenPath string
	if cleanDir != "" {
		tokenPath = filepath.Join(cleanDir, "x-oauth2-token.json")
	}
	s := &XOAuth2TokenStore{path: tokenPath}
	if tokenPath != "" {
		if raw, err := os.ReadFile(tokenPath); err == nil {
			var persisted XOAuth2Token
			if json.Unmarshal(raw, &persisted) == nil {
				persisted.AccessToken = strings.TrimSpace(persisted.AccessToken)
				persisted.RefreshToken = strings.TrimSpace(persisted.RefreshToken)
				persisted.UserID = strings.TrimSpace(persisted.UserID)
				persisted.Username = strings.TrimPrefix(strings.TrimSpace(persisted.Username), "@")
				if persisted.AccessToken != "" || persisted.RefreshToken != "" {
					s.token = persisted
				}
			}
		}
	}
	return s
}

// Get returns the stored OAuth 2.0 token when either access or refresh token is present.
func (s *XOAuth2TokenStore) Get() (XOAuth2Token, bool) {
	if s == nil {
		return XOAuth2Token{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.token.AccessToken == "" && s.token.RefreshToken == "" {
		return XOAuth2Token{}, false
	}
	return s.token, true
}

// Save stores tok in memory and writes it atomically to disk when backed by a file path.
func (s *XOAuth2TokenStore) Save(tok XOAuth2Token) error {
	if s == nil {
		return nil
	}
	clean := XOAuth2Token{
		AccessToken:  strings.TrimSpace(tok.AccessToken),
		RefreshToken: strings.TrimSpace(tok.RefreshToken),
		TokenType:    strings.TrimSpace(tok.TokenType),
		Scope:        strings.TrimSpace(tok.Scope),
		ExpiresAt:    tok.ExpiresAt.UTC(),
		UserID:       strings.TrimSpace(tok.UserID),
		Username:     strings.TrimPrefix(strings.TrimSpace(tok.Username), "@"),
		UpdatedAt:    time.Now().UTC(),
	}
	s.mu.Lock()
	s.token = clean
	filePath := s.path
	s.mu.Unlock()

	if filePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(clean, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmpPath := filePath + ".tmp"
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpPath, filePath)
}

// Clear removes the stored OAuth 2.0 token from memory and disk.
func (s *XOAuth2TokenStore) Clear() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.token = XOAuth2Token{}
	filePath := s.path
	s.mu.Unlock()

	if filePath == "" {
		return nil
	}
	if err := os.Remove(filePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// XTimelinePullConfig configures X API v2 own-timeline polling.
type XTimelinePullConfig struct {
	APIBaseURL   string
	AuthorizeURL string
	Handle       string
	UserID       string
	BearerToken  string
	ClientID     string
	ClientSecret string
	RedirectURI  string
	TokenStore   *XOAuth2TokenStore
	UserCache    *XUserCache
	HTTPClient   *http.Client
	Now          func() time.Time
}

// OAuthConfigured reports whether an X OAuth 2.0 Client ID is configured.
func (c XTimelinePullConfig) OAuthConfigured() bool {
	return strings.TrimSpace(c.ClientID) != ""
}

// OAuthConnected reports whether OAuth 2.0 is configured and a user token is stored.
func (c XTimelinePullConfig) OAuthConnected() bool {
	if !c.OAuthConfigured() || c.TokenStore == nil {
		return false
	}
	_, ok := c.TokenStore.Get()
	return ok
}

// AuthMode reports "oauth2", "bearer", "oauth2_unconnected", or "" when unconfigured.
func (c XTimelinePullConfig) AuthMode() string {
	if c.OAuthConnected() {
		return "oauth2"
	}
	if strings.TrimSpace(c.BearerToken) != "" {
		return "bearer"
	}
	if c.OAuthConfigured() {
		return "oauth2_unconnected"
	}
	return ""
}

type xOAuthTokenResponse struct {
	TokenType        string `json:"token_type"`
	ExpiresIn        int64  `json:"expires_in"`
	AccessToken      string `json:"access_token"`
	Scope            string `json:"scope"`
	RefreshToken     string `json:"refresh_token"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// BuildXOAuth2AuthorizeURL constructs the X OAuth 2.0 PKCE authorization URL.
func BuildXOAuth2AuthorizeURL(cfg XTimelinePullConfig, redirectURI, state, codeChallenge string) (string, error) {
	clientID := strings.TrimSpace(cfg.ClientID)
	if clientID == "" {
		return "", errors.New("x OAuth 2.0 client ID is required")
	}
	cleanRedirect := strings.TrimSpace(redirectURI)
	if cleanRedirect == "" {
		cleanRedirect = strings.TrimSpace(cfg.RedirectURI)
	}
	if cleanRedirect == "" {
		return "", errors.New("x OAuth 2.0 redirect URI is required")
	}
	authURL := strings.TrimRight(strings.TrimSpace(cfg.AuthorizeURL), "/")
	if authURL == "" {
		authURL = defaultXAuthorizeURL
	}
	u, err := url.Parse(authURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", cleanRedirect)
	q.Set("scope", XOAuth2Scopes)
	q.Set("state", state)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	return u.String(), nil
}

// ExchangeXOAuth2Code exchanges an X OAuth 2.0 authorization code and PKCE verifier for access/refresh tokens.
func ExchangeXOAuth2Code(ctx context.Context, cfg XTimelinePullConfig, code, redirectURI, codeVerifier string) (XOAuth2Token, error) {
	cleanRedirect := strings.TrimSpace(redirectURI)
	if cleanRedirect == "" {
		cleanRedirect = strings.TrimSpace(cfg.RedirectURI)
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {strings.TrimSpace(code)},
		"redirect_uri":  {cleanRedirect},
		"code_verifier": {strings.TrimSpace(codeVerifier)},
	}
	return postXOAuth2Token(ctx, cfg, form)
}

// RefreshXOAuth2Token exchanges a single-use X refresh token for fresh access and refresh tokens.
func RefreshXOAuth2Token(ctx context.Context, cfg XTimelinePullConfig, refreshToken string) (XOAuth2Token, error) {
	cleanRefresh := strings.TrimSpace(refreshToken)
	if cleanRefresh == "" {
		return XOAuth2Token{}, errors.New("x refresh_token is empty")
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {cleanRefresh},
	}
	tok, err := postXOAuth2Token(ctx, cfg, form)
	if err != nil {
		return XOAuth2Token{}, err
	}
	if tok.RefreshToken == "" {
		tok.RefreshToken = cleanRefresh
	}
	return tok, nil
}

func postXOAuth2Token(ctx context.Context, cfg XTimelinePullConfig, form url.Values) (XOAuth2Token, error) {
	clientID := strings.TrimSpace(cfg.ClientID)
	if clientID == "" {
		return XOAuth2Token{}, errors.New("x OAuth 2.0 client ID is required")
	}
	clientSecret := strings.TrimSpace(cfg.ClientSecret)
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/")
	if baseURL == "" {
		baseURL = defaultXAPIBaseURL
	}
	if clientSecret == "" {
		form.Set("client_id", clientID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/2/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return XOAuth2Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if clientSecret != "" {
		creds := base64.StdEncoding.EncodeToString([]byte(clientID + ":" + clientSecret))
		req.Header.Set("Authorization", "Basic "+creds)
	}

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return XOAuth2Token{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return XOAuth2Token{}, err
	}
	var parsed xOAuthTokenResponse
	_ = json.Unmarshal(bodyBytes, &parsed)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := strings.TrimSpace(cmp.Or(parsed.ErrorDescription, parsed.Error, string(bodyBytes)))
		return XOAuth2Token{}, fmt.Errorf("x OAuth2 token HTTP %d: %s", resp.StatusCode, detail)
	}
	if strings.TrimSpace(parsed.AccessToken) == "" {
		return XOAuth2Token{}, errors.New("x OAuth2 token response missing access_token")
	}
	now := time.Now().UTC()
	if cfg.Now != nil {
		now = cfg.Now().UTC()
	}
	var expiresAt time.Time
	if parsed.ExpiresIn > 0 {
		expiresAt = now.Add(time.Duration(parsed.ExpiresIn) * time.Second)
	}
	return XOAuth2Token{
		AccessToken:  strings.TrimSpace(parsed.AccessToken),
		RefreshToken: strings.TrimSpace(parsed.RefreshToken),
		TokenType:    strings.TrimSpace(parsed.TokenType),
		Scope:        strings.TrimSpace(parsed.Scope),
		ExpiresAt:    expiresAt,
	}, nil
}

// FetchXOAuth2Me fetches the authenticated X user's ID and username using an OAuth 2.0 user access token.
func FetchXOAuth2Me(ctx context.Context, cfg XTimelinePullConfig, accessToken string) (XCachedUser, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/")
	if baseURL == "" {
		baseURL = defaultXAPIBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/2/users/me", nil)
	if err != nil {
		return XCachedUser{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(accessToken))

	resp, err := client.Do(req)
	if err != nil {
		return XCachedUser{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return XCachedUser{}, fmt.Errorf("x /2/users/me HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}
	var parsed xUserLookupResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&parsed); err != nil {
		return XCachedUser{}, fmt.Errorf("decode x /2/users/me response: %w", err)
	}
	uid := strings.TrimSpace(parsed.Data.ID)
	if !isASCIIDigits(uid) {
		return XCachedUser{}, fmt.Errorf("x /2/users/me returned invalid user id %q", parsed.Data.ID)
	}
	return XCachedUser{
		UserID:   uid,
		Username: strings.TrimPrefix(strings.TrimSpace(parsed.Data.Username), "@"),
	}, nil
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

type xTweetPublicMetrics struct {
	RetweetCount    int `json:"retweet_count"`
	ReplyCount      int `json:"reply_count"`
	LikeCount       int `json:"like_count"`
	QuoteCount      int `json:"quote_count"`
	BookmarkCount   int `json:"bookmark_count"`
	ImpressionCount int `json:"impression_count"`
}

type xTweet struct {
	ID              string `json:"id"`
	Text            string `json:"text"`
	CreatedAt       string `json:"created_at"`
	Lang            string `json:"lang"`
	InReplyToUserID string `json:"in_reply_to_user_id"`
	PublicMetrics   *xTweetPublicMetrics `json:"public_metrics"`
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
	mode := cfg.AuthMode()
	if mode == "" || mode == "oauth2_unconnected" {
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
	q.Set("tweet.fields", "created_at,entities,attachments,referenced_tweets,note_tweet,in_reply_to_user_id,public_metrics,lang")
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

	if cfg.OAuthConnected() {
		if tok, ok := cfg.TokenStore.Get(); ok && isASCIIDigits(tok.UserID) {
			if handle == "" || strings.EqualFold(handle, tok.Username) {
				return tok.UserID, cmp.Or(tok.Username, handle), true, nil
			}
		}
	}

	cacheKey := strings.ToLower(handle)
	if cacheKey == "" && cfg.AuthMode() == "oauth2" {
		cacheKey = "me"
	}
	if cfg.UserCache != nil && cacheKey != "" {
		if cached, found := cfg.UserCache.Get(cacheKey); found && isASCIIDigits(cached.UserID) {
			return cached.UserID, cmp.Or(cached.Username, handle), true, nil
		}
	}

	var lookupURL string
	switch {
	case cfg.AuthMode() == "oauth2" && handle == "":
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
	if cfg.OAuthConnected() && handle == "" {
		if tok, ok := cfg.TokenStore.Get(); ok && (tok.UserID == "" || tok.Username == "") {
			tok.UserID = resolvedID
			tok.Username = resolvedHandle
			_ = cfg.TokenStore.Save(tok)
		}
	}
	return resolvedID, resolvedHandle, true, nil
}

func resolveXBearerToken(ctx context.Context, cfg XTimelinePullConfig, forceRefresh bool, failedToken string) (string, bool, error) {
	if cfg.OAuthConnected() {
		cfg.TokenStore.refreshMu.Lock()
		defer cfg.TokenStore.refreshMu.Unlock()

		tok, ok := cfg.TokenStore.Get()
		if !ok {
			return "", false, errors.New("x OAuth 2.0 token not found")
		}
		now := time.Now().UTC()
		if cfg.Now != nil {
			now = cfg.Now().UTC()
		}
		expiring := !tok.ExpiresAt.IsZero() && !now.Add(2*time.Minute).Before(tok.ExpiresAt)
		needRefresh := tok.AccessToken == "" || expiring || (forceRefresh && tok.AccessToken == failedToken)
		if needRefresh {
			if tok.RefreshToken == "" {
				return "", true, errors.New("x OAuth 2.0 access token expired and no refresh_token is stored; reconnect X in Studio")
			}
			refreshed, err := RefreshXOAuth2Token(ctx, cfg, tok.RefreshToken)
			if err != nil {
				return "", true, err
			}
			refreshed.UserID = cmp.Or(refreshed.UserID, tok.UserID)
			refreshed.Username = cmp.Or(refreshed.Username, tok.Username)
			if err := cfg.TokenStore.Save(refreshed); err != nil {
				return "", true, err
			}
			return refreshed.AccessToken, true, nil
		}
		return tok.AccessToken, true, nil
	}
	if bearer := strings.TrimSpace(cfg.BearerToken); bearer != "" {
		return bearer, false, nil
	}
	return "", false, errors.New("x API credentials not configured")
}

func doXAPIGet(ctx context.Context, cfg XTimelinePullConfig, client *http.Client, endpoint string, out any) error {
	token, isOAuth2, err := resolveXBearerToken(ctx, cfg, false, "")
	if err != nil {
		return err
	}
	resp, err := executeXGet(ctx, client, endpoint, token)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized && isOAuth2 {
		_ = resp.Body.Close()
		refreshedToken, _, rErr := resolveXBearerToken(ctx, cfg, true, token)
		if rErr != nil {
			return rErr
		}
		resp, err = executeXGet(ctx, client, endpoint, refreshedToken)
		if err != nil {
			return err
		}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		reqPath := endpoint
		if u, pErr := url.Parse(endpoint); pErr == nil && u.Path != "" {
			reqPath = u.Path
		}
		return fmt.Errorf("x API %s HTTP %d: %s", reqPath, resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
		return fmt.Errorf("decode x API response: %w", err)
	}
	return nil
}

func executeXGet(ctx context.Context, client *http.Client, endpoint, bearerToken string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "big-boi/2.0 (x-timeline-sync; +https://github.com/bdatdo0601/big-boi)")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(bearerToken))
	return client.Do(req)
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
	if lang := strings.TrimSpace(tw.Lang); lang != "" {
		payload["lang"] = lang
	}
	if tw.PublicMetrics != nil {
		payload["public_metrics"] = tw.PublicMetrics
	}

	var links []model.FleetEventLink
	if postURL != "" {
		links = []model.FleetEventLink{{
			Rel:      "source",
			Provider: "x",
			Label:    "X",
			URL:      postURL,
		}}
	}
	return FleetPullItem{
		SchemaVersion: "fleet.event.v1",
		Type:          "x.post",
		Kind:          "custom",
		DedupeKey:     "x:" + tw.ID,
		ExternalID:    tw.ID,
		EventType:     "x.post",
		Source:        "x",
		Title:         title,
		Summary:       text,
		Body:          text,
		URL:           postURL,
		Links:         links,
		Actor:         handle,
		Visibility:    "public",
		Timestamp:     tsStr,
		Payload:       payload,
	}
}
