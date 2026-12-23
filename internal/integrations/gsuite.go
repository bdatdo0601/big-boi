package integrations

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/ingest"
)

const (
	defaultGoogleAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	defaultGoogleTokenURL    = "https://oauth2.googleapis.com/token"
	defaultGoogleUserInfoURL = "https://www.googleapis.com/oauth2/v2/userinfo"
	defaultGmailBaseURL      = "https://gmail.googleapis.com/gmail/v1"
	defaultCalendarBaseURL   = "https://www.googleapis.com/calendar/v3"
	defaultGoogleJWKSURL     = "https://www.googleapis.com/oauth2/v3/certs"

	maxEmailAttachmentBytes      = 20 << 20
	gmailMultipartThresholdBytes = 4 << 20

	// GoogleOAuthScopes requests OpenID email/profile, Gmail modify, and Calendar access.
	GoogleOAuthScopes = "openid email profile https://www.googleapis.com/auth/gmail.modify https://www.googleapis.com/auth/calendar"
)

// GSuiteClient provides multi-account Google OAuth, Gmail/Calendar APIs, pull sync, and MCP serving.
type GSuiteClient struct {
	Store                       *Store
	AuthURL                     string
	TokenURL                    string
	UserInfoURL                 string
	GmailBaseURL                string
	CalendarBaseURL             string
	MapsMCPURL                  string
	GoogleJWKSURL               string
	HTTPClient                  *http.Client
	RuntimeInstallFn            RuntimeInstallFn
	DisableDefaultFlightsLookup bool
	SessionSecret               string
	pkceMu                      sync.Mutex
	pkcePending                 map[string]pendingGSuiteOAuth
	jwksMu                      sync.Mutex
	jwksKeys                    map[string]*rsa.PublicKey
	jwksFetchedAt               time.Time
	jwksLastRefreshAttempt      time.Time
	watchMu                     sync.Mutex
	watchStarted                bool
	watchCancel                 context.CancelFunc
	watchWG                     sync.WaitGroup
	watchReloadCh               chan struct{}
	mapsProxy                   *googleMapsHTTPProxy
	flightsProxy                *googleFlightsStdioProxy
	flightsInstallMu            sync.Mutex
	AttachmentSandboxDir        string
	PDFExtractFn                func(ctx context.Context, pdfPath string) (string, error)
	nowFn                       func() time.Time
}

type pendingGSuiteOAuth struct {
	AccountID    string
	Label        string
	CodeVerifier string
	ExpiresAt    time.Time
}

// NewGSuiteClient constructs a GSuiteClient backed by store.
func NewGSuiteClient(store *Store, sessionSecret string, httpClient *http.Client) *GSuiteClient {
	return &GSuiteClient{
		Store:           store,
		AuthURL:         defaultGoogleAuthURL,
		TokenURL:        defaultGoogleTokenURL,
		UserInfoURL:     defaultGoogleUserInfoURL,
		GmailBaseURL:    defaultGmailBaseURL,
		CalendarBaseURL: defaultCalendarBaseURL,
		MapsMCPURL:      defaultGoogleMapsMCPURL,
		GoogleJWKSURL:   defaultGoogleJWKSURL,
		HTTPClient:      httpClient,
		SessionSecret:   sessionSecret,
		pkcePending:     make(map[string]pendingGSuiteOAuth),
		watchReloadCh:   make(chan struct{}, 1),
		mapsProxy:       &googleMapsHTTPProxy{},
		flightsProxy:    &googleFlightsStdioProxy{},
		nowFn:           time.Now,
	}
}

// OAuthConfigured reports whether Google OAuth client credentials are configured.
func (c *GSuiteClient) OAuthConfigured() bool {
	if c == nil || c.Store == nil {
		return false
	}
	defs := c.Store.Defaults()
	return strings.TrimSpace(defs.GoogleClientID) != "" && strings.TrimSpace(defs.GoogleClientSecret) != ""
}

// StartOAuth begins a Google OAuth 2.0 PKCE flow for accountID (creating/updating on callback).
func (c *GSuiteClient) StartOAuth(accountID, label string) (authorizeURL string, state string, err error) {
	if c == nil || c.Store == nil {
		return "", "", errors.New("gsuite client is not initialized")
	}
	defs := c.Store.Defaults()
	clientID := strings.TrimSpace(defs.GoogleClientID)
	redirectURI := strings.TrimSpace(defs.GoogleRedirectURI)
	if clientID == "" || strings.TrimSpace(defs.GoogleClientSecret) == "" {
		return "", "", errors.New("google OAuth is not configured; set BIGBOI_GOOGLE_CLIENT_ID and BIGBOI_GOOGLE_CLIENT_SECRET")
	}
	if redirectURI == "" {
		return "", "", errors.New("google redirect URI is not configured")
	}

	var rnd [24]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", "", fmt.Errorf("generate oauth state: %w", err)
	}
	rawState := base64.RawURLEncoding.EncodeToString(rnd[:])
	signedState := c.signState(rawState)

	var vBytes [32]byte
	if _, err := rand.Read(vBytes[:]); err != nil {
		return "", "", fmt.Errorf("generate pkce verifier: %w", err)
	}
	verifier := base64.RawURLEncoding.EncodeToString(vBytes[:])
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	now := time.Now
	if c.nowFn != nil {
		now = c.nowFn
	}

	c.pkceMu.Lock()
	if c.pkcePending == nil {
		c.pkcePending = make(map[string]pendingGSuiteOAuth)
	}
	for k, v := range c.pkcePending {
		if v.ExpiresAt.Before(now()) {
			delete(c.pkcePending, k)
		}
	}
	c.pkcePending[rawState] = pendingGSuiteOAuth{
		AccountID:    strings.TrimSpace(accountID),
		Label:        strings.TrimSpace(label),
		CodeVerifier: verifier,
		ExpiresAt:    now().Add(15 * time.Minute),
	}
	c.pkceMu.Unlock()

	authBase := cmp.Or(strings.TrimSpace(c.AuthURL), defaultGoogleAuthURL)
	u, err := url.Parse(authBase)
	if err != nil {
		return "", "", fmt.Errorf("invalid Google AuthURL: %w", err)
	}
	q := u.Query()
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", GoogleOAuthScopes)
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	q.Set("state", signedState)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), signedState, nil
}

