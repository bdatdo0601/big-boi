package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/ingest"
	"github.com/bdatdo0601/big-boi/internal/model"
)

const xOAuthPKCECookieName = "bigboi_x_pkce"

func registerEventStreamRoutes(mux *http.ServeMux, d *serverDeps) {
	handlePullBluesky := func(w http.ResponseWriter, r *http.Request) {
		pullReq := ingest.BlueskyPullRequest{
			Cursor: r.URL.Query().Get("cursor"),
			Handle: r.URL.Query().Get("handle"),
		}
		if r.Method == http.MethodPost && r.Body != nil {
			var bodyReq ingest.BlueskyPullRequest
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&bodyReq); err != nil && err != io.EOF {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
				return
			}
			if bodyReq.Cursor != "" {
				pullReq.Cursor = bodyReq.Cursor
			}
			if bodyReq.Handle != "" {
				pullReq.Handle = bodyReq.Handle
			}
			if bodyReq.Limit > 0 {
				pullReq.Limit = bodyReq.Limit
			}
		}
		handle, handleSource := resolveBlueskyHandle(r.Context(), d.cfg, pullReq.Handle)
		pullReq.Handle = handle
		res, err := ingest.PullBlueskyFeed(r.Context(), ingest.BlueskyPullConfig{
			BaseURL:    d.cfg.BlueskyBaseURL,
			Handle:     handle,
			HTTPClient: d.cfg.HTTPClient,
		}, pullReq)
		if err != nil {
			log.Printf("bluesky pull failed (handle=%q source=%s): %v", handle, handleSource, err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		log.Printf("bluesky pull completed (handle=%q source=%s): events=%d cursor=%q", handle, handleSource, len(res.Events), res.Cursor)
		writeJSON(w, http.StatusOK, res)
	}
	mux.HandleFunc("GET /internal/pull/bluesky", d.requireLocalOrAuth(handlePullBluesky))
	mux.HandleFunc("POST /internal/pull/bluesky", d.requireLocalOrAuth(handlePullBluesky))

	handlePullX := func(w http.ResponseWriter, r *http.Request) {
		pullReq := ingest.XTimelinePullRequest{
			Cursor: r.URL.Query().Get("cursor"),
			Handle: r.URL.Query().Get("handle"),
			UserID: r.URL.Query().Get("userId"),
		}
		if r.Method == http.MethodPost && r.Body != nil {
			var bodyReq ingest.XTimelinePullRequest
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&bodyReq); err != nil && !errors.Is(err, io.EOF) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
				return
			}
			if bodyReq.Cursor != "" {
				pullReq.Cursor = bodyReq.Cursor
			}
			if bodyReq.Handle != "" {
				pullReq.Handle = bodyReq.Handle
			}
			if bodyReq.UserID != "" {
				pullReq.UserID = bodyReq.UserID
			}
			if bodyReq.Limit > 0 {
				pullReq.Limit = bodyReq.Limit
			}
		}
		handle, handleSource := resolveXHandle(r.Context(), d.cfg, pullReq.Handle)
		pullReq.Handle = handle
		xCfg := buildXTimelineConfig(d.cfg, handle, pullReq.UserID, d.xUserCache, d.xTokenStore)
		res, err := ingest.PullXTimeline(r.Context(), xCfg, pullReq)
		if err != nil {
			log.Printf("x pull failed (handle=%q userId=%q source=%s authMode=%q): %v", handle, xCfg.UserID, handleSource, xCfg.AuthMode(), err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		log.Printf("x pull completed (handle=%q userId=%q source=%s authMode=%q): events=%d cursor=%q", handle, xCfg.UserID, handleSource, xCfg.AuthMode(), len(res.Events), res.Cursor)
		writeJSON(w, http.StatusOK, res)
	}
	mux.HandleFunc("GET /internal/pull/x", d.requireLocalOrAuth(handlePullX))
	mux.HandleFunc("POST /internal/pull/x", d.requireLocalOrAuth(handlePullX))

	registerFleetEventStreamAndBlueskyRoutes(mux, d)
}

func resolveBlueskyHandle(ctx context.Context, cfg Config, explicit string) (string, string) {
	if h := strings.TrimSpace(explicit); h != "" {
		return h, "request"
	}
	if h := strings.TrimSpace(cfg.BlueskyHandle); h != "" {
		return h, "env"
	}
	if cfg.Repo != nil {
		if portfolio, _, err := cfg.Repo.GetPortfolio(ctx); err == nil && portfolio != nil {
			if h := ingest.ExtractBlueskyHandle(portfolio.Basic.Profiles); h != "" {
				return h, "portfolio"
			}
		}
	}
	return "", ""
}

func resolveXHandle(ctx context.Context, cfg Config, explicit string) (string, string) {
	if h := strings.TrimPrefix(strings.TrimSpace(explicit), "@"); h != "" {
		return h, "request"
	}
	if h := strings.TrimPrefix(strings.TrimSpace(cfg.XHandle), "@"); h != "" {
		return h, "env"
	}
	if cfg.Repo != nil {
		if portfolio, _, err := cfg.Repo.GetPortfolio(ctx); err == nil && portfolio != nil {
			if h := ingest.ExtractXHandle(portfolio.Basic.Profiles); h != "" {
				return h, "portfolio"
			}
		}
	}
	return "", ""
}

func buildXTimelineConfig(
	cfg Config,
	handle, explicitUserID string,
	cache *ingest.XUserCache,
	tokenStore *ingest.XOAuth2TokenStore,
) ingest.XTimelinePullConfig {
	userID := strings.TrimSpace(explicitUserID)
	if userID == "" {
		userID = strings.TrimSpace(cfg.XUserID)
	}
	return ingest.XTimelinePullConfig{
		APIBaseURL:   cfg.XAPIBaseURL,
		AuthorizeURL: cfg.XAuthorizeURL,
		Handle:       handle,
		UserID:       userID,
		BearerToken:  cfg.XBearerToken,
		ClientID:     cfg.XClientID,
		ClientSecret: cfg.XClientSecret,
		RedirectURI:  cfg.XRedirectURI,
		TokenStore:   tokenStore,
		UserCache:    cache,
		HTTPClient:   cfg.HTTPClient,
	}
}

func resolveXRedirectURI(cfg Config, r *http.Request) string {
	if explicit := strings.TrimSpace(cfg.XRedirectURI); explicit != "" {
		return explicit
	}
	if r != nil && strings.TrimSpace(r.Host) != "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
			scheme = "https"
		}
		return scheme + "://" + strings.TrimSpace(r.Host) + "/api/events/x/oauth/callback"
	}
	if studio := strings.TrimRight(strings.TrimSpace(cfg.StudioURL), "/"); studio != "" {
		return studio + "/api/events/x/oauth/callback"
	}
	return ""
}

