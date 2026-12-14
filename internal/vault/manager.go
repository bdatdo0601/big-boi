package vault

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/content"
)

var (
	// ErrVaultNotConfigured is returned when the personal vault is disabled or missing a path.
	ErrVaultNotConfigured = errors.New("personal vault is not configured or disabled")
	// ErrVaultReadOnly is returned when a mutation is attempted while readOnly is enabled.
	ErrVaultReadOnly = errors.New("personal vault is in read-only mode")
)

// Status captures the live operational state of Big Boi's personal vault subsystem.
type Status struct {
	Enabled      bool                 `json:"enabled"`
	Source       string               `json:"source"`
	ConfigSource string               `json:"configSource"`
	Effective    EffectiveVaultConfig `json:"effective"`
	Index        IndexStats           `json:"index"`
	Sync         SyncStatus           `json:"sync"`
	LastError    string               `json:"lastError,omitempty"`
}

// ManagerOptions configures Manager creation.
type ManagerOptions struct {
	Store              ConfigStore
	DataDir            string
	EnvLookup          func(string) string
	Debounce           time.Duration
	FallbackInterval   time.Duration
	OnContentSync      func(ctx context.Context, eff EffectiveVaultConfig, changes content.VaultChangeSet)
	OnInboxFiles       func(ctx context.Context, eff EffectiveVaultConfig, relPaths []string)
	OnVaultSync        func(ctx context.Context, eff EffectiveVaultConfig)
	OnStatusChange     func(Status)
	OnSiteConfigChange func(SiteSettings)
	Logf               func(format string, args ...any)
}

// Manager coordinates plugin config reload, vault watcher, FTS5 search index, and `ob sync`.
type Manager struct {
	opts       ManagerOptions
	index      *Index
	supervisor *SyncSupervisor

	mu         sync.RWMutex
	cfg        PluginConfig
	eff        EffectiveVaultConfig
	lastErr    string
	parentCtx  context.Context
	started    bool
	watchStop  context.CancelFunc
	watchDone  chan struct{}
	applyMu    sync.Mutex
	resyncMu   sync.Mutex
}

// NewManager constructs a vault Manager and opens the local FTS5 SQLite index.
func NewManager(opts ManagerOptions) (*Manager, error) {
	dbPath := ":memory:"
	if strings.TrimSpace(opts.DataDir) != "" {
		dbPath = filepath.Join(opts.DataDir, "vault-index.db")
	}
	idx, err := OpenIndex(dbPath)
	if err != nil {
		return nil, err
	}
	m := &Manager{
		opts:  opts,
		index: idx,
		cfg:   DefaultPluginConfig(),
	}
	m.supervisor = NewSyncSupervisor(func() {
		m.emitStatus()
	})
	return m, nil
}

// Start loads initial config, runs initial index/content sync if enabled, and starts watchers.
func (m *Manager) Start(ctx context.Context) error {
	m.applyMu.Lock()
	m.mu.Lock()
	m.parentCtx = ctx
	m.started = true
	m.mu.Unlock()
	m.applyMu.Unlock()

	return m.Reload(ctx)
}

// Close stops watchers, `ob sync` supervisor, and closes the SQLite index.
func (m *Manager) Close() error {
	m.stopWatcher()
	if m.supervisor != nil {
		m.supervisor.Stop()
	}
	if m.index != nil {
		return m.index.Close()
	}
	return nil
}

// Reload reloads PluginConfig from ConfigStore (or env fallback) and reconciles runtime state.
func (m *Manager) Reload(ctx context.Context) error {
	var loaded PluginConfig
	var loadErr error
	if m.opts.Store != nil {
		loaded, loadErr = m.opts.Store.Load(ctx)
	}
	if loadErr != nil {
		m.logf("vault config load warning (falling back to empty config + env): %v", loadErr)
		loaded = PluginConfig{}
	}
	err := m.applyConfig(ctx, loaded, loadErr)
	m.emitStatus()
	m.emitSiteConfig()
	return err
}

// UpdateVaultConfig validates, persists, and live-applies new VaultConfig settings while preserving Site settings.
func (m *Manager) UpdateVaultConfig(ctx context.Context, vcfg VaultConfig) error {
	current := m.PluginConfig()
	cfg := PluginConfig{
		Site:  current.Site,
		Vault: vcfg,
	}
	if cfg.Vault.AutoWriteDirs == nil {
		cfg.Vault.AutoWriteDirs = []string{"Inbox"}
	}
	if err := ValidatePluginConfig(cfg); err != nil {
		return err
	}
	if m.opts.Store != nil {
		if err := m.opts.Store.Save(ctx, cfg); err != nil {
			return err
		}
	}
	err := m.applyConfig(ctx, cfg, nil)
	m.emitStatus()
	return err
}

