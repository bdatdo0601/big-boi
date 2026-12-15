package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	defaultOpenRouterBaseURL = "https://openrouter.ai/api/v1"
	defaultInboxJevModel     = "typesafe/jev-1.14"
	defaultInboxExtractModel = "google/gemini-2.5-flash-lite"
)

// Canonical inbox triage route identifiers.
const (
	RouteMedia     = "media"
	RouteBudget    = "budget"
	RouteTodo      = "todo"
	RouteGrocery   = "grocery"
	RouteBlogDraft = "blog_draft"
	RouteReference = "reference"
	RouteNote      = "note"
)

// JevRouteDecision holds Stage 0 / Stage 1 classification outputs.
type JevRouteDecision struct {
	Intent               string             `json:"intent"`
	ActionMode           string             `json:"actionMode"`
	ActionModeConfidence float64            `json:"actionModeConfidence,omitempty"`
	MediaKind            string             `json:"mediaKind,omitempty"`
	HasSchedule          bool               `json:"hasSchedule"`
	Confidence           float64            `json:"confidence"`
	Probabilities        map[string]float64 `json:"probabilities,omitempty"`
	Source               string             `json:"source"` // "frontmatter" | "bare_url" | "jev" | "heuristic"
	MappedRoute          string             `json:"mappedRoute,omitempty"`
}

// ParsedInboxNote holds extracted frontmatter and signal flags for Stage 0 and Stage 1.
type ParsedInboxNote struct {
	Filename      string
	Ext           string
	Frontmatter   map[string]string
	Tags          []string
	Headings      []string
	Body          string
	Excerpt       string
	TriageDirective string // "hold" | "done" | "now" | ""
	ExplicitRoute string
	BareURL       string
	HasURL        bool
	HasAmount     bool
	HasDatetime   bool
	HasAudioEmbed bool
	HasCheckboxes bool
	AudioEmbeds   []string
}

var (
	inboxURLRe        = regexp.MustCompile(`https?://[^\s<>()]+`)
	inboxAmountRe     = regexp.MustCompile(`(?i)(?:\$\s*\d+(?:[.,]\d{1,2})?|\b\d+(?:\.\d{2})\s*(?:usd|dollars?)\b)`)
	inboxDateTimeRe   = regexp.MustCompile(`(?i)\b(?:\d{1,2}(?::\d{2})?\s*(?:am|pm)|tomorrow|tonight|monday|tuesday|wednesday|thursday|friday|saturday|sunday|next\s+week|\d{4}-\d{2}-\d{2})\b`)
	inboxAudioEmbedRe    = regexp.MustCompile(`(?i)!\[\[([^\]|]+\.(?:m4a|mp3|wav|ogg|webm))(?:\|[^\]]*)?\]\]`)
	inboxCheckboxRe      = regexp.MustCompile(`(?m)^\s*-\s+\[[ xX]\]\s+`)
	untitledNoteNameRe   = regexp.MustCompile(`(?i)^untitled(?:\s+\d+)?\.mdx?$`)
)

// IsUntitledNoteFilename reports whether name matches Obsidian's default Untitled note naming.
func IsUntitledNoteFilename(name string) bool {
	return untitledNoteNameRe.MatchString(strings.TrimSpace(filepath.Base(name)))
}

// IsEffectivelyEmptyMarkdown reports whether a parsed Inbox note has no body, URL, or audio embed yet.
func IsEffectivelyEmptyMarkdown(parsed ParsedInboxNote) bool {
	return strings.TrimSpace(parsed.Body) == "" && !parsed.HasAudioEmbed && strings.TrimSpace(parsed.BareURL) == ""
}

