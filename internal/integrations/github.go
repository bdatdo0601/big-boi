package integrations

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/publish"
)

const (
	defaultGitHubAPIBaseURL = "https://api.github.com"
	defaultGitHubAuthURL    = "https://github.com/login/oauth/authorize"
	defaultGitHubTokenURL   = "https://github.com/login/oauth/access_token"

	// GitHubOAuthScopes requests repo, user, org read, and workflow scopes for GitHub OAuth accounts.
	GitHubOAuthScopes = "repo read:user read:org workflow"
)

type pendingGitHubOAuth struct {
	AccountID string
	Label     string
	ExpiresAt time.Time
}

// GitHubClient provides multi-account GitHub REST APIs, OAuth flows, webhook verification, and MCP serving.
type GitHubClient struct {
	Store         *Store
	APIBaseURL    string
	AuthURL       string
	TokenURL      string
	HTTPClient    *http.Client
	SessionSecret string
	oauthMu       sync.Mutex
	oauthPending  map[string]pendingGitHubOAuth
	nowFn         func() time.Time
}

// NewGitHubClient constructs a GitHubClient backed by store.
func NewGitHubClient(store *Store, sessionSecret string, httpClient *http.Client) *GitHubClient {
	return &GitHubClient{
		Store:         store,
		APIBaseURL:    defaultGitHubAPIBaseURL,
		AuthURL:       defaultGitHubAuthURL,
		TokenURL:      defaultGitHubTokenURL,
		HTTPClient:    httpClient,
		SessionSecret: sessionSecret,
		oauthPending:  make(map[string]pendingGitHubOAuth),
		nowFn:         time.Now,
	}
}

// OAuthConfigured reports whether GitHub OAuth App credentials are configured.
func (c *GitHubClient) OAuthConfigured() bool {
	if c == nil || c.Store == nil {
		return false
	}
	defs := c.Store.Defaults()
	return strings.TrimSpace(defs.GitHubClientID) != "" && strings.TrimSpace(defs.GitHubClientSecret) != ""
}

// StartOAuth begins a GitHub OAuth 2.0 Web Application flow.
func (c *GitHubClient) StartOAuth(accountID, label string) (authorizeURL string, state string, err error) {
	if c == nil || c.Store == nil {
		return "", "", errors.New("github client is not initialized")
	}
	defs := c.Store.Defaults()
	clientID := strings.TrimSpace(defs.GitHubClientID)
	redirectURI := strings.TrimSpace(defs.GitHubRedirectURI)
	if clientID == "" || strings.TrimSpace(defs.GitHubClientSecret) == "" {
		return "", "", errors.New("github OAuth is not configured; set BIGBOI_GITHUB_CLIENT_ID and BIGBOI_GITHUB_CLIENT_SECRET")
	}
	if redirectURI == "" {
		return "", "", errors.New("github redirect URI is not configured")
	}

	var rnd [24]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", "", fmt.Errorf("generate oauth state: %w", err)
	}
	rawState := base64.RawURLEncoding.EncodeToString(rnd[:])
	signedState := c.signState(rawState)

	now := time.Now
	if c.nowFn != nil {
		now = c.nowFn
	}

	c.oauthMu.Lock()
	if c.oauthPending == nil {
		c.oauthPending = make(map[string]pendingGitHubOAuth)
	}
	for k, v := range c.oauthPending {
		if v.ExpiresAt.Before(now()) {
			delete(c.oauthPending, k)
		}
	}
	c.oauthPending[rawState] = pendingGitHubOAuth{
		AccountID: strings.TrimSpace(accountID),
		Label:     strings.TrimSpace(label),
		ExpiresAt: now().Add(15 * time.Minute),
	}
	c.oauthMu.Unlock()

	authBase := cmp.Or(strings.TrimSpace(c.AuthURL), defaultGitHubAuthURL)
	u, err := url.Parse(authBase)
	if err != nil {
		return "", "", fmt.Errorf("invalid GitHub AuthURL: %w", err)
	}
	q := u.Query()
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", GitHubOAuthScopes)
	q.Set("state", signedState)
	u.RawQuery = q.Encode()
	return u.String(), signedState, nil
}

