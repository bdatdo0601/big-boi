// Package auth verifies Fleet Core Edge Ed25519 identity JWTs (X-Fleet-Identity).
package auth

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/fleethttp"
)

const (
	// HeaderIdentity carries the short-lived Ed25519-signed Fleet Core Edge JWT.
	HeaderIdentity = "X-Fleet-Identity"
	// IdentityIssuer is the default `iss` claim on X-Fleet-Identity tokens.
	IdentityIssuer = "fleet-edge"
	// DefaultJWKSURL is the loopback Fleet daemon JWKS endpoint.
	DefaultJWKSURL = "http://127.0.0.1:7443/v1/auth/jwks"

	jwksCacheTTL = 5 * time.Minute
)

// SessionUser represents an authenticated Fleet identity extracted from X-Fleet-Identity.
type SessionUser struct {
	Sub       string   `json:"sub"`
	Email     string   `json:"email,omitempty"`
	Name      string   `json:"name,omitempty"`
	Groups    []string `json:"groups,omitempty"`
	ActorType string   `json:"actor_type,omitempty"`
	Device    string   `json:"device,omitempty"`
	Exp       int64    `json:"exp"`
}

// Config configures Fleet Core Edge X-Fleet-Identity verification.
type Config struct {
	JWKSURL        string
	IdentityPubKey string
	ExpectedIssuer string
	// SessionSecret encrypts stored OAuth integration tokens in SQLite.
	SessionSecret string
	DevBypassAuth bool
	AllowedEmails []string
	AllowedSubs   []string
	HTTPClient    *http.Client
	Now           func() time.Time
}

// TokenVerifier verifies a raw X-Fleet-Identity JWT and extracts a SessionUser.
type TokenVerifier interface {
	VerifyIdentityJWT(ctx context.Context, rawJWT string) (SessionUser, error)
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid,omitempty"`
}

type identityClaims struct {
	Issuer    string   `json:"iss"`
	IssuedAt  int64    `json:"iat"`
	ExpiresAt int64    `json:"exp"`
	ActorType string   `json:"actor_type"`
	Sub       string   `json:"sub,omitempty"`
	Email     string   `json:"email,omitempty"`
	Groups    []string `json:"groups,omitempty"`
	Device    struct {
		Name string `json:"name"`
	} `json:"device"`
}

// KeyID computes the RFC 7638-style key thumbprint matching Fleet Core Auth.
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return base64.RawURLEncoding.EncodeToString(sum[:12])
}

// DecodePublicKeyBase64 decodes a raw base64url or standard base64 Ed25519 public key.
func DecodePublicKeyBase64(raw string) (ed25519.PublicKey, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("empty Ed25519 public key")
	}
	b, err := base64.RawURLEncoding.DecodeString(trimmed)
	if err != nil {
		b, err = base64.StdEncoding.DecodeString(trimmed)
		if err != nil {
			return nil, fmt.Errorf("decode public key: %w", err)
		}
	}
	if len(b) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid Ed25519 public key size %d", len(b))
	}
	return ed25519.PublicKey(b), nil
}

// BuildJWKSJSON formats pub as a single-key EdDSA JWKS document.
func BuildJWKSJSON(pub ed25519.PublicKey) ([]byte, error) {
	if len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("invalid Ed25519 public key")
	}
	return json.Marshal(map[string]any{
		"keys": []map[string]string{{
			"kty": "OKP",
			"crv": "Ed25519",
			"kid": KeyID(pub),
			"x":   base64.RawURLEncoding.EncodeToString(pub),
			"use": "sig",
			"alg": "EdDSA",
		}},
	})
}

