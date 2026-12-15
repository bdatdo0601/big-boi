package vault

import (
	"cmp"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Target mode constants for rendered triage outputs.
const (
	TargetModeCreateFile  = "create_file"
	TargetModeAppendLines = "append_lines"
	TargetModeReference   = "reference"
)

// RenderedInboxOutput describes the deterministic vault mutation produced by Stage 2.
type RenderedInboxOutput struct {
	TargetPath     string
	TargetMode     string
	PreviewContent string
	LeaveInInbox   bool
	LeaveReason    string
}

// RenderInboxRoute deterministically renders an extracted payload into the vault's exact templates/formats.
func RenderInboxRoute(
	vaultDir string,
	eff EffectiveVaultConfig,
	route string,
	sourceRel string,
	parsed ParsedInboxNote,
	ext ExtractedInboxPayload,
	now time.Time,
) (RenderedInboxOutput, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if customCfg, isCustom := CustomRouteConfigFor(eff.Inbox, route); isCustom {
		return renderCustomRoute(vaultDir, customCfg, sourceRel, parsed, ext, now)
	}
	routeCfg, ok := RouteConfigFor(eff.Inbox, route)
	if !ok {
		return RenderedInboxOutput{
			LeaveInInbox: true,
			LeaveReason:  "unsupported_route",
		}, nil
	}

	switch route {
	case RouteMedia:
		title := strings.TrimSpace(ext.Title)
		if title == "" {
			return RenderedInboxOutput{
				LeaveInInbox: true,
				LeaveReason:  "missing_media_title",
			}, nil
		}
		mediaType := canonicalVaultMediaTag(ext.MediaType)
		fileName := sanitizeObsidianFilename(title) + ".md"
		targetRel := uniqueVaultFilePath(vaultDir, path.Join(routeCfg.Target, fileName), now)
		body := preserveAudioEmbeds(strings.TrimSpace(ext.Body), parsed.AudioEmbeds)
		rendered := renderMediaItemMarkdown(mediaType, ext, body, now)
		return RenderedInboxOutput{
			TargetPath:     targetRel,
			TargetMode:     TargetModeCreateFile,
			PreviewContent: rendered,
		}, nil

	case RouteBudget:
		if ext.Cost == nil || *ext.Cost <= 0 {
			return RenderedInboxOutput{
				LeaveInInbox: true,
				LeaveReason:  "missing_budget_cost",
			}, nil
		}
		name := strings.TrimSpace(ext.ItemName)
		if name == "" {
			name = strings.TrimSuffix(filepath.Base(sourceRel), filepath.Ext(sourceRel))
		}
		days := ext.EffectiveDurationDays
		if days <= 0 {
			days = 1
		}
		if ext.IsOneTime != nil && *ext.IsOneTime && days > 7 {
			days = 1
		}
		fileName := sanitizeObsidianFilename(name) + ".md"
		targetRel := uniqueVaultFilePath(vaultDir, path.Join(routeCfg.Target, fileName), now)
		rendered := renderBudgetItemMarkdown(days, *ext.Cost, ext.BudgetCategory, ext.Date, ext.Body, parsed.AudioEmbeds)
		return RenderedInboxOutput{
			TargetPath:     targetRel,
			TargetMode:     TargetModeCreateFile,
			PreviewContent: rendered,
		}, nil

	case RouteGrocery:
		return renderChecklistAppend(vaultDir, routeCfg.Target, ext.Items, "", "grocery", parsed.Body)

	case RouteTodo:
		return renderChecklistAppend(vaultDir, routeCfg.Target, ext.Items, ext.DueDate, "todo", parsed.Body)

	case RouteBlogDraft:
		title := strings.TrimSpace(ext.Title)
		if title == "" {
			title = strings.TrimSuffix(filepath.Base(sourceRel), filepath.Ext(sourceRel))
		}
		fileName := sanitizeObsidianFilename(title) + ".md"
		targetRel := uniqueVaultFilePath(vaultDir, path.Join(routeCfg.Target, fileName), now)
		body := preserveAudioEmbeds(cmp.Or(strings.TrimSpace(ext.Body), parsed.Body), parsed.AudioEmbeds)
		rendered := renderBlogDraftMarkdown(title, ext.Summary, ext.Tags, body, now)
		return RenderedInboxOutput{
			TargetPath:     targetRel,
			TargetMode:     TargetModeCreateFile,
			PreviewContent: rendered,
		}, nil

	case RouteReference:
		refURL := strings.TrimSpace(cmp.Or(ext.URL, parsed.BareURL))
		if refURL == "" {
			return RenderedInboxOutput{
				LeaveInInbox: true,
				LeaveReason:  "missing_reference_url",
			}, nil
		}
		return RenderedInboxOutput{
			TargetPath:     "reference://" + refURL,
			TargetMode:     TargetModeReference,
			PreviewContent: fmt.Sprintf("Save private reference:\n- URL: %s\n- Title: %s\n- Notes: %s", refURL, cmp.Or(ext.Title, refURL), strings.TrimSpace(ext.Body)),
		}, nil

	case RouteNote:
		title := strings.TrimSpace(ext.Title)
		if title == "" {
			title = strings.TrimSuffix(filepath.Base(sourceRel), filepath.Ext(sourceRel))
		}
		fileName := sanitizeObsidianFilename(title) + ".md"
		targetRel := uniqueVaultFilePath(vaultDir, path.Join(routeCfg.Target, fileName), now)
		body := preserveAudioEmbeds(cmp.Or(strings.TrimSpace(ext.Body), parsed.Body), parsed.AudioEmbeds)
		rendered := renderPersonalNoteMarkdown(ext.Tags, body, now)
		return RenderedInboxOutput{
			TargetPath:     targetRel,
			TargetMode:     TargetModeCreateFile,
			PreviewContent: rendered,
		}, nil

	default:
		return RenderedInboxOutput{
			LeaveInInbox: true,
			LeaveReason:  "unknown_route",
		}, nil
	}
}

func renderCustomRoute(
	vaultDir string,
	customCfg InboxCustomRouteConfig,
	sourceRel string,
	parsed ParsedInboxNote,
	ext ExtractedInboxPayload,
	now time.Time,
) (RenderedInboxOutput, error) {
	normTarget, err := NormalizeRelPath(customCfg.Target)
	if err != nil {
		return RenderedInboxOutput{
			LeaveInInbox: true,
			LeaveReason:  "invalid_custom_target",
		}, nil
	}
	if isMarkdownTargetPath(normTarget) {
		var lines []string
		for _, rawItem := range ext.Items {
			item := strings.TrimSpace(rawItem)
			if item == "" {
				continue
			}
			if strings.HasPrefix(item, "- ") || strings.HasPrefix(item, "* ") {
				lines = append(lines, item)
			} else {
				lines = append(lines, "- "+item)
			}
		}
		content := strings.Join(lines, "\n")
		if content == "" {
			content = preserveAudioEmbeds(cmp.Or(strings.TrimSpace(ext.Body), parsed.Body), parsed.AudioEmbeds)
		}
		if strings.TrimSpace(content) == "" {
			return RenderedInboxOutput{
				LeaveInInbox: true,
				LeaveReason:  "empty_custom_content",
			}, nil
		}
		return RenderedInboxOutput{
			TargetPath:     normTarget,
			TargetMode:     TargetModeAppendLines,
			PreviewContent: strings.TrimRight(content, "\n") + "\n",
		}, nil
	}

	title := strings.TrimSpace(ext.Title)
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(sourceRel), filepath.Ext(sourceRel))
	}
	fileName := sanitizeObsidianFilename(title) + ".md"
	targetRel := uniqueVaultFilePath(vaultDir, path.Join(normTarget, fileName), now)
	body := preserveAudioEmbeds(cmp.Or(strings.TrimSpace(ext.Body), parsed.Body), parsed.AudioEmbeds)
	rendered := renderPersonalNoteMarkdown(ext.Tags, body, now)
	return RenderedInboxOutput{
		TargetPath:     targetRel,
		TargetMode:     TargetModeCreateFile,
		PreviewContent: rendered,
	}, nil
}

