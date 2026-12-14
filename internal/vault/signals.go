package vault

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

// SignalEventEntity carries normalized typed correlation fields from fleet.event.v1.
type SignalEventEntity struct {
	Provider  string
	Account   string
	Repo      string
	ChannelID string
	ThreadID  string
}

// IncomingSignalEvent carries normalized Fleet bus event fields (fleet.event.v1) into SignalPipeline without import cycles.
type IncomingSignalEvent struct {
	SchemaVersion string
	Kind          string
	Type          string
	Visibility    string
	Source        string
	Actor         string
	Subject       string
	DedupeKey     string
	Title         string
	Summary       string
	Tags          []string
	OccurredAt    string
	Entity        *SignalEventEntity
	Payload       map[string]any
	CreatedAt     string
	URL           string
	Repo          string
}

// SignalPipelineOptions configures SignalPipeline.
type SignalPipelineOptions struct {
	Manager           *Manager
	Store             *SignalsStore
	OpenRouterAPIKey  string
	OpenRouterBaseURL string
	HTTPClient        *http.Client
	OnSignalUpdate    func(run SignalRun)
	OnWikiHandoff     func(ctx context.Context, cluster SignalCluster, summary string, topics []string)
	Now               func() time.Time
	Logf              func(format string, args ...any)
}

// SignalPipeline buffers Fleet events, resolves cross-channel identities, gates via Jev, and updates Auto/ notes.
type SignalPipeline struct {
	opts             SignalPipelineOptions
	mu               sync.Mutex
	recentSelfWrites map[string]time.Time
	flushMu          sync.Mutex
}

var (
	otpSignalRe = regexp.MustCompile(`(?i)\b(?:verification code|security code|one[- ]time (?:passcode|password|code)|2fa code|mfa code|otp is|login code)\b`)
	botActorRe  = regexp.MustCompile(`(?i)(?:\[bot\]|^dependabot|^renovate|^github-actions|noreply|no-reply|mailer-daemon|notifications@)`)
)

// NewSignalPipeline constructs a SignalPipeline.
func NewSignalPipeline(opts SignalPipelineOptions) *SignalPipeline {
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 8 * time.Second}
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	return &SignalPipeline{
		opts:             opts,
		recentSelfWrites: make(map[string]time.Time),
	}
}

