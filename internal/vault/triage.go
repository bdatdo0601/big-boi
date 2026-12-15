package vault

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// SaveReferenceFunc persists a bare URL / reference item into Big Boi's References store.
type SaveReferenceFunc func(ctx context.Context, rawURL, title, notes string, tags []string) (refID string, err error)

// MediaMetadataLookupFunc queries external media catalogs for authoritative genres and canonical titles.
type MediaMetadataLookupFunc func(ctx context.Context, title, mediaType string) (genres []string, canonicalTitle string, source string, err error)

// TriageOptions configures the InboxTriager pipeline.
type TriageOptions struct {
	Manager             *Manager
	Store               *TriageStore
	OpenRouterAPIKey    string
	OpenRouterBaseURL   string
	DefaultJevModel     string
	DefaultExtractModel string
	HTTPClient          *http.Client
	SaveReference       SaveReferenceFunc
	LookupMediaMetadata MediaMetadataLookupFunc
	OnTriageUpdate      func(run TriageRun)
	Now                 func() time.Time
	Logf                func(format string, args ...any)
}

// InboxTriager orchestrates quiet debouncing and Stage 0-2 classification/extraction/filing into known vault destinations.
type InboxTriager struct {
	opts TriageOptions

	mu               sync.Mutex
	recentSelfWrites map[string]time.Time
	wakeCh           chan struct{}
}

// NewInboxTriager constructs an InboxTriager.
func NewInboxTriager(opts TriageOptions) *InboxTriager {
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	return &InboxTriager{
		opts:             opts,
		recentSelfWrites: make(map[string]time.Time),
		wakeCh:           make(chan struct{}, 1),
	}
}

// Run starts the background per-file settle worker loop until ctx is canceled.
func (t *InboxTriager) Run(ctx context.Context) error {
	if t == nil || t.opts.Store == nil || t.opts.Manager == nil {
		return nil
	}
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	pruneTicker := time.NewTicker(30 * time.Second)
	defer pruneTicker.Stop()
	for {
		t.drainDue(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-t.wakeCh:
		case <-ticker.C:
		case <-pruneTicker.C:
			_, _ = t.PruneEmptyUntitled(ctx)
			_, _ = t.ReconcileMissingSources(ctx)
		}
	}
}

// NotifyInboxChanges enqueues changed Inbox relative paths into the per-file quiet debouncer.
func (t *InboxTriager) NotifyInboxChanges(ctx context.Context, eff EffectiveVaultConfig, relPaths []string) {
	if t == nil || t.opts.Store == nil || !eff.Enabled || !eff.Inbox.Enabled || eff.VaultDir == "" || len(relPaths) == 0 {
		return
	}
	now := t.opts.Now()
	for _, rawRel := range relPaths {
		normRel, err := NormalizeRelPath(rawRel)
		if err != nil {
			continue
		}
		if t.isRecentSelfWrite(normRel, now) {
			continue
		}
		_, _ = t.enqueueFile(ctx, eff, normRel, false)
	}
}

// ScanInboxNow walks the configured Inbox directory and processes all eligible files immediately.
func (t *InboxTriager) ScanInboxNow(ctx context.Context) (int, error) {
	if t == nil || t.opts.Manager == nil || t.opts.Store == nil {
		return 0, ErrVaultNotConfigured
	}
	eff := t.opts.Manager.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" || eff.InboxDir == "" {
		return 0, ErrVaultNotConfigured
	}
	info, err := os.Stat(eff.InboxDir)
	if err != nil || !info.IsDir() {
		return 0, nil
	}

	_, _ = t.PruneEmptyUntitled(ctx)
	_, _ = t.ReconcileMissingSources(ctx)

	var rels []string
	walkErr := filepath.WalkDir(eff.InboxDir, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil || d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || isIgnoredInboxFilename(d.Name()) {
			return nil
		}
		rel, rErr := filepath.Rel(eff.VaultDir, p)
		if rErr != nil {
			return nil
		}
		rels = append(rels, filepath.ToSlash(rel))
		return nil
	})
	if walkErr != nil {
		return 0, walkErr
	}

	processed := 0
	for _, normRel := range rels {
		ok, err := t.enqueueFile(ctx, eff, normRel, true)
		if err != nil {
			t.logf("inbox scan %s warning: %v", normRel, err)
			continue
		}
		if ok {
			processed++
		}
	}
	t.drainDue(ctx)
	return processed, nil
}

