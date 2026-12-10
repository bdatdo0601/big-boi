// Package auth implements Pocket ID OIDC PKCE and HMAC session cookie middleware.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

const (
	// SessionCookieName is the HTTP-only cookie storing the signed SessionUser.
	SessionCookieName = "bigboi_session"
	// PKCECookieName stores short-lived OIDC PKCE state and verifier.
	PKCECookieName = "bigboi_pkce"
)

// SessionUser represents an authenticated user stored in the signed session cookie.
type SessionUser struct {
	Sub   string `json:"sub"`
	Email string `json:"email,omitempty"`
	Name  string `json:"name,omitempty"`
	Exp   int64  `json:"exp"`
}

// Config configures Pocket ID OIDC and session cookies.
type Config struct {
	IssuerURL     string
	ClientID      string
	ClientSecret  string
	RedirectURI   string
	SessionSecret string
	DevBypassAuth bool
	HTTPClient    *http.Client
}

// TokenVerifier verifies an OIDC ID token and extracts a SessionUser.
type TokenVerifier interface {
	VerifyIDToken(ctx context.Context, rawIDToken string) (SessionUser, error)
}

type oidcTokenVerifier struct {
	issuer   string
	clientID string
	client   *http.Client
}

// NewOIDCTokenVerifier creates a remote JWKS verifier backed by Pocket ID discovery.
func NewOIDCTokenVerifier(issuerURL, clientID string, httpClient *http.Client) TokenVerifier {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &oidcTokenVerifier{
		issuer:   strings.TrimRight(strings.TrimSpace(issuerURL), "/"),
		clientID: strings.TrimSpace(clientID),
		client:   httpClient,
	}
}

func (v *oidcTokenVerifier) VerifyIDToken(ctx context.Context, rawIDToken string) (SessionUser, error) {
	ctx = oidc.ClientContext(ctx, v.client)
	provider, err := oidc.NewProvider(ctx, v.issuer)
	if err != nil {
		return SessionUser{}, fmt.Errorf("oidc discovery %s: %w", v.issuer, err)
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: v.clientID})
	tok, err := verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return SessionUser{}, fmt.Errorf("verify id_token: %w", err)
	}
	var claims struct {
		Sub   string `json:"sub"`
		Email string `json:"email"`
		Name  string `json:"name"`
	}
	if err := tok.Claims(&claims); err != nil {
		return SessionUser{}, err
	}
	if claims.Sub == "" {
		return SessionUser{}, errors.New("id_token missing sub claim")
	}
	return SessionUser{
		Sub:   claims.Sub,
		Email: claims.Email,
		Name:  claims.Name,
		Exp:   tok.Expiry.Unix(),
	}, nil
}

// PKCEPair holds a code verifier and its S256 challenge.
type PKCEPair struct {
	Verifier  string `json:"verifier"`
	Challenge string `json:"challenge"`
}

// CreatePKCEPair generates a cryptographically random PKCE verifier/challenge pair.
func CreatePKCEPair() (PKCEPair, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return PKCEPair{}, err
	}
	verifier := base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	return PKCEPair{Verifier: verifier, Challenge: challenge}, nil
}

// RandomState generates a random URL-safe OIDC state token.
func RandomState() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// BuildAuthorizeURL returns the Pocket ID OIDC authorization URL.
func BuildAuthorizeURL(cfg Config, state, codeChallenge string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.IssuerURL), "/")
	u, err := url.Parse(base + "/authorize")
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", cfg.ClientID)
	q.Set("redirect_uri", cfg.RedirectURI)
	q.Set("scope", "openid profile email")
	q.Set("state", state)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// ExchangeAuthorizationCode exchanges an OIDC authorization code for an id_token.
func ExchangeAuthorizationCode(ctx context.Context, cfg Config, code, codeVerifier string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.IssuerURL), "/")
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {cfg.ClientID},
		"redirect_uri":  {cfg.RedirectURI},
		"code":          {code},
		"code_verifier": {codeVerifier},
	}
	if cfg.ClientSecret != "" {
		form.Set("client_secret", cfg.ClientSecret)
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/oidc/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("pocket id token exchange failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		IDToken string `json:"id_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.IDToken == "" {
		return "", errors.New("token exchange response missing id_token")
	}
	return out.IDToken, nil
}

// SignSessionCookie signs a SessionUser with HMAC-SHA256.
func SignSessionCookie(user SessionUser, secret string) (string, error) {
	raw, err := json.Marshal(user)
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(payloadB64))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return payloadB64 + "." + sig, nil
}

// VerifySessionCookie verifies the HMAC signature and expiration of a session cookie.
func VerifySessionCookie(cookieValue, secret string, nowEpoch int64) (SessionUser, bool) {
	if cookieValue == "" || secret == "" {
		return SessionUser{}, false
	}
	dot := strings.IndexByte(cookieValue, '.')
	if dot <= 0 || dot >= len(cookieValue)-1 {
		return SessionUser{}, false
	}
	payloadB64 := cookieValue[:dot]
	providedSig := cookieValue[dot+1:]

	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(payloadB64))
	expectedSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	if len(providedSig) != len(expectedSig) || subtle.ConstantTimeCompare([]byte(providedSig), []byte(expectedSig)) != 1 {
		return SessionUser{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return SessionUser{}, false
	}
	var user SessionUser
	if err := json.Unmarshal(raw, &user); err != nil {
		return SessionUser{}, false
	}
	if user.Sub == "" || user.Exp <= nowEpoch {
		return SessionUser{}, false
	}
	return user, true
}

// ResolveSessionUser returns the authenticated user (or local dev user when DevBypassAuth is enabled).
func ResolveSessionUser(r *http.Request, cfg Config) (SessionUser, bool) {
	if cfg.DevBypassAuth {
		return SessionUser{
			Sub:   "local-dev-user",
			Email: "dev@example.com",
			Name:  "Local Dev User",
			Exp:   time.Now().Add(24 * time.Hour).Unix(),
		}, true
	}
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil {
		return SessionUser{}, false
	}
	return VerifySessionCookie(cookie.Value, cfg.SessionSecret, time.Now().Unix())
}
