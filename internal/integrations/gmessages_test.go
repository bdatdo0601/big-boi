package integrations

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

type fakeGMTransport struct {
	auth         *libgm.AuthData
	eventHandler libgm.EventHandler

	mu              sync.Mutex
	connected       bool
	disconnectCalls int
	configEmail     string
	finishCh        chan string
	sendReqs        []*gmproto.SendMessageRequest
	reactionReqs    []*gmproto.SendReactionRequest
	conversations   []*gmproto.Conversation
	fetchedMsgs     []*gmproto.Message
}

func (f *fakeGMTransport) AuthData() *libgm.AuthData { return f.auth }
func (f *fakeGMTransport) ConfigEmail() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configEmail
}
func (f *fakeGMTransport) SetEventHandler(h libgm.EventHandler) {
	f.mu.Lock()
	f.eventHandler = h
	f.mu.Unlock()
}
func (f *fakeGMTransport) FetchConfig(context.Context) error { return nil }
func (f *fakeGMTransport) StartGaiaPairing(context.Context, context.Context) (string, *libgm.PairingSession, error) {
	return "🥳", &libgm.PairingSession{}, nil
}
func (f *fakeGMTransport) FinishGaiaPairing(ctx context.Context, _ *libgm.PairingSession) (string, error) {
	select {
	case phoneID := <-f.finishCh:
		f.auth.Browser = &gmproto.Device{SourceID: "browser-1"}
		f.auth.Mobile = &gmproto.Device{SourceID: phoneID}
		f.auth.TachyonAuthToken = []byte("secret-tachyon-token")
		return phoneID, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
func (f *fakeGMTransport) Connect(context.Context) error {
	f.mu.Lock()
	f.connected = true
	f.mu.Unlock()
	return nil
}
func (f *fakeGMTransport) Disconnect() {
	f.mu.Lock()
	f.connected = false
	f.disconnectCalls++
	f.mu.Unlock()
}
func (f *fakeGMTransport) IsConnected() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.connected
}
func (f *fakeGMTransport) IsLoggedIn() bool {
	return f.auth != nil && f.auth.Browser != nil && f.auth.TachyonAuthToken != nil
}
func (f *fakeGMTransport) Unpair(context.Context) error { return nil }
func (f *fakeGMTransport) ListConversations(context.Context, *gmproto.ListConversationsRequest) (*gmproto.ListConversationsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &gmproto.ListConversationsResponse{Conversations: f.conversations}, nil
}
func (f *fakeGMTransport) FetchMessages(context.Context, string, int64, *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &gmproto.ListMessagesResponse{Messages: f.fetchedMsgs}, nil
}
func (f *fakeGMTransport) GetConversation(_ context.Context, conversationID string) (*gmproto.Conversation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conversations {
		if c.GetConversationID() == conversationID {
			return c, nil
		}
	}
	return nil, nil
}
func (f *fakeGMTransport) GetOrCreateConversation(_ context.Context, req *gmproto.GetOrCreateConversationRequest) (*gmproto.GetOrCreateConversationResponse, error) {
	num := ""
	if len(req.GetNumbers()) > 0 {
		num = req.GetNumbers()[0].GetNumber()
	}
	return &gmproto.GetOrCreateConversationResponse{
		Status: gmproto.GetOrCreateConversationResponse_SUCCESS,
		Conversation: &gmproto.Conversation{
			ConversationID:    "conv-dm-" + num,
			Name:              num,
			DefaultOutgoingID: "part-me",
		},
	}, nil
}
func (f *fakeGMTransport) SendMessage(_ context.Context, payload *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error) {
	f.mu.Lock()
	f.sendReqs = append(f.sendReqs, payload)
	f.mu.Unlock()
	return &gmproto.SendMessageResponse{Status: gmproto.SendMessageResponse_SUCCESS}, nil
}
func (f *fakeGMTransport) SendReaction(_ context.Context, payload *gmproto.SendReactionRequest) (*gmproto.SendReactionResponse, error) {
	f.mu.Lock()
	f.reactionReqs = append(f.reactionReqs, payload)
	f.mu.Unlock()
	return &gmproto.SendReactionResponse{Success: true}, nil
}
func (f *fakeGMTransport) MarkRead(context.Context, string, string) error { return nil }

func (f *fakeGMTransport) completePair(phoneID string) {
	f.finishCh <- phoneID
}

func (f *fakeGMTransport) emit(evt any) {
	f.mu.Lock()
	h := f.eventHandler
	f.mu.Unlock()
	if h != nil {
		h(evt)
	}
}

func TestGMessagesHistoryStoreAndStream(t *testing.T) {
	t.Parallel()
	hist, err := OpenGMessagesHistoryStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hist.Close() }()

	ctx := t.Context()
	if err := hist.UpsertChat(ctx, GMessagesChat{
		Account:           "personal",
		ChatID:            "conv-1",
		DisplayName:       "Bob",
		DefaultOutgoingID: "part-me",
		ConvType:          "rcs",
	}); err != nil {
		t.Fatal(err)
	}
	if err := hist.UpsertMessage(ctx, GMessagesMessage{
		Account:     "personal",
		ChatID:      "conv-1",
		ChatName:    "Bob",
		MessageID:   "msg-1",
		SenderID:    "+14155550199",
		SenderName:  "Bob",
		MsgType:     "rcs",
		TimestampMs: 1700000001000,
		Text:        "Lunch at noon?",
		Reactions:   []GMessagesReaction{{Emoji: "👍", Participants: []string{"part-me"}, Count: 1}},
	}); err != nil {
		t.Fatal(err)
	}

	chats, err := hist.ListChats(ctx, "personal", 10)
	if err != nil || len(chats) != 1 || chats[0].ChatID != "conv-1" {
		t.Fatalf("unexpected gmessages chats: %+v err=%v", chats, err)
	}
	snap, err := hist.ReadMessages(ctx, "personal", "conv-1", 10)
	if err != nil || len(snap.Messages) != 1 || snap.Messages[0].Text != "Lunch at noon?" || len(snap.Messages[0].Reactions) != 1 {
		t.Fatalf("unexpected ReadMessages snapshot: %+v err=%v", snap, err)
	}
	hits, err := hist.SearchMessages(ctx, "personal", "noon", "", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("unexpected SearchMessages: %+v err=%v", hits, err)
	}
}