func (t *InboxTriager) enqueueFile(ctx context.Context, eff EffectiveVaultConfig, normRel string, immediate bool) (bool, error) {
	if isIgnoredInboxFilename(filepath.Base(normRel)) {
		return false, nil
	}
	absPath, normRel, err := ResolveJailedPath(eff.VaultDir, normRel)
	if err != nil {
		return false, err
	}
	info, err := os.Lstat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			_ = t.opts.Store.DeleteQueue(ctx, normRel)
			return false, nil
		}
		return false, err
	}
	if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, nil
	}
	rawBytes, err := os.ReadFile(absPath)
	if err != nil {
		return false, err
	}
	shaHex := sha256HexBytes(rawBytes)
	processed, err := t.opts.Store.HasProcessedHash(ctx, shaHex)
	if err != nil {
		return false, err
	}
	if processed {
		return false, nil
	}

	ext := strings.ToLower(filepath.Ext(normRel))
	isAudio := isInboxAudioExt(ext)
	fastTrack := immediate
	if isInboxMarkdownExt(ext) {
		parsed := ParseInboxMarkdown(normRel, string(rawBytes))
		if IsEffectivelyEmptyMarkdown(parsed) || parsed.TriageDirective == "hold" || parsed.TriageDirective == "done" {
			_ = t.opts.Store.DeleteQueue(ctx, normRel)
			return false, nil
		}
		if parsed.TriageDirective == "now" {
			fastTrack = true
		}
	}

	now := t.opts.Now()
	var settleAt int64
	switch {
	case immediate:
		settleAt = now.Unix()
	case fastTrack:
		settleAt = now.Add(3 * time.Second).Unix()
	case isAudio:
		settleAt = now.Add(time.Duration(eff.Inbox.AudioGraceSeconds) * time.Second).Unix()
	default:
		settleAt = now.Add(time.Duration(eff.Inbox.DebounceSeconds) * time.Second).Unix()
	}

	if err := t.opts.Store.EnqueueOrTouch(ctx, InboxQueueItem{
		SourcePath: normRel,
		MtimeNs:    info.ModTime().UnixNano(),
		Size:       info.Size(),
		SHA256:     shaHex,
		IsAudio:    isAudio,
		FastTrack:  fastTrack,
		SettleAt:   settleAt,
	}); err != nil {
		return false, err
	}
	if immediate {
		select {
		case t.wakeCh <- struct{}{}:
		default:
		}
	}
	return true, nil
}

func (t *InboxTriager) drainDue(ctx context.Context) {
	if t == nil || t.opts.Store == nil || t.opts.Manager == nil {
		return
	}
	eff := t.opts.Manager.EffectiveConfig()
	if !eff.Enabled || !eff.Inbox.Enabled || eff.VaultDir == "" {
		return
	}
	now := t.opts.Now()
	due, err := t.opts.Store.ListDueQueue(ctx, now.Unix(), 20)
	if err != nil {
		t.logf("inbox queue query error: %v", err)
		return
	}
	for _, item := range due {
		if ctx.Err() != nil {
			return
		}
		_, _ = t.processQueuedItem(ctx, eff, item)
	}
}

