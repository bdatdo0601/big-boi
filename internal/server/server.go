package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/fleetassistant"
	"github.com/bdatdo0601/big-boi/internal/ingest"
	"github.com/bdatdo0601/big-boi/internal/integrations"
	"github.com/bdatdo0601/big-boi/internal/interest"
	"github.com/bdatdo0601/big-boi/internal/mcp"
	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/store"
	"github.com/bdatdo0601/big-boi/internal/vault"
)

// SSEEvent is pushed to connected Studio EventSource clients.
type SSEEvent struct {
	Type     string
	DataJSON string
}

// SSEBroker fans out live events to Studio SSE subscribers.
type SSEBroker struct {
	mu        sync.Mutex
	listeners map[uint64]chan SSEEvent
	nextID    uint64
}

// NewSSEBroker creates an SSEBroker.
func NewSSEBroker() *SSEBroker {
	return &SSEBroker{listeners: make(map[uint64]chan SSEEvent)}
}

// Subscribe registers a subscriber channel and returns an unsubscribe function.
func (b *SSEBroker) Subscribe() (<-chan SSEEvent, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	id := b.nextID
	b.nextID++
	ch := make(chan SSEEvent, 16)
	b.listeners[id] = ch
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			delete(b.listeners, id)
			close(ch)
		})
	}
}

// Publish broadcasts an event to all active SSE subscribers.
func (b *SSEBroker) Publish(eventType, dataJSON string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ev := SSEEvent{Type: eventType, DataJSON: dataJSON}
	for _, ch := range b.listeners {
		select {
		case ch <- ev:
		default:
		}
	}
}

// Config configures the Big Boi HTTP server.
type Config struct {
	Repo               *store.Repository
	Auth               auth.Config
	TokenVerifier      auth.TokenVerifier
	VaultManager       *vault.Manager
	ObsidianVaultDir   string
	ObsidianPostsDir   string
	ObsidianDraftsDir  string
	ObsidianArchiveDir string
	ObsidianMediaDir   string
	ObsidianDocsDir    string
	DataDir            string
	MediaDir            string
	MediaStore          media.ObjectStore
	HEICConverter       media.HEICConverter
	PosterFetcher       content.PosterFetcher
	SocialMediaEnricher *ingest.SocialMediaEnricher
	ReferenceEnricher   ingest.ReferenceEnricher
	SyncMutex           *sync.Mutex
	PublishMutex        *sync.Mutex
	IngestWebhookSecret string
	FleetUIURL          string
	BlueskyHandle      string
	BlueskyBaseURL     string
	XHandle            string
	XUserID            string
	XAPIBaseURL        string
	XAuthorizeURL      string
	XBearerToken       string
	XClientID          string
	XClientSecret      string
	XRedirectURI       string
	XTokenStore        *ingest.XOAuth2TokenStore
	XUserCache         *ingest.XUserCache
	PublishConfig      publish.Config
	AutoPublisher      *publish.AutoPublisher
	FleetEmitter       publish.FleetEventEmitter
	EventEmitStore     *EventEmitStore
	TypstRunner        resume.TypstRunner
	FleetAssistant     *fleetassistant.Client
	ResumeAgent        resume.TailorAgent
	InterestPoller     *interest.Poller
	FleetEventsFetcher interest.FleetEventsFetcher
	PublicSiteOrigin     string
	GoogleClientID       string
	GoogleClientSecret   string
	GoogleRedirectURI    string
	GoogleMapsAPIKey     string
	GoogleMapsMCPURL     string
	GoogleMapsOPRef      string
	GoogleFlightsMCPBin  string
	GitHubClientID       string
	GitHubClientSecret   string
	GitHubRedirectURI    string
	GitHubToken          string
	GitHubWebhookSecret  string
	GitHubUsername       string
	DoorDashToken        string
	DoorDashMCPURL       string
	DoorDashCLIBin       string
	DoorDashBridgeSocket string
	DoorDashMCPEntry     string
	DoorDashTokenFile    string
	IMessageDBPath       string
	IMessageCLIBin       string
	SignalCLIBin         string
	SignalConfigDir      string
	SignalRPCURL         string
	SignalRPCSocket      string
	SignalAccount        string
	FleetAPIURL          string
	IntegrationsStore    *integrations.Store
	GSuiteClient         *integrations.GSuiteClient
	GitHubClient         *integrations.GitHubClient
	DoorDashClient       *integrations.DoorDashClient
	IMessageClient       *integrations.IMessageClient
	SignalClient         *integrations.SignalClient
	GMessagesClient      *integrations.GMessagesClient
	HTTPClient           *http.Client
	SSEBroker          *SSEBroker
	OnPublish          func(ctx context.Context)
	StudioFS           fs.FS
}

