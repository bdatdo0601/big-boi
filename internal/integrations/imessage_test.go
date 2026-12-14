package integrations

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func createFixtureChatDB(t *testing.T) string {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "chat.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	schema := `
CREATE TABLE chat (
	ROWID INTEGER PRIMARY KEY AUTOINCREMENT,
	guid TEXT,
	chat_identifier TEXT,
	display_name TEXT,
	service_name TEXT,
	style INTEGER
);
CREATE TABLE handle (
	ROWID INTEGER PRIMARY KEY AUTOINCREMENT,
	id TEXT
);
CREATE TABLE message (
	ROWID INTEGER PRIMARY KEY AUTOINCREMENT,
	guid TEXT,
	text TEXT,
	attributedBody BLOB,
	handle_id INTEGER,
	is_from_me INTEGER,
	thread_originator_guid TEXT,
	associated_message_guid TEXT,
	associated_message_type INTEGER,
	date INTEGER
);
CREATE TABLE chat_message_join (
	chat_id INTEGER,
	message_id INTEGER
);
CREATE TABLE chat_handle_join (
	chat_id INTEGER,
	handle_id INTEGER
);
`
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Exec(`INSERT INTO handle (ROWID, id) VALUES (1, '+14155550101'), (2, 'alice@icloud.com')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat (ROWID, guid, chat_identifier, display_name, service_name, style) VALUES
		(1, 'iMessage;-;+14155550101', '+14155550101', '', 'iMessage', 45),
		(2, 'iMessage;+;chat12345', 'chat12345', 'Weekend Trip', 'iMessage', 43)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_handle_join (chat_id, handle_id) VALUES (1, 1), (2, 1), (2, 2)`); err != nil {
		t.Fatal(err)
	}

	// Build a typedstream-like attributedBody payload: ...NSString\x01\x94\x84\x01+<len><text>
	attrPayload := []byte("streamtyped\x81\xe8\x03NSAttributedString\x00NSString\x01\x94\x84\x01+")
	attrMsg := "Dinner at 7pm from attributedBody"
	attrPayload = append(attrPayload, byte(len(attrMsg)))
	attrPayload = append(attrPayload, []byte(attrMsg)...)
	attrPayload = append(attrPayload, 0x86, 0x84, 0x00)

	// 2026-01-01T00:00:00Z in Apple nanoseconds since 2001-01-01 (25 years * 365 + leap days).
	baseDate := int64(788918400) * 1_000_000_000
	if _, err := db.Exec(`INSERT INTO message (ROWID, guid, text, attributedBody, handle_id, is_from_me, thread_originator_guid, associated_message_guid, associated_message_type, date) VALUES
		(1, 'm-1', 'Hey there', NULL, 1, 0, '', '', 0, ?),
		(2, 'm-2', '', ?, 2, 0, '', '', 0, ?),
		(3, 'm-3', '', NULL, 0, 1, '', 'p:0/m-1', 2001, ?)`,
		baseDate, attrPayload, baseDate+1_000_000_000, baseDate+2_000_000_000); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chat_message_join (chat_id, message_id) VALUES (1, 1), (2, 2), (1, 3)`); err != nil {
		t.Fatal(err)
	}
	return dbPath
}