func (t *InboxTriager) processQueuedItem(ctx context.Context, eff EffectiveVaultConfig, item InboxQueueItem) (TriageRun, bool) {
	absPath, normRel, err := ResolveJailedPath(eff.VaultDir, item.SourcePath)
	if err != nil {
		_ = t.opts.Store.DeleteQueue(ctx, item.SourcePath)
		return TriageRun{}, false
	}
	info, err := os.Lstat(absPath)
	if err != nil || info.IsDir() {
		_ = t.opts.Store.DeleteQueue(ctx, item.SourcePath)
		return TriageRun{}, false
	}
	// Re-arm quiet timer if file changed between enqueue and settle check.
	if info.Size() != item.Size || info.ModTime().UnixNano() != item.MtimeNs {
		_, _ = t.enqueueFile(ctx, eff, normRel, false)
		return TriageRun{}, false
	}
	_ = t.opts.Store.DeleteQueue(ctx, normRel)

	rawBytes, err := os.ReadFile(absPath)
	if err != nil {
		return TriageRun{}, false
	}
	shaHex := sha256HexBytes(rawBytes)
	if done, _ := t.opts.Store.HasProcessedHash(ctx, shaHex); done {
		return TriageRun{}, false
	}
	if existingRun, ok, _ := t.opts.Store.FindActiveRunBySourceAndHash(ctx, normRel, shaHex); ok {
		return existingRun, true
	}

	ext := strings.ToLower(filepath.Ext(normRel))
	if isInboxAudioExt(ext) {
		if t.hasSiblingOrReferencingMarkdown(eff, normRel) {
			_ = t.opts.Store.MarkProcessedHash(ctx, shaHex, "paired-with-markdown")
			return TriageRun{}, false
		}
		return t.createLeftInInboxRun(ctx, normRel, shaHex, "untranscribed_audio", nil, JevRouteDecision{
			Intent: "unclear",
			Source: "audio_grace_expired",
		}), true
	}
	if isInboxImageExt(ext) {
		return t.createLeftInInboxRun(ctx, normRel, shaHex, "image_attachment", nil, JevRouteDecision{
			Intent: "unclear",
			Source: "image_attachment",
		}), true
	}
	if !isInboxMarkdownExt(ext) {
		return TriageRun{}, false
	}

	rawStr := string(rawBytes)
	parsed := ParseInboxMarkdown(normRel, rawStr)
	if IsEffectivelyEmptyMarkdown(parsed) || parsed.TriageDirective == "hold" || parsed.TriageDirective == "done" {
		return TriageRun{}, false
	}

	// Stage 0 -> Stage 1 routing decision.
	var decision JevRouteDecision
	explicitRoute := ResolveExplicitRoute(parsed.ExplicitRouteRaw, eff.Inbox)
	switch {
	case explicitRoute != "":
		decision = JevRouteDecision{
			Intent:      explicitRoute,
			Confidence:  1.0,
			Source:      "frontmatter",
			MappedRoute: explicitRoute,
		}
	case parsed.BareURL != "":
		decision = JevRouteDecision{
			Intent:      "reference_url",
			Confidence:  0.98,
			Source:      "bare_url",
			MappedRoute: RouteReference,
		}
	default:
		if strings.TrimSpace(t.opts.OpenRouterAPIKey) == "" {
			return t.createLeftInInboxRun(ctx, normRel, shaHex, "no_openrouter_key", nil, JevRouteDecision{
				Intent: "unclear",
				Source: "unconfigured",
			}), true
		}
		jevModel := cmpOr(eff.Inbox.JevModel, t.opts.DefaultJevModel, defaultInboxJevModel)
		dec, jErr := ClassifyInboxWithJev(ctx, t.opts.HTTPClient, t.opts.OpenRouterAPIKey, t.opts.OpenRouterBaseURL, jevModel, parsed, eff.Inbox)
		if jErr != nil {
			return t.createLeftInInboxRun(ctx, normRel, shaHex, "jev_error: "+jErr.Error(), nil, JevRouteDecision{
				Intent: "unclear",
				Source: "jev_error",
			}), true
		}
		decision = dec
	}

	jevRaw, _ := json.Marshal(decision)
	route := decision.MappedRoute

	// Leave uncertain, multi-item, or unmapped items untouched in Inbox.
	if decision.Source == "no_enabled_routes" {
		return t.createLeftInInboxRun(ctx, normRel, shaHex, "no_enabled_routes", jevRaw, decision), true
	}
	if decision.Intent == "multi_item" {
		return t.createLeftInInboxRun(ctx, normRel, shaHex, "multi_item", jevRaw, decision), true
	}
	if route == "" || decision.Intent == "unclear" {
		return t.createLeftInInboxRun(ctx, normRel, shaHex, "unclear_intent", jevRaw, decision), true
	}
	if decision.Confidence < eff.Inbox.ConfidenceThreshold {
		return t.createLeftInInboxRun(ctx, normRel, shaHex, "low_confidence", jevRaw, decision), true
	}

	var (
		routeEnabled bool
		routeMode    string
		routeTarget  string
		routeDesc    string
		routeHint    string
	)
	if customCfg, isCustom := CustomRouteConfigFor(eff.Inbox, route); isCustom {
		routeEnabled = customCfg.IsEnabled()
		routeMode = customCfg.Mode
		routeTarget = customCfg.Target
		routeDesc = customCfg.Description
		routeHint = customCfg.PromptHint
	} else if routeCfg, ok := RouteConfigFor(eff.Inbox, route); ok {
		routeEnabled = routeCfg.IsEnabled()
		routeMode = routeCfg.Mode
		routeTarget = routeCfg.Target
		routeHint = routeCfg.PromptHint
	}
	if !routeEnabled {
		return t.createLeftInInboxRun(ctx, normRel, shaHex, "route_disabled", jevRaw, decision), true
	}
	effectiveMode := strings.ToLower(strings.TrimSpace(routeMode))
	if effectiveMode == "" {
		effectiveMode = eff.Inbox.DefaultMode
	}
	if effectiveMode != "auto" {
		effectiveMode = "suggest"
	}

	// Stage 2: Fast LLM structured extraction + deterministic Go template rendering.
	extractModel := cmpOr(eff.Inbox.ExtractModel, t.opts.DefaultExtractModel, defaultInboxExtractModel)
	extracted, extractedJSON, exErr := ExtractInboxStructuredForTarget(
		ctx,
		t.opts.HTTPClient,
		t.opts.OpenRouterAPIKey,
		t.opts.OpenRouterBaseURL,
		extractModel,
		route,
		decision.MediaKind,
		routeTarget,
		routeDesc,
		parsed,
		eff.Inbox.CustomInstructions,
		routeHint,
	)
	if exErr != nil {
		return t.createLeftInInboxRun(ctx, normRel, shaHex, "extract_error: "+exErr.Error(), jevRaw, decision), true
	}

	if route == RouteMedia && t.opts.LookupMediaMetadata != nil && strings.TrimSpace(extracted.Title) != "" {
		metaType := cmpOr(extracted.MediaType, decision.MediaKind)
		if genres, _, _, mErr := t.opts.LookupMediaMetadata(ctx, extracted.Title, metaType); mErr == nil && len(genres) > 0 {
			extracted.Genres = genres
			if normBytes, jErr := json.Marshal(extracted); jErr == nil {
				extractedJSON = string(normBytes)
			}
		}
	}

	rendered, rErr := RenderInboxRoute(eff.VaultDir, eff, route, normRel, parsed, extracted, t.opts.Now())
	if rErr != nil {
		return t.createLeftInInboxRun(ctx, normRel, shaHex, "render_error: "+rErr.Error(), jevRaw, decision), true
	}
	if rendered.LeaveInInbox {
		return t.createLeftInInboxRun(ctx, normRel, shaHex, rendered.LeaveReason, jevRaw, decision), true
	}

	run := TriageRun{
		ID:             newTriageRunID(),
		SourcePath:     normRel,
		SourceSHA256:   shaHex,
		Status:         TriageStatusPendingReview,
		Route:          route,
		Confidence:     decision.Confidence,
		Reason:         decision.Source,
		JevJSON:        string(jevRaw),
		ExtractedJSON:  extractedJSON,
		TargetPath:     rendered.TargetPath,
		TargetMode:     rendered.TargetMode,
		PreviewContent: rendered.PreviewContent,
	}

	shouldAuto := effectiveMode == "auto" && decision.Confidence >= eff.Inbox.ConfidenceThreshold && !eff.ReadOnly
	if shouldAuto {
		if err := t.executeApply(ctx, eff, &run); err != nil {
			run.Status = TriageStatusError
			run.ErrorText = err.Error()
			_ = t.opts.Store.CreateRun(ctx, run)
			t.notifyUpdate(run)
			return run, true
		}
		_ = t.opts.Store.CreateRun(ctx, run)
		_ = t.opts.Store.MarkProcessedHash(ctx, shaHex, run.ID)
		t.notifyUpdate(run)
		return run, true
	}

	if err := t.opts.Store.CreateRun(ctx, run); err != nil {
		t.logf("create pending triage run %s error: %v", run.ID, err)
		return TriageRun{}, false
	}
	t.notifyUpdate(run)
	return run, true
}

