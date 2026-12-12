package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/auth"
)

func registerAuthRoutes(mux *http.ServeMux, d *serverDeps) {
	mux.HandleFunc("GET /auth/login", handleLogin(d.cfg))
	mux.HandleFunc("GET /auth/callback", handleCallback(d.cfg, d.verifier))
	mux.HandleFunc("POST /auth/logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name:     auth.SessionCookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Secure:   isSecureRequest(r, d.cfg),
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /auth/me", func(w http.ResponseWriter, r *http.Request) {
		user, ok := auth.ResolveSessionUser(r, d.cfg.Auth)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"authenticated": false, "user": nil})
			return
		}
		fleetURL := d.cfg.FleetUIURL
		if fleetURL == "" {
			fleetURL = "https://fleet.datbdo.com"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": true,
			"user":          user,
			"fleetUrl":      fleetURL,
		})
	})
}

func sanitizeStudioNextPath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") || strings.ContainsAny(trimmed, "\r\n\\") {
		return "/"
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return "/"
	}
	cleanPath := path.Clean(parsed.Path)
	for _, reserved := range []string{"/auth", "/api", "/internal", "/mcp", "/healthz"} {
		if cleanPath == reserved || strings.HasPrefix(cleanPath, reserved+"/") {
			return "/"
		}
	}
	return parsed.RequestURI()
}

func handleLogin(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		nextPath := sanitizeStudioNextPath(r.URL.Query().Get("next"))
		if cfg.Auth.DevBypassAuth {
			http.Redirect(w, r, nextPath, http.StatusFound)
			return
		}
		state, err := auth.RandomState()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		nonce, err := auth.RandomState()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		pkce, err := auth.CreatePKCEPair()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		pkceJSON, _ := json.Marshal(map[string]string{
			"state":    state,
			"nonce":    nonce,
			"verifier": pkce.Verifier,
			"next":     nextPath,
		})
		http.SetCookie(w, &http.Cookie{
			Name:     auth.PKCECookieName,
			Value:    url.QueryEscape(string(pkceJSON)),
			Path:     "/",
			HttpOnly: true,
			Secure:   isSecureRequest(r, cfg),
			SameSite: http.SameSiteLaxMode,
			MaxAge:   300,
		})
		target, err := auth.BuildAuthorizeURLWithNonce(cfg.Auth, state, pkce.Challenge, nonce)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		http.Redirect(w, r, target, http.StatusFound)
	}
}

func clearPKCECookie(w http.ResponseWriter, r *http.Request, cfg Config) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.PKCECookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   isSecureRequest(r, cfg),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func handleCallback(cfg Config, verifier auth.TokenVerifier) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		state := r.URL.Query().Get("state")
		pkceCookie, err := r.Cookie(auth.PKCECookieName)
		if code == "" || state == "" || err != nil {
			clearPKCECookie(w, r, cfg)
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Missing OIDC callback parameters"})
			return
		}
		unescaped, _ := url.QueryUnescape(pkceCookie.Value)
		var pkceData struct {
			State    string `json:"state"`
			Nonce    string `json:"nonce"`
			Verifier string `json:"verifier"`
			Next     string `json:"next"`
		}
		if err := json.Unmarshal([]byte(unescaped), &pkceData); err != nil || pkceData.State == "" ||
			len(pkceData.State) != len(state) || subtle.ConstantTimeCompare([]byte(pkceData.State), []byte(state)) != 1 {
			clearPKCECookie(w, r, cfg)
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid OIDC state"})
			return
		}
		idToken, err := auth.ExchangeAuthorizationCode(r.Context(), cfg.Auth, code, pkceData.Verifier)
		if err != nil {
			clearPKCECookie(w, r, cfg)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		if verifier == nil {
			clearPKCECookie(w, r, cfg)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "OIDC verifier not configured"})
			return
		}
		var user auth.SessionUser
		if nv, ok := verifier.(auth.NonceTokenVerifier); ok {
			user, err = nv.VerifyIDTokenWithNonce(r.Context(), idToken, pkceData.Nonce)
		} else {
			user, err = verifier.VerifyIDToken(r.Context(), idToken)
			if err == nil && pkceData.Nonce != "" && user.Nonce != "" &&
				(len(user.Nonce) != len(pkceData.Nonce) || subtle.ConstantTimeCompare([]byte(user.Nonce), []byte(pkceData.Nonce)) != 1) {
				err = errors.New("id_token nonce mismatch")
			}
		}
		if err != nil {
			clearPKCECookie(w, r, cfg)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
			return
		}
		if !auth.IsUserAllowed(user, cfg.Auth) {
			clearPKCECookie(w, r, cfg)
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "User not allowed"})
			return
		}
		signed, err := auth.SignSessionCookie(user, cfg.Auth.SessionSecret)
		if err != nil {
			clearPKCECookie(w, r, cfg)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		clearPKCECookie(w, r, cfg)
		http.SetCookie(w, &http.Cookie{
			Name:     auth.SessionCookieName,
			Value:    signed,
			Path:     "/",
			HttpOnly: true,
			Secure:   isSecureRequest(r, cfg),
			SameSite: http.SameSiteLaxMode,
			MaxAge:   86400 * 7,
		})
		http.Redirect(w, r, sanitizeStudioNextPath(pkceData.Next), http.StatusFound)
	}
}