func TestIMessageLinuxUnsupportedGuard(t *testing.T) {
	t.Parallel()
	st := NewStore(t.TempDir(), "secret", EnvDefaults{})
	client := NewIMessageClient(st)
	client.GOOS = "linux"
	defer func() { _ = client.Close() }()

	hs := client.HostStatus(t.Context())
	if hs.Supported || hs.OS != "linux" || !strings.Contains(hs.Reason, "requires macOS") {
		t.Fatalf("expected unsupported linux host status, got %+v", hs)
	}

	if _, err := client.SendMessage(t.Context(), "", "+14155550101", "hi"); err == nil || !strings.Contains(err.Error(), "macOS") {
		t.Fatalf("expected SendMessage error on linux, got %v", err)
	}

	msgClient := NewMessagesClient(st, client, nil, nil)
	mcpSrv := httptest.NewServer(msgClient.MCPHandler())
	defer mcpSrv.Close()

	resp, err := mcpSrv.Client().Post(mcpSrv.URL, "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"messages_list_chats","arguments":{"provider":"imessage"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var rpcResp struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		t.Fatal(err)
	}
	if !rpcResp.Result.IsError || len(rpcResp.Result.Content) == 0 || !strings.Contains(rpcResp.Result.Content[0].Text, "macOS") {
		t.Fatalf("expected MCP error on linux, got %+v", rpcResp)
	}

	// Stream endpoint stays open cleanly on Linux with headers.
	streamSrv := httptest.NewServer(client.StreamHandler())
	defer streamSrv.Close()
	sCtx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(sCtx, http.MethodGet, streamSrv.URL, nil)
	sResp, sErr := streamSrv.Client().Do(req)
	if sErr != nil {
		t.Fatal(sErr)
	}
	_ = sResp.Body.Close()
	if sResp.StatusCode != http.StatusOK || !strings.Contains(sResp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("expected SSE 200 on linux, got %d %q", sResp.StatusCode, sResp.Header.Get("Content-Type"))
	}
}