func (t *InboxTriager) createLeftInInboxRun(
	ctx context.Context,
	sourceRel string,
	shaHex string,
	reason string,
	jevRaw []byte,
	decision JevRouteDecision,
) TriageRun {
	run := TriageRun{
		ID:           newTriageRunID(),
		SourcePath:   sourceRel,
		SourceSHA256: shaHex,
		Status:       TriageStatusLeftInInbox,
		Route:        decision.MappedRoute,
		Confidence:   decision.Confidence,
		Reason:       reason,
		JevJSON:      string(jevRaw),
	}
	if err := t.opts.Store.CreateRun(ctx, run); err != nil {
		t.logf("create left_in_inbox run error: %v", err)
		return run
	}
	t.notifyUpdate(run)
	return run
}

func (t *InboxTriager) executeApply(ctx context.Context, eff EffectiveVaultConfig, run *TriageRun) error {
	if eff.ReadOnly {
		return ErrVaultReadOnly
	}
	now := t.opts.Now()
	undo := TriageUndoRecord{
		SourcePath: run.SourcePath,
		TargetPath: run.TargetPath,
	}

	switch run.TargetMode {
	case TargetModeReference:
		if t.opts.SaveReference == nil {
			return errors.New("reference saver is not configured")
		}
		var ext ExtractedInboxPayload
		_ = json.Unmarshal([]byte(run.ExtractedJSON), &ext)
		rawURL := strings.TrimPrefix(run.TargetPath, "reference://")
		refID, err := t.opts.SaveReference(ctx, rawURL, ext.Title, ext.Body, ext.Tags)
		if err != nil {
			return err
		}
		undo.Kind = "reference"
		undo.ReferenceID = refID

	case TargetModeAppendLines:
		t.markSelfWrite(run.TargetPath, now)
		if strings.TrimSpace(run.PreviewContent) != "" {
			_, _, _, rErr := t.opts.Manager.ReadFile(run.TargetPath, 64)
			undo.TargetExisted = rErr == nil
			if _, err := t.opts.Manager.AppendFile(ctx, run.TargetPath, run.PreviewContent); err != nil {
				return err
			}
			undo.AppendedBlock = run.PreviewContent
		}
		undo.Kind = "appended_lines"

	case TargetModeCreateFile:
		t.markSelfWrite(run.TargetPath, now)
		if _, err := t.opts.Manager.WriteFile(ctx, run.TargetPath, run.PreviewContent); err != nil {
			return err
		}
		undo.Kind = "created_file"

	default:
		return fmt.Errorf("unsupported targetMode %q", run.TargetMode)
	}

	t.markSelfWrite(run.SourcePath, now)
	archRel, err := ArchiveInboxFile(eff.VaultDir, run.SourcePath, run.ID, now)
	if err != nil {
		return err
	}
	_ = t.opts.Manager.Index().RemoveOneFile(ctx, run.SourcePath)

	undo.ArchivePath = archRel
	undoBytes, _ := json.Marshal(undo)
	run.ArchivePath = archRel
	run.UndoJSON = string(undoBytes)
	run.Status = TriageStatusApplied
	run.ErrorText = ""
	return nil
}

// ApplyRun executes a pending_review run's rendered proposal.
func (t *InboxTriager) ApplyRun(ctx context.Context, id string) (TriageRun, error) {
	run, err := t.opts.Store.GetRun(ctx, id)
	if err != nil {
		return TriageRun{}, err
	}
	if run.Status == TriageStatusApplied {
		return run, nil
	}
	if strings.TrimSpace(run.TargetPath) == "" || strings.TrimSpace(run.TargetMode) == "" {
		return TriageRun{}, errors.New("triage run has no target proposal to apply")
	}
	eff := t.opts.Manager.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return TriageRun{}, ErrVaultNotConfigured
	}
	if err := t.executeApply(ctx, eff, &run); err != nil {
		run.ErrorText = err.Error()
		_ = t.opts.Store.UpdateRun(ctx, run)
		return run, err
	}
	if err := t.opts.Store.UpdateRun(ctx, run); err != nil {
		return run, err
	}
	_ = t.opts.Store.MarkProcessedHash(ctx, run.SourceSHA256, run.ID)
	t.notifyUpdate(run)
	return run, nil
}

