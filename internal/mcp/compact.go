package mcp

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/mcpfmt"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/vault"
)

const (
	defaultMCPListLimit = 25
	maxMCPListLimit     = 200
)

type toolOutput struct {
	Text       string
	Structured any
	IsError    bool
}

func jsonOut(v any) toolOutput {
	return toolOutput{Text: compactJSON(v)}
}

func errOut(err error) toolOutput {
	return toolOutput{Text: errJSON(err), IsError: true}
}

func errTextOut(raw string) toolOutput {
	return toolOutput{Text: raw, IsError: true}
}

func compactJSON(v any) string {
	compact, err := mcpfmt.MarshalCompact(v)
	if err == nil {
		return compact
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func normalizeListLimit(limit int) int {
	if limit <= 0 {
		return defaultMCPListLimit
	}
	return min(limit, maxMCPListLimit)
}

func isFullDetail(detail string) bool {
	return strings.EqualFold(strings.TrimSpace(detail), "full")
}

func collapseLine(s string, maxBytes int) string {
	collapsed := strings.Join(strings.Fields(s), " ")
	if maxBytes > 0 {
		return mcpfmt.TruncateUTF8(collapsed, maxBytes)
	}
	return collapsed
}

type postSummary struct {
	ID          string   `json:"id"`
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Kind        string   `json:"kind"`
	Status      string   `json:"status"`
	Published   bool     `json:"published"`
	Summary     string   `json:"summary,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	PublishedAt string   `json:"publishedAt,omitempty"`
	UpdatedAt   string   `json:"updatedAt"`
}

func formatPostsResult(posts []model.Post, limit int, detail string) toolOutput {
	lim := normalizeListLimit(limit)
	shown := posts[:min(len(posts), lim)]
	if isFullDetail(detail) {
		return jsonOut(map[string]any{"posts": shown, "total": len(posts)})
	}
	projected := make([]postSummary, 0, len(shown))
	lines := make([]string, 0, len(shown)+1)
	lines = append(lines, fmt.Sprintf("posts=%d/%d", len(shown), len(posts)))
	for _, p := range shown {
		projected = append(projected, postSummary{
			ID:          p.ID,
			Slug:        p.Slug,
			Title:       p.Title,
			Kind:        p.Kind,
			Status:      p.Status,
			Published:   p.Published,
			Summary:     p.Summary,
			Tags:        p.Tags,
			PublishedAt: p.PublishedAt,
			UpdatedAt:   p.UpdatedAt,
		})
		line := fmt.Sprintf("%s | %s | [%s] %s | %s", p.ID, p.Slug, cmp.Or(p.Status, "draft"), cmp.Or(p.Kind, "article"), collapseLine(p.Title, 100))
		if sum := collapseLine(p.Summary, 120); sum != "" {
			line += " — " + sum
		}
		lines = append(lines, line)
	}
	return toolOutput{
		Text:       strings.Join(lines, "\n"),
		Structured: map[string]any{"posts": projected, "total": len(posts)},
	}
}

type resumeVariantSummary struct {
	ID              string `json:"id"`
	Slug            string `json:"slug"`
	Name            string `json:"name"`
	TargetCompany   string `json:"targetCompany,omitempty"`
	RoleTitle       string `json:"roleTitle,omitempty"`
	Visibility      string `json:"visibility,omitempty"`
	IsPublicDefault bool   `json:"isPublicDefault"`
	PDFAssetKey     string `json:"pdfAssetKey,omitempty"`
	PageCount       int    `json:"pageCount,omitempty"`
	DensityHint     string `json:"density_hint,omitempty"`
	UpdatedAt       string `json:"updated_at"`
}

func formatResumeVariantsResult(variants []model.ResumeVariant, detail string) toolOutput {
	if isFullDetail(detail) {
		return jsonOut(map[string]any{"variants": variants})
	}
	projected := make([]resumeVariantSummary, 0, len(variants))
	lines := make([]string, 0, len(variants)+1)
	lines = append(lines, "variants="+strconv.Itoa(len(variants)))
	for _, v := range variants {
		vis := cmp.Or(v.Visibility, "private")
		projected = append(projected, resumeVariantSummary{
			ID:              v.ID,
			Slug:            v.Slug,
			Name:            v.Name,
			TargetCompany:   v.TargetCompany,
			RoleTitle:       v.RoleTitle,
			Visibility:      vis,
			IsPublicDefault: v.IsPublicDefault,
			PDFAssetKey:     v.PDFAssetKey,
			PageCount:       v.PageCount,
			DensityHint:     v.DensityHint,
			UpdatedAt:       v.UpdatedAt,
		})
		line := fmt.Sprintf("%s | %s (%s)", v.ID, collapseLine(v.Name, 80), vis)
		if v.TargetCompany != "" {
			line += " @ " + v.TargetCompany
		}
		if v.RoleTitle != "" {
			line += " - " + v.RoleTitle
		}
		if v.PageCount > 0 {
			line += fmt.Sprintf(" pages=%d", v.PageCount)
		}
		lines = append(lines, line)
	}
	return toolOutput{
		Text:       strings.Join(lines, "\n"),
		Structured: map[string]any{"variants": projected},
	}
}

type referenceSummary struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	URL        string   `json:"url,omitempty"`
	Category   string   `json:"category,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Visibility string   `json:"visibility"`
	ReadState  string   `json:"readState"`
	Source     string   `json:"source"`
	UpdatedAt  string   `json:"updatedAt"`
}

func formatReferencesResult(refs []model.Reference, limit int, detail string) toolOutput {
	lim := normalizeListLimit(limit)
	shown := refs[:min(len(refs), lim)]
	if isFullDetail(detail) {
		return jsonOut(map[string]any{"references": shown, "total": len(refs)})
	}
	projected := make([]referenceSummary, 0, len(shown))
	lines := make([]string, 0, len(shown)+1)
	lines = append(lines, fmt.Sprintf("references=%d/%d", len(shown), len(refs)))
	for _, r := range shown {
		projected = append(projected, referenceSummary{
			ID:         r.ID,
			Title:      r.Title,
			URL:        r.URL,
			Category:   r.Category,
			Tags:       r.Tags,
			Visibility: r.Visibility,
			ReadState:  r.ReadState,
			Source:     r.Source,
			UpdatedAt:  r.UpdatedAt,
		})
		line := fmt.Sprintf("%s | [%s/%s] %s", r.ID, cmp.Or(r.Visibility, "private"), cmp.Or(r.ReadState, "unread"), collapseLine(r.Title, 100))
		if r.URL != "" {
			line += " (" + r.URL + ")"
		}
		if len(r.Tags) > 0 {
			line += " tags=" + strings.Join(r.Tags, ",")
		}
		lines = append(lines, line)
	}
	return toolOutput{
		Text:       strings.Join(lines, "\n"),
		Structured: map[string]any{"references": projected, "total": len(refs)},
	}
}

func formatEventsResult(evts []model.Event, limit int, detail string) toolOutput {
	lim := normalizeListLimit(limit)
	shown := evts[:min(len(evts), lim)]
	if isFullDetail(detail) {
		return jsonOut(map[string]any{"events": shown, "total": len(evts)})
	}
	lines := make([]string, 0, len(shown)+1)
	lines = append(lines, fmt.Sprintf("events=%d/%d", len(shown), len(evts)))
	for _, ev := range shown {
		line := fmt.Sprintf("%s | [%s] %s (public=%t) | %s", ev.ID, ev.Kind, ev.Source, ev.Public, collapseLine(ev.Title, 100))
		if sum := collapseLine(ev.Summary, 120); sum != "" {
			line += " — " + sum
		}
		lines = append(lines, line)
	}
	return toolOutput{
		Text:       strings.Join(lines, "\n"),
		Structured: map[string]any{"events": shown, "total": len(evts)},
	}
}

type mediaSummary struct {
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	MediaType string `json:"mediaType"`
	Status    string `json:"status"`
	Rating    string `json:"rating,omitempty"`
	Consumed  bool   `json:"consumed"`
	Started   bool   `json:"started"`
	UpdatedAt string `json:"updatedAt"`
}

func formatMediaResult(items []model.MediaReview, limit int, detail string) toolOutput {
	lim := normalizeListLimit(limit)
	shown := items[:min(len(items), lim)]
	if isFullDetail(detail) {
		return jsonOut(map[string]any{"media": shown, "total": len(items)})
	}
	projected := make([]mediaSummary, 0, len(shown))
	lines := make([]string, 0, len(shown)+1)
	lines = append(lines, fmt.Sprintf("media=%d/%d", len(shown), len(items)))
	for _, it := range shown {
		projected = append(projected, mediaSummary{
			ID:        it.ID,
			Slug:      it.Slug,
			Title:     it.Title,
			MediaType: it.MediaType,
			Status:    it.Status,
			Rating:    it.Rating,
			Consumed:  it.Consumed,
			Started:   it.Started,
			UpdatedAt: it.UpdatedAt,
		})
		line := fmt.Sprintf("%s | [%s/%s] %s", it.ID, it.MediaType, it.Status, collapseLine(it.Title, 100))
		if it.Rating != "" {
			line += " (" + it.Rating + ")"
		}
		lines = append(lines, line)
	}
	return toolOutput{
		Text:       strings.Join(lines, "\n"),
		Structured: map[string]any{"media": projected, "total": len(items)},
	}
}

func formatPortfolioResult(mp *model.MasterPortfolio, hash, section, detail string) toolOutput {
	cleanSec := strings.ToLower(strings.TrimSpace(section))
	if cleanSec != "" {
		secVal, ok := pickPortfolioSection(mp, cleanSec)
		if !ok {
			return errOut(fmt.Errorf("unknown portfolio section %q", section))
		}
		return jsonOut(map[string]any{
			"section":     cleanSec,
			"data":        secVal,
			"contentHash": hash,
		})
	}
	if strings.EqualFold(strings.TrimSpace(detail), "summary") {
		return jsonOut(buildPortfolioSummary(mp, hash))
	}
	return jsonOut(map[string]any{"portfolio": mp, "contentHash": hash})
}

func pickPortfolioSection(mp *model.MasterPortfolio, section string) (any, bool) {
	sections := map[string]any{
		"basic":        mp.Basic,
		"work":         mp.Work,
		"volunteer":    mp.Volunteer,
		"education":    mp.Education,
		"awards":       mp.Awards,
		"publications": mp.Publications,
		"skills":       mp.Skills,
		"languages":    mp.Languages,
		"projects":     mp.Projects,
		"interests":    mp.Interests,
		"references":   mp.References,
		"custom":       mp.Custom,
		"faq":          mp.FAQ,
		"artifacts":    mp.Artifacts,
	}
	val, ok := sections[section]
	return val, ok
}

func buildPortfolioSummary(mp *model.MasterPortfolio, hash string) map[string]any {
	work := make([]map[string]any, 0, len(mp.Work))
	for _, w := range mp.Work {
		work = append(work, map[string]any{
			"id":            w.ID,
			"company":       w.Company,
			"position":      w.Position,
			"startDate":     w.StartDate,
			"endDate":       w.EndDate,
			"evidenceCount": len(w.Evidence),
		})
	}
	projects := make([]map[string]any, 0, len(mp.Projects))
	for _, p := range mp.Projects {
		projects = append(projects, map[string]any{
			"id":            p.ID,
			"name":          p.Name,
			"startDate":     p.StartDate,
			"endDate":       p.EndDate,
			"evidenceCount": len(p.Evidence),
		})
	}
	skills := make([]map[string]any, 0, len(mp.Skills))
	for _, s := range mp.Skills {
		skills = append(skills, map[string]any{
			"id":           s.ID,
			"name":         s.Name,
			"keywordCount": len(s.Keywords),
		})
	}
	return map[string]any{
		"contentHash": hash,
		"updatedAt":   mp.UpdatedAt,
		"basic": map[string]any{
			"name":  mp.Basic.Name,
			"label": mp.Basic.Label,
		},
		"counts": map[string]int{
			"work":         len(mp.Work),
			"projects":     len(mp.Projects),
			"skills":       len(mp.Skills),
			"education":    len(mp.Education),
			"volunteer":    len(mp.Volunteer),
			"awards":       len(mp.Awards),
			"publications": len(mp.Publications),
			"languages":    len(mp.Languages),
			"interests":    len(mp.Interests),
			"references":   len(mp.References),
			"faq":          len(mp.FAQ),
			"artifacts":    len(mp.Artifacts),
		},
		"work":     work,
		"projects": projects,
		"skills":   skills,
	}
}

func formatPostUpsertAck(saved model.Post) toolOutput {
	return jsonOut(map[string]any{
		"id":        saved.ID,
		"slug":      saved.Slug,
		"title":     saved.Title,
		"kind":      saved.Kind,
		"status":    saved.Status,
		"published": saved.Published,
		"updatedAt": saved.UpdatedAt,
		"bodyBytes": len(saved.Body),
	})
}

func formatResumeVariantUpsertAck(saved model.ResumeVariant) toolOutput {
	return jsonOut(map[string]any{
		"id":              saved.ID,
		"slug":            saved.Slug,
		"name":            saved.Name,
		"visibility":      saved.Visibility,
		"isPublicDefault": saved.IsPublicDefault,
		"targetCompany":   saved.TargetCompany,
		"roleTitle":       saved.RoleTitle,
		"hasDocument":     saved.Document != nil,
		"updated_at":      saved.UpdatedAt,
	})
}

func formatVaultSearchResult(hits []vault.SearchHit, detail string) (string, any) {
	payload := map[string]any{"hits": hits}
	if isFullDetail(detail) {
		return compactJSON(payload), nil
	}
	lines := make([]string, 0, len(hits)+1)
	lines = append(lines, "hits="+strconv.Itoa(len(hits)))
	for _, h := range hits {
		line := h.Path
		if h.Heading != "" {
			line += " [" + h.Heading + "]"
		}
		line += fmt.Sprintf(" (%.2f)", h.Score)
		if snip := collapseLine(h.Snippet, 140); snip != "" {
			line += " — " + snip
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), payload
}

func formatVaultListResult(entries []vault.FileEntry, detail string) (string, any) {
	payload := map[string]any{"entries": entries}
	if isFullDetail(detail) {
		return compactJSON(payload), nil
	}
	lines := make([]string, 0, len(entries)+1)
	lines = append(lines, "entries="+strconv.Itoa(len(entries)))
	for _, ent := range entries {
		if ent.IsDir {
			lines = append(lines, ent.Path+" (dir)")
		} else {
			lines = append(lines, fmt.Sprintf("%s (%dB)", ent.Path, ent.Size))
		}
	}
	return strings.Join(lines, "\n"), payload
}

func formatInboxTriageResult(runs []vault.TriageRun, queuedCount int, detail string) (string, any) {
	payload := map[string]any{"runs": runs, "queuedCount": queuedCount}
	if isFullDetail(detail) {
		return compactJSON(payload), nil
	}
	lines := make([]string, 0, len(runs)+1)
	lines = append(lines, fmt.Sprintf("runs=%d queued=%d", len(runs), queuedCount))
	for _, r := range runs {
		line := fmt.Sprintf("%s | [%s] %s -> %s", r.ID, r.Status, r.SourcePath, cmp.Or(r.TargetPath, "(unresolved)"))
		if r.Route != "" {
			line += fmt.Sprintf(" route=%s(%.0f%%)", r.Route, r.Confidence*100)
		}
		if r.Reason != "" {
			line += " reason=" + r.Reason
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), payload
}
