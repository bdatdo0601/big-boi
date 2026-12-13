package ingest

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	defaultOpenRouterBaseURL = "https://openrouter.ai/api/v1"
	defaultJevModel          = "typesafe/jev-1.14"
	defaultFallbackLLMModel  = "google/gemini-2.5-flash-lite"
	jevConfidenceThreshold   = 0.60
	maxAutoTags              = 3
)

// CuratedDotTags defines the base dot-tag taxonomy used for deterministic and Jev auto-tagging.
var CuratedDotTags = []string{
	"dev.go",
	"dev.ts",
	"dev.rust",
	"dev.python",
	"dev.web",
	"dev.infra",
	"dev.cli",
	"dev.db",
	"dev.security",
	"ai.llm",
	"ai.agents",
	"ai.ml",
	"cloud.aws",
	"cloud.k8s",
	"design.ui",
	"docs",
	"tools",
	"reading.blog",
	"paper.research",
	"video",
	"career",
}

// EnrichConfig configures deterministic, Jev, and fallback LLM reference enrichment.
type EnrichConfig struct {
	OpenRouterAPIKey  string
	OpenRouterBaseURL string
	JevModel          string
	FallbackModel     string
	ZDR               bool
	HTTPClient        *http.Client
}

// EnrichInput supplies scraped metadata and existing tags for enriching a reference.
type EnrichInput struct {
	URL          string
	Title        string
	Description  string
	Notes        string
	Meta         URLMetadata
	ExistingTags []string
}

// EnrichResult returns auto-assigned tags, optional description fallback, content kind, and tier used.
type EnrichResult struct {
	Tags        []string
	Description string
	ContentKind string
	Tier        string
}

// ReferenceEnricher enriches saved references with tags, content kind, and descriptions.
type ReferenceEnricher interface {
	Enrich(ctx context.Context, in EnrichInput) (EnrichResult, error)
}

// HybridEnricher runs deterministic domain/keyword tagging first, then Jev (/api/alpha/decisions),
// and falls back to a fast generative LLM only when needed.
type HybridEnricher struct {
	cfg EnrichConfig
}

// NewReferenceEnricher constructs a HybridEnricher with safe defaults (ZDR=true).
func NewReferenceEnricher(cfg EnrichConfig) *HybridEnricher {
	if strings.TrimSpace(cfg.OpenRouterBaseURL) == "" {
		cfg.OpenRouterBaseURL = defaultOpenRouterBaseURL
	}
	if strings.TrimSpace(cfg.JevModel) == "" {
		cfg.JevModel = defaultJevModel
	}
	if strings.TrimSpace(cfg.FallbackModel) == "" {
		cfg.FallbackModel = defaultFallbackLLMModel
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	}
	return &HybridEnricher{cfg: cfg}
}

// Enrich runs Tier-1 deterministic rules, then optional Tier-2 Jev decisions, then optional Tier-3 LLM fallback.
func (e *HybridEnricher) Enrich(ctx context.Context, in EnrichInput) (EnrichResult, error) {
	detTags, contentKind := InferDeterministicTags(in.URL, in.Meta, in.ExistingTags)
	if contentKind == "" {
		contentKind = in.Meta.ContentKind
	}
	desc := firstNonEmpty(strings.TrimSpace(in.Description), strings.TrimSpace(in.Meta.Description))

	result := EnrichResult{
		Tags:        detTags,
		Description: desc,
		ContentKind: contentKind,
		Tier:        "deterministic",
	}
	if len(detTags) == 0 {
		result.Tier = "none"
	}

	apiKey := strings.TrimSpace(e.cfg.OpenRouterAPIKey)
	if apiKey == "" {
		return result, nil
	}

	var firstErr error
	if len(result.Tags) < 2 || result.ContentKind == "" {
		jevTags, jevKind, err := e.classifyWithJev(ctx, in, result.Tags)
		if err != nil {
			firstErr = err
		} else {
			if len(jevTags) > 0 {
				result.Tags = mergeTags(result.Tags, jevTags, maxAutoTags)
				if result.Tier == "none" {
					result.Tier = "jev"
				}
			}
			if result.ContentKind == "" && jevKind != "" {
				result.ContentKind = jevKind
			}
		}
	}

	needsTags := len(result.Tags) == 0
	needsDesc := result.Description == "" && strings.TrimSpace(in.Meta.Excerpt) != ""
	if needsTags || needsDesc {
		llmTags, llmDesc, err := e.fallbackWithLLM(ctx, in, needsTags, needsDesc)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
		} else {
			if needsTags && len(llmTags) > 0 {
				result.Tags = mergeTags(result.Tags, llmTags, maxAutoTags)
				result.Tier = "llm"
			}
			if needsDesc && llmDesc != "" {
				result.Description = llmDesc
			}
		}
	}

	return result, firstErr
}

