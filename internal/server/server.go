package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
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
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/render/templates"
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
	Repo                 *store.Repository
	Auth                 auth.Config
	TokenVerifier        auth.TokenVerifier
	VaultManager         *vault.Manager
	InboxTriager         *vault.InboxTriager
	SignalPipeline       *vault.SignalPipeline
	ObsidianVaultDir     string
	ObsidianPostsDir     string
	ObsidianDraftsDir    string
	ObsidianArchiveDir   string
	ObsidianMediaDir     string
	ObsidianDocsDir      string
	DataDir              string
	MediaDir             string
	MediaStore           media.ObjectStore
	HEICConverter        media.HEICConverter
	PosterFetcher        content.PosterFetcher
	SocialMediaEnricher  *ingest.SocialMediaEnricher
	ReferenceEnricher    ingest.ReferenceEnricher
	SyncMutex            *sync.Mutex
	PublishMutex         *sync.Mutex
	IngestWebhookSecret  string
	FleetUIURL           string
	StudioURL            string
	DetectedFleetDomain  string
	AllowedOrigins       []string
	BaseSiteConfig       templates.SiteConfig
	BlueskyHandle        string
	BlueskyBaseURL       string
	XHandle              string
	XUserID              string
	XAPIBaseURL          string
	XAuthorizeURL        string
	XBearerToken         string
	XClientID            string
	XClientSecret        string
	XRedirectURI         string
	XTokenStore          *ingest.XOAuth2TokenStore
	XUserCache           *ingest.XUserCache
	PublishConfig        publish.Config
	AutoPublisher        *publish.AutoPublisher
	FleetEmitter         publish.FleetEventEmitter
	EventEmitStore       *EventEmitStore
	TypstRunner          resume.TypstRunner
	FleetAssistant       *fleetassistant.Client
	ResumeAgent          resume.TailorAgent
	InterestPoller       *interest.Poller
	FleetEventsFetcher   interest.FleetEventsFetcher
	LiveInterestSyncer   *DebouncedSyncer
	PublicSiteOrigin     string
	GoogleClientID             string
	GoogleClientSecret         string
	GoogleRedirectURI          string
	GooglePubSubTopic          string
	GooglePubSubAudience       string
	GooglePubSubServiceAccount string
	GSuiteWebhookSecret        string
	GoogleMapsAPIKey           string
	GoogleMapsMCPURL           string
	GoogleFlightsMCPBin        string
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
	MessagesClient       *integrations.MessagesClient
	HTTPClient           *http.Client
	SSEBroker            *SSEBroker
	OnPublish            func(ctx context.Context)
	StudioFS             fs.FS
}

type serverDeps struct {
	cfg            Config
	broker         *SSEBroker
	verifier       auth.TokenVerifier
	studioFS       fs.FS
	mediaStore     media.ObjectStore
	heicConverter  media.HEICConverter
	draftsDir      string
	syncMu         *sync.Mutex
	publishMu      *sync.Mutex
	webhookSecret  string
	posterFetcher  content.PosterFetcher
	posterSearcher content.PosterSearcher
	emitStore      *EventEmitStore
	xUserCache     *ingest.XUserCache
	xTokenStore    *ingest.XOAuth2TokenStore
	fleetEmitter       publish.FleetEventEmitter
	liveSyncer         *DebouncedSyncer
	liveInterestSyncer *DebouncedSyncer
}

func (d *serverDeps) isLocalOrAuthAllowed(r *http.Request) bool {
	if isLoopbackRequest(r) {
		return true
	}
	if _, ok := auth.ResolveIdentitySessionUser(r.Context(), r, d.cfg.Auth, d.verifier); ok {
		return true
	}
	if d.webhookSecret != "" {
		authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(authHeader, "Bearer ") {
			tok := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
			if tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(d.webhookSecret)) == 1 {
				return true
			}
		}
	}
	return false
}

func (d *serverDeps) requireLocalOrAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !d.isLocalOrAuthAllowed(r) {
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

func (d *serverDeps) requireJSONPost(next http.HandlerFunc) http.HandlerFunc {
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

func (d *serverDeps) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.ResolveSessionUser(r.Context(), r, d.cfg.Auth, d.verifier); !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Unauthorized"})
			return
		}
		next(w, r)
	}
}

// DebouncedSyncer coalesces rapid live S3 sync triggers onto a debounced background pass.
type DebouncedSyncer struct {
	mu       sync.Mutex
	timer    *time.Timer
	debounce time.Duration
	timeout  time.Duration
	label    string
	fn       func(context.Context) error
}

// NewDebouncedSyncer creates a debounced syncer that invokes fn after quiet debounce duration.
func NewDebouncedSyncer(label string, debounce, timeout time.Duration, fn func(context.Context) error) *DebouncedSyncer {
	if fn == nil {
		return nil
	}
	if debounce <= 0 {
		debounce = 500 * time.Millisecond
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &DebouncedSyncer{
		label:    label,
		debounce: debounce,
		timeout:  timeout,
		fn:       fn,
	}
}

// Schedule schedules (or reschedules) one debounced sync execution.
func (s *DebouncedSyncer) Schedule() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
	s.timer = time.AfterFunc(s.debounce, func() {
		ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
		defer cancel()
		if err := s.fn(ctx); err != nil {
			log.Printf("%s warning: %v", s.label, err)
		}
	})
}

func (d *serverDeps) schedulePublish(reason string) {
	if d.cfg.AutoPublisher != nil {
		d.cfg.AutoPublisher.Schedule(reason)
	}
}

func (d *serverDeps) scheduleLiveEventsSync() {
	if d.liveSyncer != nil {
		d.liveSyncer.Schedule()
	}
	if d.liveInterestSyncer != nil {
		d.liveInterestSyncer.Schedule()
	}
}

