package integrations

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreEncryptionMultiAccountAndRedaction(t *testing.T) {
	dir := t.TempDir()
	secret := "0123456789abcdef0123456789abcdef"
	st := NewStore(dir, secret, EnvDefaults{})

	a1, err := st.Upsert(Account{
		ID:            "personal",
		Provider:      ProviderGitHub,
		Label:         "Personal GitHub",
		Username:      "@datdo",
		Enabled:       true,
		Default:       true,
		APIKey:        "ghp_secret_one",
		WebhookSecret: "whsec_one",
	})
	if err != nil {
		t.Fatalf("upsert first account: %v", err)
	}
	if a1.Username != "datdo" || !a1.Default {
		t.Fatalf("unexpected account fields: %+v", a1)
	}

	_, err = st.Upsert(Account{
		ID:       "work",
		Provider: ProviderGitHub,
		Label:    "Work GitHub",
		Username: "dat-work",
		Enabled:  true,
		APIKey:   "ghp_secret_two",
	})
	if err != nil {
		t.Fatalf("upsert second account: %v", err)
	}

	// Verify encrypted at rest on disk.
	rawDisk, err := os.ReadFile(filepath.Join(dir, "integrations.json"))
	if err != nil {
		t.Fatalf("read integrations.json: %v", err)
	}
	if strings.Contains(string(rawDisk), "ghp_secret_one") || strings.Contains(string(rawDisk), "whsec_one") {
		t.Fatalf("plaintext secret leaked to disk: %s", string(rawDisk))
	}
	if !strings.Contains(string(rawDisk), encryptedPrefix) {
		t.Fatalf("expected encrypted prefix %q on disk", encryptedPrefix)
	}

	// Re-open store and verify decryption + redaction.
	st2 := NewStore(dir, secret, EnvDefaults{})
	pub := st2.ListPublic(ProviderGitHub)
	if len(pub) != 2 {
		t.Fatalf("expected 2 public accounts, got %d", len(pub))
	}
	pubJSON, _ := json.Marshal(pub)
	if strings.Contains(string(pubJSON), "ghp_secret_one") || strings.Contains(string(pubJSON), "whsec_one") {
		t.Fatalf("PublicAccount leaked secret: %s", string(pubJSON))
	}
	if !pub[0].HasToken || !pub[0].HasWebhookSecret || !pub[0].Connected {
		t.Fatalf("expected token/webhook flags on public account: %+v", pub[0])
	}

	// Updating metadata/toggles without secrets preserves existing secrets.
	f := false
	patched, err := st2.Patch(ProviderGitHub, "personal", AccountPatch{Enabled: &f})
	if err != nil {
		t.Fatalf("patch failed: %v", err)
	}
	if patched.APIKey != "ghp_secret_one" || patched.WebhookSecret != "whsec_one" {
		t.Fatalf("patch cleared existing secrets: %+v", patched)
	}

	// Resolve falls back to enabled work account when personal is disabled.
	resolved, err := st2.Resolve(ProviderGitHub, "")
	if err != nil || resolved.ID != "work" {
		t.Fatalf("expected resolve to fall back to enabled account work, got %+v err=%v", resolved, err)
	}
}

