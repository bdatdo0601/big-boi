package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/ingest"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
)

func registerReferenceRoutes(mux *http.ServeMux, d *serverDeps) {
	refDeps := ingest.ReferenceServiceDeps{
		Repo:       d.cfg.Repo,
		Enricher:   d.cfg.ReferenceEnricher,
		HTTPClient: d.cfg.HTTPClient,
	}

	mux.HandleFunc("OPTIONS /api/references", func(w http.ResponseWriter, r *http.Request) {
		d.applyMeshCORS(w, r.Header.Get("Origin"))
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /api/references", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		refs, err := d.cfg.Repo.ListReferences(r.Context(), "")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		out := make([]model.StudioReference, 0, len(refs))
		for _, ref := range refs {
			out = append(out, ref.ToStudioReference())
		}
		writeJSON(w, http.StatusOK, map[string]any{"references": out})
	}))

	mux.HandleFunc("POST /api/references", func(w http.ResponseWriter, r *http.Request) {
		d.applyMeshCORS(w, r.Header.Get("Origin"))
		d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				URL        string   `json:"url"`
				Title      string   `json:"title"`
				Note       string   `json:"note"`
				Tags       []string `json:"tags"`
				Category   string   `json:"category"`
				Visibility string   `json:"visibility"`
				Source     string   `json:"source"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
				return
			}
			saved, created, err := ingest.SaveAndEnrichReference(r.Context(), refDeps, ingest.SaveReferenceInput{
				URL:        in.URL,
				Title:      in.Title,
				Note:       in.Note,
				Tags:       in.Tags,
				Category:   in.Category,
				Visibility: in.Visibility,
				Source:     cmp.Or(strings.TrimSpace(in.Source), "studio"),
			})
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			dto := saved.ToStudioReference()
			b, _ := json.Marshal(dto)
			d.broker.Publish("reference.saved", string(b))
			emitReferenceEvent(r.Context(), d.fleetEmitter, saved, "bigboi.reference.saved")
			if saved.Visibility == "public" {
				emitReferenceEvent(r.Context(), d.fleetEmitter, saved, "bigboi.reference.published")
				d.schedulePublish("reference.published")
			}
			status := http.StatusOK
			if created {
				status = http.StatusCreated
			}
			writeJSON(w, status, map[string]any{"reference": dto, "created": created})
		})(w, r)
	})

	mux.HandleFunc("PATCH /api/references/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := d.cfg.Repo.GetReference(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Reference not found"})
			return
		}
		var patch struct {
			Title      *string  `json:"title"`
			Note       *string  `json:"note"`
			Tags       []string `json:"tags"`
			ReadState  *string  `json:"readState"`
			Visibility *string  `json:"visibility"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		prevVis := existing.Visibility
		if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
			existing.Title = strings.TrimSpace(*patch.Title)
		}
		if patch.Note != nil {
			existing.Notes = *patch.Note
		}
		if patch.Tags != nil {
			existing.Tags = patch.Tags
		}
		if patch.ReadState != nil {
			existing.ReadState = *patch.ReadState
		}
		if patch.Visibility != nil {
			existing.Visibility = *patch.Visibility
		}
		existing.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		saved, err := d.cfg.Repo.UpsertReference(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		dto := saved.ToStudioReference()
		b, _ := json.Marshal(dto)
		d.broker.Publish("reference.saved", string(b))
		if prevVis != "public" && saved.Visibility == "public" {
			emitReferenceEvent(r.Context(), d.fleetEmitter, saved, "bigboi.reference.published")
		}
		if prevVis == "public" || saved.Visibility == "public" {
			d.schedulePublish("reference.updated")
		}
		writeJSON(w, http.StatusOK, map[string]any{"reference": dto})
	}))

	mux.HandleFunc("DELETE /api/references/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		existing, err := d.cfg.Repo.GetReference(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Reference not found"})
			return
		}
		if err := d.cfg.Repo.DeleteReference(r.Context(), id); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(map[string]string{"id": id})
		d.broker.Publish("reference.deleted", string(b))
		if existing.Visibility == "public" {
			d.schedulePublish("reference.deleted")
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
	}))

	mux.HandleFunc("POST /api/references/{id}/enrich", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		existing, err := d.cfg.Repo.GetReference(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Reference not found"})
			return
		}
		saved, updated, err := ingest.EnrichExistingReference(r.Context(), refDeps, *existing, nil)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		dto := saved.ToStudioReference()
		if updated {
			b, _ := json.Marshal(dto)
			d.broker.Publish("reference.saved", string(b))
			if saved.Visibility == "public" {
				d.schedulePublish("reference.updated")
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"reference": dto, "updated": updated})
	}))

	mux.HandleFunc("POST /api/references/enrich-untagged", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		res, err := ingest.EnrichUntaggedReferences(r.Context(), refDeps, 50)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if res.Updated > 0 {
			d.broker.Publish("reference.enriched", fmt.Sprintf(`{"updated":%d}`, res.Updated))
			if res.PublicChanged {
				d.schedulePublish("reference.enriched")
			}
		}
		writeJSON(w, http.StatusOK, res)
	}))
}

func emitReferenceEvent(ctx context.Context, emitter publish.FleetEventEmitter, ref model.Reference, evType string) {
	if emitter == nil {
		return
	}
	var externalURL string
	var links []publish.FleetEventLink
	if u, err := url.Parse(strings.TrimSpace(ref.URL)); err == nil && strings.EqualFold(u.Scheme, "https") && u.Host != "" {
		externalURL = u.String()
		links = []publish.FleetEventLink{{
			Rel:      "source",
			Provider: "web",
			Label:    cmp.Or(u.Hostname(), "Reference"),
			URL:      externalURL,
		}}
	}
	if emitErr := emitter.Emit(ctx, publish.FleetEventEnvelope{
		Type:      evType,
		Source:    "plugin:big-boi",
		Subject:   "bigboi:ref:" + ref.ID,
		Severity:  "info",
		Title:     ref.Title,
		URL:       externalURL,
		Links:     links,
		DedupeKey: fmt.Sprintf("%s:%s:%s", evType, ref.ID, ref.UpdatedAt),
		Payload: map[string]any{
			"id":         ref.ID,
			"url":        ref.URL,
			"summary":    ref.Description,
			"tags":       ref.Tags,
			"visibility": ref.Visibility,
		},
	}); emitErr != nil {
		log.Printf("emit %s warning: %v", evType, emitErr)
	}
}
