// Package publish handles incremental SSG builds, S3 diff sync, CloudFront invalidation, AppSync, and Fleet events.
package publish

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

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

// AppSyncPublisher pushes live events to AWS AppSync Events HTTP API.
type AppSyncPublisher interface {
	Publish(ctx context.Context, channel string, payload any) error
}

// FleetEventEmitter posts events to Fleet's /v1/events bus.
type FleetEventEmitter interface {
	Emit(ctx context.Context, evt FleetEventEnvelope) error
}

// FleetEventEnvelope matches Fleet's /v1/events POST body.
type FleetEventEnvelope struct {
	Type      string         `json:"type"`
	Source    string         `json:"source"`
	Subject   string         `json:"subject"`
	Severity  string         `json:"severity"`
	Title     string         `json:"title"`
	DedupeKey string         `json:"dedupe_key"`
	Payload   map[string]any `json:"payload"`
}

// Config configures PublishSite execution.
type Config struct {
	Repo           *store.Repository
	OutDir         string
	CacheDir       string
	SiteBucket     string
	DistributionID string
	SiteConfig     templates.SiteConfig
	Changelogs     []model.ChangelogEntry
	S3Sync         S3SyncClient
	CloudFront     CloudFrontInvalidator
	AppSync      AppSyncPublisher
	FleetEmitter FleetEventEmitter
	TypstRunner  resume.TypstRunner
	MediaStore   media.ObjectStore
	Now          time.Time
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
}