// Run ticks periodically to flush buffered signal clusters according to BatchIntervalMinutes.
func (p *SignalPipeline) Run(ctx context.Context) error {
	if p == nil || p.opts.Store == nil || p.opts.Manager == nil {
		return nil
	}
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	lastFlush := time.Time{}
	for {
		eff := p.opts.Manager.EffectiveConfig()
		if eff.Enabled && eff.Signals.Enabled {
			interval := time.Duration(max(eff.Signals.BatchIntervalMinutes, 1)) * time.Minute
			now := p.opts.Now()
			if lastFlush.IsZero() || now.Sub(lastFlush) >= interval {
				_, _ = p.FlushNow(ctx)
				lastFlush = now
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (p *SignalPipeline) markSelfWrite(rel string, now time.Time) {
	norm, err := NormalizeRelPath(rel)
	if err != nil {
		norm = strings.Trim(strings.ReplaceAll(rel, `\`, "/"), "/")
	}
	p.mu.Lock()
	p.recentSelfWrites[norm] = now
	p.mu.Unlock()
}

// IngestFleetEvent filters, resolves identity, and buffers one Fleet bus event if eligible.
func (p *SignalPipeline) IngestFleetEvent(ctx context.Context, evt IncomingSignalEvent) (bool, string, error) {
	if p == nil || p.opts.Store == nil || p.opts.Manager == nil {
		return false, "not_configured", nil
	}
	eff := p.opts.Manager.EffectiveConfig()
	if !eff.Enabled || !eff.Signals.Enabled {
		return false, "signals_disabled", nil
	}

	evtType := strings.ToLower(strings.TrimSpace(evt.Type))
	if evtType == "" || !matchesAnyPrefix(evtType, eff.Signals.AllowedPrefixes) {
		return false, "prefix_filtered", nil
	}

	channel := signalChannelForEvent(evtType, evt.Source)
	summary := strings.TrimSpace(cmp.Or(evt.Summary, evt.Title))
	if otpSignalRe.MatchString(summary) || otpSignalRe.MatchString(evt.Title) {
		return false, "otp_filtered", nil
	}

	actorID, actorName, isOutbound, knownContact := extractParticipantFromEvent(channel, evt)
	if botActorRe.MatchString(actorID) || botActorRe.MatchString(actorName) {
		return false, "bot_filtered", nil
	}
	if isSenderMuted(eff.Signals.MutedSenders, actorID, actorName, normalizeSignalIdentifier(channel, actorID)) {
		return false, "sender_muted", nil
	}
	if actorID == "" && actorName == "" {
		return false, "missing_participant", nil
	}

	eventTS := normalizeEventTimestamp(evt.CreatedAt, p.opts.Now())
	person, err := p.opts.Store.ResolveOrCreatePerson(ctx, channel, actorID, actorName, isOutbound, knownContact, eventTS)
	if err != nil {
		return false, "person_resolve_error", err
	}
	if person.Muted {
		return false, "person_muted", nil
	}

	threadKey := extractThreadKey(channel, evt, person.ID)
	windowSec := int64(max(eff.Signals.CoalesceWindowSeconds, 15))
	tsObj, _ := time.Parse(time.RFC3339, eventTS)
	bucket := tsObj.Unix() / windowSec
	clusterKey := fmt.Sprintf("%s|%s|%d", channel, cmp.Or(person.ID, threadKey), bucket)

	dedupe := strings.TrimSpace(evt.DedupeKey)
	if dedupe == "" {
		h := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s", evtType, actorID, evt.Subject, summary, eventTS)))
		dedupe = hex.EncodeToString(h[:16])
	}

	rawPayload, _ := json.Marshal(evt.Payload)
	inserted, err := p.opts.Store.InsertSignal(ctx, SignalItem{
		DedupeKey:      dedupe,
		EventType:      evtType,
		Source:         evt.Source,
		Channel:        channel,
		ActorID:        actorID,
		ActorName:      actorName,
		PersonID:       person.ID,
		Subject:        cmp.Or(evt.Title, evt.Subject),
		ThreadKey:      threadKey,
		Summary:        summary,
		RawPayloadJSON: string(rawPayload),
		IsOutbound:     isOutbound,
		ClusterKey:     clusterKey,
		Status:         SignalStatusBuffered,
		EventTS:        eventTS,
	})
	if err != nil {
		return false, "insert_error", err
	}
	if !inserted {
		return false, "duplicate", nil
	}
	return true, "buffered", nil
}

// FlushNow drains all currently buffered clusters through Jev gating, structured extraction, and Auto/ rendering.
func (p *SignalPipeline) FlushNow(ctx context.Context) ([]SignalRun, error) {
	if p == nil || p.opts.Store == nil || p.opts.Manager == nil {
		return nil, ErrVaultNotConfigured
	}
	p.flushMu.Lock()
	defer p.flushMu.Unlock()

	eff := p.opts.Manager.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return nil, ErrVaultNotConfigured
	}
	if eff.ReadOnly {
		return nil, ErrVaultReadOnly
	}

	clusters, err := p.opts.Store.ListDueClusters(ctx, 50)
	if err != nil {
		return nil, err
	}
	if len(clusters) == 0 {
		return []SignalRun{}, nil
	}

	var runs []SignalRun
	anyApplied := false
	for _, cluster := range clusters {
		if ctx.Err() != nil {
			break
		}
		run := p.processCluster(ctx, eff, cluster)
		runs = append(runs, run)
		if run.Status == SignalRunStatusApplied {
			anyApplied = true
		}
	}

	if anyApplied {
		p.refreshAutoIndex(ctx, eff)
	}
	return runs, nil
}

func (p *SignalPipeline) processCluster(ctx context.Context, eff EffectiveVaultConfig, cluster SignalCluster) SignalRun {
	now := p.opts.Now()
	dec, jErr := ClassifySignalClusterWithJev(
		ctx,
		p.opts.HTTPClient,
		p.opts.OpenRouterAPIKey,
		p.opts.OpenRouterBaseURL,
		eff.Signals.JevModel,
		cluster,
	)
	if jErr != nil && p.opts.Logf != nil {
		p.opts.Logf("signal jev warning (cluster=%s): %v", cluster.ClusterKey, jErr)
	}
	jevJSON, _ := json.Marshal(dec)

	if dec.Action == SignalActionIgnore {
		_ = p.opts.Store.MarkClusterStatus(ctx, cluster.ClusterKey, SignalStatusIgnored)
		run, _ := p.opts.Store.SaveRun(ctx, SignalRun{
			ClusterKey: cluster.ClusterKey,
			Status:     SignalRunStatusIgnored,
			JevAction:  dec.Action,
			Confidence: dec.Confidence,
			JevJSON:    string(jevJSON),
			Summary:    "Ignored automated or low-signal cluster",
		})
		p.notifyRun(run)
		return run
	}

	ext, extJSON, eErr := ExtractSignalCluster(ctx, SignalExtractOptions{
		HTTPClient:        p.opts.HTTPClient,
		OpenRouterAPIKey:  p.opts.OpenRouterAPIKey,
		OpenRouterBaseURL: p.opts.OpenRouterBaseURL,
		ExtractModel:      eff.Signals.ExtractModel,
		LocalLLMURL:       eff.Signals.LocalLLMURL,
		LocalLLMModel:     eff.Signals.LocalLLMModel,
	}, cluster, dec.Action)
	if eErr != nil && p.opts.Logf != nil {
		p.opts.Logf("signal extract warning (cluster=%s): %v", cluster.ClusterKey, eErr)
	}

	if dec.Action == SignalActionRouteToAgentWiki {
		_ = p.opts.Store.MarkClusterStatus(ctx, cluster.ClusterKey, SignalStatusProcessed)
		if p.opts.OnWikiHandoff != nil {
			p.opts.OnWikiHandoff(ctx, cluster, ext.OneLineSummary, ext.Topics)
		}
		run, _ := p.opts.Store.SaveRun(ctx, SignalRun{
			ClusterKey:    cluster.ClusterKey,
			Status:        SignalRunStatusHandoff,
			JevAction:     dec.Action,
			Confidence:    dec.Confidence,
			JevJSON:       string(jevJSON),
			ExtractedJSON: extJSON,
			Summary:       ext.OneLineSummary,
		})
		p.notifyRun(run)
		return run
	}

	ops, personRel, dailyRel := renderSignalNoteOps(eff, p.opts.Manager, cluster, ext, now)
	var appliedOps []TriageUndoOp
	var targets []string
	seenTarget := make(map[string]struct{})
	for _, op := range ops {
		undoOp, err := executeVaultPlanOp(ctx, p.opts.Manager, eff, p.markSelfWrite, op, now)
		if err != nil {
			_ = rollbackVaultPlanOps(ctx, p.opts.Manager, p.markSelfWrite, appliedOps, now)
			run, _ := p.opts.Store.SaveRun(ctx, SignalRun{
				ClusterKey:    cluster.ClusterKey,
				Status:        SignalRunStatusError,
				JevAction:     dec.Action,
				Confidence:    dec.Confidence,
				JevJSON:       string(jevJSON),
				ExtractedJSON: extJSON,
				Summary:       ext.OneLineSummary,
				ErrorText:     err.Error(),
			})
			p.notifyRun(run)
			return run
		}
		appliedOps = append(appliedOps, undoOp)
		if _, dup := seenTarget[op.TargetPath]; !dup {
			seenTarget[op.TargetPath] = struct{}{}
			targets = append(targets, op.TargetPath)
		}
	}

	if personRel != "" && cluster.Person != nil {
		_ = p.opts.Store.UpdatePersonVaultMeta(ctx, cluster.Person.ID, personRel, ext.Company, ext.OneLineSummary)
	} else if dailyRel != "" && cluster.Person != nil && ext.Company != "" {
		_ = p.opts.Store.UpdatePersonVaultMeta(ctx, cluster.Person.ID, "", ext.Company, ext.OneLineSummary)
	}

	undoBytes, _ := json.Marshal(TriageUndoRecord{
		Kind:       "bundle",
		Operations: appliedOps,
	})
	_ = p.opts.Store.MarkClusterStatus(ctx, cluster.ClusterKey, SignalStatusProcessed)
	run, _ := p.opts.Store.SaveRun(ctx, SignalRun{
		ClusterKey:    cluster.ClusterKey,
		Status:        SignalRunStatusApplied,
		JevAction:     dec.Action,
		Confidence:    dec.Confidence,
		JevJSON:       string(jevJSON),
		ExtractedJSON: extJSON,
		Summary:       ext.OneLineSummary,
		Targets:       targets,
		UndoJSON:      string(undoBytes),
	})
	p.notifyRun(run)
	return run
}

func (p *SignalPipeline) refreshAutoIndex(ctx context.Context, eff EffectiveVaultConfig) {
	if eff.AutoDir == "" {
		return
	}
	people, _ := p.opts.Store.ListPeople(ctx, "", 100)
	dailyFiles, _ := p.opts.Manager.ListFiles(eff.Signals.DailySubpath, 100)
	idxRel := path.Join(strings.Trim(eff.Signals.AutoSubpath, "/"), "Index.md")
	now := p.opts.Now()
	p.markSelfWrite(idxRel, now)
	_, _ = p.opts.Manager.WriteFile(ctx, idxRel, renderAutoIndexMarkdown(eff, people, dailyFiles, now))
}

// UndoRun reverses all vault mutations recorded in a SignalRun's undo ledger.
func (p *SignalPipeline) UndoRun(ctx context.Context, id string) (SignalRun, error) {
	if p == nil || p.opts.Store == nil || p.opts.Manager == nil {
		return SignalRun{}, ErrVaultNotConfigured
	}
	eff := p.opts.Manager.EffectiveConfig()
	if eff.ReadOnly {
		return SignalRun{}, ErrVaultReadOnly
	}
	run, err := p.opts.Store.GetRun(ctx, id)
	if err != nil {
		return SignalRun{}, err
	}
	if run.Status != SignalRunStatusApplied {
		return run, fmt.Errorf("signal run %s is not in applied state (status=%s)", run.ID, run.Status)
	}
	var undo TriageUndoRecord
	if strings.TrimSpace(run.UndoJSON) != "" {
		if uErr := json.Unmarshal([]byte(run.UndoJSON), &undo); uErr != nil {
			return run, uErr
		}
	}
	if len(undo.Operations) > 0 {
		if rErr := rollbackVaultPlanOps(ctx, p.opts.Manager, p.markSelfWrite, undo.Operations, p.opts.Now()); rErr != nil {
			return run, rErr
		}
	}
	run.Status = SignalRunStatusUndone
	updated, err := p.opts.Store.SaveRun(ctx, run)
	if err != nil {
		return run, err
	}
	p.notifyRun(updated)
	return updated, nil
}

// MergePeople merges two person records and updates the kept person's vault note frontmatter if present.
func (p *SignalPipeline) MergePeople(ctx context.Context, keepID, mergeID string) (PersonRecord, error) {
	if p == nil || p.opts.Store == nil {
		return PersonRecord{}, errors.New("signal pipeline is not configured")
	}
	merged, err := p.opts.Store.MergePeople(ctx, keepID, mergeID)
	if err != nil {
		return PersonRecord{}, err
	}
	eff := p.opts.Manager.EffectiveConfig()
	if eff.Enabled && !eff.ReadOnly && merged.NotePath != "" {
		if _, body, _, rErr := p.opts.Manager.ReadFile(merged.NotePath, 2*1024*1024); rErr == nil {
			updated := replaceFrontmatterHeader(body, buildPersonFrontmatterFromRecord(merged, body, p.opts.Now()))
			p.markSelfWrite(merged.NotePath, p.opts.Now())
			_, _ = p.opts.Manager.WriteFile(ctx, merged.NotePath, updated)
		}
	}
	return merged, nil
}

// SyncPeopleFromVault scans Auto/People/*.md and imports manual YAML frontmatter changes into person_identities.
func (p *SignalPipeline) SyncPeopleFromVault(ctx context.Context) (int, error) {
	if p == nil || p.opts.Store == nil || p.opts.Manager == nil {
		return 0, nil
	}
	eff := p.opts.Manager.EffectiveConfig()
	if !eff.Enabled || eff.VaultDir == "" {
		return 0, nil
	}
	entries, err := p.opts.Manager.ListFiles(eff.Signals.PeopleSubpath, 500)
	if err != nil {
		return 0, err
	}
	synced := 0
	for _, entry := range entries {
		if entry.IsDir || !strings.HasSuffix(strings.ToLower(entry.Path), ".md") {
			continue
		}
		_, body, _, rErr := p.opts.Manager.ReadFile(entry.Path, 512*1024)
		if rErr != nil {
			continue
		}
		fm, ok := ParsePersonFrontmatter(entry.Path, body)
		if !ok {
			continue
		}
		if sErr := p.opts.Store.SyncPersonFromFrontmatter(ctx, entry.Path, fm); sErr == nil {
			synced++
		}
	}
	return synced, nil
}

func replaceFrontmatterHeader(body, newFrontmatter string) string {
	norm := strings.ReplaceAll(body, "\r\n", "\n")
	if strings.HasPrefix(norm, "---\n") {
		if idx := strings.Index(norm[4:], "\n---\n"); idx >= 0 {
			rest := norm[4+idx+5:]
			return newFrontmatter + strings.TrimLeft(rest, "\n")
		}
	}
	return newFrontmatter + "\n" + norm
}

func (p *SignalPipeline) notifyRun(run SignalRun) {
	if p.opts.OnSignalUpdate != nil {
		p.opts.OnSignalUpdate(run)
	}
}

func matchesAnyPrefix(val string, prefixes []string) bool {
	for _, p := range prefixes {
		clean := strings.ToLower(strings.TrimSpace(p))
		if clean != "" && strings.HasPrefix(val, clean) {
			return true
		}
	}
	return false
}

func signalChannelForEvent(evtType, source string) string {
	switch {
	case strings.HasPrefix(evtType, "bigboi.imessage."):
		return "imessage"
	case strings.HasPrefix(evtType, "bigboi.signal."):
		return "signal"
	case strings.HasPrefix(evtType, "bigboi.gmessages."):
		return "gmessages"
	case strings.HasPrefix(evtType, "bigboi.gsuite.email."):
		return "gmail"
	case strings.HasPrefix(evtType, "bigboi.gsuite.calendar."):
		return "calendar"
	case strings.HasPrefix(evtType, "bigboi.github."):
		return "github"
	case strings.HasPrefix(evtType, "slack."):
		return "slack"
	default:
		if s := strings.ToLower(strings.TrimSpace(source)); s != "" {
			return s
		}
		return "fleet"
	}
}

func extractParticipantFromEvent(channel string, evt IncomingSignalEvent) (actorID, actorName string, isOutbound, knownContact bool) {
	p := evt.Payload
	getStr := func(keys ...string) string {
		for _, k := range keys {
			if p != nil {
				if v, ok := p[k]; ok {
					if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
						return s
					}
				}
			}
		}
		return ""
	}
	getBool := func(keys ...string) bool {
		for _, k := range keys {
			if p != nil {
				if b, ok := p[k].(bool); ok {
					return b
				}
			}
		}
		return false
	}

	switch channel {
	case "gmail":
		rawFrom := cmp.Or(getStr("from", "sender"), evt.Actor)
		if addr, err := mail.ParseAddress(rawFrom); err == nil {
			actorID = strings.ToLower(strings.TrimSpace(addr.Address))
			actorName = strings.TrimSpace(addr.Name)
		} else {
			actorID = rawFrom
			actorName = getStr("sender_name", "author_name")
		}
		isOutbound = getBool("is_outbound", "sent")
	case "calendar":
		knownContact = true
		isOutbound = true
		if p != nil {
			if rawAtt, ok := p["attendees"].([]any); ok {
				for _, item := range rawAtt {
					switch v := item.(type) {
					case string:
						if strings.TrimSpace(v) != "" {
							actorID = strings.TrimSpace(v)
						}
					case map[string]any:
						if self, _ := v["self"].(bool); self {
							continue
						}
						em := strings.TrimSpace(fmt.Sprint(v["email"]))
						dn := strings.TrimSpace(fmt.Sprint(v["displayName"]))
						if em != "" && em != "<nil>" {
							actorID = em
							if dn != "" && dn != "<nil>" {
								actorName = dn
							}
						}
					}
					if actorID != "" {
						break
					}
				}
			}
		}
		if actorID == "" {
			actorID = cmp.Or(getStr("organizer", "email"), evt.Actor)
		}
		if actorName == "" {
			actorName = cmp.Or(getStr("organizer_name"), actorID)
		}
	case "imessage", "signal", "gmessages":
		isOutbound = getBool("is_from_me", "is_outbound", "from_me")
		entityCh := ""
		if evt.Entity != nil {
			entityCh = strings.TrimSpace(evt.Entity.ChannelID)
		}
		actorID = cmp.Or(getStr("peer", "contact_id", "sender", "handle", "phone", "chat_id"), entityCh, evt.Actor, evt.Subject)
		actorName = cmp.Or(getStr("author_name", "sender_name", "display_name", "contact_name"), actorID)
		if getBool("known_contact") {
			knownContact = true
		}
	case "slack":
		actorID = cmp.Or(getStr("user_id", "user", "actor"), evt.Actor)
		actorName = cmp.Or(getStr("user_name", "display_name", "real_name", "author_name"), actorID)
		isOutbound = getBool("is_outbound")
	case "github":
		actorID = cmp.Or(evt.Actor, getStr("actor", "author", "login"))
		actorName = cmp.Or(getStr("author_name", "actor_name"), actorID)
	default:
		actorID = cmp.Or(evt.Actor, getStr("actor", "sender"))
		actorName = cmp.Or(getStr("actor_name", "sender_name"), actorID)
	}
	return strings.TrimSpace(actorID), strings.TrimSpace(actorName), isOutbound, knownContact
}

func extractThreadKey(channel string, evt IncomingSignalEvent, personID string) string {
	if evt.Payload != nil {
		for _, k := range []string{"thread_id", "chat_id", "channel_id", "repo"} {
			if v, ok := evt.Payload[k]; ok {
				if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
					return s
				}
			}
		}
	}
	if evt.Entity != nil {
		if s := cmp.Or(strings.TrimSpace(evt.Entity.ThreadID), strings.TrimSpace(evt.Entity.ChannelID), strings.TrimSpace(evt.Entity.Repo)); s != "" {
			return s
		}
	}
	return cmp.Or(strings.TrimSpace(personID), strings.TrimSpace(evt.Subject), channel)
}

func isSenderMuted(muted []string, candidates ...string) bool {
	for _, m := range muted {
		cleanM := strings.ToLower(strings.TrimSpace(m))
		if cleanM == "" {
			continue
		}
		for _, c := range candidates {
			if cleanC := strings.ToLower(strings.TrimSpace(c)); cleanC != "" && cleanC == cleanM {
				return true
			}
		}
	}
	return false
}

func normalizeEventTimestamp(raw string, fallback time.Time) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" {
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
			if ts, err := time.Parse(layout, trimmed); err == nil {
				return ts.UTC().Format(time.RFC3339)
			}
		}
	}
	return fallback.UTC().Format(time.RFC3339)
}

// Store returns the underlying SignalsStore.
func (p *SignalPipeline) Store() *SignalsStore {
	if p == nil {
		return nil
	}
	return p.opts.Store
}

// Stats returns aggregate signal, person, and run counts.
func (p *SignalPipeline) Stats(ctx context.Context) (SignalsStats, error) {
	if p == nil || p.opts.Store == nil {
		return SignalsStats{}, nil
	}
	return p.opts.Store.Stats(ctx)
}

// ListRuns returns recent signal runs filtered by optional status.
func (p *SignalPipeline) ListRuns(ctx context.Context, status string, limit int) ([]SignalRun, error) {
	if p == nil || p.opts.Store == nil {
		return []SignalRun{}, nil
	}
	return p.opts.Store.ListRuns(ctx, status, limit)
}

// ListPeople returns resolved people matching optional query.
func (p *SignalPipeline) ListPeople(ctx context.Context, query string, limit int) ([]PersonRecord, error) {
	if p == nil || p.opts.Store == nil {
		return []PersonRecord{}, nil
	}
	return p.opts.Store.ListPeople(ctx, query, limit)
}

// SetPersonMuted updates a person's muted flag.
func (p *SignalPipeline) SetPersonMuted(ctx context.Context, id string, muted bool) (PersonRecord, error) {
	if p == nil || p.opts.Store == nil {
		return PersonRecord{}, errors.New("signal pipeline is not configured")
	}
	return p.opts.Store.SetPersonMuted(ctx, id, muted)
}

// SanitizeNoteFilename normalizes a title into a safe vault Markdown filename stem.
func SanitizeNoteFilename(raw string) string {
	return sanitizeObsidianFilename(raw)
}
