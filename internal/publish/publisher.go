// Package publish handles incremental SSG builds, S3 diff sync, CloudFront invalidation, AppSync, and Fleet events.
package publish

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/interest"
	"github.com/bdatdo0601/big-boi/internal/media"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/render"
	"github.com/bdatdo0601/big-boi/internal/render/templates"
	"github.com/bdatdo0601/big-boi/internal/resume"
	"github.com/bdatdo0601/big-boi/internal/store"
)

// SiteSyncResult reports S3 diff sync counts and changed URL paths.
type SiteSyncResult struct {
	UploadedFiles int      `json:"uploadedFiles"`
	DeletedFiles  int      `json:"deletedFiles"`
	SkippedFiles  int      `json:"skippedFiles"`
	ChangedPaths  []string `json:"changedPaths"`
}

// S3SyncClient syncs a local built directory to an S3 bucket.
type S3SyncClient interface {
	SyncDirectory(ctx context.Context, localDir, bucketName string) (SiteSyncResult, error)
}

// CloudFrontInvalidator invalidates cached paths on CloudFront.
type CloudFrontInvalidator interface {
	Invalidate(ctx context.Context, distributionID string, paths []string) error
}

// LiveObjectPutter uploads single small public feed JSON objects directly to S3.
type LiveObjectPutter interface {
	PutObject(ctx context.Context, bucketName, key, contentType, cacheControl string, data []byte) error
}

// SyncLivePublicEvents rebuilds paginated data/events/page-N.json feeds and uploads them to S3 with short cache TTLs.
func SyncLivePublicEvents(ctx context.Context, repo *store.Repository, putter LiveObjectPutter, bucketName string, now time.Time) error {
	if repo == nil || putter == nil || strings.TrimSpace(bucketName) == "" || bucketName == "UNCONFIGURED" {
		return nil
	}
	evts, err := repo.ListEvents(ctx, true)
	if err != nil {
		return err
	}
	publicEvents := make([]model.PublicEvent, 0, len(evts))
	for _, ev := range evts {
		if pe := model.ToPublicEvent(ev); pe != nil {
			publicEvents = append(publicEvents, *pe)
		}
	}
	fallback := "2026-01-01T00:00:00Z"
	if len(publicEvents) == 0 && !now.IsZero() {
		fallback = now.UTC().Format(time.RFC3339)
	}
	generatedAt := latestPublicEventTimestamp(publicEvents, fallback)

	const eventPageSize = 50
	totalPages := (len(publicEvents) + eventPageSize - 1) / eventPageSize
	if totalPages == 0 {
		totalPages = 1
	}
	const cacheControl = "public, max-age=0, s-maxage=5, must-revalidate"
	for page := range totalPages {
		start := page * eventPageSize
		end := min(start+eventPageSize, len(publicEvents))
		var slice []model.PublicEvent
		if start < end {
			slice = publicEvents[start:end]
		} else {
			slice = []model.PublicEvent{}
		}
		hasMore := end < len(publicEvents)
		pf := model.PublicEventFeed{
			GeneratedAt: generatedAt,
			Events:      slice,
			TotalCount:  len(publicEvents),
			Page:        page,
			PageSize:    eventPageSize,
			HasMore:     hasMore,
		}
		if hasMore {
			pf.NextPageURL = fmt.Sprintf("/data/events/page-%d.json", page+1)
		}
		raw, mErr := json.MarshalIndent(pf, "", "  ")
		if mErr != nil {
			return mErr
		}
		raw = append(raw, '\n')
		key := fmt.Sprintf("data/events/page-%d.json", page)
		if pErr := putter.PutObject(ctx, bucketName, key, "application/json; charset=utf-8", cacheControl, raw); pErr != nil {
			return fmt.Errorf("put live events feed %s: %w", key, pErr)
		}
	}
	return nil
}

