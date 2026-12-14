package server

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/ingest"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/store"
	"github.com/bdatdo0601/big-boi/internal/vault"
)

func registerEventRoutes(mux *http.ServeMux, d *serverDeps) {
	mux.HandleFunc("POST /internal/fleet-events", d.requireLocalOrAuth(d.requireJSONPost(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body"})
			return
		}
		var env fleetStreamWebhookEnvelope
		if err := json.Unmarshal(bodyBytes, &env); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if op := strings.ToLower(strings.TrimSpace(env.Op)); op == "upsert" || op == "delete" {
			handleStreamWebhookEnvelope(w, r, d.cfg, d.broker, d.schedulePublish, d.scheduleLiveEventsSync, env, op)
			return
		}

		var raw publish.RawFleetBusEvent
		if err := json.Unmarshal(bodyBytes, &raw); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if d.cfg.SignalPipeline != nil {
			var entity *vault.SignalEventEntity
			if raw.Entity != nil {
				entity = &vault.SignalEventEntity{
					Provider:  raw.Entity.Provider,
					Account:   raw.Entity.Account,
					Repo:      raw.Entity.Repo,
					ChannelID: raw.Entity.ChannelID,
					ThreadID:  raw.Entity.ThreadID,
				}
			}
			_, _, _ = d.cfg.SignalPipeline.IngestFleetEvent(r.Context(), vault.IncomingSignalEvent{
				SchemaVersion: raw.SchemaVersion,
				Kind:          raw.Kind,
				Type:          raw.Type,
				Visibility:    raw.EffectiveVisibility(),
				Source:        raw.Source,
				Actor:         raw.Actor,
				Subject:       raw.Subject,
				DedupeKey:     raw.DedupeKey,
				Title:         raw.Title,
				Summary:       raw.Summary,
				Tags:          raw.EffectiveTags(),
				OccurredAt:    raw.OccurredAt,
				Entity:        entity,
				Payload:       raw.Payload,
				CreatedAt:     raw.CreatedAt,
				URL:           raw.URL,
				Repo:          raw.EffectiveRepo(),
			})
		}
		rules, err := d.cfg.Repo.ListEventRules(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		eval := publish.EvaluateFleetEvent(raw, rules)
		if eval.Event == nil || eval.Action == model.EventRuleActionIgnore {
			writeJSON(w, http.StatusOK, map[string]any{
				"projected": false,
				"action":    eval.Action,
				"ruleId":    eval.RuleID,
			})
			return
		}
		if canonicalTS, ok := ingest.ResolveCanonicalSocialTimestamp(eval.Event.Source, eval.Event.RawType, eval.Event.URL); ok {
			eval.Event.Timestamp = canonicalTS
		}
		saved, err := d.cfg.Repo.UpsertEvent(r.Context(), *eval.Event)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		promotedPostID := saved.PromotedPostID
		if eval.PromoteToThought {
			if promotedPost, updatedEvt, pErr := promoteEventToThought(r.Context(), d.cfg.Repo, d.broker, d.cfg.SocialMediaEnricher, saved); pErr == nil {
				saved = updatedEvt
				promotedPostID = promotedPost.ID
			} else {
				log.Printf("auto-promote thought for event %s warning: %v", saved.ID, pErr)
			}
		}
		b, _ := json.Marshal(saved)
		d.broker.Publish("event.projected", string(b))
		livePublished := false
		if saved.Public {
			livePublished = publishLivePublicEvent(r.Context(), d.cfg.PublishConfig.AppSync, saved)
			d.scheduleLiveEventsSync()
		}
		if raw.Type != "bigboi.public.published" && (saved.Public || promotedPostID != "") {
			d.schedulePublish("event.public_ingested")
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"projected":      saved.Public,
			"public":         saved.Public,
			"action":         eval.Action,
			"ruleId":         eval.RuleID,
			"id":             saved.ID,
			"promotedPostId": promotedPostID,
			"livePublished":  livePublished,
		})
	})))

	mux.HandleFunc("GET /api/events/public-preview", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		evts, err := d.cfg.Repo.ListEvents(r.Context(), true)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		out := make([]model.PublicEvent, 0, len(evts))
		for _, e := range evts {
			if pe := model.ToPublicEvent(e); pe != nil {
				out = append(out, *pe)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"events": out})
	}))

	mux.HandleFunc("GET /api/events", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		evts, err := d.cfg.Repo.ListEvents(r.Context(), false)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		publicFilter := strings.TrimSpace(r.URL.Query().Get("public"))
		filtered := make([]model.Event, 0, len(evts))
		for _, e := range evts {
			switch publicFilter {
			case "true":
				if !e.Public {
					continue
				}
			case "false":
				if e.Public {
					continue
				}
			}
			filtered = append(filtered, e)
		}
		writeJSON(w, http.StatusOK, map[string]any{"events": filtered})
	}))

	mux.HandleFunc("PATCH /api/events/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		existing, err := d.cfg.Repo.GetEvent(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "event not found"})
			return
		}
		wasPublic := existing.Public
		var patch struct {
			Public     *bool    `json:"public"`
			Title      *string  `json:"title"`
			Summary    *string  `json:"summary"`
			Kind       *string  `json:"kind"`
			Tags       []string `json:"tags"`
			RuleAction *string  `json:"ruleAction"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if patch.Public != nil {
			existing.Public = *patch.Public
			if *patch.Public && patch.RuleAction == nil {
				existing.RuleAction = model.EventRuleActionManualPublic
			} else if !*patch.Public && patch.RuleAction == nil {
				existing.RuleAction = model.EventRuleActionDismissed
			}
		}
		if patch.Title != nil {
			existing.Title = strings.TrimSpace(*patch.Title)
		}
		if patch.Summary != nil {
			existing.Summary = strings.TrimSpace(*patch.Summary)
		}
		if patch.Kind != nil {
			existing.Kind = strings.TrimSpace(*patch.Kind)
		}
		if patch.Tags != nil {
			existing.Tags = patch.Tags
		}
		if patch.RuleAction != nil {
			existing.RuleAction = strings.TrimSpace(*patch.RuleAction)
		}
		saved, err := d.cfg.Repo.UpsertEvent(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(saved)
		d.broker.Publish("event.projected", string(b))
		livePublished := false
		if saved.Public {
			livePublished = publishLivePublicEvent(r.Context(), d.cfg.PublishConfig.AppSync, saved)
			d.scheduleLiveEventsSync()
		} else if wasPublic {
			publishLivePublicEventRemoved(r.Context(), d.cfg.PublishConfig.AppSync, saved.ID)
			d.scheduleLiveEventsSync()
		}
		if wasPublic || saved.Public {
			d.schedulePublish("event.updated")
		}
		writeJSON(w, http.StatusOK, map[string]any{"event": saved, "livePublished": livePublished})
	}))

	mux.HandleFunc("DELETE /api/events/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		existing, _ := d.cfg.Repo.GetEvent(r.Context(), id)
		if err := d.cfg.Repo.DeleteEvent(r.Context(), id); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		d.broker.Publish("event.deleted", id)
		if existing != nil && existing.Public {
			publishLivePublicEventRemoved(r.Context(), d.cfg.PublishConfig.AppSync, id)
			d.scheduleLiveEventsSync()
			d.schedulePublish("event.deleted")
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
	}))

	mux.HandleFunc("POST /api/events/{id}/promote-thought", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := d.cfg.Repo.GetEvent(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "event not found"})
			return
		}
		post, updatedEvt, err := promoteEventToThought(r.Context(), d.cfg.Repo, d.broker, d.cfg.SocialMediaEnricher, *existing)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		d.schedulePublish("event.promoted_thought")
		writeJSON(w, http.StatusOK, map[string]any{
			"post":  post.ToStudioPost(),
			"event": updatedEvt,
		})
	}))

	mux.HandleFunc("GET /api/event-rules", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		rules, err := d.cfg.Repo.ListEventRules(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
	}))

	mux.HandleFunc("POST /api/event-rules", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var rule model.EventRule
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&rule); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := validateEventRuleInput(&rule); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if rule.ID == "" {
			rule.ID = "rule-" + randHex(6)
		}
		saved, err := d.cfg.Repo.UpsertEventRule(r.Context(), rule)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		resp := map[string]any{"rule": saved}
		if r.URL.Query().Get("reapply") == "true" {
			summary, rErr := reapplyEventRules(r.Context(), d.cfg.Repo, d.broker, d.cfg.PublishConfig.AppSync, d.cfg.SocialMediaEnricher)
			if rErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": rErr.Error()})
				return
			}
			if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 {
				d.scheduleLiveEventsSync()
			}
			if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 || summary.ThoughtsPromoted > 0 {
				d.schedulePublish("event_rules.reapplied")
			}
			resp["reapply"] = summary
			resp["events"] = summary.Events
			resp["rules"] = summary.Rules
			resp["publicEvents"] = summary.PublicEvents
		}
		writeJSON(w, http.StatusCreated, resp)
	}))

	mux.HandleFunc("POST /api/event-rules/reapply", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		summary, err := reapplyEventRules(r.Context(), d.cfg.Repo, d.broker, d.cfg.PublishConfig.AppSync, d.cfg.SocialMediaEnricher)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 {
			d.scheduleLiveEventsSync()
		}
		if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 || summary.ThoughtsPromoted > 0 {
			d.schedulePublish("event_rules.reapplied")
		}
		writeJSON(w, http.StatusOK, summary)
	}))

	mux.HandleFunc("PATCH /api/event-rules/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		rules, err := d.cfg.Repo.ListEventRules(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		var base model.EventRule
		found := false
		for _, existing := range rules {
			if existing.ID == id {
				base = existing
				found = true
				break
			}
		}
		if !found {
			base = model.EventRule{ID: id, Enabled: true}
		}
		var patch struct {
			Name             *string  `json:"name"`
			Enabled          *bool    `json:"enabled"`
			MatchMode        *string  `json:"matchMode"`
			Source           *string  `json:"source"`
			TypePattern      *string  `json:"typePattern"`
			Repo             *string  `json:"repo"`
			TitlePattern     *string  `json:"titlePattern"`
			Action           *string  `json:"action"`
			AllowPrivate     *bool    `json:"allowPrivate"`
			PublicKind       *string  `json:"publicKind"`
			PromoteToThought *bool    `json:"promoteToThought"`
			Priority         *int     `json:"priority"`
			Tags             []string `json:"tags"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if patch.Name != nil {
			base.Name = *patch.Name
		}
		if patch.Enabled != nil {
			base.Enabled = *patch.Enabled
		}
		if patch.MatchMode != nil {
			base.MatchMode = *patch.MatchMode
		}
		if patch.Source != nil {
			base.Source = *patch.Source
		}
		if patch.TypePattern != nil {
			base.TypePattern = *patch.TypePattern
		}
		if patch.Repo != nil {
			base.Repo = *patch.Repo
		}
		if patch.TitlePattern != nil {
			base.TitlePattern = *patch.TitlePattern
		}
		if patch.Action != nil {
			base.Action = *patch.Action
		}
		if patch.AllowPrivate != nil {
			base.AllowPrivate = *patch.AllowPrivate
		}
		if patch.PublicKind != nil {
			base.PublicKind = *patch.PublicKind
		}
		if patch.PromoteToThought != nil {
			base.PromoteToThought = *patch.PromoteToThought
		}
		if patch.Priority != nil {
			base.Priority = *patch.Priority
		}
		if patch.Tags != nil {
			base.Tags = patch.Tags
		}
		if err := validateEventRuleInput(&base); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		saved, err := d.cfg.Repo.UpsertEventRule(r.Context(), base)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		resp := map[string]any{"rule": saved}
		if r.URL.Query().Get("reapply") == "true" {
			summary, rErr := reapplyEventRules(r.Context(), d.cfg.Repo, d.broker, d.cfg.PublishConfig.AppSync, d.cfg.SocialMediaEnricher)
			if rErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": rErr.Error()})
				return
			}
			if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 {
				d.scheduleLiveEventsSync()
			}
			if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 || summary.ThoughtsPromoted > 0 {
				d.schedulePublish("event_rules.reapplied")
			}
			resp["reapply"] = summary
			resp["events"] = summary.Events
			resp["rules"] = summary.Rules
			resp["publicEvents"] = summary.PublicEvents
		}
		writeJSON(w, http.StatusOK, resp)
	}))

	mux.HandleFunc("DELETE /api/event-rules/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := d.cfg.Repo.DeleteEventRule(r.Context(), id); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		resp := map[string]any{"deleted": true, "id": id}
		if r.URL.Query().Get("reapply") == "true" {
			summary, rErr := reapplyEventRules(r.Context(), d.cfg.Repo, d.broker, d.cfg.PublishConfig.AppSync, d.cfg.SocialMediaEnricher)
			if rErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": rErr.Error()})
				return
			}
			if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 {
				d.scheduleLiveEventsSync()
			}
			if summary.Promoted > 0 || summary.Demoted > 0 || summary.Deleted > 0 || summary.ThoughtsPromoted > 0 {
				d.schedulePublish("event_rules.reapplied")
			}
			resp["reapply"] = summary
			resp["events"] = summary.Events
			resp["rules"] = summary.Rules
			resp["publicEvents"] = summary.PublicEvents
		}
		writeJSON(w, http.StatusOK, resp)
	}))
}

