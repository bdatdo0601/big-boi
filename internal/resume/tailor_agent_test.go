package resume

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/fleetassistant"
	"github.com/bdatdo0601/big-boi/internal/model"
)

type fakeTailorAgent struct {
	reqs []AgentTailorRequest
	fn   func(req AgentTailorRequest) (AgentTailorResult, error)
}

func (f *fakeTailorAgent) Tailor(_ context.Context, req AgentTailorRequest) (AgentTailorResult, error) {
	f.reqs = append(f.reqs, req)
	return f.fn(req)
}

func TestParseAgentTailorResult(t *testing.T) {
	raw := "Here is your tailored resume:\n```json\n" + `{
  "notes": "Ordered Education first and tightened bullets.",
  "document": {
    "schemaVersion": "1.0.0",
    "header": {"name": "Sample User", "email": "user@example.com"},
    "layout": {"paper": "us-letter", "density": "auto", "fitMode": "auto_density"},
    "sections": [
      {"id": "sec-edu", "kind": "education", "title": "Education", "visible": true, "education": [{"institution": "State U", "studyType": "B.S.", "area": "CS"}]}
    ]
  }
}` + "\n```"

	res, err := ParseAgentTailorResult(raw)
	if err != nil {
		t.Fatalf("ParseAgentTailorResult failed: %v", err)
	}
	if res.Notes != "Ordered Education first and tightened bullets." {
		t.Fatalf("unexpected notes: %q", res.Notes)
	}
	if res.Document.Header.Name != "Sample User" || len(res.Document.Sections) != 1 {
		t.Fatalf("unexpected parsed document: %+v", res.Document)
	}
}

