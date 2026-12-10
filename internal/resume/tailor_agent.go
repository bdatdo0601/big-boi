package resume

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/fleetassistant"
	"github.com/bdatdo0601/big-boi/internal/model"
)

const defaultResumeAssistantChannel = "big-boi-resume"

// AgentTailorRequest carries inputs for one agent resume-tailoring pass.
type AgentTailorRequest struct {
	Master            model.MasterPortfolio
	Company           string
	RoleTitle         string
	JobDescription    string
	Prompt            string
	DensityHint       string
	InitialHiddenIDs  []string
	InitialOverrides  *model.ResumeOverrides
	Attempt           int
	PreviousPageCount int
	PreviousResume    *model.PublicPortfolio
	TopicID           string
}

// AgentTailorPlan is the structured tailoring decision returned by the agent.
type AgentTailorPlan struct {
	Label             string              `json:"label,omitempty"`
	Summary           string              `json:"summary,omitempty"`
	HiddenIDs         []string            `json:"hidden_ids,omitempty"`
	WorkOrder         []string            `json:"work_order,omitempty"`
	WorkHighlights    map[string][]string `json:"work_highlights,omitempty"`
	ProjectOrder      []string            `json:"project_order,omitempty"`
	ProjectHighlights map[string][]string `json:"project_highlights,omitempty"`
	SkillOrder        []string            `json:"skill_order,omitempty"`
	DensityHint       string              `json:"density_hint,omitempty"`
	Notes             string              `json:"notes,omitempty"`
	TopicID           string              `json:"-"`
}

// TailorAgent decides which resume items to emphasize, rewrite, or remove to fit 1 US Letter page.
type TailorAgent interface {
	Tailor(ctx context.Context, req AgentTailorRequest) (AgentTailorPlan, error)
}

// TailorOutcome captures the compiled 1-page PDF and updated variant metadata.
type TailorOutcome struct {
	Compiled     CompiledResult
	Variant      model.ResumeVariant
	UsedAgent    bool
	AgentWarning string
}

// FleetAssistantTailorAgent delegates resume tailoring to Fleet Assistant via /v1/assistant/messages.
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

// Tailor asks Fleet Assistant to select and tighten resume content for a single US Letter page.
func (a *FleetAssistantTailorAgent) Tailor(ctx context.Context, req AgentTailorRequest) (AgentTailorPlan, error) {
	if a == nil || a.Client == nil {
		return AgentTailorPlan{}, errors.New("fleet assistant client is not configured")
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
		return AgentTailorPlan{}, err
	}
	plan, err := ParseAgentTailorPlan(reply)
	if err != nil {
		return AgentTailorPlan{}, fmt.Errorf("parse assistant tailoring plan: %w", err)
	}
	plan.TopicID = resolvedTopicID
	return plan, nil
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
	b.WriteString("You are tailoring the candidate's resume to fit strictly on 1 US Letter page (8.5\" x 11\") in Typst.\n\n")
	b.WriteString("CRITICAL RULES:\n")
	b.WriteString("1. Do NOT call `bigboi_render_resume_pdf` or `bigboi_upsert_resume_variant` during this turn. Big Boi will compile Typst using your JSON plan.\n")
	b.WriteString("2. Never fabricate employers, job titles, dates, degrees, or metrics. You may tighten wording and draw verified details from private `evidence[]` or vault brag notes.\n")
	b.WriteString("3. Aggressively remove unnecessary or low-relevance roles, projects, skills, awards, and excess bullets so everything fits comfortably on 1 US Letter page.\n")
	b.WriteString("4. Return ONLY one ```json ... ``` code block matching this schema:\n")
	b.WriteString("```json\n")
	b.WriteString(`{
  "label": "optional tailored headline",
  "summary": "concise 1-2 line tailored summary (or empty string to omit)",
  "hidden_ids": ["ids of unnecessary work, project, skill, education, or award entries to hide"],
  "work_order": ["ordered work IDs to keep"],
  "work_highlights": {"work-id": ["concise bullet 1", "concise bullet 2"]},
  "project_order": ["ordered project IDs to keep"],
  "project_highlights": {"project-id": ["concise bullet"]},
  "skill_order": ["ordered skill IDs to keep"],
  "density_hint": "auto | comfortable | balanced | compact",
  "notes": "short summary of what was emphasized and what was removed"
}`)
	b.WriteString("\n```\n\n")

	if req.Company != "" {
		fmt.Fprintf(&b, "Target Company: %s\n", req.Company)
	}
	if req.RoleTitle != "" {
		fmt.Fprintf(&b, "Role Title: %s\n", req.RoleTitle)
	}
	if req.DensityHint != "" {
		fmt.Fprintf(&b, "Requested Density Hint: %s\n", req.DensityHint)
	}
	if len(req.InitialHiddenIDs) > 0 {
		fmt.Fprintf(&b, "User Hidden IDs (must stay hidden): %s\n", strings.Join(req.InitialHiddenIDs, ", "))
	}
	if req.InitialOverrides != nil {
		ovJSON, _ := json.Marshal(req.InitialOverrides)
		fmt.Fprintf(&b, "User Overrides: %s\n", string(ovJSON))
	}
	if strings.TrimSpace(req.Prompt) != "" {
		fmt.Fprintf(&b, "Tailoring Instructions:\n%s\n\n", strings.TrimSpace(req.Prompt))
	}
	if strings.TrimSpace(req.JobDescription) != "" {
		fmt.Fprintf(&b, "Job Description:\n%s\n\n", strings.TrimSpace(req.JobDescription))
	}
	fmt.Fprintf(&b, "Master Portfolio JSON (use exact entry IDs; private evidence[] included for impact selection):\n```json\n%s\n```\n", string(masterJSON))
	return b.String()
}

