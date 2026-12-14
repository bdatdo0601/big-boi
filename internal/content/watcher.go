package content

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	defaultVaultWatchDebounce         = 750 * time.Millisecond
	defaultVaultWatchFallbackInterval = 5 * time.Minute
)

// VaultChangeSet identifies which Obsidian vault sections changed.
type VaultChangeSet struct {
	Drafts      bool
	Media       bool
	Docs        bool
	Attachments bool
	VaultFiles  bool
	Full        bool
	InboxPaths  []string
}

// IsEmpty reports whether no vault section flags are set.
func (c VaultChangeSet) IsEmpty() bool {
	return !c.Drafts && !c.Media && !c.Docs && !c.Attachments && !c.VaultFiles && !c.Full && len(c.InboxPaths) == 0
}

// Merge combines another VaultChangeSet into c.
func (c *VaultChangeSet) Merge(other VaultChangeSet) {
	c.Drafts = c.Drafts || other.Drafts
	c.Media = c.Media || other.Media
	c.Docs = c.Docs || other.Docs
	c.Attachments = c.Attachments || other.Attachments
	c.VaultFiles = c.VaultFiles || other.VaultFiles
	c.Full = c.Full || other.Full
	if len(other.InboxPaths) > 0 {
		seen := make(map[string]struct{}, len(c.InboxPaths)+len(other.InboxPaths))
		merged := make([]string, 0, len(c.InboxPaths)+len(other.InboxPaths))
		for _, p := range c.InboxPaths {
			if _, ok := seen[p]; !ok {
				seen[p] = struct{}{}
				merged = append(merged, p)
			}
		}
		for _, p := range other.InboxPaths {
			if _, ok := seen[p]; !ok {
				seen[p] = struct{}{}
				merged = append(merged, p)
			}
		}
		c.InboxPaths = merged
	}
}

// VaultWatcherConfig configures the event-driven Obsidian vault watcher.
type VaultWatcherConfig struct {
	DraftsDir        string
	MediaDir         string
	DocsDir          string
	AttachmentsDir   string
	InboxDir         string
	VaultRootDir     string
	Debounce         time.Duration
	FallbackInterval time.Duration
	OnSync           func(ctx context.Context, changes VaultChangeSet)
	Logf             func(format string, args ...any)
}

// VaultWatcher monitors Obsidian vault directories via fsnotify with debounced coalescing.
type VaultWatcher struct {
	cfg            VaultWatcherConfig
	draftsDir      string
	mediaDir       string
	docsDir        string
	attachmentsDir string
	inboxDir       string
	vaultRootDir   string
	watcher        *fsnotify.Watcher
	watched        map[string]bool

	mu     sync.Mutex
	queued VaultChangeSet
}

// NewVaultWatcher constructs a recursive fsnotify watcher for the configured Obsidian vault directories.
func NewVaultWatcher(cfg VaultWatcherConfig) (*VaultWatcher, error) {
	if cfg.Debounce <= 0 {
		cfg.Debounce = defaultVaultWatchDebounce
	}
	if cfg.FallbackInterval == 0 {
		cfg.FallbackInterval = defaultVaultWatchFallbackInterval
	}

	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}

	w := &VaultWatcher{
		cfg:            cfg,
		draftsDir:      cleanOptionalDir(cfg.DraftsDir),
		mediaDir:       cleanOptionalDir(cfg.MediaDir),
		docsDir:        cleanOptionalDir(cfg.DocsDir),
		attachmentsDir: cleanOptionalDir(cfg.AttachmentsDir),
		inboxDir:       cleanOptionalDir(cfg.InboxDir),
		vaultRootDir:   cleanOptionalDir(cfg.VaultRootDir),
		watcher:        fw,
		watched:        make(map[string]bool),
	}
	w.registerRoots()
	return w, nil
}