// ParseInboxMarkdown inspects frontmatter, triage directives, and signal flags without external dependencies.
func ParseInboxMarkdown(relPath, raw string) ParsedInboxNote {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	fmMap := make(map[string]string)
	var tags []string
	body := normalized

	if strings.HasPrefix(normalized, "---\n") {
		rest := normalized[4:]
		if endIdx := strings.Index(rest, "\n---\n"); endIdx >= 0 {
			header := rest[:endIdx]
			body = rest[endIdx+5:]
			fmMap, tags = parseSimpleFrontmatter(header)
		} else if strings.HasSuffix(rest, "\n---") {
			header := strings.TrimSuffix(rest, "\n---")
			body = ""
			fmMap, tags = parseSimpleFrontmatter(header)
		}
	}

	var headings []string
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			headings = append(headings, strings.TrimSpace(strings.TrimLeft(trimmed, "#")))
		}
	}

	triageVal := strings.ToLower(strings.TrimSpace(fmMap["triage"]))
	if triageVal == "" {
		for _, t := range tags {
			switch strings.ToLower(strings.TrimSpace(t)) {
			case "triage", "triage/now":
				triageVal = "now"
			case "triage/hold":
				triageVal = "hold"
			case "triage/done":
				triageVal = "done"
			}
		}
	}
	if triageVal == "" && strings.Contains(strings.ToLower(body), "#triage") {
		triageVal = "now"
	}

	explicitRoute := normalizeExplicitRoute(firstMapValue(fmMap, "route", "triage_route", "type"))
	bareURL := detectBareURL(body)

	var audioEmbeds []string
	for _, m := range inboxAudioEmbedRe.FindAllStringSubmatch(body, -1) {
		if len(m) >= 2 {
			audioEmbeds = append(audioEmbeds, strings.TrimSpace(m[1]))
		}
	}

	return ParsedInboxNote{
		Filename:        filepath.Base(relPath),
		Ext:             strings.ToLower(filepath.Ext(relPath)),
		Frontmatter:     fmMap,
		Tags:            tags,
		Headings:        headings,
		Body:            strings.TrimSpace(body),
		Excerpt:         truncateInboxRunes(body, 1500),
		TriageDirective: triageVal,
		ExplicitRoute:   explicitRoute,
		BareURL:         bareURL,
		HasURL:          inboxURLRe.MatchString(body),
		HasAmount:       inboxAmountRe.MatchString(body),
		HasDatetime:     inboxDateTimeRe.MatchString(body),
		HasAudioEmbed:   len(audioEmbeds) > 0,
		HasCheckboxes:   inboxCheckboxRe.MatchString(body),
		AudioEmbeds:     audioEmbeds,
	}
}

func parseSimpleFrontmatter(header string) (map[string]string, []string) {
	fields := make(map[string]string)
	var tags []string
	var curListKey string
	for _, line := range strings.Split(header, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if strings.HasPrefix(trim, "- ") && curListKey == "tags" {
			item := trimYAMLQuotes(strings.TrimSpace(strings.TrimPrefix(trim, "- ")))
			item = strings.TrimPrefix(item, "#")
			if item != "" {
				tags = append(tags, item)
			}
			continue
		}
		curListKey = ""
		colon := strings.IndexByte(trim, ':')
		if colon <= 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(trim[:colon]))
		v := strings.TrimSpace(trim[colon+1:])
		if k == "tags" {
			if v == "" {
				curListKey = "tags"
				continue
			}
			if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
				inner := strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")
				for _, part := range strings.Split(inner, ",") {
					t := strings.TrimPrefix(trimYAMLQuotes(strings.TrimSpace(part)), "#")
					if t != "" {
						tags = append(tags, t)
					}
				}
				continue
			}
			t := strings.TrimPrefix(trimYAMLQuotes(v), "#")
			if t != "" {
				tags = append(tags, t)
			}
			continue
		}
		fields[k] = trimYAMLQuotes(v)
	}
	return fields, tags
}

func trimYAMLQuotes(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func firstMapValue(m map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	return ""
}

func normalizeExplicitRoute(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "media", "media_item", "movie", "movies", "book", "books", "tv", "tv-series", "anime", "manga", "game":
		return RouteMedia
	case "budget", "budget_expense", "expense", "finance":
		return RouteBudget
	case "todo", "todo_reminder", "reminder", "task", "tasks":
		return RouteTodo
	case "grocery", "groceries", "shopping":
		return RouteGrocery
	case "blog", "blog_draft", "draft", "post":
		return RouteBlogDraft
	case "reference", "reference_url", "bookmark", "link":
		return RouteReference
	case "note", "personal_note", "journal":
		return RouteNote
	default:
		return ""
	}
}

func detectBareURL(body string) string {
	var nonEmpty []string
	for _, line := range strings.Split(body, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.EqualFold(trim, "#triage") {
			continue
		}
		nonEmpty = append(nonEmpty, trim)
	}
	if len(nonEmpty) == 0 || len(nonEmpty) > 2 {
		return ""
	}
	for _, line := range nonEmpty {
		if u, err := url.Parse(line); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && !strings.ContainsAny(line, " \t") {
			return line
		}
	}
	return ""
}

// MapIntentToRoute maps a Jev intent label to a canonical Route constant.
func MapIntentToRoute(intent string) string {
	switch strings.ToLower(strings.TrimSpace(intent)) {
	case "media_item":
		return RouteMedia
	case "budget_expense":
		return RouteBudget
	case "todo_reminder":
		return RouteTodo
	case "grocery":
		return RouteGrocery
	case "blog_draft":
		return RouteBlogDraft
	case "reference_url":
		return RouteReference
	case "personal_note":
		return RouteNote
	default:
		return ""
	}
}