// CompleteOAuth verifies state, exchanges the authorization code for an access token,
// resolves the GitHub user identity, and upserts the connected account into Store.
func (c *GitHubClient) CompleteOAuth(ctx context.Context, state, code string) (Account, error) {
	if c == nil || c.Store == nil {
		return Account{}, errors.New("github client is not initialized")
	}
	rawState, ok := c.verifyState(state)
	if !ok {
		return Account{}, errors.New("invalid OAuth state")
	}
	now := time.Now
	if c.nowFn != nil {
		now = c.nowFn
	}
	c.oauthMu.Lock()
	pending, found := c.oauthPending[rawState]
	if found {
		delete(c.oauthPending, rawState)
	}
	c.oauthMu.Unlock()
	if !found || now().After(pending.ExpiresAt) {
		return Account{}, errors.New("OAuth session expired; please try connecting again")
	}

	defs := c.Store.Defaults()
	form := url.Values{}
	form.Set("client_id", strings.TrimSpace(defs.GitHubClientID))
	form.Set("client_secret", strings.TrimSpace(defs.GitHubClientSecret))
	form.Set("redirect_uri", strings.TrimSpace(defs.GitHubRedirectURI))
	form.Set("code", strings.TrimSpace(code))

	tokenURL := cmp.Or(strings.TrimSpace(c.TokenURL), defaultGitHubTokenURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Account{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := defaultHTTPClient(c.HTTPClient).Do(req)
	if err != nil {
		return Account{}, fmt.Errorf("github token exchange failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Account{}, fmt.Errorf("github token endpoint returned HTTP %d: %s", resp.StatusCode, readCompactResponseError(resp.Body))
	}
	var tok struct {
		AccessToken      string `json:"access_token"`
		Scope            string `json:"scope"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok); err != nil {
		return Account{}, fmt.Errorf("decode github token response: %w", err)
	}
	if tok.Error != "" {
		return Account{}, fmt.Errorf("github OAuth error: %s", cmp.Or(tok.ErrorDescription, tok.Error))
	}
	if strings.TrimSpace(tok.AccessToken) == "" {
		return Account{}, errors.New("github token response missing access_token")
	}

	userReqAcct := Account{ID: "oauth-probe", Provider: ProviderGitHub, Enabled: true, APIKey: tok.AccessToken}
	userRaw, uErr := c.doGitHubJSON(ctx, userReqAcct, http.MethodGet, "/user", nil)
	login := ""
	name := ""
	email := ""
	if uErr == nil {
		var u struct {
			Login string `json:"login"`
			Name  string `json:"name"`
			Email string `json:"email"`
		}
		if json.Unmarshal(userRaw, &u) == nil {
			login = strings.TrimPrefix(strings.TrimSpace(u.Login), "@")
			name = strings.TrimSpace(u.Name)
			email = strings.TrimSpace(u.Email)
		}
	}

	acctID := strings.TrimSpace(pending.AccountID)
	if acctID == "" {
		if login != "" {
			acctID = sanitizeAccountSlug(login)
		} else {
			acctID = "github"
		}
	}
	label := strings.TrimSpace(pending.Label)
	if label == "" {
		if login != "" {
			label = "@" + login
		} else {
			label = cmp.Or(name, acctID)
		}
	}
	var scopes []string
	for _, s := range strings.Split(tok.Scope, ",") {
		if clean := strings.TrimSpace(s); clean != "" {
			scopes = append(scopes, clean)
		}
	}
	return c.Store.Upsert(Account{
		ID:       acctID,
		Provider: ProviderGitHub,
		Label:    label,
		Username: login,
		Email:    email,
		Enabled:  true,
		APIKey:   tok.AccessToken,
		Scopes:   scopes,
	})
}

func (c *GitHubClient) signState(rawState string) string {
	key := []byte(cmp.Or(c.SessionSecret, "big-boi-github-state-fallback"))
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(rawState))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return rawState + "." + sig
}

func (c *GitHubClient) verifyState(signed string) (string, bool) {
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

func (c *GitHubClient) doGitHubJSON(ctx context.Context, acct Account, method, path string, reqBody any) ([]byte, error) {
	tok := strings.TrimSpace(acct.APIKey)
	if tok == "" {
		return nil, fmt.Errorf("github account %q has no API token", acct.ID)
	}
	base := strings.TrimRight(cmp.Or(strings.TrimSpace(c.APIBaseURL), defaultGitHubAPIBaseURL), "/")
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "big-boi/2.0")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := defaultHTTPClient(c.HTTPClient).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 400 {
			msg = msg[:400] + "..."
		}
		return nil, fmt.Errorf("github API %s returned HTTP %d: %s", method, resp.StatusCode, msg)
	}
	return raw, nil
}

// TestAccount verifies the resolved GitHub account token via /user.
func (c *GitHubClient) TestAccount(ctx context.Context, accountID string) (map[string]any, error) {
	acct, err := c.Store.Resolve(ProviderGitHub, accountID)
	if err != nil {
		return nil, err
	}
	raw, err := c.doGitHubJSON(ctx, acct, http.MethodGet, "/user", nil)
	if err != nil {
		c.Store.UpdateSyncState(ProviderGitHub, acct.ID, "", err.Error())
		return nil, err
	}
	var user map[string]any
	_ = json.Unmarshal(raw, &user)
	c.Store.UpdateSyncState(ProviderGitHub, acct.ID, "", "")
	return map[string]any{
		"ok":      true,
		"account": acct.ID,
		"login":   user["login"],
		"name":    user["name"],
	}, nil
}

// ListRepos lists repositories accessible to the resolved GitHub account.
func (c *GitHubClient) ListRepos(ctx context.Context, accountID string, limit int) ([]map[string]any, error) {
	acct, err := c.Store.Resolve(ProviderGitHub, accountID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	raw, err := c.doGitHubJSON(ctx, acct, http.MethodGet, fmt.Sprintf("/user/repos?sort=updated&per_page=%d", limit), nil)
	if err != nil {
		return nil, err
	}
	var repos []map[string]any
	if err := json.Unmarshal(raw, &repos); err != nil {
		return nil, err
	}
	return repos, nil
}

// ListPRs lists pull requests for owner/repo.
func (c *GitHubClient) ListPRs(ctx context.Context, accountID, repo, state string, limit int) ([]map[string]any, error) {
	ownerRepo, err := normalizeGitHubRepo(repo)
	if err != nil {
		return nil, err
	}
	acct, err := c.Store.Resolve(ProviderGitHub, accountID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	st := cmp.Or(strings.TrimSpace(state), "open")
	path := fmt.Sprintf("/repos/%s/pulls?state=%s&per_page=%d", ownerRepo, url.QueryEscape(st), limit)
	raw, err := c.doGitHubJSON(ctx, acct, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var prs []map[string]any
	if err := json.Unmarshal(raw, &prs); err != nil {
		return nil, err
	}
	return prs, nil
}

// GetPR gets details of a single pull request.
func (c *GitHubClient) GetPR(ctx context.Context, accountID, repo string, number int) (map[string]any, error) {
	ownerRepo, err := normalizeGitHubRepo(repo)
	if err != nil {
		return nil, err
	}
	if number <= 0 {
		return nil, errors.New("pull request number must be positive")
	}
	acct, err := c.Store.Resolve(ProviderGitHub, accountID)
	if err != nil {
		return nil, err
	}
	raw, err := c.doGitHubJSON(ctx, acct, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d", ownerRepo, number), nil)
	if err != nil {
		return nil, err
	}
	var pr map[string]any
	if err := json.Unmarshal(raw, &pr); err != nil {
		return nil, err
	}
	return pr, nil
}

// ListIssues lists issues for owner/repo.
func (c *GitHubClient) ListIssues(ctx context.Context, accountID, repo, state string, limit int) ([]map[string]any, error) {
	ownerRepo, err := normalizeGitHubRepo(repo)
	if err != nil {
		return nil, err
	}
	acct, err := c.Store.Resolve(ProviderGitHub, accountID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	st := cmp.Or(strings.TrimSpace(state), "open")
	raw, err := c.doGitHubJSON(ctx, acct, http.MethodGet, fmt.Sprintf("/repos/%s/issues?state=%s&per_page=%d", ownerRepo, url.QueryEscape(st), limit), nil)
	if err != nil {
		return nil, err
	}
	var issues []map[string]any
	if err := json.Unmarshal(raw, &issues); err != nil {
		return nil, err
	}
	return issues, nil
}

// ListWorkflowRuns lists recent GitHub Actions workflow runs for owner/repo.
func (c *GitHubClient) ListWorkflowRuns(ctx context.Context, accountID, repo string, limit int) ([]map[string]any, error) {
	ownerRepo, err := normalizeGitHubRepo(repo)
	if err != nil {
		return nil, err
	}
	acct, err := c.Store.Resolve(ProviderGitHub, accountID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	raw, err := c.doGitHubJSON(ctx, acct, http.MethodGet, fmt.Sprintf("/repos/%s/actions/runs?per_page=%d", ownerRepo, limit), nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Runs []map[string]any `json:"workflow_runs"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Runs, nil
}

// CreateIssue opens an issue on owner/repo.
func (c *GitHubClient) CreateIssue(ctx context.Context, accountID, repo, title, body string, labels []string) (map[string]any, error) {
	ownerRepo, err := normalizeGitHubRepo(repo)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(title) == "" {
		return nil, errors.New("title is required")
	}
	acct, err := c.Store.Resolve(ProviderGitHub, accountID)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"title": strings.TrimSpace(title),
		"body":  body,
	}
	if len(labels) > 0 {
		payload["labels"] = labels
	}
	raw, err := c.doGitHubJSON(ctx, acct, http.MethodPost, fmt.Sprintf("/repos/%s/issues", ownerRepo), payload)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

// CommentIssue adds a comment to an issue or PR.
func (c *GitHubClient) CommentIssue(ctx context.Context, accountID, repo string, number int, body string) (map[string]any, error) {
	ownerRepo, err := normalizeGitHubRepo(repo)
	if err != nil {
		return nil, err
	}
	if number <= 0 {
		return nil, errors.New("issue/PR number must be positive")
	}
	if strings.TrimSpace(body) == "" {
		return nil, errors.New("comment body is required")
	}
	acct, err := c.Store.Resolve(ProviderGitHub, accountID)
	if err != nil {
		return nil, err
	}
	raw, err := c.doGitHubJSON(ctx, acct, http.MethodPost, fmt.Sprintf("/repos/%s/issues/%d/comments", ownerRepo, number), map[string]any{"body": body})
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

// MergePR merges a pull request using the requested merge method (merge|squash|rebase).
func (c *GitHubClient) MergePR(ctx context.Context, accountID, repo string, number int, method string) (map[string]any, error) {
	ownerRepo, err := normalizeGitHubRepo(repo)
	if err != nil {
		return nil, err
	}
	if number <= 0 {
		return nil, errors.New("pull request number must be positive")
	}
	acct, err := c.Store.Resolve(ProviderGitHub, accountID)
	if err != nil {
		return nil, err
	}
	mergeMethod := cmp.Or(strings.TrimSpace(method), "squash")
	raw, err := c.doGitHubJSON(ctx, acct, http.MethodPut, fmt.Sprintf("/repos/%s/pulls/%d/merge", ownerRepo, number), map[string]any{
		"merge_method": mergeMethod,
	})
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

// ErrWebhookUnauthorized indicates a missing or invalid GitHub webhook signature.
var ErrWebhookUnauthorized = errors.New("invalid or missing GitHub webhook signature")

// ParseAndVerifyWebhook verifies X-Hub-Signature-256 against configured GitHub webhook secrets
// and normalizes the payload into a FleetEventEnvelope.
func (c *GitHubClient) ParseAndVerifyWebhook(headers http.Header, body []byte) (publish.FleetEventEnvelope, string, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return publish.FleetEventEnvelope{}, "", fmt.Errorf("invalid GitHub webhook JSON: %w", err)
	}

	matchedAcct, ok := c.verifyWebhookSignature(headers.Get("X-Hub-Signature-256"), body)
	if !ok {
		return publish.FleetEventEnvelope{}, "", ErrWebhookUnauthorized
	}

	eventName := strings.TrimSpace(headers.Get("X-GitHub-Event"))
	if eventName == "" {
		eventName = "event"
	}
	deliveryID := strings.TrimSpace(headers.Get("X-GitHub-Delivery"))
	action, _ := raw["action"].(string)
	repoFullName, repoPrivate := extractGitHubRepo(raw)
	actor := extractGitHubActor(raw)
	htmlURL := extractGitHubHTMLURL(raw)

	evType, title := normalizeGitHubEventTypeAndTitle(eventName, action, repoFullName, raw)
	dedupeKey := deliveryID
	if dedupeKey == "" {
		sum := sha256.Sum256(body)
		dedupeKey = "github:" + hex.EncodeToString(sum[:12])
	} else {
		dedupeKey = "github:" + deliveryID
	}

	payload := map[string]any{
		"event":        eventName,
		"action":       action,
		"repo":         repoFullName,
		"repo_private": repoPrivate,
		"actor":        actor,
		"url":          htmlURL,
		"delivery_id":  deliveryID,
	}
	if matchedAcct != "" {
		payload["account"] = matchedAcct
	}

	kind := "vcs"
	if strings.HasPrefix(evType, "bigboi.github.workflow_") || strings.HasPrefix(evType, "bigboi.github.check_") || strings.HasPrefix(evType, "bigboi.github.ci.") {
		kind = "ci"
	}
	visibility := "public"
	if repoPrivate {
		visibility = "private"
	}
	return publish.FleetEventEnvelope{
		SchemaVersion: publish.FleetEventSchemaVersion,
		Type:          evType,
		Kind:          kind,
		Source:        "github",
		Actor:         actor,
		Subject:       repoFullName,
		Severity:      "info",
		Title:         title,
		URL:           htmlURL,
		Links:         buildGitHubWebhookLinks(eventName, repoFullName, htmlURL, raw),
		Visibility:    visibility,
		OccurredAt:    time.Now().UTC().Format(time.RFC3339),
		Entity: &publish.FleetEventEntity{
			Provider: "github",
			Account:  matchedAcct,
			Repo:     repoFullName,
		},
		DedupeKey: dedupeKey,
		Payload:   payload,
	}, matchedAcct, nil
}

func nestedMapInt(raw map[string]any, outer, inner string) int {
	if m, ok := raw[outer].(map[string]any); ok {
		if n, ok := m[inner].(float64); ok && n > 0 {
			return int(n)
		}
	}
	return 0
}

func githubPrimaryLinkLabel(eventName, repoFullName string, raw map[string]any) string {
	switch eventName {
	case "pull_request", "pull_request_review", "pull_request_review_comment":
		if n := nestedMapInt(raw, "pull_request", "number"); n > 0 {
			return fmt.Sprintf("PR #%d", n)
		}
	case "issues", "issue_comment":
		if n := nestedMapInt(raw, "issue", "number"); n > 0 {
			return fmt.Sprintf("Issue #%d", n)
		}
	case "release":
		if rel, ok := raw["release"].(map[string]any); ok {
			if tag, _ := rel["tag_name"].(string); strings.TrimSpace(tag) != "" {
				return "Release " + strings.TrimSpace(tag)
			}
		}
	case "workflow_run", "workflow_job", "check_run":
		return "CI"
	}
	return cmp.Or(repoFullName, "GitHub")
}

func buildGitHubWebhookLinks(eventName, repoFullName, htmlURL string, raw map[string]any) []publish.FleetEventLink {
	var links []publish.FleetEventLink
	if strings.TrimSpace(htmlURL) != "" {
		links = append(links, publish.FleetEventLink{
			Rel:      "source",
			Provider: "github",
			Label:    githubPrimaryLinkLabel(eventName, repoFullName, raw),
			URL:      strings.TrimSpace(htmlURL),
		})
	}
	if repoMap, ok := raw["repository"].(map[string]any); ok {
		if repoURL, _ := repoMap["html_url"].(string); strings.TrimSpace(repoURL) != "" && strings.TrimSpace(repoURL) != strings.TrimSpace(htmlURL) {
			links = append(links, publish.FleetEventLink{
				Rel:      "related",
				Provider: "github",
				Label:    cmp.Or(repoFullName, "GitHub"),
				URL:      strings.TrimSpace(repoURL),
			})
		}
	}
	return links
}

func (c *GitHubClient) verifyWebhookSignature(sigHeader string, body []byte) (string, bool) {
	if c == nil || c.Store == nil {
		return "", true
	}
	type candidateSecret struct {
		acctID string
		secret string
	}
	var secrets []candidateSecret
	seen := map[string]bool{}
	for _, a := range c.Store.List(ProviderGitHub) {
		sec := strings.TrimSpace(a.WebhookSecret)
		if a.Enabled && sec != "" {
			secrets = append(secrets, candidateSecret{acctID: a.ID, secret: sec})
			seen[sec] = true
		}
	}
	if envSec := strings.TrimSpace(c.Store.Defaults().GitHubWebhookSecret); envSec != "" && !seen[envSec] {
		secrets = append(secrets, candidateSecret{acctID: "default", secret: envSec})
	}
	if len(secrets) == 0 {
		return "default", true
	}
	sigHex := strings.TrimPrefix(strings.TrimSpace(sigHeader), "sha256=")
	sigBytes, err := hex.DecodeString(sigHex)
	if err != nil || len(sigBytes) == 0 {
		return "", false
	}
	for _, cand := range secrets {
		mac := hmac.New(sha256.New, []byte(cand.secret))
		_, _ = mac.Write(body)
		if hmac.Equal(mac.Sum(nil), sigBytes) {
			return cand.acctID, true
		}
	}
	return "", false
}

// MCPHandler serves the Streamable HTTP MCP server for GitHub (big-boi-github).
func (c *GitHubClient) MCPHandler() http.Handler {
	return newMCPHTTPHandler("big-boi-github", githubToolCatalog(), c.callMCPTool)
}

func githubToolCatalog() []mcpToolDefinition {
	acctProp := map[string]any{"type": "string", "description": "Optional github account id (defaults to default enabled account)"}
	repoProp := map[string]any{"type": "string", "description": "Repository in owner/name format"}
	return []mcpToolDefinition{
		{
			Name:        "github_list_accounts",
			Description: "List configured GitHub accounts with usernames, enabled status, and default indicator.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "github_list_repos",
			Description: "List repositories accessible to a GitHub account.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account": acctProp,
					"limit":   map[string]any{"type": "integer"},
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "github_list_prs",
			Description: "List pull requests for a repository.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo"},
				"properties": map[string]any{
					"account": acctProp,
					"repo":    repoProp,
					"state":   map[string]any{"type": "string", "enum": []string{"open", "closed", "all"}},
					"limit":   map[string]any{"type": "integer"},
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "github_get_pr",
			Description: "Get details of a pull request by number.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo", "number"},
				"properties": map[string]any{
					"account": acctProp,
					"repo":    repoProp,
					"number":  map[string]any{"type": "integer"},
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "github_list_issues",
			Description: "List issues for a repository.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo"},
				"properties": map[string]any{
					"account": acctProp,
					"repo":    repoProp,
					"state":   map[string]any{"type": "string", "enum": []string{"open", "closed", "all"}},
					"limit":   map[string]any{"type": "integer"},
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "github_list_workflow_runs",
			Description: "List recent GitHub Actions workflow runs for a repository.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo"},
				"properties": map[string]any{
					"account": acctProp,
					"repo":    repoProp,
					"limit":   map[string]any{"type": "integer"},
				},
			},
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
		},
		{
			Name:        "github_create_issue",
			Description: "Open a new GitHub issue on owner/repo.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo", "title"},
				"properties": map[string]any{
					"account": acctProp,
					"repo":    repoProp,
					"title":   map[string]any{"type": "string"},
					"body":    map[string]any{"type": "string"},
					"labels":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		},
		{
			Name:        "github_comment_issue",
			Description: "Post a comment on a GitHub issue or pull request.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo", "number", "body"},
				"properties": map[string]any{
					"account": acctProp,
					"repo":    repoProp,
					"number":  map[string]any{"type": "integer"},
					"body":    map[string]any{"type": "string"},
				},
			},
		},
		{
			Name:        "github_merge_pr",
			Description: "Merge a pull request on owner/repo.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"repo", "number"},
				"properties": map[string]any{
					"account": acctProp,
					"repo":    repoProp,
					"number":  map[string]any{"type": "integer"},
					"method":  map[string]any{"type": "string", "enum": []string{"squash", "merge", "rebase"}},
				},
			},
			Annotations: &mcpToolAnnotations{DestructiveHint: true},
		},
	}
}