func TestIMessageDarwinReadSearchSendAndStream(t *testing.T) {
	t.Parallel()
	dbPath := createFixtureChatDB(t)
	st := NewStore(t.TempDir(), "secret", EnvDefaults{IMessageDBPath: dbPath})
	if _, err := st.Upsert(Account{
		ID:       "personal",
		Provider: ProviderIMessage,
		Label:    "Mac Messages",
		Enabled:  true,
		Default:  true,
	}); err != nil {
		t.Fatal(err)
	}

	var sentCalls [][]string
	client := NewIMessageClient(st)
	client.GOOS = "darwin"
	client.ExecFn = func(_ context.Context, bin string, args []string, _ []string) (string, string, error) {
		sentCalls = append(sentCalls, append([]string{bin}, args...))
		if len(args) >= 2 && strings.Contains(args[1], "count of services") {
			return "2", "", nil
		}
		return "", "", nil
	}
	defer func() { _ = client.Close() }()

	hs := client.HostStatus(t.Context())
	if !hs.Supported || !hs.DBExists || !hs.DBReadable {
		t.Fatalf("expected readable darwin host status, got %+v", hs)
	}

	testRes, err := client.TestAccount(t.Context(), "personal")
	if err != nil {
		t.Fatalf("TestAccount failed: %v", err)
	}
	if testRes["ok"] != true || testRes["chatCount"] != 2 || testRes["messageCount"] != 3 {
		t.Fatalf("unexpected TestAccount result: %+v", testRes)
	}

	chats, err := client.ListChats(t.Context(), "personal", 10)
	if err != nil || len(chats) != 2 {
		t.Fatalf("expected 2 chats, got len=%d err=%v", len(chats), err)
	}

	snap, err := client.ReadMessages(t.Context(), "personal", "iMessage;+;chat12345", 10)
	if err != nil || len(snap.Messages) != 1 || snap.Messages[0].Text != "Dinner at 7pm from attributedBody" {
		t.Fatalf("expected attributedBody decoded in ReadMessages, got %+v err=%v", snap, err)
	}

	searchRes, err := client.SearchMessages(t.Context(), "personal", "attributedBody", "", 10)
	if err != nil || len(searchRes) != 1 || searchRes[0].RowID != 2 {
		t.Fatalf("expected SearchMessages to find attributedBody row, got %+v err=%v", searchRes, err)
	}

	// Verify SendMessage uses `on run argv` and passes untrusted text as positional args.
	untrusted := `hello"; do shell script "whoami`
	if _, err := client.SendMessage(t.Context(), "personal", "+14155550101", untrusted); err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}
	lastCall := sentCalls[len(sentCalls)-1]
	if lastCall[0] != "osascript" || lastCall[1] != "-e" || strings.Contains(lastCall[2], "whoami") {
		t.Fatalf("expected safe argv passing without script interpolation, got %+v", lastCall)
	}
	if lastCall[3] != "--" || lastCall[4] != "+14155550101" || lastCall[5] != untrusted {
		t.Fatalf("unexpected osascript argv tail: %+v", lastCall)
	}

	// Disabled account must block reads and sends.
	disabled := false
	if _, err := st.Patch(ProviderIMessage, "personal", AccountPatch{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListChats(t.Context(), "", 10); err == nil {
		t.Fatal("expected disabled iMessage account to fail ListChats")
	}
	enabled := true
	if _, err := st.Patch(ProviderIMessage, "personal", AccountPatch{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}

	// Replay SSE from cursor=1 and verify private visibility and conversation metadata.
	streamSrv := httptest.NewServer(client.StreamHandler())
	defer streamSrv.Close()

	sCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(sCtx, http.MethodGet, streamSrv.URL+"?cursor=1", nil)
	sResp, err := streamSrv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sResp.Body.Close() }()

	scanner := bufio.NewScanner(sResp.Body)
	var payloads []FleetBusEvent
	for scanner.Scan() {
		line := scanner.Text()
		if raw, ok := strings.CutPrefix(line, "data: "); ok {
			var ev FleetBusEvent
			if err := json.Unmarshal([]byte(raw), &ev); err != nil {
				t.Fatal(err)
			}
			payloads = append(payloads, ev)
			if len(payloads) == 2 {
				cancel()
				break
			}
		}
	}
	if len(payloads) != 2 {
		t.Fatalf("expected 2 replayed SSE events after cursor=1, got %d", len(payloads))
	}
	if payloads[0].Type != "bigboi.imessage.message" || payloads[0].Payload["visibility"] != "private" ||
		payloads[0].SchemaVersion != fleetEventSchemaVersionV1 || payloads[0].Kind != "conversation" || payloads[0].Visibility != "private" {
		t.Fatalf("unexpected first SSE event: %+v", payloads[0])
	}
	conv, _ := payloads[0].Payload["conversation"].(map[string]any)
	if conv["provider"] != "imessage" || conv["read_tool"] != imessageReadToolName {
		t.Fatalf("unexpected conversation payload: %+v", conv)
	}
	if payloads[1].Type != "bigboi.imessage.reaction" {
		t.Fatalf("expected second SSE event to be tapback reaction, got %+v", payloads[1])
	}
	convReact, _ := payloads[1].Payload["conversation"].(map[string]any)
	if convReact["is_resolution"] != true || convReact["is_self"] != true {
		t.Fatalf("expected self like tapback to mark is_resolution=true, got %+v", convReact)
	}
}

func TestIMessageMCPToolsRoundTrip(t *testing.T) {
	t.Parallel()
	dbPath := createFixtureChatDB(t)
	st := NewStore(t.TempDir(), "secret", EnvDefaults{IMessageDBPath: dbPath})
	client := NewIMessageClient(st)
	client.GOOS = "darwin"
	defer func() { _ = client.Close() }()

	msgClient := NewMessagesClient(st, client, nil, nil)
	srv := httptest.NewServer(msgClient.MCPHandler())
	defer srv.Close()

	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "messages_read_messages",
			"arguments": map[string]any{
				"channel": "iMessage;-;+14155550101",
				"limit":   10,
			},
		},
	})
	resp, err := srv.Client().Post(srv.URL, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var rpcResp struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		t.Fatal(err)
	}
	if rpcResp.Result.IsError || len(rpcResp.Result.Content) == 0 || !strings.Contains(rpcResp.Result.Content[0].Text, "Hey there") {
		t.Fatalf("unexpected MCP read_messages output: %+v", rpcResp)
	}
}
