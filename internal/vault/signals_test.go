package vault

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func setupTestSignalsEnv(t *testing.T, signalsCfg VaultSignalsConfig) (*Manager, *SignalsStore, string) {
	t.Helper()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	local := NewLocalConfigStore(filepath.Join(tmp, "plugin-config.json"))
	mgr, err := NewManager(ManagerOptions{
		Store:   local,
		DataDir: tmp,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	if err := mgr.UpdateVaultConfig(context.Background(), VaultConfig{
		Enabled:       true,
		Path:          vaultDir,
		AutoWriteDirs: []string{"Inbox", "Auto"},
		Signals:       signalsCfg,
	}); err != nil {
		t.Fatal(err)
	}

	store, err := OpenSignalsStore(filepath.Join(tmp, "vault-signals.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return mgr, store, vaultDir
}

func TestSignalFilteringAndPromotionThreshold(t *testing.T) {
	t.Parallel()
	mgr, store, vaultDir := setupTestSignalsEnv(t, VaultSignalsConfig{
		Enabled:            true,
		PromotionThreshold: 2,
		MutedSenders:       []string{"noisy@example.com"},
	})
	fixedNow := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	pipe := NewSignalPipeline(SignalPipelineOptions{
		Manager: mgr,
		Store:   store,
		Now:     func() time.Time { return fixedNow },
	})

	// 1. OTP, bot, and muted senders are dropped deterministically.
	for _, tc := range []struct {
		name   string
		evt    IncomingSignalEvent
		reason string
	}{
		{
			name:   "otp",
			evt:    IncomingSignalEvent{Type: "bigboi.imessage.message", Actor: "+15550100199", Summary: "Your verification code is 482910"},
			reason: "otp_filtered",
		},
		{
			name:   "bot",
			evt:    IncomingSignalEvent{Type: "bigboi.github.pr.merged", Actor: "dependabot[bot]", Summary: "Bump deps"},
			reason: "bot_filtered",
		},
		{
			name:   "muted",
			evt:    IncomingSignalEvent{Type: "bigboi.gsuite.email.received", Payload: map[string]any{"from": "Noisy <noisy@example.com>"}, Summary: "Newsletter"},
			reason: "sender_muted",
		},
		{
			name:   "prefix",
			evt:    IncomingSignalEvent{Type: "bigboi.interest.synced", Actor: "rss", Summary: "Synced 10 feeds"},
			reason: "prefix_filtered",
		},
	} {
		accepted, reason, err := pipe.IngestFleetEvent(context.Background(), tc.evt)
		if err != nil || accepted || reason != tc.reason {
			t.Fatalf("%s: expected accepted=false reason=%s, got accepted=%v reason=%s err=%v", tc.name, tc.reason, accepted, reason, err)
		}
	}

	// 2. One-way unknown contact logs Daily note only (touchpoint_count=1 < threshold=2).
	accepted, _, err := pipe.IngestFleetEvent(context.Background(), IncomingSignalEvent{
		Type:      "bigboi.imessage.message",
		DedupeKey: "im-1",
		Summary:   "Hey, quick question about the meetup tomorrow.",
		CreatedAt: "2026-12-14T14:30:00Z",
		Payload: map[string]any{
			"sender":      "555-010-0100",
			"sender_name": "Jordan Lee",
			"is_from_me":  false,
		},
	})
	if err != nil || !accepted {
		t.Fatalf("expected iMessage signal buffered, accepted=%v err=%v", accepted, err)
	}

	runs, err := pipe.FlushNow(context.Background())
	if err != nil || len(runs) != 1 || runs[0].Status != SignalRunStatusApplied {
		t.Fatalf("expected 1 applied run, got runs=%+v err=%v", runs, err)
	}
	dailyPath := filepath.Join(vaultDir, "Auto", "Daily", "2026-12-14.md")
	dailyRaw, err := os.ReadFile(dailyPath)
	if err != nil || !strings.Contains(string(dailyRaw), "Jordan Lee") {
		t.Fatalf("expected Daily note to mention Jordan Lee, raw=%q err=%v", string(dailyRaw), err)
	}
	personPath := filepath.Join(vaultDir, "Auto", "People", "Jordan Lee.md")
	if _, statErr := os.Stat(personPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected Jordan Lee not yet promoted after 1 one-way message")
	}

	// 3. Second touchpoint (or two-way reply) promotes Jordan Lee to Auto/People/.
	_, _, err = pipe.IngestFleetEvent(context.Background(), IncomingSignalEvent{
		Type:      "bigboi.imessage.message",
		DedupeKey: "im-2",
		Summary:   "Sounds great, let us meet at 4pm.",
		CreatedAt: "2026-12-14T15:05:00Z",
		Payload: map[string]any{
			"sender":      "+15550100100",
			"sender_name": "Jordan Lee",
			"is_from_me":  true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runs2, err := pipe.FlushNow(context.Background())
	if err != nil || len(runs2) != 1 || runs2[0].Status != SignalRunStatusApplied {
		t.Fatalf("expected second run applied, got runs=%+v err=%v", runs2, err)
	}
	personRaw, err := os.ReadFile(personPath)
	if err != nil || !strings.Contains(string(personRaw), `phones: ["+15550100100"]`) {
		t.Fatalf("expected promoted person note with normalized E.164 phone, raw=%q err=%v", string(personRaw), err)
	}
}

func TestSignalJevAllActionsExtractionAndUndo(t *testing.T) {
	t.Parallel()
	mgr, store, vaultDir := setupTestSignalsEnv(t, VaultSignalsConfig{
		Enabled:            true,
		PromotionThreshold: 1,
		JevModel:           "typesafe/jev-1.14",
		ExtractModel:       "google/gemini-2.5-flash-lite",
	})

	var handoffCalled atomic.Int32
	openRouterSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/api/alpha/decisions") {
			var req struct {
				State map[string]any `json:"state"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			ex := strings.ToLower(req.State["excerpt"].(string))
			choice := SignalActionTouchpoint
			switch {
			case strings.Contains(ex, "promo"):
				choice = SignalActionIgnore
			case strings.Contains(ex, "joined acme"):
				choice = SignalActionDurableFact
			case strings.Contains(ex, "nebula dns"):
				choice = SignalActionRouteToAgentWiki
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": map[string]any{
					"signal_action": map[string]any{
						"choice":     choice,
						"confidence": 0.91,
					},
				},
			})
			return
		}
		// /v1/chat/completions
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": `{"oneLineSummary":"Alex joined Acme Labs as Staff Engineer","durableFacts":["Joined Acme Labs as Staff Engineer"],"openLoops":["Send benchmark link"],"company":"Acme Labs","topics":["career"],"personDisplayName":"Alex Chen"}`,
					},
				},
			},
		})
	}))
	defer openRouterSrv.Close()

	pipe := NewSignalPipeline(SignalPipelineOptions{
		Manager:           mgr,
		Store:             store,
		OpenRouterAPIKey:  "test-key",
		OpenRouterBaseURL: openRouterSrv.URL + "/api/v1",
		Now:               func() time.Time { return time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC) },
		OnWikiHandoff: func(_ context.Context, _ SignalCluster, _ string, _ []string) {
			handoffCalled.Add(1)
		},
	})

	// 1. Ignore action
	_, _, _ = pipe.IngestFleetEvent(context.Background(), IncomingSignalEvent{
		Type:      "bigboi.gsuite.email.received",
		DedupeKey: "em-ignore",
		CreatedAt: "2026-12-14T16:00:00Z",
		Summary:   "Big winter promo sale",
		Payload:   map[string]any{"from": "Store <deals@example.com>"},
	})
	// 2. Durable fact via calendar + email
	_, _, _ = pipe.IngestFleetEvent(context.Background(), IncomingSignalEvent{
		Type:      "bigboi.gsuite.calendar.upcoming",
		DedupeKey: "cal-alex",
		CreatedAt: "2026-12-14T16:01:00Z",
		Title:     "Coffee with Alex",
		Summary:   "Alex joined Acme Labs as Staff Engineer",
		Payload: map[string]any{
			"attendees": []any{map[string]any{"email": "alex@example.com", "displayName": "Alex Chen"}},
		},
	})
	// 3. Route to agent wiki
	_, _, _ = pipe.IngestFleetEvent(context.Background(), IncomingSignalEvent{
		Type:      "slack.message",
		DedupeKey: "sl-ops",
		CreatedAt: "2026-12-14T16:02:00Z",
		Actor:     "U12345",
		Summary:   "Updated Nebula DNS split-horizon rules",
		Payload:   map[string]any{"user_id": "U12345", "user_name": "Ops Peer"},
	})

	runs, err := pipe.FlushNow(context.Background())
	if err != nil || len(runs) != 3 {
		t.Fatalf("expected 3 runs, got %d err=%v", len(runs), err)
	}
	if handoffCalled.Load() != 1 {
		t.Fatalf("expected 1 wiki handoff callback, got %d", handoffCalled.Load())
	}

	var appliedRun SignalRun
	for _, r := range runs {
		if r.Status == SignalRunStatusApplied {
			appliedRun = r
		}
	}
	if appliedRun.ID == "" {
		t.Fatalf("expected an applied run in %+v", runs)
	}

	alexPath := filepath.Join(vaultDir, "Auto", "People", "Alex Chen.md")
	alexRaw, err := os.ReadFile(alexPath)
	if err != nil || !strings.Contains(string(alexRaw), "Joined Acme Labs as Staff Engineer") {
		t.Fatalf("expected durable fact in Alex Chen.md, got %q err=%v", string(alexRaw), err)
	}

	// Undo must cleanly roll back Alex Chen.md and Daily/2026-12-14.md.
	undone, err := pipe.UndoRun(context.Background(), appliedRun.ID)
	if err != nil || undone.Status != SignalRunStatusUndone {
		t.Fatalf("UndoRun failed: run=%+v err=%v", undone, err)
	}
	if _, statErr := os.Stat(alexPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected Alex Chen.md removed after undo of newly created note")
	}
}

func TestFrontmatterSyncAndMergePeople(t *testing.T) {
	t.Parallel()
	mgr, store, vaultDir := setupTestSignalsEnv(t, VaultSignalsConfig{Enabled: true})
	pipe := NewSignalPipeline(SignalPipelineOptions{Manager: mgr, Store: store})

	// Seed a manually edited Auto/People note and sync it into SQLite.
	if err := os.MkdirAll(filepath.Join(vaultDir, "Auto", "People"), 0o755); err != nil {
		t.Fatal(err)
	}
	noteContent := `---
type: person
name: "Sam Taylor"
emails: ["sam@example.com"]
phones: ["+15550100222"]
handles:
  github: "samtaylor"
company: "[[Companies/ExampleCo]]"
channels: [gmail, github]
last_contact: 2026-12-14
---

# Sam Taylor
`
	if _, err := mgr.WriteFile(context.Background(), "Auto/People/Sam Taylor.md", noteContent); err != nil {
		t.Fatal(err)
	}
	synced, err := pipe.SyncPeopleFromVault(context.Background())
	if err != nil || synced != 1 {
		t.Fatalf("expected 1 synced person, got synced=%d err=%v", synced, err)
	}

	// Subsequent GitHub event from samtaylor must resolve to the exact same person.
	_, _, err = pipe.IngestFleetEvent(context.Background(), IncomingSignalEvent{
		Type:      "bigboi.github.pr.merged",
		DedupeKey: "gh-1",
		Actor:     "samtaylor",
		Summary:   "Merged PR #12",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create a duplicate identity under Slack and merge it into Sam Taylor.
	dup, err := store.ResolveOrCreatePerson(context.Background(), "slack", "U99999", "Sam T.", true, false, "2026-12-14T12:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	people, err := store.ListPeople(context.Background(), "Sam Taylor", 10)
	if err != nil || len(people) != 1 {
		t.Fatalf("expected 1 Sam Taylor record, got %+v err=%v", people, err)
	}
	merged, err := pipe.MergePeople(context.Background(), people[0].ID, dup.ID)
	if err != nil {
		t.Fatalf("MergePeople failed: %v", err)
	}
	if len(merged.Identities) < 4 {
		t.Fatalf("expected merged identities preserved, got %+v", merged.Identities)
	}
}