// SyncLivePublicInterest rebuilds interest/rss.xml and interest/feed.json and uploads only those feed objects to S3
// when Interest Stream visibility is "public", without rerendering interest/index.html or triggering CloudFront invalidations.
func SyncLivePublicInterest(
	ctx context.Context,
	repo *store.Repository,
	putter LiveObjectPutter,
	bucketName string,
	publicOrigin string,
	appSync AppSyncPublisher,
	now time.Time,
) error {
	if repo == nil || putter == nil || strings.TrimSpace(bucketName) == "" || bucketName == "UNCONFIGURED" {
		return nil
	}
	cfg, err := repo.GetInterestConfig(ctx)
	if err != nil {
		return err
	}
	if cfg.Visibility != "public" {
		return nil
	}

	fallbackTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if now.IsZero() {
		now = fallbackTime
	}
	feedBase := strings.TrimRight(strings.TrimSpace(publicOrigin), "/")
	stream, err := interest.BuildMergedStream(ctx, repo, interest.BuildOptions{
		ForcePublicOnly: true,
		FeedBaseURL:     feedBase,
		Now:             fallbackTime,
	})
	if err != nil {
		return err
	}
	detTime := interest.LatestStreamTime(stream, fallbackTime)
	stream.GeneratedAt = detTime.UTC().Format(time.RFC3339)

	rssURL := "/interest/rss.xml"
	jsonURL := "/interest/feed.json"
	if feedBase != "" {
		rssURL = feedBase + rssURL
		jsonURL = feedBase + jsonURL
	}

	rssBytes, err := interest.RenderRSSXML(stream, rssURL, 0)
	if err != nil {
		return fmt.Errorf("render live interest rss: %w", err)
	}
	jsonBytes, err := interest.RenderJSONFeed(stream, jsonURL, 0)
	if err != nil {
		return fmt.Errorf("render live interest json: %w", err)
	}

	const cacheControl = "public, max-age=0, s-maxage=30, must-revalidate"
	if err := putter.PutObject(ctx, bucketName, "interest/rss.xml", "application/rss+xml; charset=utf-8", cacheControl, rssBytes); err != nil {
		return fmt.Errorf("put live interest rss: %w", err)
	}
	if err := putter.PutObject(ctx, bucketName, "interest/feed.json", "application/feed+json; charset=utf-8", cacheControl, jsonBytes); err != nil {
		return fmt.Errorf("put live interest json: %w", err)
	}

	if appSync != nil {
		if err := appSync.Publish(ctx, "/public/interest", map[string]any{
			"kind":        "public.interest.updated",
			"generatedAt": stream.GeneratedAt,
			"count":       len(stream.Items),
		}); err != nil {
			log.Printf("publish appsync interest warning: %v", err)
		}
	}
	return nil
}

// AppSyncPublisher pushes live events to AWS AppSync Events HTTP API.
type AppSyncPublisher interface {
	Publish(ctx context.Context, channel string, payload any) error
}

// FleetEventEmitter posts events to Fleet's /v1/events bus.
type FleetEventEmitter interface {
	Emit(ctx context.Context, evt FleetEventEnvelope) error
}

// FleetEventSchemaVersion is the canonical uniform Fleet event envelope version.
const FleetEventSchemaVersion = "fleet.event.v1"

// FleetEventTrust records deterministic trust metadata on a Fleet event.
type FleetEventTrust struct {
	Verdict string `json:"verdict"`
	Source  string `json:"source"`
}

// FleetEventEntity captures typed correlation fields across Fleet plugins and consumers.
type FleetEventEntity struct {
	Provider  string `json:"provider,omitempty"`
	Account   string `json:"account,omitempty"`
	Repo      string `json:"repo,omitempty"`
	Branch    string `json:"branch,omitempty"`
	PRNumber  string `json:"pr_number,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Device    string `json:"device,omitempty"`
	Harness   string `json:"harness,omitempty"`
	State     string `json:"state,omitempty"`
	OldState  string `json:"old_state,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
	ThreadID  string `json:"thread_id,omitempty"`
}

// FleetEventLink aliases model.FleetEventLink for fleet.event.v1 links payloads.
type FleetEventLink = model.FleetEventLink

// FleetEventEnvelope matches Fleet's /v1/events POST body (fleet.event.v1).
type FleetEventEnvelope struct {
	SchemaVersion string            `json:"schema_version,omitempty"`
	Type          string            `json:"type"`
	Kind          string            `json:"kind,omitempty"`
	Source        string            `json:"source"`
	Actor         string            `json:"actor,omitempty"`
	Subject       string            `json:"subject"`
	ChannelHint   string            `json:"channel_hint,omitempty"`
	Severity      string            `json:"severity"`
	Title         string            `json:"title"`
	Summary       string            `json:"summary,omitempty"`
	URL           string            `json:"url,omitempty"`
	Links         []FleetEventLink  `json:"links,omitempty"`
	Tags          []string          `json:"tags,omitempty"`
	Visibility    string            `json:"visibility,omitempty"`
	OccurredAt    string            `json:"occurred_at,omitempty"`
	Entity        *FleetEventEntity `json:"entity,omitempty"`
	DedupeKey     string            `json:"dedupe_key"`
	Payload       map[string]any    `json:"payload"`
}

// Config configures PublishSite execution.
type Config struct {
	Repo           *store.Repository
	OutDir         string
	CacheDir       string
	SiteBucket     string
	DistributionID string
	Trigger        string
	SiteConfig     templates.SiteConfig
	SiteConfigFunc func() templates.SiteConfig
	Changelogs     []model.ChangelogEntry
	S3Sync         S3SyncClient
	CloudFront     CloudFrontInvalidator
	AppSync        AppSyncPublisher
	FleetEmitter   FleetEventEmitter
	TypstRunner    resume.TypstRunner
	MediaStore     media.ObjectStore
	HEICConverter  media.HEICConverter
	Now            time.Time
}

