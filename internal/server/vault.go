package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/bdatdo0601/big-boi/internal/content"
	"github.com/bdatdo0601/big-boi/internal/vault"
)

func registerVaultRoutes(mux *http.ServeMux, d *serverDeps) {
	mux.HandleFunc("POST /internal/config-reload", d.requireLocalOrAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.VaultManager == nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "configured": false})
			return
		}
		if err := d.cfg.VaultManager.Reload(r.Context()); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		st := d.cfg.VaultManager.Status(r.Context())
		d.publishVaultStatus(st)
		d.publishSiteConfigUpdated()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": st})
	}))

	mux.HandleFunc("GET /api/config/vault", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		st := d.cfg.VaultManager.Status(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"config":       d.cfg.VaultManager.PluginConfig().Vault,
			"effective":    st.Effective,
			"source":       st.Source,
			"configSource": st.ConfigSource,
			"status":       st,
		})
	}))

	mux.HandleFunc("PUT /api/config/vault", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		var req vault.VaultConfig
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid vault config JSON"})
			return
		}
		if err := d.cfg.VaultManager.UpdateVaultConfig(r.Context(), req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		st := d.cfg.VaultManager.Status(r.Context())
		d.publishVaultStatus(st)
		writeJSON(w, http.StatusOK, map[string]any{
			"config":       d.cfg.VaultManager.PluginConfig().Vault,
			"effective":    st.Effective,
			"source":       st.Source,
			"configSource": st.ConfigSource,
			"status":       st,
		})
	}))

	mux.HandleFunc("GET /api/vault/status", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		writeJSON(w, http.StatusOK, d.cfg.VaultManager.Status(r.Context()))
	}))

	mux.HandleFunc("POST /api/vault/resync", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		st, err := d.cfg.VaultManager.TriggerResync(r.Context())
		d.publishVaultStatus(st)
		if err != nil {
			statusCode := http.StatusInternalServerError
			if errors.Is(err, vault.ErrVaultNotConfigured) {
				statusCode = http.StatusBadRequest
			}
			writeJSON(w, statusCode, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, st)
	}))

	mux.HandleFunc("POST /api/vault/sync/restart", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		st := d.cfg.VaultManager.RestartSync(r.Context())
		d.publishVaultStatus(st)
		writeJSON(w, http.StatusOK, st)
	}))

	mux.HandleFunc("GET /internal/stream/vault-inbox", d.requireLocalOrAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.InboxTriager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "inbox triager not initialized"})
			return
		}
		d.cfg.InboxTriager.StreamHandler().ServeHTTP(w, r)
	}))

	mux.HandleFunc("GET /api/vault/inbox/triage", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.InboxTriager == nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"runs":        []vault.TriageRun{},
				"queuedCount": 0,
				"enabled":     false,
				"defaultMode": "suggest",
			})
			return
		}
		statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
		runs, queuedCount, err := d.cfg.InboxTriager.ListRuns(r.Context(), statusFilter, 100)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		enabled := false
		defaultMode := "suggest"
		if d.cfg.VaultManager != nil {
			eff := d.cfg.VaultManager.EffectiveConfig()
			enabled = eff.Enabled && eff.Inbox.Enabled
			defaultMode = eff.Inbox.DefaultMode
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"runs":        runs,
			"queuedCount": queuedCount,
			"enabled":     enabled,
			"defaultMode": defaultMode,
		})
	}))

	mux.HandleFunc("POST /api/vault/inbox/scan", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.InboxTriager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "inbox triager not initialized"})
			return
		}
		scanned, err := d.cfg.InboxTriager.ScanInboxNow(r.Context())
		if err != nil {
			statusCode := http.StatusInternalServerError
			if errors.Is(err, vault.ErrVaultNotConfigured) {
				statusCode = http.StatusBadRequest
			}
			writeJSON(w, statusCode, map[string]string{"error": err.Error()})
			return
		}
		runs, queuedCount, _ := d.cfg.InboxTriager.ListRuns(r.Context(), "", 100)
		writeJSON(w, http.StatusOK, map[string]any{
			"scanned":     scanned,
			"queuedCount": queuedCount,
			"runs":        runs,
		})
	}))

	mux.HandleFunc("POST /api/vault/inbox/triage/{id}/apply", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.InboxTriager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "inbox triager not initialized"})
			return
		}
		run, err := d.cfg.InboxTriager.ApplyRun(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(run)
		d.broker.Publish("vault.triage.updated", string(b))
		writeJSON(w, http.StatusOK, run)
	}))

	mux.HandleFunc("POST /api/vault/inbox/triage/{id}/undo", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.InboxTriager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "inbox triager not initialized"})
			return
		}
		run, err := d.cfg.InboxTriager.UndoRun(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(run)
		d.broker.Publish("vault.triage.updated", string(b))
		writeJSON(w, http.StatusOK, run)
	}))

	mux.HandleFunc("POST /api/vault/inbox/triage/{id}/escalate", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.InboxTriager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "inbox triager not initialized"})
			return
		}
		var req struct {
			Reason string `json:"reason"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req)
		}
		run, err := d.cfg.InboxTriager.EscalateRun(r.Context(), r.PathValue("id"), req.Reason)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(run)
		d.broker.Publish("vault.triage.updated", string(b))
		writeJSON(w, http.StatusOK, run)
	}))

	mux.HandleFunc("POST /api/vault/inbox/triage/{id}/dismiss", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.InboxTriager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "inbox triager not initialized"})
			return
		}
		run, err := d.cfg.InboxTriager.DismissRun(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(run)
		d.broker.Publish("vault.triage.updated", string(b))
		writeJSON(w, http.StatusOK, run)
	}))

	mux.HandleFunc("POST /api/vault/inbox/triage/{id}/retry", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.InboxTriager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "inbox triager not initialized"})
			return
		}
		run, err := d.cfg.InboxTriager.RetryRun(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(run)
		d.broker.Publish("vault.triage.updated", string(b))
		writeJSON(w, http.StatusOK, run)
	}))

	mux.HandleFunc("POST /api/obsidian/sync", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RetryMissingPosters bool `json:"retryMissingPosters"`
		}
		if r.Body != nil {
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
				return
			}
		}
		qRetry := strings.TrimSpace(r.URL.Query().Get("retryMissingPosters"))
		retryMissing := req.RetryMissingPosters || strings.EqualFold(qRetry, "true") || qRetry == "1"

		d.syncMu.Lock()
		defer d.syncMu.Unlock()

		curVaultRoot, curDraftsDir, _, curMediaDir, curDocsDir := d.effectiveObsidianDirs()
		draftsRes, err := content.SyncObsidianDraftsFolder(r.Context(), curDraftsDir, d.cfg.Repo)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		mediaRes, err := content.SyncObsidianMediaFolderWithOptions(
			r.Context(),
			curMediaDir,
			d.cfg.Repo,
			d.mediaStore,
			d.posterFetcher,
			content.MediaSyncOptions{RetryNotFound: retryMissing},
		)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		docsRes, _, err := content.SyncObsidianDocsFolderWithResult(r.Context(), curDocsDir, d.cfg.Repo, "")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		attRes, err := content.SyncObsidianAttachmentsWithOptions(r.Context(), content.AttachmentSyncOptions{
			VaultRoot:     curVaultRoot,
			PostsDir:      curDraftsDir,
			DocsDir:       curDocsDir,
			HEICConverter: d.heicConverter,
		}, d.cfg.Repo, d.mediaStore)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		attCount := attRes.Uploaded + attRes.Promoted
		out := map[string]any{
			"drafts":            draftsRes,
			"media":             mediaRes,
			"docs":              docsRes,
			"docsSynced":        docsRes.Total,
			"attachmentsSynced": attCount,
			"attachments":       attRes,
		}
		b, _ := json.Marshal(out)
		d.broker.Publish("obsidian.synced", string(b))
		if draftsRes.Synced > 0 || draftsRes.Deleted > 0 || attRes.RewrittenPosts > 0 {
			d.broker.Publish("post.updated", "{}")
		}
		if mediaRes.Synced > 0 || mediaRes.Deleted > 0 || mediaRes.PostersLoaded > 0 {
			d.broker.Publish("media.updated", "{}")
		}
		if docsRes.Synced > 0 || docsRes.Deleted > 0 || attRes.RewrittenDocs > 0 {
			d.broker.Publish("doc.updated", "{}")
		}
		if attRes.Uploaded > 0 || attRes.Promoted > 0 {
			d.broker.Publish("artifact.updated", "{}")
		}
		if mediaRes.Synced > 0 || mediaRes.Deleted > 0 || mediaRes.PostersLoaded > 0 ||
			docsRes.Synced > 0 || docsRes.Deleted > 0 || attRes.PublicChanged {
			d.schedulePublish("obsidian.synced")
		}
		writeJSON(w, http.StatusOK, out)
	}))

	mux.HandleFunc("GET /api/docs", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		docs, err := d.cfg.Repo.ListDocs(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		graph := content.BuildDocGraph(docs, time.Now().UTC().Format(time.RFC3339))
		writeJSON(w, http.StatusOK, map[string]any{"docs": docs, "graph": graph})
	}))
}