func parseAllowedMeshOrigin(origin string, devMode bool) (string, bool) {
	trimmed := strings.TrimSpace(origin)
	if trimmed == "" || strings.EqualFold(trimmed, "null") {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", false
	}
	if scheme == "https" {
		if u.Port() != "" {
			return "", false
		}
		if host == "datbdo.com" || (strings.HasSuffix(host, ".datbdo.com") && len(host) > len(".datbdo.com") && !strings.HasPrefix(host, ".")) {
			return trimmed, true
		}
		return "", false
	}
	if devMode && scheme == "http" {
		if host == "localhost" || host == "127.0.0.1" {
			return trimmed, true
		}
	}
	return "", false
}

func applyMeshCORS(w http.ResponseWriter, origin string, devMode bool) {
	w.Header().Add("Vary", "Origin")
	allowedOrigin, ok := parseAllowedMeshOrigin(origin, devMode)
	if !ok {
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
	w.Header().Set("Access-Control-Allow-Credentials", "true")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
	w.Header().Set("Access-Control-Allow-Private-Network", "true")
}

func isLoopbackRequest(r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("X-Forwarded-For")) != "" ||
		strings.TrimSpace(r.Header.Get("X-Forwarded-Host")) != "" ||
		strings.TrimSpace(r.Header.Get("Forwarded")) != "" {
		return false
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

func isSecureRequest(r *http.Request, cfg Config) bool {
	if !cfg.Auth.DevBypassAuth {
		return true
	}
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func isLocalDevOrigin(origin string) bool {
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if !strings.EqualFold(u.Scheme, "http") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func isSameOriginStudio(r *http.Request, origin string, cfg Config) bool {
	trimmed := strings.TrimSpace(origin)
	if trimmed == "" || strings.EqualFold(trimmed, "null") {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	originHost := strings.ToLower(strings.TrimSpace(u.Host))
	if originHost == "" {
		return false
	}
	reqHost := strings.ToLower(strings.TrimSpace(r.Host))
	if reqHost != "" && originHost == reqHost {
		if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
			return scheme == "https"
		}
		return true
	}
	if redir := strings.TrimSpace(cfg.Auth.RedirectURI); redir != "" {
		if ru, rErr := url.Parse(redir); rErr == nil && strings.EqualFold(ru.Scheme, scheme) && strings.EqualFold(ru.Host, originHost) {
			return true
		}
	}
	return false
}

func csrfProtect(cfg Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			next.ServeHTTP(w, r)
			return
		}
		p := r.URL.Path
		protected := p == "/mcp" ||
			p == "/auth/logout" ||
			strings.HasPrefix(p, "/internal/") ||
			strings.HasPrefix(p, "/api/")
		if !protected {
			next.ServeHTTP(w, r)
			return
		}
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}
		if p == "/api/references" {
			if isSameOriginStudio(r, origin, cfg) {
				next.ServeHTTP(w, r)
				return
			}
			if _, ok := parseAllowedMeshOrigin(origin, cfg.Auth.DevBypassAuth); ok {
				next.ServeHTTP(w, r)
				return
			}
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-origin request rejected"})
			return
		}
		if !isSameOriginStudio(r, origin, cfg) && (!cfg.Auth.DevBypassAuth || !isLocalDevOrigin(origin)) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-origin request rejected"})
			return
		}
		next.ServeHTTP(w, r)
	})
}
