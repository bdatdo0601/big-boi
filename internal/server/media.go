package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/model"
)

func registerMediaRoutes(mux *http.ServeMux, d *serverDeps) {
	mux.HandleFunc("GET /api/media", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		items, err := d.cfg.Repo.ListMediaReviews(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if items == nil {
			items = []model.MediaReview{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"media": items})
	}))

	mux.HandleFunc("PATCH /api/media/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := d.cfg.Repo.GetMediaReview(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Media item not found"})
			return
		}
		var patch struct {
			Title     *string  `json:"title"`
			Body      *string  `json:"body"`
			Rating    *string  `json:"rating"`
			Consumed  *bool    `json:"consumed"`
			Started   *bool    `json:"started"`
			Ended     *bool    `json:"ended"`
			Priority  *int     `json:"priority"`
			PosterURL *string  `json:"posterUrl"`
			Genres    []string `json:"genres"`
			Tags      []string `json:"tags"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
			existing.Title = strings.TrimSpace(*patch.Title)
		}
		if patch.Body != nil {
			existing.Body = *patch.Body
		}
		if patch.Rating != nil {
			rStr, rVal := parseMediaRatingInput(*patch.Rating)
			existing.Rating = rStr
			existing.RatingValue = rVal
		}
		if patch.Consumed != nil {
			existing.Consumed = *patch.Consumed
		}
		if patch.Started != nil {
			existing.Started = *patch.Started
		}
		if patch.Ended != nil {
			existing.Ended = *patch.Ended
		}
		if patch.Priority != nil {
			p := *patch.Priority
			existing.Priority = &p
		}
		if patch.Genres != nil {
			existing.Genres = patch.Genres
		}
		if patch.Tags != nil {
			existing.Tags = patch.Tags
		}
		if patch.PosterURL != nil {
			trimmedURL := strings.TrimSpace(*patch.PosterURL)
			if trimmedURL != existing.PosterURL {
				existing.PosterURL = trimmedURL
				if trimmedURL != "" {
					existing.PosterAssetKey = ""
					existing.PosterStatus = "manual"
				}
			}
		}
		switch {
		case existing.Consumed:
			existing.Status = "consumed"
		case existing.Started:
			existing.Status = "started"
		default:
			existing.Status = "queued"
		}
		existing.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		saved, err := d.cfg.Repo.UpsertMediaReview(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(saved)
		d.broker.Publish("media.updated", string(b))
		d.schedulePublish("media.updated")
		writeJSON(w, http.StatusOK, map[string]any{"media": saved})
	}))

	mux.HandleFunc("POST /api/media/{id}/refresh-poster", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := d.cfg.Repo.GetMediaReview(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Media item not found"})
			return
		}
		poster, fErr := d.posterFetcher.FetchPoster(r.Context(), existing.ID, existing.Title, existing.MediaType)
		if fErr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": fErr.Error()})
			return
		}
		existing.PosterAssetKey = poster.PosterAssetKey
		existing.PosterURL = poster.PosterURL
		existing.PosterStatus = poster.PosterStatus
		existing.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		saved, err := d.cfg.Repo.UpsertMediaReview(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(saved)
		d.broker.Publish("media.updated", string(b))
		d.schedulePublish("media.poster_refreshed")
		writeJSON(w, http.StatusOK, map[string]any{"media": saved})
	}))

	mux.HandleFunc("GET /api/media/poster-search", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if q == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "q is required"})
			return
		}
		mediaType := strings.TrimSpace(r.URL.Query().Get("mediaType"))
		limit := 12
		if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
			if parsed, err := strconv.Atoi(rawLimit); err == nil {
				limit = parsed
			}
		}
		if limit < 1 {
			limit = 1
		}
		if limit > 24 {
			limit = 24
		}

		options, err := d.posterSearcher.SearchPosters(r.Context(), q, mediaType, limit)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		if options == nil {
			options = []content.PosterOption{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"query":     q,
			"mediaType": mediaType,
			"options":   options,
		})
	}))

	mux.HandleFunc("POST /api/media/{id}/poster", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := d.cfg.Repo.GetMediaReview(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Media item not found"})
			return
		}

		var poster content.PosterResult
		contentType := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
		if strings.HasPrefix(contentType, "multipart/form-data") {
			if err := r.ParseMultipartForm(12 << 20); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected multipart form"})
				return
			}
			file, hdr, fErr := r.FormFile("file")
			if fErr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file is required"})
				return
			}
			defer func() { _ = file.Close() }()

			const maxUploadBytes = 10 << 20
			data, rErr := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
			if rErr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": rErr.Error()})
				return
			}
			if len(data) > maxUploadBytes {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "poster image exceeds 10 MB limit"})
				return
			}
			poster, err = content.StorePosterUpload(r.Context(), d.cfg.Repo, d.mediaStore, existing.ID, existing.Title, data, hdr.Filename)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
		} else {
			var in struct {
				ImageURL string `json:"imageUrl"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
				return
			}
			rawURL := strings.TrimSpace(in.ImageURL)
			parsedURL, pErr := url.Parse(rawURL)
			if pErr != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || strings.TrimSpace(parsedURL.Host) == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid http or https imageUrl is required"})
				return
			}
			poster, err = d.posterSearcher.ApplyPosterURL(r.Context(), existing.ID, existing.Title, rawURL)
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
				return
			}
		}

		existing.PosterAssetKey = poster.PosterAssetKey
		existing.PosterURL = poster.PosterURL
		existing.PosterStatus = "manual"
		existing.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		saved, err := d.cfg.Repo.UpsertMediaReview(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(saved)
		d.broker.Publish("media.updated", string(b))
		if saved.PosterAssetKey != "" {
			artID := strings.TrimPrefix(saved.PosterAssetKey, "asset://")
			artJSON, _ := json.Marshal(map[string]string{"id": artID})
			d.broker.Publish("artifact.updated", string(artJSON))
		}
		d.schedulePublish("media.poster_updated")
		writeJSON(w, http.StatusOK, map[string]any{"media": saved})
	}))
}

func parseMediaRatingInput(raw string) (string, *float64) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	head := trimmed
	if slash := strings.IndexByte(head, '/'); slash > 0 {
		head = strings.TrimSpace(head[:slash])
	}
	if fv, err := strconv.ParseFloat(head, 64); err == nil {
		return trimmed, &fv
	}
	return trimmed, nil
}