func buildOverflowFollowUpPrompt(req AgentTailorRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Your previous plan compiled in Typst to %d pages on US Letter (8.5\" x 11\"), even at tightest density.\n", req.PreviousPageCount)
	if req.PreviousResume != nil {
		workBullets := 0
		for _, w := range req.PreviousResume.Work {
			workBullets += len(w.Highlights)
		}
		fmt.Fprintf(&b, "Current rendered counts: summary=%d chars, work_entries=%d (%d bullets), projects=%d, skills=%d, awards=%d.\n",
			len(req.PreviousResume.Basic.Summary),
			len(req.PreviousResume.Work),
			workBullets,
			len(req.PreviousResume.Projects),
			len(req.PreviousResume.Skills),
			len(req.PreviousResume.Awards),
		)
	}
	b.WriteString("Please trim more unnecessary bullets, low-relevance projects/awards/older roles (via `hidden_ids`), or shorten `summary` / `work_highlights` so it fits strictly on 1 US Letter page.\n")
	b.WriteString("Do NOT call any MCP tools. Return ONLY the updated ```json ... ``` plan block.")
	return b.String()
}

var (
	jsonFenceRe    = regexp.MustCompile("(?s)```json\\s*(\\{.*?\\})\\s*```")
	genericFenceRe = regexp.MustCompile("(?s)```\\s*(\\{.*?\\})\\s*```")
)

// ParseAgentTailorPlan extracts and decodes an AgentTailorPlan JSON block from an assistant reply.
func ParseAgentTailorPlan(reply string) (AgentTailorPlan, error) {
	trimmed := strings.TrimSpace(reply)
	if trimmed == "" {
		return AgentTailorPlan{}, errors.New("empty assistant reply")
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
		var plan AgentTailorPlan
		if err := json.Unmarshal([]byte(cand), &plan); err == nil {
			plan.DensityHint = normalizeDensityHint(plan.DensityHint)
			return plan, nil
		} else {
			lastErr = err
		}
	}
	if lastErr != nil {
		return AgentTailorPlan{}, lastErr
	}
	return AgentTailorPlan{}, errors.New("no JSON tailoring plan found in assistant reply")
}

func normalizeDensityHint(hint string) string {
	switch strings.ToLower(strings.TrimSpace(hint)) {
	case "auto", "comfortable", "balanced", "compact":
		return strings.ToLower(strings.TrimSpace(hint))
	default:
		return ""
	}
}

// TailorAndPackSinglePage runs optional agent tailoring (with 1-page verification retry) and guarantees a 1-page US Letter PDF.
func TailorAndPackSinglePage(
	ctx context.Context,
	master model.MasterPortfolio,
	variant model.ResumeVariant,
	agent TailorAgent,
	runner TypstRunner,
) (TailorOutcome, error) {
	working := cloneResumeVariant(variant)
	usedAgent := false
	agentWarning := ""

	if agent != nil {
		var topicID string
		var prevPages int
		var prevResume *model.PublicPortfolio
		initialHidden := append([]string(nil), working.HiddenIDs...)
		initialOverrides := cloneResumeOverrides(working.Overrides)

		for attempt := 1; attempt <= 2; attempt++ {
			plan, err := agent.Tailor(ctx, AgentTailorRequest{
				Master:            master,
				Company:           working.TargetCompany,
				RoleTitle:         working.RoleTitle,
				JobDescription:    working.JobDescription,
				Prompt:            working.Prompt,
				DensityHint:       working.DensityHint,
				InitialHiddenIDs:  initialHidden,
				InitialOverrides:  initialOverrides,
				Attempt:           attempt,
				PreviousPageCount: prevPages,
				PreviousResume:    prevResume,
				TopicID:           topicID,
			})
			if err != nil {
				agentWarning = err.Error()
				break
			}

			usedAgent = true
			topicID = plan.TopicID
			applyAgentTailorPlan(&working, initialHidden, initialOverrides, plan)

			merged := MergeVariant(master, working)
			compiled, cErr := TryDensityLadder(ctx, merged, working.DensityHint, runner)
			if cErr != nil {
				return TailorOutcome{}, cErr
			}
			if compiled.PageCount <= 1 {
				working.Resume = &compiled.FittedResume
				working.PageCount = compiled.PageCount
				return TailorOutcome{
					Compiled:     compiled,
					Variant:      working,
					UsedAgent:    usedAgent,
					AgentWarning: agentWarning,
				}, nil
			}
			prevPages = compiled.PageCount
			fittedCopy := compiled.FittedResume
			prevResume = &fittedCopy
		}
	}

	merged := MergeVariant(master, working)
	compiled, err := PackSinglePageUSLetter(ctx, merged, working.DensityHint, runner)
	if err != nil {
		return TailorOutcome{}, err
	}
	working.Resume = &compiled.FittedResume
	working.PageCount = compiled.PageCount
	return TailorOutcome{
		Compiled:     compiled,
		Variant:      working,
		UsedAgent:    usedAgent,
		AgentWarning: agentWarning,
	}, nil
}