// Outcome summarizes a public site publish run.
type Outcome struct {
	Build       render.BuildReport `json:"build"`
	Sync        SiteSyncResult     `json:"sync"`
	Invalidated bool               `json:"invalidated"`
	// Compat fields expected by Studio client.
	UploadedFiles int          `json:"uploadedFiles"`
	Bundle        BundleCounts `json:"bundle"`
}

// BundleCounts mirrors Studio's PublishResult.bundle summary.
type BundleCounts struct {
	ExportedPosts      int `json:"exportedPosts"`
	ExportedDocs       int `json:"exportedDocs"`
	ExportedReferences int `json:"exportedReferences"`
	ExportedEvents     int `json:"exportedEvents"`
	ExportedMedia      int `json:"exportedMedia"`
}

// PublishSite builds the incremental SSG output, syncs S3 diffs, invalidates CloudFront, and notifies AppSync/Fleet.
func PublishSite(ctx context.Context, cfg Config) (Outcome, error) {
	now := cfg.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowISO := now.UTC().Format(time.RFC3339)

	if cfg.Repo != nil && cfg.MediaStore != nil {
		if _, err := content.PromotePublishedContentArtifacts(ctx, cfg.Repo, cfg.MediaStore); err != nil {
			return Outcome{}, fmt.Errorf("promote published artifacts: %w", err)
		}
	}

	siteCfg := cfg.SiteConfig
	if cfg.SiteConfigFunc != nil {
		siteCfg = cfg.SiteConfigFunc()
	}
	builder := render.NewBuilder(cfg.Repo)
	buildReport, err := builder.Build(ctx, render.BuildOptions{
		OutDir:        cfg.OutDir,
		CacheDir:      cfg.CacheDir,
		Config:        siteCfg,
		Changelogs:    cfg.Changelogs,
		TypstRunner:   cfg.TypstRunner,
		MediaStore:    cfg.MediaStore,
		HEICConverter: cfg.HEICConverter,
		Now:           now,
	})
	if err != nil {
		return Outcome{}, err
	}

	s3Configured := cfg.S3Sync != nil && cfg.SiteBucket != "" && cfg.SiteBucket != "UNCONFIGURED"
	var syncRes SiteSyncResult
	if s3Configured {
		syncRes, err = cfg.S3Sync.SyncDirectory(ctx, cfg.OutDir, cfg.SiteBucket)
		if err != nil {
			return Outcome{}, fmt.Errorf("s3 sync: %w", err)
		}
	}

	var changedPaths []string
	if s3Configured {
		changedPaths = syncRes.ChangedPaths
	} else if buildReport.RenderedFiles > 0 {
		changedPaths = expandInvalidationPaths(buildReport.ChangedPaths)
	}

	var paths []string
	if cfg.CloudFront != nil && cfg.DistributionID != "" && cfg.DistributionID != "UNCONFIGURED" {
		paths = changedPaths
		if len(paths) > 20 {
			paths = []string{"/*"}
		}
	}

	posts, err := cfg.Repo.ListPosts(ctx, true)
	if err != nil {
		return Outcome{}, fmt.Errorf("list posts: %w", err)
	}
	docs, err := cfg.Repo.ListDocs(ctx)
	if err != nil {
		return Outcome{}, fmt.Errorf("list docs: %w", err)
	}
	refs, err := cfg.Repo.ListReferences(ctx, "public")
	if err != nil {
		return Outcome{}, fmt.Errorf("list references: %w", err)
	}
	evts, err := cfg.Repo.ListEvents(ctx, true)
	if err != nil {
		return Outcome{}, fmt.Errorf("list events: %w", err)
	}
	mediaItems, err := cfg.Repo.ListMediaReviews(ctx)
	if err != nil {
		return Outcome{}, fmt.Errorf("list media reviews: %w", err)
	}

	if err := cfg.Repo.MarkPostsPublished(ctx, nowISO); err != nil {
		return Outcome{}, err
	}

	hasChanges := buildReport.RenderedFiles > 0 || buildReport.RemovedFiles > 0
	if s3Configured {
		hasChanges = syncRes.UploadedFiles > 0 || syncRes.DeletedFiles > 0
	}

	var (
		invalidated bool
		cfErr       error
		postWG      sync.WaitGroup
	)
	if len(paths) > 0 {
		postWG.Add(1)
		go func() {
			defer postWG.Done()
			if err := cfg.CloudFront.Invalidate(ctx, cfg.DistributionID, paths); err != nil {
				cfErr = fmt.Errorf("cloudfront invalidate: %w", err)
				return
			}
			invalidated = true
		}()
	}
	if hasChanges && cfg.AppSync != nil && len(evts) > 0 && shouldPublishAppSyncEvent(cfg.Trigger, changedPaths) {
		if pe := model.ToPublicEvent(evts[0]); pe != nil {
			postWG.Add(1)
			go func() {
				defer postWG.Done()
				if err := cfg.AppSync.Publish(ctx, "/public/events", map[string]any{
					"kind":  "public.event",
					"event": pe,
				}); err != nil {
					log.Printf("publish appsync event warning: %v", err)
				}
			}()
		}
	}
	if hasChanges && cfg.FleetEmitter != nil && shouldEmitFleetPublishEvent(cfg.Trigger) {
		trigger := strings.TrimSpace(cfg.Trigger)
		payload := map[string]any{
			"exportedPosts":      len(posts),
			"exportedDocs":       len(docs),
			"exportedReferences": len(refs),
			"exportedEvents":     len(evts),
			"exportedMedia":      len(mediaItems),
			"uploadedFiles":      syncRes.UploadedFiles,
			"deletedFiles":       syncRes.DeletedFiles,
		}
		if trigger != "" {
			payload["trigger"] = trigger
		}
		if len(changedPaths) > 0 {
			limit := min(len(changedPaths), 20)
			payload["changedPaths"] = append([]string(nil), changedPaths[:limit]...)
		}
		var summary string
		if trigger != "" {
			if s3Configured {
				summary = fmt.Sprintf("Trigger: %s (%d uploaded, %d deleted)", trigger, syncRes.UploadedFiles, syncRes.DeletedFiles)
			} else {
				summary = fmt.Sprintf("Trigger: %s (%d rendered, %d removed)", trigger, buildReport.RenderedFiles, buildReport.RemovedFiles)
			}
		}
		postWG.Add(1)
		go func() {
			defer postWG.Done()
			if err := cfg.FleetEmitter.Emit(ctx, FleetEventEnvelope{
				SchemaVersion: FleetEventSchemaVersion,
				Type:          "bigboi.public.published",
				Kind:          "custom",
				Source:        "plugin:big-boi",
				Subject:       "public-site",
				Severity:      "info",
				Title:         "Published Big Boi public site",
				Summary:       summary,
				Visibility:    "public",
				OccurredAt:    nowISO,
				DedupeKey:     "publish:" + nowISO,
				Payload:       payload,
			}); err != nil {
				log.Printf("emit fleet publish event warning: %v", err)
			}
		}()
	}
	postWG.Wait()
	if cfErr != nil {
		return Outcome{}, cfErr
	}

	return Outcome{
		Build:         buildReport,
		Sync:          syncRes,
		Invalidated:   invalidated,
		UploadedFiles: syncRes.UploadedFiles,
		Bundle: BundleCounts{
			ExportedPosts:      len(posts),
			ExportedDocs:       len(docs),
			ExportedReferences: len(refs),
			ExportedEvents:     len(evts),
			ExportedMedia:      len(mediaItems),
		},
	}, nil
}