// PublishSite builds the incremental SSG output, syncs S3 diffs, invalidates CloudFront, and notifies AppSync/Fleet.
func PublishSite(ctx context.Context, cfg Config) (Outcome, error) {
	now := cfg.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowISO := now.UTC().Format(time.RFC3339)

	builder := render.NewBuilder(cfg.Repo)
	buildReport, err := builder.Build(ctx, render.BuildOptions{
		OutDir:      cfg.OutDir,
		CacheDir:    cfg.CacheDir,
		Config:      cfg.SiteConfig,
		Changelogs:  cfg.Changelogs,
		TypstRunner: cfg.TypstRunner,
		MediaStore:  cfg.MediaStore,
		Now:         now,
	})
	if err != nil {
		return Outcome{}, err
	}

	var syncRes SiteSyncResult
	if cfg.S3Sync != nil && cfg.SiteBucket != "" && cfg.SiteBucket != "UNCONFIGURED" {
		syncRes, err = cfg.S3Sync.SyncDirectory(ctx, cfg.OutDir, cfg.SiteBucket)
		if err != nil {
			return Outcome{}, fmt.Errorf("s3 sync: %w", err)
		}
	}

	var paths []string
	if cfg.CloudFront != nil && cfg.DistributionID != "" && cfg.DistributionID != "UNCONFIGURED" {
		paths = syncRes.ChangedPaths
		if len(paths) == 0 && buildReport.RenderedFiles > 0 {
			paths = buildReport.ChangedPaths
		}
		if len(paths) > 20 {
			paths = []string{"/*"}
		}
	}

	posts, _ := cfg.Repo.ListPosts(ctx, true)
	docs, _ := cfg.Repo.ListDocs(ctx)
	refs, _ := cfg.Repo.ListReferences(ctx, "public")
	evts, _ := cfg.Repo.ListEvents(ctx, true)

	if err := cfg.Repo.MarkPostsPublished(ctx, nowISO); err != nil {
		return Outcome{}, err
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
	if cfg.AppSync != nil && len(evts) > 0 {
		if pe := model.ToPublicEvent(evts[0]); pe != nil {
			postWG.Add(1)
			go func() {
				defer postWG.Done()
				_ = cfg.AppSync.Publish(ctx, "/public/events", map[string]any{
					"kind":  "public.event",
					"event": pe,
				})
			}()
		}
	}
	if cfg.FleetEmitter != nil {
		postWG.Add(1)
		go func() {
			defer postWG.Done()
			_ = cfg.FleetEmitter.Emit(ctx, FleetEventEnvelope{
				Type:      "bigboi.public.published",
				Source:    "plugin:big-boi",
				Subject:   "public-site",
				Severity:  "info",
				Title:     "Published Big Boi public site",
				DedupeKey: "publish:" + nowISO,
				Payload: map[string]any{
					"exportedPosts":      len(posts),
					"exportedDocs":       len(docs),
					"exportedReferences": len(refs),
					"exportedEvents":     len(evts),
					"uploadedFiles":      syncRes.UploadedFiles,
				},
			})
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
		},
	}, nil
}

// RawFleetBusEvent represents an incoming Fleet Event Bus webhook payload (events.Event or flat overrides).
type RawFleetBusEvent struct {
	ID          int64          `json:"id"`
	Type        string         `json:"type"`
	Severity    string         `json:"severity,omitempty"`
	Source      string         `json:"source"`
	Actor       string         `json:"actor,omitempty"`
	Subject     string         `json:"subject,omitempty"`
	DedupeKey   string         `json:"dedupe_key,omitempty"`
	Title       string         `json:"title"`
	Summary     string         `json:"summary,omitempty"`
	Payload     map[string]any `json:"payload,omitempty"`
	CreatedAt   string         `json:"created_at,omitempty"`
	URL         string         `json:"url,omitempty"`
	Repo        string         `json:"repo,omitempty"`
	RepoPrivate *bool          `json:"repo_private,omitempty"`
	Tags        []string       `json:"tags,omitempty"`
	Visibility  string         `json:"visibility,omitempty"`
	Timestamp   string         `json:"timestamp,omitempty"`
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

// EffectiveURL resolves the external URL from top-level fields or payload.
func (r RawFleetBusEvent) EffectiveURL() string {
	return cmp.Or(strings.TrimSpace(r.URL), payloadStr(r.Payload, "url"), payloadStr(r.Payload, "html_url"))
}

// EffectiveVisibility resolves visibility from top-level fields or payload.
func (r RawFleetBusEvent) EffectiveVisibility() string {
	return strings.ToLower(cmp.Or(strings.TrimSpace(r.Visibility), payloadStr(r.Payload, "visibility")))
}

// EffectiveTimestamp resolves timestamp from Timestamp, CreatedAt, or current UTC time.
func (r RawFleetBusEvent) EffectiveTimestamp() string {
	return cmp.Or(strings.TrimSpace(r.Timestamp), strings.TrimSpace(r.CreatedAt), time.Now().UTC().Format(time.RFC3339))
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
	Action string       `json:"action"`
	RuleID string       `json:"ruleId,omitempty"`
	Event  *model.Event `json:"event,omitempty"`
}

var allowedPublicRepos = map[string]bool{
	"bdatdo0601/big-boi": true,
	"bdatdo0601/fleet":   true,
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
	repo := raw.EffectiveRepo()
	repoPrivate := raw.EffectiveRepoPrivate()
	evType := strings.ToLower(strings.TrimSpace(raw.Type))

	sortedRules := make([]model.EventRule, len(rules))
	copy(sortedRules, rules)
	sort.Slice(sortedRules, func(i, j int) bool {
		if sortedRules[i].Priority != sortedRules[j].Priority {
			return sortedRules[i].Priority > sortedRules[j].Priority
		}
		return sortedRules[i].ID < sortedRules[j].ID
	})

	var (
		matchedRule *model.EventRule
		action      string
	)
	for i := range sortedRules {
		r := &sortedRules[i]
		if !r.Enabled {
			continue
		}
		if ruleMatchesEvent(*r, raw, repo) {
			matchedRule = r
			action = r.Action
			break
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
	var ruleID string
	if matchedRule != nil {
		ruleID = matchedRule.ID
	}

	return EventEvaluation{
		Action: action,
		RuleID: ruleID,
		Event: &model.Event{
			ID:           evtID,
			Kind:         kind,
			RawType:      raw.Type,
			Source:       src,
			Repo:         repo,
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

func defaultRuleAction(raw RawFleetBusEvent, evType, repo string, repoPrivate bool) string {
	if isNoisyBusEvent(raw, evType) {
		return model.EventRuleActionIgnore
	}
	_, isAllowlistedType := mapDefaultPublicKind(raw, evType)
	if strings.HasPrefix(evType, "github.") {
		if isAllowlistedType && !repoPrivate && allowedPublicRepos[strings.ToLower(repo)] {
			return model.EventRuleActionAutoPublic
		}
		return model.EventRuleActionPrivateReview
	}
	if isAllowlistedType && raw.EffectiveVisibility() == "public" {
		return model.EventRuleActionAutoPublic
	}
	return model.EventRuleActionPrivateReview
}

func isNoisyBusEvent(raw RawFleetBusEvent, evType string) bool {
	switch {
	case evType == "github.ping",
		evType == "github.workflow_job",
		strings.HasPrefix(evType, "github.workflow_job."),
		strings.HasPrefix(evType, "github.workflow_run."),
		strings.HasPrefix(evType, "github.check_run."),
		strings.HasPrefix(evType, "github.check_suite."),
		evType == "bigboi.public.published":
		return true
	case evType == "github.release":
		return strings.ToLower(payloadStr(raw.Payload, "action")) != "published"
	case strings.HasPrefix(evType, "github.release."):
		return evType != "github.release.published"
	default:
		return false
	}
}

func mapDefaultPublicKind(raw RawFleetBusEvent, evType string) (string, bool) {
	switch evType {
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
	case "bigboi.thought.posted", "bigboi.bluesky.posted", "thought.posted", "bluesky.post":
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

func ruleMatchesEvent(rule model.EventRule, raw RawFleetBusEvent, repo string) bool {
	if !matchWildcard(strings.ToLower(strings.TrimSpace(raw.Type)), strings.ToLower(strings.TrimSpace(rule.TypePattern))) {
		return false
	}
	if strings.TrimSpace(rule.Source) != "" && !matchWildcard(strings.ToLower(strings.TrimSpace(raw.Source)), strings.ToLower(strings.TrimSpace(rule.Source))) {
		return false
	}
	if strings.TrimSpace(rule.Repo) != "" && !strings.EqualFold(strings.TrimSpace(repo), strings.TrimSpace(rule.Repo)) {
		return false
	}
	return true
}

func matchWildcard(val, pattern string) bool {
	if pattern == "" || pattern == "*" {
		return true
	}
	if prefix, hasStar := strings.CutSuffix(pattern, "*"); hasStar {
		return strings.HasPrefix(val, prefix)
	}
	return val == pattern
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

func marshalCompact(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
