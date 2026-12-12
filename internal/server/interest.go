package server

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/interest"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
)

// NewInterestSyncEmitter adapts an interest.SyncedEvent callback to a FleetEventEmitter.
func NewInterestSyncEmitter(emitter publish.FleetEventEmitter) func(context.Context, interest.SyncedEvent) error {
	if emitter == nil {
		return nil
	}
	return func(ctx context.Context, evt interest.SyncedEvent) error {
		return emitter.Emit(ctx, publish.FleetEventEnvelope{
			Type:      evt.Type,
			Source:    evt.Source,
			Subject:   evt.Subject,
			Severity:  evt.Severity,
			Title:     evt.Title,
			Summary:   evt.Summary,
			DedupeKey: evt.DedupeKey,
			Payload:   evt.Payload,
		})
	}
}

type interestFeedURLs struct {
	PublicRSS  string `json:"publicRss"`
	PublicJSON string `json:"publicJson"`
	PublicPage string `json:"publicPage"`
}

type interestStatePayload struct {
	Config      model.InterestConfig   `json:"config"`
	Sources     []model.FeedSource     `json:"sources"`
	Items       []model.FeedItem       `json:"items"`
	MergedItems []model.MergedFeedItem `json:"mergedItems"`
	FeedURLs    interestFeedURLs       `json:"feedUrls"`
}