type reapplySummary struct {
	Evaluated        int                 `json:"evaluated"`
	Promoted         int                 `json:"promoted"`
	Demoted          int                 `json:"demoted"`
	Deleted          int                 `json:"deleted"`
	Unchanged        int                 `json:"unchanged"`
	ThoughtsPromoted int                 `json:"thoughtsPromoted"`
	Events           []model.Event       `json:"events"`
	Rules            []model.EventRule   `json:"rules"`
	PublicEvents     []model.PublicEvent `json:"publicEvents"`
}

type eventMutationOp struct {
	deleteID string
	upsert   *model.Event
}

func reapplyEventRules(ctx context.Context, repo *store.Repository, broker *SSEBroker, appSync publish.AppSyncPublisher, enricher *ingest.SocialMediaEnricher) (reapplySummary, error) {
	var (
		evts     []model.Event
		rules    []model.EventRule
		evtsErr  error
		rulesErr error
		fetchWG  sync.WaitGroup
	)
	fetchWG.Add(2)
	go func() {
		defer fetchWG.Done()
		evts, evtsErr = repo.ListEvents(ctx, false)
	}()
	go func() {
		defer fetchWG.Done()
		rules, rulesErr = repo.ListEventRules(ctx)
	}()
	fetchWG.Wait()
	if evtsErr != nil {
		return reapplySummary{}, evtsErr
	}
	if rulesErr != nil {
		return reapplySummary{}, rulesErr
	}
	if rules == nil {
		rules = []model.EventRule{}
	}

	compiled := publish.CompileEventRules(rules)
	summary := reapplySummary{
		Events:       make([]model.Event, 0, len(evts)),
		Rules:        rules,
		PublicEvents: make([]model.PublicEvent, 0),
	}
	ops := make([]eventMutationOp, 0, len(evts))
	promotedEvents := make([]model.Event, 0)
	removedPublicIDs := make([]string, 0)
	type thoughtCandidate struct {
		summaryIdx int
		evt        model.Event
	}
	thoughtCandidates := make([]thoughtCandidate, 0)
	changed := false

	for _, ev := range evts {
		summary.Evaluated++
		eval := compiled.Reevaluate(ev)
		if eval.Action == model.EventRuleActionIgnore || eval.Event == nil {
			ops = append(ops, eventMutationOp{deleteID: ev.ID})
			if ev.Public {
				removedPublicIDs = append(removedPublicIDs, ev.ID)
			}
			summary.Deleted++
			changed = true
			continue
		}
		nextEvt := *eval.Event
		if ev.Public == nextEvt.Public &&
			ev.RuleAction == nextEvt.RuleAction &&
			ev.RuleID == nextEvt.RuleID &&
			ev.Kind == nextEvt.Kind {
			summary.Unchanged++
			idx := len(summary.Events)
			summary.Events = append(summary.Events, ev)
			if pe := model.ToPublicEvent(ev); pe != nil {
				summary.PublicEvents = append(summary.PublicEvents, *pe)
			}
			if eval.PromoteToThought && ev.PromotedPostID == "" {
				thoughtCandidates = append(thoughtCandidates, thoughtCandidate{summaryIdx: idx, evt: ev})
			}
			continue
		}
		if !ev.Public && nextEvt.Public {
			summary.Promoted++
			promotedEvents = append(promotedEvents, nextEvt)
		} else if ev.Public && !nextEvt.Public {
			summary.Demoted++
			removedPublicIDs = append(removedPublicIDs, ev.ID)
		}
		evtCopy := nextEvt
		ops = append(ops, eventMutationOp{upsert: &evtCopy})
		idx := len(summary.Events)
		summary.Events = append(summary.Events, nextEvt)
		if pe := model.ToPublicEvent(nextEvt); pe != nil {
			summary.PublicEvents = append(summary.PublicEvents, *pe)
		}
		if eval.PromoteToThought && nextEvt.PromotedPostID == "" {
			thoughtCandidates = append(thoughtCandidates, thoughtCandidate{summaryIdx: idx, evt: nextEvt})
		}
		changed = true
	}

	if err := applyEventMutationOps(ctx, repo, ops); err != nil {
		return summary, err
	}
	for _, cand := range thoughtCandidates {
		if _, updatedEvt, pErr := promoteEventToThought(ctx, repo, broker, enricher, cand.evt); pErr == nil {
			summary.Events[cand.summaryIdx] = updatedEvt
			summary.ThoughtsPromoted++
			changed = true
		}
	}
	if appSync != nil && len(promotedEvents) > 0 {
		go publishLivePublicEventsAsync(appSync, promotedEvents)
	}
	if appSync != nil && len(removedPublicIDs) > 0 {
		go publishLivePublicEventRemovalsAsync(appSync, removedPublicIDs)
	}
	if changed && broker != nil {
		broker.Publish("event.projected", "{}")
	}
	return summary, nil
}