func registerFleetEventStreamAndBlueskyRoutes(mux *http.ServeMux, d *serverDeps) {
	cfg := d.cfg
	emitStore := d.emitStore
	xUserCache := d.xUserCache
	xTokenStore := d.xTokenStore
	requireAuth := d.requireAuth

	proxyStream := func(w http.ResponseWriter, r *http.Request, method, upstreamPath string, offlineFallback, reconcileReplay bool) {
		if cfg.FleetAssistant == nil {
			if offlineFallback {
				writeJSON(w, http.StatusOK, map[string]any{
					"available": false,
					"reason":    "Fleet API is not configured (local mode)",
				})
				return
			}
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Fleet API is not configured"})
			return
		}
		var reqBody []byte
		if r.Body != nil && method != http.MethodGet && method != http.MethodDelete {
			var readErr error
			reqBody, readErr = io.ReadAll(io.LimitReader(r.Body, 2<<20))
			if readErr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read request body"})
				return
			}
		}
		status, respBytes, err := cfg.FleetAssistant.ProxyJSON(r.Context(), method, upstreamPath, reqBody)
		if err != nil {
			if offlineFallback {
				writeJSON(w, http.StatusOK, map[string]any{
					"available": false,
					"reason":    err.Error(),
				})
				return
			}
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		if status >= 200 && status < 300 {
			var obj map[string]any
			if json.Unmarshal(respBytes, &obj) == nil && obj != nil {
				if reconcileReplay {
					if rawItems, hasItems := extractReplayedStreamItems(obj); hasItems {
						if rErr := reconcileReplayedStreamEvents(r.Context(), d, rawItems, obj["config"]); rErr != nil {
							log.Printf("reconcile replayed stream events warning: %v", rErr)
						}
					}
				}
				obj["available"] = true
				writeJSON(w, status, obj)
				return
			}
		}
		if offlineFallback {
			reason := extractCompactFleetError(status, respBytes)
			writeJSON(w, http.StatusOK, map[string]any{
				"available": false,
				"reason":    reason,
			})
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write(respBytes)
	}

	mux.HandleFunc("GET /api/event-stream", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		proxyStream(w, r, http.MethodGet, "/v1/plugins/big-boi/event-stream", true, false)
	}))
	mux.HandleFunc("PUT /api/event-stream", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		path := "/v1/plugins/big-boi/event-stream"
		replay := r.URL.Query().Get("replay") == "true"
		if replay {
			path += "?replay=true"
		}
		proxyStream(w, r, http.MethodPut, path, false, replay)
	}))
	mux.HandleFunc("DELETE /api/event-stream", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		path := "/v1/plugins/big-boi/event-stream"
		replay := r.URL.Query().Get("replay") == "true"
		if replay {
			path += "?replay=true"
		}
		proxyStream(w, r, http.MethodDelete, path, false, replay)
	}))
	mux.HandleFunc("POST /api/event-stream/preview", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		proxyStream(w, r, http.MethodPost, "/v1/plugins/big-boi/event-stream/preview", false, false)
	}))
	mux.HandleFunc("POST /api/event-stream/replay", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		proxyStream(w, r, http.MethodPost, "/v1/plugins/big-boi/event-stream/replay", false, true)
	}))
	mux.HandleFunc("POST /api/event-stream/validate", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Expr  string `json:"expr"`
			Until string `json:"until"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := ValidateStreamExpr(req.Expr); err != nil {
			resp := map[string]any{
				"valid": false,
				"error": err.Error(),
			}
			if hint := streamExprValidationHint(err); hint != "" {
				resp["hint"] = hint
			}
			writeJSON(w, http.StatusOK, resp)
			return
		}
		if cleanUntil := strings.TrimSpace(req.Until); cleanUntil != "" {
			if _, err := time.Parse(time.RFC3339, cleanUntil); err != nil {
				writeJSON(w, http.StatusOK, map[string]any{
					"valid": false,
					"error": fmt.Sprintf("invalid until timestamp: %v", err),
					"hint":  "Use RFC3339 format such as 2026-12-31T23:59:59Z.",
				})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"valid": true})
	}))
	mux.HandleFunc("GET /api/event-stream/catalog", requireAuth(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"outbound":   emitStore.ListOutbound(),
			"knownTypes": KnownStreamEventTypes(),
			"subscribes": []string{"*"},
		})
	}))
	mux.HandleFunc("PUT /api/event-stream/outbound", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enabled map[string]bool `json:"enabled"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		updated, err := emitStore.UpdateEnabled(req.Enabled)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"outbound": updated})
	}))
	mux.HandleFunc("GET /api/event-stream/fleet-events", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := url.Values{}
		limit := 100
		if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
			if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
				limit = min(n, 200)
			}
		}
		q.Set("limit", strconv.Itoa(limit))
		if evType := strings.TrimSpace(r.URL.Query().Get("type")); evType != "" {
			q.Set("type", evType)
		}
		if kind := strings.TrimSpace(r.URL.Query().Get("kind")); kind != "" {
			q.Set("kind", kind)
		}
		if visibility := strings.TrimSpace(r.URL.Query().Get("visibility")); visibility != "" {
			q.Set("visibility", visibility)
		}
		if source := strings.TrimSpace(r.URL.Query().Get("source")); source != "" {
			q.Set("source", source)
		}
		proxyStream(w, r, http.MethodGet, "/v1/events?"+q.Encode(), true, false)
	}))

	mux.HandleFunc("GET /api/events/bluesky/status", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		handle, source := resolveBlueskyHandle(r.Context(), cfg, "")
		resp := map[string]any{
			"handle":         handle,
			"handleSource":   source,
			"fleetAvailable": cfg.FleetAssistant != nil,
		}
		if cfg.FleetAssistant != nil {
			statusMap, err := cfg.FleetAssistant.AssistantStatus(r.Context())
			if err != nil {
				resp["fleetError"] = err.Error()
			} else if pullStatus := extractPullStatus(statusMap, "bluesky"); pullStatus != nil {
				resp["pullStatus"] = pullStatus
			}
		}
		writeJSON(w, http.StatusOK, resp)
	}))

	mux.HandleFunc("POST /api/events/bluesky/pull", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var bodyReq struct {
			Handle string `json:"handle"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&bodyReq)
		}
		handle, source := resolveBlueskyHandle(r.Context(), cfg, bodyReq.Handle)
		resp := map[string]any{
			"handle":         handle,
			"handleSource":   source,
			"fleetTriggered": false,
		}
		if handle == "" {
			resp["directError"] = "No Bluesky handle configured (set BIGBOI_BLUESKY_HANDLE or add a Bluesky link in Portfolio profiles)"
		} else {
			res, err := ingest.PullBlueskyFeed(r.Context(), ingest.BlueskyPullConfig{
				BaseURL:    cfg.BlueskyBaseURL,
				Handle:     handle,
				HTTPClient: cfg.HTTPClient,
			}, ingest.BlueskyPullRequest{
				Handle: handle,
				Limit:  10,
			})
			if err != nil {
				resp["directError"] = err.Error()
			} else {
				resp["directCount"] = len(res.Events)
				titles := make([]string, 0, min(5, len(res.Events)))
				for i, ev := range res.Events {
					if i >= 5 {
						break
					}
					titles = append(titles, ev.Title)
				}
				resp["sampleTitles"] = titles
			}
		}
		if cfg.FleetAssistant != nil {
			trigRes, err := cfg.FleetAssistant.TriggerPullSource(r.Context(), "bluesky")
			if err != nil {
				resp["fleetError"] = err.Error()
			} else {
				resp["fleetTriggered"] = true
				resp["fleetResult"] = trigRes
			}
		}
		writeJSON(w, http.StatusOK, resp)
	}))

	mux.HandleFunc("GET /api/events/x/status", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		handle, source := resolveXHandle(r.Context(), cfg, "")
		xCfg := buildXTimelineConfig(cfg, handle, "", xUserCache, xTokenStore)
		userID := xCfg.UserID
		var tokenExpiresAt string
		if tok, ok := xTokenStore.Get(); ok {
			if handle == "" && tok.Username != "" {
				handle = tok.Username
				source = "oauth2"
			}
			if userID == "" && tok.UserID != "" {
				userID = tok.UserID
			}
			if !tok.ExpiresAt.IsZero() {
				tokenExpiresAt = tok.ExpiresAt.UTC().Format(time.RFC3339)
			}
		}
		resp := map[string]any{
			"handle":          handle,
			"handleSource":    source,
			"userId":          userID,
			"authMode":        xCfg.AuthMode(),
			"oauthConfigured": xCfg.OAuthConfigured(),
			"oauthConnected":  xCfg.OAuthConnected(),
			"redirectUri":     resolveXRedirectURI(cfg, r),
			"fleetAvailable":  cfg.FleetAssistant != nil,
		}
		if tokenExpiresAt != "" {
			resp["tokenExpiresAt"] = tokenExpiresAt
		}
		if cfg.FleetAssistant != nil {
			statusMap, err := cfg.FleetAssistant.AssistantStatus(r.Context())
			if err != nil {
				resp["fleetError"] = err.Error()
			} else if pullStatus := extractPullStatus(statusMap, "x"); pullStatus != nil {
				resp["pullStatus"] = pullStatus
			}
		}
		writeJSON(w, http.StatusOK, resp)
	}))

	mux.HandleFunc("GET /api/events/x/oauth/start", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		xCfg := buildXTimelineConfig(cfg, "", "", xUserCache, xTokenStore)
		if !xCfg.OAuthConfigured() {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "BIGBOI_X_CLIENT_ID is not configured"})
			return
		}
		state, err := auth.RandomState()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		pkce, err := auth.CreatePKCEPair()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		redirectURI := resolveXRedirectURI(cfg, r)
		target, err := ingest.BuildXOAuth2AuthorizeURL(xCfg, redirectURI, state, pkce.Challenge)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		pkceJSON, _ := json.Marshal(map[string]string{
			"state":       state,
			"verifier":    pkce.Verifier,
			"redirectUri": redirectURI,
		})
		http.SetCookie(w, &http.Cookie{
			Name:     xOAuthPKCECookieName,
			Value:    url.QueryEscape(string(pkceJSON)),
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   300,
		})
		http.Redirect(w, r, target, http.StatusFound)
	}))

	mux.HandleFunc("GET /api/events/x/oauth/callback", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name:     xOAuthPKCECookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			MaxAge:   -1,
		})
		if oauthErr := strings.TrimSpace(r.URL.Query().Get("error")); oauthErr != "" {
			desc := strings.TrimSpace(r.URL.Query().Get("error_description"))
			http.Redirect(w, r, "/events?x_oauth_error="+url.QueryEscape(cmp.Or(desc, oauthErr)), http.StatusFound)
			return
		}
		code := strings.TrimSpace(r.URL.Query().Get("code"))
		state := strings.TrimSpace(r.URL.Query().Get("state"))
		pkceCookie, err := r.Cookie(xOAuthPKCECookieName)
		if code == "" || state == "" || err != nil {
			http.Redirect(w, r, "/events?x_oauth_error=missing_oauth_callback_params", http.StatusFound)
			return
		}
		unescaped, _ := url.QueryUnescape(pkceCookie.Value)
		var pkceData struct {
			State       string `json:"state"`
			Verifier    string `json:"verifier"`
			RedirectURI string `json:"redirectUri"`
		}
		if err := json.Unmarshal([]byte(unescaped), &pkceData); err != nil || pkceData.State == "" || pkceData.State != state {
			http.Redirect(w, r, "/events?x_oauth_error=invalid_oauth_state", http.StatusFound)
			return
		}
		redirectURI := cmp.Or(strings.TrimSpace(pkceData.RedirectURI), resolveXRedirectURI(cfg, r))
		xCfg := buildXTimelineConfig(cfg, "", "", xUserCache, xTokenStore)
		tok, err := ingest.ExchangeXOAuth2Code(r.Context(), xCfg, code, redirectURI, pkceData.Verifier)
		if err != nil {
			http.Redirect(w, r, "/events?x_oauth_error="+url.QueryEscape(err.Error()), http.StatusFound)
			return
		}
		if me, meErr := ingest.FetchXOAuth2Me(r.Context(), xCfg, tok.AccessToken); meErr == nil && me.UserID != "" {
			tok.UserID = me.UserID
			tok.Username = me.Username
			xUserCache.Set("me", me)
			if me.Username != "" {
				xUserCache.Set(strings.ToLower(me.Username), me)
			}
			xUserCache.Set("id:"+me.UserID, me)
		} else if meErr != nil {
			log.Printf("x oauth2 /2/users/me lookup warning: %v", meErr)
		}
		if err := xTokenStore.Save(tok); err != nil {
			http.Redirect(w, r, "/events?x_oauth_error="+url.QueryEscape(err.Error()), http.StatusFound)
			return
		}
		http.Redirect(w, r, "/events?x_oauth=connected", http.StatusFound)
	}))

	mux.HandleFunc("POST /api/events/x/oauth/disconnect", requireAuth(func(w http.ResponseWriter, _ *http.Request) {
		if err := xTokenStore.Clear(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))

	mux.HandleFunc("POST /api/events/x/pull", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var bodyReq struct {
			Handle string `json:"handle"`
			UserID string `json:"userId"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&bodyReq)
		}
		handle, source := resolveXHandle(r.Context(), cfg, bodyReq.Handle)
		xCfg := buildXTimelineConfig(cfg, handle, bodyReq.UserID, xUserCache, xTokenStore)
		authMode := xCfg.AuthMode()
		resp := map[string]any{
			"handle":         handle,
			"handleSource":   source,
			"userId":         xCfg.UserID,
			"authMode":       authMode,
			"fleetTriggered": false,
		}
		switch authMode {
		case "":
			resp["directError"] = "X API credentials are not configured (set BIGBOI_X_CLIENT_ID or BIGBOI_X_BEARER_TOKEN in 1Password)"
		case "oauth2_unconnected":
			resp["directError"] = "X OAuth 2.0 is configured but not connected yet — click Connect X in Studio"
		default:
			res, err := ingest.PullXTimeline(r.Context(), xCfg, ingest.XTimelinePullRequest{
				Handle: handle,
				UserID: xCfg.UserID,
				Limit:  10,
			})
			if err != nil {
				resp["directError"] = err.Error()
			} else {
				resp["directCount"] = len(res.Events)
				titles := make([]string, 0, min(5, len(res.Events)))
				for i, ev := range res.Events {
					if i >= 5 {
						break
					}
					titles = append(titles, ev.Title)
				}
				resp["sampleTitles"] = titles
			}
		}
		if cfg.FleetAssistant != nil {
			trigRes, err := cfg.FleetAssistant.TriggerPullSource(r.Context(), "x")
			if err != nil {
				resp["fleetError"] = err.Error()
			} else {
				resp["fleetTriggered"] = true
				resp["fleetResult"] = trigRes
			}
		}
		writeJSON(w, http.StatusOK, resp)
	}))
}

