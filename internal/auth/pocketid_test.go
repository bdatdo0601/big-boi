package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSessionCookieSignAndVerify(t *testing.T) {
	secret := "test-secret-key-0123456789"
	now := int64(1_700_000_000)
	user := SessionUser{
		Sub:   "user-1",
		Email: "dat@datbdo.com",
		Name:  "Dat Do",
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
		IssuerURL:   "https://auth.fleet.datbdo.com",
		ClientID:    "client-123",
		RedirectURI: "https://bigboi.fleet.datbdo.com/auth/callback",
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