func promoteEventToThought(ctx context.Context, repo *store.Repository, broker *SSEBroker, enricher *ingest.SocialMediaEnricher, evt model.Event) (model.Post, model.Event, error) {
	nowISO := time.Now().UTC().Format(time.RFC3339)
	postID := "post-evt-" + store.SHA256Hex(evt.ID)[:12]
	existingPost, err := repo.GetPost(ctx, postID)
	if err != nil {
		return model.Post{}, evt, err
	}

	postSource := normalizePostSourceForEvent(evt)
	slug := content.Slugify(evt.Title) + "-" + store.SHA256Hex(evt.ID)[:6]
	publishedAt := cmp.Or(strings.TrimSpace(evt.Timestamp), nowISO)
	var coverAssetKey, embedStatus string
	var mediaAssetKeys []string
	if existingPost != nil {
		if existingPost.Slug != "" {
			slug = existingPost.Slug
		}
		if existingPost.PublishedAt != "" {
			publishedAt = existingPost.PublishedAt
		}
		coverAssetKey = existingPost.CoverAssetKey
		mediaAssetKeys = append([]string(nil), existingPost.MediaAssetKeys...)
		embedStatus = existingPost.EmbedStatus
	}
	if canonicalTS, ok := ingest.ResolveCanonicalSocialTimestamp(postSource, evt.RawType, evt.URL); ok {
		publishedAt = canonicalTS
	}

	title := cmp.Or(strings.TrimSpace(evt.Title), "Thought")
	body := strings.TrimSpace(evt.Summary)
	if body == "" {
		body = title
	}
	post := model.Post{
		ID:                    postID,
		Slug:                  slug,
		Title:                 title,
		Kind:                  "thought",
		Source:                postSource,
		Status:                "published",
		Published:             true,
		Summary:               strings.TrimSpace(evt.Summary),
		Tags:                  evt.Tags,
		Body:                  body,
		CoverAssetKey:         coverAssetKey,
		MediaAssetKeys:        mediaAssetKeys,
		EmbedStatus:           embedStatus,
		ExternalURL:           strings.TrimSpace(evt.URL),
		PublishedAt:           publishedAt,
		UpdatedAt:             nowISO,
		GiscusEnabled:         true,
		SourceEventID:         evt.ID,
		ContentHash:           store.SHA256Hex(title + "\n" + strings.TrimSpace(evt.Summary) + "\n" + body),
		HasUnpublishedChanges: true,
	}
	if enricher != nil && ingest.IsSocialMediaEnrichable(post) {
		enrichCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		if _, eErr := enricher.PopulatePostMedia(enrichCtx, &post); eErr != nil {
			log.Printf("social media enrich warning (post=%s source=%s): %v", post.ID, post.Source, eErr)
		}
		cancel()
	}
	savedPost, err := repo.UpsertPost(ctx, post)
	if err != nil {
		return model.Post{}, evt, err
	}

	updatedEvt := evt
	if updatedEvt.PromotedPostID != savedPost.ID {
		updatedEvt.PromotedPostID = savedPost.ID
		savedEvt, err := repo.UpsertEvent(ctx, updatedEvt)
		if err != nil {
			return savedPost, updatedEvt, err
		}
		updatedEvt = savedEvt
	}

	if broker != nil {
		postJSON, _ := json.Marshal(savedPost.ToStudioPost())
		broker.Publish("post.updated", string(postJSON))
		evtJSON, _ := json.Marshal(updatedEvt)
		broker.Publish("event.projected", string(evtJSON))
	}
	return savedPost, updatedEvt, nil
}