// SignTestIdentityJWT mints a signed Ed25519 X-Fleet-Identity JWT for tests.
func SignTestIdentityJWT(priv ed25519.PrivateKey, iss, actorType, sub, email string, groups []string, exp int64) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("invalid Ed25519 private key")
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return "", errors.New("invalid Ed25519 public key")
	}
	now := time.Now().UTC().Unix()
	if iss == "" {
		iss = IdentityIssuer
	}
	if actorType == "" {
		actorType = "human"
	}
	if exp == 0 {
		exp = now + 60
	}
	hdrBytes, _ := json.Marshal(jwtHeader{Alg: "EdDSA", Typ: "JWT", Kid: KeyID(pub)})
	claims := map[string]any{
		"iss":        iss,
		"iat":        now,
		"exp":        exp,
		"actor_type": actorType,
		"sub":        sub,
		"email":      email,
		"groups":     groups,
		"device":     map[string]any{"name": "laptop"},
	}
	claimBytes, _ := json.Marshal(claims)
	signingInput := base64.RawURLEncoding.EncodeToString(hdrBytes) + "." + base64.RawURLEncoding.EncodeToString(claimBytes)
	sig := ed25519.Sign(priv, []byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

type jwksIdentityVerifier struct {
	jwksURL        string
	expectedIssuer string
	staticKey      ed25519.PublicKey
	staticKID      string
	client         *http.Client
	now            func() time.Time

	mu        sync.Mutex
	keys      map[string]ed25519.PublicKey
	anyKeys   []ed25519.PublicKey
	fetchedAt time.Time
}

// NewJWKSIdentityVerifier verifies X-Fleet-Identity JWTs using a static key and/or Fleet JWKS endpoint.
func NewJWKSIdentityVerifier(cfg Config) TokenVerifier {
	c := cfg.HTTPClient
	if c == nil {
		c = &http.Client{Timeout: 5 * time.Second}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	var staticPub ed25519.PublicKey
	var staticKID string
	if pub, err := DecodePublicKeyBase64(cfg.IdentityPubKey); err == nil {
		staticPub = pub
		staticKID = KeyID(pub)
	}
	jwksURL := strings.TrimSpace(cfg.JWKSURL)
	if jwksURL == "" && len(staticPub) == 0 {
		jwksURL = DefaultJWKSURL
	}
	return &jwksIdentityVerifier{
		jwksURL:        jwksURL,
		expectedIssuer: cmp.Or(strings.TrimSpace(cfg.ExpectedIssuer), IdentityIssuer),
		staticKey:      staticPub,
		staticKID:      staticKID,
		client:         c,
		now:            nowFn,
		keys:           make(map[string]ed25519.PublicKey),
	}
}

func (v *jwksIdentityVerifier) lookupKeys(ctx context.Context, kid string) ([]ed25519.PublicKey, error) {
	if len(v.staticKey) == ed25519.PublicKeySize && (kid == "" || kid == v.staticKID) {
		return []ed25519.PublicKey{v.staticKey}, nil
	}
	if v.jwksURL == "" {
		return nil, errors.New("unknown JWT kid and no JWKS URL configured")
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	now := v.now().UTC()
	stale := v.fetchedAt.IsZero() || now.Sub(v.fetchedAt) >= jwksCacheTTL
	if !stale {
		if kid == "" && len(v.anyKeys) > 0 {
			return append([]ed25519.PublicKey(nil), v.anyKeys...), nil
		}
		if pk, ok := v.keys[kid]; ok {
			return []ed25519.PublicKey{pk}, nil
		}
	}

	if err := v.fetchJWKS(ctx, now); err != nil {
		return nil, err
	}
	if kid == "" {
		if len(v.anyKeys) == 0 {
			return nil, errors.New("JWKS contains no Ed25519 keys")
		}
		return append([]ed25519.PublicKey(nil), v.anyKeys...), nil
	}
	pk, ok := v.keys[kid]
	if !ok {
		return nil, fmt.Errorf("unknown JWT kid %q", kid)
	}
	return []ed25519.PublicKey{pk}, nil
}

func (v *jwksIdentityVerifier) fetchJWKS(ctx context.Context, now time.Time) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.jwksURL, nil)
	if err != nil {
		return err
	}
	fleethttp.AttachLoopbackEdgeHeaders(req, "")
	resp, err := v.client.Do(req)
	if err != nil {
		return fmt.Errorf("fetch fleet JWKS: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("fetch fleet JWKS HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var doc struct {
		Keys []struct {
			Kty string `json:"kty"`
			Crv string `json:"crv"`
			Kid string `json:"kid"`
			X   string `json:"x"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return fmt.Errorf("decode fleet JWKS: %w", err)
	}
	nextKeys := make(map[string]ed25519.PublicKey)
	var nextAny []ed25519.PublicKey
	for _, k := range doc.Keys {
		if !strings.EqualFold(k.Kty, "OKP") || !strings.EqualFold(k.Crv, "Ed25519") {
			continue
		}
		pub, dErr := DecodePublicKeyBase64(k.X)
		if dErr != nil {
			continue
		}
		kid := cmp.Or(strings.TrimSpace(k.Kid), KeyID(pub))
		nextKeys[kid] = pub
		nextAny = append(nextAny, pub)
	}
	v.keys = nextKeys
	v.anyKeys = nextAny
	v.fetchedAt = now
	return nil
}

func (v *jwksIdentityVerifier) VerifyIdentityJWT(ctx context.Context, rawJWT string) (SessionUser, error) {
	parts := strings.Split(strings.TrimSpace(rawJWT), ".")
	if len(parts) != 3 {
		return SessionUser{}, errors.New("malformed X-Fleet-Identity JWT")
	}
	hdrRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return SessionUser{}, fmt.Errorf("decode JWT header: %w", err)
	}
	var hdr jwtHeader
	if err := json.Unmarshal(hdrRaw, &hdr); err != nil {
		return SessionUser{}, fmt.Errorf("parse JWT header: %w", err)
	}
	if hdr.Alg != "EdDSA" {
		return SessionUser{}, fmt.Errorf("unsupported JWT alg %q", hdr.Alg)
	}

	pubs, err := v.lookupKeys(ctx, strings.TrimSpace(hdr.Kid))
	if err != nil {
		return SessionUser{}, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return SessionUser{}, fmt.Errorf("decode JWT signature: %w", err)
	}
	signingInput := []byte(parts[0] + "." + parts[1])
	verified := false
	for _, pub := range pubs {
		if ed25519.Verify(pub, signingInput, sig) {
			verified = true
			break
		}
	}
	if !verified {
		return SessionUser{}, errors.New("invalid X-Fleet-Identity signature")
	}

	claimRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return SessionUser{}, fmt.Errorf("decode JWT claims: %w", err)
	}
	var c identityClaims
	if err := json.Unmarshal(claimRaw, &c); err != nil {
		return SessionUser{}, fmt.Errorf("parse JWT claims: %w", err)
	}
	if c.Issuer != v.expectedIssuer {
		return SessionUser{}, fmt.Errorf("unexpected JWT issuer %q", c.Issuer)
	}
	nowUnix := v.now().UTC().Unix()
	if c.ExpiresAt <= 0 || nowUnix > c.ExpiresAt+5 {
		return SessionUser{}, errors.New("X-Fleet-Identity expired")
	}
	if c.IssuedAt > nowUnix+30 {
		return SessionUser{}, errors.New("X-Fleet-Identity issued in the future")
	}
	sub := cmp.Or(strings.TrimSpace(c.Sub), strings.TrimSpace(c.Device.Name))
	if sub == "" {
		return SessionUser{}, errors.New("X-Fleet-Identity missing sub and device name")
	}
	name := cmp.Or(strings.TrimSpace(c.Email), sub)
	return SessionUser{
		Sub:       sub,
		Email:     strings.TrimSpace(c.Email),
		Name:      name,
		Groups:    c.Groups,
		ActorType: cmp.Or(strings.TrimSpace(c.ActorType), "machine"),
		Device:    strings.TrimSpace(c.Device.Name),
		Exp:       c.ExpiresAt,
	}, nil
}

// IsUserAllowed checks optional BIGBOI_ALLOWED_EMAILS / BIGBOI_ALLOWED_SUBS allowlists.
// When neither allowlist is configured, all authenticated users are permitted.
func IsUserAllowed(user SessionUser, cfg Config) bool {
	var emails []string
	for _, e := range cfg.AllowedEmails {
		if t := strings.TrimSpace(e); t != "" {
			emails = append(emails, t)
		}
	}
	var subs []string
	for _, s := range cfg.AllowedSubs {
		if t := strings.TrimSpace(s); t != "" {
			subs = append(subs, t)
		}
	}
	if len(emails) == 0 && len(subs) == 0 {
		return true
	}
	for _, sub := range subs {
		if user.Sub != "" && user.Sub == sub {
			return true
		}
	}
	if user.Email != "" {
		for _, allowedEmail := range emails {
			if strings.EqualFold(strings.TrimSpace(user.Email), allowedEmail) {
				return true
			}
		}
	}
	return false
}

// ResolveIdentitySessionUser verifies X-Fleet-Identity from r using verifier without honoring DevBypassAuth.
func ResolveIdentitySessionUser(ctx context.Context, r *http.Request, cfg Config, verifier TokenVerifier) (SessionUser, bool) {
	if r == nil || verifier == nil {
		return SessionUser{}, false
	}
	raw := strings.TrimSpace(r.Header.Get(HeaderIdentity))
	if raw == "" {
		return SessionUser{}, false
	}
	user, err := verifier.VerifyIdentityJWT(ctx, raw)
	if err != nil || !IsUserAllowed(user, cfg) {
		return SessionUser{}, false
	}
	return user, true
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

// RandomState generates a random URL-safe OAuth state token.
func RandomState() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// ResolveSessionUser returns an authenticated human user from X-Fleet-Identity (or local dev user when DevBypassAuth is enabled).
func ResolveSessionUser(ctx context.Context, r *http.Request, cfg Config, verifier TokenVerifier) (SessionUser, bool) {
	if cfg.DevBypassAuth {
		return SessionUser{
			Sub:       "local-dev-user",
			Email:     "dev@example.com",
			Name:      "Local Dev User",
			ActorType: "human",
			Exp:       time.Now().Add(24 * time.Hour).Unix(),
		}, true
	}
	user, ok := ResolveIdentitySessionUser(ctx, r, cfg, verifier)
	if !ok || user.ActorType != "human" {
		return SessionUser{}, false
	}
	return user, true
}
