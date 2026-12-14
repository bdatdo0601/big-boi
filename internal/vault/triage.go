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
	"strconv"
	"strings"
	"sync"
	"time"
)

const sseKeepaliveInterval = 25 * time.Second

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

// InboxTriager orchestrates quiet debouncing, Stage 0-3 classification/extraction, and Fleet SSE streaming.
type InboxTriager struct {
	opts TriageOptions

	mu               sync.Mutex
	recentSelfWrites map[string]time.Time
	streamSubs       map[uint64]chan struct{}
	nextSubID        uint64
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
		streamSubs:       make(map[uint64]chan struct{}),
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
		return t.createEscalatedRun(ctx, eff, normRel, shaHex, "untranscribed_audio", string(rawBytes), nil, JevRouteDecision{
			Intent:     "unclear",
			ActionMode: "needs_assistant",
			Source:     "audio_grace_expired",
		}), true
	}
	if isInboxImageExt(ext) {
		return t.createEscalatedRun(ctx, eff, normRel, shaHex, "image_needs_review", "", nil, JevRouteDecision{
			Intent:     "unclear",
			ActionMode: "needs_assistant",
			Source:     "image_attachment",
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
	switch {
	case parsed.ExplicitRoute != "":
		decision = JevRouteDecision{
			Intent:      parsed.ExplicitRoute,
			ActionMode:  "auto_file",
			Confidence:  1.0,
			Source:      "frontmatter",
			MappedRoute: parsed.ExplicitRoute,
		}
	case parsed.BareURL != "":
		decision = JevRouteDecision{
			Intent:      "reference_url",
			ActionMode:  "auto_file",
			Confidence:  0.98,
			Source:      "bare_url",
			MappedRoute: RouteReference,
		}
	default:
		if strings.TrimSpace(t.opts.OpenRouterAPIKey) == "" {
			return t.createEscalatedRun(ctx, eff, normRel, shaHex, "no_openrouter_key", parsed.Excerpt, nil, JevRouteDecision{
				Intent:     "unclear",
				ActionMode: "needs_assistant",
				Source:     "unconfigured",
			}), true
		}
		jevModel := cmpOr(eff.Inbox.JevModel, t.opts.DefaultJevModel, defaultInboxJevModel)
		dec, jErr := ClassifyInboxWithJev(ctx, t.opts.HTTPClient, t.opts.OpenRouterAPIKey, t.opts.OpenRouterBaseURL, jevModel, parsed)
		if jErr != nil {
			return t.createEscalatedRun(ctx, eff, normRel, shaHex, "jev_error: "+jErr.Error(), parsed.Excerpt, nil, JevRouteDecision{
				Intent:     "unclear",
				ActionMode: "needs_assistant",
				Source:     "jev_error",
			}), true
		}
		decision = dec
	}

	jevRaw, _ := json.Marshal(decision)
	route := decision.MappedRoute

	// Check escalation gates before Stage 2 extraction.
	if route == "" ||
		decision.Intent == "multi_item" ||
		decision.Intent == "unclear" ||
		decision.ActionMode == "needs_assistant" ||
		decision.Confidence < eff.Inbox.ReviewThreshold ||
		(route == RouteTodo && decision.HasSchedule) {
		reason := "ambiguous_or_low_confidence"
		if route == RouteTodo && decision.HasSchedule {
			reason = "scheduled_reminder"
		} else if decision.Intent == "multi_item" {
			reason = "multi_item"
		} else if decision.ActionMode == "needs_assistant" {
			reason = "assistant_requested"
		}
		return t.createEscalatedRun(ctx, eff, normRel, shaHex, reason, parsed.Excerpt, jevRaw, decision), true
	}

	routeCfg, ok := RouteConfigFor(eff.Inbox, route)
	if !ok || !routeCfg.IsEnabled() {
		return t.createEscalatedRun(ctx, eff, normRel, shaHex, "route_disabled", parsed.Excerpt, jevRaw, decision), true
	}
	effectiveMode := strings.ToLower(strings.TrimSpace(routeCfg.Mode))
	if effectiveMode == "" {
		effectiveMode = eff.Inbox.DefaultMode
	}
	if effectiveMode == "assistant" {
		return t.createEscalatedRun(ctx, eff, normRel, shaHex, "route_assistant_only", parsed.Excerpt, jevRaw, decision), true
	}

	// Stage 2: Fast LLM structured extraction + deterministic Go template rendering.
	extractModel := cmpOr(eff.Inbox.ExtractModel, t.opts.DefaultExtractModel, defaultInboxExtractModel)
	extracted, extractedJSON, exErr := ExtractInboxStructured(
		ctx,
		t.opts.HTTPClient,
		t.opts.OpenRouterAPIKey,
		t.opts.OpenRouterBaseURL,
		extractModel,
		route,
		decision.MediaKind,
		parsed,
		eff.Inbox.CustomInstructions,
		routeCfg.PromptHint,
	)
	if exErr != nil {
		return t.createEscalatedRun(ctx, eff, normRel, shaHex, "extract_error: "+exErr.Error(), parsed.Excerpt, jevRaw, decision), true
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
		return t.createEscalatedRun(ctx, eff, normRel, shaHex, "render_error: "+rErr.Error(), parsed.Excerpt, jevRaw, decision), true
	}
	if rendered.NeedsEscalation {
		return t.createEscalatedRun(ctx, eff, normRel, shaHex, rendered.EscalationReason, parsed.Excerpt, jevRaw, decision), true
	}

	run := TriageRun{
		ID:             newTriageRunID(),
		SourcePath:     normRel,
		SourceSHA256:   shaHex,
		Status:         TriageStatusPendingReview,
		Route:          route,
		ActionMode:     decision.ActionMode,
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
		t.emitStreamEvent(ctx, TriageBusEvent{
			Type:        "bigboi.vault.inbox.filed",
			Severity:    "info",
			Source:      "big-boi",
			Subject:     normRel,
			ChannelHint: eff.Inbox.AssistantChannel,
			DedupeKey:   "inbox-filed-" + run.ID,
			Title:       fmt.Sprintf("Inbox auto-filed %s", filepath.Base(normRel)),
			Summary:     fmt.Sprintf("Filed to %s (%s, %.0f%%)", run.TargetPath, run.Route, run.Confidence*100),
			Payload: map[string]any{
				"triageId":   run.ID,
				"sourcePath": run.SourcePath,
				"route":      run.Route,
				"targetPath": run.TargetPath,
				"confidence": run.Confidence,
			},
		})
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

func (t *InboxTriager) createEscalatedRun(
	ctx context.Context,
	eff EffectiveVaultConfig,
	sourceRel string,
	shaHex string,
	reason string,
	excerpt string,
	jevRaw []byte,
	decision JevRouteDecision,
) TriageRun {
	run := TriageRun{
		ID:           newTriageRunID(),
		SourcePath:   sourceRel,
		SourceSHA256: shaHex,
		Status:       TriageStatusEscalated,
		Route:        decision.MappedRoute,
		ActionMode:   decision.ActionMode,
		Confidence:   decision.Confidence,
		Reason:       reason,
		JevJSON:      string(jevRaw),
	}
	if err := t.opts.Store.CreateRun(ctx, run); err != nil {
		t.logf("create escalated run error: %v", err)
		return run
	}
	t.emitEscalationEvent(ctx, eff, run, excerpt)
	t.notifyUpdate(run)
	return run
}

func (t *InboxTriager) emitEscalationEvent(ctx context.Context, eff EffectiveVaultConfig, run TriageRun, excerpt string) {
	t.emitStreamEvent(ctx, TriageBusEvent{
		Type:        "bigboi.vault.inbox.needs_review",
		Severity:    "warn",
		Source:      "big-boi",
		Subject:     run.SourcePath,
		ChannelHint: eff.Inbox.AssistantChannel,
		DedupeKey:   "inbox-review-" + run.SourceSHA256,
		Title:       fmt.Sprintf("Inbox item needs review: %s", filepath.Base(run.SourcePath)),
		Summary:     fmt.Sprintf("Reason: %s (route=%s, confidence=%.0f%%)", run.Reason, cmpOr(run.Route, "unknown"), run.Confidence*100),
		Payload: map[string]any{
			"triageId":       run.ID,
			"sourcePath":     run.SourcePath,
			"reason":         run.Reason,
			"route":          run.Route,
			"confidence":     run.Confidence,
			"targetPath":     run.TargetPath,
			"previewContent": run.PreviewContent,
			"excerpt":        truncateInboxRunes(excerpt, 700),
		},
	})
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

// ApplyRun executes a pending_review or escalated run's rendered proposal.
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
			t.markSelfWrite(undo.TargetPath, now)
			if _, cur, _, rErr := t.opts.Manager.ReadFile(undo.TargetPath, 1024*1024); rErr == nil {
				updated := strings.TrimSuffix(cur, undo.AppendedBlock)
				if updated == cur {
					updated = strings.Replace(cur, strings.TrimSpace(undo.AppendedBlock), "", 1)
				}
				updated = strings.TrimRight(updated, "\n")
				if updated != "" {
					updated += "\n"
				}
				if updated == "" && !undo.TargetExisted {
					_, _ = t.opts.Manager.DeleteFile(ctx, undo.TargetPath)
				} else {
					_, _ = t.opts.Manager.WriteFile(ctx, undo.TargetPath, updated)
				}
			}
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

// EscalateRun marks a run escalated and emits a Fleet Assistant review event.
func (t *InboxTriager) EscalateRun(ctx context.Context, id, reason string) (TriageRun, error) {
	run, err := t.opts.Store.GetRun(ctx, id)
	if err != nil {
		return TriageRun{}, err
	}
	eff := t.opts.Manager.EffectiveConfig()
	if strings.TrimSpace(reason) != "" {
		run.Reason = strings.TrimSpace(reason)
	} else if run.Reason == "" {
		run.Reason = "manual_escalation"
	}
	run.Status = TriageStatusEscalated
	if err := t.opts.Store.UpdateRun(ctx, run); err != nil {
		return run, err
	}
	excerpt := ""
	if eff.Enabled && eff.VaultDir != "" {
		if _, body, _, rErr := t.opts.Manager.ReadFile(run.SourcePath, 4096); rErr == nil {
			excerpt = body
		}
	}
	t.emitEscalationEvent(ctx, eff, run, excerpt)
	t.notifyUpdate(run)
	return run, nil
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

// StreamHandler returns an HTTP SSE handler serving FleetBusEvent records for Fleet PluginStreamIngester.
func (t *InboxTriager) StreamHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)
		flusher.Flush()

		cursorStr := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
		if cursorStr == "" {
			cursorStr = strings.TrimSpace(r.URL.Query().Get("cursor"))
		}
		var cursor int64
		if cursorStr != "" {
			cursor, _ = strconv.ParseInt(cursorStr, 10, 64)
		}

		wakeCh, unsub := t.subscribeStream()
		defer unsub()

		sendBatch := func() bool {
			if t == nil || t.opts.Store == nil {
				return true
			}
			recs, nextCursor, err := t.opts.Store.ListStreamEventsAfter(r.Context(), cursor, 100)
			if err != nil {
				return true
			}
			for _, rec := range recs {
				b, mErr := json.Marshal(rec.Event)
				if mErr != nil {
					continue
				}
				if _, wErr := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", rec.Seq, b); wErr != nil {
					return false
				}
			}
			if nextCursor > cursor {
				cursor = nextCursor
			}
			flusher.Flush()
			return true
		}

		if !sendBatch() {
			return
		}

		ticker := time.NewTicker(sseKeepaliveInterval)
		defer ticker.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case <-wakeCh:
				if !sendBatch() {
					return
				}
			case <-ticker.C:
				if _, wErr := fmt.Fprintf(w, ": keepalive\n\n"); wErr != nil {
					return
				}
				flusher.Flush()
				if !sendBatch() {
					return
				}
			}
		}
	})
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

func (t *InboxTriager) emitStreamEvent(ctx context.Context, ev TriageBusEvent) {
	if t == nil || t.opts.Store == nil {
		return
	}
	if _, err := t.opts.Store.AppendStreamEvent(ctx, ev); err != nil {
		t.logf("append triage stream event warning: %v", err)
		return
	}
	t.wakeStreamSubscribers()
}

func (t *InboxTriager) subscribeStream() (<-chan struct{}, func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	id := t.nextSubID
	t.nextSubID++
	ch := make(chan struct{}, 8)
	t.streamSubs[id] = ch
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			delete(t.streamSubs, id)
			close(ch)
		})
	}
}

func (t *InboxTriager) wakeStreamSubscribers() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, ch := range t.streamSubs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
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