func normalizePostSourceForEvent(evt model.Event) string {
	ls := strings.ToLower(strings.TrimSpace(evt.Source))
	lt := strings.ToLower(strings.TrimSpace(evt.RawType))
	lk := strings.ToLower(strings.TrimSpace(evt.Kind))
	switch {
	case strings.Contains(ls, "bluesky") || strings.Contains(ls, "bsky") || strings.Contains(lt, "bluesky") || strings.Contains(lk, "bluesky"):
		return "bluesky"
	case evt.Repo != "" || strings.HasPrefix(lt, "github.") || strings.HasPrefix(lk, "github.") || strings.Contains(ls, "github"):
		return "github"
	case strings.Contains(ls, "instagram"):
		return "instagram"
	case strings.Contains(ls, "linkedin"):
		return "linkedin"
	case strings.Contains(ls, "notion"):
		return "notion"
	case ls == "x" || ls == "twitter" || ls == "pull:x" || strings.HasPrefix(lt, "x.") || strings.HasPrefix(lk, "x.") || strings.Contains(ls, "twitter"):
		return "x"
	default:
		return "manual"
	}
}

func applyEventMutationOps(ctx context.Context, repo *store.Repository, ops []eventMutationOp) error {
	if len(ops) == 0 {
		return nil
	}
	const maxWorkers = 8
	workerCount := len(ops)
	if workerCount > maxWorkers {
		workerCount = maxWorkers
	}
	opCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan eventMutationOp, len(ops))
	for _, op := range ops {
		ch <- op
	}
	close(ch)

	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for op := range ch {
				if opCtx.Err() != nil {
					return
				}
				var err error
				if op.deleteID != "" {
					err = repo.DeleteEvent(opCtx, op.deleteID)
				} else if op.upsert != nil {
					_, err = repo.UpsertEvent(opCtx, *op.upsert)
				}
				if err != nil {
					errOnce.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
			}
		}()
	}
	wg.Wait()
	return firstErr
}

