package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/auth"
	"github.com/bdatdo0601/big-boi/internal/integrations"
	"github.com/bdatdo0601/big-boi/internal/publish"
	"github.com/bdatdo0601/big-boi/internal/store"
)

type spyIntegrationEmitter struct {
	events []publish.FleetEventEnvelope
}

func (s *spyIntegrationEmitter) Emit(_ context.Context, evt publish.FleetEventEnvelope) error {
	s.events = append(s.events, evt)
	return nil
}

func TestIntegrationRoutesMCPWebhookPullAndStudioCRUD(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	emitter := &spyIntegrationEmitter{}
	intStore := integrations.NewStore(t.TempDir(), "test-session-secret", integrations.EnvDefaults{
		GoogleClientID:      "cid",
		GoogleClientSecret:  "csec",
		GoogleRedirectURI:   "https://bigboi.fleet.datbdo.com/api/integrations/gsuite/oauth/callback",
		GitHubToken:         "ghp_default",
		GitHubWebhookSecret: "wh_secret_123",
		GitHubUsername:      "bdatdo0601",
		GoogleFlightsMCPBin: "none",
	})

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "test-session-secret",
			DevBypassAuth: true,
		},
		FleetEmitter:      emitter,
		IntegrationsStore: intStore,
	})

	// 1. Studio GET /api/integrations returns all 8 grouped providers with redacted secrets.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/integrations", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/integrations expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "ghp_default") || strings.Contains(rec.Body.String(), "wh_secret_123") {
		t.Fatalf("GET /api/integrations leaked raw secret: %s", rec.Body.String())
	}
	var listResp struct {
		Providers []IntegrationProviderSummary `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode /api/integrations: %v", err)
	}
	if len(listResp.Providers) != 9 {
		t.Fatalf("expected 9 providers, got %d", len(listResp.Providers))
	}

	// 2. Add a second GitHub account via POST /api/integrations/github/accounts.
	recAdd := httptest.NewRecorder()
	h.ServeHTTP(recAdd, newLocalJSONPost("/api/integrations/github/accounts", `{"id":"work","label":"Work GitHub","username":"dat-work","apiKey":"ghp_work_secret","default":false}`))
	if recAdd.Code != http.StatusOK || strings.Contains(recAdd.Body.String(), "ghp_work_secret") {
		t.Fatalf("POST account failed or leaked secret: %d %s", recAdd.Code, recAdd.Body.String())
	}

	// 3. Domain MCP endpoints respond to tools/list.
	for _, path := range []string{"/mcp/gsuite", "/mcp/github", "/mcp/doordash", "/mcp/messages"} {
		mcpRec := httptest.NewRecorder()
		h.ServeHTTP(mcpRec, newLocalJSONPost(path, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		if mcpRec.Code != http.StatusOK || !strings.Contains(mcpRec.Body.String(), `"tools"`) {
			t.Fatalf("POST %s tools/list unexpected: %d %s", path, mcpRec.Code, mcpRec.Body.String())
		}
	}

	// 4. GitHub forwarded webhook verifies HMAC signature and emits to Fleet.
	whBody := []byte(`{"action":"published","release":{"tag_name":"v2.1.0","html_url":"https://github.com/bdatdo0601/big-boi/releases/tag/v2.1.0"},"repository":{"full_name":"bdatdo0601/big-boi","private":false},"sender":{"login":"bdatdo0601"}}`)
	reqBad := httptest.NewRequest(http.MethodPost, "/internal/webhooks/github", strings.NewReader(string(whBody)))
	reqBad.RemoteAddr = "127.0.0.1:12345"
	reqBad.Header.Set("X-GitHub-Event", "release")
	reqBad.Header.Set("X-Hub-Signature-256", "sha256=deadbeef")
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on invalid webhook signature, got %d", recBad.Code)
	}

	mac := hmac.New(sha256.New, []byte("wh_secret_123"))
	_, _ = mac.Write(whBody)
	reqGood := httptest.NewRequest(http.MethodPost, "/internal/webhooks/github", strings.NewReader(string(whBody)))
	reqGood.RemoteAddr = "127.0.0.1:12345"
	reqGood.Header.Set("Content-Type", "application/json")
	reqGood.Header.Set("X-GitHub-Event", "release")
	reqGood.Header.Set("X-GitHub-Delivery", "rel-1")
	reqGood.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	recGood := httptest.NewRecorder()
	h.ServeHTTP(recGood, reqGood)
	if recGood.Code != http.StatusOK || len(emitter.events) != 1 || emitter.events[0].Type != "bigboi.github.release" {
		t.Fatalf("expected verified webhook emission, got status=%d events=%+v body=%s", recGood.Code, emitter.events, recGood.Body.String())
	}

	// 5. Pull endpoints return empty events cleanly when no gsuite/doordash token is active.
	for _, pullPath := range []string{"/internal/pull/gsuite", "/internal/pull/doordash"} {
		pullReq := httptest.NewRequest(http.MethodPost, pullPath, strings.NewReader(`{}`))
		pullReq.RemoteAddr = "127.0.0.1:12345"
		pullRec := httptest.NewRecorder()
		h.ServeHTTP(pullRec, pullReq)
		if pullRec.Code != http.StatusOK || !strings.Contains(pullRec.Body.String(), `"events":[]`) {
			t.Fatalf("POST %s expected 200 empty events, got %d %s", pullPath, pullRec.Code, pullRec.Body.String())
		}
	}

	// 6. Toggle and delete work account.
	patchRec := httptest.NewRecorder()
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/integrations/github/accounts/work", strings.NewReader(`{"enabled":false}`))
	patchReq.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK || !strings.Contains(patchRec.Body.String(), `"enabled":false`) {
		t.Fatalf("PATCH account unexpected: %d %s", patchRec.Code, patchRec.Body.String())
	}

	delRec := httptest.NewRecorder()
	h.ServeHTTP(delRec, httptest.NewRequest(http.MethodDelete, "/api/integrations/github/accounts/work", nil))
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE account unexpected: %d %s", delRec.Code, delRec.Body.String())
	}

	// 7. GitHub OAuth start & DoorDash CLI sign-in endpoints.
	ddClient := integrations.NewDoorDashClient(intStore, nil)
	ddClient.ExecFn = func(_ context.Context, _ string, args []string, _ []string) (string, string, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "export-token --start") {
			return `{"authorize_url":"https://identity.doordash.com/start"}`, "", nil
		}
		return `{"access_token":"dd_tok_srv","expires_at":"2026-12-14T00:00:00Z"}`, "", nil
	}
	intStore2 := integrations.NewStore(t.TempDir(), "s", integrations.EnvDefaults{
		GitHubClientID:      "gh-cid",
		GitHubClientSecret:  "gh-csec",
		GitHubRedirectURI:   "https://bigboi.fleet.datbdo.com/api/integrations/github/oauth/callback",
		DoorDashCLIBin:      "/bin/sh",
		GoogleFlightsMCPBin: "none",
	})
	ddClient2 := integrations.NewDoorDashClient(intStore2, nil)
	ddClient2.ExecFn = ddClient.ExecFn
	h2 := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "s",
			DevBypassAuth: true,
		},
		IntegrationsStore: intStore2,
		DoorDashClient:    ddClient2,
	})

	ghStartRec := httptest.NewRecorder()
	h2.ServeHTTP(ghStartRec, httptest.NewRequest(http.MethodGet, "/api/integrations/github/oauth/start?format=json", nil))
	if ghStartRec.Code != http.StatusOK || !strings.Contains(ghStartRec.Body.String(), "github.com/login/oauth/authorize") {
		t.Fatalf("GET github oauth start unexpected: %d %s", ghStartRec.Code, ghStartRec.Body.String())
	}

	ddStartRec := httptest.NewRecorder()
	h2.ServeHTTP(ddStartRec, newLocalJSONPost("/api/integrations/doordash/auth/start", `{"accountId":"personal","label":"Personal DD"}`))
	if ddStartRec.Code != http.StatusOK || !strings.Contains(ddStartRec.Body.String(), "https://identity.doordash.com/start") {
		t.Fatalf("POST doordash auth start unexpected: %d %s", ddStartRec.Code, ddStartRec.Body.String())
	}

	ddFinishRec := httptest.NewRecorder()
	h2.ServeHTTP(ddFinishRec, newLocalJSONPost("/api/integrations/doordash/auth/finish", `{"accountId":"personal","label":"Personal DD","callbackUrl":"http://127.0.0.1:9999/cb?code=1"}`))
	if ddFinishRec.Code != http.StatusOK || strings.Contains(ddFinishRec.Body.String(), "dd_tok_srv") || !strings.Contains(ddFinishRec.Body.String(), `"hasToken":true`) {
		t.Fatalf("POST doordash auth finish unexpected: %d %s", ddFinishRec.Code, ddFinishRec.Body.String())
	}
}

func TestGSuiteIntegrationsRouteWithMapsAndFlights(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	tmp := t.TempDir()
	script := `#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*)
      id=$(printf '%s\n' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-03-26","capabilities":{"tools":{}}}}\n' "$id"
      ;;
    *'"method":"tools/list"'*)
      id=$(printf '%s\n' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
      printf '{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"search_flights","description":"Search flights","inputSchema":{"type":"object"}}]}}\n' "$id"
      ;;
  esac
done
`

	mapsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "srv-sess")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"result":{"protocolVersion":"2025-03-26","capabilities":{"tools":{}}}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"result":{"tools":[{"name":"search_places","description":"Search places","inputSchema":{"type":"object"}}]}}`))
		}
	}))
	defer mapsSrv.Close()

	intStore := integrations.NewStore(tmp, "s", integrations.EnvDefaults{
		GoogleMapsAPIKey: "maps-test-key",
		GoogleMapsMCPURL: mapsSrv.URL,
	})
	gsClient := integrations.NewGSuiteClient(intStore, "s", mapsSrv.Client())
	gsClient.RuntimeInstallFn = func(_ context.Context, venvDir string) error {
		binDir := filepath.Join(venvDir, "bin")
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(binDir, "fli-mcp"), []byte(script), 0o755)
	}
	defer func() { _ = gsClient.Close() }()

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "s",
			DevBypassAuth: true,
		},
		IntegrationsStore: intStore,
		GSuiteClient:      gsClient,
	})

	// Install managed fli-mcp runtime via Studio endpoint.
	installRec := httptest.NewRecorder()
	h.ServeHTTP(installRec, httptest.NewRequest(http.MethodPost, "/api/integrations/gsuite/flights/install", nil))
	if installRec.Code != http.StatusOK || !strings.Contains(installRec.Body.String(), `"flightsSource":"managed"`) {
		t.Fatalf("POST /api/integrations/gsuite/flights/install unexpected: %d %s", installRec.Code, installRec.Body.String())
	}

	// Save encrypted Studio Maps key override without leaking raw secret, then test Maps.
	putKeyReq := httptest.NewRequest(http.MethodPut, "/api/integrations/gsuite/maps-key", strings.NewReader(`{"apiKey":"studio-maps-secret"}`))
	putKeyReq.Header.Set("Content-Type", "application/json")
	putKeyRec := httptest.NewRecorder()
	h.ServeHTTP(putKeyRec, putKeyReq)
	if putKeyRec.Code != http.StatusOK || strings.Contains(putKeyRec.Body.String(), "studio-maps-secret") || !strings.Contains(putKeyRec.Body.String(), `"mapsStudioOverride":true`) {
		t.Fatalf("PUT /api/integrations/gsuite/maps-key unexpected: %d %s", putKeyRec.Code, putKeyRec.Body.String())
	}

	testMapsRec := httptest.NewRecorder()
	h.ServeHTTP(testMapsRec, httptest.NewRequest(http.MethodPost, "/api/integrations/gsuite/maps/test", nil))
	if testMapsRec.Code != http.StatusOK || !strings.Contains(testMapsRec.Body.String(), `"keySource":"studio"`) {
		t.Fatalf("POST /api/integrations/gsuite/maps/test unexpected: %d %s", testMapsRec.Code, testMapsRec.Body.String())
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/integrations", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/integrations status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Providers []IntegrationProviderSummary `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Providers) == 0 || listResp.Providers[0].ID != "gsuite" || listResp.Providers[0].GoogleExtras == nil {
		t.Fatalf("expected gsuite provider with googleExtras, got %+v", listResp.Providers)
	}
	extras := listResp.Providers[0].GoogleExtras
	if !extras.MapsConfigured || extras.MapsKeySource != "studio" || !extras.MapsStudioOverride || !extras.FlightsFound || extras.FlightsSource != "managed" {
		t.Fatalf("unexpected googleExtras: %+v", extras)
	}

	mcpRec := httptest.NewRecorder()
	h.ServeHTTP(mcpRec, newLocalJSONPost("/mcp/gsuite", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if mcpRec.Code != http.StatusOK || !strings.Contains(mcpRec.Body.String(), "search_places") || !strings.Contains(mcpRec.Body.String(), "search_flights") {
		t.Fatalf("expected proxied maps and flights tools in /mcp/gsuite, got %d %s", mcpRec.Code, mcpRec.Body.String())
	}
}

func TestIMessageAndSignalRoutesAndManifestSafety(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	dataDir := t.TempDir()
	intStore := integrations.NewStore(dataDir, "s", integrations.EnvDefaults{})
	imClient := integrations.NewIMessageClient(intStore)
	imClient.GOOS = "linux"
	defer func() { _ = imClient.Close() }()

	sigHistory, err := integrations.OpenSignalHistoryStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	sigClient := integrations.NewSignalClient(intStore, sigHistory, dataDir, nil)
	sigClient.GOOS = "linux"
	defer func() { _ = sigClient.Close() }()

	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "s",
			DevBypassAuth: true,
		},
		DataDir:           dataDir,
		IntegrationsStore: intStore,
		IMessageClient:    imClient,
		SignalClient:      sigClient,
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/integrations", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/integrations status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Providers []IntegrationProviderSummary `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]IntegrationProviderSummary, len(listResp.Providers))
	for _, p := range listResp.Providers {
		byID[p.ID] = p
	}
	imProv, ok := byID["imessage"]
	if !ok || imProv.HostSupported == nil || *imProv.HostSupported || imProv.EventTransport != "sse" || imProv.MCPServer != "big-boi-messages" || imProv.SkillName != "big-boi-messages" {
		t.Fatalf("unexpected imessage summary on linux: %+v", imProv)
	}
	sigProv, ok := byID["signal"]
	if !ok || sigProv.HostSupported == nil || !*sigProv.HostSupported || sigProv.EventTransport != "sse" || sigProv.MCPServer != "big-boi-messages" || sigProv.SkillName != "big-boi-messages" {
		t.Fatalf("unexpected signal summary: %+v", sigProv)
	}
	gmProv, ok := byID["gmessages"]
	if !ok || gmProv.HostSupported == nil || !*gmProv.HostSupported || gmProv.EventTransport != "sse" || gmProv.MCPServer != "big-boi-messages" || gmProv.SkillName != "big-boi-messages" {
		t.Fatalf("unexpected gmessages summary: %+v", gmProv)
	}

	mcpRec := httptest.NewRecorder()
	h.ServeHTTP(mcpRec, newLocalJSONPost("/mcp/messages", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if mcpRec.Code != http.StatusOK || !strings.Contains(mcpRec.Body.String(), `"messages_read_messages"`) {
		t.Fatalf("expected unified MCP tools/list on /mcp/messages, got %d %s", mcpRec.Code, mcpRec.Body.String())
	}

	linkMissingRec := httptest.NewRecorder()
	h.ServeHTTP(linkMissingRec, httptest.NewRequest(http.MethodGet, "/api/integrations/signal/link/nonexistent", nil))
	if linkMissingRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown signal link session, got %d", linkMissingRec.Code)
	}
	gmMissingRec := httptest.NewRecorder()
	h.ServeHTTP(gmMissingRec, httptest.NewRequest(http.MethodGet, "/api/integrations/gmessages/pair/nonexistent", nil))
	if gmMissingRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown gmessages pair session, got %d", gmMissingRec.Code)
	}
	gmStartBadRec := httptest.NewRecorder()
	h.ServeHTTP(gmStartBadRec, newLocalJSONPost("/api/integrations/gmessages/pair/start", `{"accountId":"personal","cookiesInput":"Cookie: SID=only"}`))
	if gmStartBadRec.Code != http.StatusBadRequest || !strings.Contains(gmStartBadRec.Body.String(), "missing required google cookies") {
		t.Fatalf("expected 400 for incomplete google cookies, got %d %s", gmStartBadRec.Code, gmStartBadRec.Body.String())
	}

	// Verify fleet-plugin/manifest.json wires OS gating, conversation capability, and excludes messaging events from public rules.
	manifestBytes, err := os.ReadFile(filepath.Join("..", "..", "fleet-plugin", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Capabilities []string `json:"capabilities"`
		MCPServers   []struct {
			Name                 string   `json:"name"`
			OS                   []string `json:"os"`
			ApprovalPolicy       string   `json:"approval_policy"`
			RequireApprovalTools []string `json:"require_approval_tools"`
		} `json:"mcp_servers"`
		Events struct {
			PushSources []struct {
				Name        string `json:"name"`
				Kind        string `json:"kind"`
				ForwardOnly bool   `json:"forward_only"`
				ForwardURL  string `json:"forward_url"`
			} `json:"push_sources"`
			StreamSources []struct {
				Name string   `json:"name"`
				OS   []string `json:"os"`
			} `json:"stream_sources"`
			Stream struct {
				ExcludePrivate bool `json:"exclude_private"`
				Rules          []struct {
					ID   string `json:"id"`
					Expr string `json:"expr"`
				} `json:"rules"`
			} `json:"stream"`
		} `json:"events"`
		Prerequisites []struct {
			ID          string   `json:"id"`
			Kind        string   `json:"kind"`
			OS          []string `json:"os"`
			Optional    bool     `json:"optional"`
			BrewFormula string   `json:"brew_formula"`
			ProbePath   string   `json:"probe_path"`
			App         string   `json:"app"`
		} `json:"prerequisites"`
	}
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		t.Fatal(err)
	}
	if !manifest.Events.Stream.ExcludePrivate {
		t.Fatal("expected exclude_private=true in manifest stream config")
	}
	for _, r := range manifest.Events.Stream.Rules {
		low := strings.ToLower(r.Expr)
		if strings.Contains(low, "imessage") || strings.Contains(low, "signal") || strings.Contains(low, "gmessages") || strings.Contains(low, "gsuite") {
			t.Fatalf("public stream rule %q must never match private messaging or gsuite events", r.ID)
		}
	}
	var sawGSuitePush bool
	for _, ps := range manifest.Events.PushSources {
		if ps.Name == "gsuite" {
			sawGSuitePush = true
			if ps.Kind != "plugin_webhook" || !ps.ForwardOnly || ps.ForwardURL != "http://127.0.0.1:7810/internal/webhooks/gsuite" {
				t.Fatalf("unexpected gsuite push_source config: %+v", ps)
			}
		}
	}
	if !sawGSuitePush {
		t.Fatal("missing gsuite push_source in manifest")
	}
	var sawMessagesMCP bool
	for _, s := range manifest.MCPServers {
		if s.Name == "big-boi-messages" {
			sawMessagesMCP = true
			if len(s.OS) != 0 || s.ApprovalPolicy != "writes_only" || len(s.RequireApprovalTools) != 2 {
				t.Fatalf("unexpected big-boi-messages MCP config: %+v", s)
			}
		}
	}
	if !sawMessagesMCP {
		t.Fatalf("missing big-boi-messages MCP server in manifest")
	}
	var sawGMessagesStream bool
	for _, ss := range manifest.Events.StreamSources {
		if ss.Name == "gmessages" {
			sawGMessagesStream = true
		}
	}
	if !sawGMessagesStream {
		t.Fatal("missing gmessages stream_source in manifest")
	}
	prereqByID := make(map[string]struct {
		Kind        string
		OS          []string
		Optional    bool
		BrewFormula string
		ProbePath   string
		App         string
	}, len(manifest.Prerequisites))
	for _, p := range manifest.Prerequisites {
		prereqByID[p.ID] = struct {
			Kind        string
			OS          []string
			Optional    bool
			BrewFormula string
			ProbePath   string
			App         string
		}{
			Kind:        p.Kind,
			OS:          p.OS,
			Optional:    p.Optional,
			BrewFormula: p.BrewFormula,
			ProbePath:   p.ProbePath,
			App:         p.App,
		}
	}
	sigPrereq, ok := prereqByID["signal-cli"]
	if !ok || sigPrereq.Kind != "binary" || !sigPrereq.Optional || sigPrereq.BrewFormula != "signal-cli" || len(sigPrereq.OS) != 2 {
		t.Fatalf("unexpected signal-cli prerequisite: %+v ok=%v", sigPrereq, ok)
	}
	fdaPrereq, ok := prereqByID["imessage-fda"]
	if !ok || fdaPrereq.Kind != "macos_full_disk_access" || !fdaPrereq.Optional || fdaPrereq.ProbePath != "~/Library/Messages/chat.db" || len(fdaPrereq.OS) != 1 || fdaPrereq.OS[0] != "darwin" {
		t.Fatalf("unexpected imessage-fda prerequisite: %+v ok=%v", fdaPrereq, ok)
	}
	autoPrereq, ok := prereqByID["imessage-automation"]
	if !ok || autoPrereq.Kind != "macos_automation" || !autoPrereq.Optional || autoPrereq.App != "Messages" || len(autoPrereq.OS) != 1 || autoPrereq.OS[0] != "darwin" {
		t.Fatalf("unexpected imessage-automation prerequisite: %+v ok=%v", autoPrereq, ok)
	}
	if _, hasGM := prereqByID["gmessages"]; hasGM {
		t.Fatal("pure-Go gmessages integration must not declare an external binary prerequisite")
	}

	outboundByType := make(map[string]OutboundEventSpec, len(catalogOutboundSpecs))
	for _, spec := range NewEventEmitStore("").ListOutbound() {
		outboundByType[spec.Type] = spec
	}
	for _, wantType := range []string{"bigboi.imessage.message", "bigboi.signal.message", "bigboi.gmessages.message"} {
		spec, ok := outboundByType[wantType]
		if !ok || spec.Transport != "sse" || !spec.Enabled {
			t.Fatalf("expected enabled SSE outbound spec for %s, got %+v ok=%v", wantType, spec, ok)
		}
	}
}