func extractPullStatus(statusMap map[string]any, name string) map[string]any {
	inbox, ok := statusMap["inbox"].(map[string]any)
	if !ok {
		return nil
	}
	list, ok := inbox["pull_statuses"].([]any)
	if !ok {
		return nil
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if strings.EqualFold(fmt.Sprint(m["name"]), name) {
			return m
		}
	}
	return nil
}

func extractCompactFleetError(status int, body []byte) string {
	var errResp struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &errResp)
	msg := cmp.Or(strings.TrimSpace(errResp.Error), strings.TrimSpace(errResp.Message))
	if msg == "" {
		msg = strings.Join(strings.Fields(string(body)), " ")
	}
	if len(msg) > 200 {
		msg = msg[:197] + "..."
	}
	if msg == "" {
		return fmt.Sprintf("Fleet HTTP %d", status)
	}
	return fmt.Sprintf("Fleet HTTP %d: %s", status, msg)
}

func extractReplayedStreamItems(obj map[string]any) (any, bool) {
	if obj == nil {
		return nil, false
	}
	if raw, ok := obj["items"]; ok && raw != nil {
		return raw, true
	}
	if replayMap, ok := obj["replay"].(map[string]any); ok {
		if raw, ok := replayMap["items"]; ok && raw != nil {
			return raw, true
		}
	}
	return nil, false
}