func publishLivePublicEventsAsync(publisher publish.AppSyncPublisher, evts []model.Event) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const maxWorkers = 4
	workerCount := len(evts)
	if workerCount > maxWorkers {
		workerCount = maxWorkers
	}
	ch := make(chan model.Event, len(evts))
	for _, ev := range evts {
		ch <- ev
	}
	close(ch)

	var wg sync.WaitGroup
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ev := range ch {
				publishLivePublicEvent(ctx, publisher, ev)
			}
		}()
	}
	wg.Wait()
}

func validateEventRuleInput(rule *model.EventRule) error {
	rule.Name = strings.TrimSpace(rule.Name)
	rule.MatchMode = strings.ToLower(strings.TrimSpace(rule.MatchMode))
	rule.Source = strings.TrimSpace(rule.Source)
	rule.TypePattern = strings.TrimSpace(rule.TypePattern)
	rule.Repo = strings.TrimSpace(rule.Repo)
	rule.TitlePattern = strings.TrimSpace(rule.TitlePattern)
	rule.Action = strings.TrimSpace(rule.Action)
	rule.PublicKind = strings.TrimSpace(rule.PublicKind)
	return publish.ValidateEventRule(*rule)
}

func publishLivePublicEvent(ctx context.Context, publisher publish.AppSyncPublisher, evt model.Event) bool {
	if publisher == nil || !evt.Public {
		return false
	}
	pe := model.ToPublicEvent(evt)
	if pe == nil {
		return false
	}
	pubCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := publisher.Publish(pubCtx, "/public/events", map[string]any{
		"kind":  "public.event",
		"event": *pe,
	}); err != nil {
		log.Printf("appsync publish warning for event %s: %v", evt.ID, err)
		return false
	}
	return true
}