var hostTagRules = []struct {
	hosts []string
	tags  []string
	kind  string
}{
	{hosts: []string{"go.dev", "pkg.go.dev", "gobyexample.com", "go.googlesource.com"}, tags: []string{"dev.go", "docs"}, kind: "docs"},
	{hosts: []string{"typescriptlang.org", "react.dev", "vuejs.org", "svelte.dev", "nextjs.org", "tailwindcss.com", "astro.build"}, tags: []string{"dev.web", "dev.ts"}, kind: "docs"},
	{hosts: []string{"developer.mozilla.org", "web.dev", "css-tricks.com", "htmx.org"}, tags: []string{"dev.web", "docs"}, kind: "docs"},
	{hosts: []string{"doc.rust-lang.org", "crates.io", "docs.rs", "rust-lang.org"}, tags: []string{"dev.rust"}, kind: "docs"},
	{hosts: []string{"pypi.org", "docs.python.org", "docs.astral.sh"}, tags: []string{"dev.python"}, kind: "docs"},
	{hosts: []string{"docs.aws.amazon.com"}, tags: []string{"cloud.aws", "docs"}, kind: "docs"},
	{hosts: []string{"aws.amazon.com"}, tags: []string{"cloud.aws"}, kind: "article"},
	{hosts: []string{"kubernetes.io", "helm.sh", "cilium.io"}, tags: []string{"cloud.k8s", "docs"}, kind: "docs"},
	{hosts: []string{"arxiv.org", "scholar.google.com", "openreview.net", "semanticscholar.org", "aclanthology.org"}, tags: []string{"paper.research"}, kind: "paper"},
	{hosts: []string{"youtube.com", "youtu.be", "vimeo.com"}, tags: []string{"video"}, kind: "video"},
	{hosts: []string{"huggingface.co", "openrouter.ai", "anthropic.com", "openai.com", "deepmind.google", "ollama.com", "modelcontextprotocol.io"}, tags: []string{"ai.llm"}, kind: "docs"},
	{hosts: []string{"news.ycombinator.com", "lobste.rs", "substack.com", "medium.com", "dev.to", "martinfowler.com", "simonwillison.net", "jvns.ca"}, tags: []string{"reading.blog"}, kind: "article"},
	{hosts: []string{"figma.com", "ui.shadcn.com", "lucide.dev", "dribbble.com"}, tags: []string{"design.ui"}, kind: "tool"},
	{hosts: []string{"postgresql.org", "sqlite.org", "redis.io", "duckdb.org"}, tags: []string{"dev.db"}, kind: "docs"},
	{hosts: []string{"owasp.org", "cheatsheetseries.owasp.org", "tailscale.com", "nebula.defined.net"}, tags: []string{"dev.security", "dev.infra"}, kind: "docs"},
}

