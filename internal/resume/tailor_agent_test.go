package resume

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/fleetassistant"
	"github.com/bdatdo0601/big-boi/internal/model"
)

type stubTailorAgent struct {
	mu       sync.Mutex
	requests []AgentTailorRequest
	fn       func(req AgentTailorRequest) (AgentTailorPlan, error)
}

func (s *stubTailorAgent) Tailor(_ context.Context, req AgentTailorRequest) (AgentTailorPlan, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	return s.fn(req)
}

func TestParseAgentTailorPlan(t *testing.T) {
	reply := "Here is your plan:\n```json\n{\"label\":\"Staff Systems Engineer\",\"hidden_ids\":[\"proj-2\"],\"notes\":\"Cut proj-2\"}\n```\nDone."
	plan, err := ParseAgentTailorPlan(reply)
	if err != nil {
		t.Fatalf("ParseAgentTailorPlan failed: %v", err)
	}
	if plan.Label != "Staff Systems Engineer" || len(plan.HiddenIDs) != 1 || plan.HiddenIDs[0] != "proj-2" || plan.Notes != "Cut proj-2" {
		t.Fatalf("unexpected plan: %+v", plan)
	}

	rawOnly := `{"summary":"Focused summary","density_hint":"COMPACT"}`
	plan2, err := ParseAgentTailorPlan(rawOnly)
	if err != nil {
		t.Fatalf("ParseAgentTailorPlan raw failed: %v", err)
	}
	if plan2.DensityHint != "compact" {
		t.Fatalf("expected normalized compact density, got %q", plan2.DensityHint)
	}
}

func TestTailorAndPackSinglePageFirstPassAndOverflowRetry(t *testing.T) {
	if _, err := exec.LookPath("typst"); err != nil {
		t.Fatalf("typst CLI required: %v", err)
	}
	ctx := context.Background()
	runner := NewCLITypstRunner("typst")

	t.Run("first pass fits 1 page", func(t *testing.T) {
		master := makePortfolioFixture(2, 3, 2)
		variant := model.ResumeVariant{
			ID:             "rv-1",
			Slug:           "systems",
			Name:           "Systems",
			TargetCompany:  "Vercel",
			RoleTitle:      "Staff Engineer",
			JobDescription: "Distributed Go systems",
			HiddenIDs:      []string{"proj-1"},
		}
		agent := &stubTailorAgent{
			fn: func(req AgentTailorRequest) (AgentTailorPlan, error) {
				if req.Attempt != 1 {
					t.Fatalf("unexpected attempt %d", req.Attempt)
				}
				return AgentTailorPlan{
					Label:          "Staff Systems Engineer",
					HiddenIDs:      []string{"work-1"},
					WorkHighlights: map[string][]string{"work-0": {"Built Go service cutting p99 by 40%."}},
					Notes:          "Removed work-1 to highlight recent Go work.",
					TopicID:        "top-1",
				}, nil
			},
		}

		outcome, err := TailorAndPackSinglePage(ctx, master, variant, agent, runner)
		if err != nil {
			t.Fatalf("TailorAndPackSinglePage failed: %v", err)
		}
		if !outcome.UsedAgent || outcome.AgentWarning != "" {
			t.Fatalf("expected clean agent usage, got used=%v warn=%q", outcome.UsedAgent, outcome.AgentWarning)
		}
		if outcome.Compiled.PageCount != 1 {
			t.Fatalf("expected 1 page, got %d", outcome.Compiled.PageCount)
		}
		if len(outcome.Compiled.FittedResume.Work) != 1 || outcome.Compiled.FittedResume.Work[0].ID != "work-0" {
			t.Fatalf("expected only work-0 kept, got %+v", outcome.Compiled.FittedResume.Work)
		}
		if len(outcome.Compiled.FittedResume.Projects) != 1 || outcome.Compiled.FittedResume.Projects[0].ID != "proj-0" {
			t.Fatalf("expected initial hidden proj-1 respected, got %+v", outcome.Compiled.FittedResume.Projects)
		}
		if outcome.Variant.TailoringNotes != "Removed work-1 to highlight recent Go work." {
			t.Fatalf("missing tailoring notes: %q", outcome.Variant.TailoringNotes)
		}
	})

	t.Run("second pass trims overflow to 1 page", func(t *testing.T) {
		master := makePortfolioFixture(6, 5, 5)
		variant := model.ResumeVariant{
			ID:             "rv-2",
			Slug:           "overflow",
			Name:           "Overflow Test",
			JobDescription: "Backend Go",
		}
		agent := &stubTailorAgent{
			fn: func(req AgentTailorRequest) (AgentTailorPlan, error) {
				if req.Attempt == 1 {
					return AgentTailorPlan{
						Summary: "Too much detail kept on pass 1.",
						Notes:   "Pass 1",
						TopicID: "top-retry",
					}, nil
				}
				if req.PreviousPageCount <= 1 || req.TopicID != "top-retry" {
					t.Fatalf("expected overflow context on pass 2, got pages=%d topic=%q", req.PreviousPageCount, req.TopicID)
				}
				return AgentTailorPlan{
					HiddenIDs: []string{"work-3", "work-4", "work-5", "proj-2", "proj-3", "proj-4"},
					WorkHighlights: map[string][]string{
						"work-0": {"Led distributed Go backend."},
						"work-1": {"Built telemetry pipeline."},
						"work-2": {"Reduced latency 30%."},
					},
					Notes:   "Pass 2 removed older roles and excess projects.",
					TopicID: "top-retry",
				}, nil
			},
		}

		outcome, err := TailorAndPackSinglePage(ctx, master, variant, agent, runner)
		if err != nil {
			t.Fatalf("TailorAndPackSinglePage overflow retry failed: %v", err)
		}
		if len(agent.requests) != 2 {
			t.Fatalf("expected 2 agent attempts, got %d", len(agent.requests))
		}
		if outcome.Compiled.PageCount != 1 {
			t.Fatalf("expected 1 page after pass 2, got %d", outcome.Compiled.PageCount)
		}
		if outcome.Variant.TailoringNotes != "Pass 2 removed older roles and excess projects." {
			t.Fatalf("unexpected notes: %q", outcome.Variant.TailoringNotes)
		}
	})

	t.Run("fallback packs 1 page when agent fails", func(t *testing.T) {
		master := makePortfolioFixture(5, 5, 5)
		variant := model.ResumeVariant{
			ID:             "rv-3",
			Slug:           "fallback",
			Name:           "Fallback",
			JobDescription: "Distributed systems",
		}
		agent := &stubTailorAgent{
			fn: func(_ AgentTailorRequest) (AgentTailorPlan, error) {
				return AgentTailorPlan{}, errors.New("fleet assistant offline")
			},
		}

		outcome, err := TailorAndPackSinglePage(ctx, master, variant, agent, runner)
		if err != nil {
			t.Fatalf("TailorAndPackSinglePage fallback failed: %v", err)
		}
		if outcome.UsedAgent {
			t.Fatal("expected UsedAgent=false when attempt 1 failed")
		}
		if !strings.Contains(outcome.AgentWarning, "fleet assistant offline") {
			t.Fatalf("expected agent warning, got %q", outcome.AgentWarning)
		}
		if outcome.Compiled.PageCount != 1 {
			t.Fatalf("expected fallback 1 page, got %d", outcome.Compiled.PageCount)
		}
	})
}

