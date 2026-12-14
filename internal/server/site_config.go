package server

import (
	"cmp"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/render/templates"
	"github.com/bdatdo0601/big-boi/internal/vault"
)

type effectiveSiteSettings struct {
	OwnerName              string   `json:"ownerName"`
	SiteTitle              string   `json:"siteTitle"`
	SiteDescription        string   `json:"siteDescription"`
	PublicOrigin           string   `json:"publicOrigin"`
	EnableSubdomainRouting bool     `json:"enableSubdomainRouting"`
	ChangelogRepo          string   `json:"changelogRepo"`
	StudioURL              string   `json:"studioUrl"`
	FleetURL               string   `json:"fleetUrl"`
	PingURL                string   `json:"pingUrl"`
	AllowedOrigins         []string `json:"allowedOrigins"`
}

type siteOAuthCallbacks struct {
	PocketIDIssuer      string `json:"pocketIdIssuer"`
	PocketIDRedirectURI string `json:"pocketIdRedirectUri"`
	GoogleRedirectURI   string `json:"googleRedirectUri"`
	GitHubRedirectURI   string `json:"githubRedirectUri"`
	XRedirectURI        string `json:"xRedirectUri"`
}

func (d *serverDeps) rawSiteSettings() vault.SiteSettings {
	if d.cfg.VaultManager != nil {
		return d.cfg.VaultManager.SiteConfig()
	}
	return vault.SiteSettings{}
}

func (d *serverDeps) resolveEffectiveSiteSettings() effectiveSiteSettings {
	raw := d.rawSiteSettings()
	base := d.cfg.BaseSiteConfig

	ownerName := cmp.Or(strings.TrimSpace(raw.OwnerName), strings.TrimSpace(base.OwnerName))
	siteTitle := cmp.Or(strings.TrimSpace(raw.SiteTitle), ownerName, strings.TrimSpace(base.SiteTitle))
	siteDescription := cmp.Or(strings.TrimSpace(raw.SiteDescription), strings.TrimSpace(base.SiteDescription))
	publicOrigin := strings.TrimRight(cmp.Or(
		strings.TrimSpace(raw.PublicOrigin),
		strings.TrimSpace(d.cfg.PublicSiteOrigin),
		strings.TrimSpace(base.PublicOrigin),
	), "/")
	studioURL := strings.TrimRight(cmp.Or(
		strings.TrimSpace(raw.StudioURL),
		strings.TrimSpace(d.cfg.StudioURL),
		strings.TrimSpace(base.StudioURL),
	), "/")
	fleetURL := strings.TrimRight(cmp.Or(
		strings.TrimSpace(raw.FleetURL),
		strings.TrimSpace(d.cfg.FleetUIURL),
		strings.TrimSpace(base.FleetURL),
	), "/")
	pingURL := strings.TrimSpace(base.PingURL)
	if studioURL != "" {
		pingURL = studioURL + "/api/ping"
	}
	changelogRepo := cmp.Or(strings.TrimSpace(raw.ChangelogRepo), strings.TrimSpace(base.ChangelogRepo))
	subdomainRouting := raw.EnableSubdomainRouting || base.SubdomainRouting

	allowed := mergeAllowedOrigins(
		raw.AllowedOrigins,
		d.cfg.AllowedOrigins,
		publicOrigin,
		studioURL,
		fleetURL,
	)

	return effectiveSiteSettings{
		OwnerName:              ownerName,
		SiteTitle:              siteTitle,
		SiteDescription:        siteDescription,
		PublicOrigin:           publicOrigin,
		EnableSubdomainRouting: subdomainRouting,
		ChangelogRepo:          changelogRepo,
		StudioURL:              studioURL,
		FleetURL:               fleetURL,
		PingURL:                pingURL,
		AllowedOrigins:         allowed,
	}
}