// RawFleetBusEvent represents an incoming Fleet Event Bus webhook payload (fleet.event.v1 or flat overrides).
type RawFleetBusEvent struct {
	SchemaVersion string            `json:"schema_version,omitempty"`
	ID            int64             `json:"id"`
	Type          string            `json:"type"`
	Kind          string            `json:"kind,omitempty"`
	Severity      string            `json:"severity,omitempty"`
	Source        string            `json:"source"`
	Actor         string            `json:"actor,omitempty"`
	Subject       string            `json:"subject,omitempty"`
	DedupeKey     string            `json:"dedupe_key,omitempty"`
	Title         string            `json:"title"`
	Summary       string            `json:"summary,omitempty"`
	Payload       map[string]any    `json:"payload,omitempty"`
	CreatedAt     string            `json:"created_at,omitempty"`
	OccurredAt    string            `json:"occurred_at,omitempty"`
	Trust         *FleetEventTrust  `json:"trust,omitempty"`
	Entity        *FleetEventEntity `json:"entity,omitempty"`
	URL           string            `json:"url,omitempty"`
	Links         []FleetEventLink  `json:"links,omitempty"`
	Repo          string            `json:"repo,omitempty"`
	RepoPrivate   *bool             `json:"repo_private,omitempty"`
	Tags          []string          `json:"tags,omitempty"`
	Visibility    string            `json:"visibility,omitempty"`
	Timestamp     string            `json:"timestamp,omitempty"`
}

