package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

func postMessagesMCP(t *testing.T, handler http.Handler, payload any) (isErr bool, text string, raw string) {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp/messages", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("MCP HTTP status=%d body=%s", rec.Code, rec.Body.String())
	}
	raw = rec.Body.String()
	var rpcResp struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rpcResp); err == nil && len(rpcResp.Result.Content) > 0 {
		return rpcResp.Result.IsError, rpcResp.Result.Content[0].Text, raw
	}
	return false, "", raw
}

func TestMessagesMCPDynamicToolsListDarwinVsLinux(t *testing.T) {
	t.Parallel()
	st := NewStore(t.TempDir(), "secret", EnvDefaults{})
	im := NewIMessageClient(st)
	sig := NewSignalClient(st, nil, t.TempDir(), nil)
	gm := NewGMessagesClient(st, nil, t.TempDir())

	msgDarwin := NewMessagesClient(st, im, sig, gm)
	msgDarwin.GOOS = "darwin"

	_, _, rawDarwin := postMessagesMCP(t, msgDarwin.MCPHandler(), map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/list",
	})
	var darwinList struct {
		Result struct {
			Tools []mcpToolDefinition `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(rawDarwin), &darwinList); err != nil {
		t.Fatal(err)
	}
	if len(darwinList.Result.Tools) != 7 {
		t.Fatalf("expected 7 unified tools on darwin, got %d", len(darwinList.Result.Tools))
	}
	if !strings.Contains(rawDarwin, `"imessage"`) || !strings.Contains(rawDarwin, `"signal"`) || !strings.Contains(rawDarwin, `"gmessages"`) {
		t.Fatalf("expected all 3 providers in darwin tools/list schema, got %s", rawDarwin)
	}

	msgLinux := NewMessagesClient(st, im, sig, gm)
	msgLinux.GOOS = "linux"
	_, _, rawLinux := postMessagesMCP(t, msgLinux.MCPHandler(), map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/list",
	})
	var linuxList struct {
		Result struct {
			Tools []mcpToolDefinition `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(rawLinux), &linuxList); err != nil {
		t.Fatal(err)
	}
	if len(linuxList.Result.Tools) != 7 {
		t.Fatalf("expected 7 unified tools on linux, got %d", len(linuxList.Result.Tools))
	}
	// provider enum must exclude imessage on Linux.
	props, _ := linuxList.Result.Tools[0].InputSchema["properties"].(map[string]any)
	provProp, _ := props["provider"].(map[string]any)
	enumVals, _ := provProp["enum"].([]any)
	if len(enumVals) != 2 || enumVals[0] != "signal" || enumVals[1] != "gmessages" {
		t.Fatalf("expected linux provider enum [signal gmessages], got %+v", enumVals)
	}
}

