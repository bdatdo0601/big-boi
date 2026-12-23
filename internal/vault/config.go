package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/fleet-plugin/schemas"
	"github.com/bdatdo0601/big-boi/internal/fleethttp"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	defaultDraftsSubpath      = "Drafts"
	defaultArchiveSubpath     = "Archive"
	defaultMediaSubpath       = "Media"
	defaultDocsSubpath        = "Docs"
	defaultInboxSubpath       = "Inbox"
	defaultInboxDebounceSec   = 20
	defaultAudioGraceSec      = 45
	defaultEmptyUntitledMin      = 10
	defaultConfidenceThresh      = 0.75
	defaultBudgetTarget          = "Budgeting/items"
	defaultTodoTarget            = "Lists/Todos.md"
	defaultGroceryTarget         = "Lists/Groceries.md"
	defaultPersonalNoteTarget    = "Personal/Notes"
	defaultAutoSubpath           = "Auto"
	defaultAutoDailySubpath      = "Auto/Daily"
	defaultAutoPeopleSubpath     = "Auto/People"
	defaultSignalBatchMinutes    = 30
	defaultSignalCoalesceSeconds = 300
	defaultSignalPromoThreshold  = 2
	defaultEmbedBaseURL          = "http://127.0.0.1:11434"
	defaultEmbedModel            = "nomic-embed-text"
)

// ObsidianSyncConfig configures supervised `ob sync --continuous` execution.
type ObsidianSyncConfig struct {
	Enabled bool   `json:"enabled"`
	OBBin   string `json:"obBin,omitempty"`
}

// InboxRouteConfig configures behavior, destination, and LLM enrichment hints for one inbox route.
type InboxRouteConfig struct {
	Enabled    *bool  `json:"enabled,omitempty"`
	Mode       string `json:"mode,omitempty"`
	Target     string `json:"target,omitempty"`
	PromptHint string `json:"promptHint,omitempty"`
}

// IsEnabled reports whether this route is enabled (nil defaults to true).
func (r InboxRouteConfig) IsEnabled() bool {
	return r.Enabled == nil || *r.Enabled
}

