package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/ingest"
	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func registerPostRoutes(mux *http.ServeMux, d *serverDeps) {
	mux.HandleFunc("GET /api/posts", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		posts, err := d.cfg.Repo.ListPosts(r.Context(), false)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		out := make([]model.StudioPostDocument, 0, len(posts))
		for _, p := range posts {
			out = append(out, p.ToStudioPost())
		}
		writeJSON(w, http.StatusOK, map[string]any{"posts": out})
	}))

	mux.HandleFunc("POST /api/posts", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Title         string   `json:"title"`
			Slug          string   `json:"slug"`
			Kind          string   `json:"kind"`
			Status        string   `json:"status"`
			Publish       bool     `json:"publish"`
			Summary       string   `json:"summary"`
			Tags          []string `json:"tags"`
			BodyMDX       string   `json:"bodyMdx"`
			GiscusEnabled *bool    `json:"giscusEnabled"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&in); err != nil || strings.TrimSpace(in.Title) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title is required"})
			return
		}
		nowISO := time.Now().UTC().Format(time.RFC3339)
		id := "post-" + randHex(6)
		slug := content.Slugify(in.Slug)
		if in.Slug == "" {
			slug = content.Slugify(in.Title)
		}
		status := in.Status
		if status == "" {
			if in.Publish {
				status = "published"
			} else {
				status = "draft"
			}
		}
		giscus := true
		if in.GiscusEnabled != nil {
			giscus = *in.GiscusEnabled
		}
		post := model.Post{
			ID:                    id,
			Slug:                  slug,
			Title:                 strings.TrimSpace(in.Title),
			Kind:                  nonEmpty(in.Kind, "article"),
			Source:                "studio",
			Status:                status,
			Published:             in.Publish,
			Summary:               in.Summary,
			Tags:                  in.Tags,
			Body:                  in.BodyMDX,
			UpdatedAt:             nowISO,
			GiscusEnabled:         giscus,
			ContentHash:           store.SHA256Hex(strings.TrimSpace(in.Title) + "\n" + in.Summary + "\n" + in.BodyMDX),
			HasUnpublishedChanges: true,
		}
		if in.Publish {
			post.PublishedAt = nowISO
		}
		saved, err := d.cfg.Repo.UpsertPost(r.Context(), post)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if saved.Published {
			keys := content.ExtractAssetKeys(append([]string{saved.Body, saved.CoverAssetKey}, saved.MediaAssetKeys...)...)
			if promoted, pErr := content.PromoteReferencedArtifacts(r.Context(), d.cfg.Repo, d.mediaStore, keys); pErr != nil {
				log.Printf("promote post %s artifacts warning: %v", saved.ID, pErr)
			} else if promoted > 0 {
				d.broker.Publish("artifact.updated", "{}")
			}
		}
		dto := saved.ToStudioPost()
		b, _ := json.Marshal(dto)
		d.broker.Publish("post.updated", string(b))
		if saved.Published {
			emitPublishedPostEvent(r.Context(), d.fleetEmitter, d.resolvePublicOrigin(), saved)
			d.schedulePublish("post.published")
		}
		writeJSON(w, http.StatusCreated, map[string]any{"post": dto})
	}))

	mux.HandleFunc("PATCH /api/posts/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		existing, err := d.cfg.Repo.GetPost(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Post not found"})
			return
		}
		var patch struct {
			Title         *string  `json:"title"`
			Slug          *string  `json:"slug"`
			Kind          *string  `json:"kind"`
			Status        *string  `json:"status"`
			Publish       *bool    `json:"publish"`
			Summary       *string  `json:"summary"`
			Tags          []string `json:"tags"`
			GiscusEnabled *bool    `json:"giscusEnabled"`
			BodyMDX       *string  `json:"bodyMdx"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		wasPublished := existing.Published
		linkedFile := strings.TrimSpace(existing.SourceFilePath)
		nowISO := time.Now().UTC().Format(time.RFC3339)
		if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
			existing.Title = strings.TrimSpace(*patch.Title)
		}
		if patch.Slug != nil && strings.TrimSpace(*patch.Slug) != "" {
			existing.Slug = content.Slugify(*patch.Slug)
		}
		if patch.Kind != nil {
			existing.Kind = *patch.Kind
		}
		if patch.Publish != nil {
			existing.Published = *patch.Publish
		}
		if patch.Status != nil {
			existing.Status = *patch.Status
		} else if existing.Published {
			existing.Status = "published"
		} else if patch.Publish != nil && !*patch.Publish {
			existing.Status = "draft"
		}
		if patch.Summary != nil {
			existing.Summary = *patch.Summary
		}
		if patch.Tags != nil {
			existing.Tags = patch.Tags
		}
		if patch.GiscusEnabled != nil {
			existing.GiscusEnabled = *patch.GiscusEnabled
		}
		if patch.BodyMDX != nil {
			existing.Body = *patch.BodyMDX
		}
		if existing.Published && existing.PublishedAt == "" {
			existing.PublishedAt = nowISO
		}
		existing.UpdatedAt = nowISO
		existing.HasUnpublishedChanges = true

		curVaultRoot, curDraftsDir, curArchiveDir, _, curDocsDir := d.effectiveObsidianDirs()
		attOpts := content.AttachmentSyncOptions{
			VaultRoot:     curVaultRoot,
			PostsDir:      curDraftsDir,
			DocsDir:       curDocsDir,
			HEICConverter: d.heicConverter,
		}
		attRes, attErr := content.SyncPostAttachments(r.Context(), existing, linkedFile, attOpts, d.cfg.Repo, d.mediaStore)
		if attErr != nil {
			log.Printf("sync post attachments %s warning: %v", existing.ID, attErr)
		}

		graduating := !wasPublished && existing.Published && linkedFile != ""
		if graduating {
			existing.SourceFilePath = ""
			existing.ContentHash = store.SHA256Hex(existing.Title + "\n" + existing.Summary + "\n" + existing.Body)
		} else if !existing.Published && linkedFile != "" {
			d.syncMu.Lock()
			var extra map[string]any
			var prevBody string
			if rawPrev, rErr := os.ReadFile(linkedFile); rErr == nil {
				if prevPost, parsedExtra, pErr := content.ParsePostMarkdown(string(rawPrev), linkedFile, nowISO); pErr == nil {
					extra = parsedExtra
					prevBody = prevPost.Body
				}
			}
			diskPost := *existing
			diskPost.Body = content.RestoreObsidianEmbedsForDisk(existing.Body, prevBody, linkedFile, attOpts)
			existing.ContentHash = store.SHA256Hex(diskPost.Title + "\n" + diskPost.Summary + "\n" + diskPost.Body)
			_, _ = content.WritePostAtomically(linkedFile, diskPost, extra)
			d.syncMu.Unlock()
		} else {
			existing.ContentHash = store.SHA256Hex(existing.Title + "\n" + existing.Summary + "\n" + existing.Body)
		}

		saved, err := d.cfg.Repo.UpsertPost(r.Context(), *existing)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if graduating {
			d.syncMu.Lock()
			mErr := content.MoveOrDeleteDraftFile(linkedFile, curArchiveDir)
			d.syncMu.Unlock()
			if mErr != nil {
				log.Printf("graduate obsidian draft %s warning: %v", linkedFile, mErr)
			}
		}
		if attRes.Uploaded > 0 || attRes.Promoted > 0 {
			d.broker.Publish("artifact.updated", "{}")
		}
		dto := saved.ToStudioPost()
		b, _ := json.Marshal(dto)
		d.broker.Publish("post.updated", string(b))
		if saved.Published {
			emitPublishedPostEvent(r.Context(), d.fleetEmitter, d.resolvePublicOrigin(), saved)
		}
		if wasPublished || saved.Published {
			d.schedulePublish("post.updated")
		}
		writeJSON(w, http.StatusOK, map[string]any{"post": dto})
	}))

	mux.HandleFunc("DELETE /api/posts/{id}", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		existing, err := d.cfg.Repo.GetPost(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if existing == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Post not found"})
			return
		}
		if err := d.cfg.Repo.DeletePost(r.Context(), existing.ID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if !existing.Published && strings.TrimSpace(existing.SourceFilePath) != "" {
			d.syncMu.Lock()
			mErr := content.MoveOrDeleteDraftFile(existing.SourceFilePath, "")
			d.syncMu.Unlock()
			if mErr != nil {
				log.Printf("remove deleted obsidian draft %s warning: %v", existing.SourceFilePath, mErr)
			}
		}
		d.broker.Publish("post.deleted", existing.ID)
		if existing.Published {
			d.schedulePublish("post.deleted")
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": existing.ID})
	}))

	mux.HandleFunc("POST /api/posts/sync-social-media", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		enricher := d.cfg.SocialMediaEnricher
		if enricher == nil {
			enricher = &ingest.SocialMediaEnricher{
				Repo:           d.cfg.Repo,
				MediaStore:     d.mediaStore,
				HTTPClient:     d.cfg.HTTPClient,
				BlueskyBaseURL: d.cfg.BlueskyBaseURL,
			}
		}
		tsReport, tsErr := ingest.RepairSocialTimestamps(r.Context(), d.cfg.Repo)
		if tsErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": tsErr.Error()})
			return
		}
		report, err := enricher.BackfillSocialPostMedia(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		metaReport, mErr := enricher.BackfillSocialMetadata(r.Context(), 0)
		if mErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": mErr.Error()})
			return
		}
		if tsReport.EventsRepaired > 0 {
			d.broker.Publish("event.projected", "{}")
			d.scheduleLiveEventsSync()
		}
		if tsReport.PostsRepaired > 0 || report.Enriched > 0 || metaReport.Updated > 0 {
			d.broker.Publish("post.updated", "{}")
			d.schedulePublish("social.media_backfilled")
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"checked":        report.Checked,
			"enriched":       report.Enriched,
			"noMedia":        report.NoMedia,
			"failed":         report.Failed,
			"postsRepaired":  tsReport.PostsRepaired,
			"eventsRepaired": tsReport.EventsRepaired,
			"metaUpdated":    metaReport.Updated,
		})
	}))
}