func TestGSuiteOAuthRefreshToolsFromGmailGuardAndPull(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir, "test-secret", EnvDefaults{
		GoogleClientID:     "cid",
		GoogleClientSecret: "csec",
		GoogleRedirectURI:  "https://bigboi.fleet.datbdo.com/api/integrations/gsuite/oauth/callback",
	})

	var refreshed bool
	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			_ = r.ParseForm()
			if r.FormValue("grant_type") == "authorization_code" {
				writeMCPJSON(w, http.StatusOK, map[string]any{
					"access_token":  "acc-initial",
					"refresh_token": "ref-1",
					"expires_in":    3600,
					"scope":         GoogleOAuthScopes,
				})
				return
			}
			refreshed = true
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"access_token": "acc-refreshed",
				"expires_in":   3600,
			})
		case r.URL.Path == "/userinfo":
			writeMCPJSON(w, http.StatusOK, map[string]any{"email": "dat@example.com", "name": "Dat"})
		case r.URL.Path == "/gmail/v1/users/me/messages":
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"messages": []map[string]any{{"id": "msg-1", "threadId": "thr-1"}},
			})
		case r.URL.Path == "/gmail/v1/users/me/messages/msg-1":
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"id":       "msg-1",
				"threadId": "thr-1",
				"snippet":  "Flight confirmation",
				"payload": map[string]any{
					"headers": []map[string]any{
						{"name": "From", "value": "airline@example.com"},
						{"name": "Subject", "value": "Your flight"},
						{"name": "Date", "value": "2026-12-11T10:00:00Z"},
					},
				},
			})
		case r.URL.Path == "/calendar/v3/calendars/primary/events":
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"items": []map[string]any{{
					"id":       "evt-1",
					"summary":  "Flight to SFO",
					"htmlLink": "https://calendar.google.com/event?eid=evt-1",
					"start":    map[string]any{"dateTime": "2026-12-11T18:00:00Z"},
				}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/calendar/v3/calendars/primary/events/evt-fromgmail":
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"id":        "evt-fromgmail",
				"eventType": "fromGmail",
				"summary":   "Flight Reservation",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSrv.Close()

	gs := NewGSuiteClient(st, "state-secret", mockSrv.Client())
	gs.AuthURL = mockSrv.URL + "/auth"
	gs.TokenURL = mockSrv.URL + "/token"
	gs.UserInfoURL = mockSrv.URL + "/userinfo"
	gs.GmailBaseURL = mockSrv.URL + "/gmail/v1"
	gs.CalendarBaseURL = mockSrv.URL + "/calendar/v3"

	authURL, state, err := gs.StartOAuth("", "Personal")
	if err != nil {
		t.Fatalf("StartOAuth: %v", err)
	}
	parsedAuth, _ := url.Parse(authURL)
	if parsedAuth.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("expected PKCE S256 in %s", authURL)
	}
	acct, err := gs.CompleteOAuth(context.Background(), state, "code-xyz")
	if err != nil {
		t.Fatalf("CompleteOAuth: %v", err)
	}
	if acct.Email != "dat@example.com" || acct.RefreshToken != "ref-1" {
		t.Fatalf("unexpected completed OAuth account: %+v", acct)
	}

	// Expire token to trigger refresh.
	acct.TokenExpiry = time.Now().Add(-5 * time.Minute).Format(time.RFC3339)
	if _, err := st.Upsert(acct); err != nil {
		t.Fatalf("expire token upsert: %v", err)
	}

	pullRes, err := gs.PullEvents(context.Background(), "")
	if err != nil {
		t.Fatalf("PullEvents: %v", err)
	}
	if !refreshed {
		t.Fatalf("expected expired access token to trigger refresh")
	}
	if len(pullRes.Events) != 2 {
		t.Fatalf("expected 2 pulled events (1 gmail + 1 calendar), got %d", len(pullRes.Events))
	}

	// Guard against adding attendees to fromGmail calendar reservation.
	_, err = gs.UpdateEvent(context.Background(), acct.ID, "primary", "evt-fromgmail", map[string]any{
		"attendees": []map[string]any{{"email": "friend@example.com"}},
	})
	if err == nil || !strings.Contains(err.Error(), "fromGmail") {
		t.Fatalf("expected fromGmail guard error, got %v", err)
	}

	// Test MCP tools/list + gsuite_list_accounts.
	mcpHandler := gs.MCPHandler()
	req := httptest.NewRequest(http.MethodPost, "/mcp/gsuite", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mcpHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "gsuite_search_messages") {
		t.Fatalf("unexpected tools/list response: %d %s", rec.Code, rec.Body.String())
	}
}