// InboxCustomRouteConfig configures a user-defined destination folder or markdown file for inbox triage.
type InboxCustomRouteConfig struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Enabled     *bool  `json:"enabled,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Target      string `json:"target"`
	Description string `json:"description,omitempty"`
	PromptHint  string `json:"promptHint,omitempty"`
}

// IsEnabled reports whether this custom route is enabled (nil defaults to true).
func (r InboxCustomRouteConfig) IsEnabled() bool {
	return r.Enabled == nil || *r.Enabled
}

// InboxRoutesConfig groups per-category route configurations for inbox triage.
type InboxRoutesConfig struct {
	Media     InboxRouteConfig `json:"media"`
	Budget    InboxRouteConfig `json:"budget"`
	Todo      InboxRouteConfig `json:"todo"`
	Grocery   InboxRouteConfig `json:"grocery"`
	BlogDraft InboxRouteConfig `json:"blogDraft"`
	Reference InboxRouteConfig `json:"reference"`
	Note      InboxRouteConfig `json:"note"`
}

// InboxTriageConfig configures the debounced Jev + LLM inbox triage pipeline.
type InboxTriageConfig struct {
	Enabled                    bool                     `json:"enabled"`
	InboxSubpath               string                   `json:"inboxSubpath,omitempty"`
	DebounceSeconds            int                      `json:"debounceSeconds,omitempty"`
	AudioGraceSeconds          int                      `json:"audioGraceSeconds,omitempty"`
	EmptyUntitledDeleteMinutes *int                     `json:"emptyUntitledDeleteMinutes,omitempty"`
	DefaultMode                string                   `json:"defaultMode,omitempty"`
	JevModel                   string                   `json:"jevModel,omitempty"`
	ExtractModel               string                   `json:"extractModel,omitempty"`
	ConfidenceThreshold        float64                  `json:"confidenceThreshold,omitempty"`
	CustomInstructions         string                   `json:"customInstructions,omitempty"`
	Routes                     InboxRoutesConfig        `json:"routes"`
	CustomRoutes               []InboxCustomRouteConfig `json:"customRoutes,omitempty"`
}

// VaultSignalsConfig configures automatic signal buffering, identity resolution, Jev gating, and Auto/ note writing.
type VaultSignalsConfig struct {
	Enabled               bool     `json:"enabled"`
	AutoSubpath           string   `json:"autoSubpath,omitempty"`
	DailySubpath          string   `json:"dailySubpath,omitempty"`
	PeopleSubpath         string   `json:"peopleSubpath,omitempty"`
	BatchIntervalMinutes  int      `json:"batchIntervalMinutes,omitempty"`
	CoalesceWindowSeconds int      `json:"coalesceWindowSeconds,omitempty"`
	PromotionThreshold    int      `json:"promotionThreshold,omitempty"`
	AllowedPrefixes       []string `json:"allowedPrefixes,omitempty"`
	MutedSenders          []string `json:"mutedSenders,omitempty"`
	JevModel              string   `json:"jevModel,omitempty"`
	ExtractModel          string   `json:"extractModel,omitempty"`
	LocalLLMURL           string   `json:"localLlmUrl,omitempty"`
	LocalLLMModel         string   `json:"localLlmModel,omitempty"`
}

// VaultEmbeddingsConfig configures optional Ollama vector embeddings for hybrid vault search.
type VaultEmbeddingsConfig struct {
	Enabled bool   `json:"enabled"`
	BaseURL string `json:"baseUrl,omitempty"`
	Model   string `json:"model,omitempty"`
}

// VaultConfig configures the personal Obsidian vault owned by Big Boi.
type VaultConfig struct {
	Enabled        bool                  `json:"enabled"`
	Path           string                `json:"path"`
	DraftsSubpath  string                `json:"draftsSubpath"`
	ArchiveSubpath string                `json:"archiveSubpath"`
	MediaSubpath   string                `json:"mediaSubpath"`
	DocsSubpath    string                `json:"docsSubpath"`
	ReadOnly       bool                  `json:"readOnly"`
	AutoWriteDirs  []string              `json:"autoWriteDirs"`
	ObsidianSync   ObsidianSyncConfig    `json:"obsidianSync"`
	Inbox          InboxTriageConfig     `json:"inbox"`
	Signals        VaultSignalsConfig    `json:"signals"`
	Embeddings     VaultEmbeddingsConfig `json:"embeddings"`
}

// SiteSettings configures public site branding, public origin, and Studio/Fleet URL overrides.
type SiteSettings struct {
	OwnerName              string   `json:"ownerName,omitempty"`
	SiteTitle              string   `json:"siteTitle,omitempty"`
	SiteDescription        string   `json:"siteDescription,omitempty"`
	PublicOrigin           string   `json:"publicOrigin,omitempty"`
	EnableSubdomainRouting bool     `json:"enableSubdomainRouting,omitempty"`
	ChangelogRepo          string   `json:"changelogRepo,omitempty"`
	StudioURL              string   `json:"studioUrl,omitempty"`
	FleetURL               string   `json:"fleetUrl,omitempty"`
	AllowedOrigins         []string `json:"allowedOrigins,omitempty"`
}

// PluginConfig is the root configuration document stored by Fleet / LocalConfigStore.
type PluginConfig struct {
	Site  SiteSettings `json:"site,omitempty"`
	Vault VaultConfig  `json:"vault"`
}

// EffectiveVaultConfig holds resolved absolute paths and effective policies at runtime.
type EffectiveVaultConfig struct {
	Enabled       bool                  `json:"enabled"`
	Source        string                `json:"source"` // "config", "env", or "disabled"
	VaultDir      string                `json:"vaultDir"`
	DraftsDir     string                `json:"draftsDir"`
	ArchiveDir    string                `json:"archiveDir"`
	MediaDir      string                `json:"mediaDir"`
	DocsDir       string                `json:"docsDir"`
	InboxDir      string                `json:"inboxDir"`
	AutoDir       string                `json:"autoDir"`
	AutoDailyDir  string                `json:"autoDailyDir"`
	AutoPeopleDir string                `json:"autoPeopleDir"`
	ReadOnly      bool                  `json:"readOnly"`
	AutoWriteDirs []string              `json:"autoWriteDirs"`
	ObsidianSync  ObsidianSyncConfig    `json:"obsidianSync"`
	Inbox         InboxTriageConfig     `json:"inbox"`
	Signals       VaultSignalsConfig    `json:"signals"`
	Embeddings    VaultEmbeddingsConfig `json:"embeddings"`
}

func boolPtr(v bool) *bool {
	b := v
	return &b
}

func intPtr(v int) *int {
	n := v
	return &n
}

// EffectiveEmptyUntitledDeleteMinutes returns the normalized TTL in minutes (0 disables auto-delete).
func (c InboxTriageConfig) EffectiveEmptyUntitledDeleteMinutes() int {
	if c.EmptyUntitledDeleteMinutes == nil {
		return defaultEmptyUntitledMin
	}
	v := *c.EmptyUntitledDeleteMinutes
	if v < 0 {
		return 0
	}
	if v > 1440 {
		return 1440
	}
	return v
}

func defaultMediaTarget(mediaSubpath string) string {
	clean := strings.Trim(strings.ReplaceAll(strings.TrimSpace(mediaSubpath), `\`, "/"), "/")
	if clean == "" {
		return "Hall of Media/items"
	}
	if strings.HasSuffix(strings.ToLower(clean), "/items") || strings.EqualFold(clean, "items") {
		return clean
	}
	return clean + "/items"
}

// DefaultInboxTriageConfig returns default InboxTriageConfig values.
func DefaultInboxTriageConfig() InboxTriageConfig {
	return InboxTriageConfig{
		Enabled:                    false,
		InboxSubpath:               defaultInboxSubpath,
		DebounceSeconds:            defaultInboxDebounceSec,
		AudioGraceSeconds:          defaultAudioGraceSec,
		EmptyUntitledDeleteMinutes: intPtr(defaultEmptyUntitledMin),
		DefaultMode:                "suggest",
		ConfidenceThreshold:        defaultConfidenceThresh,
		Routes: InboxRoutesConfig{
			Media:     InboxRouteConfig{Enabled: boolPtr(true), Target: "Hall of Media/items"},
			Budget:    InboxRouteConfig{Enabled: boolPtr(true), Target: defaultBudgetTarget},
			Todo:      InboxRouteConfig{Enabled: boolPtr(true), Target: defaultTodoTarget},
			Grocery:   InboxRouteConfig{Enabled: boolPtr(true), Target: defaultGroceryTarget},
			BlogDraft: InboxRouteConfig{Enabled: boolPtr(true), Target: defaultDraftsSubpath},
			Reference: InboxRouteConfig{Enabled: boolPtr(true), Target: ""},
			Note:      InboxRouteConfig{Enabled: boolPtr(true), Target: defaultPersonalNoteTarget},
		},
	}
}

func normalizeInboxRoute(r InboxRouteConfig, defTarget string, allowEmptyTarget bool) InboxRouteConfig {
	out := InboxRouteConfig{
		Enabled:    boolPtr(r.IsEnabled()),
		Mode:       strings.ToLower(strings.TrimSpace(r.Mode)),
		Target:     strings.Trim(strings.ReplaceAll(strings.TrimSpace(r.Target), `\`, "/"), "/"),
		PromptHint: strings.TrimSpace(r.PromptHint),
	}
	switch out.Mode {
	case "", "suggest", "auto":
	default:
		out.Mode = ""
	}
	if out.Target == "" && !allowEmptyTarget {
		out.Target = defTarget
	}
	return out
}

func slugifyCustomRouteID(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for _, r := range lower {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_':
			b.WriteRune(r)
			lastDash = false
		case r == '-':
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		default:
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return "folder"
	}
	return slug
}

func normalizeCustomInboxRoutes(routes []InboxCustomRouteConfig) []InboxCustomRouteConfig {
	if len(routes) == 0 {
		return nil
	}
	out := make([]InboxCustomRouteConfig, 0, len(routes))
	seen := make(map[string]int, len(routes))
	for _, r := range routes {
		target := strings.Trim(strings.ReplaceAll(strings.TrimSpace(r.Target), `\`, "/"), "/")
		if target == "" {
			continue
		}
		name := strings.TrimSpace(r.Name)
		if name == "" {
			name = path.Base(target)
			if name == "" || name == "." || name == "/" {
				name = target
			}
		}
		mode := strings.ToLower(strings.TrimSpace(r.Mode))
		switch mode {
		case "", "suggest", "auto":
		default:
			mode = ""
		}
		rawID := strings.TrimSpace(r.ID)
		if rawID == "" {
			rawID = name
		}
		if rawID == "" {
			rawID = target
		}
		baseID := slugifyCustomRouteID(rawID)
		id := baseID
		if count, exists := seen[baseID]; exists {
			count++
			seen[baseID] = count
			id = fmt.Sprintf("%s-%d", baseID, count)
			for {
				if _, dup := seen[id]; !dup {
					break
				}
				count++
				seen[baseID] = count
				id = fmt.Sprintf("%s-%d", baseID, count)
			}
		} else {
			seen[baseID] = 1
		}
		seen[id] = 1

		out = append(out, InboxCustomRouteConfig{
			ID:          id,
			Name:        name,
			Enabled:     boolPtr(r.IsEnabled()),
			Mode:        mode,
			Target:      target,
			Description: strings.TrimSpace(r.Description),
			PromptHint:  strings.TrimSpace(r.PromptHint),
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// NormalizeInboxTriageConfig fills defaults and clamps bounds for InboxTriageConfig.
func NormalizeInboxTriageConfig(cfg InboxTriageConfig, draftsSubpath, mediaSubpath string) InboxTriageConfig {
	out := cfg
	out.InboxSubpath = strings.Trim(strings.ReplaceAll(strings.TrimSpace(out.InboxSubpath), `\`, "/"), "/")
	if out.InboxSubpath == "" {
		out.InboxSubpath = defaultInboxSubpath
	}
	if out.DebounceSeconds <= 0 {
		out.DebounceSeconds = defaultInboxDebounceSec
	} else if out.DebounceSeconds < 2 {
		out.DebounceSeconds = 2
	} else if out.DebounceSeconds > 600 {
		out.DebounceSeconds = 600
	}
	if out.AudioGraceSeconds <= 0 {
		out.AudioGraceSeconds = defaultAudioGraceSec
	} else if out.AudioGraceSeconds < 5 {
		out.AudioGraceSeconds = 5
	} else if out.AudioGraceSeconds > 600 {
		out.AudioGraceSeconds = 600
	}
	out.EmptyUntitledDeleteMinutes = intPtr(out.EffectiveEmptyUntitledDeleteMinutes())
	out.DefaultMode = strings.ToLower(strings.TrimSpace(out.DefaultMode))
	if out.DefaultMode != "auto" {
		out.DefaultMode = "suggest"
	}
	out.JevModel = strings.TrimSpace(out.JevModel)
	out.ExtractModel = strings.TrimSpace(out.ExtractModel)
	out.CustomInstructions = strings.TrimSpace(out.CustomInstructions)

	if out.ConfidenceThreshold <= 0 {
		out.ConfidenceThreshold = defaultConfidenceThresh
	} else if out.ConfidenceThreshold < 0.1 {
		out.ConfidenceThreshold = 0.1
	} else if out.ConfidenceThreshold > 0.99 {
		out.ConfidenceThreshold = 0.99
	}

	draftsTarget := strings.Trim(strings.ReplaceAll(strings.TrimSpace(draftsSubpath), `\`, "/"), "/")
	if draftsTarget == "" {
		draftsTarget = defaultDraftsSubpath
	}
	mediaTarget := defaultMediaTarget(mediaSubpath)

	out.Routes = InboxRoutesConfig{
		Media:     normalizeInboxRoute(cfg.Routes.Media, mediaTarget, false),
		Budget:    normalizeInboxRoute(cfg.Routes.Budget, defaultBudgetTarget, false),
		Todo:      normalizeInboxRoute(cfg.Routes.Todo, defaultTodoTarget, false),
		Grocery:   normalizeInboxRoute(cfg.Routes.Grocery, defaultGroceryTarget, false),
		BlogDraft: normalizeInboxRoute(cfg.Routes.BlogDraft, draftsTarget, false),
		Reference: normalizeInboxRoute(cfg.Routes.Reference, "", true),
		Note:      normalizeInboxRoute(cfg.Routes.Note, defaultPersonalNoteTarget, false),
	}
	out.CustomRoutes = normalizeCustomInboxRoutes(cfg.CustomRoutes)
	return out
}

// DefaultSignalAllowedPrefixes returns the default Fleet bus event prefixes routed into the second-brain signal buffer.
func DefaultSignalAllowedPrefixes() []string {
	return []string{
		"bigboi.imessage.",
		"bigboi.signal.",
		"bigboi.gmessages.",
		"bigboi.gsuite.",
		"bigboi.github.",
		"slack.",
	}
}

// DefaultVaultSignalsConfig returns default VaultSignalsConfig values.
func DefaultVaultSignalsConfig() VaultSignalsConfig {
	return VaultSignalsConfig{
		Enabled:               false,
		AutoSubpath:           defaultAutoSubpath,
		DailySubpath:          defaultAutoDailySubpath,
		PeopleSubpath:         defaultAutoPeopleSubpath,
		BatchIntervalMinutes:  defaultSignalBatchMinutes,
		CoalesceWindowSeconds: defaultSignalCoalesceSeconds,
		PromotionThreshold:    defaultSignalPromoThreshold,
		AllowedPrefixes:       DefaultSignalAllowedPrefixes(),
		JevModel:              "typesafe/jev-1.14",
		ExtractModel:          "google/gemini-2.5-flash-lite",
	}
}

// DefaultVaultEmbeddingsConfig returns default VaultEmbeddingsConfig values.
func DefaultVaultEmbeddingsConfig() VaultEmbeddingsConfig {
	return VaultEmbeddingsConfig{
		Enabled: false,
		BaseURL: defaultEmbedBaseURL,
		Model:   defaultEmbedModel,
	}
}

func cleanSignalStringList(items []string, lower bool) []string {
	if items == nil {
		return nil
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, raw := range items {
		v := strings.TrimSpace(raw)
		if lower {
			v = strings.ToLower(v)
		}
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

// NormalizeVaultSignalsConfig fills defaults and clamps bounds for VaultSignalsConfig.
func NormalizeVaultSignalsConfig(cfg VaultSignalsConfig) VaultSignalsConfig {
	out := cfg
	out.AutoSubpath = strings.Trim(strings.ReplaceAll(strings.TrimSpace(out.AutoSubpath), `\`, "/"), "/")
	if out.AutoSubpath == "" {
		out.AutoSubpath = defaultAutoSubpath
	}
	out.DailySubpath = strings.Trim(strings.ReplaceAll(strings.TrimSpace(out.DailySubpath), `\`, "/"), "/")
	if out.DailySubpath == "" {
		out.DailySubpath = out.AutoSubpath + "/Daily"
	}
	out.PeopleSubpath = strings.Trim(strings.ReplaceAll(strings.TrimSpace(out.PeopleSubpath), `\`, "/"), "/")
	if out.PeopleSubpath == "" {
		out.PeopleSubpath = out.AutoSubpath + "/People"
	}
	if out.BatchIntervalMinutes <= 0 {
		out.BatchIntervalMinutes = defaultSignalBatchMinutes
	} else if out.BatchIntervalMinutes < 1 {
		out.BatchIntervalMinutes = 1
	} else if out.BatchIntervalMinutes > 1440 {
		out.BatchIntervalMinutes = 1440
	}
	if out.CoalesceWindowSeconds <= 0 {
		out.CoalesceWindowSeconds = defaultSignalCoalesceSeconds
	} else if out.CoalesceWindowSeconds < 15 {
		out.CoalesceWindowSeconds = 15
	} else if out.CoalesceWindowSeconds > 3600 {
		out.CoalesceWindowSeconds = 3600
	}
	if out.PromotionThreshold <= 0 {
		out.PromotionThreshold = defaultSignalPromoThreshold
	} else if out.PromotionThreshold < 1 {
		out.PromotionThreshold = 1
	} else if out.PromotionThreshold > 20 {
		out.PromotionThreshold = 20
	}
	if out.AllowedPrefixes == nil {
		out.AllowedPrefixes = DefaultSignalAllowedPrefixes()
	} else {
		out.AllowedPrefixes = cleanSignalStringList(out.AllowedPrefixes, true)
	}
	out.MutedSenders = cleanSignalStringList(out.MutedSenders, true)
	out.JevModel = strings.TrimSpace(out.JevModel)
	if out.JevModel == "" {
		out.JevModel = "typesafe/jev-1.14"
	}
	out.ExtractModel = strings.TrimSpace(out.ExtractModel)
	if out.ExtractModel == "" {
		out.ExtractModel = "google/gemini-2.5-flash-lite"
	}
	out.LocalLLMURL = strings.TrimRight(strings.TrimSpace(out.LocalLLMURL), "/")
	out.LocalLLMModel = strings.TrimSpace(out.LocalLLMModel)
	return out
}

// NormalizeVaultEmbeddingsConfig fills defaults for VaultEmbeddingsConfig.
func NormalizeVaultEmbeddingsConfig(cfg VaultEmbeddingsConfig) VaultEmbeddingsConfig {
	out := cfg
	out.BaseURL = strings.TrimRight(strings.TrimSpace(out.BaseURL), "/")
	if out.BaseURL == "" {
		out.BaseURL = defaultEmbedBaseURL
	}
	out.Model = strings.TrimSpace(out.Model)
	if out.Model == "" {
		out.Model = defaultEmbedModel
	}
	return out
}

// DefaultPluginConfig returns default Big Boi plugin settings.
func DefaultPluginConfig() PluginConfig {
	return PluginConfig{
		Vault: VaultConfig{
			Enabled:        false,
			DraftsSubpath:  defaultDraftsSubpath,
			ArchiveSubpath: defaultArchiveSubpath,
			MediaSubpath:   defaultMediaSubpath,
			DocsSubpath:    defaultDocsSubpath,
			AutoWriteDirs:  []string{"Inbox"},
			Inbox:          DefaultInboxTriageConfig(),
			Signals:        DefaultVaultSignalsConfig(),
			Embeddings:     DefaultVaultEmbeddingsConfig(),
		},
	}
}

// NormalizeAutoWriteDirs cleans auto-write directory prefixes.
// A nil slice defaults to ["Inbox"]; a non-nil empty slice stays empty (approval everywhere).
func NormalizeAutoWriteDirs(dirs []string) []string {
	if dirs == nil {
		return []string{"Inbox"}
	}
	out := make([]string, 0, len(dirs))
	seen := make(map[string]struct{}, len(dirs))
	for _, raw := range dirs {
		clean := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
		clean = strings.Trim(clean, "/")
		if clean == "" || clean == "." {
			continue
		}
		if clean == "*" {
			if _, ok := seen["*"]; !ok {
				seen["*"] = struct{}{}
				out = append(out, "*")
			}
			continue
		}
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

// ExpandHome resolves a leading "~" or "~/" using os.UserHomeDir.
func ExpandHome(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return trimmed
		}
		if trimmed == "~" {
			return home
		}
		return filepath.Join(home, trimmed[2:])
	}
	return trimmed
}

func resolveSubpath(vaultDir, raw string) string {
	expanded := ExpandHome(raw)
	if expanded == "" {
		return ""
	}
	if filepath.IsAbs(expanded) {
		return filepath.Clean(expanded)
	}
	if vaultDir == "" {
		return ""
	}
	return filepath.Clean(filepath.Join(vaultDir, expanded))
}

func resolveAbsDir(raw string) string {
	expanded := ExpandHome(raw)
	if expanded == "" {
		return ""
	}
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return filepath.Clean(expanded)
	}
	return abs
}

// ResolveEffective computes effective vault paths and policies from plugin config with env fallback.
func ResolveEffective(cfg PluginConfig, envLookup func(string) string) EffectiveVaultConfig {
	if envLookup == nil {
		envLookup = os.Getenv
	}
	autoDirs := NormalizeAutoWriteDirs(cfg.Vault.AutoWriteDirs)
	syncCfg := ObsidianSyncConfig{
		Enabled: cfg.Vault.ObsidianSync.Enabled,
		OBBin:   ExpandHome(cfg.Vault.ObsidianSync.OBBin),
	}
	inboxCfg := NormalizeInboxTriageConfig(cfg.Vault.Inbox, cfg.Vault.DraftsSubpath, cfg.Vault.MediaSubpath)
	signalsCfg := NormalizeVaultSignalsConfig(cfg.Vault.Signals)
	embedCfg := NormalizeVaultEmbeddingsConfig(cfg.Vault.Embeddings)

	rawPath := strings.TrimSpace(cfg.Vault.Path)
	if cfg.Vault.Enabled && rawPath != "" {
		vaultDir := resolveAbsDir(rawPath)
		draftsSub := strings.TrimSpace(cfg.Vault.DraftsSubpath)
		if draftsSub == "" {
			draftsSub = defaultDraftsSubpath
		}
		mediaSub := strings.TrimSpace(cfg.Vault.MediaSubpath)
		if mediaSub == "" {
			mediaSub = defaultMediaSubpath
		}
		docsSub := strings.TrimSpace(cfg.Vault.DocsSubpath)
		if docsSub == "" {
			docsSub = defaultDocsSubpath
		}
		archiveSub := strings.TrimSpace(cfg.Vault.ArchiveSubpath)
		inboxCfg = NormalizeInboxTriageConfig(cfg.Vault.Inbox, draftsSub, mediaSub)
		return EffectiveVaultConfig{
			Enabled:       true,
			Source:        "config",
			VaultDir:      vaultDir,
			DraftsDir:     resolveSubpath(vaultDir, draftsSub),
			ArchiveDir:    resolveSubpath(vaultDir, archiveSub),
			MediaDir:      resolveSubpath(vaultDir, mediaSub),
			DocsDir:       resolveSubpath(vaultDir, docsSub),
			InboxDir:      resolveSubpath(vaultDir, inboxCfg.InboxSubpath),
			AutoDir:       resolveSubpath(vaultDir, signalsCfg.AutoSubpath),
			AutoDailyDir:  resolveSubpath(vaultDir, signalsCfg.DailySubpath),
			AutoPeopleDir: resolveSubpath(vaultDir, signalsCfg.PeopleSubpath),
			ReadOnly:      cfg.Vault.ReadOnly,
			AutoWriteDirs: autoDirs,
			ObsidianSync:  syncCfg,
			Inbox:         inboxCfg,
			Signals:       signalsCfg,
			Embeddings:    embedCfg,
		}
	}

	// Legacy environment fallback when plugin config is disabled/unset.
	if !cfg.Vault.Enabled && rawPath == "" {
		envVault := resolveAbsDir(envLookup("BIGBOI_OBSIDIAN_VAULT_DIR"))
		envDrafts := envLookup("BIGBOI_OBSIDIAN_DRAFTS_DIR")
		envArchive := envLookup("BIGBOI_OBSIDIAN_ARCHIVE_DIR")
		envMedia := envLookup("BIGBOI_OBSIDIAN_MEDIA_DIR")
		envDocs := envLookup("BIGBOI_OBSIDIAN_DOCS_DIR")
		if envVault != "" || strings.TrimSpace(envDrafts) != "" || strings.TrimSpace(envMedia) != "" || strings.TrimSpace(envDocs) != "" {
			resolveEnvSub := func(raw, defSub string) string {
				if strings.TrimSpace(raw) != "" {
					if envVault != "" {
						return resolveSubpath(envVault, raw)
					}
					return resolveAbsDir(raw)
				}
				if envVault != "" && defSub != "" {
					return filepath.Join(envVault, defSub)
				}
				return ""
			}
			return EffectiveVaultConfig{
				Enabled:       true,
				Source:        "env",
				VaultDir:      envVault,
				DraftsDir:     resolveEnvSub(envDrafts, defaultDraftsSubpath),
				ArchiveDir:    resolveEnvSub(envArchive, ""),
				MediaDir:      resolveEnvSub(envMedia, defaultMediaSubpath),
				DocsDir:       resolveEnvSub(envDocs, defaultDocsSubpath),
				InboxDir:      resolveSubpath(envVault, inboxCfg.InboxSubpath),
				AutoDir:       resolveSubpath(envVault, signalsCfg.AutoSubpath),
				AutoDailyDir:  resolveSubpath(envVault, signalsCfg.DailySubpath),
				AutoPeopleDir: resolveSubpath(envVault, signalsCfg.PeopleSubpath),
				ReadOnly:      cfg.Vault.ReadOnly,
				AutoWriteDirs: autoDirs,
				ObsidianSync:  syncCfg,
				Inbox:         inboxCfg,
				Signals:       signalsCfg,
				Embeddings:    embedCfg,
			}
		}
	}

	return EffectiveVaultConfig{
		Enabled:       false,
		Source:        "disabled",
		ReadOnly:      cfg.Vault.ReadOnly,
		AutoWriteDirs: autoDirs,
		ObsidianSync:  syncCfg,
		Inbox:         inboxCfg,
		Signals:       signalsCfg,
		Embeddings:    embedCfg,
	}
}

var (
	configSchemaOnce sync.Once
	configSchema     *jsonschema.Schema
	configSchemaErr  error
)

func compiledConfigSchema() (*jsonschema.Schema, error) {
	configSchemaOnce.Do(func() {
		raw, err := fs.ReadFile(schemas.FS, "config.schema.json")
		if err != nil {
			configSchemaErr = fmt.Errorf("read embedded config.schema.json: %w", err)
			return
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		if err != nil {
			configSchemaErr = fmt.Errorf("parse config.schema.json: %w", err)
			return
		}
		compiler := jsonschema.NewCompiler()
		const schemaURL = "embed://schemas/config.schema.json"
		if err := compiler.AddResource(schemaURL, doc); err != nil {
			configSchemaErr = fmt.Errorf("register config schema: %w", err)
			return
		}
		sch, err := compiler.Compile(schemaURL)
		if err != nil {
			configSchemaErr = fmt.Errorf("compile config schema: %w", err)
			return
		}
		configSchema = sch
	})
	return configSchema, configSchemaErr
}

// ValidatePluginConfig validates cfg against embedded fleet-plugin/schemas/config.schema.json.
func ValidatePluginConfig(cfg PluginConfig) error {
	normalized, err := validateAndNormalizeSiteSettings(normalizePluginConfigForWire(cfg))
	if err != nil {
		return err
	}
	for _, cr := range normalized.Vault.Inbox.CustomRoutes {
		if _, rErr := NormalizeRelPath(cr.Target); rErr != nil {
			return fmt.Errorf("invalid custom inbox route %q target %q: %w", cr.Name, cr.Target, rErr)
		}
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return err
	}
	return validateRawConfigJSON(raw)
}

func normalizeOriginURL(raw, field string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return "", fmt.Errorf("invalid %s %q: contains whitespace", field, raw)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid %s %q: %w", field, raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("invalid %s %q: expected clean http(s)://host origin", field, raw)
	}
	cleanPath := strings.TrimRight(u.Path, "/")
	if cleanPath != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid %s %q: origin must not include path, query, or fragment", field, raw)
	}
	return scheme + "://" + strings.ToLower(u.Host), nil
}

func validateAndNormalizeSiteSettings(cfg PluginConfig) (PluginConfig, error) {
	var err error
	if cfg.Site.PublicOrigin, err = normalizeOriginURL(cfg.Site.PublicOrigin, "site.publicOrigin"); err != nil {
		return cfg, err
	}
	if cfg.Site.StudioURL, err = normalizeOriginURL(cfg.Site.StudioURL, "site.studioUrl"); err != nil {
		return cfg, err
	}
	if cfg.Site.FleetURL, err = normalizeOriginURL(cfg.Site.FleetURL, "site.fleetUrl"); err != nil {
		return cfg, err
	}
	if cfg.Site.ChangelogRepo != "" {
		parts := strings.Split(cfg.Site.ChangelogRepo, "/")
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" || strings.ContainsAny(cfg.Site.ChangelogRepo, " \t\r\n") {
			return cfg, fmt.Errorf("invalid site.changelogRepo %q: expected owner/repo", cfg.Site.ChangelogRepo)
		}
	}
	if len(cfg.Site.AllowedOrigins) > 0 {
		seen := make(map[string]struct{}, len(cfg.Site.AllowedOrigins))
		cleaned := make([]string, 0, len(cfg.Site.AllowedOrigins))
		for _, rawOrigin := range cfg.Site.AllowedOrigins {
			norm, oErr := normalizeOriginURL(rawOrigin, "site.allowedOrigins")
			if oErr != nil {
				return cfg, oErr
			}
			if norm == "" {
				continue
			}
			if _, ok := seen[norm]; ok {
				continue
			}
			seen[norm] = struct{}{}
			cleaned = append(cleaned, norm)
		}
		cfg.Site.AllowedOrigins = cleaned
	}
	return cfg, nil
}

func validateRawConfigJSON(raw []byte) error {
	sch, err := compiledConfigSchema()
	if err != nil {
		return err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("invalid config JSON: %w", err)
	}
	if err := sch.Validate(doc); err != nil {
		return fmt.Errorf("config schema validation failed: %w", err)
	}
	return nil
}

func normalizePluginConfigForWire(cfg PluginConfig) PluginConfig {
	out := cfg
	out.Site.OwnerName = strings.TrimSpace(cfg.Site.OwnerName)
	out.Site.SiteTitle = strings.TrimSpace(cfg.Site.SiteTitle)
	out.Site.SiteDescription = strings.TrimSpace(cfg.Site.SiteDescription)
	out.Site.PublicOrigin = strings.TrimRight(strings.TrimSpace(cfg.Site.PublicOrigin), "/")
	out.Site.ChangelogRepo = strings.TrimSpace(cfg.Site.ChangelogRepo)
	out.Site.StudioURL = strings.TrimRight(strings.TrimSpace(cfg.Site.StudioURL), "/")
	out.Site.FleetURL = strings.TrimRight(strings.TrimSpace(cfg.Site.FleetURL), "/")
	if len(cfg.Site.AllowedOrigins) > 0 {
		cleaned := make([]string, 0, len(cfg.Site.AllowedOrigins))
		for _, raw := range cfg.Site.AllowedOrigins {
			if norm := strings.TrimRight(strings.TrimSpace(raw), "/"); norm != "" {
				cleaned = append(cleaned, norm)
			}
		}
		out.Site.AllowedOrigins = cleaned
	}
	out.Vault.Path = strings.TrimSpace(cfg.Vault.Path)
	out.Vault.DraftsSubpath = strings.TrimSpace(cfg.Vault.DraftsSubpath)
	out.Vault.ArchiveSubpath = strings.TrimSpace(cfg.Vault.ArchiveSubpath)
	out.Vault.MediaSubpath = strings.TrimSpace(cfg.Vault.MediaSubpath)
	out.Vault.DocsSubpath = strings.TrimSpace(cfg.Vault.DocsSubpath)
	out.Vault.ObsidianSync.OBBin = strings.TrimSpace(cfg.Vault.ObsidianSync.OBBin)
	out.Vault.AutoWriteDirs = NormalizeAutoWriteDirs(cfg.Vault.AutoWriteDirs)
	out.Vault.Inbox = NormalizeInboxTriageConfig(cfg.Vault.Inbox, out.Vault.DraftsSubpath, out.Vault.MediaSubpath)
	out.Vault.Signals = NormalizeVaultSignalsConfig(cfg.Vault.Signals)
	out.Vault.Embeddings = NormalizeVaultEmbeddingsConfig(cfg.Vault.Embeddings)
	return out
}

// ConfigStore persists and loads PluginConfig.
type ConfigStore interface {
	Load(ctx context.Context) (PluginConfig, error)
	Save(ctx context.Context, cfg PluginConfig) error
	Source() string
}

// FleetConfigStore persists PluginConfig through Fleet's /v1/plugins/{name}/config API,
// with read fallback to FLEET_PLUGIN_CONFIG_PATH.
type FleetConfigStore struct {
	baseURL    string
	pluginName string
	adminToken string
	tokenFile  string
	configPath string
	httpClient *http.Client
}

// NewFleetConfigStore constructs a FleetConfigStore.
func NewFleetConfigStore(fleetAPIURL, pluginName, adminToken, configPath string) *FleetConfigStore {
	base := strings.TrimRight(strings.TrimSpace(fleetAPIURL), "/")
	if base == "" {
		base = "http://127.0.0.1:7443"
	}
	name := strings.TrimSpace(pluginName)
	if name == "" {
		name = "big-boi"
	}
	tokenFile := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN_FILE"))
	if tokenFile == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			tokenFile = filepath.Join(home, ".fleet", "admin.token")
		}
	}
	return &FleetConfigStore{
		baseURL:    base,
		pluginName: name,
		adminToken: strings.TrimSpace(adminToken),
		tokenFile:  tokenFile,
		configPath: strings.TrimSpace(configPath),
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
}

func (s *FleetConfigStore) Source() string { return "fleet" }

func (s *FleetConfigStore) resolveToken() string {
	if s.adminToken != "" {
		return s.adminToken
	}
	if env := strings.TrimSpace(os.Getenv("FLEET_ADMIN_TOKEN")); env != "" {
		return env
	}
	if s.tokenFile != "" {
		if raw, err := os.ReadFile(s.tokenFile); err == nil {
			if tok := strings.TrimSpace(string(raw)); tok != "" {
				return tok
			}
		}
	}
	return ""
}

func (s *FleetConfigStore) endpoint() string {
	return fmt.Sprintf("%s/v1/plugins/%s/config", s.baseURL, url.PathEscape(s.pluginName))
}

func (s *FleetConfigStore) Load(ctx context.Context) (PluginConfig, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoint(), nil)
	if err != nil {
		return s.loadFallback(err)
	}
	if tok := s.resolveToken(); tok != "" {
		req.Header.Set("X-Fleet-Admin-Token", tok)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	fleethttp.AttachLoopbackEdgeHeaders(req, s.tokenFile)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return s.loadFallback(fmt.Errorf("fleet config GET failed: %w", err))
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return s.loadFallback(fmt.Errorf("read fleet config response: %w", err))
	}
	if resp.StatusCode >= 400 {
		return s.loadFallback(fmt.Errorf("fleet config GET returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body))))
	}
	return decodeConfigEnvelope(body)
}

func (s *FleetConfigStore) loadFallback(primaryErr error) (PluginConfig, error) {
	if s.configPath != "" {
		raw, err := os.ReadFile(s.configPath)
		if err == nil {
			var cfg PluginConfig
			if uErr := json.Unmarshal(raw, &cfg); uErr != nil {
				return PluginConfig{}, fmt.Errorf("parse %s: %w", s.configPath, uErr)
			}
			return cfg, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return PluginConfig{}, fmt.Errorf("%v (fallback %s failed: %w)", primaryErr, s.configPath, err)
		}
		return PluginConfig{}, nil
	}
	return PluginConfig{}, primaryErr
}

func decodeConfigEnvelope(body []byte) (PluginConfig, error) {
	var env struct {
		Config json.RawMessage `json:"config"`
	}
	if err := json.Unmarshal(body, &env); err == nil && len(bytes.TrimSpace(env.Config)) > 0 {
		var cfg PluginConfig
		if err := json.Unmarshal(env.Config, &cfg); err != nil {
			return PluginConfig{}, fmt.Errorf("decode fleet config payload: %w", err)
		}
		return cfg, nil
	}
	var direct PluginConfig
	if err := json.Unmarshal(body, &direct); err != nil {
		return PluginConfig{}, fmt.Errorf("decode config payload: %w", err)
	}
	return direct, nil
}

func (s *FleetConfigStore) Save(ctx context.Context, cfg PluginConfig) error {
	normalized, err := validateAndNormalizeSiteSettings(normalizePluginConfigForWire(cfg))
	if err != nil {
		return err
	}
	if err := ValidatePluginConfig(normalized); err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{"config": normalized})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, s.endpoint(), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := s.resolveToken(); tok != "" {
		req.Header.Set("X-Fleet-Admin-Token", tok)
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	fleethttp.AttachLoopbackEdgeHeaders(req, s.tokenFile)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("fleet config PUT failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("fleet config PUT returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// LocalConfigStore persists PluginConfig to <dataDir>/plugin-config.json for standalone runs.
type LocalConfigStore struct {
	path string
	mu   sync.Mutex
}

// NewLocalConfigStore constructs a local file-backed ConfigStore.
func NewLocalConfigStore(path string) *LocalConfigStore {
	return &LocalConfigStore{path: path}
}

func (s *LocalConfigStore) Source() string { return "local" }

func (s *LocalConfigStore) Load(_ context.Context) (PluginConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return PluginConfig{}, nil
		}
		return PluginConfig{}, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return PluginConfig{}, nil
	}
	var cfg PluginConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return PluginConfig{}, fmt.Errorf("parse %s: %w", s.path, err)
	}
	return cfg, nil
}

func (s *LocalConfigStore) Save(_ context.Context, cfg PluginConfig) error {
	normalized, err := validateAndNormalizeSiteSettings(normalizePluginConfigForWire(cfg))
	if err != nil {
		return err
	}
	if err := ValidatePluginConfig(normalized); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), "plugin-config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