func emitPublishedPostEvent(ctx context.Context, emitter publish.FleetEventEmitter, publicOrigin string, post model.Post) {
	if emitter == nil || !post.Published {
		return
	}
	evType := "bigboi.post.published"
	label := "Post"
	switch strings.ToLower(strings.TrimSpace(post.Kind)) {
	case "thought":
		evType = "bigboi.thought.posted"
		label = "Thought"
	case "doc":
		evType = "bigboi.doc.published"
		label = "Doc"
	}
	postPath := "/blogs/" + url.PathEscape(post.Slug)
	if evType == "bigboi.doc.published" {
		postPath = "/docs/" + url.PathEscape(post.Slug)
	}
	var externalURL string
	var links []publish.FleetEventLink
	if u, err := url.Parse(strings.TrimSpace(publicOrigin)); err == nil && strings.EqualFold(u.Scheme, "https") && u.Host != "" {
		externalURL = strings.TrimRight(u.String(), "/") + postPath
		links = []publish.FleetEventLink{{
			Rel:      "source",
			Provider: "web",
			Label:    label,
			URL:      externalURL,
		}}
	}
	if emitErr := emitter.Emit(ctx, publish.FleetEventEnvelope{
		Type:      evType,
		Source:    "plugin:big-boi",
		Subject:   "bigboi:post:" + post.ID,
		Severity:  "info",
		Title:     post.Title,
		URL:       externalURL,
		Links:     links,
		DedupeKey: fmt.Sprintf("%s:%s:%s", evType, post.ID, post.ContentHash),
		Payload: map[string]any{
			"id":         post.ID,
			"slug":       post.Slug,
			"kind":       post.Kind,
			"summary":    post.Summary,
			"url":        postPath,
			"tags":       post.Tags,
			"visibility": "public",
		},
	}); emitErr != nil {
		log.Printf("emit %s warning: %v", evType, emitErr)
	}
}
