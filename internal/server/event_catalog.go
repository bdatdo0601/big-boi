package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/bdatdo0601/big-boi/internal/publish"
)

// OutboundEventSpec describes one Big Boi -> Fleet outbound event type and whether emission is enabled.
type OutboundEventSpec struct {
	Type        string `json:"type"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Transport   string `json:"transport"` // "push" | "pull" | "sse"
	Enabled     bool   `json:"enabled"`
}

// KnownStreamEventType describes a known Fleet bus event type grouped by metadata category.
type KnownStreamEventType struct {
	Type                 string `json:"type"`
	Group                string `json:"group"`
	Label                string `json:"label"`
	Description          string `json:"description"`
	DefaultPublicKind    string `json:"defaultPublicKind"`
	DefaultDisplayLabel  string `json:"defaultDisplayLabel"`
	DefaultDisplaySource string `json:"defaultDisplaySource"`
	DefaultExpr          string `json:"defaultExpr"`
	SupportsAutoThought  bool   `json:"supportsAutoThought,omitempty"`
}

var catalogOutboundSpecs = []OutboundEventSpec{
	{
		Type:        "bigboi.post.published",
		Label:       "Blog Post Published",
		Description: "Emitted when a blog article is published or updated while published.",
		Transport:   "push",
		Enabled:     true,
	},
	{
		Type:        "bigboi.thought.posted",
		Label:       "Thought Published",
		Description: "Emitted when a short thought post is published in Studio or promoted from an event.",
		Transport:   "push",
		Enabled:     true,
	},
	{
		Type:        "bigboi.doc.published",
		Label:       "Note / Doc Published",
		Description: "Emitted when a published note or documentation page is created or updated.",
		Transport:   "push",
		Enabled:     true,
	},
	{
		Type:        "bigboi.portfolio.updated",
		Label:       "Portfolio Updated",
		Description: "Emitted when the master portfolio JSON is saved in Studio.",
		Transport:   "push",
		Enabled:     true,
	},
	{
		Type:        "bigboi.reference.saved",
		Label:       "Reference Saved",
		Description: "Emitted when a link or bookmark is saved to References (mobile share or Studio).",
		Transport:   "push",
		Enabled:     true,
	},
	{
		Type:        "bigboi.reference.published",
		Label:       "Reference Made Public",
		Description: "Emitted when a saved reference is created as public or toggled public.",
		Transport:   "push",
		Enabled:     true,
	},
	{
		Type:        "bigboi.public.published",
		Label:       "Public Site Built",
		Description: "Emitted after static site build, S3 sync, and CloudFront invalidation finish.",
		Transport:   "push",
		Enabled:     true,
	},
	{
		Type:        "bluesky.post",
		Label:       "Bluesky Posts (Pull)",
		Description: "Pulled every 5 minutes by Fleet from /internal/pull/bluesky.",
		Transport:   "pull",
		Enabled:     true,
	},
	{
		Type:        "x.post",
		Label:       "X Posts (Pull)",
		Description: "Pulled every 3 minutes by Fleet from /internal/pull/x.",
		Transport:   "pull",
		Enabled:     true,
	},
	{
		Type:        "bigboi.gsuite.email.received",
		Label:       "Gmail Messages (Pull)",
		Description: "Pulled every 5 minutes by Fleet from /internal/pull/gsuite across connected GSuite accounts.",
		Transport:   "pull",
		Enabled:     true,
	},
	{
		Type:        "bigboi.gsuite.calendar.upcoming",
		Label:       "Upcoming Calendar Events (Pull)",
		Description: "Pulled every 5 minutes by Fleet from /internal/pull/gsuite across connected GSuite accounts.",
		Transport:   "pull",
		Enabled:     true,
	},
	{
		Type:        "bigboi.github.pr.merged",
		Label:       "GitHub Merged PRs",
		Description: "Normalized from verified GitHub webhooks at /internal/webhooks/github.",
		Transport:   "push",
		Enabled:     true,
	},
	{
		Type:        "bigboi.github.release",
		Label:       "GitHub Releases",
		Description: "Normalized from verified GitHub webhooks at /internal/webhooks/github.",
		Transport:   "push",
		Enabled:     true,
	},
	{
		Type:        "bigboi.doordash.order.updated",
		Label:       "DoorDash Order Updates (Pull)",
		Description: "Pulled every 5 minutes by Fleet from /internal/pull/doordash.",
		Transport:   "pull",
		Enabled:     true,
	},
	{
		Type:        "bigboi.imessage.message",
		Label:       "iMessage Messages (SSE)",
		Description: "Real-time private macOS Messages stream at /internal/stream/imessage (macOS host only).",
		Transport:   "sse",
		Enabled:     true,
	},
	{
		Type:        "bigboi.signal.message",
		Label:       "Signal Messages (SSE)",
		Description: "Real-time private Signal messages, reactions, and deletions at /internal/stream/signal.",
		Transport:   "sse",
		Enabled:     true,
	},
	{
		Type:        "bigboi.gmessages.message",
		Label:       "Google Messages (SSE)",
		Description: "Real-time private Android RCS/SMS/MMS stream at /internal/stream/gmessages.",
		Transport:   "sse",
		Enabled:     true,
	},
	{
		Type:        "bigboi.interest.synced",
		Label:       "RSS Feed Synced",
		Description: "Batched summary emitted when RSS/Atom/JSON feeds deliver new or updated items.",
		Transport:   "push",
		Enabled:     true,
	},
}

var catalogKnownTypes = []KnownStreamEventType{
	// Big Boi
	{
		Type:                 "bigboi.post.published",
		Group:                "Big Boi",
		Label:                "Blog Post Published",
		Description:          "Published blog articles authored in Studio or Obsidian.",
		DefaultPublicKind:    "post",
		DefaultDisplayLabel:  "Published",
		DefaultDisplaySource: "Blog",
		DefaultExpr:          "type == 'bigboi.post.published'",
	},
	{
		Type:                 "bigboi.thought.posted",
		Group:                "Big Boi",
		Label:                "Thought Published",
		Description:          "Short thoughts published directly in Studio or via Obsidian.",
		DefaultPublicKind:    "thought",
		DefaultDisplayLabel:  "Thought",
		DefaultDisplaySource: "Thoughts",
		DefaultExpr:          "type == 'bigboi.thought.posted'",
	},
	{
		Type:                 "bigboi.doc.published",
		Group:                "Big Boi",
		Label:                "Note / Doc Published",
		Description:          "Public garden notes and documentation updates.",
		DefaultPublicKind:    "note",
		DefaultDisplayLabel:  "Updated Note",
		DefaultDisplaySource: "Notes",
		DefaultExpr:          "type == 'bigboi.doc.published'",
	},
	{
		Type:                 "bigboi.portfolio.updated",
		Group:                "Big Boi",
		Label:                "Portfolio Updated",
		Description:          "Master resume/portfolio profile edits.",
		DefaultPublicKind:    "portfolio",
		DefaultDisplayLabel:  "Updated",
		DefaultDisplaySource: "Resume",
		DefaultExpr:          "type == 'bigboi.portfolio.updated'",
	},
	{
		Type:                 "bigboi.reference.saved",
		Group:                "Big Boi",
		Label:                "Reference Saved",
		Description:          "Saved bookmark in private or public reading list.",
		DefaultPublicKind:    "reference",
		DefaultDisplayLabel:  "Saved Link",
		DefaultDisplaySource: "Bookmarks",
		DefaultExpr:          "type == 'bigboi.reference.saved' && visibility == 'public'",
	},
	{
		Type:                 "bigboi.reference.published",
		Group:                "Big Boi",
		Label:                "Reference Made Public",
		Description:          "Bookmarks shared publicly on datbdo.com/references.",
		DefaultPublicKind:    "reference",
		DefaultDisplayLabel:  "Shared Link",
		DefaultDisplaySource: "Bookmarks",
		DefaultExpr:          "type == 'bigboi.reference.published'",
	},
	{
		Type:                 "bigboi.public.published",
		Group:                "Big Boi",
		Label:                "Public Site Built",
		Description:          "Static site deploy notifications (internal deploy pulse).",
		DefaultPublicKind:    "deploy",
		DefaultDisplayLabel:  "Deployed",
		DefaultDisplaySource: "Site",
		DefaultExpr:          "type == 'bigboi.public.published'",
	},
	{
		Type:                 "bigboi.github.pr.merged",
		Group:                "GitHub",
		Label:                "Big Boi GitHub Merged PRs",
		Description:          "Pull requests merged via Big Boi's GitHub webhook integration.",
		DefaultPublicKind:    "code",
		DefaultDisplayLabel:  "Merged PR",
		DefaultDisplaySource: "GitHub",
		DefaultExpr:          "type == 'bigboi.github.pr.merged' && !repo_private",
	},
	{
		Type:                 "bigboi.github.release",
		Group:                "GitHub",
		Label:                "Big Boi GitHub Releases",
		Description:          "GitHub releases normalized by Big Boi's GitHub webhook integration.",
		DefaultPublicKind:    "release",
		DefaultDisplayLabel:  "Release",
		DefaultDisplaySource: "GitHub",
		DefaultExpr:          "type == 'bigboi.github.release' && !repo_private",
	},

	// Bluesky
	{
		Type:                 "bluesky.post",
		Group:                "Bluesky",
		Label:                "Bluesky Posts",
		Description:          "Posts pulled from your Bluesky feed (can auto-promote into Thoughts).",
		DefaultPublicKind:    "post",
		DefaultDisplayLabel:  "Post",
		DefaultDisplaySource: "Bluesky",
		DefaultExpr:          "type == 'bluesky.post'",
		SupportsAutoThought:  true,
	},

	// X
	{
		Type:                 "x.post",
		Group:                "X",
		Label:                "X Posts",
		Description:          "Top-level posts pulled from your X timeline (can auto-promote into Thoughts).",
		DefaultPublicKind:    "post",
		DefaultDisplayLabel:  "Post",
		DefaultDisplaySource: "X",
		DefaultExpr:          "type == 'x.post'",
		SupportsAutoThought:  true,
	},

	// GitHub
	{
		Type:                 "github.pr.merged",
		Group:                "GitHub",
		Label:                "Merged Pull Requests",
		Description:          "Pull requests merged on GitHub repositories.",
		DefaultPublicKind:    "code",
		DefaultDisplayLabel:  "Merged PR",
		DefaultDisplaySource: "GitHub",
		DefaultExpr:          "type in ['github.pr.merged', 'github.pull_request.merged'] && !repo_private",
	},
	{
		Type:                 "github.pr.opened",
		Group:                "GitHub",
		Label:                "Opened Pull Requests",
		Description:          "New pull requests opened on GitHub repositories.",
		DefaultPublicKind:    "code",
		DefaultDisplayLabel:  "Opened PR",
		DefaultDisplaySource: "GitHub",
		DefaultExpr:          "type == 'github.pr.opened' && !repo_private",
	},
	{
		Type:                 "github.pr.closed",
		Group:                "GitHub",
		Label:                "Closed Pull Requests",
		Description:          "Pull requests closed without merge.",
		DefaultPublicKind:    "code",
		DefaultDisplayLabel:  "Closed PR",
		DefaultDisplaySource: "GitHub",
		DefaultExpr:          "type == 'github.pr.closed' && !repo_private",
	},
	{
		Type:                 "github.pr.review_requested",
		Group:                "GitHub",
		Label:                "PR Review Requests",
		Description:          "Pull request review requests.",
		DefaultPublicKind:    "code",
		DefaultDisplayLabel:  "Review Request",
		DefaultDisplaySource: "GitHub",
		DefaultExpr:          "type == 'github.pr.review_requested' && !repo_private",
	},
	{
		Type:                 "github.release.published",
		Group:                "GitHub",
		Label:                "GitHub Releases",
		Description:          "Tagged releases published on GitHub repositories.",
		DefaultPublicKind:    "release",
		DefaultDisplayLabel:  "Release",
		DefaultDisplaySource: "GitHub",
		DefaultExpr:          "type in ['github.release', 'github.release.published'] && !repo_private",
	},
	{
		Type:                 "github.push",
		Group:                "GitHub",
		Label:                "Branch Pushes",
		Description:          "Git commit pushes to repository branches.",
		DefaultPublicKind:    "code",
		DefaultDisplayLabel:  "Pushed Commits",
		DefaultDisplaySource: "GitHub",
		DefaultExpr:          "type == 'github.push' && !repo_private",
	},
	{
		Type:                 "github.issue.opened",
		Group:                "GitHub",
		Label:                "Opened Issues",
		Description:          "GitHub issues opened on repositories.",
		DefaultPublicKind:    "code",
		DefaultDisplayLabel:  "Opened Issue",
		DefaultDisplaySource: "GitHub",
		DefaultExpr:          "type == 'github.issue.opened' && !repo_private",
	},
	{
		Type:                 "github.issue.closed",
		Group:                "GitHub",
		Label:                "Closed Issues",
		Description:          "GitHub issues closed on repositories.",
		DefaultPublicKind:    "code",
		DefaultDisplayLabel:  "Closed Issue",
		DefaultDisplaySource: "GitHub",
		DefaultExpr:          "type == 'github.issue.closed' && !repo_private",
	},
	{
		Type:                 "github.ci.failed",
		Group:                "GitHub",
		Label:                "CI Failures",
		Description:          "Failed GitHub Actions workflow runs or checks.",
		DefaultPublicKind:    "code",
		DefaultDisplayLabel:  "CI Failed",
		DefaultDisplaySource: "GitHub",
		DefaultExpr:          "type == 'github.ci.failed' && !repo_private",
	},
	{
		Type:                 "github.ci.succeeded",
		Group:                "GitHub",
		Label:                "CI Successes",
		Description:          "Passing GitHub Actions workflow runs.",
		DefaultPublicKind:    "code",
		DefaultDisplayLabel:  "CI Passed",
		DefaultDisplaySource: "GitHub",
		DefaultExpr:          "type == 'github.ci.succeeded' && !repo_private",
	},

	// Slack
	{
		Type:                 "slack.mention",
		Group:                "Slack",
		Label:                "Slack Mentions",
		Description:          "Direct mentions routed into Fleet Assistant.",
		DefaultPublicKind:    "activity",
		DefaultDisplayLabel:  "Mention",
		DefaultDisplaySource: "Slack",
		DefaultExpr:          "type == 'slack.mention'",
	},
	{
		Type:                 "slack.dm",
		Group:                "Slack",
		Label:                "Slack Direct Messages",
		Description:          "Direct messages received on connected Slack workspaces.",
		DefaultPublicKind:    "activity",
		DefaultDisplayLabel:  "DM",
		DefaultDisplaySource: "Slack",
		DefaultExpr:          "type == 'slack.dm'",
	},
	{
		Type:                 "slack.reply",
		Group:                "Slack",
		Label:                "Slack Thread Replies",
		Description:          "Thread replies observed by Fleet Slacker.",
		DefaultPublicKind:    "activity",
		DefaultDisplayLabel:  "Reply",
		DefaultDisplaySource: "Slack",
		DefaultExpr:          "type == 'slack.reply'",
	},
	{
		Type:                 "slack.workflow",
		Group:                "Slack",
		Label:                "Slack Workflows",
		Description:          "Slack workflow webhook events.",
		DefaultPublicKind:    "activity",
		DefaultDisplayLabel:  "Workflow",
		DefaultDisplaySource: "Slack",
		DefaultExpr:          "type == 'slack.workflow'",
	},

	// Agents & Fleet
	{
		Type:                 "agent.transition",
		Group:                "Agents & Fleet",
		Label:                "Agent State Transitions",
		Description:          "Coding agent state changes (working, idle, needs approval).",
		DefaultPublicKind:    "agent",
		DefaultDisplayLabel:  "Agent",
		DefaultDisplaySource: "Fleet",
		DefaultExpr:          "type == 'agent.transition'",
	},
	{
		Type:                 "agent.handoff",
		Group:                "Agents & Fleet",
		Label:                "Agent Handoffs",
		Description:          "Hand-offs between Fleet coding agents.",
		DefaultPublicKind:    "agent",
		DefaultDisplayLabel:  "Handoff",
		DefaultDisplaySource: "Fleet",
		DefaultExpr:          "type == 'agent.handoff'",
	},
	{
		Type:                 "agent.watch",
		Group:                "Agents & Fleet",
		Label:                "Agent Watch Alerts",
		Description:          "Long-running session watch alerts from Fleet.",
		DefaultPublicKind:    "agent",
		DefaultDisplayLabel:  "Watch",
		DefaultDisplaySource: "Fleet",
		DefaultExpr:          "type == 'agent.watch'",
	},
	{
		Type:                 "memory.proposal",
		Group:                "Agents & Fleet",
		Label:                "Memory Proposals",
		Description:          "New Fleet memory entries proposed from agent turns.",
		DefaultPublicKind:    "agent",
		DefaultDisplayLabel:  "Memory",
		DefaultDisplaySource: "Fleet",
		DefaultExpr:          "type == 'memory.proposal'",
	},
	{
		Type:                 "schedule.timer_due",
		Group:                "Agents & Fleet",
		Label:                "Scheduled Timer Due",
		Description:          "One-shot or cron wakeup jobs fired by Fleet.",
		DefaultPublicKind:    "agent",
		DefaultDisplayLabel:  "Schedule",
		DefaultDisplaySource: "Fleet",
		DefaultExpr:          "type == 'schedule.timer_due'",
	},
	{
		Type:                 "schedule.digest_flush",
		Group:                "Agents & Fleet",
		Label:                "Digest Flush",
		Description:          "Scheduled summary flushes on Fleet.",
		DefaultPublicKind:    "agent",
		DefaultDisplayLabel:  "Digest",
		DefaultDisplaySource: "Fleet",
		DefaultExpr:          "type == 'schedule.digest_flush'",
	},

	// Infra & RSS
	{
		Type:                 "infra.device_degraded",
		Group:                "Infra & RSS",
		Label:                "Mesh Device Degraded",
		Description:          "Tailscale/Nebula mesh node connectivity degradation.",
		DefaultPublicKind:    "infra",
		DefaultDisplayLabel:  "Degraded",
		DefaultDisplaySource: "Mesh",
		DefaultExpr:          "type == 'infra.device_degraded'",
	},
	{
		Type:                 "infra.device_recovered",
		Group:                "Infra & RSS",
		Label:                "Mesh Device Recovered",
		Description:          "Mesh node connectivity restored.",
		DefaultPublicKind:    "infra",
		DefaultDisplayLabel:  "Recovered",
		DefaultDisplaySource: "Mesh",
		DefaultExpr:          "type == 'infra.device_recovered'",
	},
	{
		Type:                 "infra.cert_expiring",
		Group:                "Infra & RSS",
		Label:                "Certificate Expiring",
		Description:          "TLS certificate expiration warnings.",
		DefaultPublicKind:    "infra",
		DefaultDisplayLabel:  "Cert Alert",
		DefaultDisplaySource: "Infra",
		DefaultExpr:          "type == 'infra.cert_expiring'",
	},
	{
		Type:                 "rss.item",
		Group:                "Infra & RSS",
		Label:                "RSS Feed Items",
		Description:          "Items polled from subscribed RSS/Atom feeds in Fleet.",
		DefaultPublicKind:    "rss",
		DefaultDisplayLabel:  "Feed Item",
		DefaultDisplaySource: "RSS",
		DefaultExpr:          "type == 'rss.item'",
	},
	{
		Type:                 "bigboi.interest.synced",
		Group:                "Infra & RSS",
		Label:                "RSS Feed Synced",
		Description:          "Batched summary emitted when RSS/Atom/JSON feeds deliver new or updated items.",
		DefaultPublicKind:    "rss",
		DefaultDisplayLabel:  "Feed Sync",
		DefaultDisplaySource: "RSS",
		DefaultExpr:          "type == 'bigboi.interest.synced'",
	},
}

// KnownStreamEventTypes returns a copy of the grouped Fleet -> Big Boi event type catalog.
func KnownStreamEventTypes() []KnownStreamEventType {
	return slices.Clone(catalogKnownTypes)
}

type persistedEmitConfig struct {
	DisabledTypes []string `json:"disabled_types"`
}

// EventEmitStore persists which outbound Big Boi -> Fleet event types are enabled.
type EventEmitStore struct {
	mu            sync.RWMutex
	path          string
	disabledTypes map[string]bool
}

// NewEventEmitStore initializes an EventEmitStore backed by dataDir/event-emit-config.json (if dataDir != "").
func NewEventEmitStore(dataDir string) *EventEmitStore {
	cleanDir := strings.TrimSpace(dataDir)
	var cfgPath string
	if cleanDir != "" {
		cfgPath = filepath.Join(cleanDir, "event-emit-config.json")
	}
	s := &EventEmitStore{
		path:          cfgPath,
		disabledTypes: make(map[string]bool),
	}
	if cfgPath != "" {
		if raw, err := os.ReadFile(cfgPath); err == nil {
			var persisted persistedEmitConfig
			if json.Unmarshal(raw, &persisted) == nil {
				for _, t := range persisted.DisabledTypes {
					if clean := strings.ToLower(strings.TrimSpace(t)); clean != "" {
						s.disabledTypes[clean] = true
					}
				}
			}
		}
	}
	return s
}

// IsEnabled reports whether sending eventType from Big Boi to Fleet is enabled.
func (s *EventEmitStore) IsEnabled(eventType string) bool {
	if s == nil {
		return true
	}
	clean := strings.ToLower(strings.TrimSpace(eventType))
	if clean == "" {
		return true
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return !s.disabledTypes[clean]
}

// ListOutbound returns all outbound event specs annotated with their current enabled state.
func (s *EventEmitStore) ListOutbound() []OutboundEventSpec {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]OutboundEventSpec, 0, len(catalogOutboundSpecs))
	for _, spec := range catalogOutboundSpecs {
		copySpec := spec
		if copySpec.Transport == "push" {
			copySpec.Enabled = !s.disabledTypes[strings.ToLower(copySpec.Type)]
		}
		out = append(out, copySpec)
	}
	return out
}

// UpdateEnabled merges enabled[eventType] toggles and persists the disabled list atomically.
func (s *EventEmitStore) UpdateEnabled(enabled map[string]bool) ([]OutboundEventSpec, error) {
	pushTypes := make(map[string]bool, len(catalogOutboundSpecs))
	for _, spec := range catalogOutboundSpecs {
		if spec.Transport == "push" {
			pushTypes[strings.ToLower(spec.Type)] = true
		}
	}

	s.mu.Lock()
	for rawType, isOn := range enabled {
		clean := strings.ToLower(strings.TrimSpace(rawType))
		if !pushTypes[clean] {
			continue
		}
		if isOn {
			delete(s.disabledTypes, clean)
		} else {
			s.disabledTypes[clean] = true
		}
	}

	var disabledList []string
	for t, off := range s.disabledTypes {
		if off {
			disabledList = append(disabledList, t)
		}
	}
	slices.Sort(disabledList)
	filePath := s.path
	s.mu.Unlock()

	if filePath != "" {
		if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
			return nil, err
		}
		if disabledList == nil {
			disabledList = []string{}
		}
		payload, err := json.MarshalIndent(persistedEmitConfig{DisabledTypes: disabledList}, "", "  ")
		if err != nil {
			return nil, err
		}
		payload = append(payload, '\n')
		tmpPath := filePath + ".tmp"
		if err := os.WriteFile(tmpPath, payload, 0o600); err != nil {
			return nil, err
		}
		if err := os.Rename(tmpPath, filePath); err != nil {
			return nil, err
		}
	}
	return s.ListOutbound(), nil
}

// FilteringFleetEventEmitter gates outgoing FleetEventEmitter calls via EventEmitStore.
type FilteringFleetEventEmitter struct {
	inner publish.FleetEventEmitter
	store *EventEmitStore
}

// NewFilteringFleetEventEmitter wraps inner so disabled Big Boi -> Fleet event types are skipped.
func NewFilteringFleetEventEmitter(inner publish.FleetEventEmitter, store *EventEmitStore) publish.FleetEventEmitter {
	if inner == nil || store == nil {
		return inner
	}
	if existing, ok := inner.(*FilteringFleetEventEmitter); ok && existing.store == store {
		return existing
	}
	return &FilteringFleetEventEmitter{inner: inner, store: store}
}

// Emit forwards evt to inner only if evt.Type is enabled in store.
func (f *FilteringFleetEventEmitter) Emit(ctx context.Context, evt publish.FleetEventEnvelope) error {
	if f == nil || f.inner == nil {
		return nil
	}
	if f.store != nil && !f.store.IsEnabled(evt.Type) {
		return nil
	}
	return f.inner.Emit(ctx, evt)
}
