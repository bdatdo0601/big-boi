// Package publish handles incremental SSG builds, S3 diff sync, CloudFront invalidation, AppSync, and Fleet events.
package publish

import (
	"context"
	"encoding/json"
	"fmt"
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

// RawFleetBusEvent represents an incoming Fleet Event Bus webhook payload.
type RawFleetBusEvent struct {
	ID         int64    `json:"id"`
	Type       string   `json:"type"`
	Source     string   `json:"source"`
	Subject    string   `json:"subject,omitempty"`
	Title      string   `json:"title"`
	Summary    string   `json:"summary,omitempty"`
	URL        string   `json:"url,omitempty"`
	Repo       string   `json:"repo,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Visibility string   `json:"visibility,omitempty"`
	Timestamp  string   `json:"timestamp"`
}

var allowedPublicRepos = map[string]bool{
	"bdatdo0601/big-boi": true,
	"bdatdo0601/fleet":   true,
}

// ProjectFleetEvent sanitizes a Fleet bus event for the public event feed, or returns nil when private.
func ProjectFleetEvent(raw RawFleetBusEvent) *model.Event {
	var kind string
	switch raw.Type {
	case "github.pr.merged":
		kind = "github.pr.merged"
	case "github.release.published":
		kind = "github.release.published"
	case "bigboi.post.published", "blog.published":
		kind = "blog.published"
	case "bigboi.thought.posted", "thought.posted":
		kind = "thought.posted"
	case "bigboi.doc.published", "doc.updated":
		kind = "doc.updated"
	case "bigboi.portfolio.updated", "portfolio.updated":
		kind = "portfolio.updated"
	case "bigboi.reference.published", "reference.published":
		kind = "reference.published"
	default:
		return nil
	}

	if strings.HasPrefix(raw.Type, "github.") {
		if !allowedPublicRepos[raw.Repo] {
			return nil
		}
	} else if raw.Visibility != "public" {
		return nil
	}

	src := raw.Repo
	if src == "" {
		src = raw.Source
	}
	ts := raw.Timestamp
	if ts == "" {
		ts = time.Now().UTC().Format(time.RFC3339)
	}
	return &model.Event{
		ID:        fmt.Sprintf("pub-evt-%d", raw.ID),
		Kind:      kind,
		Source:    src,
		Title:     raw.Title,
		Summary:   raw.Summary,
		URL:       raw.URL,
		Tags:      raw.Tags,
		Public:    true,
		Timestamp: ts,
	}
}

func marshalCompact(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