func TestFleetAssistantTailorAgentStripsPIIAndParsesReply(t *testing.T) {
	var capturedPrompt string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/channels":
			_, _ = w.Write([]byte(`{"channel":{"id":"big-boi-resume"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/messages":
			var req fleetassistant.PostMessageRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			capturedPrompt = req.Content
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"message":{"id":1,"channel_id":"big-boi-resume","topic_id":"top-pii","role":"user","content":"ok"},"event":{"id":2}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/assistant/messages":
			_ = json.NewEncoder(w).Encode(fleetassistant.MessagesResponse{
				Channel: "big-boi-resume",
				TopicID: "top-pii",
				Messages: []fleetassistant.Message{
					{
						ID:      2,
						Role:    "assistant",
						TopicID: "top-pii",
						Content: "```json\n{\"hidden_ids\":[\"proj-0\"],\"notes\":\"Kept essentials\"}\n```",
					},
				},
			})
		}
	}))
	defer srv.Close()

	client := fleetassistant.NewClient(srv.URL, "tok")
	client.PollInterval = 5 * time.Millisecond
	agent := NewFleetAssistantTailorAgent(client, "")

	master := makePortfolioFixture(1, 2, 1)
	plan, err := agent.Tailor(context.Background(), AgentTailorRequest{
		Master:         master,
		Company:        "Anthropic",
		RoleTitle:      "Engineer",
		JobDescription: "Go systems",
		Attempt:        1,
	})
	if err != nil {
		t.Fatalf("Tailor failed: %v", err)
	}
	if len(plan.HiddenIDs) != 1 || plan.HiddenIDs[0] != "proj-0" {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if strings.Contains(capturedPrompt, "555-SECRET") || strings.Contains(capturedPrompt, "123 Private St") || strings.Contains(capturedPrompt, "90210") {
		t.Fatalf("prompt leaked private PII fields: %s", capturedPrompt)
	}
}