// UndoRun restores the archived source file and reverts the applied vault target mutation.
func (t *InboxTriager) UndoRun(ctx context.Context, id string) (TriageRun, error) {
	run, err := t.opts.Store.GetRun(ctx, id)
	if err != nil {
		return TriageRun{}, err
	}
	if run.Status != TriageStatusApplied {
		return TriageRun{}, fmt.Errorf("cannot undo run in status %q", run.Status)
	}
	eff := t.opts.Manager.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return TriageRun{}, ErrVaultNotConfigured
	}
	if eff.ReadOnly {
		return TriageRun{}, ErrVaultReadOnly
	}

	var undo TriageUndoRecord
	if err := json.Unmarshal([]byte(run.UndoJSON), &undo); err != nil {
		return TriageRun{}, fmt.Errorf("invalid undo metadata: %w", err)
	}

	now := t.opts.Now()
	switch undo.Kind {
	case "created_file":
		if undo.TargetPath != "" {
			t.markSelfWrite(undo.TargetPath, now)
			if _, dErr := t.opts.Manager.DeleteFile(ctx, undo.TargetPath); dErr != nil && !errors.Is(dErr, os.ErrNotExist) {
				return TriageRun{}, dErr
			}
		}
	case "appended_lines":
		if undo.TargetPath != "" && undo.AppendedBlock != "" {
			if rErr := revertVaultUndoOp(ctx, t.opts.Manager, t.markSelfWrite, TriageUndoOp{
				Op:              "append_lines",
				TargetPath:      undo.TargetPath,
				TargetExisted:   undo.TargetExisted,
				AppendedBlock:   undo.AppendedBlock,
				InsertedContent: undo.AppendedBlock,
			}, now); rErr != nil {
				return TriageRun{}, rErr
			}
		}
	case "bundle", "complete":
		if rErr := rollbackVaultPlanOps(ctx, t.opts.Manager, t.markSelfWrite, undo.Operations, now); rErr != nil {
			return TriageRun{}, rErr
		}
	}

	if undo.ArchivePath != "" && undo.SourcePath != "" {
		t.markSelfWrite(undo.SourcePath, now)
		restored, rErr := RestoreArchivedFile(eff.VaultDir, undo.ArchivePath, undo.SourcePath)
		if rErr != nil {
			return TriageRun{}, rErr
		}
		_ = t.opts.Manager.Index().IndexOneFile(ctx, eff.VaultDir, restored)
	}

	_ = t.opts.Store.DeleteProcessedHash(ctx, run.SourceSHA256)
	run.Status = TriageStatusUndone
	if err := t.opts.Store.UpdateRun(ctx, run); err != nil {
		return run, err
	}
	t.notifyUpdate(run)
	return run, nil
}

// InboxPlanOperation describes one atomic vault mutation for shared vault plan execution (used by Signal pipeline).
type InboxPlanOperation struct {
	Op         string `json:"op"`                  // "create_note" | "append_lines" | "append_section"
	TargetPath string `json:"targetPath"`          // relative path inside vault
	Content    string `json:"content"`             // full note content or lines/section items
	Heading    string `json:"heading,omitempty"`   // section heading for "append_section"
	Overwrite  bool   `json:"overwrite,omitempty"` // allow overwriting existing target for "create_note"
}

func executeVaultPlanOp(
	ctx context.Context,
	mgr *Manager,
	eff EffectiveVaultConfig,
	markSelfWrite func(string, time.Time),
	op InboxPlanOperation,
	now time.Time,
) (TriageUndoOp, error) {
	if markSelfWrite == nil {
		markSelfWrite = func(string, time.Time) {}
	}
	switch op.Op {
	case "create_note":
		existed := false
		prevContent := ""
		if absTarget, _, err := ResolveJailedPath(eff.VaultDir, op.TargetPath); err == nil {
			if raw, rErr := os.ReadFile(absTarget); rErr == nil {
				existed = true
				prevContent = string(raw)
			}
		}
		markSelfWrite(op.TargetPath, now)
		if _, err := mgr.WriteFile(ctx, op.TargetPath, op.Content); err != nil {
			return TriageUndoOp{}, err
		}
		return TriageUndoOp{
			Op:              "create_note",
			TargetPath:      op.TargetPath,
			TargetExisted:   existed,
			PreviousContent: prevContent,
		}, nil

	case "append_lines":
		existed := false
		curNorm := ""
		if _, cur, _, rErr := mgr.ReadFile(op.TargetPath, 2*1024*1024); rErr == nil {
			existed = true
			curNorm = strings.ReplaceAll(cur, "\r\n", "\n")
		} else if !errors.Is(rErr, os.ErrNotExist) {
			return TriageUndoOp{}, rErr
		}
		block := strings.ReplaceAll(op.Content, "\r\n", "\n")
		if !strings.HasSuffix(block, "\n") {
			block += "\n"
		}
		sep := ""
		if curNorm != "" && !strings.HasSuffix(curNorm, "\n") {
			sep = "\n"
		}
		insertedExact := sep + block
		updated := curNorm + insertedExact
		markSelfWrite(op.TargetPath, now)
		if _, err := mgr.WriteFile(ctx, op.TargetPath, updated); err != nil {
			return TriageUndoOp{}, err
		}
		return TriageUndoOp{
			Op:              "append_lines",
			TargetPath:      op.TargetPath,
			TargetExisted:   existed,
			AppendedBlock:   insertedExact,
			InsertedContent: insertedExact,
		}, nil

	case "append_section":
		existed := false
		curNorm := ""
		if _, cur, _, rErr := mgr.ReadFile(op.TargetPath, 2*1024*1024); rErr == nil {
			existed = true
			curNorm = strings.ReplaceAll(cur, "\r\n", "\n")
		} else if !errors.Is(rErr, os.ErrNotExist) {
			return TriageUndoOp{}, rErr
		}
		updated, insertedExact := insertIntoMarkdownSection(curNorm, op.Heading, op.Content)
		markSelfWrite(op.TargetPath, now)
		if _, err := mgr.WriteFile(ctx, op.TargetPath, updated); err != nil {
			return TriageUndoOp{}, err
		}
		return TriageUndoOp{
			Op:              "append_section",
			TargetPath:      op.TargetPath,
			TargetExisted:   existed,
			InsertedContent: insertedExact,
		}, nil

	default:
		return TriageUndoOp{}, fmt.Errorf("unsupported op %q", op.Op)
	}
}

