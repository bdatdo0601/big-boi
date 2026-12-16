package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/integrations"
)

// IntegrationProviderSummary groups one Big Boi integration's MCP, skill, event, and account state for Studio.
type IntegrationProviderSummary struct {
	ID              string                           `json:"id"`
	Name            string                           `json:"name"`
	Description     string                           `json:"description"`
	Category        string                           `json:"category"` // "domain" | "platform"
	MCPServer       string                           `json:"mcpServer,omitempty"`
	SkillName       string                           `json:"skillName,omitempty"`
	EventSource     string                           `json:"eventSource,omitempty"`
	EventTransport  string                           `json:"eventTransport,omitempty"`
	SupportsOAuth   bool                             `json:"supportsOAuth"`
	OAuthConfigured bool                             `json:"oauthConfigured"`
	ReadOnly        bool                             `json:"readOnly"`
	HostSupported   *bool                            `json:"hostSupported,omitempty"`
	HostReason      string                           `json:"hostReason,omitempty"`
	StatusSummary   string                           `json:"statusSummary"`
	StudioTab       string                           `json:"studioTab,omitempty"`
	CLIStatus       *integrations.DoorDashCLIStatus  `json:"cliStatus,omitempty"`
	GoogleExtras    *integrations.GSuiteExtrasStatus `json:"googleExtras,omitempty"`
	IMessageStatus  *integrations.IMessageHostStatus  `json:"imessageStatus,omitempty"`
	SignalStatus    *integrations.SignalHostStatus    `json:"signalStatus,omitempty"`
	GMessagesStatus *integrations.GMessagesHostStatus `json:"gmessagesStatus,omitempty"`
	Accounts        []integrations.PublicAccount      `json:"accounts"`
}

