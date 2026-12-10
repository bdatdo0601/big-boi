package resume

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/fleetassistant"
	"github.com/bdatdo0601/big-boi/internal/model"
)

const defaultResumeAssistantChannel = "big-boi-resume"

// AgentTailorRequest carries inputs for one Layer 2 assistant tailoring pass.
type AgentTailorRequest struct {
	Master          model.MasterPortfolio
	CurrentDocument *model.ResumeDocument
	Company         string
	RoleTitle       string
	JobDescription  string
	Prompt          string
	Attempt         int
	PreviousCompile *CompileResult
	TopicID         string
}

// AgentTailorResult is the structured ResumeDocument returned by the assistant.
type AgentTailorResult struct {
	Document model.ResumeDocument `json:"document"`
	Notes    string               `json:"notes,omitempty"`
	TopicID  string               `json:"-"`
}

// TailorAgent authors or refines a ResumeDocument for a target role and 1-page budget.
type TailorAgent interface {
	Tailor(ctx context.Context, req AgentTailorRequest) (AgentTailorResult, error)
}

// TailorOutcome captures the compiled PDF/telemetry and updated variant state.
type TailorOutcome struct {
	Compiled     CompileResult
	Variant      model.ResumeVariant
	UsedAgent    bool
	AgentWarning string
}

// FleetAssistantTailorAgent delegates Layer 2 resume authoring to Fleet Assistant via /v1/assistant/messages.
type FleetAssistantTailorAgent struct {
	Client  *fleetassistant.Client
	Channel string
}

// NewFleetAssistantTailorAgent constructs a FleetAssistantTailorAgent targeting channel.
func NewFleetAssistantTailorAgent(client *fleetassistant.Client, channel string) *FleetAssistantTailorAgent {
	ch := strings.TrimSpace(channel)
	if ch == "" {
		ch = defaultResumeAssistantChannel
	}
	return &FleetAssistantTailorAgent{
		Client:  client,
		Channel: ch,
	}
}

// Tailor asks Fleet Assistant to produce or tighten a complete ResumeDocument JSON payload.
func (a *FleetAssistantTailorAgent) Tailor(ctx context.Context, req AgentTailorRequest) (AgentTailorResult, error) {
	if a == nil || a.Client == nil {
		return AgentTailorResult{}, errors.New("fleet assistant client is not configured")
	}
	ch := strings.TrimSpace(a.Channel)
	if ch == "" {
		ch = defaultResumeAssistantChannel
	}

	var prompt string
	forceNewTopic := true
	topicID := strings.TrimSpace(req.TopicID)
	if req.Attempt <= 1 || topicID == "" {
		prompt = buildInitialTailorPrompt(req)
		topicID = ""
	} else {
		forceNewTopic = false
		prompt = buildOverflowFollowUpPrompt(req)
	}

	reply, resolvedTopicID, err := a.Client.AskAndWait(ctx, fleetassistant.PostMessageRequest{
		Channel:       ch,
		Content:       prompt,
		TopicID:       topicID,
		ForceNewTopic: forceNewTopic,
		AutoApprove:   false,
		ClientContext: &fleetassistant.ClientContext{
			Plugin: "big-boi",
			View:   "resume_tailor",
			Title:  strings.TrimSpace(req.Company + " " + req.RoleTitle),
		},
	})
	if err != nil {
		return AgentTailorResult{}, err
	}
	res, err := ParseAgentTailorResult(reply)
	if err != nil {
		return AgentTailorResult{}, fmt.Errorf("parse assistant tailoring document: %w", err)
	}
	res.TopicID = resolvedTopicID
	return res, nil
}

func sanitizeMasterForAgentPrompt(in model.MasterPortfolio) model.MasterPortfolio {
	out := in
	out.Basic.Phone = ""
	out.Basic.Location.Address = ""
	out.Basic.Location.PostalCode = ""
	return out
}