func TestGitHubWebhookVerificationAndMCP(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir, "", EnvDefaults{
		GitHubToken:         "ghp_env",
		GitHubWebhookSecret: "secret-abc",
		GitHubUsername:      "bdatdo0601",
	})
	gh := NewGitHubClient(st, "test-secret", nil)

	body := []byte(`{"action":"closed","pull_request":{"number":42,"title":"Add integrations","merged":true,"html_url":"https://github.com/bdatdo0601/fleet/pull/42"},"repository":{"full_name":"bdatdo0601/fleet","private":false},"sender":{"login":"bdatdo0601"}}`)
	hdrs := http.Header{}
	hdrs.Set("X-GitHub-Event", "pull_request")
	hdrs.Set("X-GitHub-Delivery", "del-123")

	// Missing signature must fail closed.
	if _, _, err := gh.ParseAndVerifyWebhook(hdrs, body); err == nil {
		t.Fatalf("expected missing webhook signature to fail")
	}

	mac := hmac.New(sha256.New, []byte("secret-abc"))
	_, _ = mac.Write(body)
	hdrs.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))

	env, acctID, err := gh.ParseAndVerifyWebhook(hdrs, body)
	if err != nil {
		t.Fatalf("expected valid webhook signature to pass, got %v", err)
	}
	if env.Type != "bigboi.github.pr.merged" || env.Subject != "bdatdo0601/fleet" || acctID != "default" {
		t.Fatalf("unexpected normalized webhook envelope: %+v acct=%q", env, acctID)
	}

	req := httptest.NewRequest(http.MethodPost, "/mcp/github", bytes.NewBufferString(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"github_list_accounts","arguments":{}}}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	gh.MCPHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "bdatdo0601") {
		t.Fatalf("unexpected github MCP response: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDoorDashMCPAndPullEvents(t *testing.T) {
	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/orders":
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"orders": []map[string]any{{
					"id":        "ord-9",
					"status":    "on_the_way",
					"storeName": "Taco Bell",
					"updatedAt": "2026-12-11T19:00:00Z",
				}},
			})
		case "/v2/stores":
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"stores": []map[string]any{{"id": "st-1", "name": "Taco Bell"}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSrv.Close()

	st := NewStore(t.TempDir(), "", EnvDefaults{})
	if _, err := st.Upsert(Account{
		ID:       "personal",
		Provider: ProviderDoorDash,
		Label:    "Personal DoorDash",
		Enabled:  true,
		Default:  true,
		APIKey:   "dd-tok",
		Metadata: map[string]string{"api_base_url": mockSrv.URL},
	}); err != nil {
		t.Fatalf("upsert doordash: %v", err)
	}

	dd := NewDoorDashClient(st, mockSrv.Client())
	pullRes, err := dd.PullEvents(context.Background(), "")
	if err != nil || len(pullRes.Events) != 1 || pullRes.Events[0].Type != "bigboi.doordash.order.updated" {
		t.Fatalf("unexpected doordash pull result: %+v err=%v", pullRes, err)
	}

	req := httptest.NewRequest(http.MethodPost, "/mcp/doordash", bytes.NewBufferString(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"doordash_search_stores","arguments":{"query":"taco"}}}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	dd.MCPHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Taco Bell") {
		t.Fatalf("unexpected doordash MCP response: %d %s", rec.Code, rec.Body.String())
	}
}

func TestGitHubOAuthFlow(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir, "test-secret", EnvDefaults{
		GitHubClientID:     "gh-cid",
		GitHubClientSecret: "gh-csec",
		GitHubRedirectURI:  "https://bigboi.fleet.datbdo.com/api/integrations/github/oauth/callback",
	})
	if _, err := st.Upsert(Account{
		ID:            "work",
		Provider:      ProviderGitHub,
		Enabled:       true,
		WebhookSecret: "keep-my-webhook-secret",
	}); err != nil {
		t.Fatalf("seed work account: %v", err)
	}

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"access_token": "gho_oauth_tok",
				"scope":        "repo,read:user",
			})
		case "/user":
			if r.Header.Get("Authorization") != "Bearer gho_oauth_tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			writeMCPJSON(w, http.StatusOK, map[string]any{
				"login": "octocat-work",
				"name":  "Octo Work",
				"email": "octo@work.example",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSrv.Close()

	gh := NewGitHubClient(st, "gh-state-secret", mockSrv.Client())
	gh.AuthURL = mockSrv.URL + "/login/oauth/authorize"
	gh.TokenURL = mockSrv.URL + "/login/oauth/access_token"
	gh.APIBaseURL = mockSrv.URL

	authURL, state, err := gh.StartOAuth("work", "Work GH")
	if err != nil {
		t.Fatalf("StartOAuth: %v", err)
	}
	if !strings.Contains(authURL, "client_id=gh-cid") {
		t.Fatalf("unexpected authorize URL: %s", authURL)
	}
	if _, badErr := gh.CompleteOAuth(context.Background(), "tampered.state", "code-1"); badErr == nil {
		t.Fatalf("expected invalid state error")
	}

	acct, err := gh.CompleteOAuth(context.Background(), state, "code-123")
	if err != nil {
		t.Fatalf("CompleteOAuth: %v", err)
	}
	if acct.ID != "work" || acct.Username != "octocat-work" || acct.APIKey != "gho_oauth_tok" || acct.WebhookSecret != "keep-my-webhook-secret" {
		t.Fatalf("unexpected connected github account: %+v", acct)
	}
}