func (d *serverDeps) resolveSiteConfig() templates.SiteConfig {
	eff := d.resolveEffectiveSiteSettings()
	out := d.cfg.BaseSiteConfig
	if out.AppSyncRealtimeDNS == "" {
		out.AppSyncRealtimeDNS = d.cfg.PublishConfig.SiteConfig.AppSyncRealtimeDNS
	}
	if out.AppSyncHTTPDNS == "" {
		out.AppSyncHTTPDNS = d.cfg.PublishConfig.SiteConfig.AppSyncHTTPDNS
	}
	if out.AppSyncAPIKey == "" {
		out.AppSyncAPIKey = d.cfg.PublishConfig.SiteConfig.AppSyncAPIKey
	}
	if out.GiscusRepo == "" {
		out.GiscusRepo = d.cfg.PublishConfig.SiteConfig.GiscusRepo
	}
	if out.GiscusRepoID == "" {
		out.GiscusRepoID = d.cfg.PublishConfig.SiteConfig.GiscusRepoID
	}
	if out.GiscusCategory == "" {
		out.GiscusCategory = d.cfg.PublishConfig.SiteConfig.GiscusCategory
	}
	if out.GiscusCategoryID == "" {
		out.GiscusCategoryID = d.cfg.PublishConfig.SiteConfig.GiscusCategoryID
	}
	if out.BuildVersion == "" {
		out.BuildVersion = d.cfg.PublishConfig.SiteConfig.BuildVersion
	}
	out.OwnerName = eff.OwnerName
	out.SiteTitle = eff.SiteTitle
	out.SiteDescription = eff.SiteDescription
	out.PublicOrigin = eff.PublicOrigin
	out.SubdomainRouting = eff.EnableSubdomainRouting
	out.ChangelogRepo = eff.ChangelogRepo
	out.StudioURL = eff.StudioURL
	out.FleetURL = eff.FleetURL
	out.PingURL = eff.PingURL
	return out
}

func (d *serverDeps) resolvePublicOrigin() string {
	return d.resolveEffectiveSiteSettings().PublicOrigin
}

func (d *serverDeps) effectivePublishConfig() publish.Config {
	pubCfg := d.cfg.PublishConfig
	pubCfg.Repo = d.cfg.Repo
	if pubCfg.FleetEmitter == nil {
		pubCfg.FleetEmitter = d.fleetEmitter
	}
	pubCfg.SiteConfig = d.resolveSiteConfig()
	pubCfg.SiteConfigFunc = d.resolveSiteConfig
	return pubCfg
}

func (d *serverDeps) resolveOAuthCallbacks() siteOAuthCallbacks {
	eff := d.resolveEffectiveSiteSettings()
	studioBase := strings.TrimRight(eff.StudioURL, "/")

	googleRedirect := strings.TrimSpace(d.cfg.GoogleRedirectURI)
	if googleRedirect == "" && studioBase != "" {
		googleRedirect = studioBase + "/api/integrations/gsuite/oauth/callback"
	}
	githubRedirect := strings.TrimSpace(d.cfg.GitHubRedirectURI)
	if githubRedirect == "" && studioBase != "" {
		githubRedirect = studioBase + "/api/integrations/github/oauth/callback"
	}
	xRedirect := strings.TrimSpace(d.cfg.XRedirectURI)
	if xRedirect == "" && studioBase != "" {
		xRedirect = studioBase + "/api/events/x/oauth/callback"
	}
	fleetDomain := strings.TrimSpace(d.cfg.DetectedFleetDomain)
	fleetBase := strings.TrimRight(eff.FleetURL, "/")
	if fleetBase == "" && fleetDomain != "" {
		fleetBase = "https://" + fleetDomain
	}
	pocketIssuer := ""
	if fleetDomain != "" {
		pocketIssuer = "https://auth." + fleetDomain
	}
	pocketRedirect := ""
	if fleetBase != "" {
		pocketRedirect = fleetBase + "/_fleet/auth/callback"
	}
	return siteOAuthCallbacks{
		PocketIDIssuer:      pocketIssuer,
		PocketIDRedirectURI: pocketRedirect,
		GoogleRedirectURI:   googleRedirect,
		GitHubRedirectURI:   githubRedirect,
		XRedirectURI:        xRedirect,
	}
}