// Run starts the fsnotify event loop and sync worker until ctx is cancelled.
func (w *VaultWatcher) Run(ctx context.Context) error {
	defer func() { _ = w.watcher.Close() }()

	triggerCh := make(chan struct{}, 1)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		for {
			select {
			case <-ctx.Done():
				return
			case <-triggerCh:
				for {
					if ctx.Err() != nil {
						return
					}
					batch, ok := w.takeQueued()
					if !ok {
						break
					}
					if w.cfg.OnSync != nil {
						w.cfg.OnSync(ctx, batch)
					}
				}
			}
		}
	}()

	debounceTimer := time.NewTimer(time.Hour)
	if !debounceTimer.Stop() {
		select {
		case <-debounceTimer.C:
		default:
		}
	}
	defer debounceTimer.Stop()
	timerActive := false

	var fallbackTicker *time.Ticker
	var fallbackCh <-chan time.Time
	if w.cfg.FallbackInterval > 0 {
		fallbackTicker = time.NewTicker(w.cfg.FallbackInterval)
		defer fallbackTicker.Stop()
		fallbackCh = fallbackTicker.C
	}

	var pending VaultChangeSet
	enqueue := func(changes VaultChangeSet) {
		if changes.IsEmpty() {
			return
		}
		w.mu.Lock()
		w.queued.Merge(changes)
		w.mu.Unlock()
		select {
		case triggerCh <- struct{}{}:
		default:
		}
	}

	for {
		select {
		case <-ctx.Done():
			<-workerDone
			return nil

		case ev, ok := <-w.watcher.Events:
			if !ok {
				<-workerDone
				return nil
			}
			changes, shouldTrigger := w.handleEvent(ev)
			if !shouldTrigger {
				continue
			}
			pending.Merge(changes)
			if !timerActive {
				debounceTimer.Reset(w.cfg.Debounce)
				timerActive = true
			} else {
				if !debounceTimer.Stop() {
					select {
					case <-debounceTimer.C:
					default:
					}
				}
				debounceTimer.Reset(w.cfg.Debounce)
			}

		case err, ok := <-w.watcher.Errors:
			if !ok {
				<-workerDone
				return nil
			}
			if err != nil {
				w.logf("obsidian vault watcher error: %v", err)
			}

		case <-debounceTimer.C:
			timerActive = false
			batch := pending
			pending = VaultChangeSet{}
			enqueue(batch)

		case <-fallbackCh:
			w.registerRoots()
			enqueue(VaultChangeSet{
				Drafts:      w.draftsDir != "",
				Media:       w.mediaDir != "",
				Docs:        w.docsDir != "",
				Attachments: w.attachmentsDir != "" || w.vaultRootDir != "" || w.draftsDir != "" || w.docsDir != "",
				VaultFiles:  w.vaultRootDir != "",
				Full:        true,
			})
		}
	}
}

func (w *VaultWatcher) takeQueued() (VaultChangeSet, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.queued.IsEmpty() {
		return VaultChangeSet{}, false
	}
	batch := w.queued
	w.queued = VaultChangeSet{}
	return batch, true
}

func (w *VaultWatcher) handleEvent(ev fsnotify.Event) (VaultChangeSet, bool) {
	if ev.Op == fsnotify.Chmod {
		return VaultChangeSet{}, false
	}
	evPath := filepath.Clean(ev.Name)
	if evPath == "" || evPath == "." {
		return VaultChangeSet{}, false
	}

	var isDir bool
	if info, err := os.Stat(evPath); err == nil && info.IsDir() {
		isDir = true
		if ev.Has(fsnotify.Create) && w.shouldWatchCreatedDir(evPath) {
			w.registerRoots()
		}
	}

	var changes VaultChangeSet
	matchedAny := false
	checkRoot := func(root string, flag *bool) {
		if root == "" {
			return
		}
		if evPath != root && !IsPathWithin(evPath, root) {
			return
		}
		if isIgnoredVaultRelPath(root, evPath) {
			return
		}
		if !isDir && !isRelevantVaultEntry(evPath, ev.Op) {
			return
		}
		*flag = true
		matchedAny = true
	}

	checkRoot(w.draftsDir, &changes.Drafts)
	checkRoot(w.mediaDir, &changes.Media)
	checkRoot(w.docsDir, &changes.Docs)
	if w.attachmentsDir != "" && (evPath == w.attachmentsDir || IsPathWithin(evPath, w.attachmentsDir)) {
		if !isIgnoredVaultRelPath(w.attachmentsDir, evPath) && (isDir || isAttachmentEntry(evPath, ev.Op)) {
			changes.Attachments = true
			matchedAny = true
		}
	}
	if w.vaultRootDir != "" && (evPath == w.vaultRootDir || IsPathWithin(evPath, w.vaultRootDir)) {
		if !isIgnoredVaultRelPath(w.vaultRootDir, evPath) {
			if isDir || isVaultMarkdownEntry(evPath, ev.Op) {
				changes.VaultFiles = true
				matchedAny = true
			}
			if filepath.Dir(evPath) == w.vaultRootDir && !isDir && isAttachmentExt(filepath.Ext(evPath)) {
				changes.Attachments = true
				matchedAny = true
			}
		}
	}
	if w.inboxDir != "" && !isDir && IsPathWithin(evPath, w.inboxDir) {
		if !isIgnoredVaultRelPath(w.inboxDir, evPath) && !isSyncConflictFile(evPath) && isInboxTriageEntry(evPath, ev.Op) {
			baseRoot := w.vaultRootDir
			if baseRoot == "" {
				baseRoot = filepath.Dir(w.inboxDir)
			}
			if rel, rErr := filepath.Rel(baseRoot, evPath); rErr == nil {
				changes.InboxPaths = append(changes.InboxPaths, filepath.ToSlash(rel))
				matchedAny = true
			}
		}
	}
	return changes, matchedAny
}