func buildInitialTailorPrompt(req AgentTailorRequest) string {
	sanitized := sanitizeMasterForAgentPrompt(req.Master)
	masterJSON, _ := json.MarshalIndent(sanitized, "", "  ")

	var b strings.Builder
	b.WriteString("You are Layer 2 of a two-layer US Letter resume builder.\n")
	b.WriteString("Your job is to populate and tailor a complete, self-contained `ResumeDocument` JSON for Layer 1 (Typst).\n\n")
	b.WriteString("RULES:\n")
	b.WriteString("1. Do NOT call `bigboi_compile_resume_pdf`, `bigboi_render_resume_pdf`, or `bigboi_upsert_resume_variant` during this turn.\n")
	b.WriteString("2. Never fabricate employers, titles, dates, degrees, or metrics. You may draw verified metrics from private `evidence[]` and tighten phrasing.\n")
	b.WriteString("3. Follow the compact v1 layout: omit `header.label` and `summary` section unless specifically requested; keep bullets concise (1 line when possible).\n")
	b.WriteString("4. Order `sections[]` strategically for the target role (default v1 order: `key_value` Competencies -> `entries` Experience -> `entries` Research & Side Projects -> `education` Education -> `compact_list` Awards & Affiliations).\n")
	b.WriteString("5. Preserve `sourceRef` (e.g. `portfolio:work:<id>`) for items copied from MasterPortfolio; omit `sourceRef` for custom entries.\n")
	b.WriteString("6. Return ONLY one ```json ... ``` block matching:\n")
	b.WriteString("```json\n")
	b.WriteString(`{
  "notes": "short summary of section order, highlights emphasized, and items trimmed",
  "document": {
    "schemaVersion": "1.0.0",
    "header": {
      "name": "Candidate Name",
      "email": "user@example.com",
      "location": "City, ST",
      "links": [
        {"kind": "github", "label": "handle", "url": "https://github.com/handle"},
        {"kind": "website", "label": "example.com", "url": "https://example.com"}
      ]
    },
    "layout": {
      "paper": "us-letter",
      "density": "auto",
      "fitMode": "auto_density",
      "showHeaderIcons": true
    },
    "sections": [
      {
        "id": "sec-skills",
        "kind": "key_value",
        "title": "Competencies",
        "visible": true,
        "keyValues": [{"id": "sk-1", "sourceRef": "portfolio:skill:...", "label": "Category", "values": ["Go", "SQL"]}]
      },
      {
        "id": "sec-work",
        "kind": "entries",
        "title": "Experience",
        "visible": true,
        "entries": [{"id": "w-1", "sourceRef": "portfolio:work:...", "title": "Role", "subtitle": "Company", "dateRange": "2024 - Present", "bullets": ["Concise impact bullet"]}]
      },
      {
        "id": "sec-education",
        "kind": "education",
        "title": "Education",
        "visible": true,
        "education": [{"id": "e-1", "sourceRef": "portfolio:education:...", "institution": "University", "studyType": "B.S.", "area": "CS", "dateRange": "2020 - 2024", "gpa": "3.9"}]
      },
      {
        "id": "sec-awards",
        "kind": "compact_list",
        "title": "Awards & Affiliations",
        "visible": true,
        "compactItems": [{"id": "a-1", "title": "Award", "entity": "Org", "detail": "1st", "date": "2024"}]
      }
    ]
  }
}`)
	b.WriteString("\n```\n\n")

	if req.Company != "" {
		fmt.Fprintf(&b, "Target Company: %s\n", req.Company)
	}
	if req.RoleTitle != "" {
		fmt.Fprintf(&b, "Role Title: %s\n", req.RoleTitle)
	}
	if strings.TrimSpace(req.Prompt) != "" {
		fmt.Fprintf(&b, "Tailoring Instructions:\n%s\n\n", strings.TrimSpace(req.Prompt))
	}
	if strings.TrimSpace(req.JobDescription) != "" {
		fmt.Fprintf(&b, "Job Description:\n%s\n\n", strings.TrimSpace(req.JobDescription))
	}
	if req.CurrentDocument != nil {
		cur := model.SanitizeDocumentForPublic(*req.CurrentDocument)
		curJSON, _ := json.MarshalIndent(cur, "", "  ")
		fmt.Fprintf(&b, "Current ResumeDocument (refine/reorder/tighten this starting point):\n```json\n%s\n```\n\n", string(curJSON))
	}
	fmt.Fprintf(&b, "Master Portfolio JSON (phone/address stripped; private evidence[] included for impact selection):\n```json\n%s\n```\n", string(masterJSON))
	return b.String()
}

