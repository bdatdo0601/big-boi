package server

import (
	"encoding/json"
	"net/http"

	"github.com/bdatdo0601/big-boi/internal/publish"
)

func registerPublishRoutes(mux *http.ServeMux, d *serverDeps) {
	mux.HandleFunc("GET /api/publish/status", d.requireAuth(func(w http.ResponseWriter, _ *http.Request) {
		if d.cfg.AutoPublisher != nil {
			writeJSON(w, http.StatusOK, d.cfg.AutoPublisher.Status())
			return
		}
		writeJSON(w, http.StatusOK, publish.AutoPublishStatus{
			Enabled: false,
			State:   "idle",
		})
	}))

	mux.HandleFunc("POST /api/publish", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.AutoPublisher != nil {
			outcome, err := d.cfg.AutoPublisher.PublishNow(r.Context(), "studio.manual")
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			if d.cfg.OnPublish != nil {
				d.cfg.OnPublish(r.Context())
			}
			writeJSON(w, http.StatusOK, outcome)
			return
		}
		pubCfg := d.cfg.PublishConfig
		pubCfg.Repo = d.cfg.Repo
		pubCfg.Trigger = "studio.manual"
		if pubCfg.FleetEmitter == nil {
			pubCfg.FleetEmitter = d.cfg.FleetEmitter
		}
		d.publishMu.Lock()
		outcome, err := publish.PublishSite(r.Context(), pubCfg)
		d.publishMu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if d.cfg.OnPublish != nil {
			d.cfg.OnPublish(r.Context())
		}
		b, _ := json.Marshal(outcome)
		d.broker.Publish("site.published", string(b))
		writeJSON(w, http.StatusOK, outcome)
	}))
}
