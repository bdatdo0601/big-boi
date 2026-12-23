// Command big-boi runs the Big Boi Studio, MCP server, incremental Go SSG, Typst resume engine, and CLI tools.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/fleetassistant"
	"github.com/bdatdo0601/big-boi/internal/fleethttp"
	"github.com/bdatdo0601/big-boi/internal/ingest"
	"github.com/bdatdo0601/big-boi/internal/integrations"
	"github.com/bdatdo0601/big-boi/internal/interest"
	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/migrate"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/render"
	"github.com/bdatdo0601/big-boi/internal/render/templates"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/server"
	"github.com/bdatdo0601/big-boi/internal/store"
	"github.com/bdatdo0601/big-boi/internal/vault"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		return
	}
	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "serve":
		err = runServe(args)
	case "build":
		err = runBuild(args)
	case "migrate":
		err = runMigrate(args)
	case "import-instagram":
		err = runImportInstagram(args)
	case "doctor":
		err = runDoctor(args)
	case "help", "-h", "--help":
		printUsage()
	default:
		printUsage()
		err = fmt.Errorf("unknown command %q", sub)
	}
	if err != nil {
		log.Fatalf("big-boi %s: %v", sub, err)
	}
}

func printUsage() {
	fmt.Println(`big-boi — Private second-brain Studio, US Letter Typst resume engine, and Go SSG

Usage:
  big-boi serve            [--local] [--host 127.0.0.1] [--port 7810] [--public-port 4321] [--data-dir <dir>]
  big-boi build            [--local] [--out ./dist-site] [--data-dir <dir>]
  big-boi migrate          --from <legacy-bigboi.db> [--local] [--data-dir <dir>]
  big-boi import-instagram (--zip <archive.zip> | --bundle <dir>) [--local] [--include-reels] [--publish] [--extract-posters] [--dry-run]
  big-boi doctor`)
}

func defaultDataDir() string {
	if v := strings.TrimSpace(os.Getenv("BIGBOI_DATA_DIR")); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		home = "."
	}
	return filepath.Join(home, ".local", "share", "big-boi")
}

func openStoreAndRepo(ctx context.Context, local bool, dataDir string) (*store.Repository, func() error, error) {
	if local {
		dbPath := filepath.Join(dataDir, "local-store.db")
		ls, err := store.OpenLocalStore(dbPath)
		if err != nil {
			return nil, nil, err
		}
		repo := store.NewRepository(ls)
		if err := store.SeedLocalStoreIfEmpty(ctx, repo); err != nil {
			_ = ls.Close()
			return nil, nil, err
		}
		return repo, ls.Close, nil
	}
	fs := store.NewFleetStore(envOrDefault("FLEET_API_URL", "http://127.0.0.1:7443"), "big-boi", "")
	return store.NewRepository(fs), fs.Close, nil
}

func cleanEnvValue(key string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" || strings.Contains(v, "${") {
		return ""
	}
	return v
}

func cleanEnvURL(key string) string {
	return strings.TrimRight(cleanEnvValue(key), "/")
}

func resolveFleetAdminToken() string {
	if tok := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN")); tok != "" {
		return tok
	}
	tokenFile := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN_FILE"))
	if tokenFile == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			tokenFile = filepath.Join(home, ".fleet", "admin.token")
		}
	}
	if tokenFile != "" {
		if raw, err := os.ReadFile(tokenFile); err == nil {
			if tok := strings.TrimSpace(string(raw)); tok != "" {
				return tok
			}
		}
	}
	return ""
}

