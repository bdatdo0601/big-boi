package model

import (
	"strings"
	"testing"
)

func TestFormatPublicEventAcrossTypes(t *testing.T) {
	t.Run("github merged pr promotes pr title and shortens repo", func(t *testing.T) {
		evt := Event{
			ID:        "pub-evt-1",
			Kind:      "github.pr.merged",
			RawType:   "github.pr.merged",
			Source:    "example-user/big-boi",
			Repo:      "example-user/big-boi",
			Title:     "PR #150 closed (example-user/big-boi)",
			Summary:   "perf(events,studio): speed up event type apply/ignore and rule re-evaluation",
			URL:       "https://github.com/example-user/big-boi/pull/150",
			Public:    true,
			Timestamp: "2026-12-10T12:48:37Z",
		}
		pe := ToPublicEvent(evt)
		if pe == nil {
			t.Fatal("expected non-nil PublicEvent")
		}
		if pe.DisplayLabel != "Shipped" || pe.DisplaySource != "big-boi" {
			t.Fatalf("unexpected label/source: %+v", pe)
		}
		if pe.Title != "Speed up event type apply/ignore and rule re-evaluation" {
			t.Fatalf("expected clean promoted PR title, got %q", pe.Title)
		}
		if pe.Summary != "Merged PR #150 in big-boi" {
			t.Fatalf("expected contextual PR summary, got %q", pe.Summary)
		}
	})

	t.Run("github release formats headline and strips markdown summary", func(t *testing.T) {
		pe := ToPublicEvent(Event{
			ID:        "pub-evt-2",
			Kind:      "github.release.published",
			Source:    "example-user/fleet",
			Repo:      "example-user/fleet",
			Title:     "Release v2.1.0 published (example-user/fleet)",
			Summary:   "## What's New\n- Faster [plugin webhooks](https://example.com) via `events.db` cursors.",
			Public:    true,
			Timestamp: "2026-12-10T10:00:00Z",
		})
		if pe == nil || pe.Title != "Released fleet v2.1.0" || pe.DisplayLabel != "Release" {
			t.Fatalf("unexpected release projection: %+v", pe)
		}
		if strings.Contains(pe.Summary, "##") || strings.Contains(pe.Summary, "https://") || !strings.Contains(pe.Summary, "plugin webhooks") {
			t.Fatalf("expected markdown stripped cleanly from summary, got %q", pe.Summary)
		}
	})

	t.Run("short bluesky post deduplicates summary", func(t *testing.T) {
		pe := ToPublicEvent(Event{
			ID:        "pub-evt-3",
			Kind:      "thought.posted",
			RawType:   "bluesky.post",
			Source:    "bluesky",
			Title:     "Shipping regex event filters today!",
			Summary:   "Shipping regex event filters today!",
			Public:    true,
			Timestamp: "2026-12-10T09:00:00Z",
		})
		if pe == nil || pe.DisplayLabel != "Note" || pe.DisplaySource != "Bluesky" {
			t.Fatalf("unexpected bluesky labels: %+v", pe)
		}
		if pe.Summary != "" {
			t.Fatalf("expected duplicate summary omitted on short note, got %q", pe.Summary)
		}
	})

	t.Run("short x post deduplicates summary", func(t *testing.T) {
		pe := ToPublicEvent(Event{
			ID:        "pub-evt-x-1",
			Kind:      "thought.posted",
			RawType:   "x.post",
			Source:    "x",
			Title:     "Shipping X timeline polling today!",
			Summary:   "Shipping X timeline polling today!",
			Public:    true,
			Timestamp: "2026-12-11T09:00:00Z",
		})
		if pe == nil || pe.DisplayLabel != "Note" || pe.DisplaySource != "X" {
			t.Fatalf("unexpected x labels: %+v", pe)
		}
		if pe.Summary != "" {
			t.Fatalf("expected duplicate summary omitted on short x note, got %q", pe.Summary)
		}
		if got := FormatEventSource("pull:x", ""); got != "X" {
			t.Fatalf("expected pull:x to format as X, got %q", got)
		}
	})

	t.Run("custom publicKind preserves label and omits duplicate summary", func(t *testing.T) {
		pe := ToPublicEvent(Event{
			ID:        "pub-evt-4",
			Kind:      "Launch",
			Source:    "rss",
			Title:     "Big Boi v2 Architecture Notes",
			Summary:   "Big Boi v2 Architecture Notes",
			Public:    true,
			Timestamp: "2026-12-10T08:00:00Z",
		})
		if pe == nil || pe.EffectiveDisplayLabel() != "Launch" || pe.EffectiveDisplaySource() != "RSS" || pe.Summary != "" {
			t.Fatalf("unexpected custom event formatting: %+v", pe)
		}
		if got := FormatEventSource("pull:bluesky", ""); got != "Bluesky" {
			t.Fatalf("expected pull:bluesky to format as Bluesky, got %q", got)
		}
	})

	t.Run("bigboi.github.pr.merged and bigboi.github.release format identically to github.*", func(t *testing.T) {
		pr := ToPublicEvent(Event{
			ID:        "pub-evt-bb-pr",
			Kind:      "bigboi.github.pr.merged",
			RawType:   "bigboi.github.pr.merged",
			Source:    "github",
			Repo:      "example-user/big-boi",
			Title:     "PR #192 closed (example-user/big-boi)",
			Summary:   "fix: deduplicate github source",
			Public:    true,
			Timestamp: "2026-12-14T10:00:00Z",
		})
		if pr == nil || pr.DisplayLabel != "Shipped" || pr.DisplaySource != "big-boi" || pr.Title != "Deduplicate github source" {
			t.Fatalf("unexpected bigboi.github.pr.merged projection: %+v", pr)
		}

		rel := ToPublicEvent(Event{
			ID:        "pub-evt-bb-rel",
			Kind:      "bigboi.github.release",
			RawType:   "bigboi.github.release",
			Source:    "github",
			Repo:      "example-user/big-boi",
			Title:     "Release v3.0.0 published (example-user/big-boi)",
			Summary:   "First unified release",
			Public:    true,
			Timestamp: "2026-12-14T10:05:00Z",
		})
		if rel == nil || rel.DisplayLabel != "Release" || rel.Title != "Released big-boi v3.0.0" {
			t.Fatalf("unexpected bigboi.github.release projection: %+v", rel)
		}
	})
}