// UpdateSiteConfig validates, persists, and live-applies SiteSettings while preserving Vault settings.
func (m *Manager) UpdateSiteConfig(ctx context.Context, scfg SiteSettings) error {
	current := m.PluginConfig()
	cfg := PluginConfig{
		Site:  scfg,
		Vault: current.Vault,
	}
	if cfg.Vault.AutoWriteDirs == nil {
		cfg.Vault.AutoWriteDirs = []string{"Inbox"}
	}
	normalized, err := validateAndNormalizeSiteSettings(normalizePluginConfigForWire(cfg))
	if err != nil {
		return err
	}
	if err := ValidatePluginConfig(normalized); err != nil {
		return err
	}
	if m.opts.Store != nil {
		if err := m.opts.Store.Save(ctx, normalized); err != nil {
			return err
		}
	}
	if err := m.applyConfig(ctx, normalized, nil); err != nil {
		return err
	}
	m.emitSiteConfig()
	return nil
}

// SiteConfig returns a copy of the latest loaded/saved SiteSettings.
func (m *Manager) SiteConfig() SiteSettings {
	return m.PluginConfig().Site
}

func (m *Manager) applyConfig(ctx context.Context, cfg PluginConfig, loadErr error) error {
	m.applyMu.Lock()
	defer m.applyMu.Unlock()

	eff := ResolveEffective(cfg, m.opts.EnvLookup)
	cfg.Vault.Inbox = eff.Inbox

	m.mu.Lock()
	prevEff := m.eff
	m.cfg = cfg
	m.eff = eff
	if loadErr != nil {
		m.lastErr = loadErr.Error()
	} else {
		m.lastErr = ""
	}
	started := m.started
	parentCtx := m.parentCtx
	m.mu.Unlock()

	vaultDirChanged := prevEff.VaultDir != eff.VaultDir || prevEff.Enabled != eff.Enabled
	if vaultDirChanged && (!eff.Enabled || eff.VaultDir == "") {
		_ = m.index.Clear(ctx)
	}

	if !started {
		return nil
	}

	m.stopWatcher()

	m.supervisor.Configure(eff.Enabled && eff.ObsidianSync.Enabled, eff.VaultDir, eff.ObsidianSync.OBBin)
	if eff.Enabled && eff.Embeddings.Enabled {
		m.index.SetEmbedder(NewOllamaEmbedder(eff.Embeddings.BaseURL, eff.Embeddings.Model))
	} else {
		m.index.SetEmbedder(nil)
	}

	if eff.Enabled && eff.VaultDir != "" {
		if vaultDirChanged {
			if _, err := m.index.Sync(ctx, eff.VaultDir); err != nil {
				m.setLastError(fmt.Sprintf("vault index sync error: %v", err))
			} else if eff.Embeddings.Enabled {
				go func() {
					_, _ = m.index.BackfillEmbeddings(parentCtx, 32)
				}()
			}
			if m.opts.OnVaultSync != nil {
				go m.opts.OnVaultSync(parentCtx, eff)
			}
		}
		if err := m.startWatcher(parentCtx, eff); err != nil {
			m.setLastError(fmt.Sprintf("vault watcher error: %v", err))
		}
	}
	if eff.Enabled && m.opts.OnContentSync != nil && vaultDirChanged {
		go m.opts.OnContentSync(parentCtx, eff, content.VaultChangeSet{
			Drafts:      eff.DraftsDir != "",
			Media:       eff.MediaDir != "",
			Docs:        eff.DocsDir != "",
			Attachments: eff.VaultDir != "" || eff.DraftsDir != "" || eff.DocsDir != "",
			Full:        true,
		})
	}
	return nil
}