func detectFleetDomain(ctx context.Context, fleetAPIURL string) string {
	if dom := cleanEnvValue("FLEET_DOMAIN"); dom != "" {
		return strings.ToLower(dom)
	}
	base := strings.TrimRight(strings.TrimSpace(fleetAPIURL), "/")
	if base == "" {
		return ""
	}
	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, base+"/v1/overview", nil)
	if err != nil {
		return ""
	}
	if tok := resolveFleetAdminToken(); tok != "" {
		req.Header.Set("X-Fleet-Admin-Token", tok)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	fleethttp.AttachLoopbackEdgeHeaders(req, "")
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var payload struct {
		Server struct {
			TLSDomain string `json:"tls_domain"`
		} `json:"server"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(payload.Server.TLSDomain))
}

func baseSiteConfigFromEnv(local bool, host, port, publicPort, fleetDomain string) templates.SiteConfig {
	studioURL := cleanEnvURL("BIGBOI_STUDIO_URL")
	if studioURL == "" && fleetDomain != "" {
		studioURL = "https://bigboi." + fleetDomain
	}
	fleetURL := cleanEnvURL("FLEET_UI_URL")
	if fleetURL == "" && fleetDomain != "" {
		fleetURL = "https://" + fleetDomain
	}
	publicOrigin := cleanEnvURL("BIGBOI_PUBLIC_ORIGIN")
	if local {
		studioURL = "http://" + host + ":" + port
		if publicOrigin == "" {
			publicOrigin = "http://" + host + ":" + publicPort
		}
	}
	pingURL := ""
	if studioURL != "" {
		pingURL = studioURL + "/api/ping"
	}
	return templates.SiteConfig{
		OwnerName:          cleanEnvValue("BIGBOI_OWNER_NAME"),
		SiteTitle:          cleanEnvValue("BIGBOI_SITE_TITLE"),
		SiteDescription:    cleanEnvValue("BIGBOI_SITE_DESCRIPTION"),
		PublicOrigin:       publicOrigin,
		SubdomainRouting:   envBoolDefault("BIGBOI_SUBDOMAIN_ROUTING", false),
		ChangelogRepo:      cleanEnvValue("BIGBOI_CHANGELOG_REPO"),
		AppSyncRealtimeDNS: cleanEnvValue("BIGBOI_APPSYNC_REALTIME_DNS"),
		AppSyncHTTPDNS:     cleanEnvValue("BIGBOI_APPSYNC_HTTP_DNS"),
		AppSyncAPIKey:      cleanEnvValue("BIGBOI_APPSYNC_API_KEY"),
		GiscusRepo:         firstNonEmptyEnv("BIGBOI_GISCUS_REPO", "PUBLIC_GISCUS_REPO"),
		GiscusRepoID:       firstNonEmptyEnv("BIGBOI_GISCUS_REPO_ID", "PUBLIC_GISCUS_REPO_ID"),
		GiscusCategory:     firstNonEmptyEnv("BIGBOI_GISCUS_CATEGORY", "PUBLIC_GISCUS_CATEGORY"),
		GiscusCategoryID:   firstNonEmptyEnv("BIGBOI_GISCUS_CATEGORY_ID", "PUBLIC_GISCUS_CATEGORY_ID"),
		PingURL:            pingURL,
		StudioURL:          studioURL,
		FleetURL:           fleetURL,
	}
}

func mergeSiteConfig(base templates.SiteConfig, mgr *vault.Manager) templates.SiteConfig {
	if mgr == nil {
		return base
	}
	return mergeSiteSettingsStruct(base, mgr.SiteConfig())
}

func mergeSiteSettingsStruct(base templates.SiteConfig, site vault.SiteSettings) templates.SiteConfig {
	out := base
	if v := strings.TrimSpace(site.OwnerName); v != "" {
		out.OwnerName = v
	}
	if v := strings.TrimSpace(site.SiteTitle); v != "" {
		out.SiteTitle = v
	} else if out.SiteTitle == "" && out.OwnerName != "" {
		out.SiteTitle = out.OwnerName
	}
	if v := strings.TrimSpace(site.SiteDescription); v != "" {
		out.SiteDescription = v
	}
	if v := strings.TrimRight(strings.TrimSpace(site.PublicOrigin), "/"); v != "" {
		out.PublicOrigin = v
	}
	if site.EnableSubdomainRouting {
		out.SubdomainRouting = true
	}
	if v := strings.TrimSpace(site.ChangelogRepo); v != "" {
		out.ChangelogRepo = v
	}
	if v := strings.TrimRight(strings.TrimSpace(site.StudioURL), "/"); v != "" {
		out.StudioURL = v
		out.PingURL = v + "/api/ping"
	}
	if v := strings.TrimRight(strings.TrimSpace(site.FleetURL), "/"); v != "" {
		out.FleetURL = v
	}
	return out
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	local := fs.Bool("local", false, "Run standalone local SQLite mode without Fleet or Pocket ID")
	host := fs.String("host", envOrDefault("BIGBOI_HOST", "127.0.0.1"), "Listen host")
	port := fs.String("port", envOrDefault("BIGBOI_PORT", "7810"), "Studio/MCP HTTP port")
	publicPort := fs.String("public-port", envOrDefault("BIGBOI_PUBLIC_PORT", "4321"), "Local public site preview port (--local)")
	dataDirFlag := fs.String("data-dir", defaultDataDir(), "Data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	dataDir := *dataDirFlag
	mediaDir := envOrDefault("BIGBOI_MEDIA_DIR", filepath.Join(dataDir, "media"))
	outDir := envOrDefault("BIGBOI_PUBLIC_OUT_DIR", filepath.Join(dataDir, "public-dist"))
	cacheDir := filepath.Join(dataDir, "ssg-cache")

	for _, dir := range []string{dataDir, mediaDir, outDir, cacheDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	repo, closeStore, err := openStoreAndRepo(ctx, *local, dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = closeStore() }()

	repairCtx, repairCancel := context.WithTimeout(ctx, 15*time.Second)
	if tsReport, tsErr := ingest.RepairSocialTimestamps(repairCtx, repo); tsErr != nil {
		log.Printf("social timestamp repair warning: %v", tsErr)
	} else if tsReport.PostsRepaired > 0 || tsReport.EventsRepaired > 0 {
		log.Printf("repaired social timestamps: posts=%d events=%d", tsReport.PostsRepaired, tsReport.EventsRepaired)
	}
	repairCancel()

	awsRegion := envOrDefault("AWS_REGION", "us-east-1")
	siteBucket := firstNonEmptyEnv("BIGBOI_SITE_BUCKET", "BIGBOI_PUBLIC_BUCKET")
	mediaBucket := os.Getenv("BIGBOI_MEDIA_BUCKET")
	distID := os.Getenv("BIGBOI_DISTRIBUTION_ID")
	awsDisabled := *local || os.Getenv("BIGBOI_DISABLE_AWS_PUBLISH") == "true"

	var mediaStore media.ObjectStore = media.NewLocalObjectStore(mediaDir)
	if !awsDisabled && mediaBucket != "" && mediaBucket != "UNCONFIGURED" {
		if ms, mErr := media.NewS3ObjectStore(ctx, awsRegion, mediaBucket, mediaDir); mErr == nil {
			mediaStore = ms
		} else {
			log.Printf("s3 media store init warning: %v", mErr)
		}
	}

	posterFetcher := &content.HTTPPosterFetcher{
		TMDBAPIKey: os.Getenv("BIGBOI_TMDB_API_KEY"),
		RAWGAPIKey: os.Getenv("BIGBOI_RAWG_API_KEY"),
		MediaStore: mediaStore,
		Repo:       repo,
	}
	socialMediaEnricher := &ingest.SocialMediaEnricher{
		Repo:           repo,
		MediaStore:     mediaStore,
		BlueskyBaseURL: os.Getenv("BIGBOI_BLUESKY_BASE_URL"),
	}
	obsidianSyncMu := &sync.Mutex{}
	sseBroker := server.NewSSEBroker()

	var s3Sync publish.S3SyncClient
	var cfInv publish.CloudFrontInvalidator
	var appSyncPub publish.AppSyncPublisher
	var fleetEmitter publish.FleetEventEmitter

	if !awsDisabled && siteBucket != "" && siteBucket != "UNCONFIGURED" {
		if c, sErr := publish.NewAWSS3SyncClient(ctx, awsRegion); sErr == nil {
			s3Sync = c
		} else {
			log.Printf("s3 client init warning: %v", sErr)
		}
	}
	if !awsDisabled && distID != "" && distID != "UNCONFIGURED" {
		if c, cErr := publish.NewAWSCloudFrontInvalidator(ctx, awsRegion); cErr == nil {
			cfInv = c
		} else {
			log.Printf("cloudfront client init warning: %v", cErr)
		}
	}
	if !awsDisabled {
		if httpDNS := os.Getenv("BIGBOI_APPSYNC_HTTP_DNS"); httpDNS != "" && httpDNS != "UNCONFIGURED" {
			if p, aErr := publish.NewAWSAppSyncPublisher(ctx, httpDNS, awsRegion); aErr == nil {
				appSyncPub = p
			} else {
				log.Printf("appsync client init warning: %v", aErr)
			}
		}
	}
	fleetAPIURL := strings.TrimSpace(os.Getenv("FLEET_API_URL"))
	if !*local && fleetAPIURL == "" {
		fleetAPIURL = "http://127.0.0.1:7443"
	}
	fleetDomain := ""
	if !*local {
		fleetDomain = detectFleetDomain(ctx, fleetAPIURL)
	}
	baseSiteCfg := baseSiteConfigFromEnv(*local, *host, *port, *publicPort, fleetDomain)

	emitStore := server.NewEventEmitStore(dataDir)
	if !*local && fleetAPIURL != "" {
		fleetEmitter = server.NewFilteringFleetEventEmitter(publish.NewHTTPFleetEventEmitter(fleetAPIURL, ""), emitStore)
	}

	typstRunner := resume.NewCLITypstRunner(os.Getenv("TYPST_BIN"))
	heicConverter := media.NewCLIHEICConverter()

	autoPublishEnabled := envBoolDefault("BIGBOI_AUTO_PUBLISH", true)
	autoPublishOnStartup := envBoolDefault("BIGBOI_AUTO_PUBLISH_ON_STARTUP", true)
	autoPublishDebounce := envDurationDefault("BIGBOI_AUTO_PUBLISH_DEBOUNCE", 10*time.Second)
	autoPublishMaxWait := envDurationDefault("BIGBOI_AUTO_PUBLISH_MAX_WAIT", 30*time.Second)
	watchDebounce := envDurationDefault("BIGBOI_OBSIDIAN_WATCH_DEBOUNCE", 750*time.Millisecond)
	fallbackSyncInterval := envDurationDefault("BIGBOI_OBSIDIAN_SYNC_INTERVAL", 5*time.Minute)

	var (
		initialSyncDone atomic.Bool
		autoPub         *publish.AutoPublisher
		inboxTriager    *vault.InboxTriager
		signalPipeline  *vault.SignalPipeline
	)
	vaultCfgStore := newVaultConfigStore(*local, dataDir)
	vaultManager, err := vault.NewManager(vault.ManagerOptions{
		Store:            vaultCfgStore,
		DataDir:          dataDir,
		EnvLookup:        vaultEnvLookup,
		Debounce:         watchDebounce,
		FallbackInterval: fallbackSyncInterval,
		Logf:             log.Printf,
		OnInboxFiles: func(syncCtx context.Context, eff vault.EffectiveVaultConfig, relPaths []string) {
			if inboxTriager != nil {
				inboxTriager.NotifyInboxChanges(syncCtx, eff, relPaths)
			}
		},
		OnVaultSync: func(syncCtx context.Context, _ vault.EffectiveVaultConfig) {
			if signalPipeline != nil {
				_, _ = signalPipeline.SyncPeopleFromVault(syncCtx)
			}
		},
		OnContentSync: func(syncCtx context.Context, eff vault.EffectiveVaultConfig, changes content.VaultChangeSet) {
			retryNotFound := initialSyncDone.CompareAndSwap(false, true)
			runObsidianSyncPass(
				syncCtx,
				obsidianSyncMu,
				eff.VaultDir,
				eff.DraftsDir,
				eff.MediaDir,
				eff.DocsDir,
				repo,
				mediaStore,
				posterFetcher,
				sseBroker,
				changes,
				retryNotFound,
				func(reason string) {
					if autoPub != nil {
						autoPub.Schedule(reason)
					}
				},
			)
		},
		OnStatusChange: func(st vault.Status) {
			b, _ := json.Marshal(st)
			sseBroker.Publish("vault.status", string(b))
		},
	})
	if err != nil {
		return fmt.Errorf("init vault manager: %w", err)
	}
	if err := vaultManager.Start(ctx); err != nil {
		log.Printf("vault manager initial reload warning: %v", err)
	}
	defer func() { _ = vaultManager.Close() }()

	resolveSiteCfg := func() templates.SiteConfig {
		return mergeSiteConfig(baseSiteCfg, vaultManager)
	}
	siteCfg := resolveSiteCfg()

	pubCfg := publish.Config{
		Repo:           repo,
		OutDir:         outDir,
		CacheDir:       cacheDir,
		SiteBucket:     siteBucket,
		DistributionID: distID,
		SiteConfig:     siteCfg,
		SiteConfigFunc: resolveSiteCfg,
		S3Sync:         s3Sync,
		CloudFront:     cfInv,
		AppSync:        appSyncPub,
		FleetEmitter:   fleetEmitter,
		TypstRunner:    typstRunner,
		MediaStore:     mediaStore,
		HEICConverter:  heicConverter,
	}

	autoPub = publish.NewAutoPublisher(publish.AutoPublishConfig{
		BaseConfig: pubCfg,
		Enabled:    autoPublishEnabled,
		Debounce:   autoPublishDebounce,
		MaxWait:    autoPublishMaxWait,
		OnStateChange: func(status publish.AutoPublishStatus) {
			b, _ := json.Marshal(status)
			sseBroker.Publish("publish.status", string(b))
		},
		OnPublished: func(_ context.Context, outcome publish.Outcome, trigger string) {
			log.Printf("publish completed: trigger=%s uploaded=%d deleted=%d invalidated=%t duration=%dms",
				trigger, outcome.Sync.UploadedFiles, outcome.Sync.DeletedFiles, outcome.Invalidated, outcome.Build.DurationMs)
			b, _ := json.Marshal(outcome)
			sseBroker.Publish("site.published", string(b))
		},
		OnError: func(err error, trigger string) {
			log.Printf("publish error (trigger=%s): %v", trigger, err)
			b, _ := json.Marshal(map[string]string{"error": err.Error(), "trigger": trigger})
			sseBroker.Publish("publish.failed", string(b))
		},
	})
	autoPub.Start(ctx)
	defer autoPub.Stop()
	log.Printf("auto-publish config: enabled=%t startup=%t debounce=%s maxWait=%s watchDebounce=%s fallbackSync=%s",
		autoPublishEnabled, autoPublishOnStartup, autoPublishDebounce, autoPublishMaxWait, watchDebounce, fallbackSyncInterval)
	if shouldScheduleStartupPublish(*local, awsDisabled, autoPublishEnabled, autoPublishOnStartup, s3Sync) {
		autoPub.Schedule("startup")
	}

	effVault := vaultManager.EffectiveConfig()
	log.Printf("personal vault config: enabled=%t source=%s configStore=%s drafts=%t media=%t docs=%t obSync=%t tmdbConfigured=%t",
		effVault.Enabled, effVault.Source, vaultCfgStore.Source(),
		effVault.DraftsDir != "", effVault.MediaDir != "", effVault.DocsDir != "",
		effVault.ObsidianSync.Enabled, strings.TrimSpace(os.Getenv("BIGBOI_TMDB_API_KEY")) != "")

	if *local {
		if _, err := render.NewBuilder(repo).Build(ctx, render.BuildOptions{
			OutDir:        outDir,
			CacheDir:      cacheDir,
			Config:        resolveSiteCfg(),
			TypstRunner:   typstRunner,
			MediaStore:    mediaStore,
			HEICConverter: heicConverter,
		}); err != nil {
			return fmt.Errorf("initial local public build: %w", err)
		}
	}

	sessionSecret := os.Getenv("BIGBOI_SESSION_SECRET")
	if sessionSecret == "" {
		var rnd [32]byte
		_, _ = rand.Read(rnd[:])
		sessionSecret = hex.EncodeToString(rnd[:])
	}

	var (
		assistantClient    *fleetassistant.Client
		resumeAgent        resume.TailorAgent
		fleetEventsFetcher interest.FleetEventsFetcher
	)
	if fleetAPIURL != "" {
		assistantClient = fleetassistant.NewClient(fleetAPIURL, "")
		resumeAgent = resume.NewFleetAssistantTailorAgent(assistantClient, os.Getenv("BIGBOI_RESUME_ASSISTANT_CHANNEL"))
		fleetEventsFetcher = interest.NewHTTPFleetEventsFetcher(fleetAPIURL, "")
	}

	studioBase := strings.TrimRight(siteCfg.StudioURL, "/")
	publicSiteOrigin := siteCfg.PublicOrigin

	interestPoller := &interest.Poller{
		Repo:     repo,
		HostPace: time.Second,
		OnSynced: server.NewInterestSyncEmitter(fleetEmitter),
	}

	referenceEnricher := ingest.NewReferenceEnricher(ingest.EnrichConfig{
		OpenRouterAPIKey:  os.Getenv("BIGBOI_OPENROUTER_API_KEY"),
		OpenRouterBaseURL: os.Getenv("BIGBOI_OPENROUTER_BASE_URL"),
		JevModel:          os.Getenv("BIGBOI_JEV_MODEL"),
		FallbackModel:     os.Getenv("BIGBOI_ENRICH_LLM_MODEL"),
		ZDR:               true,
	})

	triageStore, tsErr := vault.OpenTriageStore(filepath.Join(dataDir, "vault-triage.db"))
	if tsErr != nil {
		return fmt.Errorf("init vault triage store: %w", tsErr)
	}
	defer func() { _ = triageStore.Close() }()

	inboxTriager = vault.NewInboxTriager(vault.TriageOptions{
		Manager:             vaultManager,
		Store:               triageStore,
		OpenRouterAPIKey:    os.Getenv("BIGBOI_OPENROUTER_API_KEY"),
		OpenRouterBaseURL:   os.Getenv("BIGBOI_OPENROUTER_BASE_URL"),
		DefaultJevModel:     os.Getenv("BIGBOI_JEV_MODEL"),
		DefaultExtractModel: os.Getenv("BIGBOI_ENRICH_LLM_MODEL"),
		LookupMediaMetadata: func(mCtx context.Context, title, mediaType string) ([]string, string, string, error) {
			meta := posterFetcher.LookupMetadata(mCtx, title, mediaType)
			return meta.Genres, meta.Title, meta.Source, nil
		},
		SaveReference: func(refCtx context.Context, rawURL, title, notes string, tags []string) (string, error) {
			saved, _, sErr := ingest.SaveAndEnrichReference(refCtx, ingest.ReferenceServiceDeps{
				Repo:     repo,
				Enricher: referenceEnricher,
			}, ingest.SaveReferenceInput{
				URL:        rawURL,
				Title:      title,
				Note:       notes,
				Tags:       tags,
				Visibility: "private",
				Source:     "obsidian",
			})
			if sErr != nil {
				return "", sErr
			}
			b, _ := json.Marshal(saved)
			sseBroker.Publish("reference.updated", string(b))
			return saved.ID, nil
		},
		OnTriageUpdate: func(run vault.TriageRun) {
			b, _ := json.Marshal(run)
			sseBroker.Publish("vault.triage.updated", string(b))
		},
		Logf: log.Printf,
	})
	go func() {
		if tErr := inboxTriager.Run(ctx); tErr != nil {
			log.Printf("inbox triager exited: %v", tErr)
		}
	}()

	signalsStore, ssErr := vault.OpenSignalsStore(filepath.Join(dataDir, "vault-signals.db"))
	if ssErr != nil {
		return fmt.Errorf("init vault signals store: %w", ssErr)
	}
	defer func() { _ = signalsStore.Close() }()

	signalPipeline = vault.NewSignalPipeline(vault.SignalPipelineOptions{
		Manager:           vaultManager,
		Store:             signalsStore,
		OpenRouterAPIKey:  os.Getenv("BIGBOI_OPENROUTER_API_KEY"),
		OpenRouterBaseURL: os.Getenv("BIGBOI_OPENROUTER_BASE_URL"),
		OnSignalUpdate: func(run vault.SignalRun) {
			b, _ := json.Marshal(run)
			sseBroker.Publish("vault.signals.updated", string(b))
		},
		OnWikiHandoff: func(hCtx context.Context, cluster vault.SignalCluster, summary string, topics []string) {
			if fleetEmitter == nil {
				return
			}
			_ = fleetEmitter.Emit(hCtx, publish.FleetEventEnvelope{
				SchemaVersion: publish.FleetEventSchemaVersion,
				Type:          "bigboi.vault.wiki.handoff",
				Kind:          "custom",
				Source:        "big-boi",
				Subject:       cluster.ClusterKey,
				ChannelHint:   "inbox",
				Severity:      "info",
				Title:         "Technical note routed for Agent Wiki",
				Summary:       summary,
				Visibility:    "private",
				DedupeKey:     "wiki-handoff-" + cluster.ClusterKey,
				Payload: map[string]any{
					"channel":      cluster.Channel,
					"channel_hint": "inbox",
					"topics":       topics,
				},
			})
		},
		Logf: log.Printf,
	})
	go func() {
		if sErr := signalPipeline.Run(ctx); sErr != nil {
			log.Printf("signal pipeline exited: %v", sErr)
		}
	}()
	if !*local && fleetAPIURL != "" {
		fleetSignalConsumer := vault.NewFleetRawEventConsumer(fleetAPIURL, "", signalPipeline, log.Printf)
		go func() {
			if cErr := fleetSignalConsumer.Run(ctx); cErr != nil {
				log.Printf("fleet raw event consumer exited: %v", cErr)
			}
		}()
	}

	googleClientID := os.Getenv("BIGBOI_GOOGLE_CLIENT_ID")
	googleClientSecret := os.Getenv("BIGBOI_GOOGLE_CLIENT_SECRET")
	googleRedirectURI := cleanEnvURL("BIGBOI_GOOGLE_REDIRECT_URI")
	if googleRedirectURI == "" && studioBase != "" {
		googleRedirectURI = studioBase + "/api/integrations/gsuite/oauth/callback"
	}
	googlePubSubTopic := strings.TrimSpace(os.Getenv("BIGBOI_GOOGLE_PUBSUB_TOPIC"))
	googlePubSubAudience := strings.TrimSpace(os.Getenv("BIGBOI_GOOGLE_PUBSUB_AUDIENCE"))
	googlePubSubServiceAccount := strings.TrimSpace(os.Getenv("BIGBOI_GOOGLE_PUBSUB_SERVICE_ACCOUNT"))
	gsuiteWebhookSecret := strings.TrimSpace(os.Getenv("BIGBOI_GSUITE_WEBHOOK_SECRET"))
	googleMapsAPIKey := firstNonEmptyEnv("BIGBOI_GOOGLE_MAPS_API_KEY", "GOOGLE_MAPS_API_KEY")
	googleMapsMCPURL := os.Getenv("BIGBOI_GOOGLE_MAPS_MCP_URL")
	googleFlightsMCPBin := firstNonEmptyEnv("BIGBOI_GOOGLE_FLIGHTS_MCP_BIN", "FLI_MCP_BIN")
	githubClientID := os.Getenv("BIGBOI_GITHUB_CLIENT_ID")
	githubClientSecret := os.Getenv("BIGBOI_GITHUB_CLIENT_SECRET")
	githubRedirectURI := cleanEnvURL("BIGBOI_GITHUB_REDIRECT_URI")
	if githubRedirectURI == "" && studioBase != "" {
		githubRedirectURI = studioBase + "/api/integrations/github/oauth/callback"
	}
	xRedirectURI := cleanEnvURL("BIGBOI_X_REDIRECT_URI")
	if xRedirectURI == "" && studioBase != "" {
		xRedirectURI = studioBase + "/api/events/x/oauth/callback"
	}
	// Fleet Core Edge identity JWTs (verified offline via FLEET_IDENTITY_PUBKEY or via Fleet daemon JWKS).
	jwksURL := cleanEnvURL("FLEET_AUTH_JWKS_URL")
	if jwksURL == "" && fleetAPIURL != "" {
		jwksURL = strings.TrimRight(fleetAPIURL, "/") + "/v1/auth/jwks"
	}
	githubToken := os.Getenv("BIGBOI_GITHUB_TOKEN")
	githubWebhookSecret := os.Getenv("BIGBOI_GITHUB_WEBHOOK_SECRET")
	githubUsername := os.Getenv("BIGBOI_GITHUB_USERNAME")
	doorDashToken := os.Getenv("BIGBOI_DOORDASH_TOKEN")
	doorDashMCPURL := os.Getenv("BIGBOI_DOORDASH_MCP_URL")
	doorDashCLIBin := firstNonEmptyEnv("BIGBOI_DD_CLI_BIN", "DD_CLI_BIN")
	doorDashBridgeSocket := firstNonEmptyEnv("BIGBOI_DOORDASH_BRIDGE_SOCKET", "DD_CLI_BRIDGE_SOCKET")
	doorDashMCPEntry := os.Getenv("BIGBOI_DOORDASH_MCP_ENTRY")
	doorDashTokenFile := firstNonEmptyEnv("BIGBOI_DOORDASH_TOKEN_FILE", "DD_CLI_TOKEN_FILE")
	imessageDBPath := os.Getenv("BIGBOI_IMESSAGE_DB_PATH")
	imessageCLIBin := os.Getenv("BIGBOI_IMESSAGE_CLI_BIN")
	signalCLIBin := os.Getenv("BIGBOI_SIGNAL_CLI_BIN")
	signalConfigDir := os.Getenv("BIGBOI_SIGNAL_CONFIG_DIR")
	signalRPCURL := os.Getenv("BIGBOI_SIGNAL_RPC_URL")
	signalRPCSocket := os.Getenv("BIGBOI_SIGNAL_RPC_SOCKET")
	signalAccount := os.Getenv("BIGBOI_SIGNAL_ACCOUNT")

	integrationsStore := integrations.NewStore(dataDir, sessionSecret, integrations.EnvDefaults{
		GoogleClientID:             googleClientID,
		GoogleClientSecret:         googleClientSecret,
		GoogleRedirectURI:          googleRedirectURI,
		GooglePubSubTopic:          googlePubSubTopic,
		GooglePubSubAudience:       googlePubSubAudience,
		GooglePubSubServiceAccount: googlePubSubServiceAccount,
		GSuiteWebhookSecret:        gsuiteWebhookSecret,
		GoogleMapsAPIKey:           googleMapsAPIKey,
		GoogleMapsMCPURL:           googleMapsMCPURL,
		GoogleFlightsMCPBin:        googleFlightsMCPBin,
		GitHubClientID:             githubClientID,
		GitHubClientSecret:         githubClientSecret,
		GitHubRedirectURI:          githubRedirectURI,
		GitHubToken:                githubToken,
		GitHubWebhookSecret:        githubWebhookSecret,
		GitHubUsername:             githubUsername,
		DoorDashToken:              doorDashToken,
		DoorDashMCPURL:             doorDashMCPURL,
		DoorDashCLIBin:             doorDashCLIBin,
		DoorDashBridgeSocket:       doorDashBridgeSocket,
		DoorDashMCPEntry:           doorDashMCPEntry,
		DoorDashTokenFile:          doorDashTokenFile,
		IMessageDBPath:             imessageDBPath,
		IMessageCLIBin:             imessageCLIBin,
		SignalCLIBin:               signalCLIBin,
		SignalConfigDir:            signalConfigDir,
		SignalRPCURL:               signalRPCURL,
		SignalRPCSocket:            signalRPCSocket,
		SignalAccount:              signalAccount,
		FleetAPIURL:                fleetAPIURL,
	})
	gsuiteClient := integrations.NewGSuiteClient(integrationsStore, sessionSecret, nil)
	gsuiteClient.StartWatchSupervisor(ctx)
	defer func() { _ = gsuiteClient.Close() }()
	imessageClient := integrations.NewIMessageClient(integrationsStore)
	defer func() { _ = imessageClient.Close() }()
	signalHistory, sigHistErr := integrations.OpenSignalHistoryStore(filepath.Join(dataDir, "signal.db"))
	if sigHistErr != nil {
		log.Printf("signal history store warning: %v", sigHistErr)
	}
	signalClient := integrations.NewSignalClient(integrationsStore, signalHistory, dataDir, nil)
	signalClient.Start(ctx)
	defer func() { _ = signalClient.Close() }()
	gmessagesHistory, gmHistErr := integrations.OpenGMessagesHistoryStore(filepath.Join(dataDir, "gmessages.db"))
	if gmHistErr != nil {
		log.Printf("gmessages history store warning: %v", gmHistErr)
	}
	gmessagesClient := integrations.NewGMessagesClient(integrationsStore, gmessagesHistory, dataDir)
	gmessagesClient.Start(ctx)
	defer func() { _ = gmessagesClient.Close() }()

	devBypass := *local || os.Getenv("BIGBOI_DEV_BYPASS_AUTH") == "true"
	liveInterestSyncer := server.NewLiveInterestSyncer(
		repo,
		pubCfg.S3Sync,
		pubCfg.SiteBucket,
		func() string { return publicSiteOrigin },
		pubCfg.AppSync,
	)
	handler := server.NewHandler(server.Config{
		Repo: repo,
		Auth: auth.Config{
			JWKSURL:        jwksURL,
			IdentityPubKey: os.Getenv("FLEET_IDENTITY_PUBKEY"),
			ExpectedIssuer: envOrDefault("FLEET_AUTH_ISSUER", auth.IdentityIssuer),
			SessionSecret:  sessionSecret,
			DevBypassAuth:  devBypass,
			AllowedEmails:  splitCSVEnv("BIGBOI_ALLOWED_EMAILS"),
			AllowedSubs:    splitCSVEnv("BIGBOI_ALLOWED_SUBS"),
		},
		IngestWebhookSecret:        strings.TrimSpace(os.Getenv("BIGBOI_INGEST_WEBHOOK_SECRET")),
		ObsidianVaultDir:           effVault.VaultDir,
		ObsidianDraftsDir:          effVault.DraftsDir,
		ObsidianArchiveDir:         effVault.ArchiveDir,
		ObsidianMediaDir:           effVault.MediaDir,
		ObsidianDocsDir:            effVault.DocsDir,
		VaultManager:               vaultManager,
		InboxTriager:               inboxTriager,
		SignalPipeline:             signalPipeline,
		DataDir:                    dataDir,
		MediaDir:                   mediaDir,
		MediaStore:                 mediaStore,
		HEICConverter:              heicConverter,
		PosterFetcher:              posterFetcher,
		SocialMediaEnricher:        socialMediaEnricher,
		ReferenceEnricher:          referenceEnricher,
		SyncMutex:                  obsidianSyncMu,
		SSEBroker:                  sseBroker,
		FleetUIURL:                 siteCfg.FleetURL,
		StudioURL:                  siteCfg.StudioURL,
		DetectedFleetDomain:        fleetDomain,
		AllowedOrigins:             splitCSVEnv("BIGBOI_ALLOWED_ORIGINS"),
		BaseSiteConfig:             baseSiteCfg,
		BlueskyHandle:              os.Getenv("BIGBOI_BLUESKY_HANDLE"),
		BlueskyBaseURL:             os.Getenv("BIGBOI_BLUESKY_BASE_URL"),
		XHandle:                    os.Getenv("BIGBOI_X_HANDLE"),
		XUserID:                    os.Getenv("BIGBOI_X_USER_ID"),
		XAPIBaseURL:                os.Getenv("BIGBOI_X_API_BASE_URL"),
		XAuthorizeURL:              os.Getenv("BIGBOI_X_AUTHORIZE_URL"),
		XBearerToken:               os.Getenv("BIGBOI_X_BEARER_TOKEN"),
		XClientID:                  os.Getenv("BIGBOI_X_CLIENT_ID"),
		XClientSecret:              os.Getenv("BIGBOI_X_CLIENT_SECRET"),
		XRedirectURI:               xRedirectURI,
		XTokenStore:                ingest.NewXOAuth2TokenStore(dataDir),
		XUserCache:                 ingest.NewXUserCache(dataDir),
		PublishConfig:              pubCfg,
		AutoPublisher:              autoPub,
		FleetEmitter:               fleetEmitter,
		EventEmitStore:             emitStore,
		TypstRunner:                typstRunner,
		FleetAssistant:             assistantClient,
		ResumeAgent:                resumeAgent,
		InterestPoller:             interestPoller,
		FleetEventsFetcher:         fleetEventsFetcher,
		LiveInterestSyncer:         liveInterestSyncer,
		PublicSiteOrigin:           publicSiteOrigin,
		GoogleClientID:             googleClientID,
		GoogleClientSecret:         googleClientSecret,
		GoogleRedirectURI:          googleRedirectURI,
		GooglePubSubTopic:          googlePubSubTopic,
		GooglePubSubAudience:       googlePubSubAudience,
		GooglePubSubServiceAccount: googlePubSubServiceAccount,
		GSuiteWebhookSecret:        gsuiteWebhookSecret,
		GoogleMapsAPIKey:           googleMapsAPIKey,
		GoogleMapsMCPURL:           googleMapsMCPURL,
		GoogleFlightsMCPBin:        googleFlightsMCPBin,
		GitHubClientID:             githubClientID,
		GitHubClientSecret:         githubClientSecret,
		GitHubRedirectURI:          githubRedirectURI,
		GitHubToken:                githubToken,
		GitHubWebhookSecret:        githubWebhookSecret,
		GitHubUsername:             githubUsername,
		DoorDashToken:              doorDashToken,
		DoorDashMCPURL:             doorDashMCPURL,
		DoorDashCLIBin:             doorDashCLIBin,
		DoorDashBridgeSocket:       doorDashBridgeSocket,
		DoorDashMCPEntry:           doorDashMCPEntry,
		DoorDashTokenFile:          doorDashTokenFile,
		IMessageDBPath:             imessageDBPath,
		IMessageCLIBin:             imessageCLIBin,
		SignalCLIBin:               signalCLIBin,
		SignalConfigDir:            signalConfigDir,
		SignalRPCURL:               signalRPCURL,
		SignalRPCSocket:            signalRPCSocket,
		SignalAccount:              signalAccount,
		FleetAPIURL:                fleetAPIURL,
		IntegrationsStore:          integrationsStore,
		GSuiteClient:               gsuiteClient,
		IMessageClient:             imessageClient,
		SignalClient:               signalClient,
		GMessagesClient:            gmessagesClient,
	})

	var wg sync.WaitGroup
	errCh := make(chan error, 2)

	if !*local && strings.TrimSpace(googleFlightsMCPBin) == "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bootCtx, bootCancel := context.WithTimeout(ctx, 3*time.Minute)
			defer bootCancel()
			if err := gsuiteClient.EnsureFlightsRuntime(bootCtx); err != nil {
				log.Printf("managed fli-mcp bootstrap warning: %v", err)
			}
		}()
	}

	if os.Getenv("BIGBOI_DISABLE_INTEREST_POLLER") != "true" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runInterestPollerLoop(ctx, repo, interestPoller, sseBroker, func() {
				if liveInterestSyncer != nil {
					liveInterestSyncer.Schedule()
				}
			})
		}()
	}

	if os.Getenv("BIGBOI_DISABLE_SOCIAL_MEDIA_SYNC") != "true" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			syncCtx, syncCancel := context.WithTimeout(ctx, 2*time.Minute)
			defer syncCancel()
			report, sErr := socialMediaEnricher.BackfillSocialPostMedia(syncCtx)
			if sErr != nil {
				log.Printf("social media startup backfill warning: %v", sErr)
				return
			}
			if report.Checked > 0 || report.Enriched > 0 || report.Failed > 0 {
				log.Printf("social media startup backfill: checked=%d enriched=%d noMedia=%d failed=%d",
					report.Checked, report.Enriched, report.NoMedia, report.Failed)
			}
			metaReport, mErr := socialMediaEnricher.BackfillSocialMetadata(syncCtx, 6*time.Hour)
			if mErr != nil {
				log.Printf("social metadata startup backfill warning: %v", mErr)
			} else if metaReport.Checked > 0 || metaReport.Updated > 0 || metaReport.Failed > 0 {
				log.Printf("social metadata startup backfill: checked=%d updated=%d failed=%d",
					metaReport.Checked, metaReport.Updated, metaReport.Failed)
			}
			if report.Enriched > 0 || metaReport.Updated > 0 {
				sseBroker.Publish("post.updated", "{}")
				if *local {
					if _, bErr := render.NewBuilder(repo).Build(ctx, render.BuildOptions{
						OutDir:        outDir,
						CacheDir:      cacheDir,
						Config:        resolveSiteCfg(),
						TypstRunner:   typstRunner,
						MediaStore:    mediaStore,
						HEICConverter: heicConverter,
					}); bErr != nil {
						log.Printf("local rebuild after social media backfill warning: %v", bErr)
					}
				} else if report.Enriched > 0 {
					autoPub.Schedule("social.media_backfilled")
				} else {
					autoPub.Schedule("social.meta_backfilled")
				}
			}
		}()
	}

	studioAddr := *host + ":" + *port
	studioSrv := &http.Server{
		Addr:              studioAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		log.Printf("big-boi studio+mcp listening on http://%s (local=%v)", studioAddr, *local)
		if err := studioSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	var publicSrv *http.Server
	if *local {
		pubAddr := *host + ":" + *publicPort
		publicSrv = &http.Server{
			Addr:              pubAddr,
			Handler:           localStaticPreviewHandler(outDir),
			ReadHeaderTimeout: 10 * time.Second,
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			log.Printf("big-boi local public site preview listening on http://%s", pubAddr)
			if err := publicSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}()
	}

	select {
	case <-ctx.Done():
	case srvErr := <-errCh:
		cancel()
		return srvErr
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	_ = studioSrv.Shutdown(shutdownCtx)
	if publicSrv != nil {
		_ = publicSrv.Shutdown(shutdownCtx)
	}
	wg.Wait()
	autoPub.Stop()
	return nil
}

func localStaticPreviewHandler(outDir string) http.Handler {
	root := filepath.Clean(outDir)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqPath := r.URL.Path
		if reqPath == "" {
			reqPath = "/"
		}
		clean := filepath.Clean(filepath.FromSlash(strings.TrimPrefix(reqPath, "/")))
		candidates := []string{
			filepath.Join(root, clean),
			filepath.Join(root, clean, "index.html"),
		}
		if reqPath == "/" {
			candidates = []string{filepath.Join(root, "index.html")}
		}
		for _, cand := range candidates {
			if cand != root && !strings.HasPrefix(cand, root+string(os.PathSeparator)) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			info, err := os.Stat(cand)
			if err == nil && !info.IsDir() {
				http.ServeFile(w, r, cand)
				return
			}
		}
		notFound := filepath.Join(root, "404.html")
		if raw, err := os.ReadFile(notFound); err == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write(raw)
			return
		}
		http.NotFound(w, r)
	})
}

func runBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	local := fs.Bool("local", true, "Use local SQLite store")
	outDir := fs.String("out", "./dist-site", "Output directory")
	dataDir := fs.String("data-dir", defaultDataDir(), "Data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	repo, closeStore, err := openStoreAndRepo(ctx, *local, *dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = closeStore() }()

	cfgStore := newVaultConfigStore(*local, *dataDir)
	loadedCfg, _ := cfgStore.Load(ctx)
	fleetDomain := ""
	if !*local {
		fleetDomain = detectFleetDomain(ctx, strings.TrimSpace(os.Getenv("FLEET_API_URL")))
	}
	baseSiteCfg := baseSiteConfigFromEnv(*local, "127.0.0.1", "7810", "4321", fleetDomain)
	report, err := render.NewBuilder(repo).Build(ctx, render.BuildOptions{
		OutDir:        *outDir,
		Config:        mergeSiteSettingsStruct(baseSiteCfg, loadedCfg.Site),
		HEICConverter: media.NewCLIHEICConverter(),
	})
	if err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(raw))
	return nil
}

func runMigrate(args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	from := fs.String("from", "", "Path to legacy bigboi.db")
	local := fs.Bool("local", false, "Migrate into local standalone SQLite store instead of Fleet Plugin Store")
	dataDir := fs.String("data-dir", defaultDataDir(), "Data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*from) == "" {
		return errors.New("--from <legacy-bigboi.db> is required")
	}
	ctx := context.Background()
	repo, closeStore, err := openStoreAndRepo(ctx, *local, *dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = closeStore() }()

	summary, err := migrate.MigrateLegacySQLite(ctx, *from, repo)
	if err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(summary, "", "  ")
	fmt.Println(string(raw))
	return nil
}

func runImportInstagram(args []string) error {
	fs := flag.NewFlagSet("import-instagram", flag.ContinueOnError)
	bundleDir := fs.String("bundle", "", "Path to Instagram export bundle directory containing manifest.json")
	zipPath := fs.String("zip", "", "Path to Meta Instagram data download .zip archive")
	local := fs.Bool("local", false, "Import into local standalone SQLite store instead of Fleet Plugin Store")
	dataDir := fs.String("data-dir", defaultDataDir(), "Data directory")
	mediaDir := fs.String("media-dir", "", "Destination media directory (defaults to <data-dir>/media)")
	postsDir := fs.String("posts-dir", "", "Optional Obsidian posts directory for synced MDX copies")
	embedStatus := fs.String("embed-status", "deactivated", "Embed status assigned to imported posts")
	includeReels := fs.Bool("include-reels", true, "Import reels from reels.json when importing --zip")
	publish := fs.Bool("publish", true, "Publish imported posts and media publicly")
	extractPosters := fs.Bool("extract-posters", true, "Extract JPEG poster frames for video-first posts and reels via ffmpeg")
	dryRun := fs.Bool("dry-run", false, "Preview counts without writing files or database records")
	if err := fs.Parse(args); err != nil {
		return err
	}
	hasBundle := strings.TrimSpace(*bundleDir) != ""
	hasZip := strings.TrimSpace(*zipPath) != ""
	if hasBundle == hasZip {
		return errors.New("provide exactly one of --zip <archive.zip> or --bundle <export-bundle-dir>")
	}

	destMedia := strings.TrimSpace(*mediaDir)
	if destMedia == "" {
		destMedia = filepath.Join(*dataDir, "media")
	}
	destPosts := strings.TrimSpace(*postsDir)
	if destPosts == "" && hasBundle {
		destPosts = strings.TrimSpace(os.Getenv("BIGBOI_OBSIDIAN_POSTS_DIR"))
	}

	ctx := context.Background()
	var (
		repo       *store.Repository
		closeStore func() error
		mediaStore media.ObjectStore
	)
	if !*dryRun {
		var err error
		repo, closeStore, err = openStoreAndRepo(ctx, *local, *dataDir)
		if err != nil {
			return err
		}
		defer func() { _ = closeStore() }()

		mediaStore = media.NewLocalObjectStore(destMedia)
		awsRegion := envOrDefault("AWS_REGION", "us-east-1")
		mediaBucket := os.Getenv("BIGBOI_MEDIA_BUCKET")
		awsDisabled := *local || os.Getenv("BIGBOI_DISABLE_AWS_PUBLISH") == "true"
		if !awsDisabled && mediaBucket != "" && mediaBucket != "UNCONFIGURED" {
			ms, mErr := media.NewS3ObjectStore(ctx, awsRegion, mediaBucket, destMedia)
			if mErr != nil {
				return fmt.Errorf("init s3 media store: %w", mErr)
			}
			mediaStore = ms
		}
	}

	opts := migrate.InstagramImportOptions{
		Repo:                repo,
		BundleDir:           *bundleDir,
		ZipPath:             *zipPath,
		MediaDir:            destMedia,
		MediaStore:          mediaStore,
		ObsidianPostsDir:    destPosts,
		EmbedStatus:         *embedStatus,
		DefaultPublished:    publish,
		IncludeReels:        *includeReels,
		ExtractVideoPosters: *extractPosters,
		DryRun:              *dryRun,
	}

	var (
		summary migrate.InstagramImportSummary
		err     error
	)
	if hasZip {
		summary, err = migrate.ImportInstagramZip(ctx, opts)
	} else {
		summary, err = migrate.ImportInstagramBundle(ctx, opts)
	}
	if err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(summary, "", "  ")
	fmt.Println(string(raw))
	return nil
}

func runDoctor(_ []string) error {
	typstBin := resume.ResolveTypstBin(os.Getenv("TYPST_BIN"))
	typstVer := "missing"
	if path, err := exec.LookPath(typstBin); err == nil {
		if out, rErr := exec.Command(path, "--version").CombinedOutput(); rErr == nil {
			typstVer = strings.TrimSpace(string(out))
		} else {
			typstVer = path
		}
	}

	docCtx, docCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer docCancel()

	fleetURL := envOrDefault("FLEET_API_URL", "http://127.0.0.1:7443")
	_ = detectFleetDomain(docCtx, fleetURL)
	jwksURL := cleanEnvURL("FLEET_AUTH_JWKS_URL")
	if jwksURL == "" && fleetURL != "" {
		jwksURL = strings.TrimRight(fleetURL, "/") + "/v1/auth/jwks"
	}
	port := envOrDefault("BIGBOI_PORT", "7810")
	siteBucket := firstNonEmptyEnv("BIGBOI_SITE_BUCKET", "BIGBOI_PUBLIC_BUCKET")
	if siteBucket == "" {
		siteBucket = "UNCONFIGURED"
	}
	mediaBucket := envOrDefault("BIGBOI_MEDIA_BUCKET", "UNCONFIGURED")
	distID := envOrDefault("BIGBOI_DISTRIBUTION_ID", "UNCONFIGURED")

	fleetStatus := checkFleetHTTP(docCtx, strings.TrimRight(fleetURL, "/")+"/v1/plugins/big-boi/store/collections")
	jwksStatus := "unconfigured"
	if jwksURL != "" {
		jwksStatus = checkFleetHTTP(docCtx, jwksURL)
	}
	localStatus := checkHTTP("http://127.0.0.1:" + port + "/healthz")

	heicKind, heicPath := media.ResolveHEICConverter()
	heicStatus := "missing (install sips, heif-convert, magick, or ffmpeg)"
	if heicKind != "" && heicPath != "" {
		heicStatus = heicKind + " (" + heicPath + ")"
	}

	fmt.Printf("[%s] typst: %s\n", okWarn(typstVer != "missing"), typstVer)
	fmt.Printf("[%s] heic converter: %s\n", okWarn(heicKind != ""), heicStatus)
	fmt.Printf("[%s] public stack: bucket=%s media=%s distribution=%s\n", okWarn(siteBucket != "UNCONFIGURED" && distID != "UNCONFIGURED"), siteBucket, mediaBucket, distID)
	fmt.Printf("[%s] fleet plugin store (%s): %s\n", okWarn(fleetStatus == "HTTP 200" || fleetStatus == "HTTP 401"), fleetURL, fleetStatus)
	fmt.Printf("[%s] fleet auth jwks (%s): %s\n", okWarn(jwksStatus == "HTTP 200"), cmpOr(jwksURL, "UNCONFIGURED"), jwksStatus)
	fmt.Printf("[%s] local daemon (127.0.0.1:%s): %s\n", okWarn(localStatus == "HTTP 200"), port, localStatus)

	cfgStore := newVaultConfigStore(strings.TrimSpace(os.Getenv("FLEET_API_URL")) == "" && strings.TrimSpace(os.Getenv("FLEET_PLUGIN_CONFIG_PATH")) == "", defaultDataDir())
	loadedCfg, cfgErr := cfgStore.Load(docCtx)
	effVault := vault.ResolveEffective(loadedCfg, vaultEnvLookup)
	vaultDetail := fmt.Sprintf("enabled=%t source=%s path=%q", effVault.Enabled, effVault.Source, effVault.VaultDir)
	if cfgErr != nil {
		vaultDetail += " loadErr=" + cfgErr.Error()
	}
	fmt.Printf("[%s] personal vault (%s): %s\n", okWarn(!effVault.Enabled || effVault.VaultDir != ""), cfgStore.Source(), vaultDetail)
	obPath := vault.FindOBBinary(effVault.ObsidianSync.OBBin)
	fmt.Printf("[%s] ob cli: %s\n", okWarn(!effVault.ObsidianSync.Enabled || obPath != ""), cmpOr(obPath, "not found"))
	return nil
}

func cmpOr(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}

func checkFleetHTTP(ctx context.Context, target string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err.Error()
	}
	if tok := resolveFleetAdminToken(); tok != "" {
		req.Header.Set("X-Fleet-Admin-Token", tok)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	fleethttp.AttachLoopbackEdgeHeaders(req, "")
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return err.Error()
	}
	_ = resp.Body.Close()
	return fmt.Sprintf("HTTP %d", resp.StatusCode)
}

func checkHTTP(target string) string {
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(target)
	if err != nil {
		return err.Error()
	}
	_ = resp.Body.Close()
	return fmt.Sprintf("HTTP %d", resp.StatusCode)
}

func okWarn(ok bool) string {
	if ok {
		return "ok"
	}
	return "warn"
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBoolDefault(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch v {
	case "true", "1", "yes":
		return true
	case "false", "0", "no":
		return false
	default:
		return fallback
	}
}

func envDurationDefault(key string, fallback time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func firstNonEmptyEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func newVaultConfigStore(local bool, dataDir string) vault.ConfigStore {
	fleetAPIURL := strings.TrimSpace(os.Getenv("FLEET_API_URL"))
	if !local && fleetAPIURL == "" {
		fleetAPIURL = "http://127.0.0.1:7443"
	}
	if fleetAPIURL != "" {
		return vault.NewFleetConfigStore(fleetAPIURL, "big-boi", "", os.Getenv("FLEET_PLUGIN_CONFIG_PATH"))
	}
	return vault.NewLocalConfigStore(filepath.Join(dataDir, "plugin-config.json"))
}

func vaultEnvLookup(key string) string {
	if key == "BIGBOI_OBSIDIAN_DRAFTS_DIR" {
		return firstNonEmptyEnv("BIGBOI_OBSIDIAN_DRAFTS_DIR", "BIGBOI_OBSIDIAN_POSTS_DIR")
	}
	return os.Getenv(key)
}

func runObsidianSyncPass(
	ctx context.Context,
	mu *sync.Mutex,
	vaultRoot, draftsDir, mediaVaultDir, docsDir string,
	repo *store.Repository,
	mediaStore media.ObjectStore,
	posterFetcher content.PosterFetcher,
	broker *server.SSEBroker,
	changes content.VaultChangeSet,
	retryNotFound bool,
	onPublicChange func(reason string),
) {
	if draftsDir == "" && mediaVaultDir == "" && docsDir == "" {
		return
	}
	mu.Lock()
	defer mu.Unlock()

	publicChanged := false

	if (changes.Full || changes.Drafts) && draftsDir != "" {
		if draftsRes, err := content.SyncObsidianDraftsFolder(ctx, draftsDir, repo); err != nil {
			log.Printf("obsidian drafts sync warning: %v", err)
		} else if (draftsRes.Synced > 0 || draftsRes.Deleted > 0) && broker != nil {
			broker.Publish("post.updated", "{}")
		}
	}

	if (changes.Full || changes.Media) && mediaVaultDir != "" {
		if mediaRes, err := content.SyncObsidianMediaFolderWithOptions(
			ctx,
			mediaVaultDir,
			repo,
			mediaStore,
			posterFetcher,
			content.MediaSyncOptions{RetryNotFound: retryNotFound},
		); err != nil {
			log.Printf("obsidian media sync warning: %v", err)
		} else if mediaRes.Synced > 0 || mediaRes.Deleted > 0 || mediaRes.PostersLoaded > 0 {
			log.Printf("obsidian media sync: synced=%d posters=%d deleted=%d skipped=%d retryNotFound=%t",
				mediaRes.Synced, mediaRes.PostersLoaded, mediaRes.Deleted, mediaRes.Skipped, retryNotFound)
			if broker != nil {
				broker.Publish("media.updated", "{}")
			}
			publicChanged = true
		}
	}

	if (changes.Full || changes.Docs) && docsDir != "" {
		if docsRes, _, err := content.SyncObsidianDocsFolderWithResult(ctx, docsDir, repo, ""); err != nil {
			log.Printf("obsidian docs sync warning: %v", err)
		} else if docsRes.Synced > 0 || docsRes.Deleted > 0 {
			log.Printf("obsidian docs sync: synced=%d deleted=%d skipped=%d total=%d",
				docsRes.Synced, docsRes.Deleted, docsRes.Skipped, docsRes.Total)
			if broker != nil {
				broker.Publish("doc.updated", "{}")
			}
			publicChanged = true
		}
	}

	if (changes.Full || changes.Drafts || changes.Docs || changes.Attachments) && (draftsDir != "" || docsDir != "" || vaultRoot != "") {
		attRes, aErr := content.SyncObsidianAttachmentsWithOptions(ctx, content.AttachmentSyncOptions{
			VaultRoot: vaultRoot,
			PostsDir:  draftsDir,
			DocsDir:   docsDir,
		}, repo, mediaStore)
		if aErr != nil {
			log.Printf("obsidian attachments sync warning: %v", aErr)
		} else {
			if attRes.Uploaded > 0 || attRes.Promoted > 0 || attRes.RewrittenPosts > 0 || attRes.RewrittenDocs > 0 {
				log.Printf("obsidian attachments sync: uploaded=%d promoted=%d rewrittenPosts=%d rewrittenDocs=%d publicChanged=%t",
					attRes.Uploaded, attRes.Promoted, attRes.RewrittenPosts, attRes.RewrittenDocs, attRes.PublicChanged)
			}
			if broker != nil {
				if attRes.Uploaded > 0 || attRes.Promoted > 0 {
					broker.Publish("artifact.updated", "{}")
				}
				if attRes.RewrittenPosts > 0 {
					broker.Publish("post.updated", "{}")
				}
				if attRes.RewrittenDocs > 0 {
					broker.Publish("doc.updated", "{}")
				}
			}
			if attRes.PublicChanged {
				publicChanged = true
			}
		}
	}

	if publicChanged && onPublicChange != nil {
		onPublicChange("obsidian.vault_changed")
	}
}

func shouldScheduleStartupPublish(local, awsDisabled, autoPublishEnabled, autoPublishOnStartup bool, s3Sync publish.S3SyncClient) bool {
	return !local && !awsDisabled && autoPublishEnabled && autoPublishOnStartup && s3Sync != nil
}

func runInterestPollerLoop(
	ctx context.Context,
	repo *store.Repository,
	poller *interest.Poller,
	broker *server.SSEBroker,
	onChanged func(),
) {
	startupTimer := time.NewTimer(5 * time.Second)
	select {
	case <-ctx.Done():
		startupTimer.Stop()
		return
	case <-startupTimer.C:
	}

	runPass := func(pollExternal bool) {
		passCtx, cancel := context.WithTimeout(ctx, 1*time.Minute)
		defer cancel()

		changed := false
		if pollExternal && poller != nil {
			res, err := poller.PollAll(passCtx)
			if err != nil {
				log.Printf("interest feed poll warning: %v", err)
			} else if res.Changed {
				changed = true
			}
		}
		if changed {
			if broker != nil {
				broker.Publish("interest.updated", `{"ok":true}`)
			}
			if onChanged != nil {
				onChanged()
			}
		}
	}

	runPass(true)
	lastPoll := time.Now()

	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cfg, err := repo.GetInterestConfig(ctx)
			intervalMin := 15
			if err == nil && cfg.PollIntervalMinutes >= 5 {
				intervalMin = cfg.PollIntervalMinutes
			}
			if time.Since(lastPoll) >= time.Duration(intervalMin)*time.Minute {
				runPass(true)
				lastPoll = time.Now()
			}
		}
	}
}

func splitCSVEnv(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