// EffectiveRepo resolves the repository full name from top-level fields, payload, or github: subject.
func (r RawFleetBusEvent) EffectiveRepo() string {
	if s := strings.TrimSpace(r.Repo); s != "" {
		return s
	}
	if s := payloadStr(r.Payload, "repo"); s != "" {
		return s
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Subject)), "github:") {
		rest := strings.TrimPrefix(strings.TrimSpace(r.Subject), "github:")
		rest = strings.TrimPrefix(rest, "GITHUB:")
		if idx := strings.IndexAny(rest, "#@"); idx >= 0 {
			rest = rest[:idx]
		}
		return strings.TrimSpace(rest)
	}
	return ""
}

// EffectiveRepoPrivate reports whether the originating repository is marked private.
func (r RawFleetBusEvent) EffectiveRepoPrivate() bool {
	if r.RepoPrivate != nil {
		return *r.RepoPrivate
	}
	if r.Payload != nil {
		if v, ok := r.Payload["repo_private"].(bool); ok {
			return v
		}
	}
	return false
}

// EffectiveURL resolves the external URL from top-level fields, links, or payload.
func (r RawFleetBusEvent) EffectiveURL() string {
	if u := strings.TrimSpace(r.URL); u != "" {
		return u
	}
	for _, l := range r.Links {
		if strings.EqualFold(strings.TrimSpace(l.Rel), "source") {
			if u := strings.TrimSpace(l.URL); u != "" {
				return u
			}
		}
	}
	for _, l := range r.Links {
		if u := strings.TrimSpace(l.URL); u != "" {
			return u
		}
	}
	return cmp.Or(payloadStr(r.Payload, "url"), payloadStr(r.Payload, "html_url"))
}

// EffectiveVisibility resolves visibility from top-level fields or payload.
func (r RawFleetBusEvent) EffectiveVisibility() string {
	return strings.ToLower(cmp.Or(strings.TrimSpace(r.Visibility), payloadStr(r.Payload, "visibility")))
}

// EffectiveTimestamp resolves timestamp from Timestamp, CreatedAt, or current UTC time.
func (r RawFleetBusEvent) EffectiveTimestamp() string {
	return cmp.Or(strings.TrimSpace(r.Timestamp), payloadStr(r.Payload, "timestamp"), strings.TrimSpace(r.CreatedAt), time.Now().UTC().Format(time.RFC3339))
}