func publishLivePublicEventRemoved(ctx context.Context, publisher publish.AppSyncPublisher, id string) bool {
	cleanID := strings.TrimSpace(id)
	if publisher == nil || cleanID == "" {
		return false
	}
	pubCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := publisher.Publish(pubCtx, "/public/events", map[string]any{
		"kind": "public.event.removed",
		"id":   cleanID,
	}); err != nil {
		log.Printf("appsync remove warning for event %s: %v", cleanID, err)
		return false
	}
	return true
}

func publishLivePublicEventRemovalsAsync(publisher publish.AppSyncPublisher, ids []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const maxWorkers = 4
	workerCount := min(maxWorkers, len(ids))
	ch := make(chan string, len(ids))
	for _, id := range ids {
		ch <- id
	}
	close(ch)

	var wg sync.WaitGroup
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range ch {
				publishLivePublicEventRemoved(ctx, publisher, id)
			}
		}()
	}
	wg.Wait()
}

type liveEventsSyncer struct {
	mu       sync.Mutex
	timer    *time.Timer
	repo     *store.Repository
	putter   publish.LiveObjectPutter
	bucket   string
	debounce time.Duration
}

func newLiveEventsSyncer(repo *store.Repository, s3Sync publish.S3SyncClient, bucket string) *liveEventsSyncer {
	putter, ok := s3Sync.(publish.LiveObjectPutter)
	cleanBucket := strings.TrimSpace(bucket)
	if !ok || putter == nil || cleanBucket == "" || cleanBucket == "UNCONFIGURED" {
		return nil
	}
	return &liveEventsSyncer{
		repo:     repo,
		putter:   putter,
		bucket:   cleanBucket,
		debounce: 500 * time.Millisecond,
	}
}