// NewHandler constructs the HTTP mux for Studio, Auth, MCP, and Fleet webhooks.
func NewHandler(cfg Config) http.Handler {
	broker := cfg.SSEBroker
	if broker == nil {
		broker = NewSSEBroker()
	}
	verifier := cfg.TokenVerifier
	if verifier == nil && !cfg.Auth.DevBypassAuth {
		verifier = auth.NewOIDCTokenVerifier(cfg.Auth.IssuerURL, cfg.Auth.ClientID, cfg.Auth.HTTPClient)
	}
	studioFS := cfg.StudioFS
	if studioFS == nil {
		sub, err := fs.Sub(StudioDistFS, "studiodist")
		if err == nil {
			studioFS = sub
		}
	}

	mediaStore := cfg.MediaStore
	if mediaStore == nil {
		mediaStore = media.NewLocalObjectStore(cfg.MediaDir)
	}
	heicConverter := cfg.HEICConverter
	if heicConverter == nil {
		heicConverter = media.DefaultHEICConverter()
	}
	draftsDir := cmp.Or(strings.TrimSpace(cfg.ObsidianDraftsDir), strings.TrimSpace(cfg.ObsidianPostsDir))
	syncMu := cfg.SyncMutex
	if syncMu == nil {
		syncMu = &sync.Mutex{}
	}
	publishMu := cfg.PublishMutex
	if publishMu == nil {
		publishMu = &sync.Mutex{}
	}
	webhookSecret := cmp.Or(strings.TrimSpace(cfg.IngestWebhookSecret), strings.TrimSpace(os.Getenv("BIGBOI_INGEST_WEBHOOK_SECRET")))
	if len(cfg.Auth.AllowedEmails) == 0 {
		cfg.Auth.AllowedEmails = splitCSVList(os.Getenv("BIGBOI_ALLOWED_EMAILS"))
	}
	if len(cfg.Auth.AllowedSubs) == 0 {
		cfg.Auth.AllowedSubs = splitCSVList(os.Getenv("BIGBOI_ALLOWED_SUBS"))
	}
	posterFetcher := cfg.PosterFetcher
	if posterFetcher == nil {
		posterFetcher = &content.HTTPPosterFetcher{
			TMDBAPIKey: os.Getenv("BIGBOI_TMDB_API_KEY"),
			RAWGAPIKey: os.Getenv("BIGBOI_RAWG_API_KEY"),
			HTTPClient: cfg.HTTPClient,
			MediaStore: mediaStore,
			Repo:       cfg.Repo,
		}
	}
	posterSearcher, ok := posterFetcher.(content.PosterSearcher)
	if !ok {
		posterSearcher = &content.HTTPPosterFetcher{
			TMDBAPIKey: os.Getenv("BIGBOI_TMDB_API_KEY"),
			RAWGAPIKey: os.Getenv("BIGBOI_RAWG_API_KEY"),
			HTTPClient: cfg.HTTPClient,
			MediaStore: mediaStore,
			Repo:       cfg.Repo,
		}
	}

	emitStore := cfg.EventEmitStore
	if emitStore == nil {
		emitStore = NewEventEmitStore(cfg.DataDir)
	}
	xUserCache := cfg.XUserCache
	if xUserCache == nil {
		xUserCache = ingest.NewXUserCache(cfg.DataDir)
	}
	xTokenStore := cfg.XTokenStore
	if xTokenStore == nil {
		xTokenStore = ingest.NewXOAuth2TokenStore(cfg.DataDir)
	}
	if emitStore == nil {
		emitStore = NewEventEmitStore(cfg.DataDir)
	}
	fleetEmitter := NewFilteringFleetEventEmitter(cfg.FleetEmitter, emitStore)

	mcpHandler := mcp.Handler(mcp.Deps{
		Repo:              cfg.Repo,
		VaultManager:      cfg.VaultManager,
		ObsidianVaultDir:  cfg.ObsidianVaultDir,
		ObsidianPostsDir:  draftsDir,
		MediaDir:          cfg.MediaDir,
		MediaStore:        mediaStore,
		PublishConfig:     cfg.PublishConfig,
		AutoPublisher:     cfg.AutoPublisher,
		PublishMutex:      publishMu,
		FleetEmitter:      fleetEmitter,
		TypstRunner:       cfg.TypstRunner,
		ReferenceEnricher: cfg.ReferenceEnricher,
		HTTPClient:        cfg.HTTPClient,
		OnStudioEvent:     broker.Publish,
	})

	isLocalOrAuthAllowed := func(r *http.Request) bool {
		if isLoopbackRequest(r) {
			return true
		}
		if _, ok := auth.ResolveCookieSessionUser(r, cfg.Auth); ok {
			return true
		}
		if webhookSecret != "" {
			authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
			if strings.HasPrefix(authHeader, "Bearer ") {
				tok := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
				if tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(webhookSecret)) == 1 {
					return true
				}
			}
		}
		return false
	}
	requireLocalOrAuth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !isLocalOrAuthAllowed(r) {
				status := http.StatusUnauthorized
				if r.URL.Path == "/internal/config-reload" {
					status = http.StatusForbidden
				}
				writeJSON(w, status, map[string]string{"error": "Unauthorized"})
				return
			}
			next(w, r)
		}
	}
	requireJSONPost := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if err != nil || !strings.EqualFold(mt, "application/json") {
					writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "Content-Type must be application/json"})
					return
				}
			}
			next(w, r)
		}
	}
	schedulePublish := func(reason string) {
		if cfg.AutoPublisher != nil {
			cfg.AutoPublisher.Schedule(reason)
		}
	}
	liveSyncer := newLiveEventsSyncer(cfg.Repo, cfg.PublishConfig.S3Sync, cfg.PublishConfig.SiteBucket)
	scheduleLiveEventsSync := func() {
		if liveSyncer != nil {
			liveSyncer.Schedule()
		}
	}

	mux := http.NewServeMux()

	effectiveObsidianDirs := func() (vaultRoot, effDrafts, effArchive, effMedia, effDocs string) {
		if cfg.VaultManager != nil {
			eff := cfg.VaultManager.EffectiveConfig()
			return eff.VaultDir, eff.DraftsDir, eff.ArchiveDir, eff.MediaDir, eff.DocsDir
		}
		return cfg.ObsidianVaultDir, draftsDir, cfg.ObsidianArchiveDir, cfg.ObsidianMediaDir, cfg.ObsidianDocsDir
	}

	publishVaultStatus := func(st vault.Status) {
		b, _ := json.Marshal(st)
		broker.Publish("vault.status", string(b))
	}

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "big-boi-go"})
	})

	mux.HandleFunc("POST /internal/config-reload", requireLocalOrAuth(func(w http.ResponseWriter, r *http.Request) {
		if cfg.VaultManager == nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "configured": false})
			return
		}
		if err := cfg.VaultManager.Reload(r.Context()); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		st := cfg.VaultManager.Status(r.Context())
		publishVaultStatus(st)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": st})
	}))

	mux.HandleFunc("OPTIONS /api/ping", func(w http.ResponseWriter, r *http.Request) {
		applyMeshCORS(w, r.Header.Get("Origin"), cfg.Auth.DevBypassAuth)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		applyMeshCORS(w, r.Header.Get("Origin"), cfg.Auth.DevBypassAuth)
		fleetURL := cfg.FleetUIURL
		if fleetURL == "" {
			fleetURL = "https://fleet.datbdo.com"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"mesh":      true,
			"service":   "big-boi",
			"studioUrl": "https://bigboi.fleet.datbdo.com",
			"fleetUrl":  fleetURL,
		})
	})

	mux.HandleFunc("GET /auth/login", handleLogin(cfg))
	mux.HandleFunc("GET /auth/callback", handleCallback(cfg, verifier))
	mux.HandleFunc("POST /auth/logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name:     auth.SessionCookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Secure:   isSecureRequest(r, cfg),
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /auth/me", func(w http.ResponseWriter, r *http.Request) {
		user, ok := auth.ResolveSessionUser(r, cfg.Auth)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"authenticated": false, "user": nil})
			return
		}
		fleetURL := cfg.FleetUIURL
		if fleetURL == "" {
			fleetURL = "https://fleet.datbdo.com"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": true,
			"user":          user,
			"fleetUrl":      fleetURL,
		})
	})

	mux.HandleFunc("/mcp", requireLocalOrAuth(requireJSONPost(mcpHandler.ServeHTTP)))

	mux.HandleFunc("POST /internal/fleet-events", requireLocalOrAuth(requireJSONPost(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body"})
			return
		}
		var env fleetStreamWebhookEnvelope
		if err := json.Unmarshal(bodyBytes, &env); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if op := strings.ToLower(strings.TrimSpace(env.Op)); op == "upsert" || op == "delete" {
			handleStreamWebhookEnvelope(w, r, cfg, broker, schedulePublish, scheduleLiveEventsSync, env, op)
			return
		}

		var raw publish.RawFleetBusEvent
		if err := json.Unmarshal(bodyBytes, &raw); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		rules, err := cfg.Repo.ListEventRules(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		eval := publish.EvaluateFleetEvent(raw, rules)
		if eval.Event == nil || eval.Action == model.EventRuleActionIgnore {
			writeJSON(w, http.StatusOK, map[string]any{
				"projected": false,
				"action":    eval.Action,
				"ruleId":    eval.RuleID,
			})
			return
		}
		if canonicalTS, ok := ingest.ResolveCanonicalSocialTimestamp(eval.Event.Source, eval.Event.RawType, eval.Event.URL); ok {
			eval.Event.Timestamp = canonicalTS
		}
		saved, err := cfg.Repo.UpsertEvent(r.Context(), *eval.Event)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		promotedPostID := saved.PromotedPostID
		if eval.PromoteToThought {
			if promotedPost, updatedEvt, pErr := promoteEventToThought(r.Context(), cfg.Repo, broker, cfg.SocialMediaEnricher, saved); pErr == nil {
				saved = updatedEvt
				promotedPostID = promotedPost.ID
			} else {
				log.Printf("auto-promote thought for event %s warning: %v", saved.ID, pErr)
			}
		}
		b, _ := json.Marshal(saved)
		broker.Publish("event.projected", string(b))
		livePublished := false
		if saved.Public {
			livePublished = publishLivePublicEvent(r.Context(), cfg.PublishConfig.AppSync, saved)
			scheduleLiveEventsSync()
		}
		if raw.Type != "bigboi.public.published" && (saved.Public || promotedPostID != "") {
			schedulePublish("event.public_ingested")
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"projected":      saved.Public,
			"public":         saved.Public,
			"action":         eval.Action,
			"ruleId":         eval.RuleID,
			"id":             saved.ID,
			"promotedPostId": promotedPostID,
			"livePublished":  livePublished,
		})
	})))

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
		handle, handleSource := resolveBlueskyHandle(r.Context(), cfg, pullReq.Handle)
		pullReq.Handle = handle
		res, err := ingest.PullBlueskyFeed(r.Context(), ingest.BlueskyPullConfig{
			BaseURL:    cfg.BlueskyBaseURL,
			Handle:     handle,
			HTTPClient: cfg.HTTPClient,
		}, pullReq)
		if err != nil {
			log.Printf("bluesky pull failed (handle=%q source=%s): %v", handle, handleSource, err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		log.Printf("bluesky pull completed (handle=%q source=%s): events=%d cursor=%q", handle, handleSource, len(res.Events), res.Cursor)
		writeJSON(w, http.StatusOK, res)
	}
	mux.HandleFunc("GET /internal/pull/bluesky", requireLocalOrAuth(handlePullBluesky))
	mux.HandleFunc("POST /internal/pull/bluesky", requireLocalOrAuth(handlePullBluesky))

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
		handle, handleSource := resolveXHandle(r.Context(), cfg, pullReq.Handle)
		pullReq.Handle = handle
		xCfg := buildXTimelineConfig(cfg, handle, pullReq.UserID, xUserCache, xTokenStore)
		res, err := ingest.PullXTimeline(r.Context(), xCfg, pullReq)
		if err != nil {
			log.Printf("x pull failed (handle=%q userId=%q source=%s authMode=%q): %v", handle, xCfg.UserID, handleSource, xCfg.AuthMode(), err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		log.Printf("x pull completed (handle=%q userId=%q source=%s authMode=%q): events=%d cursor=%q", handle, xCfg.UserID, handleSource, xCfg.AuthMode(), len(res.Events), res.Cursor)
		writeJSON(w, http.StatusOK, res)
	}
	mux.HandleFunc("GET /internal/pull/x", requireLocalOrAuth(handlePullX))
	mux.HandleFunc("POST /internal/pull/x", requireLocalOrAuth(handlePullX))

	requireAuth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if _, ok := auth.ResolveSessionUser(r, cfg.Auth); !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Unauthorized"})
				return
			}
			next(w, r)
		}
	}

	mux.HandleFunc("GET /api/config/vault", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		st := cfg.VaultManager.Status(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"config":       cfg.VaultManager.PluginConfig().Vault,
			"effective":    st.Effective,
			"source":       st.Source,
			"configSource": st.ConfigSource,
			"status":       st,
		})
	}))

	mux.HandleFunc("PUT /api/config/vault", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		var req vault.VaultConfig
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid vault config JSON"})
			return
		}
		if err := cfg.VaultManager.UpdateVaultConfig(r.Context(), req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		st := cfg.VaultManager.Status(r.Context())
		publishVaultStatus(st)
		writeJSON(w, http.StatusOK, map[string]any{
			"config":       cfg.VaultManager.PluginConfig().Vault,
			"effective":    st.Effective,
			"source":       st.Source,
			"configSource": st.ConfigSource,
			"status":       st,
		})
	}))

	mux.HandleFunc("GET /api/vault/status", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		writeJSON(w, http.StatusOK, cfg.VaultManager.Status(r.Context()))
	}))

	mux.HandleFunc("POST /api/vault/resync", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		st, err := cfg.VaultManager.TriggerResync(r.Context())
		publishVaultStatus(st)
		if err != nil {
			statusCode := http.StatusInternalServerError
			if errors.Is(err, vault.ErrVaultNotConfigured) {
				statusCode = http.StatusBadRequest
			}
			writeJSON(w, statusCode, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, st)
	}))

	mux.HandleFunc("POST /api/vault/sync/restart", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		st := cfg.VaultManager.RestartSync(r.Context())
		publishVaultStatus(st)
		writeJSON(w, http.StatusOK, st)
	}))

	mux.HandleFunc("GET /api/sse", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		flusher, _ := w.(http.Flusher)

		_, _ = fmt.Fprintf(w, "event: ready\ndata: {\"ok\":true}\n\n")
		if flusher != nil {
			flusher.Flush()
		}

		ch, unsub := broker.Subscribe()
		defer unsub()
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, ev.DataJSON)
				if flusher != nil {
					flusher.Flush()
				}
			case <-ticker.C:
				_, _ = fmt.Fprint(w, ": keepalive\n\n")
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
	}))

	mux.HandleFunc("GET /api/portfolio", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		mp, hash, err := cfg.Repo.GetPortfolio(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		var hashPtr *string
		if hash != "" {
			hashPtr = &hash
		}
		writeJSON(w, http.StatusOK, map[string]any{"portfolio": mp, "contentHash": hashPtr})
	}))

	mux.HandleFunc("PUT /api/portfolio", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var mp model.MasterPortfolio
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&mp); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid portfolio JSON"})
			return
		}
		hash, err := cfg.Repo.SavePortfolio(r.Context(), mp)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if fleetEmitter != nil {
			_ = fleetEmitter.Emit(r.Context(), publish.FleetEventEnvelope{
				Type:      "bigboi.portfolio.updated",
				Source:    "plugin:big-boi",
				Subject:   "portfolio/master",
				Severity:  "info",
				Title:     "Updated master portfolio",
				DedupeKey: "portfolio:" + hash,
				Payload:   map[string]any{"visibility": "public", "contentHash": hash},
			})
		}
		broker.Publish("portfolio.updated", fmt.Sprintf(`{"contentHash":%q}`, hash))
		schedulePublish("portfolio.updated")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "contentHash": hash})
	}))

	mux.HandleFunc("GET /api/artifacts", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		arts, err := cfg.Repo.ListArtifacts(r.Context(), "")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"artifacts": arts})
	}))

	mux.HandleFunc("POST /api/artifacts", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		const maxUploadBodyBytes = 26 << 20
		const maxArtifactFileBytes = 25 << 20
		r.Body = http.MaxBytesReader(w, r.Body, maxUploadBodyBytes)
		if err := r.ParseMultipartForm(maxUploadBodyBytes); err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "upload exceeds 25 MiB limit"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected multipart form"})
			return
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file is required"})
			return
		}
		defer func() { _ = file.Close() }()
		data, err := io.ReadAll(io.LimitReader(file, maxArtifactFileBytes+1))
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "upload exceeds 25 MiB limit"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if len(data) > maxArtifactFileBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file exceeds 25 MiB limit"})
			return
		}
		if len(data) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file is empty"})
			return
		}
		if isBlockedUploadExtension(hdr.Filename) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "HTML and JavaScript uploads are not allowed"})
			return
		}

		title := strings.TrimSpace(r.FormValue("title"))
		if title == "" {
			title = deriveTitleFromFilename(hdr.Filename)
		}
		caption := strings.TrimSpace(r.FormValue("caption"))
		alt := strings.TrimSpace(r.FormValue("alt"))
		galleryRaw := strings.TrimSpace(r.FormValue("gallery"))
		inGallery := strings.EqualFold(galleryRaw, "true") || galleryRaw == "1"

		kind := r.FormValue("kind")
		switch kind {
		case "diagram", "video", "pdf", "link":
		default:
			kind = "image"
		}
		vis := "private"
		if r.FormValue("visibility") == "public" {
			vis = "public"
		}

		mimeType, sniffErr := sniffArtifactMimeType(data, hdr.Filename)
		if sniffErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": sniffErr.Error()})
			return
		}
		ext := safeFileExt(hdr.Filename, mimeType)
		if (kind == "image" || kind == "diagram") && isHEICBytesOrSafeFallback(data, hdr.Filename, mimeType) {
			norm, convErr := media.NormalizeImageForWeb(r.Context(), heicConverter, data, hdr.Filename, mimeType)
			if convErr != nil {
				writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "Failed to convert HEIC image: " + convErr.Error()})
				return
			}
			data = norm.Data
			mimeType = norm.MimeType
			ext = norm.Ext
		}

		var width, height int
		if cfgImg, _, decErr := image.DecodeConfig(bytes.NewReader(data)); decErr == nil {
			if cfgImg.Width > 0 && cfgImg.Height > 0 {
				width = cfgImg.Width
				height = cfgImg.Height
			}
		}

		id := "art-" + randHex(6)
		sha := store.SHA256Hex(string(data))
		cat := media.CategoryUploads
		if inGallery {
			cat = media.CategoryGallery
		}
		stored, err := mediaStore.Put(r.Context(), media.PutInput{
			Category:    cat,
			Visibility:  vis,
			SHA256:      sha,
			Ext:         ext,
			ContentType: mimeType,
			Data:        data,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		saved, err := cfg.Repo.SaveArtifact(r.Context(), model.Artifact{
			ID:         id,
			AssetKey:   "asset://" + id,
			Kind:       kind,
			Title:      title,
			Caption:    caption,
			Alt:        alt,
			URL:        stored.PublicURL,
			MimeType:   mimeType,
			FilePath:   stored.LocalPath,
			StorageKey: stored.StorageKey,
			SHA256:     "sha256:" + sha,
			Width:      width,
			Height:     height,
			Visibility: vis,
			Gallery:    inGallery,
			CreatedAt:  time.Now().UTC().Format(time.RFC3339),
		})
		if err != nil {
			if otherKey, _ := hasOtherArtifactUsingBlob(r.Context(), cfg.Repo, id, stored.StorageKey, stored.LocalPath); !otherKey {
				_ = mediaStore.Delete(r.Context(), stored.StorageKey, stored.LocalPath)
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(saved)
		broker.Publish("artifact.updated", string(b))
		if saved.Visibility == "public" {
			schedulePublish("artifact.created")
		}
		writeJSON(w, http.StatusCreated, map[string]any{"artifact": saved})
	}))

	mux.HandleFunc("GET /api/artifacts/{id}/file", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		art, err := cfg.Repo.GetArtifactByKey(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if art == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Artifact not found"})
			return
		}
		if art.StorageKey != "" || art.FilePath != "" {
			if data, detectedCT, gErr := mediaStore.Get(r.Context(), art.StorageKey, art.FilePath); gErr == nil {
				ct := nonEmpty(art.MimeType, detectedCT)
				etag := art.SHA256
				if media.IsHEIC(data, nonEmpty(art.StorageKey, art.FilePath), ct) {
					var jpegBytes []byte
					var cachePath string
					if cfg.MediaDir != "" {
						cachePath = filepath.Join(cfg.MediaDir, ".heic-cache", store.SHA256Hex(string(data))+".jpg")
						if cached, cErr := os.ReadFile(cachePath); cErr == nil && len(cached) > 0 {
							jpegBytes = cached
						}
					}
					if len(jpegBytes) == 0 {
						if convBytes, convErr := heicConverter.ConvertToJPEG(r.Context(), data); convErr == nil && len(convBytes) > 0 {
							jpegBytes = convBytes
							if cachePath != "" && os.MkdirAll(filepath.Dir(cachePath), 0o755) == nil {
								_ = os.WriteFile(cachePath, jpegBytes, 0o644)
							}
						}
					}
					if len(jpegBytes) > 0 {
						data = jpegBytes
						ct = "image/jpeg"
						if etag != "" {
							etag += "-jpg"
						}
					} else {
						ct = media.DetectContentType(data, nonEmpty(art.StorageKey, art.FilePath), ct)
					}
				}
				w.Header().Set("X-Content-Type-Options", "nosniff")
				if ct != "" {
					w.Header().Set("Content-Type", ct)
				}
				if !isSafeInlineArtifactType(ct) {
					w.Header().Set("Content-Security-Policy", "sandbox")
					w.Header().Set("Content-Disposition", "attachment")
				}
				if etag != "" {
					w.Header().Set("ETag", fmt.Sprintf("%q", etag))
				}
				w.Header().Set("Cache-Control", "private, no-cache")
				_, _ = w.Write(data)
				return
			}
		}
		if strings.HasPrefix(art.URL, "http://") || strings.HasPrefix(art.URL, "https://") {
			http.Redirect(w, r, art.URL, http.StatusFound)
			return
		}
		if strings.HasPrefix(art.URL, "/") {
			http.Redirect(w, r, "https://datbdo.com"+art.URL, http.StatusFound)
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Artifact file not found"})
	}))

	mux.HandleFunc("PATCH /api/artifacts/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := cfg.Repo.GetArtifactByKey(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Artifact not found"})
			return
		}
		var patch struct {
			Title      *string `json:"title"`
			Caption    *string `json:"caption"`
			Alt        *string `json:"alt"`
			Visibility *string `json:"visibility"`
			Gallery    *bool   `json:"gallery"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		prevVis := existing.Visibility
		prevGallery := existing.Gallery
		prevStorageKey := existing.StorageKey
		prevURL := existing.URL
		prevFilePath := existing.FilePath
		if patch.Title != nil {
			trimmed := strings.TrimSpace(*patch.Title)
			if trimmed == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title cannot be empty"})
				return
			}
			existing.Title = trimmed
		}
		if patch.Caption != nil {
			existing.Caption = strings.TrimSpace(*patch.Caption)
		}
		if patch.Alt != nil {
			existing.Alt = strings.TrimSpace(*patch.Alt)
		}
		if patch.Visibility != nil {
			switch *patch.Visibility {
			case "public", "private":
				existing.Visibility = *patch.Visibility
			default:
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "visibility must be public or private"})
				return
			}
		}
		if patch.Gallery != nil {
			existing.Gallery = *patch.Gallery
		}
		var movedNewBlob bool
		var copiedNewBlob bool
		if existing.StorageKey != "" && existing.Kind != "pdf" && (existing.Visibility != prevVis || existing.Gallery != prevGallery) {
			cat := media.CategoryForKey(existing.StorageKey, existing.Gallery)
			ext := filepath.Ext(existing.StorageKey)
			sha := strings.TrimPrefix(existing.SHA256, "sha256:")
			if sha == "" {
				sha = strings.TrimSuffix(filepath.Base(existing.StorageKey), ext)
			}
			newKey := media.BuildKey(cat, existing.Visibility, sha, ext, "")
			if newKey != existing.StorageKey {
				sharedOld, _ := hasOtherArtifactUsingBlob(r.Context(), cfg.Repo, existing.ID, existing.StorageKey, "")
				if sharedOld {
					raw, _, gErr := mediaStore.Get(r.Context(), existing.StorageKey, existing.FilePath)
					if gErr != nil {
						writeJSON(w, http.StatusInternalServerError, map[string]string{"error": gErr.Error()})
						return
					}
					putObj, pErr := mediaStore.Put(r.Context(), media.PutInput{
						Category:    cat,
						Visibility:  existing.Visibility,
						SHA256:      sha,
						Ext:         ext,
						ContentType: existing.MimeType,
						Data:        raw,
					})
					if pErr != nil {
						writeJSON(w, http.StatusInternalServerError, map[string]string{"error": pErr.Error()})
						return
					}
					existing.StorageKey = putObj.StorageKey
					existing.URL = putObj.PublicURL
					existing.FilePath = putObj.LocalPath
					copiedNewBlob = true
				} else {
					moved, mErr := mediaStore.Move(r.Context(), existing.StorageKey, newKey, existing.MimeType)
					if mErr != nil {
						writeJSON(w, http.StatusInternalServerError, map[string]string{"error": mErr.Error()})
						return
					}
					existing.StorageKey = moved.StorageKey
					existing.URL = moved.PublicURL
					existing.FilePath = moved.LocalPath
					movedNewBlob = true
				}
			}
		}
		saved, err := cfg.Repo.SaveArtifact(r.Context(), *existing)
		if err != nil {
			if movedNewBlob {
				_, _ = mediaStore.Move(r.Context(), existing.StorageKey, prevStorageKey, existing.MimeType)
			} else if copiedNewBlob {
				if otherNew, _ := hasOtherArtifactUsingBlob(r.Context(), cfg.Repo, existing.ID, existing.StorageKey, existing.FilePath); !otherNew {
					_ = mediaStore.Delete(r.Context(), existing.StorageKey, existing.FilePath)
				}
			}
			_ = prevURL
			_ = prevFilePath
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(saved)
		broker.Publish("artifact.updated", string(b))
		if prevVis == "public" || saved.Visibility == "public" {
			schedulePublish("artifact.updated")
		}
		writeJSON(w, http.StatusOK, map[string]any{"artifact": saved})
	}))

	mux.HandleFunc("DELETE /api/artifacts/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := cfg.Repo.GetArtifactByKey(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Artifact not found"})
			return
		}
		sharedStorageKey, sharedFilePath := hasOtherArtifactUsingBlob(r.Context(), cfg.Repo, existing.ID, existing.StorageKey, existing.FilePath)
		if err := cfg.Repo.DeleteArtifact(r.Context(), existing.ID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		delKey := ""
		if !sharedStorageKey {
			delKey = existing.StorageKey
		}
		delPath := ""
		if !sharedFilePath {
			delPath = existing.FilePath
		}
		if delKey != "" || delPath != "" {
			if err := mediaStore.Delete(r.Context(), delKey, delPath); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
		}
		b, _ := json.Marshal(map[string]string{"id": existing.ID})
		broker.Publish("artifact.updated", string(b))
		if existing.Visibility == "public" {
			schedulePublish("artifact.deleted")
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": existing.ID})
	}))

	mux.HandleFunc("POST /api/artifacts/restore-legacy", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		restored, err := store.RestoreLegacyGallery(r.Context(), cfg.Repo)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(map[string]int{"restored": restored})
		broker.Publish("artifact.updated", string(b))
		if restored > 0 {
			schedulePublish("artifact.restored")
		}
		writeJSON(w, http.StatusOK, map[string]any{"restored": restored, "total": len(store.LegacyGalleryPhotos)})
	}))

	mux.HandleFunc("POST /api/artifacts/gc", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			DryRun *bool `json:"dryRun"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in)
		}
		dryRun := true
		if in.DryRun != nil {
			dryRun = *in.DryRun
		}
		arts, err := cfg.Repo.ListArtifacts(r.Context(), "")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		refs := make(map[string]bool, len(arts))
		for _, art := range arts {
			if art.StorageKey != "" {
				refs[art.StorageKey] = true
			}
		}
		report, err := mediaStore.GC(r.Context(), refs, dryRun)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"report": report})
	}))

	mux.HandleFunc("GET /api/resumes", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		mp, _, _ := cfg.Repo.GetPortfolio(r.Context())
		variants, err := cfg.Repo.ListResumeVariants(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		out := make([]model.StudioResumeVersion, 0, len(variants))
		for _, rv := range variants {
			doc := resume.DocumentFromVariant(mp, rv)
			out = append(out, rv.ToStudioResumeVersion(doc))
		}
		writeJSON(w, http.StatusOK, map[string]any{"resumes": out})
	}))

	mux.HandleFunc("POST /api/resumes", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name            string                `json:"name"`
			TargetCompany   string                `json:"targetCompany"`
			RoleTitle       string                `json:"roleTitle"`
			Visibility      string                `json:"visibility"`
			IsPublicDefault bool                  `json:"isPublicDefault"`
			Document        *model.ResumeDocument `json:"document"`
			SectionOrder    []string              `json:"sectionOrder"`
			IncludePhone    bool                  `json:"includePhone"`
			IncludeSummary  bool                  `json:"includeSummary"`
			IncludePrivate  bool                  `json:"includePrivate"`
			Density         string                `json:"density"`
			FitMode         string                `json:"fitMode"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request JSON"})
			return
		}
		mp, baseHash, err := cfg.Repo.GetPortfolio(r.Context())
		if err != nil || mp == nil {
			if in.Document == nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Initialize master portfolio or provide a document"})
				return
			}
		}

		nowISO := time.Now().UTC().Format(time.RFC3339)
		id := "rv-" + randHex(6)
		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = strings.TrimSpace(in.TargetCompany + " " + in.RoleTitle)
		}
		if name == "" {
			name = "Resume " + id
		}
		vis := normalizeResumeVisibility(in.Visibility, in.IsPublicDefault)
		isPublic := vis == "public" || in.IsPublicDefault

		var doc model.ResumeDocument
		if in.Document != nil {
			doc = model.NormalizeDocument(*in.Document)
		} else {
			doc = resume.PopulateFromPortfolio(*mp, resume.PopulateOptions{
				IncludePhone:   in.IncludePhone && !isPublic,
				IncludePrivate: in.IncludePrivate && !isPublic,
				IncludeSummary: in.IncludeSummary,
				SectionOrder:   in.SectionOrder,
				Density:        in.Density,
				FitMode:        in.FitMode,
			})
		}
		if isPublic {
			doc = model.SanitizeDocumentForPublic(doc)
		}

		compiled, cErr := resume.CompileDocument(r.Context(), doc, cfg.TypstRunner)
		if cErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": cErr.Error()})
			return
		}

		variant := model.ResumeVariant{
			ID:                id,
			Slug:              content.Slugify(name + "-" + id),
			Name:              name,
			TargetCompany:     in.TargetCompany,
			RoleTitle:         in.RoleTitle,
			Visibility:        vis,
			IsPublicDefault:   in.IsPublicDefault,
			BasePortfolioHash: baseHash,
			CreatedAt:         nowISO,
			UpdatedAt:         nowISO,
		}
		saved, dto, pErr := persistCompiledResume(r.Context(), cfg.Repo, mediaStore, variant, doc, compiled, nowISO)
		if pErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": pErr.Error()})
			return
		}
		b, _ := json.Marshal(dto)
		broker.Publish("resume.generated", string(b))
		if saved.IsPublicDefault || saved.Visibility == "public" {
			schedulePublish("resume.updated")
		}
		writeJSON(w, http.StatusCreated, map[string]any{"version": dto})
	}))

	mux.HandleFunc("POST /api/resumes/compile", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Document model.ResumeDocument `json:"document"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request JSON"})
			return
		}
		doc := model.NormalizeDocument(in.Document)
		compiled, err := resume.CompileDocumentWithOptions(r.Context(), doc, resume.CompileOptions{IncludeSVG: true}, cfg.TypstRunner)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		svgPages := make([]string, 0, len(compiled.SVGPages))
		for _, p := range compiled.SVGPages {
			svgPages = append(svgPages, string(p))
		}
		meta := model.ResumeRenderMeta{
			PageCount:       compiled.PageCount,
			FitsOnePage:     compiled.FitsOnePage,
			FillPercent:     compiled.FillPercent,
			OverflowPt:      compiled.OverflowPt,
			ResolvedDensity: compiled.Density.Name,
			SectionHeights:  compiled.SectionHeights,
			DocumentHash:    compiled.DocumentHash,
			RenderedAt:      time.Now().UTC().Format(time.RFC3339),
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"render":   meta,
			"svgPages": svgPages,
		})
	}))

	mux.HandleFunc("POST /api/resumes/tailor", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name            string                 `json:"name"`
			JDText          string                 `json:"jdText"`
			JobDescription  string                 `json:"job_description"`
			Company         string                 `json:"company"`
			RoleTitle       string                 `json:"roleTitle"`
			Prompt          string                 `json:"prompt"`
			Visibility      string                 `json:"visibility"`
			IsPublicDefault bool                   `json:"isPublicDefault"`
			DensityHint     string                 `json:"densityHint"`
			HiddenIDs       []string               `json:"hiddenIds"`
			Overrides       *model.ResumeOverrides `json:"overrides"`
			Document        *model.ResumeDocument  `json:"document"`
			UseAgent        *bool                  `json:"useAgent"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request JSON"})
			return
		}
		jd := strings.TrimSpace(in.JDText)
		if jd == "" {
			jd = strings.TrimSpace(in.JobDescription)
		}
		if jd == "" && strings.TrimSpace(in.Prompt) == "" && strings.TrimSpace(in.RoleTitle) == "" && strings.TrimSpace(in.Company) == "" && in.Document == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Provide a job description, prompt, company, roleTitle, or document"})
			return
		}
		mp, baseHash, err := cfg.Repo.GetPortfolio(r.Context())
		if err != nil || mp == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Initialize master portfolio before tailoring resumes"})
			return
		}
		nowISO := time.Now().UTC().Format(time.RFC3339)
		id := "rv-" + randHex(6)
		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = strings.TrimSpace(in.Company + " " + in.RoleTitle)
		}
		if name == "" {
			name = "Tailored " + id
		}
		vis := normalizeResumeVisibility(in.Visibility, in.IsPublicDefault)
		variant := model.ResumeVariant{
			ID:                id,
			Slug:              content.Slugify(strings.TrimSpace(in.Company + "-" + in.RoleTitle + "-" + id)),
			Name:              name,
			TargetCompany:     in.Company,
			RoleTitle:         in.RoleTitle,
			JobDescription:    jd,
			Prompt:            in.Prompt,
			Visibility:        vis,
			IsPublicDefault:   in.IsPublicDefault,
			Document:          in.Document,
			Overrides:         in.Overrides,
			HiddenIDs:         in.HiddenIDs,
			DensityHint:       in.DensityHint,
			BasePortfolioHash: baseHash,
			CreatedAt:         nowISO,
			UpdatedAt:         nowISO,
		}
		useAgent := cfg.ResumeAgent != nil && (in.UseAgent == nil || *in.UseAgent)
		var agent resume.TailorAgent
		packCtx := r.Context()
		if useAgent {
			agent = cfg.ResumeAgent
			var cancel context.CancelFunc
			packCtx, cancel = context.WithTimeout(r.Context(), 120*time.Second)
			defer cancel()
		}
		outcome, err := resume.TailorAndCompile(packCtx, *mp, variant, agent, cfg.TypstRunner)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		doc := resume.DocumentFromVariant(mp, outcome.Variant)
		saved, dto, pErr := persistCompiledResume(r.Context(), cfg.Repo, mediaStore, outcome.Variant, doc, outcome.Compiled, nowISO)
		if pErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": pErr.Error()})
			return
		}
		b, _ := json.Marshal(dto)
		broker.Publish("resume.generated", string(b))
		if saved.IsPublicDefault || saved.Visibility == "public" {
			schedulePublish("resume.default_updated")
		}
		resp := map[string]any{
			"version":   dto,
			"usedAgent": outcome.UsedAgent,
		}
		if outcome.AgentWarning != "" {
			resp["agentWarning"] = outcome.AgentWarning
		}
		writeJSON(w, http.StatusCreated, resp)
	}))

	mux.HandleFunc("PUT /api/resumes/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := cfg.Repo.GetResumeVariant(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resume version not found"})
			return
		}
		wasPublic := existing.IsPublicDefault || existing.Visibility == "public"
		var in struct {
			Name              *string                `json:"name"`
			TargetCompany     *string                `json:"targetCompany"`
			RoleTitle         *string                `json:"roleTitle"`
			JDText            *string                `json:"jdText"`
			Prompt            *string                `json:"prompt"`
			TailoringNotes    *string                `json:"tailoringNotes"`
			Visibility        *string                `json:"visibility"`
			IsPublicDefault   *bool                  `json:"isPublicDefault"`
			DensityHint       *string                `json:"densityHint"`
			HiddenIDs         []string               `json:"hiddenIds"`
			Overrides         *model.ResumeOverrides `json:"overrides"`
			Document          *model.ResumeDocument  `json:"document"`
			SyncFromPortfolio bool                   `json:"syncFromPortfolio"`
			IncludePhone      *bool                  `json:"includePhone"`
			UseAgent          bool                   `json:"useAgent"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
			existing.Name = strings.TrimSpace(*in.Name)
		}
		if in.TargetCompany != nil {
			existing.TargetCompany = *in.TargetCompany
		}
		if in.RoleTitle != nil {
			existing.RoleTitle = *in.RoleTitle
		}
		if in.JDText != nil {
			existing.JobDescription = *in.JDText
		}
		if in.Prompt != nil {
			existing.Prompt = *in.Prompt
		}
		if in.TailoringNotes != nil {
			existing.TailoringNotes = *in.TailoringNotes
		}
		if in.IsPublicDefault != nil {
			existing.IsPublicDefault = *in.IsPublicDefault
		}
		if in.Visibility != nil {
			existing.Visibility = normalizeResumeVisibility(*in.Visibility, existing.IsPublicDefault)
		} else if existing.IsPublicDefault {
			existing.Visibility = "public"
		}
		if in.DensityHint != nil {
			existing.DensityHint = *in.DensityHint
		}
		if in.HiddenIDs != nil {
			existing.HiddenIDs = in.HiddenIDs
		}
		if in.Overrides != nil {
			existing.Overrides = in.Overrides
		}
		if in.Document != nil {
			norm := model.NormalizeDocument(*in.Document)
			existing.Document = &norm
		}
		nowISO := time.Now().UTC().Format(time.RFC3339)
		existing.UpdatedAt = nowISO

		mp, baseHash, _ := cfg.Repo.GetPortfolio(r.Context())
		if baseHash != "" {
			existing.BasePortfolioHash = baseHash
		}
		doc := resume.DocumentFromVariant(mp, *existing)
		isPublic := existing.Visibility == "public" || existing.IsPublicDefault
		if in.SyncFromPortfolio && mp != nil {
			includePhone := !isPublic
			if in.IncludePhone != nil {
				includePhone = *in.IncludePhone && !isPublic
			}
			doc = resume.SyncDocumentFromPortfolio(doc, *mp, includePhone, !isPublic)
			existing.Document = &doc
		}
		if isPublic {
			doc = model.SanitizeDocumentForPublic(doc)
			existing.Document = &doc
		}

		usedAgent := false
		agentWarning := ""
		var compiled resume.CompileResult
		if in.UseAgent && cfg.ResumeAgent != nil && mp != nil {
			packCtx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
			defer cancel()
			outcome, cErr := resume.TailorAndCompile(packCtx, *mp, *existing, cfg.ResumeAgent, cfg.TypstRunner)
			if cErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": cErr.Error()})
				return
			}
			*existing = outcome.Variant
			doc = resume.DocumentFromVariant(mp, *existing)
			compiled = outcome.Compiled
			usedAgent = outcome.UsedAgent
			agentWarning = outcome.AgentWarning
		} else {
			var cErr error
			compiled, cErr = resume.CompileDocument(r.Context(), doc, cfg.TypstRunner)
			if cErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": cErr.Error()})
				return
			}
		}

		saved, dto, pErr := persistCompiledResume(r.Context(), cfg.Repo, mediaStore, *existing, doc, compiled, nowISO)
		if pErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": pErr.Error()})
			return
		}
		b, _ := json.Marshal(dto)
		broker.Publish("resume.generated", string(b))
		if wasPublic || saved.IsPublicDefault || saved.Visibility == "public" {
			schedulePublish("resume.default_updated")
		}
		resp := map[string]any{
			"version":   dto,
			"usedAgent": usedAgent,
		}
		if agentWarning != "" {
			resp["agentWarning"] = agentWarning
		}
		writeJSON(w, http.StatusOK, resp)
	}))

	mux.HandleFunc("DELETE /api/resumes/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := cfg.Repo.GetResumeVariant(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resume version not found"})
			return
		}
		if err := cfg.Repo.DeleteResumeVariant(r.Context(), existing.ID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing.IsPublicDefault || existing.Visibility == "public" {
			schedulePublish("resume.deleted")
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": existing.ID})
	}))

	mux.HandleFunc("GET /api/resumes/{id}/svg", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		rv, err := cfg.Repo.GetResumeVariant(r.Context(), r.PathValue("id"))
		if err != nil || rv == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resume version not found"})
			return
		}
		mp, _, _ := cfg.Repo.GetPortfolio(r.Context())
		doc := resume.DocumentFromVariant(mp, *rv)
		if rv.Visibility == "public" || rv.IsPublicDefault {
			doc = model.SanitizeDocumentForPublic(doc)
		}
		compiled, cErr := resume.CompileDocumentWithOptions(r.Context(), doc, resume.CompileOptions{IncludeSVG: true}, cfg.TypstRunner)
		if cErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": cErr.Error()})
			return
		}
		pages := make([]string, 0, len(compiled.SVGPages))
		for _, p := range compiled.SVGPages {
			pages = append(pages, string(p))
		}
		renderMeta := model.ResumeRenderMeta{
			PDFAssetKey:     rv.PDFAssetKey,
			PageCount:       compiled.PageCount,
			FitsOnePage:     compiled.FitsOnePage,
			FillPercent:     compiled.FillPercent,
			OverflowPt:      compiled.OverflowPt,
			ResolvedDensity: compiled.Density.Name,
			SectionHeights:  compiled.SectionHeights,
			DocumentHash:    compiled.DocumentHash,
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"pages":  pages,
			"render": renderMeta,
		})
	}))

	mux.HandleFunc("GET /api/resumes/{id}/html", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		rv, err := cfg.Repo.GetResumeVariant(r.Context(), r.PathValue("id"))
		if err != nil || rv == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resume version not found"})
			return
		}
		mp, _, _ := cfg.Repo.GetPortfolio(r.Context())
		doc := resume.DocumentFromVariant(mp, *rv)
		if rv.Visibility == "public" || rv.IsPublicDefault {
			doc = model.SanitizeDocumentForPublic(doc)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, resume.RenderDocumentHTML(doc))
	}))

	mux.HandleFunc("GET /api/resumes/{id}/pdf", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		rv, err := cfg.Repo.GetResumeVariant(r.Context(), r.PathValue("id"))
		if err != nil || rv == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resume PDF not available"})
			return
		}
		var pdfBytes []byte
		if rv.PDFAssetKey != "" {
			if art, _ := cfg.Repo.GetArtifactByKey(r.Context(), rv.PDFAssetKey); art != nil && (art.StorageKey != "" || art.FilePath != "") {
				pdfBytes, _, _ = mediaStore.Get(r.Context(), art.StorageKey, art.FilePath)
			}
		}
		if len(pdfBytes) == 0 {
			mp, _, _ := cfg.Repo.GetPortfolio(r.Context())
			doc := resume.DocumentFromVariant(mp, *rv)
			if doc.Header.Name == "" && len(doc.Sections) == 0 {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "Resume PDF not available"})
				return
			}
			compiled, cErr := resume.CompileDocument(r.Context(), doc, cfg.TypstRunner)
			if cErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": cErr.Error()})
				return
			}
			pdfBytes = compiled.PDFBytes
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{
			"filename": sanitizeContentDispositionSlug(rv.Slug) + ".pdf",
		}))
		_, _ = w.Write(pdfBytes)
	}))

	mux.HandleFunc("GET /api/posts", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		posts, err := cfg.Repo.ListPosts(r.Context(), false)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		out := make([]model.StudioPostDocument, 0, len(posts))
		for _, p := range posts {
			out = append(out, p.ToStudioPost())
		}
		writeJSON(w, http.StatusOK, map[string]any{"posts": out})
	}))

	mux.HandleFunc("POST /api/posts", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Title         string   `json:"title"`
			Slug          string   `json:"slug"`
			Kind          string   `json:"kind"`
			Status        string   `json:"status"`
			Publish       bool     `json:"publish"`
			Summary       string   `json:"summary"`
			Tags          []string `json:"tags"`
			BodyMDX       string   `json:"bodyMdx"`
			GiscusEnabled *bool    `json:"giscusEnabled"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&in); err != nil || strings.TrimSpace(in.Title) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title is required"})
			return
		}
		nowISO := time.Now().UTC().Format(time.RFC3339)
		id := "post-" + randHex(6)
		slug := content.Slugify(in.Slug)
		if in.Slug == "" {
			slug = content.Slugify(in.Title)
		}
		status := in.Status
		if status == "" {
			if in.Publish {
				status = "published"
			} else {
				status = "draft"
			}
		}
		giscus := true
		if in.GiscusEnabled != nil {
			giscus = *in.GiscusEnabled
		}
		post := model.Post{
			ID:                    id,
			Slug:                  slug,
			Title:                 strings.TrimSpace(in.Title),
			Kind:                  nonEmpty(in.Kind, "article"),
			Source:                "studio",
			Status:                status,
			Published:             in.Publish,
			Summary:               in.Summary,
			Tags:                  in.Tags,
			Body:                  in.BodyMDX,
			UpdatedAt:             nowISO,
			GiscusEnabled:         giscus,
			ContentHash:           store.SHA256Hex(strings.TrimSpace(in.Title) + "\n" + in.Summary + "\n" + in.BodyMDX),
			HasUnpublishedChanges: true,
		}
		if in.Publish {
			post.PublishedAt = nowISO
		}
		saved, err := cfg.Repo.UpsertPost(r.Context(), post)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if saved.Published {
			keys := content.ExtractAssetKeys(append([]string{saved.Body, saved.CoverAssetKey}, saved.MediaAssetKeys...)...)
			if promoted, pErr := content.PromoteReferencedArtifacts(r.Context(), cfg.Repo, mediaStore, keys); pErr != nil {
				log.Printf("promote post %s artifacts warning: %v", saved.ID, pErr)
			} else if promoted > 0 {
				broker.Publish("artifact.updated", "{}")
			}
		}
		dto := saved.ToStudioPost()
		b, _ := json.Marshal(dto)
		broker.Publish("post.updated", string(b))
		if saved.Published {
			emitPublishedPostEvent(r.Context(), fleetEmitter, saved)
			schedulePublish("post.published")
		}
		writeJSON(w, http.StatusCreated, map[string]any{"post": dto})
	}))

	mux.HandleFunc("PATCH /api/posts/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := cfg.Repo.GetPost(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Post not found"})
			return
		}
		var patch struct {
			Title         *string  `json:"title"`
			Slug          *string  `json:"slug"`
			Kind          *string  `json:"kind"`
			Status        *string  `json:"status"`
			Publish       *bool    `json:"publish"`
			Summary       *string  `json:"summary"`
			Tags          []string `json:"tags"`
			GiscusEnabled *bool    `json:"giscusEnabled"`
			BodyMDX       *string  `json:"bodyMdx"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		wasPublished := existing.Published
		linkedFile := strings.TrimSpace(existing.SourceFilePath)
		nowISO := time.Now().UTC().Format(time.RFC3339)
		if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
			existing.Title = strings.TrimSpace(*patch.Title)
		}
		if patch.Slug != nil && strings.TrimSpace(*patch.Slug) != "" {
			existing.Slug = content.Slugify(*patch.Slug)
		}
		if patch.Kind != nil {
			existing.Kind = *patch.Kind
		}
		if patch.Publish != nil {
			existing.Published = *patch.Publish
		}
		if patch.Status != nil {
			existing.Status = *patch.Status
		} else if existing.Published {
			existing.Status = "published"
		} else if patch.Publish != nil && !*patch.Publish {
			existing.Status = "draft"
		}
		if patch.Summary != nil {
			existing.Summary = *patch.Summary
		}
		if patch.Tags != nil {
			existing.Tags = patch.Tags
		}
		if patch.GiscusEnabled != nil {
			existing.GiscusEnabled = *patch.GiscusEnabled
		}
		if patch.BodyMDX != nil {
			existing.Body = *patch.BodyMDX
		}
		if existing.Published && existing.PublishedAt == "" {
			existing.PublishedAt = nowISO
		}
		existing.UpdatedAt = nowISO
		existing.HasUnpublishedChanges = true

		curVaultRoot, curDraftsDir, curArchiveDir, _, curDocsDir := effectiveObsidianDirs()
		attOpts := content.AttachmentSyncOptions{
			VaultRoot:     curVaultRoot,
			PostsDir:      curDraftsDir,
			DocsDir:       curDocsDir,
			HEICConverter: heicConverter,
		}
		attRes, attErr := content.SyncPostAttachments(r.Context(), existing, linkedFile, attOpts, cfg.Repo, mediaStore)
		if attErr != nil {
			log.Printf("sync post attachments %s warning: %v", existing.ID, attErr)
		}

		graduating := !wasPublished && existing.Published && linkedFile != ""
		if graduating {
			existing.SourceFilePath = ""
			existing.ContentHash = store.SHA256Hex(existing.Title + "\n" + existing.Summary + "\n" + existing.Body)
		} else if !existing.Published && linkedFile != "" {
			syncMu.Lock()
			var extra map[string]any
			var prevBody string
			if rawPrev, rErr := os.ReadFile(linkedFile); rErr == nil {
				if prevPost, parsedExtra, pErr := content.ParsePostMarkdown(string(rawPrev), linkedFile, nowISO); pErr == nil {
					extra = parsedExtra
					prevBody = prevPost.Body
				}
			}
			diskPost := *existing
			diskPost.Body = content.RestoreObsidianEmbedsForDisk(existing.Body, prevBody, linkedFile, attOpts)
			existing.ContentHash = store.SHA256Hex(diskPost.Title + "\n" + diskPost.Summary + "\n" + diskPost.Body)
			_, _ = content.WritePostAtomically(linkedFile, diskPost, extra)
			syncMu.Unlock()
		} else {
			existing.ContentHash = store.SHA256Hex(existing.Title + "\n" + existing.Summary + "\n" + existing.Body)
		}

		saved, err := cfg.Repo.UpsertPost(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if graduating {
			syncMu.Lock()
			mErr := content.MoveOrDeleteDraftFile(linkedFile, curArchiveDir)
			syncMu.Unlock()
			if mErr != nil {
				log.Printf("graduate obsidian draft %s warning: %v", linkedFile, mErr)
			}
		}
		if attRes.Uploaded > 0 || attRes.Promoted > 0 {
			broker.Publish("artifact.updated", "{}")
		}
		dto := saved.ToStudioPost()
		b, _ := json.Marshal(dto)
		broker.Publish("post.updated", string(b))
		if saved.Published {
			emitPublishedPostEvent(r.Context(), fleetEmitter, saved)
		}
		if wasPublished || saved.Published {
			schedulePublish("post.updated")
		}
		writeJSON(w, http.StatusOK, map[string]any{"post": dto})
	}))

	mux.HandleFunc("DELETE /api/posts/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		existing, err := cfg.Repo.GetPost(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Post not found"})
			return
		}
		if err := cfg.Repo.DeletePost(r.Context(), existing.ID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if !existing.Published && strings.TrimSpace(existing.SourceFilePath) != "" {
			syncMu.Lock()
			mErr := content.MoveOrDeleteDraftFile(existing.SourceFilePath, "")
			syncMu.Unlock()
			if mErr != nil {
				log.Printf("remove deleted obsidian draft %s warning: %v", existing.SourceFilePath, mErr)
			}
		}
		broker.Publish("post.deleted", existing.ID)
		if existing.Published {
			schedulePublish("post.deleted")
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": existing.ID})
	}))

	mux.HandleFunc("POST /api/posts/sync-social-media", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		enricher := cfg.SocialMediaEnricher
		if enricher == nil {
			enricher = &ingest.SocialMediaEnricher{
				Repo:           cfg.Repo,
				MediaStore:     mediaStore,
				HTTPClient:     cfg.HTTPClient,
				BlueskyBaseURL: cfg.BlueskyBaseURL,
			}
		}
		tsReport, tsErr := ingest.RepairSocialTimestamps(r.Context(), cfg.Repo)
		if tsErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": tsErr.Error()})
			return
		}
		report, err := enricher.BackfillSocialPostMedia(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		metaReport, mErr := enricher.BackfillSocialMetadata(r.Context(), 0)
		if mErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": mErr.Error()})
			return
		}
		if tsReport.EventsRepaired > 0 {
			broker.Publish("event.projected", "{}")
			scheduleLiveEventsSync()
		}
		if tsReport.PostsRepaired > 0 || report.Enriched > 0 || metaReport.Updated > 0 {
			broker.Publish("post.updated", "{}")
			schedulePublish("social.media_backfilled")
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"checked":        report.Checked,
			"enriched":       report.Enriched,
			"noMedia":        report.NoMedia,
			"failed":         report.Failed,
			"postsRepaired":  tsReport.PostsRepaired,
			"eventsRepaired": tsReport.EventsRepaired,
			"metaUpdated":    metaReport.Updated,
		})
	}))

	mux.HandleFunc("POST /api/obsidian/sync", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RetryMissingPosters bool `json:"retryMissingPosters"`
		}
		if r.Body != nil {
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
				return
			}
		}
		qRetry := strings.TrimSpace(r.URL.Query().Get("retryMissingPosters"))
		retryMissing := req.RetryMissingPosters || strings.EqualFold(qRetry, "true") || qRetry == "1"

		syncMu.Lock()
		defer syncMu.Unlock()

		curVaultRoot, curDraftsDir, _, curMediaDir, curDocsDir := effectiveObsidianDirs()
		draftsRes, err := content.SyncObsidianDraftsFolder(r.Context(), curDraftsDir, cfg.Repo)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		mediaRes, err := content.SyncObsidianMediaFolderWithOptions(
			r.Context(),
			curMediaDir,
			cfg.Repo,
			mediaStore,
			posterFetcher,
			content.MediaSyncOptions{RetryNotFound: retryMissing},
		)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		docsRes, _, err := content.SyncObsidianDocsFolderWithResult(r.Context(), curDocsDir, cfg.Repo, "")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		attRes, err := content.SyncObsidianAttachmentsWithOptions(r.Context(), content.AttachmentSyncOptions{
			VaultRoot:     curVaultRoot,
			PostsDir:      curDraftsDir,
			DocsDir:       curDocsDir,
			HEICConverter: heicConverter,
		}, cfg.Repo, mediaStore)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		attCount := attRes.Uploaded + attRes.Promoted
		out := map[string]any{
			"drafts":            draftsRes,
			"media":             mediaRes,
			"docs":              docsRes,
			"docsSynced":        docsRes.Total,
			"attachmentsSynced": attCount,
			"attachments":       attRes,
		}
		b, _ := json.Marshal(out)
		broker.Publish("obsidian.synced", string(b))
		if draftsRes.Synced > 0 || draftsRes.Deleted > 0 || attRes.RewrittenPosts > 0 {
			broker.Publish("post.updated", "{}")
		}
		if mediaRes.Synced > 0 || mediaRes.Deleted > 0 || mediaRes.PostersLoaded > 0 {
			broker.Publish("media.updated", "{}")
		}
		if docsRes.Synced > 0 || docsRes.Deleted > 0 || attRes.RewrittenDocs > 0 {
			broker.Publish("doc.updated", "{}")
		}
		if attRes.Uploaded > 0 || attRes.Promoted > 0 {
			broker.Publish("artifact.updated", "{}")
		}
		if mediaRes.Synced > 0 || mediaRes.Deleted > 0 || mediaRes.PostersLoaded > 0 ||
			docsRes.Synced > 0 || docsRes.Deleted > 0 || attRes.PublicChanged {
			schedulePublish("obsidian.synced")
		}
		writeJSON(w, http.StatusOK, out)
	}))

	mux.HandleFunc("GET /api/media", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		items, err := cfg.Repo.ListMediaReviews(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if items == nil {
			items = []model.MediaReview{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"media": items})
	}))

	mux.HandleFunc("PATCH /api/media/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := cfg.Repo.GetMediaReview(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Media item not found"})
			return
		}
		var patch struct {
			Title     *string  `json:"title"`
			Body      *string  `json:"body"`
			Rating    *string  `json:"rating"`
			Consumed  *bool    `json:"consumed"`
			Started   *bool    `json:"started"`
			Ended     *bool    `json:"ended"`
			Priority  *int     `json:"priority"`
			PosterURL *string  `json:"posterUrl"`
			Genres    []string `json:"genres"`
			Tags      []string `json:"tags"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
			existing.Title = strings.TrimSpace(*patch.Title)
		}
		if patch.Body != nil {
			existing.Body = *patch.Body
		}
		if patch.Rating != nil {
			rStr, rVal := parseMediaRatingInput(*patch.Rating)
			existing.Rating = rStr
			existing.RatingValue = rVal
		}
		if patch.Consumed != nil {
			existing.Consumed = *patch.Consumed
		}
		if patch.Started != nil {
			existing.Started = *patch.Started
		}
		if patch.Ended != nil {
			existing.Ended = *patch.Ended
		}
		if patch.Priority != nil {
			p := *patch.Priority
			existing.Priority = &p
		}
		if patch.Genres != nil {
			existing.Genres = patch.Genres
		}
		if patch.Tags != nil {
			existing.Tags = patch.Tags
		}
		if patch.PosterURL != nil {
			trimmedURL := strings.TrimSpace(*patch.PosterURL)
			if trimmedURL != existing.PosterURL {
				existing.PosterURL = trimmedURL
				if trimmedURL != "" {
					existing.PosterAssetKey = ""
					existing.PosterStatus = "manual"
				}
			}
		}
		switch {
		case existing.Consumed:
			existing.Status = "consumed"
		case existing.Started:
			existing.Status = "started"
		default:
			existing.Status = "queued"
		}
		existing.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		saved, err := cfg.Repo.UpsertMediaReview(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(saved)
		broker.Publish("media.updated", string(b))
		schedulePublish("media.updated")
		writeJSON(w, http.StatusOK, map[string]any{"media": saved})
	}))

	mux.HandleFunc("POST /api/media/{id}/refresh-poster", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := cfg.Repo.GetMediaReview(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Media item not found"})
			return
		}
		poster, fErr := posterFetcher.FetchPoster(r.Context(), existing.ID, existing.Title, existing.MediaType)
		if fErr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": fErr.Error()})
			return
		}
		existing.PosterAssetKey = poster.PosterAssetKey
		existing.PosterURL = poster.PosterURL
		existing.PosterStatus = poster.PosterStatus
		existing.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		saved, err := cfg.Repo.UpsertMediaReview(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(saved)
		broker.Publish("media.updated", string(b))
		schedulePublish("media.poster_refreshed")
		writeJSON(w, http.StatusOK, map[string]any{"media": saved})
	}))

	mux.HandleFunc("GET /api/media/poster-search", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if q == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "q is required"})
			return
		}
		mediaType := strings.TrimSpace(r.URL.Query().Get("mediaType"))
		limit := 12
		if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
			if parsed, err := strconv.Atoi(rawLimit); err == nil {
				limit = parsed
			}
		}
		if limit < 1 {
			limit = 1
		}
		if limit > 24 {
			limit = 24
		}

		options, err := posterSearcher.SearchPosters(r.Context(), q, mediaType, limit)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		if options == nil {
			options = []content.PosterOption{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"query":     q,
			"mediaType": mediaType,
			"options":   options,
		})
	}))

	mux.HandleFunc("POST /api/media/{id}/poster", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := cfg.Repo.GetMediaReview(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Media item not found"})
			return
		}

		var poster content.PosterResult
		contentType := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
		if strings.HasPrefix(contentType, "multipart/form-data") {
			if err := r.ParseMultipartForm(12 << 20); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected multipart form"})
				return
			}
			file, hdr, fErr := r.FormFile("file")
			if fErr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file is required"})
				return
			}
			defer func() { _ = file.Close() }()

			const maxUploadBytes = 10 << 20
			data, rErr := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
			if rErr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": rErr.Error()})
				return
			}
			if len(data) > maxUploadBytes {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "poster image exceeds 10 MB limit"})
				return
			}
			poster, err = content.StorePosterUpload(r.Context(), cfg.Repo, mediaStore, existing.ID, existing.Title, data, hdr.Filename)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
		} else {
			var in struct {
				ImageURL string `json:"imageUrl"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
				return
			}
			rawURL := strings.TrimSpace(in.ImageURL)
			parsedURL, pErr := url.Parse(rawURL)
			if pErr != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || strings.TrimSpace(parsedURL.Host) == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid http or https imageUrl is required"})
				return
			}
			poster, err = posterSearcher.ApplyPosterURL(r.Context(), existing.ID, existing.Title, rawURL)
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
				return
			}
		}

		existing.PosterAssetKey = poster.PosterAssetKey
		existing.PosterURL = poster.PosterURL
		existing.PosterStatus = "manual"
		existing.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		saved, err := cfg.Repo.UpsertMediaReview(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(saved)
		broker.Publish("media.updated", string(b))
		if saved.PosterAssetKey != "" {
			artID := strings.TrimPrefix(saved.PosterAssetKey, "asset://")
			artJSON, _ := json.Marshal(map[string]string{"id": artID})
			broker.Publish("artifact.updated", string(artJSON))
		}
		schedulePublish("media.poster_updated")
		writeJSON(w, http.StatusOK, map[string]any{"media": saved})
	}))

	mux.HandleFunc("GET /api/docs", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		docs, err := cfg.Repo.ListDocs(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		graph := content.BuildDocGraph(docs, time.Now().UTC().Format(time.RFC3339))
		writeJSON(w, http.StatusOK, map[string]any{"docs": docs, "graph": graph})
	}))

	refDeps := ingest.ReferenceServiceDeps{
		Repo:       cfg.Repo,
		Enricher:   cfg.ReferenceEnricher,
		HTTPClient: cfg.HTTPClient,
	}

	mux.HandleFunc("OPTIONS /api/references", func(w http.ResponseWriter, r *http.Request) {
		applyMeshCORS(w, r.Header.Get("Origin"), cfg.Auth.DevBypassAuth)
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /api/references", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		refs, err := cfg.Repo.ListReferences(r.Context(), "")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		out := make([]model.StudioReference, 0, len(refs))
		for _, ref := range refs {
			out = append(out, ref.ToStudioReference())
		}
		writeJSON(w, http.StatusOK, map[string]any{"references": out})
	}))

	mux.HandleFunc("POST /api/references", func(w http.ResponseWriter, r *http.Request) {
		applyMeshCORS(w, r.Header.Get("Origin"), cfg.Auth.DevBypassAuth)
		requireAuth(func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				URL        string   `json:"url"`
				Title      string   `json:"title"`
				Note       string   `json:"note"`
				Tags       []string `json:"tags"`
				Category   string   `json:"category"`
				Visibility string   `json:"visibility"`
				Source     string   `json:"source"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
				return
			}
			saved, created, err := ingest.SaveAndEnrichReference(r.Context(), refDeps, ingest.SaveReferenceInput{
				URL:        in.URL,
				Title:      in.Title,
				Note:       in.Note,
				Tags:       in.Tags,
				Category:   in.Category,
				Visibility: in.Visibility,
				Source:     cmp.Or(strings.TrimSpace(in.Source), "studio"),
			})
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			dto := saved.ToStudioReference()
			b, _ := json.Marshal(dto)
			broker.Publish("reference.saved", string(b))
			emitReferenceEvent(r.Context(), fleetEmitter, saved, "bigboi.reference.saved")
			if saved.Visibility == "public" {
				emitReferenceEvent(r.Context(), fleetEmitter, saved, "bigboi.reference.published")
				schedulePublish("reference.published")
			}
			status := http.StatusOK
			if created {
				status = http.StatusCreated
			}
			writeJSON(w, status, map[string]any{"reference": dto, "created": created})
		})(w, r)
	})

	mux.HandleFunc("PATCH /api/references/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := cfg.Repo.GetReference(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Reference not found"})
			return
		}
		var patch struct {
			Title      *string  `json:"title"`
			Note       *string  `json:"note"`
			Tags       []string `json:"tags"`
			ReadState  *string  `json:"readState"`
			Visibility *string  `json:"visibility"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		prevVis := existing.Visibility
		if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
			existing.Title = strings.TrimSpace(*patch.Title)
		}
		if patch.Note != nil {
			existing.Notes = *patch.Note
		}
		if patch.Tags != nil {
			existing.Tags = patch.Tags
		}
		if patch.ReadState != nil {
			existing.ReadState = *patch.ReadState
		}
		if patch.Visibility != nil {
			existing.Visibility = *patch.Visibility
		}
		existing.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		saved, err := cfg.Repo.UpsertReference(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		dto := saved.ToStudioReference()
		b, _ := json.Marshal(dto)
		broker.Publish("reference.saved", string(b))
		if prevVis != "public" && saved.Visibility == "public" {
			emitReferenceEvent(r.Context(), fleetEmitter, saved, "bigboi.reference.published")
		}
		if prevVis == "public" || saved.Visibility == "public" {
			schedulePublish("reference.updated")
		}
		writeJSON(w, http.StatusOK, map[string]any{"reference": dto})
	}))

	mux.HandleFunc("DELETE /api/references/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		existing, err := cfg.Repo.GetReference(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Reference not found"})
			return
		}
		if err := cfg.Repo.DeleteReference(r.Context(), id); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(map[string]string{"id": id})
		broker.Publish("reference.deleted", string(b))
		if existing.Visibility == "public" {
			schedulePublish("reference.deleted")
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
	}))

	mux.HandleFunc("POST /api/references/{id}/enrich", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		existing, err := cfg.Repo.GetReference(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Reference not found"})
			return
		}
		saved, updated, err := ingest.EnrichExistingReference(r.Context(), refDeps, *existing, nil)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		dto := saved.ToStudioReference()
		if updated {
			b, _ := json.Marshal(dto)
			broker.Publish("reference.saved", string(b))
			if saved.Visibility == "public" {
				schedulePublish("reference.updated")
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"reference": dto, "updated": updated})
	}))

	mux.HandleFunc("POST /api/references/enrich-untagged", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		res, err := ingest.EnrichUntaggedReferences(r.Context(), refDeps, 50)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if res.Updated > 0 {
			broker.Publish("reference.enriched", fmt.Sprintf(`{"updated":%d}`, res.Updated))
			if res.PublicChanged {
				schedulePublish("reference.enriched")
			}
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("GET /api/events/public-preview", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		evts, err := cfg.Repo.ListEvents(r.Context(), true)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		out := make([]model.PublicEvent, 0, len(evts))
		for _, e := range evts {
			if pe := model.ToPublicEvent(e); pe != nil {
				out = append(out, *pe)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"events": out})
	}))

	mux.HandleFunc("GET /api/events", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		evts, err := cfg.Repo.ListEvents(r.Context(), false)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		publicFilter := strings.TrimSpace(r.URL.Query().Get("public"))
		filtered := make([]model.Event, 0, len(evts))
		for _, e := range evts {
			switch publicFilter {
			case "true":
				if !e.Public {
					continue
				}
			case "false":
				if e.Public {
					continue
				}
			}
			filtered = append(filtered, e)
		}
		writeJSON(w, http.StatusOK, map[string]any{"events": filtered})
	}))

	mux.HandleFunc("PATCH /api/events/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		existing, err := cfg.Repo.GetEvent(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "event not found"})
			return
		}
		wasPublic := existing.Public
		var patch struct {
			Public     *bool    `json:"public"`
			Title      *string  `json:"title"`
			Summary    *string  `json:"summary"`
			Kind       *string  `json:"kind"`
			Tags       []string `json:"tags"`
			RuleAction *string  `json:"ruleAction"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if patch.Public != nil {
			existing.Public = *patch.Public
			if *patch.Public && patch.RuleAction == nil {
				existing.RuleAction = model.EventRuleActionAutoPublic
			} else if !*patch.Public && patch.RuleAction == nil {
				existing.RuleAction = model.EventRuleActionPrivateReview
			}
		}
		if patch.Title != nil {
			existing.Title = strings.TrimSpace(*patch.Title)
		}
		if patch.Summary != nil {
			existing.Summary = strings.TrimSpace(*patch.Summary)
		}
		if patch.Kind != nil {
			existing.Kind = strings.TrimSpace(*patch.Kind)
		}
		if patch.Tags != nil {
			existing.Tags = patch.Tags
		}
		if patch.RuleAction != nil {
			existing.RuleAction = strings.TrimSpace(*patch.RuleAction)
		}
		saved, err := cfg.Repo.UpsertEvent(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(saved)
		broker.Publish("event.projected", string(b))
		livePublished := false
		if saved.Public {
			livePublished = publishLivePublicEvent(r.Context(), cfg.PublishConfig.AppSync, saved)
			scheduleLiveEventsSync()
		} else if wasPublic {
			publishLivePublicEventRemoved(r.Context(), cfg.PublishConfig.AppSync, saved.ID)
			scheduleLiveEventsSync()
		}
		if wasPublic || saved.Public {
			schedulePublish("event.updated")
		}
		writeJSON(w, http.StatusOK, map[string]any{"event": saved, "livePublished": livePublished})
	}))

	mux.HandleFunc("DELETE /api/events/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		existing, _ := cfg.Repo.GetEvent(r.Context(), id)
		if err := cfg.Repo.DeleteEvent(r.Context(), id); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		broker.Publish("event.deleted", id)
		if existing != nil && existing.Public {
			publishLivePublicEventRemoved(r.Context(), cfg.PublishConfig.AppSync, id)
			scheduleLiveEventsSync()
			schedulePublish("event.deleted")
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
	}))

	mux.HandleFunc("POST /api/events/{id}/promote-thought", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := cfg.Repo.GetEvent(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "event not found"})
			return
		}
		post, updatedEvt, err := promoteEventToThought(r.Context(), cfg.Repo, broker, cfg.SocialMediaEnricher, *existing)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		schedulePublish("event.promoted_thought")
		writeJSON(w, http.StatusOK, map[string]any{
			"post":  post.ToStudioPost(),
			"event": updatedEvt,
		})
	}))

	mux.HandleFunc("GET /api/event-rules", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		rules, err := cfg.Repo.ListEventRules(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
	}))

	mux.HandleFunc("POST /api/event-rules", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var rule model.EventRule
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&rule); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := validateEventRuleInput(&rule); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if rule.ID == "" {
			rule.ID = "rule-" + randHex(6)
		}
		saved, err := cfg.Repo.UpsertEventRule(r.Context(), rule)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		resp := map[string]any{"rule": saved}
		if r.URL.Query().Get("reapply") == "true" {
			summary, rErr := reapplyEventRules(r.Context(), cfg.Repo, broker, cfg.PublishConfig.AppSync, cfg.SocialMediaEnricher)
			if rErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": rErr.Error()})
				return
			}
			if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 {
				scheduleLiveEventsSync()
			}
			if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 || summary.ThoughtsPromoted > 0 {
				schedulePublish("event_rules.reapplied")
			}
			resp["reapply"] = summary
			resp["events"] = summary.Events
			resp["rules"] = summary.Rules
			resp["publicEvents"] = summary.PublicEvents
		}
		writeJSON(w, http.StatusCreated, resp)
	}))

	mux.HandleFunc("POST /api/event-rules/reapply", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		summary, err := reapplyEventRules(r.Context(), cfg.Repo, broker, cfg.PublishConfig.AppSync, cfg.SocialMediaEnricher)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 {
			scheduleLiveEventsSync()
		}
		if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 || summary.ThoughtsPromoted > 0 {
			schedulePublish("event_rules.reapplied")
		}
		writeJSON(w, http.StatusOK, summary)
	}))

	mux.HandleFunc("PATCH /api/event-rules/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		rules, err := cfg.Repo.ListEventRules(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		var base model.EventRule
		found := false
		for _, existing := range rules {
			if existing.ID == id {
				base = existing
				found = true
				break
			}
		}
		if !found {
			base = model.EventRule{ID: id, Enabled: true}
		}
		var patch struct {
			Name             *string  `json:"name"`
			Enabled          *bool    `json:"enabled"`
			MatchMode        *string  `json:"matchMode"`
			Source           *string  `json:"source"`
			TypePattern      *string  `json:"typePattern"`
			Repo             *string  `json:"repo"`
			TitlePattern     *string  `json:"titlePattern"`
			Action           *string  `json:"action"`
			AllowPrivate     *bool    `json:"allowPrivate"`
			PublicKind       *string  `json:"publicKind"`
			PromoteToThought *bool    `json:"promoteToThought"`
			Priority         *int     `json:"priority"`
			Tags             []string `json:"tags"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if patch.Name != nil {
			base.Name = *patch.Name
		}
		if patch.Enabled != nil {
			base.Enabled = *patch.Enabled
		}
		if patch.MatchMode != nil {
			base.MatchMode = *patch.MatchMode
		}
		if patch.Source != nil {
			base.Source = *patch.Source
		}
		if patch.TypePattern != nil {
			base.TypePattern = *patch.TypePattern
		}
		if patch.Repo != nil {
			base.Repo = *patch.Repo
		}
		if patch.TitlePattern != nil {
			base.TitlePattern = *patch.TitlePattern
		}
		if patch.Action != nil {
			base.Action = *patch.Action
		}
		if patch.AllowPrivate != nil {
			base.AllowPrivate = *patch.AllowPrivate
		}
		if patch.PublicKind != nil {
			base.PublicKind = *patch.PublicKind
		}
		if patch.PromoteToThought != nil {
			base.PromoteToThought = *patch.PromoteToThought
		}
		if patch.Priority != nil {
			base.Priority = *patch.Priority
		}
		if patch.Tags != nil {
			base.Tags = patch.Tags
		}
		if err := validateEventRuleInput(&base); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		saved, err := cfg.Repo.UpsertEventRule(r.Context(), base)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		resp := map[string]any{"rule": saved}
		if r.URL.Query().Get("reapply") == "true" {
			summary, rErr := reapplyEventRules(r.Context(), cfg.Repo, broker, cfg.PublishConfig.AppSync, cfg.SocialMediaEnricher)
			if rErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": rErr.Error()})
				return
			}
			if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 {
				scheduleLiveEventsSync()
			}
			if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 || summary.ThoughtsPromoted > 0 {
				schedulePublish("event_rules.reapplied")
			}
			resp["reapply"] = summary
			resp["events"] = summary.Events
			resp["rules"] = summary.Rules
			resp["publicEvents"] = summary.PublicEvents
		}
		writeJSON(w, http.StatusOK, resp)
	}))

	mux.HandleFunc("DELETE /api/event-rules/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := cfg.Repo.DeleteEventRule(r.Context(), id); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		resp := map[string]any{"deleted": true, "id": id}
		if r.URL.Query().Get("reapply") == "true" {
			summary, rErr := reapplyEventRules(r.Context(), cfg.Repo, broker, cfg.PublishConfig.AppSync, cfg.SocialMediaEnricher)
			if rErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": rErr.Error()})
				return
			}
			if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 {
				scheduleLiveEventsSync()
			}
			if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 || summary.ThoughtsPromoted > 0 {
				schedulePublish("event_rules.reapplied")
			}
			resp["reapply"] = summary
			resp["events"] = summary.Events
			resp["rules"] = summary.Rules
			resp["publicEvents"] = summary.PublicEvents
		}
		writeJSON(w, http.StatusOK, resp)
	}))

	registerFleetEventStreamAndBlueskyRoutes(mux, cfg, emitStore, xUserCache, xTokenStore, requireAuth)
	registerIntegrationRoutes(mux, cfg, fleetEmitter, requireLocalOrAuth, requireJSONPost, requireAuth)
	registerInterestRoutes(mux, cfg, broker, schedulePublish, requireAuth)

	mux.HandleFunc("GET /api/search", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if q == "" {
			writeJSON(w, http.StatusOK, map[string]any{"hits": []any{}})
			return
		}
		hits, err := cfg.Repo.KnowledgeSearch(r.Context(), q, 15)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"hits": hits})
	}))

	mux.HandleFunc("GET /api/assistant/channels", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if cfg.FleetAssistant == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Fleet Assistant is not configured. Set FLEET_API_URL to connect to Fleet."})
			return
		}
		channels, err := cfg.FleetAssistant.ListChannels(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"channels": channels})
	}))

	mux.HandleFunc("GET /api/assistant/messages", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if cfg.FleetAssistant == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Fleet Assistant is not configured. Set FLEET_API_URL to connect to Fleet."})
			return
		}
		ch := strings.TrimSpace(r.URL.Query().Get("channel"))
		topicID := strings.TrimSpace(r.URL.Query().Get("topic_id"))
		limit := 50
		if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
			if parsed, pErr := strconv.Atoi(rawLimit); pErr == nil && parsed > 0 {
				limit = parsed
			}
		}
		res, err := cfg.FleetAssistant.GetMessages(r.Context(), ch, topicID, limit)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("POST /api/assistant/messages", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if cfg.FleetAssistant == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Fleet Assistant is not configured. Set FLEET_API_URL to connect to Fleet."})
			return
		}
		var req fleetassistant.PostMessageRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if strings.TrimSpace(req.Content) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "content is required"})
			return
		}
		if ch := strings.TrimSpace(req.Channel); ch != "" && ch != "general" {
			_ = cfg.FleetAssistant.EnsureChannel(r.Context(), ch, "#"+ch, "Big Boi assistant channel")
		}
		res, err := cfg.FleetAssistant.PostMessage(r.Context(), req)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, res)
	}))

	mux.HandleFunc("POST /api/assistant/channels/{id}/cancel", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if cfg.FleetAssistant == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Fleet Assistant is not configured. Set FLEET_API_URL to connect to Fleet."})
			return
		}
		var req struct {
			TopicID     string `json:"topic_id"`
			ClearQueued bool   `json:"clear_queued"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
		}
		if err := cfg.FleetAssistant.CancelRun(r.Context(), r.PathValue("id"), req.TopicID, req.ClearQueued); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))

	mux.HandleFunc("GET /api/assistant/stream", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if cfg.FleetAssistant == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Fleet Assistant is not configured. Set FLEET_API_URL to connect to Fleet."})
			return
		}
		if err := cfg.FleetAssistant.ProxyStream(r.Context(), w, r); err != nil && w.Header().Get("Content-Type") == "" {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		}
	}))

	mux.HandleFunc("GET /api/publish/status", requireAuth(func(w http.ResponseWriter, _ *http.Request) {
		if cfg.AutoPublisher != nil {
			writeJSON(w, http.StatusOK, cfg.AutoPublisher.Status())
			return
		}
		writeJSON(w, http.StatusOK, publish.AutoPublishStatus{
			Enabled: false,
			State:   "idle",
		})
	}))

	mux.HandleFunc("POST /api/publish", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if cfg.AutoPublisher != nil {
			outcome, err := cfg.AutoPublisher.PublishNow(r.Context(), "studio.manual")
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			if cfg.OnPublish != nil {
				cfg.OnPublish(r.Context())
			}
			writeJSON(w, http.StatusOK, outcome)
			return
		}
		pubCfg := cfg.PublishConfig
		pubCfg.Repo = cfg.Repo
		if pubCfg.FleetEmitter == nil {
			pubCfg.FleetEmitter = cfg.FleetEmitter
		}
		publishMu.Lock()
		outcome, err := publish.PublishSite(r.Context(), pubCfg)
		publishMu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if cfg.OnPublish != nil {
			cfg.OnPublish(r.Context())
		}
		b, _ := json.Marshal(outcome)
		broker.Publish("site.published", string(b))
		writeJSON(w, http.StatusOK, outcome)
	}))

	mux.Handle("/", serveEmbeddedStudio(studioFS))

	return csrfProtect(cfg, mux)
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

func serveEmbeddedStudio(studioFS fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if studioFS == nil {
			http.Error(w, "Studio UI not embedded", http.StatusNotFound)
			return
		}
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" {
			clean = "index.html"
		}
		data, err := fs.ReadFile(studioFS, clean)
		servedPath := clean
		if err != nil {
			data, err = fs.ReadFile(studioFS, "index.html")
			servedPath = "index.html"
			if err != nil {
				http.Error(w, "Studio UI not built yet", http.StatusNotFound)
				return
			}
		}
		ct := mime.TypeByExtension(path.Ext(servedPath))
		if ct == "" {
			ct = "application/octet-stream"
		}
		w.Header().Set("Content-Type", ct)
		_, _ = w.Write(data)
	})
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

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func randHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func nonEmpty(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

type reapplySummary struct {
	Evaluated        int                 `json:"evaluated"`
	Promoted         int                 `json:"promoted"`
	Demoted          int                 `json:"demoted"`
	Deleted          int                 `json:"deleted"`
	Unchanged        int                 `json:"unchanged"`
	ThoughtsPromoted int                 `json:"thoughtsPromoted"`
	Events           []model.Event       `json:"events"`
	Rules            []model.EventRule   `json:"rules"`
	PublicEvents     []model.PublicEvent `json:"publicEvents"`
}

type eventMutationOp struct {
	deleteID string
	upsert   *model.Event
}

func reapplyEventRules(ctx context.Context, repo *store.Repository, broker *SSEBroker, appSync publish.AppSyncPublisher, enricher *ingest.SocialMediaEnricher) (reapplySummary, error) {
	var (
		evts     []model.Event
		rules    []model.EventRule
		evtsErr  error
		rulesErr error
		fetchWG  sync.WaitGroup
	)
	fetchWG.Add(2)
	go func() {
		defer fetchWG.Done()
		evts, evtsErr = repo.ListEvents(ctx, false)
	}()
	go func() {
		defer fetchWG.Done()
		rules, rulesErr = repo.ListEventRules(ctx)
	}()
	fetchWG.Wait()
	if evtsErr != nil {
		return reapplySummary{}, evtsErr
	}
	if rulesErr != nil {
		return reapplySummary{}, rulesErr
	}
	if rules == nil {
		rules = []model.EventRule{}
	}

	compiled := publish.CompileEventRules(rules)
	summary := reapplySummary{
		Events:       make([]model.Event, 0, len(evts)),
		Rules:        rules,
		PublicEvents: make([]model.PublicEvent, 0),
	}
	ops := make([]eventMutationOp, 0, len(evts))
	promotedEvents := make([]model.Event, 0)
	removedPublicIDs := make([]string, 0)
	type thoughtCandidate struct {
		summaryIdx int
		evt        model.Event
	}
	thoughtCandidates := make([]thoughtCandidate, 0)
	changed := false

	for _, ev := range evts {
		summary.Evaluated++
		eval := compiled.Reevaluate(ev)
		if eval.Action == model.EventRuleActionIgnore || eval.Event == nil {
			ops = append(ops, eventMutationOp{deleteID: ev.ID})
			if ev.Public {
				removedPublicIDs = append(removedPublicIDs, ev.ID)
			}
			summary.Deleted++
			changed = true
			continue
		}
		nextEvt := *eval.Event
		if ev.Public == nextEvt.Public &&
			ev.RuleAction == nextEvt.RuleAction &&
			ev.RuleID == nextEvt.RuleID &&
			ev.Kind == nextEvt.Kind {
			summary.Unchanged++
			idx := len(summary.Events)
			summary.Events = append(summary.Events, ev)
			if pe := model.ToPublicEvent(ev); pe != nil {
				summary.PublicEvents = append(summary.PublicEvents, *pe)
			}
			if eval.PromoteToThought && ev.PromotedPostID == "" {
				thoughtCandidates = append(thoughtCandidates, thoughtCandidate{summaryIdx: idx, evt: ev})
			}
			continue
		}
		if !ev.Public && nextEvt.Public {
			summary.Promoted++
			promotedEvents = append(promotedEvents, nextEvt)
		} else if ev.Public && !nextEvt.Public {
			summary.Demoted++
			removedPublicIDs = append(removedPublicIDs, ev.ID)
		}
		evtCopy := nextEvt
		ops = append(ops, eventMutationOp{upsert: &evtCopy})
		idx := len(summary.Events)
		summary.Events = append(summary.Events, nextEvt)
		if pe := model.ToPublicEvent(nextEvt); pe != nil {
			summary.PublicEvents = append(summary.PublicEvents, *pe)
		}
		if eval.PromoteToThought && nextEvt.PromotedPostID == "" {
			thoughtCandidates = append(thoughtCandidates, thoughtCandidate{summaryIdx: idx, evt: nextEvt})
		}
		changed = true
	}

	if err := applyEventMutationOps(ctx, repo, ops); err != nil {
		return summary, err
	}
	for _, cand := range thoughtCandidates {
		if _, updatedEvt, pErr := promoteEventToThought(ctx, repo, broker, enricher, cand.evt); pErr == nil {
			summary.Events[cand.summaryIdx] = updatedEvt
			summary.ThoughtsPromoted++
			changed = true
		}
	}
	if appSync != nil && len(promotedEvents) > 0 {
		go publishLivePublicEventsAsync(appSync, promotedEvents)
	}
	if appSync != nil && len(removedPublicIDs) > 0 {
		go publishLivePublicEventRemovalsAsync(appSync, removedPublicIDs)
	}
	if changed && broker != nil {
		broker.Publish("event.projected", "{}")
	}
	return summary, nil
}

func promoteEventToThought(ctx context.Context, repo *store.Repository, broker *SSEBroker, enricher *ingest.SocialMediaEnricher, evt model.Event) (model.Post, model.Event, error) {
	nowISO := time.Now().UTC().Format(time.RFC3339)
	postID := "post-evt-" + store.SHA256Hex(evt.ID)[:12]
	existingPost, err := repo.GetPost(ctx, postID)
	if err != nil {
		return model.Post{}, evt, err
	}

	postSource := normalizePostSourceForEvent(evt)
	slug := content.Slugify(evt.Title) + "-" + store.SHA256Hex(evt.ID)[:6]
	publishedAt := cmp.Or(strings.TrimSpace(evt.Timestamp), nowISO)
	var coverAssetKey, embedStatus string
	var mediaAssetKeys []string
	if existingPost != nil {
		if existingPost.Slug != "" {
			slug = existingPost.Slug
		}
		if existingPost.PublishedAt != "" {
			publishedAt = existingPost.PublishedAt
		}
		coverAssetKey = existingPost.CoverAssetKey
		mediaAssetKeys = append([]string(nil), existingPost.MediaAssetKeys...)
		embedStatus = existingPost.EmbedStatus
	}
	if canonicalTS, ok := ingest.ResolveCanonicalSocialTimestamp(postSource, evt.RawType, evt.URL); ok {
		publishedAt = canonicalTS
	}

	title := cmp.Or(strings.TrimSpace(evt.Title), "Thought")
	body := strings.TrimSpace(evt.Summary)
	if body == "" {
		body = title
	}
	post := model.Post{
		ID:                    postID,
		Slug:                  slug,
		Title:                 title,
		Kind:                  "thought",
		Source:                postSource,
		Status:                "published",
		Published:             true,
		Summary:               strings.TrimSpace(evt.Summary),
		Tags:                  evt.Tags,
		Body:                  body,
		CoverAssetKey:         coverAssetKey,
		MediaAssetKeys:        mediaAssetKeys,
		EmbedStatus:           embedStatus,
		ExternalURL:           strings.TrimSpace(evt.URL),
		PublishedAt:           publishedAt,
		UpdatedAt:             nowISO,
		GiscusEnabled:         true,
		SourceEventID:         evt.ID,
		ContentHash:           store.SHA256Hex(title + "\n" + strings.TrimSpace(evt.Summary) + "\n" + body),
		HasUnpublishedChanges: true,
	}
	if enricher != nil && ingest.IsSocialMediaEnrichable(post) {
		enrichCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		if _, eErr := enricher.PopulatePostMedia(enrichCtx, &post); eErr != nil {
			log.Printf("social media enrich warning (post=%s source=%s): %v", post.ID, post.Source, eErr)
		}
		cancel()
	}
	savedPost, err := repo.UpsertPost(ctx, post)
	if err != nil {
		return model.Post{}, evt, err
	}

	updatedEvt := evt
	if updatedEvt.PromotedPostID != savedPost.ID {
		updatedEvt.PromotedPostID = savedPost.ID
		savedEvt, err := repo.UpsertEvent(ctx, updatedEvt)
		if err != nil {
			return savedPost, updatedEvt, err
		}
		updatedEvt = savedEvt
	}

	if broker != nil {
		postJSON, _ := json.Marshal(savedPost.ToStudioPost())
		broker.Publish("post.updated", string(postJSON))
		evtJSON, _ := json.Marshal(updatedEvt)
		broker.Publish("event.projected", string(evtJSON))
	}
	return savedPost, updatedEvt, nil
}

func normalizePostSourceForEvent(evt model.Event) string {
	ls := strings.ToLower(strings.TrimSpace(evt.Source))
	lt := strings.ToLower(strings.TrimSpace(evt.RawType))
	lk := strings.ToLower(strings.TrimSpace(evt.Kind))
	switch {
	case strings.Contains(ls, "bluesky") || strings.Contains(ls, "bsky") || strings.Contains(lt, "bluesky") || strings.Contains(lk, "bluesky"):
		return "bluesky"
	case evt.Repo != "" || strings.HasPrefix(lt, "github.") || strings.HasPrefix(lk, "github.") || strings.Contains(ls, "github"):
		return "github"
	case strings.Contains(ls, "instagram"):
		return "instagram"
	case strings.Contains(ls, "linkedin"):
		return "linkedin"
	case strings.Contains(ls, "notion"):
		return "notion"
	case ls == "x" || ls == "twitter" || ls == "pull:x" || strings.HasPrefix(lt, "x.") || strings.HasPrefix(lk, "x.") || strings.Contains(ls, "twitter"):
		return "x"
	default:
		return "manual"
	}
}

func parseMediaRatingInput(raw string) (string, *float64) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	head := trimmed
	if slash := strings.IndexByte(head, '/'); slash > 0 {
		head = strings.TrimSpace(head[:slash])
	}
	if fv, err := strconv.ParseFloat(head, 64); err == nil {
		return trimmed, &fv
	}
	return trimmed, nil
}

func applyEventMutationOps(ctx context.Context, repo *store.Repository, ops []eventMutationOp) error {
	if len(ops) == 0 {
		return nil
	}
	const maxWorkers = 8
	workerCount := len(ops)
	if workerCount > maxWorkers {
		workerCount = maxWorkers
	}
	opCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan eventMutationOp, len(ops))
	for _, op := range ops {
		ch <- op
	}
	close(ch)

	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for op := range ch {
				if opCtx.Err() != nil {
					return
				}
				var err error
				if op.deleteID != "" {
					err = repo.DeleteEvent(opCtx, op.deleteID)
				} else if op.upsert != nil {
					_, err = repo.UpsertEvent(opCtx, *op.upsert)
				}
				if err != nil {
					errOnce.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
			}
		}()
	}
	wg.Wait()
	return firstErr
}

func publishLivePublicEventsAsync(publisher publish.AppSyncPublisher, evts []model.Event) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const maxWorkers = 4
	workerCount := len(evts)
	if workerCount > maxWorkers {
		workerCount = maxWorkers
	}
	ch := make(chan model.Event, len(evts))
	for _, ev := range evts {
		ch <- ev
	}
	close(ch)

	var wg sync.WaitGroup
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ev := range ch {
				publishLivePublicEvent(ctx, publisher, ev)
			}
		}()
	}
	wg.Wait()
}

func validateEventRuleInput(rule *model.EventRule) error {
	rule.Name = strings.TrimSpace(rule.Name)
	rule.MatchMode = strings.ToLower(strings.TrimSpace(rule.MatchMode))
	rule.Source = strings.TrimSpace(rule.Source)
	rule.TypePattern = strings.TrimSpace(rule.TypePattern)
	rule.Repo = strings.TrimSpace(rule.Repo)
	rule.TitlePattern = strings.TrimSpace(rule.TitlePattern)
	rule.Action = strings.TrimSpace(rule.Action)
	rule.PublicKind = strings.TrimSpace(rule.PublicKind)
	return publish.ValidateEventRule(*rule)
}

func publishLivePublicEvent(ctx context.Context, publisher publish.AppSyncPublisher, evt model.Event) bool {
	if publisher == nil || !evt.Public {
		return false
	}
	pe := model.ToPublicEvent(evt)
	if pe == nil {
		return false
	}
	pubCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := publisher.Publish(pubCtx, "/public/events", map[string]any{
		"kind":  "public.event",
		"event": *pe,
	}); err != nil {
		log.Printf("appsync publish warning for event %s: %v", evt.ID, err)
		return false
	}
	return true
}

func publishLivePublicEventRemoved(ctx context.Context, publisher publish.AppSyncPublisher, id string) bool {
	cleanID := strings.TrimSpace(id)
	if publisher == nil || cleanID == "" {
		return false
	}
	pubCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := publisher.Publish(pubCtx, "/public/events", map[string]any{
		"kind": "public.event.removed",
		"id":   cleanID,
	}); err != nil {
		log.Printf("appsync remove warning for event %s: %v", cleanID, err)
		return false
	}
	return true
}

func publishLivePublicEventRemovalsAsync(publisher publish.AppSyncPublisher, ids []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const maxWorkers = 4
	workerCount := min(maxWorkers, len(ids))
	ch := make(chan string, len(ids))
	for _, id := range ids {
		ch <- id
	}
	close(ch)

	var wg sync.WaitGroup
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range ch {
				publishLivePublicEventRemoved(ctx, publisher, id)
			}
		}()
	}
	wg.Wait()
}

type liveEventsSyncer struct {
	mu       sync.Mutex
	timer    *time.Timer
	repo     *store.Repository
	putter   publish.LiveObjectPutter
	bucket   string
	debounce time.Duration
}

func newLiveEventsSyncer(repo *store.Repository, s3Sync publish.S3SyncClient, bucket string) *liveEventsSyncer {
	putter, ok := s3Sync.(publish.LiveObjectPutter)
	cleanBucket := strings.TrimSpace(bucket)
	if !ok || putter == nil || cleanBucket == "" || cleanBucket == "UNCONFIGURED" {
		return nil
	}
	return &liveEventsSyncer{
		repo:     repo,
		putter:   putter,
		bucket:   cleanBucket,
		debounce: 500 * time.Millisecond,
	}
}

func (s *liveEventsSyncer) Schedule() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
	s.timer = time.AfterFunc(s.debounce, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := publish.SyncLivePublicEvents(ctx, s.repo, s.putter, s.bucket, time.Now().UTC()); err != nil {
			log.Printf("live public events s3 sync warning: %v", err)
		}
	})
}

const promoteThoughtStreamTag = "promote:thought"

type fleetStreamWebhookItem struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	RawType       string   `json:"rawType"`
	DisplayLabel  string   `json:"displayLabel"`
	DisplaySource string   `json:"displaySource"`
	Source        string   `json:"source"`
	Repo          string   `json:"repo"`
	RepoPrivate   bool     `json:"repoPrivate"`
	Actor         string   `json:"actor"`
	Subject       string   `json:"subject"`
	Title         string   `json:"title"`
	Summary       string   `json:"summary"`
	Bullets       []string `json:"bullets"`
	URL           string   `json:"url"`
	Tags          []string `json:"tags"`
	RuleID        string   `json:"ruleId"`
	FleetEventID  int64    `json:"fleetEventId"`
	Count         int      `json:"count"`
	Timestamp     string   `json:"timestamp"`
}

type fleetStreamWebhookEnvelope struct {
	Op         string                  `json:"op"`
	Plugin     string                  `json:"plugin"`
	ItemID     string                  `json:"item_id"`
	StreamItem *fleetStreamWebhookItem `json:"stream_item"`
}

func handleStreamWebhookEnvelope(
	w http.ResponseWriter,
	r *http.Request,
	cfg Config,
	broker *SSEBroker,
	schedulePublish func(string),
	scheduleLiveEventsSync func(),
	env fleetStreamWebhookEnvelope,
	op string,
) {
	if op == "delete" {
		itemID := strings.TrimSpace(env.ItemID)
		if itemID == "" && env.StreamItem != nil {
			itemID = strings.TrimSpace(env.StreamItem.ID)
		}
		if itemID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "item_id is required for stream delete"})
			return
		}
		existing, _ := cfg.Repo.GetEvent(r.Context(), itemID)
		if err := cfg.Repo.DeleteEvent(r.Context(), itemID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		broker.Publish("event.deleted", itemID)
		removedLive := false
		if existing != nil && existing.Public {
			removedLive = publishLivePublicEventRemoved(r.Context(), cfg.PublishConfig.AppSync, itemID)
			scheduleLiveEventsSync()
			schedulePublish("event.stream_deleted")
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"deleted":       true,
			"id":            itemID,
			"livePublished": removedLive,
		})
		return
	}

	if env.StreamItem == nil || strings.TrimSpace(env.StreamItem.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "stream_item with id is required for stream upsert"})
		return
	}
	si := env.StreamItem
	itemID := strings.TrimSpace(si.ID)
	existing, _ := cfg.Repo.GetEvent(r.Context(), itemID)
	promotedPostID := ""
	if existing != nil {
		promotedPostID = existing.PromotedPostID
	}

	kind := cmp.Or(strings.TrimSpace(si.Kind), "external.event")
	rawType := cmp.Or(strings.TrimSpace(si.RawType), kind)
	src := cmp.Or(strings.TrimSpace(si.Repo), strings.TrimSpace(si.Source), "fleet")
	ts := cmp.Or(strings.TrimSpace(si.Timestamp), time.Now().UTC().Format(time.RFC3339))
	if canonicalTS, ok := ingest.ResolveCanonicalSocialTimestamp(src, rawType, si.URL); ok {
		ts = canonicalTS
	}

	shouldPromoteThought := false
	var cleanTags []string
	for _, t := range si.Tags {
		trimmedTag := strings.TrimSpace(t)
		if strings.EqualFold(trimmedTag, promoteThoughtStreamTag) {
			shouldPromoteThought = true
			continue
		}
		if trimmedTag != "" {
			cleanTags = append(cleanTags, trimmedTag)
		}
	}

	evt := model.Event{
		ID:             itemID,
		Kind:           kind,
		RawType:        rawType,
		DisplayLabel:   strings.TrimSpace(si.DisplayLabel),
		DisplaySource:  strings.TrimSpace(si.DisplaySource),
		Source:         src,
		Repo:           strings.TrimSpace(si.Repo),
		RepoPrivate:    si.RepoPrivate,
		Actor:          strings.TrimSpace(si.Actor),
		Subject:        strings.TrimSpace(si.Subject),
		Title:          cmp.Or(strings.TrimSpace(si.Title), kind),
		Summary:        strings.TrimSpace(si.Summary),
		Bullets:        si.Bullets,
		Count:          si.Count,
		URL:            strings.TrimSpace(si.URL),
		Tags:           cleanTags,
		Public:         true,
		RuleAction:     model.EventRuleActionAutoPublic,
		RuleID:         strings.TrimSpace(si.RuleID),
		FleetEventID:   si.FleetEventID,
		PromotedPostID: promotedPostID,
		Timestamp:      ts,
	}

	if !shouldPromoteThought {
		if rules, rErr := cfg.Repo.ListEventRules(r.Context()); rErr == nil && len(rules) > 0 {
			repoPrivate := evt.RepoPrivate
			eval := publish.EvaluateFleetEvent(publish.RawFleetBusEvent{
				ID:          si.FleetEventID,
				Type:        rawType,
				Source:      si.Source,
				Actor:       si.Actor,
				Subject:     si.Subject,
				Title:       si.Title,
				Summary:     si.Summary,
				URL:         si.URL,
				Repo:        si.Repo,
				RepoPrivate: &repoPrivate,
				Tags:        cleanTags,
				Timestamp:   ts,
			}, rules)
			shouldPromoteThought = eval.PromoteToThought
		}
	}

	saved, err := cfg.Repo.UpsertEvent(r.Context(), evt)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if shouldPromoteThought && saved.PromotedPostID == "" {
		if promotedPost, updatedEvt, pErr := promoteEventToThought(r.Context(), cfg.Repo, broker, cfg.SocialMediaEnricher, saved); pErr == nil {
			saved = updatedEvt
			promotedPostID = promotedPost.ID
		} else {
			log.Printf("auto-promote thought for stream event %s warning: %v", saved.ID, pErr)
		}
	}

	b, _ := json.Marshal(saved)
	broker.Publish("event.projected", string(b))
	livePublished := publishLivePublicEvent(r.Context(), cfg.PublishConfig.AppSync, saved)
	scheduleLiveEventsSync()
	if rawType != "bigboi.public.published" {
		schedulePublish("event.stream_upserted")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"projected":      true,
		"public":         true,
		"action":         model.EventRuleActionAutoPublic,
		"ruleId":         saved.RuleID,
		"id":             saved.ID,
		"promotedPostId": promotedPostID,
		"livePublished":  livePublished,
	})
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

const xOAuthPKCECookieName = "bigboi_x_pkce"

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
	if r == nil || strings.TrimSpace(r.Host) == "" {
		return "https://bigboi.fleet.datbdo.com/api/events/x/oauth/callback"
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		scheme = "https"
	}
	return scheme + "://" + strings.TrimSpace(r.Host) + "/api/events/x/oauth/callback"
}

func registerFleetEventStreamAndBlueskyRoutes(
	mux *http.ServeMux,
	cfg Config,
	emitStore *EventEmitStore,
	xUserCache *ingest.XUserCache,
	xTokenStore *ingest.XOAuth2TokenStore,
	requireAuth func(http.HandlerFunc) http.HandlerFunc,
) {
	proxyStream := func(w http.ResponseWriter, r *http.Request, method, upstreamPath string, offlineFallback bool) {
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
		proxyStream(w, r, http.MethodGet, "/v1/plugins/big-boi/event-stream", true)
	}))
	mux.HandleFunc("PUT /api/event-stream", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		path := "/v1/plugins/big-boi/event-stream"
		if r.URL.Query().Get("replay") == "true" {
			path += "?replay=true"
		}
		proxyStream(w, r, http.MethodPut, path, false)
	}))
	mux.HandleFunc("DELETE /api/event-stream", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		path := "/v1/plugins/big-boi/event-stream"
		if r.URL.Query().Get("replay") == "true" {
			path += "?replay=true"
		}
		proxyStream(w, r, http.MethodDelete, path, false)
	}))
	mux.HandleFunc("POST /api/event-stream/preview", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		proxyStream(w, r, http.MethodPost, "/v1/plugins/big-boi/event-stream/preview", false)
	}))
	mux.HandleFunc("POST /api/event-stream/replay", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		proxyStream(w, r, http.MethodPost, "/v1/plugins/big-boi/event-stream/replay", false)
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
		if source := strings.TrimSpace(r.URL.Query().Get("source")); source != "" {
			q.Set("source", source)
		}
		proxyStream(w, r, http.MethodGet, "/v1/events?"+q.Encode(), true)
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

func emitPublishedPostEvent(ctx context.Context, emitter publish.FleetEventEmitter, post model.Post) {
	if emitter == nil || !post.Published {
		return
	}
	evType := "bigboi.post.published"
	switch strings.ToLower(strings.TrimSpace(post.Kind)) {
	case "thought":
		evType = "bigboi.thought.posted"
	case "doc":
		evType = "bigboi.doc.published"
	}
	postPath := "/blogs/" + url.PathEscape(post.Slug)
	if evType == "bigboi.doc.published" {
		postPath = "/docs/" + url.PathEscape(post.Slug)
	}
	_ = emitter.Emit(ctx, publish.FleetEventEnvelope{
		Type:      evType,
		Source:    "plugin:big-boi",
		Subject:   "bigboi:post:" + post.ID,
		Severity:  "info",
		Title:     post.Title,
		DedupeKey: fmt.Sprintf("%s:%s:%s", evType, post.ID, post.ContentHash),
		Payload: map[string]any{
			"id":         post.ID,
			"slug":       post.Slug,
			"kind":       post.Kind,
			"summary":    post.Summary,
			"url":        postPath,
			"tags":       post.Tags,
			"visibility": "public",
		},
	})
}

func emitReferenceEvent(ctx context.Context, emitter publish.FleetEventEmitter, ref model.Reference, evType string) {
	if emitter == nil {
		return
	}
	_ = emitter.Emit(ctx, publish.FleetEventEnvelope{
		Type:      evType,
		Source:    "plugin:big-boi",
		Subject:   "bigboi:ref:" + ref.ID,
		Severity:  "info",
		Title:     ref.Title,
		DedupeKey: fmt.Sprintf("%s:%s:%s", evType, ref.ID, ref.UpdatedAt),
		Payload: map[string]any{
			"id":         ref.ID,
			"url":        ref.URL,
			"summary":    ref.Description,
			"tags":       ref.Tags,
			"visibility": ref.Visibility,
		},
	})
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

func deriveTitleFromFilename(filename string) string {
	base := filepath.Base(strings.TrimSpace(filename))
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	stem = strings.NewReplacer("_", " ", "-", " ").Replace(stem)
	stem = strings.Join(strings.Fields(stem), " ")
	if stem == "" {
		return "Untitled Image"
	}
	return stem
}

func safeFileExt(filename, mimeType string) string {
	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(filename)))
	if len(ext) > 1 && len(ext) <= 10 && ext[0] == '.' && !isBlockedUploadExtension(filename) {
		valid := true
		for _, ch := range ext[1:] {
			if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') {
				valid = false
				break
			}
		}
		if valid {
			return ext
		}
	}
	baseMime := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch baseMime {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/svg+xml":
		return ".svg"
	case "image/heic", "image/heic-sequence":
		return ".heic"
	case "image/heif", "image/heif-sequence":
		return ".heif"
	case "application/pdf":
		return ".pdf"
	default:
		return ".bin"
	}
}

func normalizeResumeVisibility(vis string, isPublicDefault bool) string {
	if isPublicDefault || strings.EqualFold(strings.TrimSpace(vis), "public") {
		return "public"
	}
	return "private"
}

func persistCompiledResume(
	ctx context.Context,
	repo *store.Repository,
	mediaStore media.ObjectStore,
	variant model.ResumeVariant,
	doc model.ResumeDocument,
	compiled resume.CompileResult,
	nowISO string,
) (model.ResumeVariant, model.StudioResumeVersion, error) {
	storedPDF, err := mediaStore.Put(ctx, media.PutInput{
		Category:    media.CategoryResumes,
		Visibility:  "private",
		VariantID:   variant.ID,
		Ext:         ".pdf",
		ContentType: "application/pdf",
		Data:        compiled.PDFBytes,
	})
	if err != nil {
		return model.ResumeVariant{}, model.StudioResumeVersion{}, err
	}
	assetKey := "asset://resume-" + variant.ID + ".pdf"
	artVis := "private"
	if variant.IsPublicDefault || variant.Visibility == "public" {
		artVis = "public"
	}
	if _, err := repo.SaveArtifact(ctx, model.Artifact{
		ID:         "resume-" + variant.ID,
		AssetKey:   assetKey,
		Kind:       "pdf",
		Title:      variant.Name,
		FilePath:   storedPDF.LocalPath,
		StorageKey: storedPDF.StorageKey,
		MimeType:   "application/pdf",
		Visibility: artVis,
		CreatedAt:  nowISO,
	}); err != nil {
		return model.ResumeVariant{}, model.StudioResumeVersion{}, err
	}

	normDoc := model.NormalizeDocument(doc)
	variant.Visibility = normalizeResumeVisibility(variant.Visibility, variant.IsPublicDefault)
	variant.Document = &normDoc
	variant.PDFAssetKey = assetKey
	variant.PageCount = compiled.PageCount
	variant.DensityHint = compiled.Density.Name
	variant.Render = &model.ResumeRenderMeta{
		PDFAssetKey:     assetKey,
		PageCount:       compiled.PageCount,
		FitsOnePage:     compiled.FitsOnePage,
		FillPercent:     compiled.FillPercent,
		OverflowPt:      compiled.OverflowPt,
		ResolvedDensity: compiled.Density.Name,
		SectionHeights:  compiled.SectionHeights,
		DocumentHash:    compiled.DocumentHash,
		RenderedAt:      nowISO,
	}
	variant.UpdatedAt = nowISO

	saved, err := repo.UpsertResumeVariant(ctx, variant)
	if err != nil {
		return model.ResumeVariant{}, model.StudioResumeVersion{}, err
	}
	return saved, saved.ToStudioResumeVersion(normDoc), nil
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

func isBlockedUploadExtension(filename string) bool {
	switch strings.ToLower(strings.TrimSpace(filepath.Ext(filename))) {
	case ".html", ".htm", ".js", ".mjs":
		return true
	default:
		return false
	}
}

func sniffArtifactMimeType(data []byte, filename string) (string, error) {
	if isBlockedUploadExtension(filename) {
		return "", errors.New("HTML and JavaScript uploads are not allowed")
	}
	detected := http.DetectContentType(data)
	base := strings.ToLower(strings.TrimSpace(strings.Split(detected, ";")[0]))
	switch base {
	case "text/html", "application/javascript", "text/javascript", "application/ecmascript":
		return "", errors.New("HTML and JavaScript uploads are not allowed")
	}
	trimmedBytes := bytes.TrimLeft(data, " \t\r\n")
	if bytes.HasPrefix(trimmedBytes, []byte("%PDF-")) {
		return "application/pdf", nil
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp", nil
	}
	if media.IsHEIC(data, "", "") {
		return media.DetectContentType(data, filename, ""), nil
	}
	if base == "application/octet-stream" {
		switch strings.ToLower(strings.TrimSpace(filepath.Ext(filename))) {
		case ".heic", ".heif", ".hif":
			return media.DetectContentType(data, filename, ""), nil
		}
	}
	if (base == "text/xml" || base == "application/xml" || base == "text/plain") && isLikelySVGBytes(data) {
		return "image/svg+xml", nil
	}
	return base, nil
}

func isLikelySVGBytes(data []byte) bool {
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	lower := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(string(sample), "\xef\xbb\xbf")))
	if strings.Contains(lower, "<!doctype html") || strings.Contains(lower, "<html") {
		return false
	}
	return strings.Contains(lower, "<svg")
}

func isHEICBytesOrSafeFallback(data []byte, filename, sniffedMime string) bool {
	if media.IsHEIC(data, "", "") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(sniffedMime), "image/heic") || strings.HasPrefix(strings.ToLower(sniffedMime), "image/heif") {
		return true
	}
	if sniffedMime == "application/octet-stream" && media.IsHEIC(data, filename, "") {
		return true
	}
	return false
}

func isSafeInlineArtifactType(contentType string) bool {
	base := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch base {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf":
		return true
	default:
		return false
	}
}

func hasOtherArtifactUsingBlob(ctx context.Context, repo *store.Repository, excludeID, storageKey, filePath string) (sharedKey, sharedPath bool) {
	if repo == nil || (storageKey == "" && filePath == "") {
		return false, false
	}
	arts, err := repo.ListArtifacts(ctx, "")
	if err != nil {
		// Fail safe: avoid deleting potentially shared blobs if listing fails.
		return storageKey != "", filePath != ""
	}
	for _, art := range arts {
		if art.ID == excludeID {
			continue
		}
		if storageKey != "" && art.StorageKey == storageKey {
			sharedKey = true
		}
		if filePath != "" && art.FilePath == filePath {
			sharedPath = true
		}
		if sharedKey && sharedPath {
			break
		}
	}
	return sharedKey, sharedPath
}

func sanitizeContentDispositionSlug(slug string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(slug) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
	}
	clean := strings.Trim(b.String(), ".")
	if clean == "" {
		return "resume"
	}
	return clean
}

func splitCSVList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	parts := strings.Split(trimmed, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if item := strings.TrimSpace(p); item != "" {
			out = append(out, item)
		}
	}
	return out
}