// CompleteOAuth verifies state, exchanges code for tokens, resolves user email, and persists the account.
func (c *GSuiteClient) CompleteOAuth(ctx context.Context, state, code string) (Account, error) {
	if c == nil || c.Store == nil {
		return Account{}, errors.New("gsuite client is not initialized")
	}
	rawState, ok := c.verifyState(state)
	if !ok {
		return Account{}, errors.New("invalid OAuth state")
	}
	c.pkceMu.Lock()
	pending, found := c.pkcePending[rawState]
	if found {
		delete(c.pkcePending, rawState)
	}
	c.pkceMu.Unlock()
	if !found || time.Now().After(pending.ExpiresAt) {
		return Account{}, errors.New("OAuth session expired; please try connecting again")
	}

	defs := c.Store.Defaults()
	form := url.Values{}
	form.Set("client_id", strings.TrimSpace(defs.GoogleClientID))
	form.Set("client_secret", strings.TrimSpace(defs.GoogleClientSecret))
	form.Set("redirect_uri", strings.TrimSpace(defs.GoogleRedirectURI))
	form.Set("grant_type", "authorization_code")
	form.Set("code", strings.TrimSpace(code))
	form.Set("code_verifier", pending.CodeVerifier)

	tokenRes, err := c.postTokenForm(ctx, form)
	if err != nil {
		return Account{}, err
	}

	email := ""
	name := ""
	if info, uErr := c.fetchUserInfo(ctx, tokenRes.AccessToken); uErr == nil {
		email = strings.TrimSpace(info.Email)
		name = strings.TrimSpace(info.Name)
	}

	acctID := strings.TrimSpace(pending.AccountID)
	if acctID == "" {
		if email != "" {
			acctID = sanitizeAccountSlug(email)
		} else {
			acctID = "primary"
		}
	}
	label := strings.TrimSpace(pending.Label)
	if label == "" {
		label = cmp.Or(email, name, acctID)
	}
	expiry := ""
	if tokenRes.ExpiresIn > 0 {
		expiry = time.Now().UTC().Add(time.Duration(tokenRes.ExpiresIn) * time.Second).Format(time.RFC3339)
	}
	var scopes []string
	if strings.TrimSpace(tokenRes.Scope) != "" {
		scopes = strings.Fields(tokenRes.Scope)
	}
	acct := Account{
		ID:           acctID,
		Provider:     ProviderGSuite,
		Label:        label,
		Email:        email,
		Enabled:      true,
		AccessToken:  tokenRes.AccessToken,
		RefreshToken: tokenRes.RefreshToken,
		TokenExpiry:  expiry,
		Scopes:       scopes,
	}
	saved, err := c.Store.Upsert(acct)
	if err != nil {
		return Account{}, err
	}
	c.ReloadWatches()
	return saved, nil
}

type googleTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
}

type googleUserInfo struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