func (m *Manager) startWatcher(parentCtx context.Context, eff EffectiveVaultConfig) error {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	w, err := content.NewVaultWatcher(content.VaultWatcherConfig{
		DraftsDir:        eff.DraftsDir,
		MediaDir:         eff.MediaDir,
		DocsDir:          eff.DocsDir,
		InboxDir:         eff.InboxDir,
		VaultRootDir:     eff.VaultDir,
		Debounce:         m.opts.Debounce,
		FallbackInterval: m.opts.FallbackInterval,
		Logf:             m.opts.Logf,
		OnSync: func(syncCtx context.Context, changes content.VaultChangeSet) {
			curEff := m.EffectiveConfig()
			if changes.VaultFiles || changes.Full {
				if curEff.VaultDir != "" {
					if _, iErr := m.index.Sync(syncCtx, curEff.VaultDir); iErr != nil {
						m.logf("vault index incremental sync warning: %v", iErr)
					} else {
						if curEff.Embeddings.Enabled {
							_, _ = m.index.BackfillEmbeddings(syncCtx, 16)
						}
						m.emitStatus()
					}
					if m.opts.OnVaultSync != nil {
						m.opts.OnVaultSync(syncCtx, curEff)
					}
				}
			}
			if len(changes.InboxPaths) > 0 && m.opts.OnInboxFiles != nil {
				m.opts.OnInboxFiles(syncCtx, curEff, changes.InboxPaths)
			}
			if (changes.Drafts || changes.Media || changes.Docs || changes.Attachments || changes.Full) && m.opts.OnContentSync != nil {
				m.opts.OnContentSync(syncCtx, curEff, changes)
			}
		},
	})
	if err != nil {
		return err
	}

	watchCtx, cancel := context.WithCancel(parentCtx)
	done := make(chan struct{})
	m.mu.Lock()
	m.watchStop = cancel
	m.watchDone = done
	m.mu.Unlock()

	go func() {
		defer close(done)
		if rErr := w.Run(watchCtx); rErr != nil {
			m.logf("vault watcher exited: %v", rErr)
		}
	}()
	return nil
}

func (m *Manager) stopWatcher() {
	m.mu.Lock()
	cancel := m.watchStop
	done := m.watchDone
	m.watchStop = nil
	m.watchDone = nil
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// TriggerResync forces a full FTS index scan and Big Boi content sync pass.
func (m *Manager) TriggerResync(ctx context.Context) (Status, error) {
	m.resyncMu.Lock()
	defer m.resyncMu.Unlock()

	eff := m.EffectiveConfig()
	if !eff.Enabled {
		return m.Status(ctx), ErrVaultNotConfigured
	}
	if eff.VaultDir != "" {
		if _, err := m.index.Sync(ctx, eff.VaultDir); err != nil {
			m.setLastError(err.Error())
			return m.Status(ctx), err
		}
		if eff.Embeddings.Enabled {
			_, _ = m.index.BackfillEmbeddings(ctx, 64)
		}
		if m.opts.OnVaultSync != nil {
			m.opts.OnVaultSync(ctx, eff)
		}
	}
	if m.opts.OnContentSync != nil {
		m.opts.OnContentSync(ctx, eff, content.VaultChangeSet{
			Drafts:      eff.DraftsDir != "",
			Media:       eff.MediaDir != "",
			Docs:        eff.DocsDir != "",
			Attachments: eff.VaultDir != "" || eff.DraftsDir != "" || eff.DocsDir != "",
			VaultFiles:  eff.VaultDir != "",
			Full:        true,
		})
	}
	m.setLastError("")
	st := m.Status(ctx)
	m.emitStatus()
	return st, nil
}

// RestartSync restarts the `ob sync --continuous` child process.
func (m *Manager) RestartSync(ctx context.Context) Status {
	m.supervisor.Restart()
	return m.Status(ctx)
}

func cloneSignalsSlices(s VaultSignalsConfig) VaultSignalsConfig {
	if s.AllowedPrefixes != nil {
		cp := make([]string, len(s.AllowedPrefixes))
		copy(cp, s.AllowedPrefixes)
		s.AllowedPrefixes = cp
	}
	if s.MutedSenders != nil {
		cp := make([]string, len(s.MutedSenders))
		copy(cp, s.MutedSenders)
		s.MutedSenders = cp
	}
	return s
}

// PluginConfig returns the latest loaded/saved PluginConfig.
func (m *Manager) PluginConfig() PluginConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := m.cfg
	if out.Site.AllowedOrigins != nil {
		copiedOrigins := make([]string, len(out.Site.AllowedOrigins))
		copy(copiedOrigins, out.Site.AllowedOrigins)
		out.Site.AllowedOrigins = copiedOrigins
	}
	if out.Vault.AutoWriteDirs != nil {
		copied := make([]string, len(out.Vault.AutoWriteDirs))
		copy(copied, out.Vault.AutoWriteDirs)
		out.Vault.AutoWriteDirs = copied
	}
	out.Vault.Signals = cloneSignalsSlices(out.Vault.Signals)
	return out
}