func TestGSuiteWebhookAndWatchRenewRoutes(t *testing.T) {
	st, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	repo := store.NewRepository(st)

	gmailSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/users/me/watch":
			_, _ = w.Write([]byte(`{"historyId":"300","expiration":"1893456000000"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/users/me/history":
			_, _ = w.Write([]byte(`{"history":[{"id":"305","messagesAdded":[{"message":{"id":"gm-1","threadId":"gt-1","labelIds":["INBOX"]}}]}],"historyId":"305"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/users/me/messages/gm-1":
			_, _ = w.Write([]byte(`{"id":"gm-1","threadId":"gt-1","labelIds":["INBOX"],"snippet":"Webhook snippet","payload":{"headers":[{"name":"Subject","value":"Server Push Mail"},{"name":"From","value":"sender@example.com"}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gmailSrv.Close()

	intStore := integrations.NewStore(t.TempDir(), "s", integrations.EnvDefaults{
		GooglePubSubTopic:   "projects/demo-project/topics/gmail-push",
		GSuiteWebhookSecret: "srv-gsuite-secret",
		GoogleFlightsMCPBin: "none",
	})
	_, err = intStore.Upsert(integrations.Account{
		ID:          "personal",
		Provider:    integrations.ProviderGSuite,
		Email:       "user@example.com",
		Enabled:     true,
		AccessToken: "tok",
	})
	if err != nil {
		t.Fatal(err)
	}

	gsClient := integrations.NewGSuiteClient(intStore, "s", gmailSrv.Client())
	gsClient.GmailBaseURL = gmailSrv.URL
	defer func() { _ = gsClient.Close() }()

	emitter := &spyIntegrationEmitter{}
	h := NewHandler(Config{
		Repo: repo,
		Auth: auth.Config{
			SessionSecret: "s",
			DevBypassAuth: true,
		},
		FleetEmitter:      emitter,
		IntegrationsStore: intStore,
		GSuiteClient:      gsClient,
	})

	// 1. Renew Gmail watches via Studio endpoint.
	renewRec := httptest.NewRecorder()
	h.ServeHTTP(renewRec, httptest.NewRequest(http.MethodPost, "/api/integrations/gsuite/watch/renew", nil))
	if renewRec.Code != http.StatusOK || !strings.Contains(renewRec.Body.String(), `"action":"renewed"`) || !strings.Contains(renewRec.Body.String(), `"pushConfigured":true`) {
		t.Fatalf("POST /api/integrations/gsuite/watch/renew unexpected: %d %s", renewRec.Code, renewRec.Body.String())
	}

	// 2. Unauthorized webhook rejected with 401.
	inner := base64.StdEncoding.EncodeToString([]byte(`{"emailAddress":"user@example.com","historyId":"305"}`))
	psBody := `{"message":{"data":"` + inner + `","messageId":"m-srv-1"}}`
	badReq := httptest.NewRequest(http.MethodPost, "/internal/webhooks/gsuite", strings.NewReader(psBody))
	badReq.RemoteAddr = "127.0.0.1:12345"
	badReq.Header.Set("Authorization", "Bearer wrong")
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on bad gsuite webhook auth, got %d", badRec.Code)
	}

	// 3. Authorized webhook emits bigboi.gsuite.email.received to Fleet.
	goodReq := httptest.NewRequest(http.MethodPost, "/internal/webhooks/gsuite", strings.NewReader(psBody))
	goodReq.RemoteAddr = "127.0.0.1:12345"
	goodReq.Header.Set("Authorization", "Bearer srv-gsuite-secret")
	goodRec := httptest.NewRecorder()
	h.ServeHTTP(goodRec, goodReq)
	if goodRec.Code != http.StatusOK || len(emitter.events) != 1 || emitter.events[0].Type != "bigboi.gsuite.email.received" {
		t.Fatalf("expected gsuite webhook emission, got %d body=%s events=%+v", goodRec.Code, goodRec.Body.String(), emitter.events)
	}
}
