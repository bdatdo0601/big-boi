package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/fleetassistant"
	"github.com/bdatdo0601/big-boi/internal/integrations"
	"github.com/bdatdo0601/big-boi/internal/store"
)

func TestFleetHooksEndpointOfflineAndLiveFleet(t *testing.T) {
	t.Parallel()
	ls, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ls.Close() })
	repo := store.NewRepository(ls)
	tmp := t.TempDir()
	intStore := integrations.NewStore(tmp, "test-secret", integrations.EnvDefaults{})

	// 1. Offline mode (FleetAssistant == nil): degrades gracefully to local manifest + live tools.
	hOffline := NewHandler(Config{
		Repo:              repo,
		DataDir:           tmp,
		IntegrationsStore: intStore,
		Auth:              auth.Config{SessionSecret: "test-secret", DevBypassAuth: true},
	})
	recOffline := httptest.NewRecorder()
	hOffline.ServeHTTP(recOffline, httptest.NewRequest(http.MethodGet, "/api/fleet-hooks", nil))
	if recOffline.Code != http.StatusOK {
		t.Fatalf("GET /api/fleet-hooks offline status=%d body=%s", recOffline.Code, recOffline.Body.String())
	}
	var offlineResp FleetHooksResponse
	if err := json.Unmarshal(recOffline.Body.Bytes(), &offlineResp); err != nil {
		t.Fatal(err)
	}
	if offlineResp.Fleet.Reachable {
		t.Fatalf("expected fleet.reachable=false when FleetAssistant is nil")
	}
	if len(offlineResp.MCPServers) != 5 {
		t.Fatalf("expected 5 MCP servers, got %d", len(offlineResp.MCPServers))
	}
	if len(offlineResp.Skills) != 5 {
		t.Fatalf("expected 5 embedded skills, got %d", len(offlineResp.Skills))
	}

	var msgServer *FleetHookMCPServer
	for i := range offlineResp.MCPServers {
		if offlineResp.MCPServers[i].Name == "big-boi-messages" {
			msgServer = &offlineResp.MCPServers[i]
			break
		}
	}
	if msgServer == nil {
		t.Fatalf("missing big-boi-messages server in response")
	}
	if !msgServer.LocalReady || len(msgServer.Tools) != 7 {
		t.Fatalf("expected big-boi-messages localReady=true with 7 tools, got ready=%v tools=%d err=%q", msgServer.LocalReady, len(msgServer.Tools), msgServer.LocalError)
	}
	if !slices.Contains(msgServer.LinkedProviders, "imessage") || !slices.Contains(msgServer.LinkedProviders, "signal") || !slices.Contains(msgServer.LinkedProviders, "gmessages") {
		t.Fatalf("unexpected linkedProviders for big-boi-messages: %+v", msgServer.LinkedProviders)
	}
	if !slices.Contains(msgServer.LinkedSkills, "big-boi-messages") {
		t.Fatalf("expected big-boi-messages linked skill, got %+v", msgServer.LinkedSkills)
	}
	var sawApprovalTool bool
	for _, tl := range msgServer.Tools {
		if tl.Name == "messages_send_message" {
			sawApprovalTool = tl.RequiresApproval && !tl.ReadOnly
		}
	}
	if !sawApprovalTool {
		t.Fatalf("expected messages_send_message to require approval and not be readOnly")
	}

	// 2. Live Fleet mock: enriches MCPServers and Skills with Fleet hook status.
	fleetMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/assistant/mcp":
			_, _ = w.Write([]byte(`{
				"statuses": [
					{"name":"big-boi","transport":"streamable-http","load_mode":"default","enabled":true,"connected":true,"tool_count":14},
					{"name":"big-boi-messages","transport":"streamable-http","load_mode":"on_demand","enabled":true,"dormant":true,"tool_count":7}
				]
			}`))
		case "/v1/assistant/skills":
			_, _ = w.Write([]byte(`{
				"skills": [
					{"name":"big-boi","source":"plugin:big-boi"},
					{"name":"big-boi-messages","source":"plugin:big-boi"}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer fleetMock.Close()

	hLive := NewHandler(Config{
		Repo:              repo,
		DataDir:           tmp,
		IntegrationsStore: intStore,
		FleetAssistant:    fleetassistant.NewClient(fleetMock.URL, "adm-tok"),
		FleetUIURL:        "https://fleet.example.com",
		Auth:              auth.Config{SessionSecret: "test-secret", DevBypassAuth: true},
	})
	recLive := httptest.NewRecorder()
	hLive.ServeHTTP(recLive, httptest.NewRequest(http.MethodGet, "/api/fleet-hooks", nil))
	if recLive.Code != http.StatusOK {
		t.Fatalf("GET /api/fleet-hooks live status=%d body=%s", recLive.Code, recLive.Body.String())
	}
	var liveResp FleetHooksResponse
	if err := json.Unmarshal(recLive.Body.Bytes(), &liveResp); err != nil {
		t.Fatal(err)
	}
	if !liveResp.Fleet.Reachable || liveResp.Fleet.FleetURL != "https://fleet.example.com" {
		t.Fatalf("unexpected fleet header: %+v", liveResp.Fleet)
	}

	bySrv := make(map[string]FleetHookMCPServer, len(liveResp.MCPServers))
	for _, s := range liveResp.MCPServers {
		bySrv[s.Name] = s
	}
	if !bySrv["big-boi"].FleetHooked || bySrv["big-boi"].FleetState != "connected" || bySrv["big-boi"].FleetToolCount != 14 {
		t.Fatalf("unexpected big-boi Fleet hook status: %+v", bySrv["big-boi"])
	}
	if !bySrv["big-boi-messages"].FleetHooked || bySrv["big-boi-messages"].FleetState != "dormant" || bySrv["big-boi-messages"].FleetToolCount != 7 {
		t.Fatalf("unexpected big-boi-messages Fleet hook status: %+v", bySrv["big-boi-messages"])
	}
	if bySrv["big-boi-github"].FleetHooked {
		t.Fatalf("did not expect unmocked big-boi-github to be marked fleetHooked")
	}

	bySkill := make(map[string]FleetHookSkill, len(liveResp.Skills))
	for _, sk := range liveResp.Skills {
		bySkill[sk.Name] = sk
	}
	if !bySkill["big-boi-messages"].FleetHooked || bySkill["big-boi-messages"].FleetSource != "plugin:big-boi" {
		t.Fatalf("unexpected big-boi-messages skill hook status: %+v", bySkill["big-boi-messages"])
	}
}
