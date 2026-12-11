package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionCookieSignAndVerify(t *testing.T) {
	secret := "test-secret-key-0123456789"
	now := int64(1_700_000_000)
	user := SessionUser{
		Sub:   "user-1",
		Email: "user@example.com",
		Name:  "Example User",
		Exp:   now + 3600,
	}

	cookie, err := SignSessionCookie(user, secret)
	if err != nil {
		t.Fatalf("SignSessionCookie: %v", err)
	}

	got, ok := VerifySessionCookie(cookie, secret, now)
	if !ok || got.Sub != user.Sub || got.Email != user.Email {
		t.Fatalf("VerifySessionCookie failed: ok=%v got=%+v", ok, got)
	}

	if _, ok := VerifySessionCookie(cookie+"tamper", secret, now); ok {
		t.Fatal("expected tampered cookie to fail verification")
	}

	if _, ok := VerifySessionCookie(cookie, "wrong-secret", now); ok {
		t.Fatal("expected wrong secret to fail verification")
	}

	if _, ok := VerifySessionCookie(cookie, secret, now+7200); ok {
		t.Fatal("expected expired cookie to fail verification")
	}
}

func TestPKCEAndExchangeCode(t *testing.T) {
	pair, err := CreatePKCEPair()
	if err != nil || pair.Verifier == "" || pair.Challenge == "" || pair.Verifier == pair.Challenge {
		t.Fatalf("CreatePKCEPair failed: %+v err=%v", pair, err)
	}

	cfg := Config{
		IssuerURL:   "https://auth.example.com",
		ClientID:    "client-123",
		RedirectURI: "https://studio.example.com/auth/callback",
	}
	authURL, err := BuildAuthorizeURL(cfg, "state-xyz", pair.Challenge)
	if err != nil || !strings.Contains(authURL, "code_challenge_method=S256") || !strings.Contains(authURL, "state=state-xyz") {
		t.Fatalf("unexpected authorize url: %s err=%v", authURL, err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/oidc/token" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("ParseForm: %v", err)
		}
		if r.Form.Get("code") != "code-abc" || r.Form.Get("code_verifier") != pair.Verifier {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id_token":"mock-jwt-token"}`))
	}))
	defer srv.Close()

	cfg.IssuerURL = srv.URL
	cfg.HTTPClient = srv.Client()
	tok, err := ExchangeAuthorizationCode(context.Background(), cfg, "code-abc", pair.Verifier)
	if err != nil || tok != "mock-jwt-token" {
		t.Fatalf("ExchangeAuthorizationCode failed: tok=%q err=%v", tok, err)
	}
}

func TestDevBypassResolveUser(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/posts", nil)
	if _, ok := ResolveSessionUser(req, Config{SessionSecret: "s"}); ok {
		t.Fatal("expected unauthenticated request to fail without bypass")
	}
	u, ok := ResolveSessionUser(req, Config{DevBypassAuth: true})
	if !ok || u.Sub == "" || u.Exp <= time.Now().Unix() {
		t.Fatalf("expected dev bypass user, got %+v ok=%v", u, ok)
	}
}

func TestOIDCProviderCachingNonceAndAllowlists(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	var discoveryHits atomic.Int32
	var srvURL string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		discoveryHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                srvURL,
			"authorization_endpoint":                srvURL + "/authorize",
			"token_endpoint":                        srvURL + "/api/oidc/token",
			"jwks_uri":                              srvURL + "/jwks.json",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /jwks.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		eBytes := big.NewInt(int64(priv.PublicKey.E)).Bytes()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{
				{
					"kty": "RSA",
					"use": "sig",
					"alg": "RS256",
					"kid": "k1",
					"n":   base64.RawURLEncoding.EncodeToString(priv.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(eBytes),
				},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL

	signToken := func(nonce string) string {
		hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": "k1"})
		claims, _ := json.Marshal(map[string]any{
			"iss":   srvURL,
			"sub":   "sub-allowed",
			"aud":   "client-123",
			"email": "Owner@Example.com",
			"name":  "Owner",
			"nonce": nonce,
			"iat":   time.Now().Unix(),
			"exp":   time.Now().Add(time.Hour).Unix(),
		})
		unsigned := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(claims)
		h := sha256.Sum256([]byte(unsigned))
		sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, h[:])
		if err != nil {
			t.Fatal(err)
		}
		return unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)
	}

	authURL, err := BuildAuthorizeURLWithNonce(Config{
		IssuerURL:   srvURL,
		ClientID:    "client-123",
		RedirectURI: "https://studio.example.com/auth/callback",
	}, "state-1", "chal-1", "nonce-123")
	if err != nil || !strings.Contains(authURL, "nonce=nonce-123") {
		t.Fatalf("expected nonce in authorize url, got %q err=%v", authURL, err)
	}

	verifier := NewOIDCTokenVerifier(srvURL, "client-123", srv.Client()).(NonceTokenVerifier)
	tok1 := signToken("nonce-123")
	u1, err := verifier.VerifyIDTokenWithNonce(context.Background(), tok1, "nonce-123")
	if err != nil || u1.Sub != "sub-allowed" {
		t.Fatalf("VerifyIDTokenWithNonce failed: u=%+v err=%v", u1, err)
	}
	if _, err := verifier.VerifyIDTokenWithNonce(context.Background(), tok1, "wrong-nonce"); err == nil {
		t.Fatal("expected nonce mismatch to fail")
	}
	if discoveryHits.Load() != 1 {
		t.Fatalf("expected OIDC provider discovery cached (1 hit), got %d", discoveryHits.Load())
	}

	// Allowlist checks.
	cfgAllowEmail := Config{AllowedEmails: []string{"owner@example.com"}}
	if !IsUserAllowed(u1, cfgAllowEmail) {
		t.Fatal("expected case-insensitive email allowlist match")
	}
	if IsUserAllowed(SessionUser{Sub: "other", Email: "attacker@example.com"}, cfgAllowEmail) {
		t.Fatal("expected non-allowlisted email rejected")
	}
	cfgAllowSub := Config{AllowedSubs: []string{"sub-allowed"}}
	if !IsUserAllowed(u1, cfgAllowSub) {
		t.Fatal("expected sub allowlist match")
	}
	if IsUserAllowed(SessionUser{Sub: "sub-other", Email: "owner@example.com"}, cfgAllowSub) {
		t.Fatal("expected non-allowlisted sub rejected")
	}
}