func (c *GitHubClient) callMCPTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
	switch name {
	case "github_list_accounts":
		return marshalMCPText(map[string]any{"accounts": c.Store.ListPublic(ProviderGitHub)})
	case "github_list_repos":
		var a struct {
			Account string `json:"account"`
			Limit   int    `json:"limit"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		repos, err := c.ListRepos(ctx, a.Account, a.Limit)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(map[string]any{"repos": repos})
	case "github_list_prs":
		var a struct {
			Account string `json:"account"`
			Repo    string `json:"repo"`
			State   string `json:"state"`
			Limit   int    `json:"limit"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		prs, err := c.ListPRs(ctx, a.Account, a.Repo, a.State, a.Limit)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(map[string]any{"pull_requests": prs})
	case "github_get_pr":
		var a struct {
			Account string `json:"account"`
			Repo    string `json:"repo"`
			Number  int    `json:"number"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		pr, err := c.GetPR(ctx, a.Account, a.Repo, a.Number)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(pr)
	case "github_list_issues":
		var a struct {
			Account string `json:"account"`
			Repo    string `json:"repo"`
			State   string `json:"state"`
			Limit   int    `json:"limit"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		issues, err := c.ListIssues(ctx, a.Account, a.Repo, a.State, a.Limit)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(map[string]any{"issues": issues})
	case "github_list_workflow_runs":
		var a struct {
			Account string `json:"account"`
			Repo    string `json:"repo"`
			Limit   int    `json:"limit"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		runs, err := c.ListWorkflowRuns(ctx, a.Account, a.Repo, a.Limit)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(map[string]any{"workflow_runs": runs})
	case "github_create_issue":
		var a struct {
			Account string   `json:"account"`
			Repo    string   `json:"repo"`
			Title   string   `json:"title"`
			Body    string   `json:"body"`
			Labels  []string `json:"labels"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		issue, err := c.CreateIssue(ctx, a.Account, a.Repo, a.Title, a.Body, a.Labels)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(issue)
	case "github_comment_issue":
		var a struct {
			Account string `json:"account"`
			Repo    string `json:"repo"`
			Number  int    `json:"number"`
			Body    string `json:"body"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		res, err := c.CommentIssue(ctx, a.Account, a.Repo, a.Number, a.Body)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(res)
	case "github_merge_pr":
		var a struct {
			Account string `json:"account"`
			Repo    string `json:"repo"`
			Number  int    `json:"number"`
			Method  string `json:"method"`
		}
		if err := json.Unmarshal(nonEmptyArgs(rawArgs), &a); err != nil {
			return err.Error(), true
		}
		res, err := c.MergePR(ctx, a.Account, a.Repo, a.Number, a.Method)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(res)
	default:
		return "unknown tool: " + name, true
	}
}

func normalizeGitHubRepo(repo string) (string, error) {
	parts := strings.Split(strings.Trim(strings.TrimSpace(repo), "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", fmt.Errorf("invalid repo %q: expected owner/name", repo)
	}
	return url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]), nil
}

func extractGitHubRepo(raw map[string]any) (string, bool) {
	r, ok := raw["repository"].(map[string]any)
	if !ok {
		return "", false
	}
	full, _ := r["full_name"].(string)
	priv, _ := r["private"].(bool)
	return full, priv
}

func extractGitHubActor(raw map[string]any) string {
	s, ok := raw["sender"].(map[string]any)
	if !ok {
		return ""
	}
	login, _ := s["login"].(string)
	return login
}

func extractGitHubHTMLURL(raw map[string]any) string {
	for _, key := range []string{"pull_request", "issue", "release", "workflow_run", "workflow_job", "check_run", "repository"} {
		if m, ok := raw[key].(map[string]any); ok {
			if u, _ := m["html_url"].(string); u != "" {
				return u
			}
		}
	}
	if u, _ := raw["compare"].(string); u != "" {
		return u
	}
	return ""
}

func normalizeGitHubEventTypeAndTitle(eventName, action, repo string, raw map[string]any) (string, string) {
	repoLabel := cmp.Or(repo, "github")
	switch eventName {
	case "pull_request":
		pr, _ := raw["pull_request"].(map[string]any)
		merged, _ := pr["merged"].(bool)
		prTitle, _ := pr["title"].(string)
		numF, _ := pr["number"].(float64)
		numStr := ""
		if numF > 0 {
			numStr = "#" + strconv.Itoa(int(numF)) + " "
		}
		if action == "closed" && merged {
			return "bigboi.github.pr.merged", fmt.Sprintf("Merged PR %s%s on %s", numStr, prTitle, repoLabel)
		}
		return "bigboi.github.pr." + cmp.Or(action, "updated"), fmt.Sprintf("PR %s %s%s on %s", cmp.Or(action, "updated"), numStr, prTitle, repoLabel)
	case "release":
		rel, _ := raw["release"].(map[string]any)
		tag, _ := rel["tag_name"].(string)
		return "bigboi.github.release", fmt.Sprintf("Release %s (%s) on %s", cmp.Or(tag, "tagged"), cmp.Or(action, "published"), repoLabel)
	case "workflow_run":
		wr, _ := raw["workflow_run"].(map[string]any)
		name, _ := wr["name"].(string)
		return "bigboi.github.workflow_run." + cmp.Or(action, "updated"), fmt.Sprintf("Workflow %s %s on %s", cmp.Or(name, "run"), cmp.Or(action, "updated"), repoLabel)
	case "workflow_job":
		wj, _ := raw["workflow_job"].(map[string]any)
		name, _ := wj["name"].(string)
		return "bigboi.github.workflow_job", fmt.Sprintf("Workflow job %s (%s) on %s", cmp.Or(name, "job"), cmp.Or(action, "updated"), repoLabel)
	case "check_run":
		cr, _ := raw["check_run"].(map[string]any)
		name, _ := cr["name"].(string)
		return "bigboi.github.check_run." + cmp.Or(action, "updated"), fmt.Sprintf("Check %s %s on %s", cmp.Or(name, "run"), cmp.Or(action, "updated"), repoLabel)
	case "issues":
		iss, _ := raw["issue"].(map[string]any)
		iTitle, _ := iss["title"].(string)
		return "bigboi.github.issue." + cmp.Or(action, "updated"), fmt.Sprintf("Issue %s: %s (%s)", cmp.Or(action, "updated"), cmp.Or(iTitle, "issue"), repoLabel)
	case "push":
		ref, _ := raw["ref"].(string)
		return "bigboi.github.push", fmt.Sprintf("Push to %s on %s", cmp.Or(ref, "branch"), repoLabel)
	default:
		suffix := eventName
		if action != "" {
			suffix += "." + action
		}
		return "bigboi.github." + suffix, fmt.Sprintf("GitHub %s on %s", suffix, repoLabel)
	}
}