func registerIntegrationRoutes(
	mux *http.ServeMux,
	d *serverDeps,
) map[string]http.Handler {
	cfg := d.cfg
	fleetEmitter := d.fleetEmitter
	requireLocalOrAuth := d.requireLocalOrAuth
	requireJSONPost := d.requireJSONPost
	requireAuth := d.requireAuth
	callbacks := d.resolveOAuthCallbacks()
	store := cfg.IntegrationsStore
	if store == nil {
		store = integrations.NewStore(cfg.DataDir, cfg.Auth.SessionSecret, integrations.EnvDefaults{
			GoogleClientID:             cmp.Or(strings.TrimSpace(cfg.GoogleClientID), strings.TrimSpace(os.Getenv("BIGBOI_GOOGLE_CLIENT_ID"))),
			GoogleClientSecret:         cmp.Or(strings.TrimSpace(cfg.GoogleClientSecret), strings.TrimSpace(os.Getenv("BIGBOI_GOOGLE_CLIENT_SECRET"))),
			GoogleRedirectURI:          cmp.Or(callbacks.GoogleRedirectURI, strings.TrimSpace(os.Getenv("BIGBOI_GOOGLE_REDIRECT_URI"))),
			GooglePubSubTopic:          cmp.Or(strings.TrimSpace(cfg.GooglePubSubTopic), strings.TrimSpace(os.Getenv("BIGBOI_GOOGLE_PUBSUB_TOPIC"))),
			GooglePubSubAudience:       cmp.Or(strings.TrimSpace(cfg.GooglePubSubAudience), strings.TrimSpace(os.Getenv("BIGBOI_GOOGLE_PUBSUB_AUDIENCE"))),
			GooglePubSubServiceAccount: cmp.Or(strings.TrimSpace(cfg.GooglePubSubServiceAccount), strings.TrimSpace(os.Getenv("BIGBOI_GOOGLE_PUBSUB_SERVICE_ACCOUNT"))),
			GSuiteWebhookSecret:        cmp.Or(strings.TrimSpace(cfg.GSuiteWebhookSecret), strings.TrimSpace(os.Getenv("BIGBOI_GSUITE_WEBHOOK_SECRET"))),
			GoogleMapsAPIKey:           cmp.Or(strings.TrimSpace(cfg.GoogleMapsAPIKey), strings.TrimSpace(os.Getenv("BIGBOI_GOOGLE_MAPS_API_KEY")), strings.TrimSpace(os.Getenv("GOOGLE_MAPS_API_KEY"))),
			GoogleMapsMCPURL:     cmp.Or(strings.TrimSpace(cfg.GoogleMapsMCPURL), strings.TrimSpace(os.Getenv("BIGBOI_GOOGLE_MAPS_MCP_URL"))),
			GoogleFlightsMCPBin:  cmp.Or(strings.TrimSpace(cfg.GoogleFlightsMCPBin), strings.TrimSpace(os.Getenv("BIGBOI_GOOGLE_FLIGHTS_MCP_BIN")), strings.TrimSpace(os.Getenv("FLI_MCP_BIN"))),
			GitHubClientID:       cmp.Or(strings.TrimSpace(cfg.GitHubClientID), strings.TrimSpace(os.Getenv("BIGBOI_GITHUB_CLIENT_ID"))),
			GitHubClientSecret:   cmp.Or(strings.TrimSpace(cfg.GitHubClientSecret), strings.TrimSpace(os.Getenv("BIGBOI_GITHUB_CLIENT_SECRET"))),
			GitHubRedirectURI:    cmp.Or(callbacks.GitHubRedirectURI, strings.TrimSpace(os.Getenv("BIGBOI_GITHUB_REDIRECT_URI"))),
			GitHubToken:          cmp.Or(strings.TrimSpace(cfg.GitHubToken), strings.TrimSpace(os.Getenv("BIGBOI_GITHUB_TOKEN"))),
			GitHubWebhookSecret:  cmp.Or(strings.TrimSpace(cfg.GitHubWebhookSecret), strings.TrimSpace(os.Getenv("BIGBOI_GITHUB_WEBHOOK_SECRET"))),
			GitHubUsername:       cmp.Or(strings.TrimSpace(cfg.GitHubUsername), strings.TrimSpace(os.Getenv("BIGBOI_GITHUB_USERNAME"))),
			DoorDashToken:        cmp.Or(strings.TrimSpace(cfg.DoorDashToken), strings.TrimSpace(os.Getenv("BIGBOI_DOORDASH_TOKEN"))),
			DoorDashMCPURL:       cmp.Or(strings.TrimSpace(cfg.DoorDashMCPURL), strings.TrimSpace(os.Getenv("BIGBOI_DOORDASH_MCP_URL"))),
			DoorDashCLIBin:       cmp.Or(strings.TrimSpace(cfg.DoorDashCLIBin), strings.TrimSpace(os.Getenv("BIGBOI_DD_CLI_BIN")), strings.TrimSpace(os.Getenv("DD_CLI_BIN"))),
			DoorDashBridgeSocket: cmp.Or(strings.TrimSpace(cfg.DoorDashBridgeSocket), strings.TrimSpace(os.Getenv("BIGBOI_DOORDASH_BRIDGE_SOCKET")), strings.TrimSpace(os.Getenv("DD_CLI_BRIDGE_SOCKET"))),
			DoorDashMCPEntry:     cmp.Or(strings.TrimSpace(cfg.DoorDashMCPEntry), strings.TrimSpace(os.Getenv("BIGBOI_DOORDASH_MCP_ENTRY"))),
			DoorDashTokenFile:    cmp.Or(strings.TrimSpace(cfg.DoorDashTokenFile), strings.TrimSpace(os.Getenv("BIGBOI_DOORDASH_TOKEN_FILE")), strings.TrimSpace(os.Getenv("DD_CLI_TOKEN_FILE"))),
			IMessageDBPath:       cmp.Or(strings.TrimSpace(cfg.IMessageDBPath), strings.TrimSpace(os.Getenv("BIGBOI_IMESSAGE_DB_PATH"))),
			IMessageCLIBin:       cmp.Or(strings.TrimSpace(cfg.IMessageCLIBin), strings.TrimSpace(os.Getenv("BIGBOI_IMESSAGE_CLI_BIN"))),
			SignalCLIBin:         cmp.Or(strings.TrimSpace(cfg.SignalCLIBin), strings.TrimSpace(os.Getenv("BIGBOI_SIGNAL_CLI_BIN"))),
			SignalConfigDir:      cmp.Or(strings.TrimSpace(cfg.SignalConfigDir), strings.TrimSpace(os.Getenv("BIGBOI_SIGNAL_CONFIG_DIR"))),
			SignalRPCURL:         cmp.Or(strings.TrimSpace(cfg.SignalRPCURL), strings.TrimSpace(os.Getenv("BIGBOI_SIGNAL_RPC_URL"))),
			SignalRPCSocket:      cmp.Or(strings.TrimSpace(cfg.SignalRPCSocket), strings.TrimSpace(os.Getenv("BIGBOI_SIGNAL_RPC_SOCKET"))),
			SignalAccount:        cmp.Or(strings.TrimSpace(cfg.SignalAccount), strings.TrimSpace(os.Getenv("BIGBOI_SIGNAL_ACCOUNT"))),
			FleetAPIURL:          cmp.Or(strings.TrimSpace(cfg.FleetAPIURL), strings.TrimSpace(os.Getenv("FLEET_API_URL"))),
		})
	}
	gsClient := cfg.GSuiteClient
	if gsClient == nil {
		gsClient = integrations.NewGSuiteClient(store, cfg.Auth.SessionSecret, cfg.HTTPClient)
	}
	ghClient := cfg.GitHubClient
	if ghClient == nil {
		ghClient = integrations.NewGitHubClient(store, cfg.Auth.SessionSecret, cfg.HTTPClient)
	}
	ddClient := cfg.DoorDashClient
	if ddClient == nil {
		ddClient = integrations.NewDoorDashClient(store, cfg.HTTPClient)
	}
	imClient := cfg.IMessageClient
	if imClient == nil {
		imClient = integrations.NewIMessageClient(store)
	}
	sigClient := cfg.SignalClient
	if sigClient == nil {
		sigDBPath := ":memory:"
		if strings.TrimSpace(cfg.DataDir) != "" {
			sigDBPath = filepath.Join(cfg.DataDir, "signal.db")
		}
		sigHistory, hErr := integrations.OpenSignalHistoryStore(sigDBPath)
		if hErr != nil {
			log.Printf("signal history store init warning (%s): %v", sigDBPath, hErr)
		}
		sigClient = integrations.NewSignalClient(store, sigHistory, cfg.DataDir, cfg.HTTPClient)
	}
	gmClient := cfg.GMessagesClient
	if gmClient == nil {
		gmDBPath := ":memory:"
		if strings.TrimSpace(cfg.DataDir) != "" {
			gmDBPath = filepath.Join(cfg.DataDir, "gmessages.db")
		}
		gmHistory, hErr := integrations.OpenGMessagesHistoryStore(gmDBPath)
		if hErr != nil {
			log.Printf("gmessages history store init warning (%s): %v", gmDBPath, hErr)
		}
		gmClient = integrations.NewGMessagesClient(store, gmHistory, cfg.DataDir)
	}

	msgClient := cfg.MessagesClient
	if msgClient == nil {
		msgClient = integrations.NewMessagesClient(store, imClient, sigClient, gmClient)
	}

	gsMCP := gsClient.MCPHandler()
	ghMCP := ghClient.MCPHandler()
	ddMCP := ddClient.MCPHandler()
	msgMCP := msgClient.MCPHandler()

	// Domain-scoped Streamable HTTP MCP endpoints.
	mux.HandleFunc("/mcp/gsuite", requireLocalOrAuth(requireJSONPost(gsMCP.ServeHTTP)))
	mux.HandleFunc("/mcp/github", requireLocalOrAuth(requireJSONPost(ghMCP.ServeHTTP)))
	mux.HandleFunc("/mcp/doordash", requireLocalOrAuth(requireJSONPost(ddMCP.ServeHTTP)))
	mux.HandleFunc("/mcp/messages", requireLocalOrAuth(requireJSONPost(msgMCP.ServeHTTP)))

	// Fleet SSE stream sources (consumed by Fleet PluginStreamIngester).
	mux.HandleFunc("GET /internal/stream/imessage", requireLocalOrAuth(imClient.StreamHandler().ServeHTTP))
	mux.HandleFunc("GET /internal/stream/signal", requireLocalOrAuth(sigClient.StreamHandler().ServeHTTP))
	mux.HandleFunc("GET /internal/stream/gmessages", requireLocalOrAuth(gmClient.StreamHandler().ServeHTTP))

	// Fleet inbox pull adapters.
	handlePullGSuite := func(w http.ResponseWriter, r *http.Request) {
		cursor := strings.TrimSpace(r.URL.Query().Get("cursor"))
		if r.Method == http.MethodPost && r.Body != nil {
			var req struct {
				Cursor string `json:"cursor"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err == nil && req.Cursor != "" {
				cursor = req.Cursor
			}
		}
		res, err := gsClient.PullEvents(r.Context(), cursor)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
	mux.HandleFunc("GET /internal/pull/gsuite", requireLocalOrAuth(handlePullGSuite))
	mux.HandleFunc("POST /internal/pull/gsuite", requireLocalOrAuth(handlePullGSuite))

	handlePullDoorDash := func(w http.ResponseWriter, r *http.Request) {
		cursor := strings.TrimSpace(r.URL.Query().Get("cursor"))
		if r.Method == http.MethodPost && r.Body != nil {
			var req struct {
				Cursor string `json:"cursor"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err == nil && req.Cursor != "" {
				cursor = req.Cursor
			}
		}
		res, err := ddClient.PullEvents(r.Context(), cursor)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
	mux.HandleFunc("GET /internal/pull/doordash", requireLocalOrAuth(handlePullDoorDash))
	mux.HandleFunc("POST /internal/pull/doordash", requireLocalOrAuth(handlePullDoorDash))

	// Forwarded GitHub push webhook receiver from Fleet edge (forward_only).
	mux.HandleFunc("POST /internal/webhooks/github", requireLocalOrAuth(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read request body"})
			return
		}
		env, acctID, err := ghClient.ParseAndVerifyWebhook(r.Header, body)
		if err != nil {
			if errors.Is(err, integrations.ErrWebhookUnauthorized) {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		emitted := false
		if fleetEmitter != nil {
			if eErr := fleetEmitter.Emit(r.Context(), env); eErr != nil {
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": eErr.Error()})
				return
			}
			emitted = true
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"emitted":    emitted,
			"type":       env.Type,
			"dedupe_key": env.DedupeKey,
			"account":    acctID,
		})
	}))

	// Forwarded Google Cloud Pub/Sub push webhook receiver for Gmail notifications.
	mux.HandleFunc("POST /internal/webhooks/gsuite", requireLocalOrAuth(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read request body"})
			return
		}
		res, err := gsClient.HandlePubSubWebhook(r.Context(), r.Header, body)
		if err != nil {
			if errors.Is(err, integrations.ErrWebhookUnauthorized) {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		emittedCount := 0
		if fleetEmitter != nil {
			for _, env := range res.Events {
				if eErr := fleetEmitter.Emit(r.Context(), env); eErr != nil {
					writeJSON(w, http.StatusBadGateway, map[string]string{"error": eErr.Error()})
					return
				}
				emittedCount++
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"emitted":   emittedCount,
			"account":   res.AccountID,
			"historyId": res.HistoryID,
			"ignored":   res.Ignored,
		})
	}))

	// Authenticated Studio Integrations Hub APIs.
	mux.HandleFunc("GET /api/integrations", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"providers": buildIntegrationSummaries(r, cfg, store, gsClient, ghClient, ddClient, imClient, sigClient, gmClient),
		})
	}))

	mux.HandleFunc("POST /api/integrations/{provider}/accounts", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		provider := integrations.NormalizeProvider(r.PathValue("provider"))
		if !integrations.IsSupportedProvider(provider) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported integration provider"})
			return
		}
		var req struct {
			ID            string            `json:"id"`
			Label         string            `json:"label"`
			Email         string            `json:"email"`
			Username      string            `json:"username"`
			Enabled       *bool             `json:"enabled"`
			Default       bool              `json:"default"`
			APIKey        string            `json:"apiKey"`
			WebhookSecret string            `json:"webhookSecret"`
			Metadata      map[string]string `json:"metadata"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := validateIntegrationMetadataURLs(req.Metadata); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		saved, err := store.Upsert(integrations.Account{
			ID:            req.ID,
			Provider:      provider,
			Label:         req.Label,
			Email:         req.Email,
			Username:      req.Username,
			Enabled:       enabled,
			Default:       req.Default,
			APIKey:        req.APIKey,
			WebhookSecret: req.WebhookSecret,
			Metadata:      req.Metadata,
		})
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if provider == integrations.ProviderGSuite {
			gsClient.ReloadWatches()
		}
		if provider == integrations.ProviderSignal {
			sigClient.Reload()
		}
		if provider == integrations.ProviderGMessages {
			gmClient.Reload()
		}
		writeJSON(w, http.StatusOK, map[string]any{"account": saved.Public()})
	}))

	mux.HandleFunc("PATCH /api/integrations/{provider}/accounts/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		provider := integrations.NormalizeProvider(r.PathValue("provider"))
		id := strings.TrimSpace(r.PathValue("id"))
		if !integrations.IsSupportedProvider(provider) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported integration provider"})
			return
		}
		var req struct {
			Label         *string           `json:"label"`
			Email         *string           `json:"email"`
			Username      *string           `json:"username"`
			Enabled       *bool             `json:"enabled"`
			Default       *bool             `json:"default"`
			APIKey        *string           `json:"apiKey"`
			WebhookSecret *string           `json:"webhookSecret"`
			Metadata      map[string]string `json:"metadata"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := validateIntegrationMetadataURLs(req.Metadata); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		updated, err := store.Patch(provider, id, integrations.AccountPatch{
			Label:         req.Label,
			Email:         req.Email,
			Username:      req.Username,
			Enabled:       req.Enabled,
			Default:       req.Default,
			APIKey:        req.APIKey,
			WebhookSecret: req.WebhookSecret,
			Metadata:      req.Metadata,
		})
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		if provider == integrations.ProviderGSuite {
			gsClient.ReloadWatches()
		}
		if provider == integrations.ProviderSignal {
			sigClient.Reload()
		}
		if provider == integrations.ProviderGMessages {
			gmClient.Reload()
		}
		writeJSON(w, http.StatusOK, map[string]any{"account": updated.Public()})
	}))

	mux.HandleFunc("DELETE /api/integrations/{provider}/accounts/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		provider := integrations.NormalizeProvider(r.PathValue("provider"))
		id := strings.TrimSpace(r.PathValue("id"))
		if !integrations.IsSupportedProvider(provider) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported integration provider"})
			return
		}
		deleted, err := store.Delete(provider, id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if !deleted {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "account not found"})
			return
		}
		if provider == integrations.ProviderSignal {
			sigClient.Reload()
		}
		if provider == integrations.ProviderGMessages {
			gmClient.Reload()
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
	}))

	mux.HandleFunc("POST /api/integrations/{provider}/accounts/{id}/test", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		provider := integrations.NormalizeProvider(r.PathValue("provider"))
		id := strings.TrimSpace(r.PathValue("id"))
		var (
			res map[string]any
			err error
		)
		switch provider {
		case integrations.ProviderGSuite:
			res, err = gsClient.TestAccount(r.Context(), id)
		case integrations.ProviderGitHub:
			res, err = ghClient.TestAccount(r.Context(), id)
		case integrations.ProviderDoorDash:
			res, err = ddClient.TestAccount(r.Context(), id)
		case integrations.ProviderIMessage:
			res, err = imClient.TestAccount(r.Context(), id)
		case integrations.ProviderSignal:
			res, err = sigClient.TestAccount(r.Context(), id)
		case integrations.ProviderGMessages:
			res, err = gmClient.TestAccount(r.Context(), id)
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported integration provider"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("GET /api/integrations/gsuite/oauth/start", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		accountID := strings.TrimSpace(r.URL.Query().Get("accountId"))
		label := strings.TrimSpace(r.URL.Query().Get("label"))
		authorizeURL, _, err := gsClient.StartOAuth(accountID, label)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if strings.EqualFold(r.URL.Query().Get("format"), "json") {
			writeJSON(w, http.StatusOK, map[string]string{"authorizeUrl": authorizeURL})
			return
		}
		http.Redirect(w, r, authorizeURL, http.StatusFound)
	}))

	mux.HandleFunc("GET /api/integrations/gsuite/oauth/callback", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if errMsg := strings.TrimSpace(r.URL.Query().Get("error")); errMsg != "" {
			http.Redirect(w, r, "/integrations?gsuite=error", http.StatusFound)
			return
		}
		state := r.URL.Query().Get("state")
		code := r.URL.Query().Get("code")
		if state == "" || code == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing OAuth state or code"})
			return
		}
		if _, err := gsClient.CompleteOAuth(r.Context(), state, code); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		http.Redirect(w, r, "/integrations?gsuite=connected", http.StatusFound)
	}))

	mux.HandleFunc("PUT /api/integrations/gsuite/maps-key", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			APIKey string `json:"apiKey"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := store.SetGoogleMapsAPIKey(req.APIKey); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		gsClient.ResetMapsCache()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"googleExtras": gsClient.ExtrasStatus(r.Context()),
		})
	}))

	mux.HandleFunc("POST /api/integrations/gsuite/maps/test", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		res, err := gsClient.TestMaps(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("POST /api/integrations/gsuite/flights/install", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		status, tools, err := gsClient.InstallFlightsRuntime(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"googleExtras": status,
			"toolCount":    len(tools),
			"tools":        tools,
		})
	}))

	mux.HandleFunc("POST /api/integrations/gsuite/watch/renew", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		results := gsClient.EnsureActiveWatches(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"watches":      results,
			"googleExtras": gsClient.ExtrasStatus(r.Context()),
		})
	}))

	mux.HandleFunc("GET /api/integrations/github/oauth/start", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		accountID := strings.TrimSpace(r.URL.Query().Get("accountId"))
		label := strings.TrimSpace(r.URL.Query().Get("label"))
		authorizeURL, _, err := ghClient.StartOAuth(accountID, label)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if strings.EqualFold(r.URL.Query().Get("format"), "json") {
			writeJSON(w, http.StatusOK, map[string]string{"authorizeUrl": authorizeURL})
			return
		}
		http.Redirect(w, r, authorizeURL, http.StatusFound)
	}))

	mux.HandleFunc("GET /api/integrations/github/oauth/callback", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if errMsg := strings.TrimSpace(r.URL.Query().Get("error")); errMsg != "" {
			http.Redirect(w, r, "/integrations?github=error", http.StatusFound)
			return
		}
		state := r.URL.Query().Get("state")
		code := r.URL.Query().Get("code")
		if state == "" || code == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing OAuth state or code"})
			return
		}
		if _, err := ghClient.CompleteOAuth(r.Context(), state, code); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		http.Redirect(w, r, "/integrations?github=connected", http.StatusFound)
	}))

	mux.HandleFunc("POST /api/integrations/doordash/auth/start", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AccountID string `json:"accountId"`
			Label     string `json:"label"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req)
		}
		res, err := ddClient.StartCLISignIn(r.Context(), req.AccountID, req.Label)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("POST /api/integrations/doordash/auth/finish", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AccountID   string `json:"accountId"`
			Label       string `json:"label"`
			CallbackURL string `json:"callbackUrl"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		acct, err := ddClient.FinishCLISignIn(r.Context(), req.AccountID, req.Label, req.CallbackURL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"account": acct.Public()})
	}))

	mux.HandleFunc("POST /api/integrations/signal/link/start", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			DeviceName string `json:"deviceName"`
			AccountID  string `json:"accountId"`
			Label      string `json:"label"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req)
		}
		sess, err := sigClient.StartLink(r.Context(), req.DeviceName, req.AccountID, req.Label)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"session": sess})
	}))

	mux.HandleFunc("GET /api/integrations/signal/link/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		sess, ok := sigClient.GetLinkStatus(r.PathValue("id"))
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "signal link session not found"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"session": sess})
	}))

	mux.HandleFunc("POST /api/integrations/signal/link/{id}/cancel", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		sess, ok := sigClient.CancelLink(r.PathValue("id"))
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "signal link session not found"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"session": sess})
	}))

	mux.HandleFunc("POST /api/integrations/gmessages/pair/start", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AccountID    string            `json:"accountId"`
			Label        string            `json:"label"`
			CookiesInput string            `json:"cookiesInput"`
			Cookies      map[string]string `json:"cookies"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON request"})
			return
		}
		sess, err := gmClient.StartGooglePair(r.Context(), req.AccountID, req.Label, req.CookiesInput, req.Cookies)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"session": sess})
	}))

	mux.HandleFunc("GET /api/integrations/gmessages/pair/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		sess, ok := gmClient.GetPairStatus(r.PathValue("id"))
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "gmessages pair session not found"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"session": sess})
	}))

	mux.HandleFunc("POST /api/integrations/gmessages/pair/{id}/cancel", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		sess, ok := gmClient.CancelPair(r.PathValue("id"))
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "gmessages pair session not found"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"session": sess})
	}))

	return map[string]http.Handler{
		"big-boi-gsuite":   gsMCP,
		"big-boi-github":   ghMCP,
		"big-boi-doordash": ddMCP,
		"big-boi-messages": msgMCP,
	}
}

func buildIntegrationSummaries(
	r *http.Request,
	cfg Config,
	store *integrations.Store,
	gsClient *integrations.GSuiteClient,
	ghClient *integrations.GitHubClient,
	ddClient *integrations.DoorDashClient,
	imClient *integrations.IMessageClient,
	sigClient *integrations.SignalClient,
	gmClient *integrations.GMessagesClient,
) []IntegrationProviderSummary {
	gsAccounts := store.ListPublic(integrations.ProviderGSuite)
	gsExtras := gsClient.ExtrasStatus(r.Context())
	ghAccounts := store.ListPublic(integrations.ProviderGitHub)
	ddAccounts := store.ListPublic(integrations.ProviderDoorDash)
	ddStatus := ddClient.CLIStatus(r.Context())
	imAccounts := store.ListPublic(integrations.ProviderIMessage)
	imStatus := imClient.HostStatus(r.Context())
	sigAccounts := store.ListPublic(integrations.ProviderSignal)
	sigStatus := sigClient.HostStatus(r.Context())
	gmAccounts := store.ListPublic(integrations.ProviderGMessages)
	gmStatus := gmClient.HostStatus()
	if ddStatus.BridgeConnected && len(ddAccounts) == 0 {
		ddAccounts = []integrations.PublicAccount{{
			ID:         "keychain-bridge",
			Provider:   integrations.ProviderDoorDash,
			Label:      "macOS Keychain Bridge (dd-cli)",
			Enabled:    true,
			Default:    true,
			HasToken:   true,
			Connected:  true,
			EnvManaged: true,
		}}
	}

	imSummary := summarizeAccountCount(imAccounts, "iMessage account")
	if !imStatus.Supported {
		imSummary = "Unsupported on " + imStatus.OS
	} else if len(imAccounts) == 0 && imStatus.DBReadable {
		imSummary = "macOS Messages ready (add account to customize)"
	}

	sigSummary := summarizeAccountCount(sigAccounts, "Signal account")
	if len(sigAccounts) == 0 && len(sigStatus.LinkedAccounts) > 0 {
		sigSummary = itoa(len(sigStatus.LinkedAccounts)) + " linked Signal number" + pluralSuffix(len(sigStatus.LinkedAccounts)) + " detected"
	}

	gmSummary := summarizeAccountCount(gmAccounts, "Google Messages phone")
	if len(gmStatus.ConnectedAccounts) > 0 {
		gmSummary = itoa(len(gmStatus.ConnectedAccounts)) + " connected Google Messages session" + pluralSuffix(len(gmStatus.ConnectedAccounts))
	}

	gsuiteEventSource := "pull:gsuite"
	gsuiteEventTransport := "pull"
	if gsExtras.PushConfigured {
		gsuiteEventSource = "push:gsuite"
		gsuiteEventTransport = "push"
	}

	out := []IntegrationProviderSummary{
		{
			ID:              "gsuite",
			Name:            "Google Workspace",
			Description:     "Personal Gmail & Calendar OAuth accounts, Google Maps & Google Flights MCP tools, Gmail Pub/Sub push webhooks, and polling fallback.",
			Category:        "domain",
			MCPServer:       "big-boi-gsuite",
			SkillName:       "big-boi-gsuite",
			EventSource:     gsuiteEventSource,
			EventTransport:  gsuiteEventTransport,
			SupportsOAuth:   true,
			OAuthConfigured: gsClient.OAuthConfigured(),
			StatusSummary:   summarizeAccountCount(gsAccounts, "OAuth account"),
			GoogleExtras:    &gsExtras,
			Accounts:        gsAccounts,
		},
		{
			ID:              "github",
			Name:            "GitHub",
			Description:     "Repository/PR automation and verified webhook forwarding from Fleet edge.",
			Category:        "domain",
			MCPServer:       "big-boi-github",
			SkillName:       "big-boi-github",
			EventSource:     "push:github",
			EventTransport:  "push",
			SupportsOAuth:   true,
			OAuthConfigured: ghClient.OAuthConfigured(),
			StatusSummary:   summarizeAccountCount(ghAccounts, "GitHub account"),
			Accounts:        ghAccounts,
		},
		{
			ID:             "doordash",
			Name:           "DoorDash",
			Description:    "Personal food delivery ordering & tracking via dd-cli and doordash-mcp wrapper.",
			Category:       "domain",
			MCPServer:      "big-boi-doordash",
			SkillName:      "big-boi-doordash",
			EventSource:    "pull:doordash",
			EventTransport: "pull",
			CLIStatus:      &ddStatus,
			StatusSummary:  summarizeAccountCount(ddAccounts, "DoorDash account"),
			Accounts:       ddAccounts,
		},
		{
			ID:             "imessage",
			Name:           "iMessage",
			Description:    "Personal macOS Messages (chat.db + AppleScript) MCP tools and real-time Fleet SSE stream.",
			Category:       "domain",
			MCPServer:      "big-boi-messages",
			SkillName:      "big-boi-messages",
			EventSource:    "stream:imessage",
			EventTransport: "sse",
			HostSupported:  &imStatus.Supported,
			HostReason:     imStatus.Reason,
			IMessageStatus: &imStatus,
			StatusSummary:  imSummary,
			Accounts:       imAccounts,
		},
		{
			ID:             "signal",
			Name:           "Signal",
			Description:    "Personal Signal messaging via signal-cli JSON-RPC daemon, SQLite history, and Fleet SSE stream.",
			Category:       "domain",
			MCPServer:      "big-boi-messages",
			SkillName:      "big-boi-messages",
			EventSource:    "stream:signal",
			EventTransport: "sse",
			HostSupported:  &sigStatus.Supported,
			HostReason:     sigStatus.Reason,
			SignalStatus:   &sigStatus,
			StatusSummary:  sigSummary,
			Accounts:       sigAccounts,
		},
		{
			ID:              "gmessages",
			Name:            "Google Messages",
			Description:     "Personal Android RCS, SMS, and MMS messaging via pure-Go libgm Google Account + emoji pairing, SQLite history, and Fleet SSE stream.",
			Category:        "domain",
			MCPServer:       "big-boi-messages",
			SkillName:       "big-boi-messages",
			EventSource:     "stream:gmessages",
			EventTransport:  "sse",
			HostSupported:   &gmStatus.Supported,
			HostReason:      gmStatus.Reason,
			GMessagesStatus: &gmStatus,
			StatusSummary:   gmSummary,
			Accounts:        gmAccounts,
		},
		{
			ID:             "bluesky",
			Name:           "Bluesky",
			Description:    "Public social post pulling into Big Boi public stream.",
			Category:       "platform",
			EventSource:    "pull:bluesky",
			EventTransport: "pull",
			ReadOnly:       true,
			StudioTab:      "events",
			StatusSummary:  blueskyStatusSummary(r, cfg),
			Accounts:       []integrations.PublicAccount{},
		},
		{
			ID:             "x",
			Name:           "X (Twitter)",
			Description:    "Owned X API OAuth / Bearer timeline pulling into Studio.",
			Category:       "platform",
			EventSource:    "pull:x",
			EventTransport: "pull",
			ReadOnly:       true,
			StudioTab:      "events",
			StatusSummary:  xStatusSummary(r, cfg),
			Accounts:       []integrations.PublicAccount{},
		},
		{
			ID:            "vault",
			Name:          "Personal Obsidian Vault",
			Description:   "Bidirectional Obsidian vault sync, search index, and bigboi_vault_* MCP tools.",
			Category:      "platform",
			MCPServer:     "big-boi",
			SkillName:     "big-boi",
			ReadOnly:      true,
			StudioTab:     "vault",
			StatusSummary: vaultStatusSummary(cfg),
			Accounts:      []integrations.PublicAccount{},
		},
	}
	return out
}

func summarizeAccountCount(accts []integrations.PublicAccount, noun string) string {
	if len(accts) == 0 {
		return "No accounts connected"
	}
	enabled := 0
	for _, a := range accts {
		if a.Enabled {
			enabled++
		}
	}
	return strings.TrimSpace(strings.Join([]string{
		itoa(enabled) + "/" + itoa(len(accts)),
		noun + pluralSuffix(len(accts)),
		"enabled",
	}, " "))
}

func pluralSuffix(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}

func blueskyStatusSummary(r *http.Request, cfg Config) string {
	h, source := resolveBlueskyHandle(r.Context(), cfg, "")
	if h == "" {
		return "No Bluesky handle configured"
	}
	return "Handle @" + h + " (" + source + ")"
}

func xStatusSummary(r *http.Request, cfg Config) string {
	h, _ := resolveXHandle(r.Context(), cfg, "")
	if h == "" {
		return "No X handle configured"
	}
	return "Handle @" + h
}

func vaultStatusSummary(cfg Config) string {
	if cfg.VaultManager == nil {
		return "Vault manager disabled"
	}
	eff := cfg.VaultManager.EffectiveConfig()
	if !eff.Enabled {
		return "Disabled"
	}
	return "Enabled (" + cmp.Or(eff.VaultDir, "configured") + ")"
}

func validateIntegrationMetadataURLs(meta map[string]string) error {
	for _, key := range []string{"api_base_url", "mcp_url", "rpc_url"} {
		raw := strings.TrimSpace(meta[key])
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return errors.New(key + " must be a valid URL")
		}
		host := strings.ToLower(u.Hostname())
		if u.Scheme == "https" {
			continue
		}
		if u.Scheme == "http" && (host == "127.0.0.1" || host == "localhost" || host == "::1") {
			continue
		}
		return errors.New(key + " must use https:// (or loopback http://)")
	}
	return nil
}