func (s *liveEventsSyncer) Schedule() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
	s.timer = time.AfterFunc(s.debounce, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := publish.SyncLivePublicEvents(ctx, s.repo, s.putter, s.bucket, time.Now().UTC()); err != nil {
			log.Printf("live public events s3 sync warning: %v", err)
		}
	})
}

const promoteThoughtStreamTag = "promote:thought"

type fleetStreamWebhookItem struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	RawType       string   `json:"rawType"`
	DisplayLabel  string   `json:"displayLabel"`
	DisplaySource string   `json:"displaySource"`
	Source        string   `json:"source"`
	Repo          string   `json:"repo"`
	RepoPrivate   bool     `json:"repoPrivate"`
	Actor         string   `json:"actor"`
	Subject       string   `json:"subject"`
	Title         string   `json:"title"`
	Summary       string   `json:"summary"`
	Bullets       []string `json:"bullets"`
	URL           string   `json:"url"`
	Tags          []string `json:"tags"`
	RuleID        string   `json:"ruleId"`
	FleetEventID  int64    `json:"fleetEventId"`
	EventIDs      []int64  `json:"eventIds,omitempty"`
	Count         int      `json:"count"`
	Timestamp     string   `json:"timestamp"`
}

type fleetStreamWebhookEnvelope struct {
	Op         string                  `json:"op"`
	Plugin     string                  `json:"plugin"`
	ItemID     string                  `json:"item_id"`
	StreamItem *fleetStreamWebhookItem `json:"stream_item"`
}

func handleStreamWebhookEnvelope(
	w http.ResponseWriter,
	r *http.Request,
	cfg Config,
	broker *SSEBroker,
	schedulePublish func(string),
	scheduleLiveEventsSync func(),
	env fleetStreamWebhookEnvelope,
	op string,
) {
	if op == "delete" {
		itemID := strings.TrimSpace(env.ItemID)
		if itemID == "" && env.StreamItem != nil {
			itemID = strings.TrimSpace(env.StreamItem.ID)
		}
		if itemID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "item_id is required for stream delete"})
			return
		}
		existing, _ := cfg.Repo.GetEvent(r.Context(), itemID)
		if err := cfg.Repo.DeleteEvent(r.Context(), itemID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		broker.Publish("event.deleted", itemID)
		removedLive := false
		if existing != nil && existing.Public {
			removedLive = publishLivePublicEventRemoved(r.Context(), cfg.PublishConfig.AppSync, itemID)
			scheduleLiveEventsSync()
			schedulePublish("event.stream_deleted")
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"deleted":       true,
			"id":            itemID,
			"livePublished": removedLive,
		})
		return
	}

	if env.StreamItem == nil || strings.TrimSpace(env.StreamItem.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "stream_item with id is required for stream upsert"})
		return
	}
	saved, promotedPostID, livePublished, skippedDismissed, err := applyStreamWebhookUpsert(r.Context(), cfg, broker, env.StreamItem)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !skippedDismissed {
		scheduleLiveEventsSync()
		if saved.RawType != "bigboi.public.published" {
			schedulePublish("event.stream_upserted")
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"projected":      saved.Public,
		"public":         saved.Public,
		"action":         saved.RuleAction,
		"ruleId":         saved.RuleID,
		"id":             saved.ID,
		"promotedPostId": promotedPostID,
		"livePublished":  livePublished,
	})
}