func registerInterestRoutes(
	mux *http.ServeMux,
	cfg Config,
	broker *SSEBroker,
	schedulePublish func(string),
	requireAuth func(http.HandlerFunc) http.HandlerFunc,
) {
	poller := cfg.InterestPoller
	if poller == nil {
		poller = &interest.Poller{
			Repo:       cfg.Repo,
			HTTPClient: cfg.HTTPClient,
			HostPace:   time.Second,
			OnSynced:   NewInterestSyncEmitter(cfg.FleetEmitter),
		}
	} else if poller.OnSynced == nil && cfg.FleetEmitter != nil {
		poller.OnSynced = NewInterestSyncEmitter(cfg.FleetEmitter)
	}
	publicOrigin := strings.TrimRight(cmp.Or(strings.TrimSpace(cfg.PublicSiteOrigin), "https://datbdo.com"), "/")

	buildState := func(ctx context.Context) (interestStatePayload, error) {
		stream, err := interest.BuildMergedStream(ctx, cfg.Repo, interest.BuildOptions{
			ForcePublicOnly: false,
			FeedBaseURL:     publicOrigin,
			FleetFetcher:    cfg.FleetEventsFetcher,
			Now:             time.Now().UTC(),
		})
		if err != nil {
			return interestStatePayload{}, err
		}
		sources, err := cfg.Repo.ListFeedSources(ctx)
		if err != nil {
			return interestStatePayload{}, err
		}
		sources = poller.OverlayLastFetched(sources)
		items, err := cfg.Repo.ListFeedItems(ctx, "")
		if err != nil {
			return interestStatePayload{}, err
		}
		merged := stream.Items
		if merged == nil {
			merged = []model.MergedFeedItem{}
		}
		return interestStatePayload{
			Config:      stream.Config,
			Sources:     sources,
			Items:       items,
			MergedItems: merged,
			FeedURLs: interestFeedURLs{
				PublicRSS:  publicOrigin + "/interest/rss.xml",
				PublicJSON: publicOrigin + "/interest/feed.json",
				PublicPage: publicOrigin + "/interest/",
			},
		}, nil
	}

	broadcastUpdated := func() {
		broker.Publish("interest.updated", `{"ok":true}`)
	}

	mux.HandleFunc("GET /api/interest", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		state, err := buildState(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, state)
	}))

	mux.HandleFunc("PUT /api/interest/config", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var in model.InterestConfig
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		prev, err := cfg.Repo.GetInterestConfig(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		saved, err := cfg.Repo.SaveInterestConfig(r.Context(), in)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if saved.Visibility == "public" || prev.Visibility == "public" {
			schedulePublish("interest.config")
		}
		broadcastUpdated()
		state, sErr := buildState(r.Context())
		if sErr != nil {
			writeJSON(w, http.StatusOK, map[string]any{"config": saved})
			return
		}
		writeJSON(w, http.StatusOK, state)
	}))

	mux.HandleFunc("POST /api/interest/sources", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name    string   `json:"name"`
			URL     string   `json:"url"`
			Enabled *bool    `json:"enabled"`
			Tags    []string `json:"tags"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		cleanURL := strings.TrimSpace(req.URL)
		if err := interest.ValidateFeedURL(cleanURL, poller.AllowPrivateHosts); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		id := interest.DeterministicSourceID(cleanURL)
		if existing, err := cfg.Repo.GetFeedSource(r.Context(), id); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		} else if existing != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "feed source already exists"})
			return
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			if u, uErr := url.Parse(cleanURL); uErr == nil && u.Hostname() != "" {
				name = u.Hostname()
			} else {
				name = cleanURL
			}
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		srcDoc := model.FeedSource{
			ID:      id,
			Name:    name,
			URL:     cleanURL,
			Enabled: enabled,
			Tags:    normalizeInterestTags(req.Tags),
		}

		saved, err := cfg.Repo.UpsertFeedSource(r.Context(), srcDoc)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		var pollRes interest.PollSourceResult
		if saved.Enabled {
			pollRes, _ = poller.PollSource(r.Context(), saved)
			if refreshed, gErr := cfg.Repo.GetFeedSource(r.Context(), saved.ID); gErr == nil && refreshed != nil {
				saved = *refreshed
			}
			saved = poller.OverlayLastFetched([]model.FeedSource{saved})[0]
		}
		if interestCfg, cErr := cfg.Repo.GetInterestConfig(r.Context()); cErr == nil && interestCfg.Visibility == "public" {
			schedulePublish("interest.source_added")
		}
		broadcastUpdated()
		state, sErr := buildState(r.Context())
		if sErr != nil {
			writeJSON(w, http.StatusCreated, map[string]any{"source": saved, "poll": pollRes})
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"source": saved,
			"poll":   pollRes,
			"state":  state,
		})
	}))

	mux.HandleFunc("PATCH /api/interest/sources/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.PathValue("id"))
		existing, err := cfg.Repo.GetFeedSource(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "feed source not found"})
			return
		}
		var patch struct {
			Name    *string  `json:"name"`
			URL     *string  `json:"url"`
			Enabled *bool    `json:"enabled"`
			Tags    []string `json:"tags"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
			existing.Name = strings.TrimSpace(*patch.Name)
		}
		if patch.URL != nil {
			cleanURL := strings.TrimSpace(*patch.URL)
			if err := interest.ValidateFeedURL(cleanURL, poller.AllowPrivateHosts); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			existing.URL = cleanURL
		}
		if patch.Enabled != nil {
			existing.Enabled = *patch.Enabled
		}
		if patch.Tags != nil {
			existing.Tags = normalizeInterestTags(patch.Tags)
		}
		saved, err := cfg.Repo.UpsertFeedSource(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if interestCfg, cErr := cfg.Repo.GetInterestConfig(r.Context()); cErr == nil && interestCfg.Visibility == "public" {
			schedulePublish("interest.source_updated")
		}
		broadcastUpdated()
		writeJSON(w, http.StatusOK, map[string]any{"source": saved})
	}))

	mux.HandleFunc("DELETE /api/interest/sources/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.PathValue("id"))
		if err := cfg.Repo.DeleteFeedItemsBySource(r.Context(), id); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if err := cfg.Repo.DeleteFeedSource(r.Context(), id); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if interestCfg, cErr := cfg.Repo.GetInterestConfig(r.Context()); cErr == nil && interestCfg.Visibility == "public" {
			schedulePublish("interest.source_deleted")
		}
		broadcastUpdated()
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
	}))

	mux.HandleFunc("POST /api/interest/refresh", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SourceID string `json:"sourceId"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req)
		}
		var batch interest.PollBatchResult
		if srcID := strings.TrimSpace(req.SourceID); srcID != "" {
			src, err := cfg.Repo.GetFeedSource(r.Context(), srcID)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			if src == nil {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "feed source not found"})
				return
			}
			res, _ := poller.PollSource(r.Context(), *src)
			batch = interest.PollBatchResult{
				SourcesPolled: 1,
				Changed:       res.Upserted > 0 || res.Pruned > 0,
				Results:       []interest.PollSourceResult{res},
			}
		} else {
			var pErr error
			batch, pErr = poller.PollAll(r.Context())
			if pErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": pErr.Error()})
				return
			}
		}

		if batch.Changed {
			if interestCfg, cErr := cfg.Repo.GetInterestConfig(r.Context()); cErr == nil && interestCfg.Visibility == "public" {
				schedulePublish("interest.refresh")
			}
		}
		broadcastUpdated()
		state, err := buildState(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"poll":  batch,
			"state": state,
		})
	}))

	mux.HandleFunc("PATCH /api/interest/items/{id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.PathValue("id"))
		existing, err := cfg.Repo.GetFeedItem(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "feed item not found"})
			return
		}
		var patch struct {
			Muted *bool `json:"muted"`
			Read  *bool `json:"read"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		mutedChanged := false
		if patch.Muted != nil && existing.Muted != *patch.Muted {
			existing.Muted = *patch.Muted
			mutedChanged = true
		}
		if patch.Read != nil {
			existing.Read = *patch.Read
		}
		saved, err := cfg.Repo.UpsertFeedItem(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if mutedChanged {
			if interestCfg, cErr := cfg.Repo.GetInterestConfig(r.Context()); cErr == nil && interestCfg.Visibility == "public" {
				schedulePublish("interest.item_muted")
			}
		}
		broadcastUpdated()
		writeJSON(w, http.StatusOK, map[string]any{"item": saved})
	}))
}

func normalizeInterestTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(tags))
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if seen[lower] {
			continue
		}
		seen[lower] = true
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