func TestParseGoogleMessagesCookies(t *testing.T) {
	t.Parallel()

	curlInput := "curl 'https://messages.google.com/web/config' \\\n  -H 'accept: */*' \\\n  -b 'SID=s1; HSID=h1; OSID=o1; SSID=ss1; APISID=a1; SAPISID=sa1; __Secure-1PSIDTS=t1'"
	parsed, err := ParseGoogleMessagesCookies(curlInput)
	if err != nil {
		t.Fatalf("expected cURL cookies to parse cleanly: %v", err)
	}
	if parsed["SID"] != "s1" || parsed["SAPISID"] != "sa1" || parsed["__Secure-1PSIDTS"] != "t1" {
		t.Fatalf("unexpected parsed cURL cookies: %+v", parsed)
	}

	jsonInput := `{"SID":"s2","HSID":"h2","OSID":"o2","SSID":"ss2","APISID":"a2","SAPISID":"sa2"}`
	if got, jErr := ParseGoogleMessagesCookies(jsonInput); jErr != nil || got["OSID"] != "o2" {
		t.Fatalf("expected JSON object cookies to parse cleanly, got %+v err=%v", got, jErr)
	}

	arrInput := `[{"name":"SID","value":"s3"},{"name":"HSID","value":"h3"},{"name":"OSID","value":"o3"},{"name":"SSID","value":"ss3"},{"name":"APISID","value":"a3"},{"name":"SAPISID","value":"sa3"}]`
	if got, aErr := ParseGoogleMessagesCookies(arrInput); aErr != nil || got["HSID"] != "h3" {
		t.Fatalf("expected JSON array cookies to parse cleanly, got %+v err=%v", got, aErr)
	}

	if _, mErr := ParseGoogleMessagesCookies("Cookie: SID=onlyone; HSID=two"); mErr == nil || !strings.Contains(mErr.Error(), "SAPISID") {
		t.Fatalf("expected missing required cookies error listing SAPISID, got %v", mErr)
	}
}