func applyStreamWebhookUpsert(
	ctx context.Context,
	cfg Config,
	broker *SSEBroker,
	si *fleetStreamWebhookItem,
) (saved model.Event, promotedPostID string, livePublished bool, skippedDismissed bool, err error) {
	itemID := strings.TrimSpace(si.ID)
	existing, _ := cfg.Repo.GetEvent(ctx, itemID)
	if existing != nil {
		promotedPostID = existing.PromotedPostID
	}
	isDismissed := existing != nil && !existing.Public && existing.RuleAction == model.EventRuleActionDismissed

	kind := cmp.Or(strings.TrimSpace(si.Kind), "external.event")
	rawType := cmp.Or(strings.TrimSpace(si.RawType), kind)
	src := cmp.Or(strings.TrimSpace(si.Repo), strings.TrimSpace(si.Source), "fleet")
	ts := cmp.Or(strings.TrimSpace(si.Timestamp), time.Now().UTC().Format(time.RFC3339))
	if canonicalTS, ok := ingest.ResolveCanonicalSocialTimestamp(src, rawType, si.URL); ok {
		ts = canonicalTS
	}

	shouldPromoteThought := false
	var cleanTags []string
	for _, t := range si.Tags {
		trimmedTag := strings.TrimSpace(t)
		if strings.EqualFold(trimmedTag, promoteThoughtStreamTag) {
			shouldPromoteThought = true
			continue
		}
		if trimmedTag != "" {
			cleanTags = append(cleanTags, trimmedTag)
		}
	}

	ruleAction := model.EventRuleActionAutoPublic
	if isDismissed {
		ruleAction = model.EventRuleActionDismissed
	}
	evt := model.Event{
		ID:             itemID,
		Kind:           kind,
		RawType:        rawType,
		DisplayLabel:   strings.TrimSpace(si.DisplayLabel),
		DisplaySource:  strings.TrimSpace(si.DisplaySource),
		Source:         src,
		Repo:           strings.TrimSpace(si.Repo),
		RepoPrivate:    si.RepoPrivate,
		Actor:          strings.TrimSpace(si.Actor),
		Subject:        strings.TrimSpace(si.Subject),
		Title:          cmp.Or(strings.TrimSpace(si.Title), kind),
		Summary:        strings.TrimSpace(si.Summary),
		Bullets:        si.Bullets,
		Count:          si.Count,
		URL:            strings.TrimSpace(si.URL),
		Tags:           cleanTags,
		Public:         !isDismissed,
		RuleAction:     ruleAction,
		RuleID:         strings.TrimSpace(si.RuleID),
		FleetEventID:   si.FleetEventID,
		PromotedPostID: promotedPostID,
		Timestamp:      ts,
	}

	if !isDismissed && !shouldPromoteThought {
		if rules, rErr := cfg.Repo.ListEventRules(ctx); rErr == nil && len(rules) > 0 {
			repoPrivate := evt.RepoPrivate
			eval := publish.EvaluateFleetEvent(publish.RawFleetBusEvent{
				ID:          si.FleetEventID,
				Type:        rawType,
				Source:      si.Source,
				Actor:       si.Actor,
				Subject:     si.Subject,
				Title:       si.Title,
				Summary:     si.Summary,
				URL:         si.URL,
				Repo:        si.Repo,
				RepoPrivate: &repoPrivate,
				Tags:        cleanTags,
				Timestamp:   ts,
			}, rules)
			shouldPromoteThought = eval.PromoteToThought
		}
	}

	saved, err = cfg.Repo.UpsertEvent(ctx, evt)
	if err != nil {
		return model.Event{}, promotedPostID, false, isDismissed, err
	}
	if !isDismissed && shouldPromoteThought && saved.PromotedPostID == "" {
		if promotedPost, updatedEvt, pErr := promoteEventToThought(ctx, cfg.Repo, broker, cfg.SocialMediaEnricher, saved); pErr == nil {
			saved = updatedEvt
			promotedPostID = promotedPost.ID
		} else {
			log.Printf("auto-promote thought for stream event %s warning: %v", saved.ID, pErr)
		}
	}

	if broker != nil {
		b, _ := json.Marshal(saved)
		broker.Publish("event.projected", string(b))
	}
	if !isDismissed {
		livePublished = publishLivePublicEvent(ctx, cfg.PublishConfig.AppSync, saved)
	}
	return saved, promotedPostID, livePublished, isDismissed, nil
}
