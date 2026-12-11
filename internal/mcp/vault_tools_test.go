package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bdatdo0601/big-boi/internal/vault"
)

func callMCPRPC(t *testing.T, h http.Handler, method string, params any) map[string]any {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func setupVaultMCP(t *testing.T, autoWriteDirs []string, readOnly bool) (http.Handler, *vault.Manager, string) {
	t.Helper()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "personal-vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vaultDir, "Projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Projects", "plan.md"), []byte("# Secret Plan\nBig Boi owns this vault.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	store := vault.NewLocalConfigStore(filepath.Join(tmp, "plugin-config.json"))
	cfg := vault.PluginConfig{
		Vault: vault.VaultConfig{
			Enabled:       true,
			Path:          vaultDir,
			ReadOnly:      readOnly,
			AutoWriteDirs: autoWriteDirs,
		},
	}
	if err := store.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}

	mgr, err := vault.NewManager(vault.ManagerOptions{
		Store:            store,
		DataDir:          filepath.Join(tmp, "data"),
		Debounce:         20 * time.Millisecond,
		FallbackInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	if err := mgr.Start(context.Background()); err != nil {
		t.Fatal(err)
	}

	h := Handler(Deps{
		VaultManager:      mgr,
		ElicitationSecret: []byte("0123456789abcdef0123456789abcdef"),
	})
	return h, mgr, vaultDir
}

func TestVaultMCPToolsReadSearchListAndAutoWrite(t *testing.T) {
	t.Parallel()
	h, _, vaultDir := setupVaultMCP(t, []string{"Inbox"}, false)

	// 1. tools/list includes all 6 bigboi_vault_* tools.
	listResp := callMCPRPC(t, h, "tools/list", map[string]any{})
	result := listResp["result"].(map[string]any)
	rawTools := result["tools"].([]any)
	seen := map[string]bool{}
	for _, rt := range rawTools {
		m := rt.(map[string]any)
		seen[m["name"].(string)] = true
	}
	for _, want := range []string{
		"bigboi_vault_search",
		"bigboi_vault_read",
		"bigboi_vault_list",
		"bigboi_vault_write",
		"bigboi_vault_append",
		"bigboi_vault_delete",
	} {
		if !seen[want] {
			t.Fatalf("missing tool %s in tools/list", want)
		}
	}

	// 2. Auto-write inside Inbox succeeds without elicitation and indexes immediately.
	writeResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name": "bigboi_vault_write",
		"arguments": map[string]any{
			"path":    "Inbox/quick-note.md",
			"content": "# Quick Note\nUniqueTokenAlpha\n",
		},
	})
	writeResult := writeResp["result"].(map[string]any)
	if isErr, _ := writeResult["isError"].(bool); isErr {
		t.Fatalf("expected auto-write in Inbox to succeed, got %v", writeResult)
	}

	// 3. Search finds newly written note + existing plan.
	searchResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_vault_search",
		"arguments": map[string]any{"query": "UniqueTokenAlpha", "limit": 5},
	})
	searchText := searchResp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(searchText, "Inbox/quick-note.md") {
		t.Fatalf("expected search hit for Inbox/quick-note.md, got %s", searchText)
	}

	// 4. Read + List.
	readResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_vault_read",
		"arguments": map[string]any{"path": "Projects/plan.md"},
	})
	readText := readResp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(readText, "Secret Plan") {
		t.Fatalf("unexpected read result: %s", readText)
	}
	listFilesResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_vault_list",
		"arguments": map[string]any{"prefix": "Projects"},
	})
	listFilesText := listFilesResp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(listFilesText, "Projects/plan.md") {
		t.Fatalf("unexpected list result: %s", listFilesText)
	}

	// 5. Append + Delete inside Inbox succeed without elicitation.
	appResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_vault_append",
		"arguments": map[string]any{"path": "Inbox/quick-note.md", "content": "More lines"},
	})
	if isErr, _ := appResp["result"].(map[string]any)["isError"].(bool); isErr {
		t.Fatalf("expected auto-append to succeed: %v", appResp)
	}
	delResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_vault_delete",
		"arguments": map[string]any{"path": "Inbox/quick-note.md"},
	})
	if isErr, _ := delResp["result"].(map[string]any)["isError"].(bool); isErr {
		t.Fatalf("expected auto-delete in Inbox to succeed: %v", delResp)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "quick-note.md")); !os.IsNotExist(err) {
		t.Fatalf("expected Inbox/quick-note.md to be deleted, stat err=%v", err)
	}
}