func reconcileReplayedStreamEvents(ctx context.Context, d *serverDeps, rawItems, rawConfig any) error {
	if d == nil || d.cfg.Repo == nil {
		return nil
	}
	itemsBytes, err := json.Marshal(rawItems)
	if err != nil {
		return err
	}
	var items []fleetStreamWebhookItem
	if err := json.Unmarshal(itemsBytes, &items); err != nil {
		return err
	}
	var compiledCfg *CompiledLocalStream
	if rawConfig != nil {
		compiledCfg, _ = CompileLocalStreamConfig(rawConfig)
	}

	projectedIDs := make(map[string]bool, len(items))
	var minProjectedFleetEventID int64
	changed := false

	for i := range items {
		si := &items[i]
		id := strings.TrimSpace(si.ID)
		if id == "" {
			continue
		}
		projectedIDs[id] = true
		if si.FleetEventID > 0 && (minProjectedFleetEventID == 0 || si.FleetEventID < minProjectedFleetEventID) {
			minProjectedFleetEventID = si.FleetEventID
		}

		existing, _ := d.cfg.Repo.GetEvent(ctx, id)
		if !streamEventNeedsSync(existing, *si) {
			continue
		}
		_, _, _, skippedDismissed, upErr := applyStreamWebhookUpsert(ctx, d.cfg, d.broker, si)
		if upErr != nil {
			return upErr
		}
		if !skippedDismissed {
			changed = true
		}
	}

	publicEvts, err := d.cfg.Repo.ListEvents(ctx, true)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, ev := range publicEvts {
		if projectedIDs[ev.ID] {
			continue
		}
		if ev.RuleAction == model.EventRuleActionManualPublic {
			continue
		}
		inReplayedWindow := ev.FleetEventID > 0 && (len(projectedIDs) == 0 || minProjectedFleetEventID == 0 || ev.FleetEventID >= minProjectedFleetEventID)
		disallowedByConfig := compiledCfg != nil && (ev.FleetEventID > 0 || ev.RuleAction == model.EventRuleActionAutoPublic) && !compiledCfg.MatchesEvent(ev, now)
		if !inReplayedWindow && !disallowedByConfig {
			continue
		}

		if ev.PromotedPostID != "" {
			ev.Public = false
			ev.RuleAction = model.EventRuleActionPrivateReview
			if _, upErr := d.cfg.Repo.UpsertEvent(ctx, ev); upErr != nil {
				return upErr
			}
			if d.broker != nil {
				b, _ := json.Marshal(ev)
				d.broker.Publish("event.projected", string(b))
			}
		} else {
			if delErr := d.cfg.Repo.DeleteEvent(ctx, ev.ID); delErr != nil {
				return delErr
			}
			if d.broker != nil {
				d.broker.Publish("event.deleted", ev.ID)
			}
		}
		publishLivePublicEventRemoved(ctx, d.cfg.PublishConfig.AppSync, ev.ID)
		changed = true
	}

	if changed {
		d.scheduleLiveEventsSync()
		d.schedulePublish("event.stream_reconciled")
	}
	return nil
}

func streamEventNeedsSync(existing *model.Event, si fleetStreamWebhookItem) bool {
	if existing == nil {
		return true
	}
	if !existing.Public && existing.RuleAction == model.EventRuleActionDismissed {
		return false
	}
	if !existing.Public {
		return true
	}
	kind := cmp.Or(strings.TrimSpace(si.Kind), "external.event")
	title := cmp.Or(strings.TrimSpace(si.Title), kind)
	return existing.Title != title ||
		existing.Summary != strings.TrimSpace(si.Summary) ||
		existing.Kind != kind ||
		existing.RuleID != strings.TrimSpace(si.RuleID) ||
		existing.Count != si.Count
}