func TestDoorDashCLISignInAndBridge(t *testing.T) {
	tmp := t.TempDir()
	fakeBin := filepath.Join(tmp, "dd-cli")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write fake dd-cli: %v", err)
	}
	tokFile := filepath.Join(tmp, "dd-token")
	sockDir, err := os.MkdirTemp("/tmp", "ddbr-*")
	if err != nil {
		t.Fatalf("mktemp unix sock dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "b.sock")

	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix bridge sock: %v", err)
	}
	bridgeMux := http.NewServeMux()
	bridgeMux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeMCPJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	bridgeMux.HandleFunc("POST /exec", func(w http.ResponseWriter, _ *http.Request) {
		writeMCPJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"stdout": `{"authenticated":true,"user":"dat@doordash.example"}`,
		})
	})
	bridgeSrv := &http.Server{Handler: bridgeMux}
	go func() { _ = bridgeSrv.Serve(listener) }()
	defer func() { _ = bridgeSrv.Close() }()

	st := NewStore(tmp, "dd-secret", EnvDefaults{
		DoorDashCLIBin:       fakeBin,
		DoorDashBridgeSocket: sockPath,
		DoorDashTokenFile:    tokFile,
	})
	dd := NewDoorDashClient(st, nil)
	dd.ExecFn = func(_ context.Context, _ string, args []string, _ []string) (string, string, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "export-token --start") {
			return `{"authorize_url":"https://identity.doordash.com/auth?state=abc"}`, "", nil
		}
		if strings.Contains(joined, "export-token --finish") {
			return `{"access_token":"dd_cli_secret_tok","expires_at":"2026-12-14T20:00:00Z"}`, "", nil
		}
		return `{"ok":true}`, "", nil
	}

	status := dd.CLIStatus(context.Background())
	if !status.CLIFound || !status.BridgeConnected {
		t.Fatalf("expected cli and bridge connected, got %+v", status)
	}

	startRes, err := dd.StartCLISignIn(context.Background(), "personal", "Personal DoorDash")
	if err != nil || !strings.HasPrefix(startRes.AuthorizeURL, "https://identity.doordash.com/") {
		t.Fatalf("StartCLISignIn unexpected: %+v err=%v", startRes, err)
	}

	acct, err := dd.FinishCLISignIn(context.Background(), "personal", "Personal DoorDash", "http://127.0.0.1:9999/cb?code=xyz")
	if err != nil || acct.APIKey != "dd_cli_secret_tok" {
		t.Fatalf("FinishCLISignIn unexpected: %+v err=%v", acct, err)
	}
	diskTok, err := os.ReadFile(tokFile)
	if err != nil || strings.TrimSpace(string(diskTok)) != "dd_cli_secret_tok" {
		t.Fatalf("expected token synced to %s, got %q err=%v", tokFile, string(diskTok), err)
	}

	testRes, err := dd.TestAccount(context.Background(), "personal")
	if err != nil || testRes["authSource"] != "keychain-bridge" {
		t.Fatalf("expected keychain-bridge auth check, got %+v err=%v", testRes, err)
	}
}
