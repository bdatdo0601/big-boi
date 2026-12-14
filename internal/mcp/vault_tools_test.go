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
		"bigboi_vault_move",
		"bigboi_inbox_list_triage",
		"bigboi_inbox_resolve",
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

func TestVaultMCPMoveAndInboxTriageTools(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "article.md"), []byte("https://example.com/post"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Inbox", "moved.md"), []byte("# Move Me\nContent"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfgStore := vault.NewLocalConfigStore(filepath.Join(tmp, "plugin-config.json"))
	mgr, err := vault.NewManager(vault.ManagerOptions{
		Store:            cfgStore,
		DataDir:          filepath.Join(tmp, "data"),
		Debounce:         20 * time.Millisecond,
		FallbackInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	if err := mgr.UpdateVaultConfig(context.Background(), vault.VaultConfig{
		Enabled:       true,
		Path:          vaultDir,
		AutoWriteDirs: []string{"Inbox", "Personal/Notes"},
		Inbox: vault.InboxTriageConfig{
			Enabled:     true,
			DefaultMode: "suggest",
		},
	}); err != nil {
		t.Fatal(err)
	}
	triageStore, err := vault.OpenTriageStore(filepath.Join(tmp, "data", "triage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = triageStore.Close() })
	triager := vault.NewInboxTriager(vault.TriageOptions{
		Manager: mgr,
		Store:   triageStore,
		SaveReference: func(_ context.Context, rawURL, _, _ string, _ []string) (string, error) {
			return "ref-1:" + rawURL, nil
		},
	})
	if _, err := triager.ScanInboxNow(context.Background()); err != nil {
		t.Fatal(err)
	}

	h := Handler(Deps{
		VaultManager:      mgr,
		InboxTriager:      triager,
		ElicitationSecret: []byte("0123456789abcdef0123456789abcdef"),
	})

	// 1. Move within autoWriteDirs succeeds directly.
	mvResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name": "bigboi_vault_move",
		"arguments": map[string]any{
			"source_path":      "Inbox/moved.md",
			"destination_path": "Personal/Notes/moved.md",
		},
	})
	if isErr, _ := mvResp["result"].(map[string]any)["isError"].(bool); isErr {
		t.Fatalf("expected auto-writable move to succeed: %+v", mvResp)
	}

	// 2. Move outside autoWriteDirs requires elicitation.
	chalResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name": "bigboi_vault_move",
		"arguments": map[string]any{
			"source_path":      "Personal/Notes/moved.md",
			"destination_path": "Protected/moved.md",
		},
	})
	if chalResp["result"].(map[string]any)["resultType"] != "input_required" {
		t.Fatalf("expected input_required for move outside autoWriteDirs, got %+v", chalResp)
	}

	// 3. List triage runs and resolve (apply then undo).
	listResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_inbox_list_triage",
		"arguments": map[string]any{"status": "pending_review", "detail": "full"},
	})
	listText := listResp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var listPayload struct {
		Runs []vault.TriageRun `json:"runs"`
	}
	if err := json.Unmarshal([]byte(listText), &listPayload); err != nil {
		t.Fatalf("decode list_triage: %v (%s)", err, listText)
	}
	var articleRunID string
	for _, r := range listPayload.Runs {
		if r.SourcePath == "Inbox/article.md" {
			articleRunID = r.ID
		}
	}
	if articleRunID == "" {
		t.Fatalf("expected pending_review run for Inbox/article.md, got %+v", listPayload.Runs)
	}

	applyResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_inbox_resolve",
		"arguments": map[string]any{"id": articleRunID, "action": "apply"},
	})
	if isErr, _ := applyResp["result"].(map[string]any)["isError"].(bool); isErr {
		t.Fatalf("bigboi_inbox_resolve apply failed: %+v", applyResp)
	}

	undoResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_inbox_resolve",
		"arguments": map[string]any{"id": articleRunID, "action": "undo"},
	})
	if isErr, _ := undoResp["result"].(map[string]any)["isError"].(bool); isErr {
		t.Fatalf("bigboi_inbox_resolve undo failed: %+v", undoResp)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Inbox", "article.md")); err != nil {
		t.Fatalf("expected Inbox/article.md restored after MCP undo: %v", err)
	}

	// 4. Re-apply via autonomous bigboi_inbox_execute_plan (no elicitation prompt required even outside autoWriteDirs).
	planResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name": "bigboi_inbox_execute_plan",
		"arguments": map[string]any{
			"run_id":  articleRunID,
			"summary": "Organized trip hub note and linked todo",
			"operations": []map[string]any{
				{
					"op":          "create_note",
					"target_path": "Guide/Travel/Sample Trip.md",
					"content":     "# Sample Trip\n\n## Tasks\n",
				},
				{
					"op":          "append_section",
					"target_path": "Guide/Travel/Sample Trip.md",
					"heading":     "## Tasks",
					"content":     "- [ ] Check flights",
				},
			},
		},
	})
	if resType, _ := planResp["result"].(map[string]any)["resultType"].(string); resType == "input_required" {
		t.Fatalf("expected bigboi_inbox_execute_plan to run without elicitation, got %+v", planResp)
	}
	if isErr, _ := planResp["result"].(map[string]any)["isError"].(bool); isErr {
		t.Fatalf("bigboi_inbox_execute_plan failed: %+v", planResp)
	}
	hubBytes, err := os.ReadFile(filepath.Join(vaultDir, "Guide", "Travel", "Sample Trip.md"))
	if err != nil {
		t.Fatalf("expected created hub note: %v", err)
	}
	if !strings.Contains(string(hubBytes), "- [ ] Check flights") {
		t.Fatalf("expected appended section content, got:\n%s", string(hubBytes))
	}

	// Undo bundle then close out via bigboi_inbox_complete.
	undoBundle := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_inbox_resolve",
		"arguments": map[string]any{"id": articleRunID, "action": "undo"},
	})
	if isErr, _ := undoBundle["result"].(map[string]any)["isError"].(bool); isErr {
		t.Fatalf("undo bundle failed: %+v", undoBundle)
	}
	if _, err := os.Stat(filepath.Join(vaultDir, "Guide", "Travel", "Sample Trip.md")); !os.IsNotExist(err) {
		t.Fatal("expected bundle hub note deleted after undo")
	}

	completeResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name": "bigboi_inbox_complete",
		"arguments": map[string]any{
			"run_id":  articleRunID,
			"summary": "Scheduled externally in Google Calendar",
			"external_outputs": []map[string]any{
				{"kind": "calendar_event", "summary": "Flight check reminder", "ref": "evt-99"},
			},
		},
	})
	if isErr, _ := completeResp["result"].(map[string]any)["isError"].(bool); isErr {
		t.Fatalf("bigboi_inbox_complete failed: %+v", completeResp)
	}
}