// RouteConfigFor returns the route configuration matching a canonical route key.
func RouteConfigFor(cfg InboxTriageConfig, route string) (InboxRouteConfig, bool) {
	switch route {
	case RouteMedia:
		return cfg.Routes.Media, true
	case RouteBudget:
		return cfg.Routes.Budget, true
	case RouteTodo:
		return cfg.Routes.Todo, true
	case RouteGrocery:
		return cfg.Routes.Grocery, true
	case RouteBlogDraft:
		return cfg.Routes.BlogDraft, true
	case RouteReference:
		return cfg.Routes.Reference, true
	case RouteNote:
		return cfg.Routes.Note, true
	default:
		return InboxRouteConfig{}, false
	}
}

// ClassifyInboxWithJev calls OpenRouter /api/alpha/decisions using Jev for fast closed-set routing.
func ClassifyInboxWithJev(
	ctx context.Context,
	client *http.Client,
	apiKey string,
	baseURL string,
	model string,
	parsed ParsedInboxNote,
) (JevRouteDecision, error) {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = defaultOpenRouterBaseURL
	}
	if strings.TrimSpace(model) == "" {
		model = defaultInboxJevModel
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}

	fmKeys := make([]string, 0, len(parsed.Frontmatter))
	for k := range parsed.Frontmatter {
		fmKeys = append(fmKeys, k)
	}
	sort.Strings(fmKeys)

	state := map[string]any{
		"filename":         parsed.Filename,
		"ext":              parsed.Ext,
		"frontmatter_keys": strings.Join(fmKeys, ", "),
		"tags":             strings.Join(parsed.Tags, ", "),
		"headings":         strings.Join(parsed.Headings, " | "),
		"excerpt":          parsed.Excerpt,
		"has_url":          parsed.HasURL,
		"has_amount":       parsed.HasAmount,
		"has_datetime":     parsed.HasDatetime,
		"has_audio_embed":  parsed.HasAudioEmbed,
		"has_checkboxes":   parsed.HasCheckboxes,
	}

	questions := map[string]any{
		"intent": map[string]any{
			"type":         "choice",
			"instructions": "Classify the primary intent of this personal vault inbox note.",
			"criteria": map[string]string{
				"media_item":     "A movie, TV series, book, anime, manga, game, or podcast recommendation, snippet, or review",
				"budget_expense": "A restaurant visit, purchase, bill, subscription, or financial expense/income entry",
				"todo_reminder":  "An action item, reminder, appointment, or task to complete",
				"grocery":        "A grocery or household shopping list",
				"reference_url":  "A link, article, repo, or video saved mainly to read or watch later",
				"blog_draft":      "Long-form writing or an essay outline intended as a blog post draft",
				"personal_note":   "A standalone personal thought, journal reflection, voice memo note, or meeting note",
				"project_or_trip": "A trip plan, vacation itinerary, multi-step project, or event planning note",
				"multi_item":      "Contains multiple unrelated items needing separate destinations",
				"unclear":         "Too vague or incomplete to classify safely",
			},
		},
		"action_mode": map[string]any{
			"type":         "choice",
			"instructions": "Decide whether this note can be structured and filed by the automated extraction pipeline (which normalizes titles, media types, genres, and tags) or genuinely requires an interactive AI assistant.",
			"criteria": map[string]string{
				"auto_file":        "Clear single category that can be filed directly using a template, even if brief",
				"needs_enrichment": "Clear single category (such as a brief movie/book/game rating, expense, list, link, or note) where automated extraction and catalog lookup can fill in canonical title, media type, genres, or tags",
				"needs_assistant":  "Genuinely ambiguous intent, multiple unrelated topics/destinations, trip or project planning, or requires external actions like calendar scheduling or web research",
			},
		},
		"media_kind": map[string]any{
			"type":         "choice",
			"instructions": "If intent is media_item, choose the media kind; otherwise choose none.",
			"criteria": map[string]string{
				"Movies":    "Movie or film",
				"TV-Series": "TV series or show",
				"Books":     "Book or novel",
				"Anime":     "Anime series or movie",
				"Manga":     "Manga or comic",
				"Games":     "Video game",
				"Podcast":   "Podcast",
				"none":      "Not a media item",
			},
		},
		"has_schedule": map[string]any{
			"type":         "choice",
			"instructions": "Does this note specify a concrete date or time for an event, deadline, or reminder?",
			"criteria": map[string]string{
				"yes": "Contains a specific date, day, or time to schedule or be reminded on",
				"no":  "No specific schedule or appointment time",
			},
		},
	}

	useZDR := shouldUseOpenRouterZDR(baseURL, model)
	respBytes, statusCode, err := doJevDecisionsRequest(ctx, client, apiKey, baseURL, model, state, questions, useZDR)
	if err != nil {
		return JevRouteDecision{}, err
	}
	if useZDR && isOpenRouterZDRPolicy404(statusCode, respBytes) {
		markOpenRouterZDRUnsupported(baseURL, model)
		respBytes, statusCode, err = doJevDecisionsRequest(ctx, client, apiKey, baseURL, model, state, questions, false)
		if err != nil {
			return JevRouteDecision{}, err
		}
	}
	if statusCode >= 400 {
		return JevRouteDecision{}, fmt.Errorf("jev inbox decisions HTTP %d: %s", statusCode, strings.TrimSpace(string(respBytes)))
	}

	var out struct {
		Answers map[string]struct {
			Choice        string             `json:"choice"`
			Value         any                `json:"value"`
			Confidence    float64            `json:"confidence"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
	}
	if err := json.Unmarshal(respBytes, &out); err != nil {
		return JevRouteDecision{}, err
	}

	dec := JevRouteDecision{Source: "jev"}
	if ans, ok := out.Answers["intent"]; ok {
		choice, conf := pickJevChoice(ans.Choice, ans.Value, ans.Confidence, ans.Probabilities)
		dec.Intent = strings.ToLower(strings.TrimSpace(choice))
		dec.Confidence = conf
		dec.Probabilities = ans.Probabilities
		dec.MappedRoute = MapIntentToRoute(dec.Intent)
	}
	if ans, ok := out.Answers["action_mode"]; ok {
		choice, conf := pickJevChoice(ans.Choice, ans.Value, ans.Confidence, ans.Probabilities)
		dec.ActionMode = strings.ToLower(strings.TrimSpace(choice))
		dec.ActionModeConfidence = conf
	}
	if ans, ok := out.Answers["media_kind"]; ok {
		choice, conf := pickJevChoice(ans.Choice, ans.Value, ans.Confidence, ans.Probabilities)
		if conf >= 0.45 && !strings.EqualFold(choice, "none") {
			dec.MediaKind = strings.TrimSpace(choice)
		}
	}
	if ans, ok := out.Answers["has_schedule"]; ok {
		choice, conf := pickJevChoice(ans.Choice, ans.Value, ans.Confidence, ans.Probabilities)
		dec.HasSchedule = strings.EqualFold(strings.TrimSpace(choice), "yes") && conf >= 0.55
	}
	return dec, nil
}

func doJevDecisionsRequest(
	ctx context.Context,
	client *http.Client,
	apiKey string,
	baseURL string,
	model string,
	state map[string]any,
	questions map[string]any,
	useZDR bool,
) ([]byte, int, error) {
	payload := map[string]any{
		"model":     model,
		"state":     state,
		"questions": questions,
	}
	if useZDR {
		payload["provider"] = map[string]any{"zdr": true}
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, inboxDecisionsEndpoint(baseURL), bytes.NewReader(rawBody))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	req.Header.Set("HTTP-Referer", "https://github.com/bdatdo0601/big-boi")
	req.Header.Set("X-Title", "Big Boi Inbox Triage")

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return respBytes, resp.StatusCode, nil
}

func inboxDecisionsEndpoint(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base, ok := strings.CutSuffix(trimmed, "/api/v1"); ok {
		return base + "/api/alpha/decisions"
	}
	return trimmed + "/api/alpha/decisions"
}

func pickJevChoice(choice string, value any, conf float64, probs map[string]float64) (string, float64) {
	val := strings.TrimSpace(choice)
	if val == "" && value != nil {
		val = strings.TrimSpace(fmt.Sprint(value))
	}
	if val == "" && len(probs) > 0 {
		bestProb := -1.0
		for k, p := range probs {
			if p > bestProb {
				bestProb = p
				val = k
			}
		}
		if conf == 0 && bestProb > 0 {
			conf = bestProb
		}
	}
	if conf == 0 && val != "" && len(probs) > 0 {
		if p, ok := probs[val]; ok {
			conf = p
		}
	}
	return val, conf
}

func truncateInboxRunes(s string, maxRunes int) string {
	trimmed := strings.TrimSpace(s)
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	return strings.TrimSpace(string(runes[:maxRunes]))
}