func (w *VaultWatcher) shouldWatchCreatedDir(dirPath string) bool {
	if isHiddenDotName(filepath.Base(dirPath)) {
		return false
	}
	if w.vaultRootDir != "" {
		if dirPath == w.vaultRootDir || IsPathWithin(w.vaultRootDir, dirPath) {
			return true
		}
		if IsPathWithin(dirPath, w.vaultRootDir) && !isIgnoredVaultRelPath(w.vaultRootDir, dirPath) {
			return true
		}
	}
	for _, root := range w.configuredRoots() {
		if dirPath == root || IsPathWithin(dirPath, root) || IsPathWithin(root, dirPath) {
			return true
		}
	}
	return false
}

func (w *VaultWatcher) registerRoots() {
	for _, root := range w.configuredRoots() {
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			w.addWatchTree(root)
			continue
		}
		if ancestor := nearestExistingDir(root); ancestor != "" {
			w.addWatch(ancestor)
		}
	}
	if w.vaultRootDir != "" {
		if info, err := os.Stat(w.vaultRootDir); err == nil && info.IsDir() {
			w.addWatchTree(w.vaultRootDir)
		} else if ancestor := nearestExistingDir(w.vaultRootDir); ancestor != "" {
			w.addWatch(ancestor)
		}
	}
}

func (w *VaultWatcher) addWatchTree(root string) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if path != root && isHiddenDotName(d.Name()) {
			return filepath.SkipDir
		}
		w.addWatch(path)
		return nil
	})
}

func (w *VaultWatcher) addWatch(dir string) {
	clean := filepath.Clean(dir)
	if clean == "" || w.watched[clean] {
		return
	}
	if err := w.watcher.Add(clean); err != nil {
		w.logf("obsidian vault watch %s warning: %v", clean, err)
		return
	}
	w.watched[clean] = true
}

func (w *VaultWatcher) configuredRoots() []string {
	var roots []string
	for _, r := range []string{w.draftsDir, w.mediaDir, w.docsDir, w.attachmentsDir, w.inboxDir} {
		if r != "" {
			roots = append(roots, r)
		}
	}
	return roots
}

func (w *VaultWatcher) logf(format string, args ...any) {
	if w.cfg.Logf != nil {
		w.cfg.Logf(format, args...)
	}
}

func cleanOptionalDir(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return filepath.Clean(trimmed)
	}
	return abs
}

func nearestExistingDir(target string) string {
	cur := filepath.Clean(target)
	for cur != "" {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
	return ""
}

func isHiddenDotName(name string) bool {
	return strings.HasPrefix(name, ".") && name != "." && name != ".."
}

func isIgnoredVaultRelPath(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, part := range parts {
		if isHiddenDotName(part) {
			return true
		}
	}
	return isTempVaultFile(target)
}

func isTempVaultFile(target string) bool {
	base := strings.ToLower(filepath.Base(target))
	return strings.HasSuffix(base, ".tmp") ||
		strings.HasSuffix(base, ".swp") ||
		strings.HasSuffix(base, ".swo") ||
		strings.HasSuffix(base, "~")
}

func isAttachmentExt(ext string) bool {
	_, ok := attachmentKindForExt(ext)
	return ok
}

func isAttachmentEntry(path string, op fsnotify.Op) bool {
	ext := strings.ToLower(filepath.Ext(path))
	if isAttachmentExt(ext) {
		return true
	}
	return ext == "" && op&(fsnotify.Remove|fsnotify.Rename) != 0
}

func isVaultMarkdownEntry(path string, op fsnotify.Op) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".md", ".mdx", ".canvas":
		return true
	case "":
		return op&(fsnotify.Remove|fsnotify.Rename) != 0
	default:
		return false
	}
}

func isRelevantVaultEntry(path string, op fsnotify.Op) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".md", ".mdx", ".canvas":
		return true
	case "":
		// Removed or renamed directories have no extension and cannot be stat'd after deletion.
		return op&(fsnotify.Remove|fsnotify.Rename) != 0
	default:
		return isAttachmentExt(ext)
	}
}

func isSyncConflictFile(target string) bool {
	return strings.Contains(strings.ToLower(filepath.Base(target)), "sync-conflict")
}

func isInboxTriageEntry(path string, op fsnotify.Op) bool {
	if op&(fsnotify.Remove|fsnotify.Rename) != 0 && op&(fsnotify.Create|fsnotify.Write) == 0 {
		return false
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".md", ".mdx", ".m4a", ".mp3", ".wav", ".ogg", ".webm", ".png", ".jpg", ".jpeg", ".webp", ".heic":
		return true
	default:
		return false
	}
}
