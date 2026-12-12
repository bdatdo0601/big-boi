package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/bdatdo0601/big-boi/internal/model"
	"github.com/bdatdo0601/big-boi/internal/publish"
)

func registerPortfolioRoutes(mux *http.ServeMux, d *serverDeps) {
	mux.HandleFunc("GET /api/portfolio", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		mp, hash, err := d.cfg.Repo.GetPortfolio(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		var hashPtr *string
		if hash != "" {
			hashPtr = &hash
		}
		writeJSON(w, http.StatusOK, map[string]any{"portfolio": mp, "contentHash": hashPtr})
	}))

	mux.HandleFunc("PUT /api/portfolio", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var mp model.MasterPortfolio
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&mp); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid portfolio JSON"})
			return
		}
		hash, err := d.cfg.Repo.SavePortfolio(r.Context(), mp)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if d.fleetEmitter != nil {
			_ = d.fleetEmitter.Emit(r.Context(), publish.FleetEventEnvelope{
				Type:      "bigboi.portfolio.updated",
				Source:    "plugin:big-boi",
				Subject:   "portfolio/master",
				Severity:  "info",
				Title:     "Updated master portfolio",
				DedupeKey: "portfolio:" + hash,
				Payload:   map[string]any{"visibility": "public", "contentHash": hash},
			})
		}
		d.broker.Publish("portfolio.updated", fmt.Sprintf(`{"contentHash":%q}`, hash))
		d.schedulePublish("portfolio.updated")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "contentHash": hash})
	}))
}