func TestMessagesMCPCrossProviderRoutingAndReconciliation(t *testing.T) {
	t.Parallel()
	dbPath := createFixtureChatDB(t)
	st := NewStore(t.TempDir(), "secret", EnvDefaults{IMessageDBPath: dbPath})

	if _, err := st.Upsert(Account{
		ID:       "mac-imsg",
		Provider: ProviderIMessage,
		Label:    "Mac Messages",
		Enabled:  true,
		Default:  true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(Account{
		ID:       "sig-main",
		Provider: ProviderSignal,
		Label:    "Signal",
		Username: "+14155550100",
		Enabled:  true,
		Default:  true,
		Metadata: map[string]string{"rpc_url": "http://127.0.0.1:19999"},
	}); err != nil {
		t.Fatal(err)
	}
	authJSON, _ := json.Marshal(libgm.AuthData{
		Browser:          &gmproto.Device{SourceID: "b1"},
		Mobile:           &gmproto.Device{SourceID: "p1"},
		TachyonAuthToken: []byte("tok"),
	})
	if _, err := st.Upsert(Account{
		ID:          "pixel",
		Provider:    ProviderGMessages,
		Label:       "Pixel",
		Enabled:     true,
		Default:     true,
		AccessToken: string(authJSON),
	}); err != nil {
		t.Fatal(err)
	}

	var sentIMessage [][]string
	im := NewIMessageClient(st)
	im.GOOS = "darwin"
	im.ExecFn = func(_ context.Context, bin string, args []string, _ []string) (string, string, error) {
		sentIMessage = append(sentIMessage, append([]string{bin}, args...))
		return "", "", nil
	}

	sigHist, err := OpenSignalHistoryStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sigHist.Close() }()
	if err := sigHist.InsertMessage(t.Context(), SignalMessage{
		Account:     "sig-main",
		ChatID:      "+14155550177",
		ChatName:    "Alice Signal",
		Sender:      "+14155550177",
		TimestampMs: 1700000010000,
		Timestamp:   "2026-12-10T10:00:00Z",
		Text:        "Dinner tacos on Signal",
	}); err != nil {
		t.Fatal(err)
	}
	rpcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"1","result":{"timestamp":1700000020000}}`))
	}))
	defer rpcSrv.Close()
	if _, err := st.Patch(ProviderSignal, "sig-main", AccountPatch{
		Metadata: map[string]string{"rpc_url": rpcSrv.URL},
	}); err != nil {
		t.Fatal(err)
	}
	sig := NewSignalClient(st, sigHist, t.TempDir(), rpcSrv.Client())

	gmHist, err := OpenGMessagesHistoryStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gmHist.Close() }()
	if err := gmHist.UpsertMessage(t.Context(), GMessagesMessage{
		Account:     "pixel",
		ChatID:      "conv-gm-99",
		ChatName:    "Sam RCS",
		MessageID:   "msg-gm-1",
		SenderID:    "+14155550188",
		SenderName:  "Sam",
		TimestampMs: 1700000050000,
		Timestamp:   "2026-12-10T12:00:00Z",
		Text:        "Dinner ramen on RCS",
	}); err != nil {
		t.Fatal(err)
	}
	gm := NewGMessagesClient(st, gmHist, t.TempDir())
	fakeGM := &fakeGMTransport{auth: &libgm.AuthData{}}
	gm.runtimes["pixel"] = &gmAccountRuntime{
		accountID: "pixel",
		transport: fakeGM,
		connected: true,
	}

	msg := NewMessagesClient(st, im, sig, gm)
	msg.GOOS = "darwin"
	h := msg.MCPHandler()

	// 1. messages_health across all providers.
	isErr, healthTxt, _ := postMessagesMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  map[string]any{"name": "messages_health", "arguments": map[string]any{}},
	})
	if isErr || !strings.Contains(healthTxt, `"imessage"`) || !strings.Contains(healthTxt, `"signal"`) || !strings.Contains(healthTxt, `"gmessages"`) {
		t.Fatalf("unexpected messages_health output: err=%v text=%s", isErr, healthTxt)
	}

	// 2. messages_list_accounts returns accounts from all 3 providers.
	isErr, acctTxt, _ := postMessagesMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params":  map[string]any{"name": "messages_list_accounts", "arguments": map[string]any{}},
	})
	if isErr || !strings.Contains(acctTxt, "mac-imsg") || !strings.Contains(acctTxt, "sig-main") || !strings.Contains(acctTxt, "pixel") {
		t.Fatalf("unexpected messages_list_accounts output: err=%v text=%s", isErr, acctTxt)
	}

	// 3. messages_list_chats fan-out merges chats across providers.
	isErr, chatsTxt, _ := postMessagesMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params":  map[string]any{"name": "messages_list_chats", "arguments": map[string]any{"limit": 10}},
	})
	if isErr || !strings.Contains(chatsTxt, "conv-gm-99") || !strings.Contains(chatsTxt, "+14155550177") || !strings.Contains(chatsTxt, "iMessage;+;chat12345") {
		t.Fatalf("unexpected fan-out messages_list_chats output: err=%v text=%s", isErr, chatsTxt)
	}

	// 4. messages_search_messages fan-out searches across providers.
	isErr, searchTxt, _ := postMessagesMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "tools/call",
		"params":  map[string]any{"name": "messages_search_messages", "arguments": map[string]any{"query": "Dinner", "limit": 10}},
	})
	if isErr || !strings.Contains(searchTxt, "attributedBody") || !strings.Contains(searchTxt, "Dinner tacos on Signal") || !strings.Contains(searchTxt, "Dinner ramen on RCS") {
		t.Fatalf("unexpected fan-out messages_search_messages output: err=%v text=%s", isErr, searchTxt)
	}

	// 5. Fleet reconciliation contract: messages_read_messages WITHOUT provider resolves cleanly by account, GUID, and history probe.
	isErr, readSigTxt, _ := postMessagesMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "messages_read_messages",
			"arguments": map[string]any{
				"account": "sig-main",
				"channel": "+14155550177",
				"limit":   10,
			},
		},
	})
	var snapSig ConversationReadSnapshot
	if isErr || json.Unmarshal([]byte(readSigTxt), &snapSig) != nil || len(snapSig.Messages) != 1 || snapSig.Messages[0].Text != "Dinner tacos on Signal" {
		t.Fatalf("expected top-level ConversationReadSnapshot for signal without provider, err=%v text=%s", isErr, readSigTxt)
	}

	isErr, readProbeTxt, _ := postMessagesMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      6,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "messages_read_messages",
			"arguments": map[string]any{
				"account": "default",
				"channel": "conv-gm-99",
				"limit":   10,
			},
		},
	})
	var snapGM ConversationReadSnapshot
	if isErr || json.Unmarshal([]byte(readProbeTxt), &snapGM) != nil || len(snapGM.Messages) != 1 || snapGM.Messages[0].Text != "Dinner ramen on RCS" {
		t.Fatalf("expected probe fallback ConversationReadSnapshot for gmessages, err=%v text=%s", isErr, readProbeTxt)
	}

	// 6. messages_send_message rejects ambiguous provider when multiple providers are enabled, and routes when specified.
	isErr, ambigTxt, _ := postMessagesMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      7,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "messages_send_message",
			"arguments": map[string]any{"recipient": "+14155550101", "text": "Hi"},
		},
	})
	if !isErr || !strings.Contains(ambigTxt, "ambiguous or missing provider") {
		t.Fatalf("expected ambiguous provider error on write, got err=%v text=%s", isErr, ambigTxt)
	}

	isErr, sendIMTxt, _ := postMessagesMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      8,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "messages_send_message",
			"arguments": map[string]any{"provider": "imessage", "recipient": "+14155550101", "text": "Hello Mac"},
		},
	})
	if isErr || !strings.Contains(sendIMTxt, `"provider":"imessage"`) || len(sentIMessage) == 0 {
		t.Fatalf("expected iMessage send dispatch, got err=%v text=%s", isErr, sendIMTxt)
	}

	// 7. messages_send_reaction routes to Signal/GMessages and rejects iMessage.
	isErr, reactIMTxt, _ := postMessagesMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      9,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "messages_send_reaction",
			"arguments": map[string]any{"provider": "imessage", "emoji": "❤️"},
		},
	})
	if !isErr || !strings.Contains(reactIMTxt, "does not support programmatic Tapback") {
		t.Fatalf("expected iMessage reaction rejection, got err=%v text=%s", isErr, reactIMTxt)
	}

	isErr, reactSigTxt, _ := postMessagesMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      10,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "messages_send_reaction",
			"arguments": map[string]any{"recipient": "+14155550177", "target_timestamp": 1700000010000, "emoji": "👍"},
		},
	})
	if isErr || !strings.Contains(reactSigTxt, `"provider":"signal"`) {
		t.Fatalf("expected Signal reaction routing, got err=%v text=%s", isErr, reactSigTxt)
	}

	isErr, reactGMTxt, _ := postMessagesMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      11,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "messages_send_reaction",
			"arguments": map[string]any{"account": "pixel", "message_id": "msg-gm-1", "emoji": "❤️"},
		},
	})
	if isErr || !strings.Contains(reactGMTxt, `"provider":"gmessages"`) {
		t.Fatalf("expected GMessages reaction routing, got err=%v text=%s", isErr, reactGMTxt)
	}
}