func TestVaultMCPElicitationWorkflowAndSecurity(t *testing.T) {
	t.Parallel()
	h, mgr, vaultDir := setupVaultMCP(t, []string{"Inbox"}, false)

	// 1. Writing outside autoWriteDirs returns input_required elicitation challenge.
	protectedArgs := map[string]any{
		"path":    "Projects/plan.md",
		"content": "# Updated Plan\nApproved content\n",
	}
	chalResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_vault_write",
		"arguments": protectedArgs,
	})
	chalResult := chalResp["result"].(map[string]any)
	if chalResult["resultType"] != "input_required" {
		t.Fatalf("expected resultType input_required, got %+v", chalResult)
	}
	state, _ := chalResult["requestState"].(string)
	if state == "" {
		t.Fatalf("missing requestState in challenge: %+v", chalResult)
	}
	inputReqs := chalResult["inputRequests"].(map[string]any)
	if _, ok := inputReqs["approval_choice"]; !ok {
		t.Fatalf("missing approval_choice input request: %+v", inputReqs)
	}

	// 2. Tampered signature or mismatched payload must be rejected without writing.
	badStateResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":         "bigboi_vault_write",
		"arguments":    map[string]any{"path": "Projects/plan.md", "content": "EVIL TAMPERED CONTENT"},
		"requestState": state,
		"inputResponses": map[string]any{
			"approval_choice": map[string]any{"action": "accept", "content": map[string]any{"approval_choice": "ALLOW_ONCE"}},
		},
	})
	if isErr, _ := badStateResp["result"].(map[string]any)["isError"].(bool); !isErr {
		t.Fatalf("expected payload mismatch to fail: %+v", badStateResp)
	}

	// 3. DENY_ONCE or cancel must reject without writing.
	denyResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":         "bigboi_vault_write",
		"arguments":    protectedArgs,
		"requestState": state,
		"inputResponses": map[string]any{
			"approval_choice": map[string]any{"action": "accept", "content": map[string]any{"approval_choice": "DENY_ONCE"}},
		},
	})
	if isErr, _ := denyResp["result"].(map[string]any)["isError"].(bool); !isErr {
		t.Fatalf("expected DENY_ONCE to return isError=true: %+v", denyResp)
	}

	// 4. Valid ALLOW_ONCE completes the write.
	okResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":         "bigboi_vault_write",
		"arguments":    protectedArgs,
		"requestState": state,
		"inputResponses": map[string]any{
			"approval_choice": map[string]any{"action": "accept", "content": map[string]any{"approval_choice": "ALLOW_ONCE"}},
		},
	})
	if isErr, _ := okResp["result"].(map[string]any)["isError"].(bool); isErr {
		t.Fatalf("expected approved write to succeed: %+v", okResp)
	}
	diskRaw, err := os.ReadFile(filepath.Join(vaultDir, "Projects", "plan.md"))
	if err != nil || !strings.Contains(string(diskRaw), "Approved content") {
		t.Fatalf("expected file updated on disk, got %q err=%v", string(diskRaw), err)
	}

	// 5. Expired requestState must fail.
	_, expErr := checkOrIssueVaultElicitationAt(
		[]byte("0123456789abcdef0123456789abcdef"),
		"bigboi_vault_write",
		"Projects/plan.md",
		"# Updated Plan\nApproved content\n",
		state,
		map[string]json.RawMessage{"approval_choice": json.RawMessage(`{"action":"accept","content":{"approval_choice":"ALLOW_ONCE"}}`)},
		time.Now().Add(elicitationTTL+time.Minute),
	)
	if expErr == nil || !strings.Contains(expErr.Error(), "expired") {
		t.Fatalf("expected expired requestState error, got %v", expErr)
	}

	// 6. ReadOnly blocks writes even in Inbox AND even with a valid approval token.
	curCfg := mgr.PluginConfig().Vault
	curCfg.ReadOnly = true
	if err := mgr.UpdateVaultConfig(context.Background(), curCfg); err != nil {
		t.Fatal(err)
	}
	roInbox := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_vault_write",
		"arguments": map[string]any{"path": "Inbox/ro.md", "content": "nope"},
	})
	if isErr, _ := roInbox["result"].(map[string]any)["isError"].(bool); !isErr {
		t.Fatalf("expected readOnly to block Inbox write: %+v", roInbox)
	}
	roRetry := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":         "bigboi_vault_write",
		"arguments":    protectedArgs,
		"requestState": state,
		"inputResponses": map[string]any{
			"approval_choice": map[string]any{"action": "accept", "content": map[string]any{"approval_choice": "ALLOW_ONCE"}},
		},
	})
	if isErr, _ := roRetry["result"].(map[string]any)["isError"].(bool); !isErr {
		t.Fatalf("expected readOnly to block approved retry: %+v", roRetry)
	}
}
