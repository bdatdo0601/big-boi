package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/bdatdo0601/big-boi/internal/fleetassistant"
)

func registerAssistantRoutes(mux *http.ServeMux, d *serverDeps) {
	mux.HandleFunc("GET /api/assistant/channels", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.FleetAssistant == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Fleet Assistant is not configured. Set FLEET_API_URL to connect to Fleet."})
			return
		}
		channels, err := d.cfg.FleetAssistant.ListChannels(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"channels": channels})
	}))

	mux.HandleFunc("GET /api/assistant/messages", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.FleetAssistant == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Fleet Assistant is not configured. Set FLEET_API_URL to connect to Fleet."})
			return
		}
		ch := strings.TrimSpace(r.URL.Query().Get("channel"))
		topicID := strings.TrimSpace(r.URL.Query().Get("topic_id"))
		limit := 50
		if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
			if parsed, pErr := strconv.Atoi(rawLimit); pErr == nil && parsed > 0 {
				limit = parsed
			}
		}
		res, err := d.cfg.FleetAssistant.GetMessages(r.Context(), ch, topicID, limit)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("POST /api/assistant/messages", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.FleetAssistant == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Fleet Assistant is not configured. Set FLEET_API_URL to connect to Fleet."})
			return
		}
		var req fleetassistant.PostMessageRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if strings.TrimSpace(req.Content) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "content is required"})
			return
		}
		if ch := strings.TrimSpace(req.Channel); ch != "" && ch != "general" {
			_ = d.cfg.FleetAssistant.EnsureChannel(r.Context(), ch, "#"+ch, "Big Boi assistant channel")
		}
		res, err := d.cfg.FleetAssistant.PostMessage(r.Context(), req)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, res)
	}))

	mux.HandleFunc("POST /api/assistant/channels/{id}/cancel", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.FleetAssistant == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Fleet Assistant is not configured. Set FLEET_API_URL to connect to Fleet."})
			return
		}
		var req struct {
			TopicID     string `json:"topic_id"`
			ClearQueued bool   `json:"clear_queued"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
		}
		if err := d.cfg.FleetAssistant.CancelRun(r.Context(), r.PathValue("id"), req.TopicID, req.ClearQueued); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))

	mux.HandleFunc("GET /api/assistant/stream", d.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.FleetAssistant == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Fleet Assistant is not configured. Set FLEET_API_URL to connect to Fleet."})
			return
		}
		if err := d.cfg.FleetAssistant.ProxyStream(r.Context(), w, r); err != nil && w.Header().Get("Content-Type") == "" {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		}
	}))
}