// EffectiveConfig returns the currently resolved EffectiveVaultConfig.
func (m *Manager) EffectiveConfig() EffectiveVaultConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := m.eff
	copied := make([]string, len(out.AutoWriteDirs))
	copy(copied, out.AutoWriteDirs)
	out.AutoWriteDirs = copied
	out.Signals = cloneSignalsSlices(out.Signals)
	return out
}

// Index returns the underlying FTS5 Index.
func (m *Manager) Index() *Index {
	return m.index
}

// Status returns a full snapshot of the vault subsystem status.
func (m *Manager) Status(ctx context.Context) Status {
	eff := m.EffectiveConfig()
	m.mu.RLock()
	lastErr := m.lastErr
	m.mu.RUnlock()

	cfgSource := "none"
	if m.opts.Store != nil {
		cfgSource = m.opts.Store.Source()
	}
	idxStats, _ := m.index.Stats(ctx)
	syncStatus := m.supervisor.Status()

	return Status{
		Enabled:      eff.Enabled,
		Source:       eff.Source,
		ConfigSource: cfgSource,
		Effective:    eff,
		Index:        idxStats,
		Sync:         syncStatus,
		LastError:    lastErr,
	}
}

// Search queries indexed Markdown notes in the personal vault.
func (m *Manager) Search(ctx context.Context, query string, limit int) ([]SearchHit, error) {
	return m.SearchWithOptions(ctx, query, limit, SearchOptions{})
}

// SearchWithOptions queries indexed Markdown notes optionally scoped to a path prefix.
func (m *Manager) SearchWithOptions(ctx context.Context, query string, limit int, opts SearchOptions) ([]SearchHit, error) {
	eff := m.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return nil, ErrVaultNotConfigured
	}
	return m.index.SearchWithOptions(ctx, query, limit, opts)
}

// BuildWikiIndexSummary builds a compact Markdown overview of Auto/Index.md, recent Daily/People notes, and top folders.
func (m *Manager) BuildWikiIndexSummary(maxBytes int) (string, error) {
	eff := m.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return "", ErrVaultNotConfigured
	}
	if maxBytes <= 0 {
		maxBytes = 4096
	}
	var b strings.Builder
	autoIndexRel := strings.Trim(eff.Signals.AutoSubpath, "/") + "/Index.md"
	if _, body, _, err := ReadFile(eff.VaultDir, autoIndexRel, maxBytes/2); err == nil && strings.TrimSpace(body) != "" {
		b.WriteString(strings.TrimSpace(body))
		b.WriteString("\n\n")
	}
	entries, err := ListFiles(eff.VaultDir, "", 500)
	if err != nil {
		return "", err
	}
	folders := make(map[string]int)
	var people, daily []string
	peoplePrefix := strings.Trim(eff.Signals.PeopleSubpath, "/") + "/"
	dailyPrefix := strings.Trim(eff.Signals.DailySubpath, "/") + "/"
	for _, e := range entries {
		if parts := strings.SplitN(e.Path, "/", 2); len(parts) == 2 {
			folders[parts[0]]++
		}
		if strings.HasPrefix(e.Path, peoplePrefix) && strings.HasSuffix(e.Path, ".md") {
			people = append(people, strings.TrimSuffix(strings.TrimPrefix(e.Path, peoplePrefix), ".md"))
		} else if strings.HasPrefix(e.Path, dailyPrefix) && strings.HasSuffix(e.Path, ".md") {
			daily = append(daily, strings.TrimSuffix(strings.TrimPrefix(e.Path, dailyPrefix), ".md"))
		}
	}
	if len(folders) > 0 {
		names := make([]string, 0, len(folders))
		for k := range folders {
			names = append(names, fmt.Sprintf("%s (%d)", k, folders[k]))
		}
		sort.Strings(names)
		b.WriteString("## Vault Folders\n")
		b.WriteString(strings.Join(names, ", "))
		b.WriteString("\n\n")
	}
	if len(people) > 0 {
		sort.Strings(people)
		if len(people) > 30 {
			people = people[:30]
		}
		b.WriteString("## People\n")
		b.WriteString(strings.Join(people, ", "))
		b.WriteString("\n\n")
	}
	if len(daily) > 0 {
		sort.Sort(sort.Reverse(sort.StringSlice(daily)))
		if len(daily) > 14 {
			daily = daily[:14]
		}
		b.WriteString("## Recent Daily Logs\n")
		b.WriteString(strings.Join(daily, ", "))
		b.WriteString("\n")
	}
	out := strings.TrimSpace(b.String())
	if len(out) > maxBytes {
		out = strings.TrimSpace(out[:maxBytes])
	}
	return out, nil
}