func applyAgentTailorPlan(
	variant *model.ResumeVariant,
	initialHidden []string,
	initialOverrides *model.ResumeOverrides,
	plan AgentTailorPlan,
) {
	variant.HiddenIDs = unionStrings(initialHidden, plan.HiddenIDs)

	ov := cloneResumeOverrides(initialOverrides)
	if ov == nil {
		ov = &model.ResumeOverrides{}
	}
	if strings.TrimSpace(plan.Label) != "" {
		ov.Label = strings.TrimSpace(plan.Label)
	}
	if strings.TrimSpace(plan.Summary) != "" {
		ov.Summary = strings.TrimSpace(plan.Summary)
	}
	if len(plan.WorkOrder) > 0 {
		ov.WorkOrder = copyNonNilSlice(plan.WorkOrder)
	}
	if len(plan.WorkHighlights) > 0 {
		if ov.WorkHighlights == nil {
			ov.WorkHighlights = make(map[string][]string, len(plan.WorkHighlights))
		}
		for k, v := range plan.WorkHighlights {
			ov.WorkHighlights[k] = copyNonNilSlice(v)
		}
	}
	if len(plan.ProjectOrder) > 0 {
		ov.ProjectOrder = copyNonNilSlice(plan.ProjectOrder)
	}
	if len(plan.ProjectHighlights) > 0 {
		if ov.ProjectHighlights == nil {
			ov.ProjectHighlights = make(map[string][]string, len(plan.ProjectHighlights))
		}
		for k, v := range plan.ProjectHighlights {
			ov.ProjectHighlights[k] = copyNonNilSlice(v)
		}
	}
	if len(plan.SkillOrder) > 0 {
		ov.SkillOrder = copyNonNilSlice(plan.SkillOrder)
	}
	variant.Overrides = ov

	if plan.DensityHint != "" && (variant.DensityHint == "" || strings.EqualFold(variant.DensityHint, "auto")) {
		variant.DensityHint = plan.DensityHint
	}
	if strings.TrimSpace(plan.Notes) != "" {
		variant.TailoringNotes = strings.TrimSpace(plan.Notes)
	}
}

func unionStrings(base, extra []string) []string {
	seen := make(map[string]bool, len(base)+len(extra))
	out := make([]string, 0, len(base)+len(extra))
	for _, s := range base {
		trimmed := strings.TrimSpace(s)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			out = append(out, trimmed)
		}
	}
	for _, s := range extra {
		trimmed := strings.TrimSpace(s)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			out = append(out, trimmed)
		}
	}
	return out
}

func cloneResumeVariant(v model.ResumeVariant) model.ResumeVariant {
	out := v
	if v.HiddenIDs != nil {
		out.HiddenIDs = copyNonNilSlice(v.HiddenIDs)
	}
	out.Overrides = cloneResumeOverrides(v.Overrides)
	return out
}

func cloneResumeOverrides(in *model.ResumeOverrides) *model.ResumeOverrides {
	if in == nil {
		return nil
	}
	out := *in
	if in.WorkOrder != nil {
		out.WorkOrder = copyNonNilSlice(in.WorkOrder)
	}
	if in.ProjectOrder != nil {
		out.ProjectOrder = copyNonNilSlice(in.ProjectOrder)
	}
	if in.SkillOrder != nil {
		out.SkillOrder = copyNonNilSlice(in.SkillOrder)
	}
	if in.WorkHighlights != nil {
		out.WorkHighlights = make(map[string][]string, len(in.WorkHighlights))
		for k, v := range in.WorkHighlights {
			out.WorkHighlights[k] = copyNonNilSlice(v)
		}
	}
	if in.ProjectHighlights != nil {
		out.ProjectHighlights = make(map[string][]string, len(in.ProjectHighlights))
		for k, v := range in.ProjectHighlights {
			out.ProjectHighlights[k] = copyNonNilSlice(v)
		}
	}
	return &out
}