func (c *GSuiteClient) postTokenForm(ctx context.Context, form url.Values) (googleTokenResponse, error) {
	tokenURL := cmp.Or(strings.TrimSpace(c.TokenURL), defaultGoogleTokenURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return googleTokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := defaultHTTPClient(c.HTTPClient).Do(req)
	if err != nil {
		return googleTokenResponse{}, fmt.Errorf("google token exchange failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return googleTokenResponse{}, fmt.Errorf("google token endpoint returned HTTP %d: %s", resp.StatusCode, readCompactResponseError(resp.Body))
	}
	var tok googleTokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok); err != nil {
		return googleTokenResponse{}, fmt.Errorf("decode google token response: %w", err)
	}
	if strings.TrimSpace(tok.AccessToken) == "" {
		return googleTokenResponse{}, errors.New("google token response missing access_token")
	}
	return tok, nil
}

func (c *GSuiteClient) fetchUserInfo(ctx context.Context, accessToken string) (googleUserInfo, error) {
	uURL := cmp.Or(strings.TrimSpace(c.UserInfoURL), defaultGoogleUserInfoURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uURL, nil)
	if err != nil {
		return googleUserInfo{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := defaultHTTPClient(c.HTTPClient).Do(req)
	if err != nil {
		return googleUserInfo{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return googleUserInfo{}, fmt.Errorf("userinfo HTTP %d", resp.StatusCode)
	}
	var info googleUserInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info); err != nil {
		return googleUserInfo{}, err
	}
	return info, nil
}

// EnsureFreshToken refreshes the account access token when expired and persists the updated token.
func (c *GSuiteClient) EnsureFreshToken(ctx context.Context, acct Account) (Account, error) {
	if strings.TrimSpace(acct.AccessToken) != "" && !tokenNeedsRefresh(acct.TokenExpiry) {
		return acct, nil
	}
	if strings.TrimSpace(acct.RefreshToken) == "" {
		if strings.TrimSpace(acct.AccessToken) != "" {
			return acct, nil
		}
		return acct, fmt.Errorf("gsuite account %q has no access or refresh token; connect Google OAuth in Studio", acct.ID)
	}
	defs := c.Store.Defaults()
	clientID := strings.TrimSpace(defs.GoogleClientID)
	clientSecret := strings.TrimSpace(defs.GoogleClientSecret)
	if clientID == "" || clientSecret == "" {
		if strings.TrimSpace(acct.AccessToken) != "" {
			return acct, nil
		}
		return acct, errors.New("google OAuth client credentials missing for token refresh")
	}

	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", acct.RefreshToken)

	tok, err := c.postTokenForm(ctx, form)
	if err != nil {
		return acct, err
	}
	acct.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		acct.RefreshToken = tok.RefreshToken
	}
	if tok.ExpiresIn > 0 {
		acct.TokenExpiry = time.Now().UTC().Add(time.Duration(tok.ExpiresIn) * time.Second).Format(time.RFC3339)
	}
	if saved, sErr := c.Store.Upsert(acct); sErr == nil {
		return saved, nil
	}
	return acct, nil
}

func tokenNeedsRefresh(expiryStr string) bool {
	if strings.TrimSpace(expiryStr) == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(expiryStr))
	if err != nil {
		return false
	}
	return time.Until(t) <= 60*time.Second
}

func (c *GSuiteClient) doGoogleJSON(ctx context.Context, acct Account, method, fullURL string, reqBody any) ([]byte, error) {
	return c.doGoogleJSONWithTimeout(ctx, acct, method, fullURL, reqBody, 15*time.Second)
}

// TestAccount verifies connectivity to the Google Profile / Gmail profile endpoint.
func (c *GSuiteClient) TestAccount(ctx context.Context, accountID string) (map[string]any, error) {
	acct, err := c.Store.Resolve(ProviderGSuite, accountID)
	if err != nil {
		return nil, err
	}
	gmailBase := strings.TrimRight(cmp.Or(strings.TrimSpace(c.GmailBaseURL), defaultGmailBaseURL), "/")
	raw, err := c.doGoogleJSON(ctx, acct, http.MethodGet, gmailBase+"/users/me/profile", nil)
	if err != nil {
		c.Store.UpdateSyncState(ProviderGSuite, acct.ID, "", err.Error())
		return nil, err
	}
	var profile map[string]any
	_ = json.Unmarshal(raw, &profile)
	c.Store.UpdateSyncState(ProviderGSuite, acct.ID, "", "")
	return map[string]any{
		"ok":           true,
		"account":      acct.ID,
		"emailAddress": profile["emailAddress"],
		"messages":     profile["messagesTotal"],
	}, nil
}

// GmailMessageSummary holds metadata and snippet for a Gmail message.
type GmailMessageSummary struct {
	ID           string   `json:"id"`
	ThreadID     string   `json:"threadId"`
	RFCMessageID string   `json:"rfcMessageId,omitempty"`
	LabelIDs     []string `json:"labelIds,omitempty"`
	From         string   `json:"from,omitempty"`
	To           string   `json:"to,omitempty"`
	Subject      string   `json:"subject,omitempty"`
	Date         string   `json:"date,omitempty"`
	Snippet      string   `json:"snippet,omitempty"`
}

// SearchMessages searches Gmail messages matching query for the resolved account.
func (c *GSuiteClient) SearchMessages(ctx context.Context, accountID, query string, maxResults int) ([]GmailMessageSummary, error) {
	acct, err := c.Store.Resolve(ProviderGSuite, accountID)
	if err != nil {
		return nil, err
	}
	if maxResults <= 0 || maxResults > 50 {
		maxResults = 10
	}
	gmailBase := strings.TrimRight(cmp.Or(strings.TrimSpace(c.GmailBaseURL), defaultGmailBaseURL), "/")
	q := url.Values{}
	if strings.TrimSpace(query) != "" {
		q.Set("q", strings.TrimSpace(query))
	}
	q.Set("maxResults", strconv.Itoa(maxResults))
	raw, err := c.doGoogleJSON(ctx, acct, http.MethodGet, gmailBase+"/users/me/messages?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var listResp struct {
		Messages []struct {
			ID       string `json:"id"`
			ThreadID string `json:"threadId"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &listResp); err != nil {
		return nil, err
	}
	out := make([]GmailMessageSummary, 0, len(listResp.Messages))
	for _, m := range listResp.Messages {
		metaURL := fmt.Sprintf("%s/users/me/messages/%s?format=metadata&metadataHeaders=Subject&metadataHeaders=From&metadataHeaders=To&metadataHeaders=Date&metadataHeaders=Message-ID",
			gmailBase, url.PathEscape(m.ID))
		mRaw, mErr := c.doGoogleJSON(ctx, acct, http.MethodGet, metaURL, nil)
		if mErr != nil {
			out = append(out, GmailMessageSummary{ID: m.ID, ThreadID: m.ThreadID})
			continue
		}
		out = append(out, decodeGmailSummary(mRaw))
	}
	return out, nil
}

// GetMessage fetches a full Gmail message by ID.
func (c *GSuiteClient) GetMessage(ctx context.Context, accountID, messageID string) (map[string]any, error) {
	if strings.TrimSpace(messageID) == "" {
		return nil, errors.New("messageId is required")
	}
	acct, err := c.Store.Resolve(ProviderGSuite, accountID)
	if err != nil {
		return nil, err
	}
	gmailBase := strings.TrimRight(cmp.Or(strings.TrimSpace(c.GmailBaseURL), defaultGmailBaseURL), "/")
	raw, err := c.doGoogleJSON(ctx, acct, http.MethodGet, gmailBase+"/users/me/messages/"+url.PathEscape(messageID)+"?format=full", nil)
	if err != nil {
		return nil, err
	}
	var msg map[string]any
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, err
	}
	return msg, nil
}

// EmailAttachment describes a file attached to an outgoing Gmail message.
type EmailAttachment struct {
	Path          string `json:"path,omitempty"`
	Filename      string `json:"filename,omitempty"`
	ContentBase64 string `json:"content_base64,omitempty"`
	MimeType      string `json:"mimeType,omitempty"`
}

type resolvedAttachment struct {
	filename string
	mimeType string
	data     []byte
}

var commonAttachmentMIMETypes = map[string]string{
	".csv":      "text/csv",
	".docx":     "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".gif":      "image/gif",
	".htm":      "text/html",
	".html":     "text/html",
	".ics":      "text/calendar",
	".jpeg":     "image/jpeg",
	".jpg":      "image/jpeg",
	".json":     "application/json",
	".markdown": "text/markdown",
	".md":       "text/markdown",
	".pdf":      "application/pdf",
	".png":      "image/png",
	".pptx":     "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".svg":      "image/svg+xml",
	".txt":      "text/plain",
	".webp":     "image/webp",
	".xlsx":     "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".zip":      "application/zip",
}

// SendEmail sends an RFC 2822 email (with optional MIME attachments) through Gmail API.
func (c *GSuiteClient) SendEmail(ctx context.Context, accountID, to, subject, body, threadID string, attachments []EmailAttachment) (map[string]any, error) {
	if strings.TrimSpace(to) == "" {
		return nil, errors.New("to is required")
	}
	if strings.TrimSpace(subject) == "" {
		return nil, errors.New("subject is required")
	}
	resolved, err := resolveEmailAttachments(attachments)
	if err != nil {
		return nil, err
	}
	acct, err := c.Store.Resolve(ProviderGSuite, accountID)
	if err != nil {
		return nil, err
	}
	rawMIME, err := buildRawEmailMessage(to, subject, body, resolved)
	if err != nil {
		return nil, err
	}

	gmailBase := strings.TrimRight(cmp.Or(strings.TrimSpace(c.GmailBaseURL), defaultGmailBaseURL), "/")
	var raw []byte
	if len(rawMIME) > gmailMultipartThresholdBytes {
		raw, err = c.sendGmailMultipart(ctx, acct, gmailBase, threadID, rawMIME)
	} else {
		payload := map[string]any{
			"raw": base64.RawURLEncoding.EncodeToString(rawMIME),
		}
		if strings.TrimSpace(threadID) != "" {
			payload["threadId"] = strings.TrimSpace(threadID)
		}
		raw, err = c.doGoogleJSONWithTimeout(ctx, acct, http.MethodPost, gmailBase+"/users/me/messages/send", payload, 60*time.Second)
	}
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

func (c *GSuiteClient) doGoogleJSONWithTimeout(ctx context.Context, acct Account, method, fullURL string, reqBody any, defaultTimeout time.Duration) ([]byte, error) {
	return c.doGoogleJSONWithLimit(ctx, acct, method, fullURL, reqBody, defaultTimeout, 4<<20)
}

func (c *GSuiteClient) doGoogleJSONWithLimit(ctx context.Context, acct Account, method, fullURL string, reqBody any, defaultTimeout time.Duration, maxRespBytes int64) ([]byte, error) {
	fresh, err := c.EnsureFreshToken(ctx, acct)
	if err != nil {
		return nil, err
	}
	var bodyReader io.Reader
	if reqBody != nil {
		b, mErr := json.Marshal(reqBody)
		if mErr != nil {
			return nil, mErr
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+fresh.AccessToken)
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.executeGoogleRequestWithLimit(req, method, defaultTimeout, maxRespBytes)
}

func (c *GSuiteClient) sendGmailMultipart(ctx context.Context, acct Account, gmailBase, threadID string, rawMIME []byte) ([]byte, error) {
	fresh, err := c.EnsureFreshToken(ctx, acct)
	if err != nil {
		return nil, err
	}
	var bodyBuf bytes.Buffer
	mw := multipart.NewWriter(&bodyBuf)

	metaPart, err := mw.CreatePart(textproto.MIMEHeader{
		"Content-Type": {"application/json; charset=UTF-8"},
	})
	if err != nil {
		return nil, err
	}
	meta := map[string]any{}
	if strings.TrimSpace(threadID) != "" {
		meta["threadId"] = strings.TrimSpace(threadID)
	}
	if err := json.NewEncoder(metaPart).Encode(meta); err != nil {
		return nil, err
	}

	msgPart, err := mw.CreatePart(textproto.MIMEHeader{
		"Content-Type": {"message/rfc822"},
	})
	if err != nil {
		return nil, err
	}
	if _, err := msgPart.Write(rawMIME); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}

	uploadBase := gmailUploadBaseURL(gmailBase)
	fullURL := uploadBase + "/users/me/messages/send?uploadType=multipart"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, &bodyBuf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+fresh.AccessToken)
	req.Header.Set("Content-Type", "multipart/related; boundary="+mw.Boundary())
	return c.executeGoogleRequest(req, http.MethodPost, 60*time.Second)
}

type googleAPIError struct {
	StatusCode int
	Method     string
	Body       string
}

func (e *googleAPIError) Error() string {
	return fmt.Sprintf("google API %s returned HTTP %d: %s", e.Method, e.StatusCode, e.Body)
}

func (c *GSuiteClient) executeGoogleRequest(req *http.Request, method string, defaultTimeout time.Duration) ([]byte, error) {
	return c.executeGoogleRequestWithLimit(req, method, defaultTimeout, 4<<20)
}

func (c *GSuiteClient) executeGoogleRequestWithLimit(req *http.Request, method string, defaultTimeout time.Duration, maxBytes int64) ([]byte, error) {
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if maxBytes <= 0 {
		maxBytes = 4 << 20
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("google API %s response exceeded %d byte limit", method, maxBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 400 {
			msg = msg[:400] + "..."
		}
		return nil, &googleAPIError{StatusCode: resp.StatusCode, Method: method, Body: msg}
	}
	return raw, nil
}

func gmailUploadBaseURL(gmailBase string) string {
	trimmed := strings.TrimRight(gmailBase, "/")
	if strings.Contains(trimmed, "/upload/gmail/v1") {
		return trimmed
	}
	if strings.Contains(trimmed, "/gmail/v1") {
		return strings.Replace(trimmed, "/gmail/v1", "/upload/gmail/v1", 1)
	}
	return trimmed + "/upload"
}

func resolveEmailAttachments(attachments []EmailAttachment) ([]resolvedAttachment, error) {
	if len(attachments) == 0 {
		return nil, nil
	}
	out := make([]resolvedAttachment, 0, len(attachments))
	var totalBytes int64
	for i, att := range attachments {
		hasPath := strings.TrimSpace(att.Path) != ""
		hasB64 := strings.TrimSpace(att.ContentBase64) != ""
		if hasPath && hasB64 {
			return nil, fmt.Errorf("attachment %d must specify either path or content_base64, not both", i)
		}
		if !hasPath && !hasB64 {
			return nil, fmt.Errorf("attachment %d must specify path or content_base64", i)
		}

		var (
			data         []byte
			filename     string
			inferredMime string
			err          error
		)
		remaining := int64(maxEmailAttachmentBytes) - totalBytes
		if hasPath {
			data, filename, err = readAttachmentFile(att.Path, att.Filename, remaining)
			if err != nil {
				return nil, fmt.Errorf("attachment %d: %w", i, err)
			}
		} else {
			data, inferredMime, err = decodeAttachmentBase64(att.ContentBase64, remaining)
			if err != nil {
				return nil, fmt.Errorf("attachment %d: %w", i, err)
			}
			filename = strings.TrimSpace(att.Filename)
			if filename == "" {
				return nil, fmt.Errorf("attachment %d: filename is required when using content_base64", i)
			}
		}

		totalBytes += int64(len(data))
		cleanName := sanitizeAttachmentFilename(filename)
		mimeType, err := resolveAttachmentMimeType(cmp.Or(strings.TrimSpace(att.MimeType), inferredMime), cleanName, data)
		if err != nil {
			return nil, fmt.Errorf("attachment %d: %w", i, err)
		}
		out = append(out, resolvedAttachment{
			filename: cleanName,
			mimeType: mimeType,
			data:     data,
		})
	}
	return out, nil
}

func readAttachmentFile(rawPath, overrideFilename string, remainingBytes int64) ([]byte, string, error) {
	cleanPath := filepath.Clean(strings.TrimSpace(rawPath))
	if !filepath.IsAbs(cleanPath) {
		return nil, "", fmt.Errorf("path %q must be an absolute path", rawPath)
	}
	f, err := os.Open(cleanPath)
	if err != nil {
		return nil, "", fmt.Errorf("open %q: %w", cleanPath, err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, "", fmt.Errorf("stat %q: %w", cleanPath, err)
	}
	if info.IsDir() {
		return nil, "", fmt.Errorf("path %q is a directory", cleanPath)
	}
	if info.Size() > remainingBytes {
		return nil, "", fmt.Errorf("total attachments exceed %d MB limit", maxEmailAttachmentBytes>>20)
	}
	data, err := io.ReadAll(io.LimitReader(f, remainingBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("read %q: %w", cleanPath, err)
	}
	if int64(len(data)) > remainingBytes {
		return nil, "", fmt.Errorf("total attachments exceed %d MB limit", maxEmailAttachmentBytes>>20)
	}

	name := strings.TrimSpace(overrideFilename)
	if name == "" {
		name = filepath.Base(cleanPath)
	}
	return data, name, nil
}

func decodeAttachmentBase64(raw string, remainingBytes int64) ([]byte, string, error) {
	s := strings.TrimSpace(raw)
	var dataURIMime string
	if strings.HasPrefix(strings.ToLower(s), "data:") {
		if idx := strings.Index(s, ","); idx > 0 {
			meta := s[len("data:"):idx]
			if semi := strings.Index(meta, ";"); semi >= 0 {
				dataURIMime = strings.TrimSpace(meta[:semi])
			} else {
				dataURIMime = strings.TrimSpace(meta)
			}
			s = s[idx+1:]
		}
	}
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		default:
			return r
		}
	}, s)
	if s == "" {
		return nil, "", errors.New("content_base64 is empty")
	}

	s = strings.TrimRight(s, "=")
	enc := base64.RawStdEncoding
	if strings.ContainsAny(s, "-_") {
		enc = base64.RawURLEncoding
	}
	if int64(enc.DecodedLen(len(s))) > remainingBytes+2 {
		return nil, "", fmt.Errorf("total attachments exceed %d MB limit", maxEmailAttachmentBytes>>20)
	}
	data, err := enc.DecodeString(s)
	if err != nil {
		return nil, "", fmt.Errorf("invalid content_base64: %w", err)
	}
	if int64(len(data)) > remainingBytes {
		return nil, "", fmt.Errorf("total attachments exceed %d MB limit", maxEmailAttachmentBytes>>20)
	}
	return data, dataURIMime, nil
}

func sanitizeAttachmentFilename(raw string) string {
	base := filepath.Base(strings.TrimSpace(raw))
	clean := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' || r == '\\' || r == '/' {
			return -1
		}
		return r
	}, base)
	clean = strings.TrimSpace(clean)
	if clean == "" || clean == "." || clean == ".." {
		return "attachment"
	}
	return clean
}

func resolveAttachmentMimeType(explicit, filename string, data []byte) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		if strings.ContainsAny(explicit, "\r\n") {
			return "", errors.New("invalid mimeType")
		}
		mt, _, err := mime.ParseMediaType(strings.TrimSpace(explicit))
		if err != nil || mt == "" {
			return "", fmt.Errorf("invalid mimeType %q", explicit)
		}
		return mt, nil
	}
	ext := strings.ToLower(filepath.Ext(filename))
	if mt, ok := commonAttachmentMIMETypes[ext]; ok {
		return mt, nil
	}
	if ext != "" {
		if byExt := mime.TypeByExtension(ext); byExt != "" {
			if mt, _, err := mime.ParseMediaType(byExt); err == nil && mt != "" {
				return mt, nil
			}
		}
	}
	if len(data) > 0 {
		if detected := http.DetectContentType(data); detected != "" {
			if mt, _, err := mime.ParseMediaType(detected); err == nil && mt != "" {
				return mt, nil
			}
		}
	}
	return "application/octet-stream", nil
}

func buildRawEmailMessage(to, subject, body string, attachments []resolvedAttachment) ([]byte, error) {
	cleanTo := sanitizeEmailHeader(to)
	cleanSubject := mime.QEncoding.Encode("utf-8", sanitizeEmailHeader(subject))

	var msgBuf bytes.Buffer
	msgBuf.WriteString("To: " + cleanTo + "\r\n")
	msgBuf.WriteString("Subject: " + cleanSubject + "\r\n")
	msgBuf.WriteString("MIME-Version: 1.0\r\n")

	if len(attachments) == 0 {
		msgBuf.WriteString("Content-Type: text/plain; charset=\"UTF-8\"\r\n\r\n")
		msgBuf.WriteString(body)
		return msgBuf.Bytes(), nil
	}

	mw := multipart.NewWriter(&msgBuf)
	msgBuf.WriteString("Content-Type: multipart/mixed; boundary=\"" + mw.Boundary() + "\"\r\n\r\n")

	textPart, err := mw.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/plain; charset=\"UTF-8\""},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return nil, err
	}
	qp := quotedprintable.NewWriter(textPart)
	if _, err := qp.Write([]byte(body)); err != nil {
		return nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, err
	}

	for _, att := range attachments {
		contentType := mime.FormatMediaType(att.mimeType, map[string]string{"name": att.filename})
		if contentType == "" {
			contentType = att.mimeType
		}
		disposition := mime.FormatMediaType("attachment", map[string]string{"filename": att.filename})
		if disposition == "" {
			disposition = "attachment"
		}
		part, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {contentType},
			"Content-Disposition":       {disposition},
			"Content-Transfer-Encoding": {"base64"},
		})
		if err != nil {
			return nil, err
		}
		if err := writeWrappedBase64(part, att.data); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return msgBuf.Bytes(), nil
}

func sanitizeEmailHeader(raw string) string {
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' {
			return ' '
		}
		return r
	}, strings.TrimSpace(raw))
}

func writeWrappedBase64(w io.Writer, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	encoded := base64.StdEncoding.EncodeToString(data)
	const lineLen = 76
	for i := 0; i < len(encoded); i += lineLen {
		end := min(i+lineLen, len(encoded))
		if _, err := io.WriteString(w, encoded[i:end]+"\r\n"); err != nil {
			return err
		}
	}
	return nil
}

// ListEvents lists Google Calendar events inside timeMin..timeMax.
func (c *GSuiteClient) ListEvents(ctx context.Context, accountID, calendarID, timeMin, timeMax string, maxResults int) ([]map[string]any, error) {
	acct, err := c.Store.Resolve(ProviderGSuite, accountID)
	if err != nil {
		return nil, err
	}
	calID := cmp.Or(strings.TrimSpace(calendarID), "primary")
	if maxResults <= 0 || maxResults > 100 {
		maxResults = 25
	}
	calBase := strings.TrimRight(cmp.Or(strings.TrimSpace(c.CalendarBaseURL), defaultCalendarBaseURL), "/")
	q := url.Values{}
	q.Set("singleEvents", "true")
	q.Set("orderBy", "startTime")
	q.Set("maxResults", strconv.Itoa(maxResults))
	if strings.TrimSpace(timeMin) != "" {
		q.Set("timeMin", strings.TrimSpace(timeMin))
	}
	if strings.TrimSpace(timeMax) != "" {
		q.Set("timeMax", strings.TrimSpace(timeMax))
	}
	fullURL := fmt.Sprintf("%s/calendars/%s/events?%s", calBase, url.PathEscape(calID), q.Encode())
	raw, err := c.doGoogleJSON(ctx, acct, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Items, nil
}

// GetEvent fetches a single Google Calendar event.
func (c *GSuiteClient) GetEvent(ctx context.Context, accountID, calendarID, eventID string) (map[string]any, error) {
	if strings.TrimSpace(eventID) == "" {
		return nil, errors.New("eventId is required")
	}
	acct, err := c.Store.Resolve(ProviderGSuite, accountID)
	if err != nil {
		return nil, err
	}
	calID := cmp.Or(strings.TrimSpace(calendarID), "primary")
	calBase := strings.TrimRight(cmp.Or(strings.TrimSpace(c.CalendarBaseURL), defaultCalendarBaseURL), "/")
	fullURL := fmt.Sprintf("%s/calendars/%s/events/%s", calBase, url.PathEscape(calID), url.PathEscape(eventID))
	raw, err := c.doGoogleJSON(ctx, acct, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, err
	}
	var item map[string]any
	if err := json.Unmarshal(raw, &item); err != nil {
		return nil, err
	}
	return item, nil
}

// CreateEvent creates a Google Calendar event.
func (c *GSuiteClient) CreateEvent(ctx context.Context, accountID, calendarID string, body map[string]any) (map[string]any, error) {
	acct, err := c.Store.Resolve(ProviderGSuite, accountID)
	if err != nil {
		return nil, err
	}
	calID := cmp.Or(strings.TrimSpace(calendarID), "primary")
	calBase := strings.TrimRight(cmp.Or(strings.TrimSpace(c.CalendarBaseURL), defaultCalendarBaseURL), "/")
	fullURL := fmt.Sprintf("%s/calendars/%s/events", calBase, url.PathEscape(calID))
	raw, err := c.doGoogleJSON(ctx, acct, http.MethodPost, fullURL, body)
	if err != nil {
		return nil, err
	}
	var item map[string]any
	_ = json.Unmarshal(raw, &item)
	return item, nil
}

// UpdateEvent updates a Google Calendar event, blocking attendee mutations on fromGmail events cleanly.
func (c *GSuiteClient) UpdateEvent(ctx context.Context, accountID, calendarID, eventID string, patch map[string]any) (map[string]any, error) {
	if strings.TrimSpace(eventID) == "" {
		return nil, errors.New("eventId is required")
	}
	existing, err := c.GetEvent(ctx, accountID, calendarID, eventID)
	if err == nil {
		evType, _ := existing["eventType"].(string)
		if evType == "fromGmail" {
			if _, hasAttendees := patch["attendees"]; hasAttendees {
				return nil, errors.New("cannot add external attendees to a 'fromGmail' reservation event; call gsuite_create_event with copied details and attendees or email the itinerary via gsuite_send_email")
			}
		}
	}
	acct, err := c.Store.Resolve(ProviderGSuite, accountID)
	if err != nil {
		return nil, err
	}
	calID := cmp.Or(strings.TrimSpace(calendarID), "primary")
	calBase := strings.TrimRight(cmp.Or(strings.TrimSpace(c.CalendarBaseURL), defaultCalendarBaseURL), "/")
	fullURL := fmt.Sprintf("%s/calendars/%s/events/%s", calBase, url.PathEscape(calID), url.PathEscape(eventID))
	raw, err := c.doGoogleJSON(ctx, acct, http.MethodPatch, fullURL, patch)
	if err != nil {
		return nil, err
	}
	var item map[string]any
	_ = json.Unmarshal(raw, &item)
	return item, nil
}

// DeleteEvent deletes a Google Calendar event.
func (c *GSuiteClient) DeleteEvent(ctx context.Context, accountID, calendarID, eventID string) error {
	if strings.TrimSpace(eventID) == "" {
		return errors.New("eventId is required")
	}
	acct, err := c.Store.Resolve(ProviderGSuite, accountID)
	if err != nil {
		return err
	}
	calID := cmp.Or(strings.TrimSpace(calendarID), "primary")
	calBase := strings.TrimRight(cmp.Or(strings.TrimSpace(c.CalendarBaseURL), defaultCalendarBaseURL), "/")
	fullURL := fmt.Sprintf("%s/calendars/%s/events/%s", calBase, url.PathEscape(calID), url.PathEscape(eventID))
	_, err = c.doGoogleJSON(ctx, acct, http.MethodDelete, fullURL, nil)
	return err
}

// PullEvents returns recent unread emails and upcoming calendar events across enabled gsuite accounts.
func (c *GSuiteClient) PullEvents(ctx context.Context, cursor string) (PullResponse, error) {
	now := time.Now
	if c.nowFn != nil {
		now = c.nowFn
	}
	curTime := now().UTC()
	out := PullResponse{
		Cursor: curTime.Format(time.RFC3339),
		Events: []ingest.FleetPullItem{},
	}
	if c == nil || c.Store == nil {
		return out, nil
	}
	accounts := c.Store.List(ProviderGSuite)
	for _, acct := range accounts {
		if !acct.Enabled || (acct.AccessToken == "" && acct.RefreshToken == "") {
			continue
		}
		var acctErrs []string
		var (
			msgs []GmailMessageSummary
			mErr error
		)
		prevHistoryID := strings.TrimSpace(acct.Metadata["gmail_history_id"])
		if prevHistoryID != "" {
			var newHistoryID string
			msgs, newHistoryID, mErr = c.FetchMessagesSinceHistory(ctx, acct, prevHistoryID, 10)
			if mErr == nil && newHistoryID != "" && compareHistoryID(newHistoryID, prevHistoryID) > 0 {
				_ = c.Store.MergeMetadata(ProviderGSuite, acct.ID, map[string]string{
					"gmail_history_id": newHistoryID,
				})
			}
		} else {
			msgs, mErr = c.SearchMessages(ctx, acct.ID, "is:unread newer_than:1d", 10)
			if mErr == nil && strings.TrimSpace(acct.Metadata["gmail_watch_expiration"]) != "" {
				if profHistory, pErr := c.fetchProfileHistoryID(ctx, acct); pErr == nil && profHistory != "" {
					_ = c.Store.MergeMetadata(ProviderGSuite, acct.ID, map[string]string{
						"gmail_history_id": profHistory,
					})
				}
			}
		}
		if mErr != nil {
			acctErrs = append(acctErrs, mErr.Error())
		} else {
			for _, m := range msgs {
				webURL, links := buildGSuiteEmailLinks(acct, m)
				out.Events = append(out.Events, ingest.FleetPullItem{
					Type:       "bigboi.gsuite.email.received",
					EventType:  "bigboi.gsuite.email.received",
					DedupeKey:  fmt.Sprintf("gsuite:email:%s:%s", acct.ID, m.ID),
					ExternalID: m.ID,
					Source:     "gsuite",
					Actor:      m.From,
					Title:      cmp.Or(m.Subject, "(no subject)"),
					Summary:    m.Snippet,
					URL:        webURL,
					Links:      links,
					Timestamp:  m.Date,
					Payload: map[string]any{
						"account":   acct.ID,
						"email":     acct.Email,
						"messageId": m.ID,
						"threadId":  m.ThreadID,
						"from":      m.From,
						"to":        m.To,
					},
				})
			}
		}

		calItems, cErr := c.ListEvents(ctx, acct.ID, "primary", curTime.Format(time.RFC3339), curTime.Add(24*time.Hour).Format(time.RFC3339), 10)
		if cErr != nil {
			acctErrs = append(acctErrs, cErr.Error())
		} else {
			for _, ev := range calItems {
				evID, _ := ev["id"].(string)
				summary, _ := ev["summary"].(string)
				htmlLink, _ := ev["htmlLink"].(string)
				startStr := extractGoogleEventTime(ev["start"])
				out.Events = append(out.Events, ingest.FleetPullItem{
					Type:       "bigboi.gsuite.calendar.upcoming",
					EventType:  "bigboi.gsuite.calendar.upcoming",
					DedupeKey:  fmt.Sprintf("gsuite:cal:%s:%s:%s", acct.ID, evID, startStr),
					ExternalID: evID,
					Source:     "gsuite",
					Title:      cmp.Or(summary, "(untitled event)"),
					URL:        htmlLink,
					Timestamp:  startStr,
					Payload: map[string]any{
						"account": acct.ID,
						"email":   acct.Email,
						"eventId": evID,
						"start":   startStr,
					},
				})
			}
		}

		if len(acctErrs) > 0 {
			c.Store.UpdateSyncState(ProviderGSuite, acct.ID, "", strings.Join(acctErrs, "; "))
		} else {
			c.Store.UpdateSyncState(ProviderGSuite, acct.ID, out.Cursor, "")
		}
	}
	_ = cursor
	return out, nil
}

// MCPHandler serves the Streamable HTTP MCP server for Google Workspace, Maps, and Flights (big-boi-gsuite).
func (c *GSuiteClient) MCPHandler() http.Handler {
	return newDynamicMCPHTTPHandler("big-boi-gsuite", c.listMCPTools, c.dispatchMCPTool)
}

func gsuiteToolCatalog() []mcpToolDefinition {
	acctProp := map[string]any{"type": "string", "description": "Optional gsuite account id (defaults to default enabled account)"}
	return []mcpToolDefinition{
		{
			Name:        "gsuite_list_accounts",
			Description: "List connected GSuite accounts with email addresses, enabled flags, and default indicator.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "gsuite_search_messages",
			Description: "Search Gmail messages for a connected GSuite account.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account":    acctProp,
					"query":      map[string]any{"type": "string", "description": "Gmail search query (e.g. 'is:unread newer_than:2d')"},
					"maxResults": map[string]any{"type": "integer", "description": "Max messages to return (default 10)"},
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "gsuite_get_message",
			Description: "Read a full Gmail message by ID.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"messageId"},
				"properties": map[string]any{
					"account":   acctProp,
					"messageId": map[string]any{"type": "string"},
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "gsuite_get_attachment",
			Description: "Download and decode a Gmail attachment by message_id and attachment_id. Returns text for text-like files, or writes PDFs to /work/in/<filename> (or save_path) with extracted text.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"message_id", "attachment_id"},
				"properties": map[string]any{
					"account":       acctProp,
					"message_id":    map[string]any{"type": "string", "description": "Gmail message ID containing the attachment"},
					"attachment_id": map[string]any{"type": "string", "description": "Gmail attachment ID from payload.parts[].body.attachmentId"},
					"save_path":     map[string]any{"type": "string", "description": "Optional path to write decoded attachment bytes (defaults to /work/in/<filename> for PDFs)"},
					"max_chars":     map[string]any{"type": "integer", "description": "Optional maximum characters of decoded or extracted text to return (default 100000)"},
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "gsuite_send_email",
			Description: "Send an email (optionally with file attachments) from a connected GSuite Gmail account.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"to", "subject", "body"},
				"properties": map[string]any{
					"account":  acctProp,
					"to":       map[string]any{"type": "string"},
					"subject":  map[string]any{"type": "string"},
					"body":     map[string]any{"type": "string"},
					"threadId": map[string]any{"type": "string"},
					"attachments": map[string]any{
						"type":        "array",
						"description": "Optional file attachments (max 20 MB total decoded size). Each item requires either an absolute 'path' readable by big-boi or inline 'content_base64' with 'filename'.",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"path":           map[string]any{"type": "string", "description": "Absolute local file path readable by the big-boi process"},
								"filename":       map[string]any{"type": "string", "description": "Attachment filename (defaults to basename of path; required with content_base64)"},
								"content_base64": map[string]any{"type": "string", "description": "Base64-encoded file bytes (standard, URL-safe, or data URI)"},
								"mimeType":       map[string]any{"type": "string", "description": "Optional MIME type (inferred from filename or bytes when omitted)"},
							},
						},
					},
				},
			},
		},
		{
			Name:        "gsuite_list_events",
			Description: "List Google Calendar events within an optional RFC3339 window.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account":    acctProp,
					"calendarId": map[string]any{"type": "string", "description": "Calendar ID (default 'primary')"},
					"timeMin":    map[string]any{"type": "string"},
					"timeMax":    map[string]any{"type": "string"},
					"maxResults": map[string]any{"type": "integer"},
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "gsuite_get_event",
			Description: "Get a single Google Calendar event by ID.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"eventId"},
				"properties": map[string]any{
					"account":    acctProp,
					"calendarId": map[string]any{"type": "string"},
					"eventId":    map[string]any{"type": "string"},
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "gsuite_create_event",
			Description: "Create a Google Calendar event.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"summary", "start", "end"},
				"properties": map[string]any{
					"account":     acctProp,
					"calendarId":  map[string]any{"type": "string"},
					"summary":     map[string]any{"type": "string"},
					"description": map[string]any{"type": "string"},
					"location":    map[string]any{"type": "string"},
					"start":       map[string]any{"type": "object"},
					"end":         map[string]any{"type": "object"},
					"attendees":   map[string]any{"type": "array"},
				},
			},
		},
		{
			Name:        "gsuite_update_event",
			Description: "Patch an existing Google Calendar event.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"eventId", "patch"},
				"properties": map[string]any{
					"account":    acctProp,
					"calendarId": map[string]any{"type": "string"},
					"eventId":    map[string]any{"type": "string"},
					"patch":      map[string]any{"type": "object"},
				},
			},
		},
		{
			Name:        "gsuite_delete_event",
			Description: "Delete a Google Calendar event.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"eventId"},
				"properties": map[string]any{
					"account":    acctProp,
					"calendarId": map[string]any{"type": "string"},
					"eventId":    map[string]any{"type": "string"},
				},
			},
			Annotations: &mcpToolAnnotations{DestructiveHint: true},
		},
	}
}

func (c *GSuiteClient) callMCPTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
	switch name {
	case "gsuite_list_accounts":
		return marshalMCPText(map[string]any{"accounts": c.Store.ListPublic(ProviderGSuite)})
	case "gsuite_search_messages":
		var a struct {
			Account    string `json:"account"`
			Query      string `json:"query"`
			MaxResults int    `json:"maxResults"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		msgs, err := c.SearchMessages(ctx, a.Account, a.Query, a.MaxResults)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(map[string]any{"messages": msgs})
	case "gsuite_get_message":
		var a struct {
			Account   string `json:"account"`
			MessageID string `json:"messageId"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		msg, err := c.GetMessage(ctx, a.Account, a.MessageID)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(msg)
	case "gsuite_send_email":
		var a struct {
			Account     string            `json:"account"`
			To          string            `json:"to"`
			Subject     string            `json:"subject"`
			Body        string            `json:"body"`
			ThreadID    string            `json:"threadId"`
			Attachments []EmailAttachment `json:"attachments"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		res, err := c.SendEmail(ctx, a.Account, a.To, a.Subject, a.Body, a.ThreadID, a.Attachments)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(res)
	case "gsuite_list_events":
		var a struct {
			Account    string `json:"account"`
			CalendarID string `json:"calendarId"`
			TimeMin    string `json:"timeMin"`
			TimeMax    string `json:"timeMax"`
			MaxResults int    `json:"maxResults"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		items, err := c.ListEvents(ctx, a.Account, a.CalendarID, a.TimeMin, a.TimeMax, a.MaxResults)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(map[string]any{"events": items})
	case "gsuite_get_event":
		var a struct {
			Account    string `json:"account"`
			CalendarID string `json:"calendarId"`
			EventID    string `json:"eventId"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		item, err := c.GetEvent(ctx, a.Account, a.CalendarID, a.EventID)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(item)
	case "gsuite_create_event":
		var a struct {
			Account     string         `json:"account"`
			CalendarID  string         `json:"calendarId"`
			Summary     string         `json:"summary"`
			Description string         `json:"description"`
			Location    string         `json:"location"`
			Start       map[string]any `json:"start"`
			End         map[string]any `json:"end"`
			Attendees   []any          `json:"attendees"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		body := map[string]any{
			"summary": a.Summary,
			"start":   a.Start,
			"end":     a.End,
		}
		if a.Description != "" {
			body["description"] = a.Description
		}
		if a.Location != "" {
			body["location"] = a.Location
		}
		if len(a.Attendees) > 0 {
			body["attendees"] = a.Attendees
		}
		item, err := c.CreateEvent(ctx, a.Account, a.CalendarID, body)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(item)
	case "gsuite_update_event":
		var a struct {
			Account    string         `json:"account"`
			CalendarID string         `json:"calendarId"`
			EventID    string         `json:"eventId"`
			Patch      map[string]any `json:"patch"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		item, err := c.UpdateEvent(ctx, a.Account, a.CalendarID, a.EventID, a.Patch)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(item)
	case "gsuite_delete_event":
		var a struct {
			Account    string `json:"account"`
			CalendarID string `json:"calendarId"`
			EventID    string `json:"eventId"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		if err := c.DeleteEvent(ctx, a.Account, a.CalendarID, a.EventID); err != nil {
			return err.Error(), true
		}
		return marshalMCPText(map[string]any{"deleted": true, "eventId": a.EventID})
	default:
		return "unknown tool: " + name, true
	}
}

func (c *GSuiteClient) signState(rawState string) string {
	key := []byte(cmp.Or(c.SessionSecret, "big-boi-gsuite-state-fallback"))
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(rawState))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return rawState + "." + sig
}

func (c *GSuiteClient) verifyState(signed string) (string, bool) {
	parts := strings.SplitN(strings.TrimSpace(signed), ".", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}
	expected := c.signState(parts[0])
	if !hmac.Equal([]byte(signed), []byte(expected)) {
		return "", false
	}
	return parts[0], true
}

func decodeGmailSummary(raw []byte) GmailMessageSummary {
	var payload struct {
		ID       string   `json:"id"`
		ThreadID string   `json:"threadId"`
		LabelIDs []string `json:"labelIds"`
		Snippet  string   `json:"snippet"`
		Payload  struct {
			Headers []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"headers"`
		} `json:"payload"`
	}
	_ = json.Unmarshal(raw, &payload)
	out := GmailMessageSummary{
		ID:       payload.ID,
		ThreadID: payload.ThreadID,
		LabelIDs: payload.LabelIDs,
		Snippet:  payload.Snippet,
	}
	for _, h := range payload.Payload.Headers {
		switch strings.ToLower(h.Name) {
		case "from":
			out.From = h.Value
		case "to":
			out.To = h.Value
		case "subject":
			out.Subject = h.Value
		case "date":
			out.Date = h.Value
		case "message-id":
			out.RFCMessageID = strings.TrimSpace(h.Value)
		}
	}
	return out
}

func extractGoogleEventTime(raw any) string {
	m, ok := raw.(map[string]any)
	if !ok {
		return ""
	}
	if dt, _ := m["dateTime"].(string); dt != "" {
		return dt
	}
	if d, _ := m["date"].(string); d != "" {
		return d
	}
	return ""
}

func sanitizeAccountSlug(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' || r == '@':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 64 {
		out = out[:64]
	}
	if out == "" {
		return "account"
	}
	return out
}

func nonEmptyArgs(raw json.RawMessage) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return []byte("{}")
	}
	return trimmed
}
