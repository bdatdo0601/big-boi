package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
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

	registerWikiFederationRoutes(mux, d)
	registerVaultSignalsRoutes(mux, d)
}

func registerWikiFederationRoutes(mux *http.ServeMux, d *serverDeps) {
	const personalWikiID = "personal"
	const personalWikiName = "Personal Notes"
	const personalWikiDomain = "Personal life, people, conversations, daily logs, career, companies, media, budgeting, travel, and personal notes."

	handleSearch := func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		var req struct {
			Query      string `json:"query"`
			Limit      int    `json:"limit"`
			PathPrefix string `json:"path_prefix"`
		}
		if r.Method == http.MethodPost && r.Body != nil {
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
				return
			}
		} else {
			req.Query = r.URL.Query().Get("query")
			if req.Query == "" {
				req.Query = r.URL.Query().Get("q")
			}
			req.PathPrefix = r.URL.Query().Get("path_prefix")
			if limRaw := strings.TrimSpace(r.URL.Query().Get("limit")); limRaw != "" {
				if n, err := strconv.Atoi(limRaw); err == nil {
					req.Limit = n
				}
			}
		}
		if strings.TrimSpace(req.Query) == "" {
			writeJSON(w, http.StatusOK, map[string]any{
				"wiki_id": personalWikiID,
				"name":    personalWikiName,
				"hits":    []vault.SearchHit{},
			})
			return
		}
		hits, err := d.cfg.VaultManager.SearchWithOptions(r.Context(), req.Query, req.Limit, vault.SearchOptions{
			PathPrefix: req.PathPrefix,
		})
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, vault.ErrVaultNotConfigured) {
				status = http.StatusBadRequest
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		if hits == nil {
			hits = []vault.SearchHit{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"wiki_id": personalWikiID,
			"name":    personalWikiName,
			"hits":    hits,
		})
	}
	mux.HandleFunc("GET /internal/wiki/search", d.requireLocalOrAuth(handleSearch))
	mux.HandleFunc("POST /internal/wiki/search", d.requireLocalOrAuth(d.requireJSONPost(handleSearch)))

	mux.HandleFunc("GET /internal/wiki/index", d.requireLocalOrAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		summary, err := d.cfg.VaultManager.BuildWikiIndexSummary(4096)
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, vault.ErrVaultNotConfigured) {
				status = http.StatusBadRequest
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"wiki_id": personalWikiID,
			"name":    personalWikiName,
			"domain":  personalWikiDomain,
			"summary": summary,
		})
	}))

	mux.HandleFunc("POST /internal/wiki/ingest", d.requireLocalOrAuth(d.requireJSONPost(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.VaultManager == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "vault manager not initialized"})
			return
		}
		eff := d.cfg.VaultManager.EffectiveConfig()
		if !eff.Enabled || eff.VaultDir == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": vault.ErrVaultNotConfigured.Error()})
			return
		}
		if eff.ReadOnly {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": vault.ErrVaultReadOnly.Error()})
			return
		}
		var req struct {
			Title   string   `json:"title"`
			Content string   `json:"content"`
			Kind    string   `json:"kind"`
			Source  string   `json:"source"`
			Tags    []string `json:"tags"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if strings.TrimSpace(req.Content) == "" && strings.TrimSpace(req.Title) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title or content is required"})
			return
		}

		kind := strings.ToLower(strings.TrimSpace(req.Kind))
		if kind == "signal" && d.cfg.SignalPipeline != nil {
			accepted, reason, err := d.cfg.SignalPipeline.IngestFleetEvent(r.Context(), vault.IncomingSignalEvent{
				Type:    "bigboi.wiki.signal",
				Source:  cmp.Or(strings.TrimSpace(req.Source), "fleet-assistant"),
				Title:   req.Title,
				Summary: req.Content,
			})
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"wiki_id":  personalWikiID,
				"status":   reason,
				"accepted": accepted,
			})
			return
		}

		stem := vault.SanitizeNoteFilename(cmp.Or(strings.TrimSpace(req.Title), "fleet-capture-"+time.Now().UTC().Format("20060102-150405")))
		inboxSub := cmp.Or(strings.Trim(eff.Inbox.InboxSubpath, "/"), "Inbox")
		targetRel := path.Join(inboxSub, stem+".md")
		if _, _, _, existsErr := d.cfg.VaultManager.ReadFile(targetRel, 64); existsErr == nil {
			targetRel = path.Join(inboxSub, fmt.Sprintf("%s-%s.md", stem, time.Now().UTC().Format("150405")))
		}

		var md strings.Builder
		if len(req.Tags) > 0 || strings.TrimSpace(req.Source) != "" {
			md.WriteString("---\n")
			if strings.TrimSpace(req.Source) != "" {
				fmt.Fprintf(&md, "source: %q\n", strings.TrimSpace(req.Source))
			}
			if len(req.Tags) > 0 {
				quoted := make([]string, 0, len(req.Tags))
				for _, t := range req.Tags {
					if clean := strings.TrimSpace(t); clean != "" {
						quoted = append(quoted, fmt.Sprintf("%q", clean))
					}
				}
				if len(quoted) > 0 {
					fmt.Fprintf(&md, "tags: [%s]\n", strings.Join(quoted, ", "))
				}
			}
			md.WriteString("---\n\n")
		}
		if strings.TrimSpace(req.Title) != "" {
			fmt.Fprintf(&md, "# %s\n\n", strings.TrimSpace(req.Title))
		}
		md.WriteString(strings.TrimSpace(req.Content))
		md.WriteByte('\n')

		savedPath, err := d.cfg.VaultManager.WriteFile(r.Context(), targetRel, md.String())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if d.cfg.InboxTriager != nil && eff.Inbox.Enabled {
			d.cfg.InboxTriager.NotifyInboxChanges(r.Context(), eff, []string{savedPath})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"wiki_id": personalWikiID,
			"status":  "saved",
			"path":    savedPath,
		})
	})))
}

func registerVaultSignalsRoutes(mux *http.ServeMux, d *serverDeps) {
	mux.HandleFunc("GET /api/vault/signals/status", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.SignalPipeline == nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"configured": false,
				"stats":      vault.SignalsStats{},
			})
			return
		}
		stats, err := d.cfg.SignalPipeline.Stats(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		var enabled bool
		if d.cfg.VaultManager != nil {
			eff := d.cfg.VaultManager.EffectiveConfig()
			enabled = eff.Enabled && eff.Signals.Enabled
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"configured": true,
			"enabled":    enabled,
			"stats":      stats,
		})
	}))

	mux.HandleFunc("GET /api/vault/signals/runs", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.SignalPipeline == nil {
			writeJSON(w, http.StatusOK, map[string]any{"runs": []vault.SignalRun{}})
			return
		}
		status := strings.TrimSpace(r.URL.Query().Get("status"))
		limit := 50
		if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
			if n, err := strconv.Atoi(rawLim); err == nil && n > 0 {
				limit = n
			}
		}
		runs, err := d.cfg.SignalPipeline.ListRuns(r.Context(), status, limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if runs == nil {
			runs = []vault.SignalRun{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
	}))

	mux.HandleFunc("POST /api/vault/signals/flush", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.SignalPipeline == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "signal pipeline not initialized"})
			return
		}
		runs, err := d.cfg.SignalPipeline.FlushNow(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if runs == nil {
			runs = []vault.SignalRun{}
		}
		d.broker.Publish("vault.signals.updated", "{}")
		writeJSON(w, http.StatusOK, map[string]any{"runs": runs, "processed": len(runs)})
	}))

	mux.HandleFunc("POST /api/vault/signals/runs/{id}/undo", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.SignalPipeline == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "signal pipeline not initialized"})
			return
		}
		run, err := d.cfg.SignalPipeline.UndoRun(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b, _ := json.Marshal(run)
		d.broker.Publish("vault.signals.updated", string(b))
		writeJSON(w, http.StatusOK, run)
	}))

	mux.HandleFunc("GET /api/vault/people", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.SignalPipeline == nil {
			writeJSON(w, http.StatusOK, map[string]any{"people": []vault.PersonRecord{}})
			return
		}
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		limit := 100
		if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
			if n, err := strconv.Atoi(rawLim); err == nil && n > 0 {
				limit = n
			}
		}
		people, err := d.cfg.SignalPipeline.ListPeople(r.Context(), query, limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if people == nil {
			people = []vault.PersonRecord{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"people": people})
	}))

	mux.HandleFunc("POST /api/vault/people/merge", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.SignalPipeline == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "signal pipeline not initialized"})
			return
		}
		var req struct {
			KeepID  string `json:"keepId"`
			MergeID string `json:"mergeId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		merged, err := d.cfg.SignalPipeline.MergePeople(r.Context(), req.KeepID, req.MergeID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		d.broker.Publish("vault.signals.updated", "{}")
		writeJSON(w, http.StatusOK, merged)
	}))

	mux.HandleFunc("POST /api/vault/people/{id}/mute", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.SignalPipeline == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "signal pipeline not initialized"})
			return
		}
		var req struct {
			Muted bool `json:"muted"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		updated, err := d.cfg.SignalPipeline.SetPersonMuted(r.Context(), r.PathValue("id"), req.Muted)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		d.broker.Publish("vault.signals.updated", "{}")
		writeJSON(w, http.StatusOK, updated)
	}))
}
