package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestJWKSIdentityVerifierAndKeyRotation(t *testing.T) {
	pub1, priv1, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub2, priv2, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	var useSecond atomic.Bool
	var jwksHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		jwksHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		active := pub1
		if useSecond.Load() {
			active = pub2
		}
		raw, _ := BuildJWKSJSON(active)
		_, _ = w.Write(raw)
	}))
	defer srv.Close()

	cfg := Config{
		JWKSURL:    srv.URL,
		HTTPClient: srv.Client(),
	}
	verifier := NewJWKSIdentityVerifier(cfg)

	tok1, err := SignTestIdentityJWT(priv1, IdentityIssuer, "human", "sub-1", "owner@example.com", []string{"big_boi_admin"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	req1 := httptest.NewRequest(http.MethodGet, "/auth/me", nil)
	req1.Header.Set(HeaderIdentity, tok1)
	u1, ok := ResolveSessionUser(context.Background(), req1, cfg, verifier)
	if !ok || u1.Sub != "sub-1" || u1.Email != "owner@example.com" || u1.ActorType != "human" {
		t.Fatalf("expected human user from JWT 1, got ok=%v user=%+v", ok, u1)
	}

	// Second request hits cached JWKS without another HTTP call.
	if _, ok := ResolveSessionUser(context.Background(), req1, cfg, verifier); !ok || jwksHits.Load() != 1 {
		t.Fatalf("expected JWKS cache hit, hits=%d", jwksHits.Load())
	}

	// Machine actor_type is rejected for Studio browser routes, but accepted by ResolveIdentitySessionUser.
	machTok, _ := SignTestIdentityJWT(priv1, IdentityIssuer, "machine", "laptop", "", nil, 0)
	machReq := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	machReq.Header.Set(HeaderIdentity, machTok)
	if _, ok := ResolveSessionUser(context.Background(), machReq, cfg, verifier); ok {
		t.Fatal("expected machine JWT rejected by ResolveSessionUser")
	}
	if _, ok := ResolveIdentitySessionUser(context.Background(), machReq, cfg, verifier); !ok {
		t.Fatal("expected machine JWT accepted by ResolveIdentitySessionUser")
	}

	// Key rotation triggers refresh on unknown kid.
	useSecond.Store(true)
	tok2, _ := SignTestIdentityJWT(priv2, IdentityIssuer, "human", "sub-2", "owner@example.com", nil, 0)
	req2 := httptest.NewRequest(http.MethodGet, "/auth/me", nil)
	req2.Header.Set(HeaderIdentity, tok2)
	u2, ok := ResolveSessionUser(context.Background(), req2, cfg, verifier)
	if !ok || u2.Sub != "sub-2" || jwksHits.Load() != 2 {
		t.Fatalf("expected JWKS refresh on new kid, ok=%v hits=%d user=%+v", ok, jwksHits.Load(), u2)
	}

	// Expired JWT fails verification.
	expTok, _ := SignTestIdentityJWT(priv2, IdentityIssuer, "human", "sub-2", "owner@example.com", nil, time.Now().Add(-time.Minute).Unix())
	reqExp := httptest.NewRequest(http.MethodGet, "/auth/me", nil)
	reqExp.Header.Set(HeaderIdentity, expTok)
	if _, ok := ResolveSessionUser(context.Background(), reqExp, cfg, verifier); ok {
		t.Fatal("expected expired JWT rejected")
	}
}

func TestStaticPubkeyAndAllowlists(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		IdentityPubKey: base64.RawURLEncoding.EncodeToString(pub),
		AllowedEmails:  []string{"owner@example.com"},
	}
	verifier := NewJWKSIdentityVerifier(cfg)

	tokOK, _ := SignTestIdentityJWT(priv, IdentityIssuer, "human", "sub-1", "Owner@Example.com", nil, 0)
	reqOK := httptest.NewRequest(http.MethodGet, "/api/posts", nil)
	reqOK.Header.Set(HeaderIdentity, tokOK)
	if _, ok := ResolveSessionUser(context.Background(), reqOK, cfg, verifier); !ok {
		t.Fatal("expected allowlisted email + static pubkey to verify offline")
	}

	tokDenied, _ := SignTestIdentityJWT(priv, IdentityIssuer, "human", "sub-2", "intruder@example.com", nil, 0)
	reqDenied := httptest.NewRequest(http.MethodGet, "/api/posts", nil)
	reqDenied.Header.Set(HeaderIdentity, tokDenied)
	if _, ok := ResolveSessionUser(context.Background(), reqDenied, cfg, verifier); ok {
		t.Fatal("expected non-allowlisted email rejected")
	}

	// Dev bypass returns synthetic human user.
	uDev, ok := ResolveSessionUser(context.Background(), httptest.NewRequest(http.MethodGet, "/api/posts", nil), Config{DevBypassAuth: true}, nil)
	if !ok || uDev.Sub == "" || uDev.ActorType != "human" {
		t.Fatalf("expected dev bypass user, got %+v ok=%v", uDev, ok)
	}
}