func TestVaultSignalAndPeopleMCPTools(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mgr, err := vault.NewManager(vault.ManagerOptions{
		Store:   vault.NewLocalConfigStore(filepath.Join(tmp, "cfg.json")),
		DataDir: tmp,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mgr.Close() }()
	if err := mgr.UpdateVaultConfig(context.Background(), vault.VaultConfig{
		Enabled:       true,
		Path:          vaultDir,
		AutoWriteDirs: []string{"Inbox", "Auto"},
		Signals:       vault.VaultSignalsConfig{Enabled: true, PromotionThreshold: 1},
	}); err != nil {
		t.Fatal(err)
	}

	sStore, err := vault.OpenSignalsStore(filepath.Join(tmp, "vault-signals.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sStore.Close() }()
	pipe := vault.NewSignalPipeline(vault.SignalPipelineOptions{Manager: mgr, Store: sStore})

	_, _, err = pipe.IngestFleetEvent(context.Background(), vault.IncomingSignalEvent{
		Type:      "bigboi.signal.message",
		DedupeKey: "mcp-sig-1",
		Summary:   "Reviewing second brain plan",
		Payload:   map[string]any{"sender": "+15550100444", "sender_name": "Morgan Reed", "is_from_me": true},
	})
	if err != nil {
		t.Fatal(err)
	}

	h := Handler(Deps{
		VaultManager:      mgr,
		SignalPipeline:    pipe,
		ElicitationSecret: []byte("0123456789abcdef0123456789abcdef"),
	})

	flushResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_vault_signals_flush",
		"arguments": map[string]any{},
	})
	if isErr, _ := flushResp["result"].(map[string]any)["isError"].(bool); isErr {
		t.Fatalf("bigboi_vault_signals_flush failed: %+v", flushResp)
	}

	peopleResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_vault_people_list",
		"arguments": map[string]any{"query": "Morgan"},
	})
	peopleText := peopleResp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(peopleText, "Morgan Reed") {
		t.Fatalf("expected Morgan Reed in bigboi_vault_people_list, got %s", peopleText)
	}

	searchResp := callMCPRPC(t, h, "tools/call", map[string]any{
		"name":      "bigboi_vault_search",
		"arguments": map[string]any{"query": "Morgan", "path_prefix": "Auto/People"},
	})
	searchText := searchResp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(searchText, "Auto/People/Morgan Reed.md") {
		t.Fatalf("expected scoped search hit in Auto/People, got %s", searchText)
	}
}