var keywordTagSynonyms = map[string]string{
	"go":           "dev.go",
	"golang":       "dev.go",
	"typescript":   "dev.ts",
	"javascript":   "dev.ts",
	"react":        "dev.web",
	"svelte":       "dev.web",
	"astro":        "dev.web",
	"tailwind":     "dev.web",
	"css":          "dev.web",
	"html":         "dev.web",
	"rust":         "dev.rust",
	"python":       "dev.python",
	"kubernetes":   "cloud.k8s",
	"k8s":          "cloud.k8s",
	"helm":         "cloud.k8s",
	"aws":          "cloud.aws",
	"cdk":          "cloud.aws",
	"terraform":    "dev.infra",
	"docker":       "dev.infra",
	"nebula":       "dev.infra",
	"cli":          "dev.cli",
	"terminal":     "dev.cli",
	"shell":        "dev.cli",
	"postgres":     "dev.db",
	"postgresql":   "dev.db",
	"sqlite":       "dev.db",
	"sql":          "dev.db",
	"duckdb":       "dev.db",
	"redis":        "dev.db",
	"security":     "dev.security",
	"oauth":        "dev.security",
	"oidc":         "dev.security",
	"llm":          "ai.llm",
	"openai":       "ai.llm",
	"anthropic":    "ai.llm",
	"gemini":       "ai.llm",
	"agent":        "ai.agents",
	"agents":       "ai.agents",
	"mcp":          "ai.agents",
	"machine learning": "ai.ml",
	"ml":           "ai.ml",
	"pytorch":      "ai.ml",
	"ui":           "design.ui",
	"design":       "design.ui",
	"figma":        "design.ui",
	"documentation": "docs",
	"docs":         "docs",
	"resume":       "career",
	"interview":    "career",
}

// InferDeterministicTags derives normalized dot-tags and content kind from URL, scraped metadata, and existing taxonomy.
func InferDeterministicTags(rawURL string, meta URLMetadata, existingTags []string) ([]string, string) {
	var tags []string
	contentKind := strings.TrimSpace(meta.ContentKind)

	existingMap := make(map[string]string, len(existingTags)+len(CuratedDotTags))
	for _, t := range CuratedDotTags {
		existingMap[strings.ToLower(t)] = t
	}
	for _, t := range existingTags {
		if norm := normalizeDotTag(t); norm != "" {
			existingMap[norm] = norm
		}
	}

	if parsed, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && parsed.Hostname() != "" {
		host := strings.ToLower(strings.TrimPrefix(parsed.Hostname(), "www."))
		lowerPath := strings.ToLower(parsed.Path)

		for _, rule := range hostTagRules {
			if hostMatchesAny(host, rule.hosts) {
				tags = append(tags, rule.tags...)
				if contentKind == "" {
					contentKind = rule.kind
				}
				break
			}
		}

		if host == "github.com" || host == "gitlab.com" || host == "codeberg.org" {
			parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
			if len(parts) >= 2 && contentKind == "" {
				contentKind = "repo"
			}
			if len(parts) >= 2 && len(meta.Keywords) == 0 {
				tags = append(tags, "tools")
			}
		}

		if strings.HasPrefix(host, "docs.") || strings.Contains(lowerPath, "/docs/") || lowerPath == "/docs" {
			tags = append(tags, "docs")
			if contentKind == "" {
				contentKind = "docs"
			}
		}
		if strings.HasPrefix(host, "blog.") || strings.Contains(lowerPath, "/blog/") || strings.Contains(lowerPath, "/posts/") {
			tags = append(tags, "reading.blog")
			if contentKind == "" {
				contentKind = "article"
			}
		}
	}

	for _, kw := range meta.Keywords {
		lowerKW := strings.ToLower(strings.TrimSpace(kw))
		if lowerKW == "" {
			continue
		}
		if matched, ok := existingMap[lowerKW]; ok {
			tags = append(tags, matched)
			continue
		}
		if mapped, ok := keywordTagSynonyms[lowerKW]; ok {
			tags = append(tags, mapped)
			continue
		}
		for _, word := range strings.FieldsFunc(lowerKW, func(r rune) bool {
			return r == '-' || r == '_' || r == ' ' || r == '/'
		}) {
			if mapped, ok := keywordTagSynonyms[word]; ok {
				tags = append(tags, mapped)
				break
			}
		}
	}

	switch contentKind {
	case "paper":
		tags = append(tags, "paper.research")
	case "video":
		tags = append(tags, "video")
	}

	return mergeTags(nil, tags, maxAutoTags), contentKind
}

func hostMatchesAny(host string, candidates []string) bool {
	for _, c := range candidates {
		if host == c || strings.HasSuffix(host, "."+c) {
			return true
		}
	}
	return false
}

