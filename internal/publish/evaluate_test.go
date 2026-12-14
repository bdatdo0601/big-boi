package publish

import (
	"testing"

	"github.com/bdatdo0601/big-boi/internal/model"
)

func TestEvaluateFleetEventNestedPayloadAndPrivateGuardrail(t *testing.T) {
	// Strict opt-in: unmatched event defaults to private_review when no explicit rule matches.
	releaseRaw := RawFleetBusEvent{
		ID:        42,
		Type:      "github.release.published",
		Source:    "github",
		Actor:     "example-user",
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
	}
	defaultEval := EvaluateFleetEvent(releaseRaw, nil)
	if defaultEval.Action != model.EventRuleActionPrivateReview || defaultEval.Event == nil || defaultEval.Event.Public {
		t.Fatalf("expected strict opt-in private_review with nil rules, got %+v", defaultEval)
	}

	eval := EvaluateFleetEvent(releaseRaw, []model.EventRule{
		{
			ID:          "r-rel",
			Name:        "Auto Releases",
			Enabled:     true,
			MatchMode:   model.EventRuleMatchModeRegex,
			TypePattern: `^github\.release\.published$`,
			Action:      model.EventRuleActionAutoPublic,
			Priority:    60,
		},
	})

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

func TestRegexRulesValidationAndReevaluation(t *testing.T) {
	if err := ValidateEventRule(model.EventRule{
		Name:        "Bad regex",
		Action:      model.EventRuleActionAutoPublic,
		MatchMode:   model.EventRuleMatchModeRegex,
		TypePattern: "^github\\.([unclosed$",
	}); err == nil {
		t.Fatal("expected ValidateEventRule to reject invalid regex")
	}

	rules := []model.EventRule{
		{
			ID:           "r-bots",
			Name:         "Ignore Bots",
			Enabled:      true,
			MatchMode:    model.EventRuleMatchModeRegex,
			TitlePattern: `dependabot|renovate|\[bot\]`,
			Action:       model.EventRuleActionIgnore,
			Priority:     100,
		},
		{
			ID:          "r-merged-prs",
			Name:        "Auto Publish Merged PRs",
			Enabled:     true,
			MatchMode:   model.EventRuleMatchModeRegex,
			TypePattern: `^github\.(pr\.merged|release\.published)$`,
			Repo:        `^example-user/(big-boi|fleet|other-public)$`,
			Action:      model.EventRuleActionAutoPublic,
			Priority:    50,
		},
		{
			ID:          "r-slash-regex",
			Name:        "Slash Regex Demo",
			Enabled:     true,
			MatchMode:   model.EventRuleMatchModeGlob,
			TypePattern: `/^bluesky\.post$/i`,
			Action:      model.EventRuleActionAutoPublic,
			Priority:    40,
		},
	}

	prEval := EvaluateFleetEvent(RawFleetBusEvent{
		ID:        501,
		Type:      "github.pr.merged",
		Source:    "github",
		Title:     "feat: regex rules UI",
		CreatedAt: "2026-12-10T12:00:00Z",
		Payload: map[string]any{
			"repo":         "example-user/other-public",
			"repo_private": false,
		},
	}, rules)
	if prEval.Action != model.EventRuleActionAutoPublic || prEval.RuleID != "r-merged-prs" || prEval.Event == nil || !prEval.Event.Public {
		t.Fatalf("expected r-merged-prs auto_public match, got %+v", prEval)
	}

	botEval := EvaluateFleetEvent(RawFleetBusEvent{
		ID:     502,
		Type:   "github.pr.merged",
		Source: "github",
		Title:  "chore(deps): bump vite by dependabot[bot]",
		Payload: map[string]any{
			"repo":         "example-user/big-boi",
			"repo_private": false,
		},
	}, rules)
	if botEval.Action != model.EventRuleActionIgnore || botEval.RuleID != "r-bots" {
		t.Fatalf("expected bot PR to be ignored first by priority, got %+v", botEval)
	}

	slashEval := EvaluateFleetEvent(RawFleetBusEvent{
		ID:     503,
		Type:   "bluesky.post",
		Source: "bluesky",
		Title:  "Hello world",
	}, rules)
	if slashEval.Action != model.EventRuleActionAutoPublic || slashEval.RuleID != "r-slash-regex" {
		t.Fatalf("expected /.../i pattern to work in glob mode, got %+v", slashEval)
	}

	// ReevaluateEvent preserves RepoPrivate=true guardrail when re-evaluating stored events.
	storedPriv := model.Event{
		ID:          "pub-evt-priv",
		Kind:        "github.pr.merged",
		RawType:     "github.pr.merged",
		Source:      "example-user/big-boi",
		Repo:        "example-user/big-boi",
		RepoPrivate: true,
		Title:       "Private fix",
		Public:      false,
		Timestamp:   "2026-12-10T12:00:00Z",
	}
	reEvalPriv := ReevaluateEvent(storedPriv, rules)
	if reEvalPriv.Action != model.EventRuleActionPrivateReview || reEvalPriv.Event == nil || reEvalPriv.Event.Public {
		t.Fatalf("expected private repo event to remain private_review on re-evaluation, got %+v", reEvalPriv)
	}
}

func TestCompileEventRulesBatchParity(t *testing.T) {
	rules := []model.EventRule{
		{
			ID:           "r-ignore-bot",
			Name:         "Ignore bots",
			Enabled:      true,
			MatchMode:    model.EventRuleMatchModeRegex,
			TitlePattern: `\[bot\]`,
			Action:       model.EventRuleActionIgnore,
			Priority:     100,
		},
		{
			ID:          "r-pr",
			Name:        "Auto PR",
			Enabled:     true,
			MatchMode:   model.EventRuleMatchModeRegex,
			TypePattern: `^github\.pr\.merged$`,
			Action:      model.EventRuleActionAutoPublic,
			Priority:    50,
		},
		{
			ID:          "r-paused",
			Name:        "Paused Rule",
			Enabled:     false,
			MatchMode:   model.EventRuleMatchModeRegex,
			TypePattern: ".*",
			Action:      model.EventRuleActionIgnore,
			Priority:    999,
		},
	}

	compiled := CompileEventRules(rules)
	inputs := []RawFleetBusEvent{
		{ID: 1, Type: "github.pr.merged", Source: "github", Title: "Fast rule reapply"},
		{ID: 2, Type: "github.pr.merged", Source: "github", Title: "chore: dependabot[bot]"},
		{ID: 3, Type: "github.push", Source: "github", Title: "WIP push"},
	}

	for _, in := range inputs {
		want := EvaluateFleetEvent(in, rules)
		got := compiled.Evaluate(in)
		if got.Action != want.Action || got.RuleID != want.RuleID {
			t.Fatalf("compiled parity mismatch for id=%d: got (%s,%s) want (%s,%s)", in.ID, got.Action, got.RuleID, want.Action, want.RuleID)
		}
	}
}

func TestReevaluatePreservesPublishedGitHubRelease(t *testing.T) {
	allowlisted := model.Event{
		ID:          "pub-evt-rel1",
		Kind:        "github.release.published",
		RawType:     "github.release",
		Source:      "github",
		Repo:        "bdatdo0601/big-boi",
		RepoPrivate: false,
		Title:       "v1.2.3",
		Public:      true,
		Timestamp:   "2026-12-10T10:00:00Z",
	}
	evalDefault := ReevaluateEvent(allowlisted, nil)
	if evalDefault.Action != model.EventRuleActionPrivateReview || evalDefault.Event == nil {
		t.Fatalf("expected stored published release without matching rule to stay private_review (not ignored), got %+v", evalDefault)
	}

	relRule := []model.EventRule{{
		ID:          "r-rel",
		Name:        "Releases",
		Enabled:     true,
		MatchMode:   model.EventRuleMatchModeRegex,
		TypePattern: `^github\.release(\.published)?$`,
		Action:      model.EventRuleActionAutoPublic,
		Priority:    60,
	}}
	evalRule := ReevaluateEvent(allowlisted, relRule)
	if evalRule.Action != model.EventRuleActionAutoPublic || evalRule.Event == nil || !evalRule.Event.Public {
		t.Fatalf("expected stored published release matching explicit rule to remain auto_public, got %+v", evalRule)
	}

	otherRepo := allowlisted
	otherRepo.ID = "pub-evt-rel2"
	otherRepo.Repo = "other/repo"
	otherRepo.Public = false
	evalOther := ReevaluateEvent(otherRepo, nil)
	if evalOther.Action != model.EventRuleActionPrivateReview || evalOther.Event == nil {
		t.Fatalf("expected stored published release for non-allowlisted repo to stay private_review (not ignored), got %+v", evalOther)
	}

	tsEvt := RawFleetBusEvent{
		Type:    "bluesky.post",
		Source:  "bluesky",
		Title:   "Payload timestamp check",
		Payload: map[string]any{"timestamp": "2026-12-10T10:00:00Z"},
	}
	if got := tsEvt.EffectiveTimestamp(); got != "2026-12-10T10:00:00Z" {
		t.Fatalf("expected payload.timestamp fallback, got %q", got)
	}

	xEval := EvaluateFleetEvent(RawFleetBusEvent{
		ID:        504,
		Type:      "x.post",
		Source:    "x",
		Title:     "Hello from X",
		Timestamp: "2026-12-11T10:00:00Z",
	}, nil)
	if xEval.Event == nil || xEval.Event.Kind != "thought.posted" {
		t.Fatalf("expected x.post default public kind to map to thought.posted, got %+v", xEval)
	}
}

func TestEvaluateBigBoiGitHubEvents(t *testing.T) {
	prEval := EvaluateFleetEvent(RawFleetBusEvent{
		ID:        601,
		Type:      "bigboi.github.pr.merged",
		Source:    "github",
		Repo:      "example-user/big-boi",
		Title:     "PR #190 closed (example-user/big-boi)",
		Summary:   "feat: unify github source",
		Timestamp: "2026-12-14T10:00:00Z",
	}, nil)
	if prEval.Action != model.EventRuleActionPrivateReview || prEval.Event == nil || prEval.Event.Kind != "github.pr.merged" {
		t.Fatalf("expected bigboi.github.pr.merged to map kind=github.pr.merged with private_review, got %+v", prEval)
	}

	relPublished := EvaluateFleetEvent(RawFleetBusEvent{
		ID:        602,
		Type:      "bigboi.github.release",
		Source:    "github",
		Repo:      "example-user/big-boi",
		Title:     "Release v2.0.0 (published) on example-user/big-boi",
		Payload:   map[string]any{"action": "published"},
		Timestamp: "2026-12-14T10:01:00Z",
	}, nil)
	if relPublished.Action != model.EventRuleActionPrivateReview || relPublished.Event == nil || relPublished.Event.Kind != "github.release.published" {
		t.Fatalf("expected published bigboi.github.release to map kind=github.release.published, got %+v", relPublished)
	}

	relEdited := EvaluateFleetEvent(RawFleetBusEvent{
		ID:        603,
		Type:      "bigboi.github.release",
		Source:    "github",
		Repo:      "example-user/big-boi",
		Title:     "Release v2.0.0 (edited) on example-user/big-boi",
		Payload:   map[string]any{"action": "edited"},
		Timestamp: "2026-12-14T10:02:00Z",
	}, nil)
	if relEdited.Action != model.EventRuleActionIgnore {
		t.Fatalf("expected edited bigboi.github.release to be ignored, got %+v", relEdited)
	}

	wfNoise := EvaluateFleetEvent(RawFleetBusEvent{
		ID:        604,
		Type:      "bigboi.github.workflow_job",
		Source:    "github",
		Repo:      "example-user/big-boi",
		Title:     "Workflow job build (completed)",
		Timestamp: "2026-12-14T10:03:00Z",
	}, nil)
	if wfNoise.Action != model.EventRuleActionIgnore {
		t.Fatalf("expected bigboi.github.workflow_job to be ignored as noisy, got %+v", wfNoise)
	}
}