// ReadFile reads up to maxBytes of a note or text file from the personal vault.
func (m *Manager) ReadFile(rel string, maxBytes int) (normRel, body string, truncated bool, err error) {
	eff := m.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return "", "", false, ErrVaultNotConfigured
	}
	return ReadFile(eff.VaultDir, rel, maxBytes)
}

// ListFiles lists files inside the personal vault optionally scoped to prefix.
func (m *Manager) ListFiles(prefix string, limit int) ([]FileEntry, error) {
	eff := m.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return nil, ErrVaultNotConfigured
	}
	return ListFiles(eff.VaultDir, prefix, limit)
}

// WriteFile writes a file in the personal vault and updates the FTS index.
func (m *Manager) WriteFile(ctx context.Context, rel, body string) (string, error) {
	eff := m.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return "", ErrVaultNotConfigured
	}
	if eff.ReadOnly {
		return "", ErrVaultReadOnly
	}
	norm, err := WriteFile(eff.VaultDir, rel, body)
	if err != nil {
		return "", err
	}
	if iErr := m.index.IndexOneFile(ctx, eff.VaultDir, norm); iErr != nil {
		m.logf("vault index update %s warning: %v", norm, iErr)
	}
	return norm, nil
}

// AppendFile appends text to a file in the personal vault and updates the FTS index.
func (m *Manager) AppendFile(ctx context.Context, rel, body string) (string, error) {
	eff := m.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return "", ErrVaultNotConfigured
	}
	if eff.ReadOnly {
		return "", ErrVaultReadOnly
	}
	norm, err := AppendFile(eff.VaultDir, rel, body)
	if err != nil {
		return "", err
	}
	if iErr := m.index.IndexOneFile(ctx, eff.VaultDir, norm); iErr != nil {
		m.logf("vault index append update %s warning: %v", norm, iErr)
	}
	return norm, nil
}

// DeleteFile deletes a file from the personal vault and removes it from the FTS index.
func (m *Manager) DeleteFile(ctx context.Context, rel string) (string, error) {
	eff := m.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return "", ErrVaultNotConfigured
	}
	if eff.ReadOnly {
		return "", ErrVaultReadOnly
	}
	norm, err := DeleteFile(eff.VaultDir, rel)
	if err != nil {
		return "", err
	}
	if iErr := m.index.RemoveOneFile(ctx, norm); iErr != nil {
		m.logf("vault index remove %s warning: %v", norm, iErr)
	}
	return norm, nil
}

// MoveFile moves or renames a file in the personal vault and updates the FTS index.
func (m *Manager) MoveFile(ctx context.Context, srcRel, dstRel string, overwrite bool) (string, string, error) {
	eff := m.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return "", "", ErrVaultNotConfigured
	}
	if eff.ReadOnly {
		return "", "", ErrVaultReadOnly
	}
	normSrc, normDst, err := MoveFile(eff.VaultDir, srcRel, dstRel, overwrite)
	if err != nil {
		return "", "", err
	}
	if iErr := m.index.RemoveOneFile(ctx, normSrc); iErr != nil {
		m.logf("vault index remove moved %s warning: %v", normSrc, iErr)
	}
	if iErr := m.index.IndexOneFile(ctx, eff.VaultDir, normDst); iErr != nil {
		m.logf("vault index add moved %s warning: %v", normDst, iErr)
	}
	return normSrc, normDst, nil
}

func (m *Manager) setLastError(msg string) {
	m.mu.Lock()
	m.lastErr = msg
	m.mu.Unlock()
}

func (m *Manager) emitStatus() {
	if m.opts.OnStatusChange == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m.opts.OnStatusChange(m.Status(ctx))
}

func (m *Manager) emitSiteConfig() {
	if m.opts.OnSiteConfigChange == nil {
		return
	}
	m.opts.OnSiteConfigChange(m.SiteConfig())
}

func (m *Manager) logf(format string, args ...any) {
	if m.opts.Logf != nil {
		m.opts.Logf(format, args...)
	}
}
