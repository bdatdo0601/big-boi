package server

import (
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
	mux.HandleFunc("POST /auth/logout", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"logout_url": "/_fleet/auth/logout",
		})
	})
	mux.HandleFunc("GET /auth/me", func(w http.ResponseWriter, r *http.Request) {
		user, ok := auth.ResolveSessionUser(r.Context(), r, d.cfg.Auth, d.verifier)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"authenticated": false, "user": nil})
			return
		}
		eff := d.resolveEffectiveSiteSettings()
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": true,
			"user":          user,
			"fleetUrl":      eff.FleetURL,
			"studioUrl":     eff.StudioURL,
			"publicOrigin":  eff.PublicOrigin,
			"ownerName":     eff.OwnerName,
			"siteTitle":     eff.SiteTitle,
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
		http.Redirect(w, r, "/_fleet/auth/login?return_to="+url.QueryEscape(nextPath), http.StatusFound)
	}
}

func applyMeshCORSWithConfig(w http.ResponseWriter, origin string, devMode bool, allowedOrigins []string) {
	w.Header().Add("Vary", "Origin")
	allowedOrigin, ok := parseAllowedMeshOriginWithConfig(origin, devMode, allowedOrigins)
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
	if studio := strings.TrimSpace(cfg.StudioURL); studio != "" {
		if su, sErr := url.Parse(studio); sErr == nil && strings.EqualFold(su.Scheme, scheme) && strings.EqualFold(su.Host, originHost) {
			return true
		}
	}
	return false
}

func csrfProtect(d *serverDeps, next http.Handler) http.Handler {
	cfg := d.cfg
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
			eff := d.resolveEffectiveSiteSettings()
			if _, ok := parseAllowedMeshOriginWithConfig(origin, cfg.Auth.DevBypassAuth, eff.AllowedOrigins); ok {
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