func buildOverflowFollowUpPrompt(req AgentTailorRequest) string {
	var b strings.Builder
	if req.PreviousCompile != nil {
		approxLines := int(math.Ceil(req.PreviousCompile.OverflowPt / 11.5))
		if approxLines < 1 {
			approxLines = 1
		}
		fmt.Fprintf(&b, "Layer 1 compiled your previous ResumeDocument to %d pages on US Letter (even at %q density).\n", req.PreviousCompile.PageCount, req.PreviousCompile.Density.Name)
		fmt.Fprintf(&b, "Overflow: %.1fpt (~%d lines over 1 page). Fill: %.1f%%.\n", req.PreviousCompile.OverflowPt, approxLines, req.PreviousCompile.FillPercent)
		if len(req.PreviousCompile.SectionHeights) > 0 {
			b.WriteString("Measured section heights:\n")
			for _, m := range req.PreviousCompile.SectionHeights {
				fmt.Fprintf(&b, "- %s (%s): %.1fpt (pages %d-%d)\n", m.Title, m.ID, m.HeightPt, m.StartPage, m.EndPage)
			}
		}
	} else {
		b.WriteString("Layer 1 reported your previous ResumeDocument exceeded 1 US Letter page.\n")
	}
	b.WriteString("\nTighten verbose bullets, drop low-signal items or projects, and return ONLY the updated ```json ... ``` block (`{\"notes\": ..., \"document\": ...}`) without calling any MCP tools.")
	return b.String()
}

var (
	jsonFenceRe    = regexp.MustCompile("(?s)```json\\s*(\\{.*?\\})\\s*```")
	genericFenceRe = regexp.MustCompile("(?s)```\\s*(\\{.*?\\})\\s*```")
)

// ParseAgentTailorResult extracts and decodes `{document, notes}` or a bare `ResumeDocument` from an assistant reply.
func ParseAgentTailorResult(reply string) (AgentTailorResult, error) {
	trimmed := strings.TrimSpace(reply)
	if trimmed == "" {
		return AgentTailorResult{}, errors.New("empty assistant reply")
	}

	candidates := make([]string, 0, 3)
	if m := jsonFenceRe.FindStringSubmatch(trimmed); len(m) >= 2 {
		candidates = append(candidates, m[1])
	}
	if m := genericFenceRe.FindStringSubmatch(trimmed); len(m) >= 2 {
		candidates = append(candidates, m[1])
	}
	if start := strings.Index(trimmed, "{"); start >= 0 {
		if end := strings.LastIndex(trimmed, "}"); end > start {
			candidates = append(candidates, trimmed[start:end+1])
		}
	}

	var lastErr error
	for _, cand := range candidates {
		var wrapped struct {
			Document *model.ResumeDocument `json:"document"`
			Notes    string                `json:"notes"`
		}
		if err := json.Unmarshal([]byte(cand), &wrapped); err == nil && wrapped.Document != nil && (wrapped.Document.Header.Name != "" || len(wrapped.Document.Sections) > 0) {
			return AgentTailorResult{
				Document: model.NormalizeDocument(*wrapped.Document),
				Notes:    strings.TrimSpace(wrapped.Notes),
			}, nil
		} else if err != nil {
			lastErr = err
		}

		var bare model.ResumeDocument
		if err := json.Unmarshal([]byte(cand), &bare); err == nil && (bare.Header.Name != "" || len(bare.Sections) > 0) {
			return AgentTailorResult{
				Document: model.NormalizeDocument(bare),
			}, nil
		} else if err != nil {
			lastErr = err
		}
	}
	if lastErr != nil {
		return AgentTailorResult{}, lastErr
	}
	return AgentTailorResult{}, errors.New("no ResumeDocument JSON found in assistant reply")
}