func renderMediaItemMarkdown(mediaType string, ext ExtractedInboxPayload, body string, now time.Time) string {
	var b strings.Builder
	b.WriteString("---\ntags:\n")
	b.WriteString("  - " + mediaType + "\n")
	b.WriteString("  - Media\n")
	if len(ext.Genres) == 0 {
		b.WriteString("Genre: []\n")
	} else {
		b.WriteString("Genre:\n")
		for _, g := range ext.Genres {
			if clean := strings.TrimSpace(g); clean != "" {
				b.WriteString("  - " + yamlScalar(clean) + "\n")
			}
		}
	}
	fmt.Fprintf(&b, "Ended: %t\n", ext.Ended)
	if ext.Rating != nil && *ext.Rating > 0 {
		b.WriteString("Ratings: " + strconv.FormatFloat(*ext.Rating, 'f', -1, 64) + "\n")
	} else {
		b.WriteString("Ratings:\n")
	}
	if ext.Priority != nil && *ext.Priority > 0 {
		fmt.Fprintf(&b, "Priority: %d\n", *ext.Priority)
	} else {
		b.WriteString("Priority:\n")
	}
	b.WriteString("Added Date: " + now.UTC().Format("2006-01-02") + "\n")
	fmt.Fprintf(&b, "Consumed: %t\n", ext.Consumed)
	fmt.Fprintf(&b, "Started: %t\n", ext.Started)
	b.WriteString("---\n")
	if body != "" {
		b.WriteString(body)
		b.WriteString("\n")
	}
	return b.String()
}

