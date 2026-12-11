package server

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/interest"
	"github.com/bdatdo0601/big-boi/internal/model"
)

type interestFeedURLs struct {
	PrivateRSS  string `json:"privateRss"`
	PrivateJSON string `json:"privateJson"`
	PublicRSS   string `json:"publicRss"`
	PublicJSON  string `json:"publicJson"`
	PublicPage  string `json:"publicPage"`
}

type interestStatePayload struct {
	Config           model.InterestConfig   `json:"config"`
	Sources          []model.FeedSource     `json:"sources"`
	Items            []model.FeedItem       `json:"items"`
	MergedItems      []model.MergedFeedItem `json:"mergedItems"`
	TokenConfigured  bool                   `json:"tokenConfigured"`
	RedditConfigured bool                   `json:"redditConfigured"`
	FeedURLs         interestFeedURLs       `json:"feedUrls"`
}

func registerInterestRoutes(
	mux *http.ServeMux,
	cfg Config,
	broker *SSEBroker,
	schedulePublish func(string),
	scheduleInterestSync func(),
	requireAuth func(http.HandlerFunc) http.HandlerFunc,
) {
	poller := cfg.InterestPoller
	if poller == nil {
		poller = &interest.Poller{
			Repo:       cfg.Repo,
			HTTPClient: cfg.HTTPClient,
			HostPace:   time.Second,
		}
	}
	tokenStore := cfg.InterestTokens
	if tokenStore == nil && strings.TrimSpace(cfg.DataDir) != "" {
		tokenStore = interest.NewLocalTokenStore(cfg.DataDir)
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
		items, err := cfg.Repo.ListFeedItems(ctx, "")
		if err != nil {
			return interestStatePayload{}, err
		}
		tokenConfigured := false
		if tokenStore != nil {
			if toks, tErr := tokenStore.GetTokens(ctx); tErr == nil && len(toks) > 0 {
				tokenConfigured = true
			}
		}
		merged := stream.Items
		if merged == nil {
			merged = []model.MergedFeedItem{}
		}
		return interestStatePayload{
			Config:           stream.Config,
			Sources:          sources,
			Items:            items,
			MergedItems:      merged,
			TokenConfigured:  tokenConfigured,
			RedditConfigured: poller.RedditClient != nil && poller.RedditClient.Configured(),
			FeedURLs: interestFeedURLs{
				PrivateRSS:  publicOrigin + "/api/interest/rss.xml",
				PrivateJSON: publicOrigin + "/api/interest/feed.json",
				PublicRSS:   publicOrigin + "/interest/rss.xml",
				PublicJSON:  publicOrigin + "/interest/feed.json",
				PublicPage:  publicOrigin + "/interest/",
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
		scheduleInterestSync()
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
			Name            string   `json:"name"`
			URL             string   `json:"url"`
			Enabled         *bool    `json:"enabled"`
			Kind            string   `json:"kind"`
			Subreddits      []string `json:"subreddits"`
			RedditSort      string   `json:"redditSort"`
			RedditTimeframe string   `json:"redditTimeframe"`
			RedditLimit     int      `json:"redditLimit"`
			Tags            []string `json:"tags"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		kind := strings.ToLower(strings.TrimSpace(req.Kind))
		if kind == "" {
			kind = "rss"
		}
		if kind != "rss" && kind != "reddit" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "kind must be rss or reddit"})
			return
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}

		var srcDoc model.FeedSource
		if kind == "reddit" {
			subs, sErr := interest.NormalizeSubreddits(req.Subreddits)
			if sErr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": sErr.Error()})
				return
			}
			limit := req.RedditLimit
			if limit < 1 {
				limit = 5
			} else if limit > 50 {
				limit = 50
			}
			srcDoc = model.FeedSource{
				ID:              "src-reddit-" + randHex(4),
				Name:            cmp.Or(strings.TrimSpace(req.Name), "Reddit"),
				URL:             interest.RedditSourceURL(subs),
				Enabled:         enabled,
				Kind:            "reddit",
				Subreddits:      subs,
				RedditSort:      interest.NormalizeRedditSort(req.RedditSort),
				RedditTimeframe: interest.NormalizeRedditTimeframe(req.RedditTimeframe),
				RedditLimit:     limit,
				Tags:            normalizeInterestTags(req.Tags),
			}
		} else {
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
			srcDoc = model.FeedSource{
				ID:      id,
				Name:    name,
				URL:     cleanURL,
				Enabled: enabled,
				Kind:    "rss",
				Tags:    normalizeInterestTags(req.Tags),
			}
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
		}
		scheduleInterestSync()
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
			Name            *string  `json:"name"`
			URL             *string  `json:"url"`
			Enabled         *bool    `json:"enabled"`
			Subreddits      []string `json:"subreddits"`
			RedditSort      *string  `json:"redditSort"`
			RedditTimeframe *string  `json:"redditTimeframe"`
			RedditLimit     *int     `json:"redditLimit"`
			Tags            []string `json:"tags"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
			existing.Name = strings.TrimSpace(*patch.Name)
		}
		if existing.Kind == "reddit" {
			if patch.Subreddits != nil {
				subs, sErr := interest.NormalizeSubreddits(patch.Subreddits)
				if sErr != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": sErr.Error()})
					return
				}
				existing.Subreddits = subs
				existing.URL = interest.RedditSourceURL(subs)
			}
			if patch.RedditSort != nil {
				existing.RedditSort = interest.NormalizeRedditSort(*patch.RedditSort)
			}
			if patch.RedditTimeframe != nil {
				existing.RedditTimeframe = interest.NormalizeRedditTimeframe(*patch.RedditTimeframe)
			}
			if patch.RedditLimit != nil {
				limit := *patch.RedditLimit
				if limit < 1 {
					limit = 1
				} else if limit > 50 {
					limit = 50
				}
				existing.RedditLimit = limit
			}
		} else if patch.URL != nil {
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
		scheduleInterestSync()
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
		scheduleInterestSync()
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

		var syncRes interest.SyncResult
		if cfg.InterestSyncer != nil {
			var sErr error
			syncRes, sErr = cfg.InterestSyncer.SyncNow(r.Context())
			if sErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": sErr.Error()})
				return
			}
		}
		if interestCfg, cErr := cfg.Repo.GetInterestConfig(r.Context()); cErr == nil && interestCfg.Visibility == "public" {
			schedulePublish("interest.refresh")
		}
		broadcastUpdated()
		state, err := buildState(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"poll":  batch,
			"sync":  syncRes,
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
			scheduleInterestSync()
			if interestCfg, cErr := cfg.Repo.GetInterestConfig(r.Context()); cErr == nil && interestCfg.Visibility == "public" {
				schedulePublish("interest.item_muted")
			}
		}
		broadcastUpdated()
		writeJSON(w, http.StatusOK, map[string]any{"item": saved})
	}))

	mux.HandleFunc("POST /api/interest/token/rotate", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if tokenStore == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "interest token store is not configured"})
			return
		}
		tok, err := tokenStore.RotateToken(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if cfg.InterestSyncer != nil {
			_, _ = cfg.InterestSyncer.SyncNow(r.Context())
		}
		broadcastUpdated()
		q := url.QueryEscape(tok)
		writeJSON(w, http.StatusOK, map[string]any{
			"token":   tok,
			"rssUrl":  publicOrigin + "/api/interest/rss.xml?token=" + q,
			"jsonUrl": publicOrigin + "/api/interest/feed.json?token=" + q + "&limit=15",
		})
	}))

	authorizeFeedRequest := func(r *http.Request) bool {
		if _, ok := auth.ResolveSessionUser(r, cfg.Auth); ok {
			return true
		}
		if tokenStore == nil {
			return false
		}
		for _, candidate := range extractFeedTokenCandidates(r) {
			if ok, err := tokenStore.Validate(r.Context(), candidate); err == nil && ok {
				return true
			}
		}
		return false
	}

	serveFeed := func(isJSON bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !authorizeFeedRequest(r) {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Unauthorized"})
				return
			}
			limit := parseQueryLimit(r.URL.Query().Get("limit"))
			stream, err := interest.BuildMergedStream(r.Context(), cfg.Repo, interest.BuildOptions{
				ForcePublicOnly: false,
				FeedBaseURL:     publicOrigin,
				FleetFetcher:    cfg.FleetEventsFetcher,
				Now:             time.Now().UTC(),
			})
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}

			var out []byte
			var contentType string
			if isJSON {
				contentType = "application/feed+json; charset=utf-8"
				out, err = interest.RenderJSONFeed(stream, publicOrigin+"/api/interest/feed.json", limit)
			} else {
				contentType = "application/rss+xml; charset=utf-8"
				out, err = interest.RenderRSSXML(stream, publicOrigin+"/api/interest/rss.xml", limit)
			}
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("X-Robots-Tag", "noindex, nofollow")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(out)
		}
	}

	mux.HandleFunc("GET /api/interest/rss.xml", serveFeed(false))
	mux.HandleFunc("GET /api/interest/rss", serveFeed(false))
	mux.HandleFunc("GET /api/interest/feed.json", serveFeed(true))
	mux.HandleFunc("GET /api/interest/json", serveFeed(true))
}

func extractFeedTokenCandidates(r *http.Request) []string {
	var out []string
	if tok := strings.TrimSpace(r.URL.Query().Get("token")); tok != "" {
		out = append(out, tok)
	}
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(authHeader, "Bearer ") {
		if tok := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer ")); tok != "" {
			out = append(out, tok)
		}
	} else if strings.HasPrefix(authHeader, "Basic ") {
		encoded := strings.TrimSpace(strings.TrimPrefix(authHeader, "Basic "))
		if decoded, err := base64.StdEncoding.DecodeString(encoded); err == nil {
			s := string(decoded)
			if idx := strings.IndexByte(s, ':'); idx >= 0 {
				if pass := strings.TrimSpace(s[idx+1:]); pass != "" {
					out = append(out, pass)
				}
				if user := strings.TrimSpace(s[:idx]); user != "" {
					out = append(out, user)
				}
			} else if trimmed := strings.TrimSpace(s); trimmed != "" {
				out = append(out, trimmed)
			}
		}
	}
	return out
}

func parseQueryLimit(raw string) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0
	}
	n, err := strconv.Atoi(trimmed)
	if err != nil || n < 1 {
		return 0
	}
	if n > 200 {
		return 200
	}
	return n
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