func (e *HybridEnricher) classifyWithJev(ctx context.Context, in EnrichInput, currentTags []string) ([]string, string, error) {
	taxonomy := buildCandidateTaxonomy(in.ExistingTags, currentTags)
	primaryCriteria := make(map[string]string, len(taxonomy)+1)
	for _, tag := range taxonomy {
		primaryCriteria[tag] = tag
	}
	primaryCriteria["other"] = "other"

	secondaryCriteria := make(map[string]string, len(taxonomy)+1)
	for _, tag := range taxonomy {
		secondaryCriteria[tag] = tag
	}
	secondaryCriteria["none"] = "none"

	state := map[string]any{
		"url":         in.URL,
		"title":       firstNonEmpty(in.Title, in.Meta.Title),
		"site_name":   in.Meta.SiteName,
		"description": firstNonEmpty(in.Description, in.Meta.Description),
		"notes":       in.Notes,
		"keywords":    strings.Join(in.Meta.Keywords, ", "),
		"excerpt":     truncateRunes(in.Meta.Excerpt, 900),
	}

	questions := map[string]any{
		"primary_tag": map[string]any{
			"type":         "choice",
			"instructions": "Select the single best dot-tag category for this reference, or other if none fit.",
			"criteria":     primaryCriteria,
		},
		"secondary_tag": map[string]any{
			"type":         "choice",
			"instructions": "Select an optional complementary second dot-tag, or none.",
			"criteria":     secondaryCriteria,
		},
		"content_kind": map[string]any{
			"type":         "choice",
			"instructions": "Classify the format of this reference.",
			"criteria": map[string]string{
				"article": "article",
				"repo":    "repo",
				"tool":    "tool",
				"docs":    "docs",
				"video":   "video",
				"paper":   "paper",
				"social":  "social",
			},
		},
	}

	payload := map[string]any{
		"model":     e.cfg.JevModel,
		"state":     state,
		"questions": questions,
	}
	if e.cfg.ZDR && strings.Contains(strings.ToLower(e.cfg.OpenRouterBaseURL), "openrouter.ai") {
		payload["provider"] = map[string]any{"zdr": true}
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, decisionsEndpoint(e.cfg.OpenRouterBaseURL), bytes.NewReader(rawBody))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(e.cfg.OpenRouterAPIKey))
	req.Header.Set("HTTP-Referer", "https://github.com/bdatdo0601/big-boi")
	req.Header.Set("X-Title", "Big Boi Reference Tagger")

	resp, err := e.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("jev decisions HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var parsed struct {
		Answers map[string]struct {
			Choice        string             `json:"choice"`
			Value         any                `json:"value"`
			Confidence    float64            `json:"confidence"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, "", err
	}

	var chosenTags []string
	for _, qID := range []string{"primary_tag", "secondary_tag"} {
		ans, ok := parsed.Answers[qID]
		if !ok {
			continue
		}
		choice, conf := pickChoiceAndConfidence(ans.Choice, ans.Value, ans.Confidence, ans.Probabilities)
		lower := strings.ToLower(strings.TrimSpace(choice))
		if lower == "" || lower == "other" || lower == "none" {
			continue
		}
		if conf >= jevConfidenceThreshold {
			if norm := normalizeDotTag(lower); norm != "" {
				chosenTags = append(chosenTags, norm)
			}
		}
	}

	var kind string
	if ans, ok := parsed.Answers["content_kind"]; ok {
		choice, conf := pickChoiceAndConfidence(ans.Choice, ans.Value, ans.Confidence, ans.Probabilities)
		if conf >= 0.50 {
			kind = strings.ToLower(strings.TrimSpace(choice))
		}
	}

	return mergeTags(nil, chosenTags, maxAutoTags), kind, nil
}

func (e *HybridEnricher) fallbackWithLLM(ctx context.Context, in EnrichInput, needTags, needDesc bool) ([]string, string, error) {
	existingList := buildCandidateTaxonomy(in.ExistingTags, nil)
	prompt := fmt.Sprintf(
		"Classify this bookmark for a personal developer reference library.\n"+
			"Return strictly JSON: {\"tags\": [\"...\"], \"description\": \"...\"}.\n"+
			"Rules:\n"+
			"- Reuse existing dot-tags when they fit: %s\n"+
			"- Propose 1-2 short lowercase dot-tags (e.g. dev.go, ai.agents) only if needTags=%v; otherwise [].\n"+
			"- Write a concise 1-sentence summary (<=160 chars) only if needDesc=%v; otherwise \"\".\n\n"+
			"URL: %s\nTitle: %s\nSite: %s\nKeywords: %s\nExcerpt: %s",
		strings.Join(existingList, ", "),
		needTags,
		needDesc,
		in.URL,
		firstNonEmpty(in.Title, in.Meta.Title),
		in.Meta.SiteName,
		strings.Join(in.Meta.Keywords, ", "),
		truncateRunes(in.Meta.Excerpt, 900),
	)

	payload := map[string]any{
		"model":       e.cfg.FallbackModel,
		"temperature": 0.1,
		"max_tokens":  180,
		"messages": []map[string]string{
			{"role": "system", "content": "You output strictly valid JSON with no markdown fences."},
			{"role": "user", "content": prompt},
		},
	}
	if e.cfg.ZDR && strings.Contains(strings.ToLower(e.cfg.OpenRouterBaseURL), "openrouter.ai") {
		payload["provider"] = map[string]any{"zdr": true}
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	endpoint := strings.TrimRight(strings.TrimSpace(e.cfg.OpenRouterBaseURL), "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(e.cfg.OpenRouterAPIKey))
	req.Header.Set("HTTP-Referer", "https://github.com/bdatdo0601/big-boi")
	req.Header.Set("X-Title", "Big Boi Reference Tagger")

	resp, err := e.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("llm enrich HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &chatResp); err != nil || len(chatResp.Choices) == 0 {
		return nil, "", cmp.Or(err, fmt.Errorf("llm enrich returned no choices"))
	}

	content := strings.TrimSpace(chatResp.Choices[0].Message.Content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var out struct {
		Tags        []string `json:"tags"`
		Description string   `json:"description"`
	}
	if err := json.Unmarshal([]byte(content), &out); err != nil {
		return nil, "", err
	}

	return mergeTags(nil, out.Tags, maxAutoTags), strings.TrimSpace(out.Description), nil
}

func decisionsEndpoint(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base, ok := strings.CutSuffix(trimmed, "/api/v1"); ok {
		return base + "/api/alpha/decisions"
	}
	return trimmed + "/api/alpha/decisions"
}

func pickChoiceAndConfidence(choice string, value any, conf float64, probs map[string]float64) (string, float64) {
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

func buildCandidateTaxonomy(existingTags, excludeTags []string) []string {
	excluded := make(map[string]bool, len(excludeTags))
	for _, t := range excludeTags {
		if norm := normalizeDotTag(t); norm != "" {
			excluded[norm] = true
		}
	}
	seen := make(map[string]bool, len(CuratedDotTags)+len(existingTags))
	var out []string
	add := func(raw string) {
		norm := normalizeDotTag(raw)
		if norm == "" || excluded[norm] || seen[norm] {
			return
		}
		seen[norm] = true
		out = append(out, norm)
	}
	for _, t := range existingTags {
		add(t)
	}
	for _, t := range CuratedDotTags {
		add(t)
	}
	sort.Strings(out)
	if len(out) > 35 {
		out = out[:35]
	}
	return out
}

func normalizeDotTag(raw string) string {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	cleaned = strings.TrimPrefix(cleaned, "#")
	cleaned = strings.ReplaceAll(cleaned, " ", "-")
	cleaned = strings.Trim(cleaned, ".,")
	return cleaned
}

func mergeTags(base, additions []string, limit int) []string {
	seen := make(map[string]bool, len(base)+len(additions))
	out := make([]string, 0, len(base)+len(additions))
	appendUnique := func(raw string) {
		norm := normalizeDotTag(raw)
		if norm == "" || seen[norm] {
			return
		}
		seen[norm] = true
		out = append(out, norm)
	}
	for _, t := range base {
		appendUnique(t)
	}
	for _, t := range additions {
		if limit > 0 && len(out) >= limit {
			break
		}
		appendUnique(t)
	}
	return out
}

func truncateRunes(s string, maxRunes int) string {
	trimmed := strings.TrimSpace(s)
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	return strings.TrimSpace(string(runes[:maxRunes]))
}
