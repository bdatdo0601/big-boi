package vault

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var openRouterNoZDRCache sync.Map

func openRouterZDRCacheKey(baseURL, model string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(baseURL), "/")) + "|" + strings.ToLower(strings.TrimSpace(model))
}

func shouldUseOpenRouterZDR(baseURL, model string) bool {
	if !strings.Contains(strings.ToLower(baseURL), "openrouter.ai") {
		return false
	}
	_, disabled := openRouterNoZDRCache.Load(openRouterZDRCacheKey(baseURL, model))
	return !disabled
}

func markOpenRouterZDRUnsupported(baseURL, model string) {
	openRouterNoZDRCache.Store(openRouterZDRCacheKey(baseURL, model), true)
}

func isOpenRouterZDRPolicy404(statusCode int, body []byte) bool {
	if statusCode != http.StatusNotFound {
		return false
	}
	lower := strings.ToLower(string(body))
	return strings.Contains(lower, "zero data retention") || strings.Contains(lower, "data policy")
}

// ExtractedInboxPayload holds strict structured fields produced by Stage 2 extraction.
type ExtractedInboxPayload struct {
	// Media fields
	Title     string   `json:"title,omitempty"`
	MediaType string   `json:"mediaType,omitempty"`
	Genres    []string `json:"genres,omitempty"`
	Started   bool     `json:"started,omitempty"`
	Consumed  bool     `json:"consumed,omitempty"`
	Ended     bool     `json:"ended,omitempty"`
	Rating    *float64 `json:"rating,omitempty"`
	Priority  *int     `json:"priority,omitempty"`

	// Budget fields
	ItemName              string   `json:"itemName,omitempty"`
	Cost                  *float64 `json:"cost,omitempty"`
	EffectiveDurationDays int      `json:"effectiveDurationDays,omitempty"`
	BudgetCategory        string   `json:"budgetCategory,omitempty"` // Essentials | Subscriptions | Invest | Income | Business | Other
	IsOneTime             *bool    `json:"isOneTime,omitempty"`
	Date                  string   `json:"date,omitempty"`

	// List / Todo / Grocery fields
	Items   []string `json:"items,omitempty"`
	DueDate string   `json:"dueDate,omitempty"`

	// Blog Draft / Note / Reference fields
	Summary string   `json:"summary,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	URL     string   `json:"url,omitempty"`
	Body    string   `json:"body,omitempty"`
}

func isMarkdownTargetPath(target string) bool {
	lower := strings.ToLower(strings.TrimSpace(target))
	return strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".mdx")
}

// ExtractInboxStructured runs Stage 2 fast LLM structured extraction with user-editable instructions.
func ExtractInboxStructured(
	ctx context.Context,
	client *http.Client,
	apiKey string,
	baseURL string,
	model string,
	route string,
	mediaKindHint string,
	parsed ParsedInboxNote,
	globalInstructions string,
	routePromptHint string,
) (ExtractedInboxPayload, string, error) {
	return ExtractInboxStructuredForTarget(
		ctx,
		client,
		apiKey,
		baseURL,
		model,
		route,
		mediaKindHint,
		"",
		"",
		parsed,
		globalInstructions,
		routePromptHint,
	)
}

// ExtractInboxStructuredForTarget runs Stage 2 fast LLM structured extraction with optional custom target metadata.
func ExtractInboxStructuredForTarget(
	ctx context.Context,
	client *http.Client,
	apiKey string,
	baseURL string,
	model string,
	route string,
	mediaKindHint string,
	routeTarget string,
	routeDescription string,
	parsed ParsedInboxNote,
	globalInstructions string,
	routePromptHint string,
) (ExtractedInboxPayload, string, error) {
	if strings.TrimSpace(apiKey) == "" {
		out := fallbackExtractDeterministic(route, mediaKindHint, routeTarget, parsed)
		raw, _ := json.Marshal(out)
		return out, string(raw), nil
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = defaultOpenRouterBaseURL
	}
	if strings.TrimSpace(model) == "" {
		model = defaultInboxExtractModel
	}
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}

	schemaSpec := routeExtractionSchemaPrompt(route, mediaKindHint, routeTarget)
	var prefSection strings.Builder
	if strings.TrimSpace(routeTarget) != "" {
		prefSection.WriteString("\n- Destination path: ")
		prefSection.WriteString(strings.TrimSpace(routeTarget))
	}
	if strings.TrimSpace(routeDescription) != "" {
		prefSection.WriteString("\n- Destination description: ")
		prefSection.WriteString(strings.TrimSpace(routeDescription))
	}
	if strings.TrimSpace(globalInstructions) != "" {
		prefSection.WriteString("\n- Global owner preferences: ")
		prefSection.WriteString(strings.TrimSpace(globalInstructions))
	}
	if strings.TrimSpace(routePromptHint) != "" {
		prefSection.WriteString("\n- Route-specific owner preferences: ")
		prefSection.WriteString(strings.TrimSpace(routePromptHint))
	}

	prompt := fmt.Sprintf(
		"Extract structured fields for an Obsidian personal vault note.\n"+
			"Route: %s\n"+
			"Return strictly valid JSON with NO markdown fences.\n"+
			"Schema and rules:\n%s%s\n\n"+
			"Source filename: %s\n"+
			"Existing tags: %s\n"+
			"Content:\n%s",
		route,
		schemaSpec,
		prefSection.String(),
		parsed.Filename,
		strings.Join(parsed.Tags, ", "),
		truncateInboxRunes(parsed.Body, 4000),
	)

	useZDR := shouldUseOpenRouterZDR(baseURL, model)
	respBytes, statusCode, err := doExtractCompletionRequest(ctx, client, apiKey, baseURL, model, prompt, useZDR)
	if err != nil {
		return ExtractedInboxPayload{}, "", err
	}
	if useZDR && isOpenRouterZDRPolicy404(statusCode, respBytes) {
		markOpenRouterZDRUnsupported(baseURL, model)
		respBytes, statusCode, err = doExtractCompletionRequest(ctx, client, apiKey, baseURL, model, prompt, false)
		if err != nil {
			return ExtractedInboxPayload{}, "", err
		}
	}
	if statusCode >= 400 {
		return ExtractedInboxPayload{}, "", fmt.Errorf("llm extract HTTP %d: %s", statusCode, strings.TrimSpace(string(respBytes)))
	}

	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &chatResp); err != nil || len(chatResp.Choices) == 0 {
		return ExtractedInboxPayload{}, "", cmp.Or(err, fmt.Errorf("llm extract returned no choices"))
	}

	content := stripMarkdownJSONFences(chatResp.Choices[0].Message.Content)
	var out ExtractedInboxPayload
	if err := json.Unmarshal([]byte(content), &out); err != nil {
		return ExtractedInboxPayload{}, "", fmt.Errorf("parse extracted JSON: %w", err)
	}
	if out.MediaType == "" && mediaKindHint != "" && !strings.EqualFold(mediaKindHint, "none") {
		out.MediaType = mediaKindHint
	}
	normJSON, _ := json.Marshal(out)
	return out, string(normJSON), nil
}

func doExtractCompletionRequest(
	ctx context.Context,
	client *http.Client,
	apiKey string,
	baseURL string,
	model string,
	prompt string,
	useZDR bool,
) ([]byte, int, error) {
	payload := map[string]any{
		"model":       model,
		"temperature": 0.1,
		"max_tokens":  500,
		"messages": []map[string]string{
			{"role": "system", "content": "You output strictly valid JSON matching the requested schema, with no markdown code fences."},
			{"role": "user", "content": prompt},
		},
	}
	if useZDR {
		payload["provider"] = map[string]any{"zdr": true}
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	endpoint := strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	req.Header.Set("HTTP-Referer", "https://github.com/bdatdo0601/big-boi")
	req.Header.Set("X-Title", "Big Boi Inbox Extractor")

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return respBytes, resp.StatusCode, nil
}

func routeExtractionSchemaPrompt(route, mediaKindHint, routeTarget string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(route)), CustomRoutePrefix) {
		if isMarkdownTargetPath(routeTarget) {
			return `{
  "items": ["concise bullet or checklist entries to append (optional if body is used)"],
  "body": "Optional cleaned Markdown snippet to append if items is empty"
}`
		}
		return `{
  "title": "Short descriptive note title",
  "tags": ["1-3 concise tags"],
  "body": "Cleaned Markdown note body preserving any ![[recording]] wikilinks verbatim"
}`
	}
	switch route {
	case RouteMedia:
		return fmt.Sprintf(`{
  "title": "Canonical title of the movie/book/show/game/manga/anime",
  "mediaType": "One of: Movies, TV-Series, Books, Anime, Manga, Games, Podcast (hint: %s)",
  "genres": ["1-3 genre names only if clearly known; otherwise [] so catalog lookup fills them"],
  "started": true/false,
  "consumed": true/false,
  "ended": true/false,
  "rating": optional number 0-100 if user rated it, else null,
  "priority": optional integer 1-5 if queued, else null,
  "body": "Cleaned user snippet/review/notes in Markdown"
}`, cmp.Or(mediaKindHint, "Movies"))
	case RouteBudget:
		return `{
  "itemName": "Short clean item title e.g. Dinner at Sushi Spot",
  "cost": positive number in USD (null if missing or ambiguous),
  "effectiveDurationDays": integer (1 for one-time expense, 30 for monthly, 365 for annual),
  "budgetCategory": "One of: Essentials, Subscriptions, Invest, Income, Business, Other",
  "isOneTime": true if single/irregular purchase, false if recurring,
  "date": "YYYY-MM-DD if known",
  "body": "Optional concise notes"
}`
	case RouteGrocery:
		return `{
  "items": ["concise normalized grocery items, one item per element"]
}`
	case RouteTodo:
		return `{
  "items": ["concise actionable task strings"],
  "dueDate": "YYYY-MM-DD if a date is mentioned, else empty"
}`
	case RouteBlogDraft:
		return `{
  "title": "Concise blog draft title",
  "summary": "1-sentence summary <= 160 chars",
  "tags": ["1-3 lowercase tags"],
  "body": "Cleaned Markdown draft preserving the author's voice and ideas"
}`
	case RouteReference:
		return `{
  "url": "Primary http(s) URL",
  "title": "Concise descriptive title",
  "tags": ["1-3 lowercase dot-tags"],
  "body": "Concise note on why this link was saved"
}`
	default:
		return `{
  "title": "Short descriptive note title",
  "tags": ["1-3 concise tags"],
  "body": "Cleaned Markdown note body preserving any ![[recording]] wikilinks verbatim"
}`
	}
}

func extractBulletItems(body string) []string {
	var items []string
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		t = strings.TrimPrefix(t, "- [ ]")
		t = strings.TrimPrefix(t, "- [x]")
		t = strings.TrimPrefix(t, "- [X]")
		t = strings.TrimPrefix(t, "-")
		t = strings.TrimPrefix(t, "*")
		t = strings.TrimSpace(t)
		if t != "" && !strings.EqualFold(t, "#triage") {
			items = append(items, t)
		}
	}
	return items
}

func fallbackExtractDeterministic(route, mediaKindHint, routeTarget string, parsed ParsedInboxNote) ExtractedInboxPayload {
	stem := strings.TrimSuffix(parsed.Filename, filepath.Ext(parsed.Filename))
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(route)), CustomRoutePrefix) {
		if isMarkdownTargetPath(routeTarget) {
			return ExtractedInboxPayload{
				Items: extractBulletItems(parsed.Body),
				Body:  parsed.Body,
			}
		}
		title := firstMapValue(parsed.Frontmatter, "title")
		if title == "" && len(parsed.Headings) > 0 {
			title = parsed.Headings[0]
		}
		if title == "" {
			title = stem
		}
		return ExtractedInboxPayload{
			Title: title,
			Tags:  parsed.Tags,
			Body:  parsed.Body,
		}
	}
	switch route {
	case RouteReference:
		return ExtractedInboxPayload{
			URL:   parsed.BareURL,
			Title: stem,
			Tags:  parsed.Tags,
			Body:  parsed.Body,
		}
	case RouteGrocery, RouteTodo:
		return ExtractedInboxPayload{Items: extractBulletItems(parsed.Body)}
	case RouteMedia:
		title := firstMapValue(parsed.Frontmatter, "title", "name")
		if title == "" {
			title = stem
		}
		return ExtractedInboxPayload{
			Title:     title,
			MediaType: cmp.Or(mediaKindHint, "Movies"),
			Body:      parsed.Body,
		}
	default:
		title := firstMapValue(parsed.Frontmatter, "title")
		if title == "" && len(parsed.Headings) > 0 {
			title = parsed.Headings[0]
		}
		if title == "" {
			title = stem
		}
		return ExtractedInboxPayload{
			Title: title,
			Tags:  parsed.Tags,
			Body:  parsed.Body,
		}
	}
}

func stripMarkdownJSONFences(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	return strings.TrimSpace(s)
}