func (d *serverDeps) siteConfigPayload() map[string]any {
	return map[string]any{
		"config":              d.rawSiteSettings(),
		"effective":           d.resolveEffectiveSiteSettings(),
		"detectedFleetDomain": strings.TrimSpace(d.cfg.DetectedFleetDomain),
		"oauthCallbacks":      d.resolveOAuthCallbacks(),
	}
}

func (d *serverDeps) publishSiteConfigUpdated() {
	b, _ := json.Marshal(d.siteConfigPayload())
	d.broker.Publish("config.site.updated", string(b))
}

func mergeAllowedOrigins(groups ...any) []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(raw string) {
		trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
		if trimmed == "" {
			return
		}
		u, err := url.Parse(trimmed)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return
		}
		norm := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
		if _, ok := seen[norm]; ok {
			return
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	for _, g := range groups {
		switch v := g.(type) {
		case []string:
			for _, item := range v {
				add(item)
			}
		case string:
			add(v)
		}
	}
	if out == nil {
		return []string{}
	}
	return out
}

func parseAllowedMeshOriginWithConfig(origin string, devMode bool, allowedOrigins []string) (string, bool) {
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
	if devMode && scheme == "http" {
		if host == "localhost" || host == "127.0.0.1" || host == "::1" {
			return trimmed, true
		}
	}
	normOrigin := scheme + "://" + strings.ToLower(u.Host)
	for _, candidate := range allowedOrigins {
		cand := strings.TrimRight(strings.TrimSpace(candidate), "/")
		if cand == "" {
			continue
		}
		cu, cErr := url.Parse(cand)
		if cErr != nil || cu.Host == "" {
			continue
		}
		candScheme := strings.ToLower(cu.Scheme)
		candHost := strings.ToLower(cu.Hostname())
		if candScheme != scheme {
			continue
		}
		if normOrigin == candScheme+"://"+strings.ToLower(cu.Host) {
			return trimmed, true
		}
		// Allow subdomains of a configured HTTPS root host (e.g. blogs.<root>, docs.<root>, reference.<root>).
		if scheme == "https" && u.Port() == "" && cu.Port() == "" && !strings.HasPrefix(candHost, "www.") {
			if strings.HasSuffix(host, "."+candHost) && len(host) > len("."+candHost) && !strings.HasPrefix(host, ".") {
				return trimmed, true
			}
		}
	}
	return "", false
}

func (d *serverDeps) applyMeshCORS(w http.ResponseWriter, origin string) {
	eff := d.resolveEffectiveSiteSettings()
	applyMeshCORSWithConfig(w, origin, d.cfg.Auth.DevBypassAuth, eff.AllowedOrigins)
}

func registerSiteConfigRoutes(mux *http.ServeMux, d *serverDeps) {
	mux.HandleFunc("GET /api/config/site", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		payload := d.siteConfigPayload()
		cfgSource := "none"
		if d.cfg.VaultManager != nil {
			cfgSource = d.cfg.VaultManager.Status(r.Context()).ConfigSource
		}
		payload["configSource"] = cfgSource
		writeJSON(w, http.StatusOK, payload)
	}))

	mux.HandleFunc("PUT /api/config/site", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "config manager not initialized"})
			return
		}
		var req vault.SiteSettings
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid site config JSON"})
			return
		}
		if err := d.cfg.VaultManager.UpdateSiteConfig(r.Context(), req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		d.publishSiteConfigUpdated()
		payload := d.siteConfigPayload()
		payload["configSource"] = d.cfg.VaultManager.Status(r.Context()).ConfigSource
		writeJSON(w, http.StatusOK, payload)
	}))
}