func (d *serverDeps) scheduleLiveInterestSync() {
	if d.liveInterestSyncer != nil {
		d.liveInterestSyncer.Schedule()
	}
}

func (d *serverDeps) effectiveObsidianDirs() (vaultRoot, effDrafts, effArchive, effMedia, effDocs string) {
	if d.cfg.VaultManager != nil {
		eff := d.cfg.VaultManager.EffectiveConfig()
		return eff.VaultDir, eff.DraftsDir, eff.ArchiveDir, eff.MediaDir, eff.DocsDir
	}
	return d.cfg.ObsidianVaultDir, d.draftsDir, d.cfg.ObsidianArchiveDir, d.cfg.ObsidianMediaDir, d.cfg.ObsidianDocsDir
}

func (d *serverDeps) publishVaultStatus(st vault.Status) {
	b, _ := json.Marshal(st)
	d.broker.Publish("vault.status", string(b))
}

// NewHandler constructs the HTTP mux for Studio, Auth, MCP, and Fleet webhooks.
func NewHandler(cfg Config) http.Handler {
	broker := cfg.SSEBroker
	if broker == nil {
		broker = NewSSEBroker()
	}
	verifier := cfg.TokenVerifier
	if verifier == nil && !cfg.Auth.DevBypassAuth {
		verifier = auth.NewJWKSIdentityVerifier(cfg.Auth)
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
	fleetEmitter := NewFilteringFleetEventEmitter(cfg.FleetEmitter, emitStore)

	deps := &serverDeps{
		cfg:            cfg,
		broker:         broker,
		verifier:       verifier,
		studioFS:       studioFS,
		mediaStore:     mediaStore,
		heicConverter:  heicConverter,
		draftsDir:      draftsDir,
		syncMu:         syncMu,
		publishMu:      publishMu,
		webhookSecret:  webhookSecret,
		posterFetcher:  posterFetcher,
		posterSearcher: posterSearcher,
		emitStore:      emitStore,
		xUserCache:     xUserCache,
		xTokenStore:    xTokenStore,
		fleetEmitter:   fleetEmitter,
		liveSyncer:     newLiveEventsSyncer(cfg.Repo, cfg.PublishConfig.S3Sync, cfg.PublishConfig.SiteBucket),
	}
	if cfg.LiveInterestSyncer != nil {
		deps.liveInterestSyncer = cfg.LiveInterestSyncer
	} else {
		deps.liveInterestSyncer = NewLiveInterestSyncer(
			cfg.Repo,
			cfg.PublishConfig.S3Sync,
			cfg.PublishConfig.SiteBucket,
			deps.resolvePublicOrigin,
			cfg.PublishConfig.AppSync,
		)
	}

	mcpHandler := mcp.Handler(mcp.Deps{
		Repo:              cfg.Repo,
		VaultManager:      cfg.VaultManager,
		InboxTriager:      cfg.InboxTriager,
		SignalPipeline:    cfg.SignalPipeline,
		ObsidianVaultDir:  cfg.ObsidianVaultDir,
		ObsidianPostsDir:  draftsDir,
		MediaDir:          cfg.MediaDir,
		MediaStore:        mediaStore,
		PublishConfig:     deps.effectivePublishConfig(),
		AutoPublisher:     cfg.AutoPublisher,
		PublishMutex:      publishMu,
		FleetEmitter:      fleetEmitter,
		TypstRunner:       cfg.TypstRunner,
		ReferenceEnricher: cfg.ReferenceEnricher,
		HTTPClient:        cfg.HTTPClient,
		OnStudioEvent:     broker.Publish,
	})

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "big-boi-go"})
	})

	mux.HandleFunc("OPTIONS /api/ping", func(w http.ResponseWriter, r *http.Request) {
		deps.applyMeshCORS(w, r.Header.Get("Origin"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		deps.applyMeshCORS(w, r.Header.Get("Origin"))
		eff := deps.resolveEffectiveSiteSettings()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"mesh":         true,
			"service":      "big-boi",
			"studioUrl":    eff.StudioURL,
			"fleetUrl":     eff.FleetURL,
			"publicOrigin": eff.PublicOrigin,
		})
	})

	mux.HandleFunc("/mcp", deps.requireLocalOrAuth(deps.requireJSONPost(mcpHandler.ServeHTTP)))

	mux.HandleFunc("GET /api/sse", deps.requireAuth(func(w http.ResponseWriter, r *http.Request) {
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

	mux.HandleFunc("GET /api/search", deps.requireAuth(func(w http.ResponseWriter, r *http.Request) {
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

	registerAuthRoutes(mux, deps)
	registerSiteConfigRoutes(mux, deps)
	registerVaultRoutes(mux, deps)
	registerPortfolioRoutes(mux, deps)
	registerArtifactRoutes(mux, deps)
	registerResumeRoutes(mux, deps)
	registerPostRoutes(mux, deps)
	registerMediaRoutes(mux, deps)
	registerReferenceRoutes(mux, deps)
	registerEventRoutes(mux, deps)
	registerEventStreamRoutes(mux, deps)
	integrationMCPHandlers := registerIntegrationRoutes(mux, deps)
	integrationMCPHandlers["big-boi"] = mcpHandler
	registerFleetHooksRoutes(mux, deps, integrationMCPHandlers)
	registerInterestRoutes(mux, deps)
	registerAssistantRoutes(mux, deps)
	registerPublishRoutes(mux, deps)

	mux.Handle("/", serveEmbeddedStudio(studioFS))

	return csrfProtect(deps, mux)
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