func renderBudgetItemMarkdown(days int, cost float64, category, dateStr, notes string, audioEmbeds []string) string {
	cat := canonicalBudgetCategory(category)
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "Effective Duration Days: %d\n", days)
	b.WriteString("Cost: " + strconv.FormatFloat(cost, 'f', 2, 64) + "\n")
	b.WriteString("tags:\n")
	b.WriteString("  - " + cat + "\n")
	if days <= 7 {
		b.WriteString("  - One-time\n")
	}
	b.WriteString("---\n")
	b.WriteString("Aggregated to [[Budget Roll-ups]]\n")
	var extra []string
	if strings.TrimSpace(dateStr) != "" {
		extra = append(extra, "Date: "+strings.TrimSpace(dateStr))
	}
	if cleanNotes := preserveAudioEmbeds(strings.TrimSpace(notes), audioEmbeds); cleanNotes != "" {
		extra = append(extra, cleanNotes)
	}
	if len(extra) > 0 {
		b.WriteString("\n")
		b.WriteString(strings.Join(extra, "\n\n"))
		b.WriteString("\n")
	}
	return b.String()
}

func renderBlogDraftMarkdown(title, summary string, tags []string, body string, now time.Time) string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("title: " + yamlScalar(title) + "\n")
	if strings.TrimSpace(summary) != "" {
		b.WriteString("summary: " + yamlScalar(strings.TrimSpace(summary)) + "\n")
	}
	b.WriteString("date: " + now.UTC().Format("2006-01-02") + "\n")
	b.WriteString("published: false\n")
	if len(tags) > 0 {
		b.WriteString("tags:\n")
		for _, t := range tags {
			if clean := strings.TrimSpace(t); clean != "" {
				b.WriteString("  - " + yamlScalar(clean) + "\n")
			}
		}
	}
	b.WriteString("---\n")
	if body != "" {
		b.WriteString(body)
		b.WriteString("\n")
	}
	return b.String()
}

func renderPersonalNoteMarkdown(tags []string, body string, now time.Time) string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("created: " + now.UTC().Format("2006-01-02") + "\n")
	b.WriteString("source: inbox\n")
	if len(tags) > 0 {
		b.WriteString("tags:\n")
		for _, t := range tags {
			if clean := strings.TrimSpace(t); clean != "" {
				b.WriteString("  - " + yamlScalar(clean) + "\n")
			}
		}
	}
	b.WriteString("---\n")
	if body != "" {
		b.WriteString(body)
		b.WriteString("\n")
	}
	return b.String()
}

func renderChecklistAppend(vaultDir, targetRel string, items []string, dueDate, kind, rawBody string) (RenderedInboxOutput, error) {
	normTarget, err := NormalizeRelPath(targetRel)
	if err != nil {
		return RenderedInboxOutput{LeaveInInbox: true, LeaveReason: "invalid_list_target"}, nil
	}
	if len(items) == 0 {
		return RenderedInboxOutput{LeaveInInbox: true, LeaveReason: "empty_" + kind + "_items"}, nil
	}

	existing := make(map[string]bool)
	if _, content, _, rErr := ReadFile(vaultDir, normTarget, 512*1024); rErr == nil {
		for _, line := range strings.Split(content, "\n") {
			trim := strings.TrimSpace(line)
			if strings.HasPrefix(trim, "- [ ] ") {
				itemKey := normalizeChecklistText(strings.TrimPrefix(trim, "- [ ] "))
				if itemKey != "" {
					existing[itemKey] = true
				}
			}
		}
	}

	var lines []string
	seenNew := make(map[string]bool)
	cleanDue := strings.TrimSpace(dueDate)
	for _, rawItem := range items {
		item := strings.TrimSpace(rawItem)
		if item == "" {
			continue
		}
		if cleanDue != "" && !strings.Contains(item, "📅") && !strings.Contains(item, cleanDue) {
			item = item + " 📅 " + cleanDue
		}
		key := normalizeChecklistText(item)
		if existing[key] || seenNew[key] {
			continue
		}
		seenNew[key] = true
		lines = append(lines, "- [ ] "+item)
	}
	if len(lines) == 0 {
		// All items already exist unchecked in the target list; render a harmless comment or treat as duplicate.
		_ = rawBody
		return RenderedInboxOutput{
			TargetPath:     normTarget,
			TargetMode:     TargetModeAppendLines,
			PreviewContent: "",
		}, nil
	}
	return RenderedInboxOutput{
		TargetPath:     normTarget,
		TargetMode:     TargetModeAppendLines,
		PreviewContent: strings.Join(lines, "\n") + "\n",
	}, nil
}

