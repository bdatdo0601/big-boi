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

// CustomRoutePrefix prefixes mapped route identifiers for user-defined folder mappings.
const CustomRoutePrefix = "custom:"

// JevRouteDecision holds Stage 0 / Stage 1 classification outputs.
type JevRouteDecision struct {
	Intent        string             `json:"intent"`
	MediaKind     string             `json:"mediaKind,omitempty"`
	Confidence    float64            `json:"confidence"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Source        string             `json:"source"` // "frontmatter" | "bare_url" | "jev" | "no_enabled_routes" | "unconfigured" | "jev_error" | "audio_grace_expired" | "image_attachment"
	MappedRoute   string             `json:"mappedRoute,omitempty"`
}

// ParsedInboxNote holds extracted frontmatter and signal flags for Stage 0 and Stage 1.
type ParsedInboxNote struct {
	Filename         string
	Ext              string
	Frontmatter      map[string]string
	Tags             []string
	Headings         []string
	Body             string
	Excerpt          string
	TriageDirective  string // "hold" | "done" | "now" | ""
	ExplicitRoute    string
	ExplicitRouteRaw string
	BareURL          string
	HasURL           bool
	HasAmount        bool
	HasDatetime      bool
	HasAudioEmbed    bool
	HasCheckboxes    bool
	AudioEmbeds      []string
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

	explicitRouteRaw := firstMapValue(fmMap, "route", "triage_route", "type")
	explicitRoute := normalizeExplicitRoute(explicitRouteRaw)
	bareURL := detectBareURL(body)

	var audioEmbeds []string
	for _, m := range inboxAudioEmbedRe.FindAllStringSubmatch(body, -1) {
		if len(m) >= 2 {
			audioEmbeds = append(audioEmbeds, strings.TrimSpace(m[1]))
		}
	}

	return ParsedInboxNote{
		Filename:         filepath.Base(relPath),
		Ext:              strings.ToLower(filepath.Ext(relPath)),
		Frontmatter:      fmMap,
		Tags:             tags,
		Headings:         headings,
		Body:             strings.TrimSpace(body),
		Excerpt:          truncateInboxRunes(body, 1500),
		TriageDirective:  triageVal,
		ExplicitRoute:    explicitRoute,
		ExplicitRouteRaw: explicitRouteRaw,
		BareURL:          bareURL,
		HasURL:           inboxURLRe.MatchString(body),
		HasAmount:        inboxAmountRe.MatchString(body),
		HasDatetime:      inboxDateTimeRe.MatchString(body),
		HasAudioEmbed:    len(audioEmbeds) > 0,
		HasCheckboxes:    inboxCheckboxRe.MatchString(body),
		AudioEmbeds:      audioEmbeds,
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

// CustomRouteKey formats the canonical route key for a custom folder mapping ID.
func CustomRouteKey(id string) string {
	clean := strings.TrimSpace(id)
	if clean == "" {
		return ""
	}
	return CustomRoutePrefix + clean
}

// ParseCustomRouteID extracts the custom route ID from a "custom:<id>" route string.
func ParseCustomRouteID(route string) (string, bool) {
	trimmed := strings.TrimSpace(route)
	if !strings.HasPrefix(strings.ToLower(trimmed), CustomRoutePrefix) {
		return "", false
	}
	id := strings.TrimSpace(trimmed[len(CustomRoutePrefix):])
	if id == "" {
		return "", false
	}
	return id, true
}

// CustomRouteConfigFor returns the custom route configuration matching a "custom:<id>" route key.
func CustomRouteConfigFor(cfg InboxTriageConfig, route string) (InboxCustomRouteConfig, bool) {
	id, ok := ParseCustomRouteID(route)
	if !ok {
		return InboxCustomRouteConfig{}, false
	}
	for _, cr := range cfg.CustomRoutes {
		if strings.EqualFold(strings.TrimSpace(cr.ID), id) {
			return cr, true
		}
	}
	return InboxCustomRouteConfig{}, false
}

// ResolveExplicitRoute maps a frontmatter route string to either a built-in route or an enabled custom route.
func ResolveExplicitRoute(raw string, cfg InboxTriageConfig) string {
	if builtin := normalizeExplicitRoute(raw); builtin != "" {
		return builtin
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if id, ok := ParseCustomRouteID(trimmed); ok {
		for _, cr := range cfg.CustomRoutes {
			if strings.EqualFold(cr.ID, id) {
				return CustomRouteKey(cr.ID)
			}
		}
		return ""
	}
	for _, cr := range cfg.CustomRoutes {
		if strings.EqualFold(cr.ID, trimmed) || strings.EqualFold(cr.Name, trimmed) {
			return CustomRouteKey(cr.ID)
		}
	}
	return ""
}

// MapIntentToRoute maps a Jev intent label to a canonical built-in or custom Route key.
func MapIntentToRoute(intent string, cfg InboxTriageConfig) string {
	clean := strings.ToLower(strings.TrimSpace(intent))
	switch clean {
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
		if cr, ok := CustomRouteConfigFor(cfg, clean); ok {
			return CustomRouteKey(cr.ID)
		}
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

// ClassifyInboxWithJev calls OpenRouter /api/alpha/decisions using Jev for closed-set routing against known destinations.
func ClassifyInboxWithJev(
	ctx context.Context,
	client *http.Client,
	apiKey string,
	baseURL string,
	model string,
	parsed ParsedInboxNote,
	cfg InboxTriageConfig,
) (JevRouteDecision, error) {
	intentCriteria := make(map[string]string)
	hasRoute := false
	if cfg.Routes.Media.IsEnabled() {
		intentCriteria["media_item"] = "A movie, TV series, book, anime, manga, game, or podcast recommendation, snippet, or review"
		hasRoute = true
	}
	if cfg.Routes.Budget.IsEnabled() {
		intentCriteria["budget_expense"] = "A restaurant visit, purchase, bill, subscription, or financial expense/income entry"
		hasRoute = true
	}
	if cfg.Routes.Todo.IsEnabled() {
		intentCriteria["todo_reminder"] = "An action item, reminder, appointment, or task to complete"
		hasRoute = true
	}
	if cfg.Routes.Grocery.IsEnabled() {
		intentCriteria["grocery"] = "A grocery or household shopping list"
		hasRoute = true
	}
	if cfg.Routes.Reference.IsEnabled() {
		intentCriteria["reference_url"] = "A link, article, repo, or video saved mainly to read or watch later"
		hasRoute = true
	}
	if cfg.Routes.BlogDraft.IsEnabled() {
		intentCriteria["blog_draft"] = "Long-form writing or an essay outline intended as a blog post draft"
		hasRoute = true
	}
	if cfg.Routes.Note.IsEnabled() {
		intentCriteria["personal_note"] = "A standalone personal thought, journal reflection, voice memo note, or meeting note"
		hasRoute = true
	}
	for _, cr := range cfg.CustomRoutes {
		if !cr.IsEnabled() || strings.TrimSpace(cr.Target) == "" {
			continue
		}
		key := CustomRouteKey(cr.ID)
		if key == "" {
			continue
		}
		if strings.TrimSpace(cr.Description) != "" {
			intentCriteria[key] = fmt.Sprintf("%s (destination: %s): %s", cr.Name, cr.Target, cr.Description)
		} else {
			intentCriteria[key] = fmt.Sprintf("%s (destination: %s)", cr.Name, cr.Target)
		}
		hasRoute = true
	}
	if !hasRoute {
		return JevRouteDecision{
			Intent: "unclear",
			Source: "no_enabled_routes",
		}, nil
	}

	intentCriteria["multi_item"] = "Contains multiple unrelated items belonging in different destinations"
	intentCriteria["unclear"] = "Too vague, incomplete, or does not clearly fit any configured destination"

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
			"instructions": "Classify which configured personal vault destination this inbox note belongs to, or choose unclear/multi_item if unsure.",
			"criteria":     intentCriteria,
		},
	}
	if cfg.Routes.Media.IsEnabled() {
		questions["media_kind"] = map[string]any{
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
		}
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
		dec.MappedRoute = MapIntentToRoute(dec.Intent, cfg)
	}
	if ans, ok := out.Answers["media_kind"]; ok {
		choice, conf := pickJevChoice(ans.Choice, ans.Value, ans.Confidence, ans.Probabilities)
		if conf >= 0.45 && !strings.EqualFold(choice, "none") {
			dec.MediaKind = strings.TrimSpace(choice)
		}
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