// EffectiveTags resolves tags from top-level Tags or payload.tags.
func (r RawFleetBusEvent) EffectiveTags() []string {
	if len(r.Tags) > 0 {
		return r.Tags
	}
	if r.Payload == nil {
		return nil
	}
	raw, ok := r.Payload["tags"].([]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, it := range raw {
		if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

// EventEvaluation is the outcome of applying curation rules to a Fleet bus event.
type EventEvaluation struct {
	Action           string       `json:"action"`
	RuleID           string       `json:"ruleId,omitempty"`
	PromoteToThought bool         `json:"promoteToThought,omitempty"`
	Event            *model.Event `json:"event,omitempty"`
}

// ProjectFleetEvent sanitizes a Fleet bus event for the public event feed, or returns nil when private.
func ProjectFleetEvent(raw RawFleetBusEvent) *model.Event {
	eval := EvaluateFleetEvent(raw, nil)
	if eval.Action != model.EventRuleActionAutoPublic || eval.Event == nil || !eval.Event.Public {
		return nil
	}
	return eval.Event
}

// EvaluateFleetEvent applies custom EventRules (and built-in defaults) to classify an event as auto_public, private_review, or ignore.
func EvaluateFleetEvent(raw RawFleetBusEvent, rules []model.EventRule) EventEvaluation {
	return CompileEventRules(rules).Evaluate(raw)
}

// CompiledRuleSet holds pre-sorted enabled rules with pre-compiled regex/glob matchers for fast batch evaluation.
type CompiledRuleSet struct {
	rules []compiledEventRule
}

type compiledEventRule struct {
	rule    model.EventRule
	matchFn func(raw RawFleetBusEvent, repo string) bool
}

type compiledFieldMatcher func(val string) bool

// CompileEventRules sorts enabled rules by descending priority and pre-compiles all pattern matchers once.
func CompileEventRules(rules []model.EventRule) *CompiledRuleSet {
	enabled := make([]model.EventRule, 0, len(rules))
	for _, r := range rules {
		if r.Enabled {
			enabled = append(enabled, r)
		}
	}
	sort.Slice(enabled, func(i, j int) bool {
		if enabled[i].Priority != enabled[j].Priority {
			return enabled[i].Priority > enabled[j].Priority
		}
		return enabled[i].ID < enabled[j].ID
	})

	compiled := make([]compiledEventRule, 0, len(enabled))
	for _, r := range enabled {
		forceRegex := strings.EqualFold(strings.TrimSpace(r.MatchMode), model.EventRuleMatchModeRegex)
		typeMatch := compileFieldMatcher(r.TypePattern, forceRegex, false)
		hasSource := strings.TrimSpace(r.Source) != ""
		sourceMatch := compileFieldMatcher(r.Source, forceRegex, false)
		hasRepo := strings.TrimSpace(r.Repo) != ""
		repoMatch := compileFieldMatcher(r.Repo, forceRegex, false)
		hasTitle := strings.TrimSpace(r.TitlePattern) != ""
		titleMatch := compileFieldMatcher(r.TitlePattern, forceRegex, true)

		compiled = append(compiled, compiledEventRule{
			rule: r,
			matchFn: func(raw RawFleetBusEvent, repo string) bool {
				if !typeMatch(strings.TrimSpace(raw.Type)) {
					return false
				}
				if hasSource && !sourceMatch(strings.TrimSpace(raw.Source)) {
					return false
				}
				if hasRepo && !repoMatch(strings.TrimSpace(repo)) {
					return false
				}
				if hasTitle {
					text := strings.TrimSpace(raw.Title + "\n" + raw.Summary)
					if !titleMatch(text) {
						return false
					}
				}
				return true
			},
		})
	}
	return &CompiledRuleSet{rules: compiled}
}

// Evaluate applies the compiled rule set (and built-in defaults) to classify a Fleet bus event.
func (c *CompiledRuleSet) Evaluate(raw RawFleetBusEvent) EventEvaluation {
	repo := raw.EffectiveRepo()
	repoPrivate := raw.EffectiveRepoPrivate()
	evType := strings.ToLower(strings.TrimSpace(raw.Type))

	var (
		matchedRule *model.EventRule
		action      string
	)
	if c != nil {
		for i := range c.rules {
			cr := &c.rules[i]
			if cr.matchFn(raw, repo) {
				matchedRule = &cr.rule
				action = cr.rule.Action
				break
			}
		}
	}

	if matchedRule == nil {
		action = defaultRuleAction(raw, evType, repo, repoPrivate)
	} else if action == model.EventRuleActionAutoPublic && repoPrivate && !matchedRule.AllowPrivate {
		// Fail-closed guardrail: private repositories never auto-publish unless explicitly allowed.
		action = model.EventRuleActionPrivateReview
	}

	if action == model.EventRuleActionIgnore {
		var rid string
		if matchedRule != nil {
			rid = matchedRule.ID
		}
		return EventEvaluation{Action: model.EventRuleActionIgnore, RuleID: rid}
	}

	kind, _ := mapDefaultPublicKind(raw, evType)
	if matchedRule != nil && strings.TrimSpace(matchedRule.PublicKind) != "" {
		kind = strings.TrimSpace(matchedRule.PublicKind)
	}
	if kind == "" {
		kind = cmp.Or(evType, "external.event")
	}

	src := cmp.Or(repo, strings.TrimSpace(raw.Source), "fleet")
	ts := raw.EffectiveTimestamp()
	evtID := eventRecordID(raw, ts)
	tags := raw.EffectiveTags()
	if matchedRule != nil && len(matchedRule.Tags) > 0 {
		tags = mergeUniqueTags(tags, matchedRule.Tags)
	}
	var (
		ruleID           string
		promoteToThought bool
	)
	if matchedRule != nil {
		ruleID = matchedRule.ID
		promoteToThought = matchedRule.PromoteToThought
	}

	return EventEvaluation{
		Action:           action,
		RuleID:           ruleID,
		PromoteToThought: promoteToThought,
		Event: &model.Event{
			ID:           evtID,
			Kind:         kind,
			RawType:      raw.Type,
			Source:       src,
			Repo:         repo,
			RepoPrivate:  repoPrivate,
			Actor:        raw.Actor,
			Subject:      raw.Subject,
			Title:        cmp.Or(strings.TrimSpace(raw.Title), kind),
			Summary:      strings.TrimSpace(raw.Summary),
			URL:          raw.EffectiveURL(),
			Tags:         tags,
			Public:       action == model.EventRuleActionAutoPublic,
			RuleAction:   action,
			RuleID:       ruleID,
			FleetEventID: raw.ID,
			Timestamp:    ts,
		},
	}
}

func defaultRuleAction(raw RawFleetBusEvent, evType, _ string, _ bool) string {
	if isNoisyBusEvent(raw, evType) {
		return model.EventRuleActionIgnore
	}
	return model.EventRuleActionPrivateReview
}

// normalizeGitHubBusType maps bigboi.github.* bus types onto github.* for uniform matching.
func normalizeGitHubBusType(evType string) string {
	clean := strings.ToLower(strings.TrimSpace(evType))
	if strings.HasPrefix(clean, "bigboi.github.") {
		return strings.TrimPrefix(clean, "bigboi.")
	}
	return clean
}

func isNoisyBusEvent(raw RawFleetBusEvent, evType string) bool {
	norm := normalizeGitHubBusType(evType)
	switch {
	case norm == "github.ping",
		norm == "github.workflow_job",
		strings.HasPrefix(norm, "github.workflow_job."),
		strings.HasPrefix(norm, "github.workflow_run."),
		strings.HasPrefix(norm, "github.check_run."),
		strings.HasPrefix(norm, "github.check_suite."),
		evType == "bigboi.public.published":
		return true
	case norm == "github.release":
		return strings.ToLower(payloadStr(raw.Payload, "action")) != "published"
	case strings.HasPrefix(norm, "github.release."):
		return norm != "github.release.published"
	default:
		return false
	}
}

func mapDefaultPublicKind(raw RawFleetBusEvent, evType string) (string, bool) {
	switch normalizeGitHubBusType(evType) {
	case "github.pr.merged":
		return "github.pr.merged", true
	case "github.release.published":
		return "github.release.published", true
	case "github.release":
		if strings.ToLower(payloadStr(raw.Payload, "action")) == "published" {
			return "github.release.published", true
		}
		return "", false
	case "bigboi.post.published", "blog.published":
		return "blog.published", true
	case "bigboi.thought.posted", "bigboi.bluesky.posted", "bigboi.x.posted", "thought.posted", "bluesky.post", "x.post":
		return "thought.posted", true
	case "bigboi.doc.published", "doc.updated":
		return "doc.updated", true
	case "bigboi.portfolio.updated", "portfolio.updated":
		return "portfolio.updated", true
	case "bigboi.reference.published", "reference.published":
		return "reference.published", true
	default:
		return "", false
	}
}

// ValidateEventRule verifies action, match mode, and any regex filter patterns on a rule.
func ValidateEventRule(rule model.EventRule) error {
	if strings.TrimSpace(rule.Name) == "" {
		return fmt.Errorf("rule name is required")
	}
	switch strings.TrimSpace(rule.Action) {
	case model.EventRuleActionAutoPublic, model.EventRuleActionPrivateReview, model.EventRuleActionIgnore:
	default:
		return fmt.Errorf("invalid action %q: must be auto_public, private_review, or ignore", rule.Action)
	}
	mode := strings.ToLower(strings.TrimSpace(rule.MatchMode))
	switch mode {
	case "", model.EventRuleMatchModeGlob, model.EventRuleMatchModeRegex:
	default:
		return fmt.Errorf("invalid matchMode %q: must be glob or regex", rule.MatchMode)
	}
	forceRegex := mode == model.EventRuleMatchModeRegex
	fields := []struct {
		name    string
		pattern string
	}{
		{"typePattern", rule.TypePattern},
		{"source", rule.Source},
		{"repo", rule.Repo},
		{"titlePattern", rule.TitlePattern},
	}
	for _, f := range fields {
		if _, _, err := compileRuleRegex(f.pattern, forceRegex); err != nil {
			return fmt.Errorf("invalid %s regex: %w", f.name, err)
		}
	}
	return nil
}

// ReevaluateEvent re-evaluates an existing stored event against the current rule set.
func ReevaluateEvent(evt model.Event, rules []model.EventRule) EventEvaluation {
	return CompileEventRules(rules).Reevaluate(evt)
}

// Reevaluate re-evaluates one stored event against the pre-compiled rule set.
func (c *CompiledRuleSet) Reevaluate(evt model.Event) EventEvaluation {
	repoPrivate := evt.RepoPrivate
	raw := RawFleetBusEvent{
		ID:          evt.FleetEventID,
		Type:        cmp.Or(strings.TrimSpace(evt.RawType), strings.TrimSpace(evt.Kind)),
		Source:      evt.Source,
		Actor:       evt.Actor,
		Subject:     evt.Subject,
		Title:       evt.Title,
		Summary:     evt.Summary,
		URL:         evt.URL,
		Repo:        evt.Repo,
		RepoPrivate: &repoPrivate,
		Tags:        evt.Tags,
		Timestamp:   evt.Timestamp,
	}
	if normalizeGitHubBusType(evt.RawType) == "github.release" &&
		strings.EqualFold(strings.TrimSpace(evt.Kind), "github.release.published") {
		raw.Payload = map[string]any{"action": "published"}
	}
	eval := c.Evaluate(raw)
	if eval.Event != nil {
		eval.Event.ID = evt.ID
		eval.Event.PromotedPostID = evt.PromotedPostID
	}
	return eval
}

func compileFieldMatcher(pattern string, forceRegex, substringDefault bool) compiledFieldMatcher {
	trimmed := strings.TrimSpace(pattern)
	if trimmed == "" || trimmed == "*" {
		return func(string) bool { return true }
	}
	if re, isRegex, err := compileRuleRegex(trimmed, forceRegex); err == nil && isRegex {
		return re.MatchString
	} else if err != nil {
		return func(string) bool { return false }
	}
	if strings.Contains(trimmed, "*") {
		globExpr := "(?i)^" + strings.ReplaceAll(regexp.QuoteMeta(trimmed), "\\*", ".*") + "$"
		re, err := regexp.Compile(globExpr)
		if err != nil {
			return func(string) bool { return false }
		}
		return re.MatchString
	}
	if substringDefault {
		lower := strings.ToLower(trimmed)
		return func(val string) bool {
			return strings.Contains(strings.ToLower(val), lower)
		}
	}
	return func(val string) bool {
		return strings.EqualFold(strings.TrimSpace(val), trimmed)
	}
}

func compileRuleRegex(pattern string, forceRegex bool) (*regexp.Regexp, bool, error) {
	trimmed := strings.TrimSpace(pattern)
	if trimmed == "" {
		return nil, false, nil
	}
	expr := trimmed
	isRegex := forceRegex
	if strings.HasPrefix(trimmed, "/") && len(trimmed) >= 2 {
		if strings.HasSuffix(trimmed, "/i") && len(trimmed) > 2 {
			expr = trimmed[1 : len(trimmed)-2]
			isRegex = true
		} else if strings.HasSuffix(trimmed, "/") {
			expr = trimmed[1 : len(trimmed)-1]
			isRegex = true
		}
	}
	if !isRegex {
		return nil, false, nil
	}
	if !strings.HasPrefix(expr, "(?") {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, true, err
	}
	return re, true, nil
}

func eventRecordID(raw RawFleetBusEvent, ts string) string {
	if raw.ID > 0 {
		return "pub-evt-" + strconv.FormatInt(raw.ID, 10)
	}
	if raw.DedupeKey != "" {
		sum := sha256.Sum256([]byte(raw.DedupeKey))
		return "pub-evt-" + hex.EncodeToString(sum[:8])
	}
	sum := sha256.Sum256([]byte(raw.Type + "|" + raw.Source + "|" + raw.Title + "|" + ts))
	return "pub-evt-" + hex.EncodeToString(sum[:8])
}

func mergeUniqueTags(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, t := range list {
			c := strings.TrimSpace(t)
			if c != "" && !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	return out
}

func payloadStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

func expandInvalidationPaths(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw)*2)
	for _, p := range raw {
		if p == "" {
			continue
		}
		if p == "/" {
			seen["/"] = true
			seen["/index.html"] = true
			continue
		}
		if strings.HasSuffix(p, "/") {
			seen[p] = true
			seen[p+"index.html"] = true
			continue
		}
		seen[p] = true
	}
	return sortedKeys(seen)
}

func latestPublicEventTimestamp(events []model.PublicEvent, fallback string) string {
	var bestTime time.Time
	hasBest := false
	for _, ev := range events {
		s := strings.TrimSpace(ev.Timestamp)
		if s == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			if !hasBest || t.After(bestTime) {
				bestTime = t.UTC()
				hasBest = true
			}
		}
	}
	if hasBest {
		return bestTime.Format(time.RFC3339)
	}
	return fallback
}

func splitTriggerReasons(trigger string) []string {
	if strings.TrimSpace(trigger) == "" {
		return nil
	}
	parts := strings.Split(trigger, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		clean := strings.ToLower(strings.TrimSpace(part))
		if clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func isBackgroundSyncTrigger(reason string) bool {
	switch reason {
	case "event.stream_upserted",
		"event.stream_deleted",
		"event.stream_reconciled",
		"event.public_ingested",
		"social.media_backfilled",
		"social.meta_backfilled":
		return true
	default:
		return false
	}
}

func shouldEmitFleetPublishEvent(trigger string) bool {
	reasons := splitTriggerReasons(trigger)
	if len(reasons) == 0 {
		return true
	}
	for _, r := range reasons {
		if !isBackgroundSyncTrigger(r) {
			return true
		}
	}
	return false
}

func shouldPublishAppSyncEvent(trigger string, changedPaths []string) bool {
	hasEventsChange := false
	for _, p := range changedPaths {
		if strings.HasPrefix(p, "/data/events/") {
			hasEventsChange = true
			break
		}
	}
	if !hasEventsChange {
		return false
	}
	reasons := splitTriggerReasons(trigger)
	if len(reasons) == 0 {
		return true
	}
	for _, r := range reasons {
		if r != "event.stream_upserted" && r != "event.public_ingested" {
			return true
		}
	}
	return false
}
