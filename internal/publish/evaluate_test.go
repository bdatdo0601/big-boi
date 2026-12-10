package publish

import (
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
)

func TestEvaluateFleetEventNestedPayloadAndPrivateGuardrail(t *testing.T) {
	// Nested Fleet events.Event shape for allowlisted public release.
	eval := EvaluateFleetEvent(RawFleetBusEvent{
		ID:        42,
		Type:      "github.release.published",
		Source:    "github",
		Actor:     "bdatdo0601",
		Subject:   "github:bdatdo0601/fleet",
		Title:     "Fleet v2.0.0",
		Summary:   "Plugin-owned sources",
		CreatedAt: "2026-12-10T10:00:00Z",
		Payload: map[string]any{
			"repo":         "bdatdo0601/fleet",
			"repo_private": false,
			"url":          "https://github.com/bdatdo0601/fleet/releases/tag/v2.0.0",
			"visibility":   "public",
		},
	}, nil)

	if eval.Action != model.EventRuleActionAutoPublic || eval.Event == nil || !eval.Event.Public {
		t.Fatalf("expected auto_public release event, got %+v", eval)
	}
	if eval.Event.URL != "https://github.com/bdatdo0601/fleet/releases/tag/v2.0.0" {
		t.Fatalf("expected nested payload URL, got %q", eval.Event.URL)
	}
	if eval.Event.Timestamp != "2026-12-10T10:00:00Z" {
		t.Fatalf("expected created_at mapped to Timestamp, got %q", eval.Event.Timestamp)
	}

	// Same allowlisted repo name with repo_private=true must fail closed into private_review,
	// even if a custom rule attempts auto_public without allowPrivate=true.
	privEval := EvaluateFleetEvent(RawFleetBusEvent{
		ID:        43,
		Type:      "github.release.published",
		Source:    "github",
		Title:     "Secret Release",
		CreatedAt: "2026-12-10T11:00:00Z",
		Payload: map[string]any{
			"repo":         "bdatdo0601/fleet",
			"repo_private": true,
		},
	}, []model.EventRule{
		{
			ID:          "r1",
			Name:        "Auto Fleet",
			Enabled:     true,
			TypePattern: "github.*",
			Repo:        "bdatdo0601/fleet",
			Action:      model.EventRuleActionAutoPublic,
			Priority:    100,
		},
	})
	if privEval.Action != model.EventRuleActionPrivateReview || privEval.Event == nil || privEval.Event.Public {
		t.Fatalf("expected private_review guardrail for repo_private=true, got %+v", privEval)
	}

	// Ignored event returns nil Event.
	ignEval := EvaluateFleetEvent(RawFleetBusEvent{
		ID:     44,
		Type:   "github.pr.comment",
		Source: "github",
		Title:  "Noisy bot comment",
	}, []model.EventRule{
		{
			ID:          "r-ignore",
			Name:        "Ignore PR comments",
			Enabled:     true,
			TypePattern: "github.pr.*",
			Action:      model.EventRuleActionIgnore,
		},
	})
	if ignEval.Action != model.EventRuleActionIgnore || ignEval.Event != nil {
		t.Fatalf("expected ignore with nil event, got %+v", ignEval)
	}
}
