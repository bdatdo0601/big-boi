package integrations

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeSignalLinkProc struct {
	uriCh  chan string
	waitCh chan error
}

func (p *fakeSignalLinkProc) URI() <-chan string { return p.uriCh }
func (p *fakeSignalLinkProc) Wait() error        { return <-p.waitCh }
func (p *fakeSignalLinkProc) Cancel() {
	select {
	case p.waitCh <- context.Canceled:
	default:
	}
}

func TestSignalHistoryStoreAndStream(t *testing.T) {
	t.Parallel()
	hist, err := OpenSignalHistoryStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hist.Close() }()

	ctx := t.Context()
	if err := hist.InsertMessage(ctx, SignalMessage{
		Account:     "personal",
		ChatID:      "+14155550199",
		ChatName:    "Bob",
		Sender:      "+14155550199",
		TimestampMs: 1700000001000,
		Text:        "Meet at noon?",
	}); err != nil {
		t.Fatal(err)
	}

	chats, err := hist.ListChats(ctx, "personal", 10)
	if err != nil || len(chats) != 1 || chats[0].ChatID != "+14155550199" {
		t.Fatalf("unexpected signal chats: %+v err=%v", chats, err)
	}

	snap, err := hist.ReadMessages(ctx, "personal", "+14155550199", 10)
	if err != nil || len(snap.Messages) != 1 || snap.Messages[0].Text != "Meet at noon?" {
		t.Fatalf("unexpected ReadMessages snapshot: %+v err=%v", snap, err)
	}

	hits, err := hist.SearchMessages(ctx, "personal", "noon", "", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("unexpected SearchMessages: %+v err=%v", hits, err)
	}
}