func TestGMessagesGooglePairIngestMCPAndSSE(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	st := NewStore(dataDir, "secret-key", EnvDefaults{})
	hist, err := OpenGMessagesHistoryStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}

	var (
		mu         sync.Mutex
		transports []*fakeGMTransport
	)
	sampleConv := &gmproto.Conversation{
		ConversationID:    "conv-42",
		Name:              "Alice",
		Type:              gmproto.ConversationType_RCS,
		DefaultOutgoingID: "part-me",
		Participants: []*gmproto.Participant{
			{ID: &gmproto.SmallInfo{ParticipantID: "part-me"}, IsMe: true},
			{ID: &gmproto.SmallInfo{ParticipantID: "part-alice", Number: "+14155550123"}, FullName: "Alice", FormattedNumber: "+14155550123"},
		},
	}

	client := NewGMessagesClient(st, hist, dataDir)
	client.TransportFactory = func(auth *libgm.AuthData) GMessagesTransport {
		tr := &fakeGMTransport{
			auth:          auth,
			configEmail:   "user@example.com",
			finishCh:      make(chan string, 1),
			conversations: []*gmproto.Conversation{sampleConv},
		}
		mu.Lock()
		transports = append(transports, tr)
		mu.Unlock()
		return tr
	}
	client.Start(t.Context())
	defer func() { _ = client.Close() }()

	// 1. Start Google Account + emoji pairing and verify pending emoji session.
	cookieHeader := "SID=s1; HSID=h1; OSID=o1; SSID=ss1; APISID=a1; SAPISID=sa1"
	sess, err := client.StartGooglePair(t.Context(), "pixel", "", cookieHeader, nil)
	if err != nil {
		t.Fatalf("StartGooglePair failed: %v", err)
	}
	if sess.Status != "pending" || sess.Emoji != "🥳" || sess.Email != "user@example.com" || !strings.Contains(sess.EmojiSVGURL, "notoemoji") {
		t.Fatalf("unexpected initial pair session: %+v", sess)
	}

	mu.Lock()
	pairTr := transports[0]
	mu.Unlock()
	pairTr.completePair("phone-pixel-9")

	var linked GMessagesPairSession
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := client.GetPairStatus(sess.ID)
		if cur.Status == "linked" {
			linked = cur
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if linked.Status != "linked" || linked.PhoneID != "phone-pixel-9" || linked.Email != "user@example.com" {
		t.Fatalf("expected linked pair session, got %+v", linked)
	}

	// Public account projection must hide the raw AccessToken session blob while marking Connected=true.
	pubs := st.ListPublic(ProviderGMessages)
	if len(pubs) != 1 || !pubs[0].Connected || !pubs[0].HasToken || pubs[0].Email != "user@example.com" || pubs[0].Metadata["pair_mode"] != "google" {
		t.Fatalf("unexpected public gmessages account: %+v", pubs)
	}

	// Wait for runtime worker to connect.
	var runtimeTr *fakeGMTransport
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if rt, ok := client.runtimeForAccount("pixel"); ok && rt.connected {
			runtimeTr = rt.transport.(*fakeGMTransport)
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if runtimeTr == nil {
		t.Fatal("expected connected gmessages runtime after Google emoji pairing")
	}

	// 2. Emit ClientReady, AuthTokenRefreshed, an old historical message, and a live incoming message.
	runtimeTr.emit(&events.ClientReady{SessionID: "sess-1", Conversations: []*gmproto.Conversation{sampleConv}})
	runtimeTr.auth.TachyonAuthToken = []byte("rotated-tachyon-token")
	runtimeTr.emit(&events.AuthTokenRefreshed{})
	runtimeTr.emit(&libgm.WrappedMessage{
		IsOld: true,
		Message: &gmproto.Message{
			MessageID:      "msg-old",
			ConversationID: "conv-42",
			ParticipantID:  "part-alice",
			Timestamp:      1700000000000000,
			MessageStatus:  &gmproto.MessageStatus{Status: gmproto.MessageStatusType_INCOMING_COMPLETE},
			MessageInfo: []*gmproto.MessageInfo{{
				Data: &gmproto.MessageInfo_MessageContent{MessageContent: &gmproto.MessageContent{Content: "Older history"}},
			}},
		},
	})
	runtimeTr.emit(&libgm.WrappedMessage{
		IsOld: false,
		Message: &gmproto.Message{
			MessageID:      "msg-live",
			ConversationID: "conv-42",
			ParticipantID:  "part-alice",
			Timestamp:      1700000005000000,
			Type:           4,
			MessageStatus:  &gmproto.MessageStatus{Status: gmproto.MessageStatusType_INCOMING_COMPLETE},
			MessageInfo: []*gmproto.MessageInfo{{
				Data: &gmproto.MessageInfo_MessageContent{MessageContent: &gmproto.MessageContent{Content: "Ping on RCS"}},
			}},
		},
	})

	// SSE stream should receive the live event and skip IsOld historical replay.
	sseCtx, sseCancel := context.WithCancel(t.Context())
	defer sseCancel()
	sseSrv := httptest.NewServer(client.StreamHandler())
	defer sseSrv.Close()

	req, err := http.NewRequestWithContext(sseCtx, http.MethodGet, sseSrv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	scanner := bufio.NewScanner(resp.Body)
	var eventJSON string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data: ") {
			eventJSON = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	sseCancel()
	if !strings.Contains(eventJSON, "bigboi.gmessages.message") ||
		!strings.Contains(eventJSON, "Ping on RCS") ||
		!strings.Contains(eventJSON, `"visibility":"private"`) ||
		strings.Contains(eventJSON, "Older history") {
		t.Fatalf("unexpected SSE event payload: %s", eventJSON)
	}

	// Verify AuthTokenRefreshed persisted updated token.
	acct, ok := st.Get(ProviderGMessages, "pixel")
	if !ok || !strings.Contains(acct.AccessToken, "cm90YXRlZC10YWNoeW9uLXRva2Vu") {
		t.Fatalf("expected rotated tachyon token persisted in encrypted store")
	}

	// 3. Test MCP read/search/send/reaction tools via unified MessagesClient.
	msgClient := NewMessagesClient(st, nil, nil, client)
	mcpSrv := httptest.NewServer(msgClient.MCPHandler())
	defer mcpSrv.Close()

	callMCP := func(body string) string {
		r, rErr := http.Post(mcpSrv.URL, "application/json", bytes.NewBufferString(body))
		if rErr != nil {
			t.Fatal(rErr)
		}
		defer func() { _ = r.Body.Close() }()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		return buf.String()
	}

	listOut := callMCP(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	for _, tool := range []string{"messages_health", "messages_list_accounts", "messages_list_chats", "messages_read_messages", "messages_search_messages", "messages_send_message", "messages_send_reaction"} {
		if !strings.Contains(listOut, tool) {
			t.Fatalf("missing tool %s in tools/list: %s", tool, listOut)
		}
	}
	readOut := callMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"messages_read_messages","arguments":{"provider":"gmessages","account":"pixel","chat_id":"conv-42","limit":10}}}`)
	if !strings.Contains(readOut, "Ping on RCS") || !strings.Contains(readOut, "Older history") {
		t.Fatalf("unexpected messages_read_messages output: %s", readOut)
	}
	sendOut := callMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"messages_send_message","arguments":{"provider":"gmessages","account":"pixel","chat_id":"conv-42","text":"Copy that"}}}`)
	if !strings.Contains(sendOut, `"isError":false`) || !strings.Contains(sendOut, `SUCCESS`) {
		t.Fatalf("unexpected messages_send_message output: %s", sendOut)
	}
	reactOut := callMCP(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"messages_send_reaction","arguments":{"provider":"gmessages","account":"pixel","message_id":"msg-live","emoji":"👍"}}}`)
	if !strings.Contains(reactOut, `"isError":false`) || !strings.Contains(reactOut, `msg-live`) {
		t.Fatalf("unexpected messages_send_reaction output: %s", reactOut)
	}

	// 4. TestAccount verification.
	testRes, err := client.TestAccount(t.Context(), "pixel")
	if err != nil || testRes["ok"] != true || testRes["connected"] != true {
		t.Fatalf("unexpected TestAccount result: %+v err=%v", testRes, err)
	}
}