func rollbackVaultPlanOps(
	ctx context.Context,
	mgr *Manager,
	markSelfWrite func(string, time.Time),
	ops []TriageUndoOp,
	now time.Time,
) error {
	for i := len(ops) - 1; i >= 0; i-- {
		if err := revertVaultUndoOp(ctx, mgr, markSelfWrite, ops[i], now); err != nil {
			return err
		}
	}
	return nil
}

func revertVaultUndoOp(
	ctx context.Context,
	mgr *Manager,
	markSelfWrite func(string, time.Time),
	op TriageUndoOp,
	now time.Time,
) error {
	if strings.TrimSpace(op.TargetPath) == "" {
		return nil
	}
	if markSelfWrite != nil {
		markSelfWrite(op.TargetPath, now)
	}
	switch op.Op {
	case "create_note":
		if op.TargetExisted {
			_, err := mgr.WriteFile(ctx, op.TargetPath, op.PreviousContent)
			return err
		}
		if _, err := mgr.DeleteFile(ctx, op.TargetPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil

	case "append_lines", "append_section":
		_, cur, _, rErr := mgr.ReadFile(op.TargetPath, 2*1024*1024)
		if errors.Is(rErr, os.ErrNotExist) {
			return nil
		}
		if rErr != nil {
			return rErr
		}
		curNorm := strings.ReplaceAll(cur, "\r\n", "\n")
		rawToken := op.InsertedContent
		if rawToken == "" {
			rawToken = op.AppendedBlock
		}
		token := strings.ReplaceAll(rawToken, "\r\n", "\n")
		if token == "" {
			return nil
		}
		updated := curNorm
		switch {
		case strings.HasSuffix(updated, token):
			updated = strings.TrimSuffix(updated, token)
		case strings.Contains(updated, token):
			updated = strings.Replace(updated, token, "", 1)
		case op.AppendedBlock != "" && strings.Contains(updated, strings.TrimSpace(op.AppendedBlock)):
			updated = strings.Replace(updated, strings.TrimSpace(op.AppendedBlock), "", 1)
		}
		if updated == curNorm {
			return nil
		}
		if strings.TrimSpace(updated) == "" && !op.TargetExisted {
			if _, dErr := mgr.DeleteFile(ctx, op.TargetPath); dErr != nil && !errors.Is(dErr, os.ErrNotExist) {
				return dErr
			}
			return nil
		}
		if op.Op == "append_lines" {
			updated = strings.TrimRight(updated, "\n")
			if updated != "" {
				updated += "\n"
			}
		} else if !strings.HasSuffix(updated, "\n") {
			updated += "\n"
		}
		_, err := mgr.WriteFile(ctx, op.TargetPath, updated)
		return err

	default:
		return nil
	}
}

func insertIntoMarkdownSection(existingNorm, heading, content string) (updated string, insertedExact string) {
	headingTrim := strings.TrimSpace(heading)
	block := strings.Trim(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if existingNorm == "" {
		updated = headingTrim + "\n" + block + "\n"
		return updated, updated
	}

	lines := strings.Split(existingNorm, "\n")
	headingIdx := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == headingTrim {
			headingIdx = i
			break
		}
	}
	if headingIdx < 0 {
		prefix := ""
		if !strings.HasSuffix(existingNorm, "\n\n") {
			if strings.HasSuffix(existingNorm, "\n") {
				prefix = "\n"
			} else {
				prefix = "\n\n"
			}
		}
		insertedExact = prefix + headingTrim + "\n" + block + "\n"
		return existingNorm + insertedExact, insertedExact
	}

	sectionEnd := len(lines)
	for i := headingIdx + 1; i < len(lines); i++ {
		if isMarkdownHeadingLine(lines[i]) {
			sectionEnd = i
			break
		}
	}
	lastContentLine := headingIdx
	for i := sectionEnd - 1; i > headingIdx; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			lastContentLine = i
			break
		}
	}

	before := strings.Join(lines[:lastContentLine+1], "\n")
	after := ""
	if lastContentLine+1 < len(lines) {
		after = "\n" + strings.Join(lines[lastContentLine+1:], "\n")
	}
	insertedExact = "\n" + block
	updated = before + insertedExact + after
	if !strings.HasSuffix(updated, "\n") {
		updated += "\n"
	}
	return updated, insertedExact
}

func isMarkdownHeadingLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "#") {
		return false
	}
	hashes := 0
	for hashes < len(trimmed) && trimmed[hashes] == '#' {
		hashes++
	}
	return hashes >= 1 && hashes <= 6 && len(trimmed) > hashes && trimmed[hashes] == ' '
}

// ReconcileMissingSources marks unresolved runs as resolved_externally when their Inbox source no longer exists.
func (t *InboxTriager) ReconcileMissingSources(ctx context.Context) (int, error) {
	if t == nil || t.opts.Manager == nil || t.opts.Store == nil {
		return 0, nil
	}
	eff := t.opts.Manager.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return 0, nil
	}
	active, err := t.opts.Store.ListActiveRuns(ctx)
	if err != nil {
		return 0, err
	}
	reconciled := 0
	for _, run := range active {
		if strings.TrimSpace(run.SourcePath) == "" {
			continue
		}
		absPath, _, rErr := ResolveJailedPath(eff.VaultDir, run.SourcePath)
		if rErr != nil {
			continue
		}
		if _, statErr := os.Lstat(absPath); errors.Is(statErr, os.ErrNotExist) {
			run.Status = TriageStatusResolvedExternally
			if run.Reason == "" {
				run.Reason = "source_removed_from_inbox"
			}
			if uErr := t.opts.Store.UpdateRun(ctx, run); uErr != nil {
				continue
			}
			_ = t.opts.Store.MarkProcessedHash(ctx, run.SourceSHA256, run.ID)
			t.notifyUpdate(run)
			reconciled++
		}
	}
	return reconciled, nil
}

// DismissRun marks a run dismissed and prevents re-triaging the same file hash.
func (t *InboxTriager) DismissRun(ctx context.Context, id string) (TriageRun, error) {
	run, err := t.opts.Store.GetRun(ctx, id)
	if err != nil {
		return TriageRun{}, err
	}
	run.Status = TriageStatusDismissed
	if err := t.opts.Store.UpdateRun(ctx, run); err != nil {
		return run, err
	}
	_ = t.opts.Store.MarkProcessedHash(ctx, run.SourceSHA256, run.ID)
	t.notifyUpdate(run)
	return run, nil
}

// RetryRun re-runs Stage 0-2 triage for an existing Inbox note and replaces the prior run.
func (t *InboxTriager) RetryRun(ctx context.Context, id string) (TriageRun, error) {
	oldRun, err := t.opts.Store.GetRun(ctx, id)
	if err != nil {
		return TriageRun{}, err
	}
	if oldRun.Status == TriageStatusApplied {
		return TriageRun{}, errors.New("cannot retry an already applied run; undo it first")
	}
	eff := t.opts.Manager.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return TriageRun{}, ErrVaultNotConfigured
	}
	absPath, normRel, err := ResolveJailedPath(eff.VaultDir, oldRun.SourcePath)
	if err != nil {
		return TriageRun{}, err
	}
	info, err := os.Lstat(absPath)
	if err != nil || info.IsDir() {
		return TriageRun{}, fmt.Errorf("source note %q no longer exists in Inbox", oldRun.SourcePath)
	}
	rawBytes, err := os.ReadFile(absPath)
	if err != nil {
		return TriageRun{}, err
	}
	ext := strings.ToLower(filepath.Ext(normRel))
	if isInboxMarkdownExt(ext) {
		parsed := ParseInboxMarkdown(normRel, string(rawBytes))
		if IsEffectivelyEmptyMarkdown(parsed) {
			return TriageRun{}, errors.New("note is still empty; add content before retrying")
		}
		if parsed.TriageDirective == "hold" || parsed.TriageDirective == "done" {
			return TriageRun{}, fmt.Errorf("note has triage directive %q", parsed.TriageDirective)
		}
	}

	shaHex := sha256HexBytes(rawBytes)
	_ = t.opts.Store.DeleteProcessedHash(ctx, oldRun.SourceSHA256)
	_ = t.opts.Store.DeleteProcessedHash(ctx, shaHex)
	_ = t.opts.Store.DeleteRun(ctx, oldRun.ID)

	newRun, created := t.processQueuedItem(ctx, eff, InboxQueueItem{
		SourcePath: normRel,
		MtimeNs:    info.ModTime().UnixNano(),
		Size:       info.Size(),
		SHA256:     shaHex,
	})
	if !created {
		return TriageRun{}, errors.New("note did not produce a triage run")
	}
	return newRun, nil
}