func normalizeChecklistText(s string) string {
	idx := strings.Index(s, "📅")
	if idx >= 0 {
		s = s[:idx]
	}
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func preserveAudioEmbeds(body string, embeds []string) string {
	out := strings.TrimSpace(body)
	for _, emb := range embeds {
		link := "![[" + emb + "]]"
		if !strings.Contains(out, emb) {
			if out != "" {
				out += "\n\n"
			}
			out += link
		}
	}
	return out
}

func canonicalVaultMediaTag(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "movie", "movies", "film":
		return "Movies"
	case "tv", "tv-series", "series", "show":
		return "TV-Series"
	case "book", "books":
		return "Books"
	case "anime":
		return "Anime"
	case "manga":
		return "Manga"
	case "game", "games", "video-game", "video-games":
		return "Games"
	case "podcast":
		return "Podcast"
	default:
		return "Movies"
	}
}

func canonicalBudgetCategory(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "essentials", "essential", "groceries", "food", "rent", "utilities":
		return "Essentials"
	case "subscriptions", "subscription":
		return "Subscriptions"
	case "invest", "investment", "investing":
		return "Invest"
	case "income", "salary", "reimbursement":
		return "Income"
	case "business":
		return "Business"
	default:
		return "Other"
	}
}

func sanitizeObsidianFilename(raw string) string {
	replacer := strings.NewReplacer(
		"/", "-",
		`\`, "-",
		":", " -",
		"*", "",
		"?", "",
		"\"", "",
		"<", "",
		">", "",
		"|", "-",
	)
	cleaned := strings.TrimSpace(replacer.Replace(raw))
	cleaned = strings.Trim(cleaned, ".")
	if cleaned == "" {
		return "Untitled"
	}
	runes := []rune(cleaned)
	if len(runes) > 96 {
		cleaned = strings.TrimSpace(string(runes[:96]))
	}
	return cleaned
}

func uniqueVaultFilePath(vaultDir, desiredRel string, now time.Time) string {
	norm, err := NormalizeRelPath(desiredRel)
	if err != nil {
		return desiredRel
	}
	abs, _, rErr := ResolveJailedPath(vaultDir, norm)
	if rErr != nil {
		return norm
	}
	if _, statErr := os.Lstat(abs); os.IsNotExist(statErr) {
		return norm
	}
	ext := path.Ext(norm)
	stem := strings.TrimSuffix(norm, ext)
	dated := stem + " (" + now.UTC().Format("2006-01-02") + ")" + ext
	if absD, _, dErr := ResolveJailedPath(vaultDir, dated); dErr == nil {
		if _, sErr := os.Lstat(absD); os.IsNotExist(sErr) {
			return dated
		}
	}
	for i := 2; i <= 50; i++ {
		cand := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		if absC, _, cErr := ResolveJailedPath(vaultDir, cand); cErr == nil {
			if _, sErr := os.Lstat(absC); os.IsNotExist(sErr) {
				return cand
			}
		}
	}
	return fmt.Sprintf("%s-%d%s", stem, now.UTC().UnixNano(), ext)
}

func yamlScalar(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return `""`
	}
	if strings.ContainsAny(trimmed, `:#{}[]&*!|>'"%@`+"`") || strings.HasPrefix(trimmed, "-") {
		escaped := strings.ReplaceAll(trimmed, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `\"`)
		return `"` + escaped + `"`
	}
	return trimmed
}