func TestSignalDaemonIngestMCPAndQRLinking(t *testing.T) {
	t.Parallel()
	var (
		rpcMu    sync.Mutex
		rpcCalls []string
	)
	mockRPC := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			fl, _ := w.(http.Flusher)
			_, _ = fmt.Fprintf(w, "event: receive\ndata: %s\n\n", `{"account":"+14155550000","envelope":{"sourceNumber":"+14155550123","sourceName":"Alice","timestamp":1700000002000,"dataMessage":{"timestamp":1700000002000,"message":"Ping from Signal"}}}`)
			_, _ = fmt.Fprintf(w, "event: receive\ndata: %s\n\n", `{"account":"+14155550000","envelope":{"sourceNumber":"+14155550000","timestamp":1700000003000,"syncMessage":{"sentMessage":{"destinationNumber":"+14155550123","timestamp":1700000003000,"reaction":{"emoji":"✅","targetAuthorNumber":"+14155550123","targetSentTimestamp":1700000002000}}}}}`)
			if fl != nil {
				fl.Flush()
			}
			<-r.Context().Done()
		case "/api/v1/rpc":
			var req struct {
				ID     string         `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			rpcMu.Lock()
			rpcCalls = append(rpcCalls, req.Method)
			rpcMu.Unlock()

			w.Header().Set("Content-Type", "application/json")
			var result any
			switch req.Method {
			case "version":
				result = map[string]string{"version": "0.13.12"}
			case "listAccounts":
				result = []map[string]string{{"number": "+14155550000"}}
			case "listGroups":
				result = []map[string]string{{"id": "grp123456789012345678901234", "name": "Family"}}
			case "listContacts":
				result = []map[string]string{{"number": "+14155550123", "name": "Alice"}}
			case "send":
				result = map[string]any{"timestamp": 1700000004000}
			case "sendReaction":
				result = map[string]any{"timestamp": 1700000005000}
			default:
				result = map[string]any{}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  result,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockRPC.Close()

	dataDir := t.TempDir()
	st := NewStore(dataDir, "secret", EnvDefaults{SignalRPCURL: mockRPC.URL})
	if _, err := st.Upsert(Account{
		ID:       "personal",
		Provider: ProviderSignal,
		Label:    "Personal Signal",
		Username: "+14155550000",
		Enabled:  true,
		Default:  true,
		Metadata: map[string]string{
			"account": "+14155550000",
			"rpc_url": mockRPC.URL,
		},
	}); err != nil {
		t.Fatal(err)
	}

	hist, err := OpenSignalHistoryStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	client := NewSignalClient(st, hist, dataDir, mockRPC.Client())
	client.GOOS = "linux"
	client.Start(t.Context())
	defer func() { _ = client.Close() }()

	// Wait for the SSE ingester to store the two envelopes from mockRPC.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		recs, lErr := hist.ListEventsAfter(t.Context(), 0, 10)
		if lErr == nil && len(recs) >= 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Verify /internal/stream/signal delivers private FleetBusEvents.
	streamSrv := httptest.NewServer(client.StreamHandler())
	defer streamSrv.Close()
	sCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	sReq, _ := http.NewRequestWithContext(sCtx, http.MethodGet, streamSrv.URL, nil)
	sResp, err := streamSrv.Client().Do(sReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sResp.Body.Close() }()

	scanner := bufio.NewScanner(sResp.Body)
	var streamed []FleetBusEvent
	for scanner.Scan() {
		if raw, ok := strings.CutPrefix(scanner.Text(), "data: "); ok {
			var ev FleetBusEvent
			if uErr := json.Unmarshal([]byte(raw), &ev); uErr != nil {
				t.Fatal(uErr)
			}
			streamed = append(streamed, ev)
			if len(streamed) == 2 {
				cancel()
				break
			}
		}
	}
	if len(streamed) != 2 {
		t.Fatalf("expected 2 Signal SSE events, got %d", len(streamed))
	}
	if streamed[0].Type != "bigboi.signal.message" || streamed[0].Payload["visibility"] != "private" {
		t.Fatalf("unexpected first Signal SSE event: %+v", streamed[0])
	}
	conv1, _ := streamed[0].Payload["conversation"].(map[string]any)
	if conv1["provider"] != "signal" || conv1["read_tool"] != signalReadToolName {
		t.Fatalf("unexpected Signal conversation metadata: %+v", conv1)
	}
	if streamed[1].Type != "bigboi.signal.reaction" {
		t.Fatalf("expected second Signal SSE event to be reaction, got %+v", streamed[1])
	}
	conv2, _ := streamed[1].Payload["conversation"].(map[string]any)
	if conv2["is_resolution"] != true || conv2["is_self"] != true {
		t.Fatalf("expected self ✅ reaction to mark is_resolution=true, got %+v", conv2)
	}

	// Test MCP send & read tools via unified MessagesClient.
	msgClient := NewMessagesClient(st, nil, client, nil)
	mcpSrv := httptest.NewServer(msgClient.MCPHandler())
	defer mcpSrv.Close()

	sendBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "messages_send_message",
			"arguments": map[string]any{
				"provider":  "signal",
				"account":   "personal",
				"recipient": "+14155550123",
				"text":      "Reply from Big Boi",
			},
		},
	})
	resp, err := mcpSrv.Client().Post(mcpSrv.URL, "application/json", bytes.NewReader(sendBody))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	snap, err := hist.ReadMessages(t.Context(), "personal", "+14155550123", 10)
	if err != nil || len(snap.Messages) != 3 || snap.Messages[0].Text != "Ping from Signal" || snap.Messages[2].Text != "Reply from Big Boi" {
		t.Fatalf("expected incoming, reaction, and sent message in local SQLite history, got %+v err=%v", snap, err)
	}

	testOut, err := client.TestAccount(t.Context(), "personal")
	if err != nil || testOut["ok"] != true || testOut["version"] != "0.13.12" {
		t.Fatalf("unexpected TestAccount output: %+v err=%v", testOut, err)
	}

	// QR linking session lifecycle.
	fakeProc := &fakeSignalLinkProc{
		uriCh:  make(chan string, 1),
		waitCh: make(chan error, 1),
	}
	fakeProc.uriCh <- "sgnl://linkdevice?uuid=test-uuid&pub_key=abc"
	client.LinkStarter = func(_ context.Context, _, _, _ string) (SignalLinkProcess, error) {
		return fakeProc, nil
	}
	sess, err := client.StartLink(t.Context(), "big-boi", "linked-acct", "Linked")
	if err != nil {
		t.Fatalf("StartLink failed: %v", err)
	}
	if sess.Status != "pending" || !strings.HasPrefix(sess.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("unexpected StartLink session: %+v", sess)
	}
	cancelled, ok := client.CancelLink(sess.ID)
	if !ok || cancelled.Status != "cancelled" {
		t.Fatalf("expected CancelLink to cancel session, got %+v ok=%v", cancelled, ok)
	}
}