// PruneEmptyUntitled deletes stale empty Untitled*.md notes left in Inbox past EmptyUntitledDeleteMinutes.
func (t *InboxTriager) PruneEmptyUntitled(ctx context.Context) (int, error) {
	if t == nil || t.opts.Manager == nil || t.opts.Store == nil {
		return 0, nil
	}
	eff := t.opts.Manager.EffectiveConfig()
	if !eff.Enabled || !eff.Inbox.Enabled || eff.ReadOnly || eff.VaultDir == "" || eff.InboxDir == "" {
		return 0, nil
	}
	ttlMinutes := eff.Inbox.EffectiveEmptyUntitledDeleteMinutes()
	if ttlMinutes <= 0 {
		return 0, nil
	}
	info, err := os.Stat(eff.InboxDir)
	if err != nil || !info.IsDir() {
		return 0, nil
	}

	cutoff := t.opts.Now().Add(-time.Duration(ttlMinutes) * time.Minute)
	deleted := 0
	walkErr := filepath.WalkDir(eff.InboxDir, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		if d.IsDir() {
			if p != eff.InboxDir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || isIgnoredInboxFilename(d.Name()) || !IsUntitledNoteFilename(d.Name()) {
			return nil
		}
		fi, iErr := d.Info()
		if iErr != nil || fi.ModTime().After(cutoff) {
			return nil
		}
		rel, rErr := filepath.Rel(eff.VaultDir, p)
		if rErr != nil {
			return nil
		}
		normRel, nErr := NormalizeRelPath(filepath.ToSlash(rel))
		if nErr != nil {
			return nil
		}
		rawBytes, readErr := os.ReadFile(p)
		if readErr != nil {
			return nil
		}
		if !IsEffectivelyEmptyMarkdown(ParseInboxMarkdown(normRel, string(rawBytes))) {
			return nil
		}
		t.markSelfWrite(normRel, t.opts.Now())
		_ = t.opts.Store.DeleteQueue(ctx, normRel)
		if _, dErr := t.opts.Manager.DeleteFile(ctx, normRel); dErr == nil {
			deleted++
		}
		return nil
	})
	return deleted, walkErr
}

// ListRuns returns recent triage runs and current queue depth.
func (t *InboxTriager) ListRuns(ctx context.Context, statusFilter string, limit int) ([]TriageRun, int, error) {
	if t == nil || t.opts.Store == nil {
		return []TriageRun{}, 0, nil
	}
	_, _ = t.ReconcileMissingSources(ctx)
	runs, err := t.opts.Store.ListRuns(ctx, statusFilter, limit)
	if err != nil {
		return nil, 0, err
	}
	qCount, _ := t.opts.Store.QueueCount(ctx)
	return runs, qCount, nil
}

// GetRun retrieves one triage run by ID.
func (t *InboxTriager) GetRun(ctx context.Context, id string) (TriageRun, error) {
	if t == nil || t.opts.Store == nil {
		return TriageRun{}, errors.New("inbox triager is not configured")
	}
	return t.opts.Store.GetRun(ctx, id)
}

func (t *InboxTriager) hasSiblingOrReferencingMarkdown(eff EffectiveVaultConfig, audioRel string) bool {
	base := filepath.Base(audioRel)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	for _, ext := range []string{".md", ".mdx"} {
		siblingRel := filepath.ToSlash(filepath.Join(filepath.Dir(audioRel), stem+ext))
		if abs, _, err := ResolveJailedPath(eff.VaultDir, siblingRel); err == nil {
			if _, sErr := os.Stat(abs); sErr == nil {
				return true
			}
		}
	}
	entries, err := ListFiles(eff.VaultDir, eff.Inbox.InboxSubpath, 200)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !isInboxMarkdownExt(filepath.Ext(e.Path)) {
			continue
		}
		if _, body, _, rErr := ReadFile(eff.VaultDir, e.Path, 128*1024); rErr == nil {
			if strings.Contains(body, base) {
				return true
			}
		}
	}
	return false
}

func (t *InboxTriager) markSelfWrite(relPath string, now time.Time) {
	if strings.TrimSpace(relPath) == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	cutoff := now.Add(-15 * time.Second)
	for k, ts := range t.recentSelfWrites {
		if ts.Before(cutoff) {
			delete(t.recentSelfWrites, k)
		}
	}
	t.recentSelfWrites[relPath] = now.Add(5 * time.Second)
}

func (t *InboxTriager) isRecentSelfWrite(relPath string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	exp, ok := t.recentSelfWrites[relPath]
	if !ok {
		return false
	}
	if now.After(exp) {
		delete(t.recentSelfWrites, relPath)
		return false
	}
	return true
}

func (t *InboxTriager) notifyUpdate(run TriageRun) {
	if t.opts.OnTriageUpdate != nil {
		t.opts.OnTriageUpdate(run)
	}
}

func (t *InboxTriager) logf(format string, args ...any) {
	if t.opts.Logf != nil {
		t.opts.Logf(format, args...)
	}
}

func newTriageRunID() string {
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	return "tr-" + time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(rnd[:])
}

func sha256HexBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func isIgnoredInboxFilename(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return strings.HasPrefix(lower, ".") ||
		strings.Contains(lower, "sync-conflict") ||
		strings.HasSuffix(lower, ".tmp") ||
		strings.HasSuffix(lower, ".swp") ||
		strings.HasSuffix(lower, ".swo") ||
		strings.HasSuffix(lower, "~")
}

func isInboxMarkdownExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".md", ".mdx":
		return true
	default:
		return false
	}
}

func isInboxAudioExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".m4a", ".mp3", ".wav", ".ogg", ".webm":
		return true
	default:
		return false
	}
}

func isInboxImageExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".webp", ".heic":
		return true
	default:
		return false
	}
}

func cmpOr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