// TailorAndCompile executes optional Layer 2 assistant tailoring followed by deterministic Layer 1 compilation.
// Layer 1 never deletes content; overflow retries pass exact section telemetry back to the assistant.
func TailorAndCompile(
	ctx context.Context,
	master model.MasterPortfolio,
	variant model.ResumeVariant,
	agent TailorAgent,
	runner TypstRunner,
) (TailorOutcome, error) {
	working := cloneResumeVariant(variant)
	isPublic := working.Visibility == "public" || working.IsPublicDefault

	baseDoc := DocumentFromVariant(&master, working)
	if working.Document == nil {
		baseDoc = PopulateFromPortfolio(master, PopulateOptions{
			IncludePhone:   !isPublic,
			IncludePrivate: !isPublic,
			IncludeSummary: false,
			Density:        working.DensityHint,
		})
	}
	if isPublic {
		baseDoc = model.SanitizeDocumentForPublic(baseDoc)
	}

	usedAgent := false
	agentWarning := ""
	currentDoc := baseDoc

	if agent != nil {
		var topicID string
		var prevCompile *CompileResult
		for attempt := 1; attempt <= 3; attempt++ {
			docCopy := model.CloneResumeDocument(currentDoc)
			res, err := agent.Tailor(ctx, AgentTailorRequest{
				Master:          master,
				CurrentDocument: &docCopy,
				Company:         working.TargetCompany,
				RoleTitle:       working.RoleTitle,
				JobDescription:  working.JobDescription,
				Prompt:          working.Prompt,
				Attempt:         attempt,
				PreviousCompile: prevCompile,
				TopicID:         topicID,
			})
			if err != nil {
				agentWarning = err.Error()
				break
			}
			usedAgent = true
			topicID = res.TopicID
			cand := model.NormalizeDocument(res.Document)
			if baseDoc.Header.Phone != "" && cand.Header.Phone == "" && !isPublic {
				cand.Header.Phone = baseDoc.Header.Phone
			}
			if isPublic {
				cand = model.SanitizeDocumentForPublic(cand)
			}
			if res.Notes != "" {
				working.TailoringNotes = res.Notes
			}
			currentDoc = cand

			compiled, cErr := CompileDocument(ctx, currentDoc, runner)
			if cErr != nil {
				return TailorOutcome{}, cErr
			}
			if compiled.FitsOnePage {
				applyCompileResultToVariant(&working, currentDoc, compiled)
				return TailorOutcome{
					Compiled:     compiled,
					Variant:      working,
					UsedAgent:    usedAgent,
					AgentWarning: agentWarning,
				}, nil
			}
			compiledCopy := compiled
			prevCompile = &compiledCopy
		}
	}

	compiled, err := CompileDocument(ctx, currentDoc, runner)
	if err != nil {
		return TailorOutcome{}, err
	}
	applyCompileResultToVariant(&working, currentDoc, compiled)
	return TailorOutcome{
		Compiled:     compiled,
		Variant:      working,
		UsedAgent:    usedAgent,
		AgentWarning: agentWarning,
	}, nil
}

func applyCompileResultToVariant(variant *model.ResumeVariant, doc model.ResumeDocument, compiled CompileResult) {
	norm := model.NormalizeDocument(doc)
	variant.Document = &norm
	variant.PageCount = compiled.PageCount
	variant.DensityHint = compiled.Density.Name
	variant.Render = &model.ResumeRenderMeta{
		PDFAssetKey:     variant.PDFAssetKey,
		PageCount:       compiled.PageCount,
		FitsOnePage:     compiled.FitsOnePage,
		FillPercent:     compiled.FillPercent,
		OverflowPt:      compiled.OverflowPt,
		ResolvedDensity: compiled.Density.Name,
		SectionHeights:  compiled.SectionHeights,
		DocumentHash:    compiled.DocumentHash,
	}
}

func cloneResumeVariant(v model.ResumeVariant) model.ResumeVariant {
	out := v
	if v.HiddenIDs != nil {
		out.HiddenIDs = copyNonNilSlice(v.HiddenIDs)
	}
	if v.Document != nil {
		d := model.CloneResumeDocument(*v.Document)
		out.Document = &d
	}
	if v.Render != nil {
		r := *v.Render
		if v.Render.SectionHeights != nil {
			r.SectionHeights = copyNonNilSlice(v.Render.SectionHeights)
		}
		out.Render = &r
	}
	return out
}