func TestTailorAndCompileOverflowFeedbackAndFallback(t *testing.T) {
	ctx := context.Background()
	runner := NewCLITypstRunner("typst")
	master := sampleMasterPortfolio()

	t.Run("agent returns custom section order and fits on retry after overflow telemetry", func(t *testing.T) {
		var heavyEntries []model.ResumeEntryItem
		for i := range 24 {
			heavyEntries = append(heavyEntries, model.ResumeEntryItem{
				ID:        string(rune('a' + i)),
				Title:     "Staff Distributed Systems Engineer",
				Subtitle:  "Enterprise Platform Systems Inc.",
				DateRange: "2020 - 2026",
				Bullets: []string{
					"Architected multi-region consensus replication clusters across 24 availability zones with sub-10ms failover SLA.",
					"Led migration of 180 stateful microservices from legacy monoliths into isolated Kubernetes control planes.",
					"Reduced cloud compute spend by 38% via custom Go autoscalers, flamegraph profiling, and zero-copy RPC framing.",
					"Established automated canary verification, chaos injection drills, and SLO burn-rate alerting across production clusters.",
				},
			})
		}

		agent := &fakeTailorAgent{
			fn: func(req AgentTailorRequest) (AgentTailorResult, error) {
				doc := PopulateFromPortfolio(req.Master, PopulateOptions{IncludePhone: false, IncludePrivate: false})
				if req.Attempt == 1 {
					// Attempt 1 overflows 1 page.
					doc.Sections[1].Entries = heavyEntries
					return AgentTailorResult{Document: doc, Notes: "Attempt 1 too tall", TopicID: "top-1"}, nil
				}
				// Attempt 2 trims down and puts Education first + adds custom item.
				doc.Sections = []model.ResumeSection{
					doc.Sections[3], // Education
					doc.Sections[1], // Experience
					doc.Sections[0], // Competencies
				}
				doc.Sections[1].Entries = append(doc.Sections[1].Entries, model.ResumeEntryItem{
					ID:        "custom-advisor",
					Title:     "OSS Maintainer",
					Subtitle:  "Community Project",
					DateRange: "2025",
					Bullets:   []string{"Maintained Go compiler plugins."},
				})
				return AgentTailorResult{Document: doc, Notes: "Trimmed and reordered", TopicID: "top-1"}, nil
			},
		}

		variant := model.ResumeVariant{
			ID:             "rv-agent",
			Slug:           "agent-test",
			Name:           "Agent Test",
			TargetCompany:  "Acme",
			RoleTitle:      "Staff Engineer",
			JobDescription: "Distributed systems in Go",
		}
		outcome, err := TailorAndCompile(ctx, master, variant, agent, runner)
		if err != nil {
			t.Fatalf("TailorAndCompile failed: %v", err)
		}
		if !outcome.UsedAgent || len(agent.reqs) != 2 {
			t.Fatalf("expected 2 agent attempts, got used=%v attempts=%d", outcome.UsedAgent, len(agent.reqs))
		}
		if agent.reqs[1].PreviousCompile == nil || agent.reqs[1].PreviousCompile.OverflowPt <= 0 || len(agent.reqs[1].PreviousCompile.SectionHeights) == 0 {
			t.Fatalf("expected exact overflow telemetry on retry, got %+v", agent.reqs[1].PreviousCompile)
		}
		if !outcome.Compiled.FitsOnePage || outcome.Variant.PageCount != 1 {
			t.Fatalf("expected 1 page after retry, got fits=%v pages=%d", outcome.Compiled.FitsOnePage, outcome.Variant.PageCount)
		}
		if outcome.Variant.Document == nil || outcome.Variant.Document.Sections[0].ID != "sec-education" {
			t.Fatalf("expected custom section order preserved, got %+v", outcome.Variant.Document)
		}
		if outcome.Variant.TailoringNotes != "Trimmed and reordered" {
			t.Fatalf("expected tailoring notes updated, got %q", outcome.Variant.TailoringNotes)
		}
	})

	t.Run("agent failure falls back to deterministic Layer 1 compilation without deleting content", func(t *testing.T) {
		agent := &fakeTailorAgent{
			fn: func(_ AgentTailorRequest) (AgentTailorResult, error) {
				return AgentTailorResult{}, errors.New("assistant unreachable")
			},
		}
		variant := model.ResumeVariant{
			ID:   "rv-fallback",
			Slug: "fallback",
			Name: "Fallback",
		}
		outcome, err := TailorAndCompile(ctx, master, variant, agent, runner)
		if err != nil {
			t.Fatalf("fallback failed: %v", err)
		}
		if outcome.UsedAgent || !strings.Contains(outcome.AgentWarning, "assistant unreachable") {
			t.Fatalf("expected agentWarning, got used=%v warn=%q", outcome.UsedAgent, outcome.AgentWarning)
		}
		if !outcome.Compiled.FitsOnePage || outcome.Variant.Document == nil {
			t.Fatalf("expected valid deterministic document and 1-page PDF")
		}
	})

	t.Run("FleetAssistantTailorAgent strips PII from prompt and parses response", func(t *testing.T) {
		var capturedContent string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/channels":
				_, _ = w.Write([]byte(`{"channel":{"id":"big-boi-resume"}}`))
			case r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/messages":
				var body fleetassistant.PostMessageRequest
				_ = json.NewDecoder(r.Body).Decode(&body)
				capturedContent = body.Content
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
							Content: "```json\n{\"notes\":\"Clean\",\"document\":{\"schemaVersion\":\"1.0.0\",\"header\":{\"name\":\"Sample User\"},\"layout\":{\"paper\":\"us-letter\"},\"sections\":[]}}\n```",
						},
					},
				})
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		client := fleetassistant.NewClient(srv.URL, "tok")
		client.PollInterval = 5 * time.Millisecond
		fa := NewFleetAssistantTailorAgent(client, "big-boi-resume")
		res, err := fa.Tailor(ctx, AgentTailorRequest{
			Master:         master,
			Company:        "TestCo",
			RoleTitle:      "Engineer",
			JobDescription: "Go",
			Attempt:        1,
		})
		if err != nil {
			t.Fatalf("FleetAssistantTailorAgent.Tailor failed: %v", err)
		}
		if res.TopicID != "top-pii" || res.Document.Header.Name != "Sample User" {
			t.Fatalf("unexpected agent result: %+v", res)
		}
		if strings.Contains(capturedContent, "555-0199") || strings.Contains(capturedContent, "123 Private Way") || strings.Contains(capturedContent, "90210") {
			t.Fatalf("PII leaked into assistant prompt: %s", capturedContent)
		}
	})
}
