package integrations

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	qrcode "github.com/skip2/go-qrcode"
	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
	"go.mau.fi/util/exhttp"
)

const (
	gmessagesServerName   = "big-boi-gmessages"
	gmessagesReadToolName = "mcp__big-boi-gmessages__gmessages_read_messages"
	gmessagesSendToolName = "mcp__big-boi-gmessages__gmessages_send_message"

	gmessagesQRRefreshInterval = 28 * time.Second
	gmessagesMaxQRRefreshes    = 6
)

// GMessagesTransport abstracts libgm.Client so runtime behavior and pairing can be unit-tested offline.
type GMessagesTransport interface {
	AuthData() *libgm.AuthData
	SetEventHandler(handler libgm.EventHandler)
	SetPairCallback(cb func(data *gmproto.PairedData))
	FetchConfig(ctx context.Context) error
	StartLogin(ctx context.Context) (string, error)
	RefreshPhoneRelay() (string, error)
	Connect(ctx context.Context) error
	Disconnect()
	IsConnected() bool
	IsLoggedIn() bool
	Unpair(ctx context.Context) error
	ListConversations(ctx context.Context, req *gmproto.ListConversationsRequest) (*gmproto.ListConversationsResponse, error)
	FetchMessages(ctx context.Context, conversationID string, count int64, cursor *gmproto.Cursor) (*gmproto.ListMessagesResponse, error)
	GetConversation(ctx context.Context, conversationID string) (*gmproto.Conversation, error)
	GetOrCreateConversation(ctx context.Context, req *gmproto.GetOrCreateConversationRequest) (*gmproto.GetOrCreateConversationResponse, error)
	SendMessage(ctx context.Context, payload *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error)
	SendReaction(ctx context.Context, payload *gmproto.SendReactionRequest) (*gmproto.SendReactionResponse, error)
	MarkRead(ctx context.Context, conversationID, messageID string) error
}

// GMessagesTransportFactory creates a GMessagesTransport from an AuthData session.
type GMessagesTransportFactory func(auth *libgm.AuthData) GMessagesTransport

type libgmTransport struct {
	cli *libgm.Client
}

func defaultGMessagesTransportFactory(auth *libgm.AuthData) GMessagesTransport {
	if auth == nil {
		auth = libgm.NewAuthData()
	}
	cli := libgm.NewClient(auth, nil, zerolog.Nop(), exhttp.ClientSettings{})
	return &libgmTransport{cli: cli}
}

func (t *libgmTransport) AuthData() *libgm.AuthData { return t.cli.AuthData }
func (t *libgmTransport) SetEventHandler(h libgm.EventHandler) {
	t.cli.SetEventHandler(h)
}
func (t *libgmTransport) SetPairCallback(cb func(data *gmproto.PairedData)) {
	if cb == nil {
		t.cli.PairCallback.Store(nil)
		return
	}
	t.cli.PairCallback.Store(&cb)
}
func (t *libgmTransport) FetchConfig(ctx context.Context) error { return t.cli.FetchConfig(ctx) }
func (t *libgmTransport) StartLogin(ctx context.Context) (string, error) {
	return t.cli.StartLogin(ctx)
}
func (t *libgmTransport) RefreshPhoneRelay() (string, error) { return t.cli.RefreshPhoneRelay() }
func (t *libgmTransport) Connect(ctx context.Context) error  { return t.cli.Connect(ctx) }
func (t *libgmTransport) Disconnect()                      { t.cli.Disconnect() }
func (t *libgmTransport) IsConnected() bool                { return t.cli.IsConnected() }
func (t *libgmTransport) IsLoggedIn() bool                 { return t.cli.IsLoggedIn() }
func (t *libgmTransport) Unpair(ctx context.Context) error { return t.cli.Unpair(ctx) }
func (t *libgmTransport) ListConversations(ctx context.Context, req *gmproto.ListConversationsRequest) (*gmproto.ListConversationsResponse, error) {
	return t.cli.ListConversations(ctx, req)
}
func (t *libgmTransport) FetchMessages(ctx context.Context, conversationID string, count int64, cursor *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
	return t.cli.FetchMessages(ctx, conversationID, count, cursor)
}
func (t *libgmTransport) GetConversation(ctx context.Context, conversationID string) (*gmproto.Conversation, error) {
	return t.cli.GetConversation(ctx, conversationID)
}
func (t *libgmTransport) GetOrCreateConversation(ctx context.Context, req *gmproto.GetOrCreateConversationRequest) (*gmproto.GetOrCreateConversationResponse, error) {
	return t.cli.GetOrCreateConversation(ctx, req)
}
func (t *libgmTransport) SendMessage(ctx context.Context, payload *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error) {
	return t.cli.SendMessage(ctx, payload)
}
func (t *libgmTransport) SendReaction(ctx context.Context, payload *gmproto.SendReactionRequest) (*gmproto.SendReactionResponse, error) {
	return t.cli.SendReaction(ctx, payload)
}
func (t *libgmTransport) MarkRead(ctx context.Context, conversationID, messageID string) error {
	return t.cli.MarkRead(ctx, conversationID, messageID)
}

// GMessagesHostStatus summarizes Google Messages pairing and connection state across accounts.
type GMessagesHostStatus struct {
	Supported         bool     `json:"supported"`
	OS                string   `json:"os"`
	PairedAccounts    []string `json:"pairedAccounts,omitempty"`
	ConnectedAccounts []string `json:"connectedAccounts,omitempty"`
	PhoneResponding   bool     `json:"phoneResponding"`
	LastError         string   `json:"lastError,omitempty"`
	Reason            string   `json:"reason,omitempty"`
}

// GMessagesPairSession tracks an interactive QR device-pairing flow for Google Messages.
type GMessagesPairSession struct {
	ID        string `json:"id"`
	Status    string `json:"status"` // pending | linked | error | cancelled
	AccountID string `json:"accountId"`
	Label     string `json:"label"`
	QRUrl     string `json:"qrUrl,omitempty"`
	QRDataURL string `json:"qrDataUrl,omitempty"`
	PhoneID   string `json:"phoneId,omitempty"`
	Error     string `json:"error,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

type gmAccountRuntime struct {
	accountID         string
	tokenHash         string
	transport         GMessagesTransport
	cancel            context.CancelFunc
	connected         bool
	phoneResponding   bool
	lastError         string
	simPayload        *gmproto.SIMPayload
	rcsEnabled        bool
	defaultOutgoingID string
	participants      map[string]map[string]GMessagesParticipant // chatID -> participantID -> info
	eventCh           chan any
	doneCh            chan struct{}
}

// GMessagesClient manages paired Google Messages sessions, SQLite history, SSE stream, and MCP tools.
type GMessagesClient struct {
	Store              *Store
	History            *GMessagesHistoryStore
	DataDir            string
	GOOS               string
	TransportFactory   GMessagesTransportFactory
	PostPairDelay      time.Duration
	QRRefreshInterval  time.Duration
	MaxQRRefreshRounds int
	nowFn              func() time.Time

	mu          sync.Mutex
	started     bool
	rootCtx     context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	runtimes    map[string]*gmAccountRuntime
	reloadCh    chan struct{}
	pairMu      sync.Mutex
	pairSession map[string]*GMessagesPairSession
	pairCancel  map[string]context.CancelFunc
}

// NewGMessagesClient constructs a GMessagesClient backed by store and history.
func NewGMessagesClient(store *Store, history *GMessagesHistoryStore, dataDir string) *GMessagesClient {
	return &GMessagesClient{
		Store:              store,
		History:            history,
		DataDir:            dataDir,
		GOOS:               runtime.GOOS,
		TransportFactory:   defaultGMessagesTransportFactory,
		PostPairDelay:      2 * time.Second,
		QRRefreshInterval:  gmessagesQRRefreshInterval,
		MaxQRRefreshRounds: gmessagesMaxQRRefreshes,
		nowFn:              time.Now,
		runtimes:           make(map[string]*gmAccountRuntime),
		reloadCh:           make(chan struct{}, 1),
		pairSession:        make(map[string]*GMessagesPairSession),
		pairCancel:         make(map[string]context.CancelFunc),
	}
}

func (c *GMessagesClient) transportFactory() GMessagesTransportFactory {
	if c != nil && c.TransportFactory != nil {
		return c.TransportFactory
	}
	return defaultGMessagesTransportFactory
}

func (c *GMessagesClient) effectiveOS() string {
	if c != nil && strings.TrimSpace(c.GOOS) != "" {
		return strings.ToLower(strings.TrimSpace(c.GOOS))
	}
	return runtime.GOOS
}

// Start launches the background Google Messages connection supervisor.
func (c *GMessagesClient) Start(parent context.Context) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	c.started = true
	ctx, cancel := context.WithCancel(parent)
	c.rootCtx = ctx
	c.cancel = cancel
	c.mu.Unlock()

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.runSupervisor(ctx)
	}()
}

// Reload signals the supervisor to reconcile enabled paired accounts.
func (c *GMessagesClient) Reload() {
	if c == nil {
		return
	}
	select {
	case c.reloadCh <- struct{}{}:
	default:
	}
}

// Close disconnects all runtimes, cancels active pairing flows, and closes the SQLite history store.
func (c *GMessagesClient) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	cancel := c.cancel
	c.cancel = nil
	c.started = false
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	c.stopAllRuntimes()
	c.wg.Wait()

	c.pairMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(c.pairCancel))
	for _, fn := range c.pairCancel {
		cancels = append(cancels, fn)
	}
	c.pairCancel = make(map[string]context.CancelFunc)
	c.pairMu.Unlock()
	for _, fn := range cancels {
		fn()
	}

	if c.History != nil {
		return c.History.Close()
	}
	return nil
}

func (c *GMessagesClient) runSupervisor(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	c.reconcileRuntimes(ctx)
	for {
		select {
		case <-ctx.Done():
			c.stopAllRuntimes()
			return
		case <-c.reloadCh:
			c.reconcileRuntimes(ctx)
		case <-ticker.C:
			c.reconcileRuntimes(ctx)
		}
	}
}

func (c *GMessagesClient) reconcileRuntimes(ctx context.Context) {
	if c == nil || c.Store == nil {
		return
	}
	want := make(map[string]Account)
	for _, a := range c.Store.List(ProviderGMessages) {
		if a.Enabled && strings.TrimSpace(a.AccessToken) != "" {
			want[a.ID] = a
		}
	}

	c.mu.Lock()
	var toStop []*gmAccountRuntime
	for id, rt := range c.runtimes {
		acct, ok := want[id]
		if !ok || rt.tokenHash != acct.AccessToken {
			delete(c.runtimes, id)
			toStop = append(toStop, rt)
		}
	}
	var toStart []Account
	for id, acct := range want {
		if _, exists := c.runtimes[id]; !exists {
			toStart = append(toStart, acct)
		}
	}
	c.mu.Unlock()

	for _, rt := range toStop {
		rt.stop()
	}
	for _, acct := range toStart {
		c.startAccountRuntime(ctx, acct)
	}
}

func (c *GMessagesClient) stopAllRuntimes() {
	c.mu.Lock()
	rts := make([]*gmAccountRuntime, 0, len(c.runtimes))
	for id, rt := range c.runtimes {
		rts = append(rts, rt)
		delete(c.runtimes, id)
	}
	c.mu.Unlock()
	for _, rt := range rts {
		rt.stop()
	}
}

func (rt *gmAccountRuntime) stop() {
	if rt == nil {
		return
	}
	if rt.cancel != nil {
		rt.cancel()
	}
	if rt.transport != nil {
		rt.transport.Disconnect()
	}
	<-rt.doneCh
}

func (c *GMessagesClient) startAccountRuntime(parent context.Context, acct Account) {
	var auth libgm.AuthData
	if err := json.Unmarshal([]byte(acct.AccessToken), &auth); err != nil {
		if c.Store != nil {
			c.Store.UpdateSyncState(ProviderGMessages, acct.ID, "", "invalid paired session JSON")
		}
		return
	}
	acctCtx, cancel := context.WithCancel(parent)
	tr := c.transportFactory()(&auth)
	rt := &gmAccountRuntime{
		accountID:       acct.ID,
		tokenHash:       acct.AccessToken,
		transport:       tr,
		cancel:          cancel,
		phoneResponding: true,
		participants:    make(map[string]map[string]GMessagesParticipant),
		eventCh:         make(chan any, 256),
		doneCh:          make(chan struct{}),
	}

	c.mu.Lock()
	c.runtimes[acct.ID] = rt
	c.mu.Unlock()

	// SetEventHandler runs synchronously on libgm's reader goroutine; enqueue events without blocking.
	tr.SetEventHandler(func(evt any) {
		select {
		case rt.eventCh <- evt:
		default:
		}
	})

	go c.runRuntimeWorker(acctCtx, rt)
}

func (c *GMessagesClient) runRuntimeWorker(ctx context.Context, rt *gmAccountRuntime) {
	defer close(rt.doneCh)
	if err := rt.transport.Connect(ctx); err != nil {
		c.setRuntimeState(rt, false, rt.phoneResponding, err.Error())
		if c.Store != nil {
			c.Store.UpdateSyncState(ProviderGMessages, rt.accountID, "", err.Error())
		}
		return
	}
	c.setRuntimeState(rt, true, true, "")
	if c.Store != nil {
		c.Store.UpdateSyncState(ProviderGMessages, rt.accountID, "", "")
	}

	for {
		select {
		case <-ctx.Done():
			return
		case rawEvt := <-rt.eventCh:
			c.handleRuntimeEvent(ctx, rt, rawEvt)
		}
	}
}

func (c *GMessagesClient) setRuntimeState(rt *gmAccountRuntime, connected, phoneResp bool, lastErr string) {
	c.mu.Lock()
	rt.connected = connected
	rt.phoneResponding = phoneResp
	rt.lastError = strings.TrimSpace(lastErr)
	c.mu.Unlock()
}

func (c *GMessagesClient) handleRuntimeEvent(ctx context.Context, rt *gmAccountRuntime, rawEvt any) {
	switch evt := rawEvt.(type) {
	case *events.AuthTokenRefreshed:
		c.persistRefreshedAuth(rt)
	case *events.ClientReady:
		c.setRuntimeState(rt, true, true, "")
		for _, conv := range evt.Conversations {
			c.ingestConversation(ctx, rt, conv)
		}
	case *gmproto.Settings:
		c.ingestSettings(rt, evt)
	case *gmproto.Conversation:
		c.ingestConversation(ctx, rt, evt)
	case *libgm.WrappedMessage:
		c.ingestMessage(ctx, rt, evt)
	case *events.PhoneNotResponding:
		c.setRuntimeState(rt, rt.connected, false, "phone not responding")
	case *events.PhoneRespondingAgain:
		c.setRuntimeState(rt, rt.connected, true, "")
	case *events.ListenTemporaryError:
		msg := "listen error"
		if evt.Error != nil {
			msg = evt.Error.Error()
		}
		c.setRuntimeState(rt, rt.connected, rt.phoneResponding, msg)
	case *events.ListenRecovered:
		c.setRuntimeState(rt, true, true, "")
	case *events.ListenFatalError:
		msg := "listen fatal error"
		if evt.Error != nil {
			msg = evt.Error.Error()
		}
		c.setRuntimeState(rt, false, false, msg)
		if c.Store != nil {
			c.Store.UpdateSyncState(ProviderGMessages, rt.accountID, "", msg)
		}
	case *gmproto.RevokePairData, *events.GaiaLoggedOut:
		msg := "google messages pairing revoked on phone; re-pair in Studio"
		c.setRuntimeState(rt, false, false, msg)
		if c.Store != nil {
			c.Store.UpdateSyncState(ProviderGMessages, rt.accountID, "", msg)
		}
	}
}

func (c *GMessagesClient) persistRefreshedAuth(rt *gmAccountRuntime) {
	if c.Store == nil || rt == nil || rt.transport == nil {
		return
	}
	auth := rt.transport.AuthData()
	if auth == nil {
		return
	}
	raw, err := json.Marshal(auth)
	if err != nil {
		return
	}
	encoded := string(raw)
	existing, ok := c.Store.Get(ProviderGMessages, rt.accountID)
	if !ok {
		return
	}
	existing.AccessToken = encoded
	saved, err := c.Store.Upsert(existing)
	if err == nil {
		c.mu.Lock()
		rt.tokenHash = saved.AccessToken
		c.mu.Unlock()
	}
}

func (c *GMessagesClient) ingestSettings(rt *gmAccountRuntime, settings *gmproto.Settings) {
	if rt == nil || settings == nil {
		return
	}
	var (
		simPayload *gmproto.SIMPayload
		rcsEnabled bool
	)
	for _, card := range settings.GetSIMCards() {
		if card.GetRCSChats().GetEnabled() {
			rcsEnabled = true
		}
		if simPayload == nil && card.GetSIMData().GetSIMPayload() != nil {
			simPayload = card.GetSIMData().GetSIMPayload()
		}
	}
	c.mu.Lock()
	if simPayload != nil {
		rt.simPayload = simPayload
	}
	rt.rcsEnabled = rcsEnabled
	c.mu.Unlock()

	if c.Store != nil {
		_, _ = c.Store.Patch(ProviderGMessages, rt.accountID, AccountPatch{
			Metadata: map[string]string{
				"rcs_enabled":   strconv.FormatBool(rcsEnabled),
				"bugle_version": strings.TrimSpace(settings.GetBugleVersion()),
			},
		})
	}
}

func (c *GMessagesClient) ingestConversation(ctx context.Context, rt *gmAccountRuntime, conv *gmproto.Conversation) {
	if c.History == nil || conv == nil {
		return
	}
	chatID := strings.TrimSpace(conv.GetConversationID())
	if chatID == "" {
		return
	}
	chat := convertGMConversation(rt.accountID, conv)
	c.cacheConversationState(rt, chat, conv.GetSimCard().GetSIMData().GetSIMPayload())
	_ = c.History.UpsertChat(ctx, chat)
}

func convertGMConversation(accountID string, conv *gmproto.Conversation) GMessagesChat {
	chatID := strings.TrimSpace(conv.GetConversationID())
	parts := make([]GMessagesParticipant, 0, len(conv.GetParticipants()))
	for _, p := range conv.GetParticipants() {
		pid := strings.TrimSpace(p.GetID().GetParticipantID())
		num := cmp.Or(strings.TrimSpace(p.GetFormattedNumber()), strings.TrimSpace(p.GetID().GetNumber()))
		name := cmp.Or(strings.TrimSpace(p.GetFullName()), strings.TrimSpace(p.GetFirstName()), num, pid)
		parts = append(parts, GMessagesParticipant{
			ID:     pid,
			Name:   name,
			Number: num,
			IsMe:   p.GetIsMe(),
		})
	}
	displayName := strings.TrimSpace(conv.GetName())
	if displayName == "" {
		for _, p := range parts {
			if !p.IsMe && p.Name != "" {
				displayName = p.Name
				break
			}
		}
	}
	displayName = cmp.Or(displayName, chatID)
	lastTS := ""
	if tsMicro := conv.GetLastMessageTimestamp(); tsMicro > 0 {
		lastTS = time.UnixMicro(tsMicro).UTC().Format(time.RFC3339)
	}
	return GMessagesChat{
		Account:           accountID,
		ChatID:            chatID,
		DisplayName:       displayName,
		IsGroup:           conv.GetIsGroupChat(),
		ConvType:          strings.ToLower(conv.GetType().String()),
		DefaultOutgoingID: strings.TrimSpace(conv.GetDefaultOutgoingID()),
		LastMessageAt:     lastTS,
		LastMessageText:   truncatePreview(strings.TrimSpace(conv.GetLatestMessage().GetDisplayContent()), 160),
		Participants:      parts,
	}
}

func (c *GMessagesClient) cacheConversationState(rt *gmAccountRuntime, chat GMessagesChat, sim *gmproto.SIMPayload) {
	if rt == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if rt.defaultOutgoingID == "" && chat.DefaultOutgoingID != "" {
		rt.defaultOutgoingID = chat.DefaultOutgoingID
	}
	if rt.simPayload == nil && sim != nil {
		rt.simPayload = sim
	}
	if len(chat.Participants) > 0 {
		byID := make(map[string]GMessagesParticipant, len(chat.Participants))
		for _, p := range chat.Participants {
			if p.ID != "" {
				byID[p.ID] = p
			}
		}
		rt.participants[chat.ChatID] = byID
	}
}

func (c *GMessagesClient) ingestMessage(ctx context.Context, rt *gmAccountRuntime, wrapped *libgm.WrappedMessage) {
	if c.History == nil || wrapped == nil || wrapped.Message == nil {
		return
	}
	msg := wrapped.Message
	chatID := strings.TrimSpace(msg.GetConversationID())
	msgID := strings.TrimSpace(msg.GetMessageID())
	if chatID == "" || msgID == "" {
		return
	}

	tsMs := msg.GetTimestamp() / 1000
	if tsMs <= 0 {
		tsMs = c.nowFn().UTC().UnixMilli()
	}
	tsStr := time.UnixMilli(tsMs).UTC().Format(time.RFC3339)
	status := msg.GetMessageStatus().GetStatus()
	deleted := isGMDeletedStatus(status)
	isFromMe := isGMOutgoing(rt, chatID, msg, status)
	senderID, senderName := resolveGMSender(rt, chatID, msg, isFromMe)

	chatName := ""
	isGroup := false
	if existingChat, ok, _ := c.History.GetChat(ctx, rt.accountID, chatID); ok {
		chatName = existingChat.DisplayName
		isGroup = existingChat.IsGroup
	}
	if chatName == "" && !isGroup {
		chatName = cmp.Or(senderName, senderID, chatID)
	}

	text := extractGMMessageText(msg)
	reactions := extractGMReactions(msg)
	msgType := gmMessageTypeLabel(msg.GetType())

	_ = c.History.UpsertMessage(ctx, GMessagesMessage{
		Account:     rt.accountID,
		ChatID:      chatID,
		ChatName:    chatName,
		MessageID:   msgID,
		SenderID:    senderID,
		SenderName:  senderName,
		IsFromMe:    isFromMe,
		IsGroup:     isGroup,
		MsgType:     msgType,
		TimestampMs: tsMs,
		Timestamp:   tsStr,
		Text:        text,
		Reactions:   reactions,
		Deleted:     deleted,
	})

	if wrapped.IsOld || !isGMEventWorthyStatus(status) {
		return
	}
	c.emitMessageEvent(ctx, rt.accountID, chatID, chatName, msgID, senderName, senderID, text, msgType, tsStr, tsMs, isFromMe, isGroup, deleted, reactions)
}

func (c *GMessagesClient) emitMessageEvent(
	ctx context.Context,
	acctID, chatID, chatName, msgID, senderName, senderID, text, msgType, tsStr string,
	tsMs int64,
	isFromMe, isGroup, deleted bool,
	reactions []GMessagesReaction,
) {
	if c.History == nil {
		return
	}
	actor := cmp.Or(senderName, senderID, "someone")
	if isFromMe {
		actor = "me"
	}
	displayChat := cmp.Or(chatName, chatID)
	convPayload := map[string]any{
		"provider":     ProviderGMessages,
		"account":      acctID,
		"channel_id":   chatID,
		"channel_name": displayChat,
		"channel_type": boolChannelType(isGroup),
		"root_id":      msgID,
		"message_id":   msgID,
		"is_self":      isFromMe,
		"is_dm":        !isGroup,
		"mute_scope":   fmt.Sprintf("gmessages:%s:%s:*", acctID, chatID),
		"read_tool":    gmessagesReadToolName,
		"send_tool":    gmessagesSendToolName,
	}

	var ev FleetBusEvent
	switch {
	case deleted:
		convPayload["signal"] = "message_deleted"
		ev = FleetBusEvent{
			Type:      "bigboi.gmessages.deleted",
			Severity:  "info",
			Source:    "gmessages:" + acctID,
			Actor:     actor,
			Subject:   fmt.Sprintf("gmessages:%s:%s:%s", acctID, chatID, msgID),
			DedupeKey: fmt.Sprintf("gmessages:%s:del:%s:%s", acctID, chatID, msgID),
			Title:     fmt.Sprintf("Google Messages deleted in %s", displayChat),
			CreatedAt: tsStr,
			Payload: map[string]any{
				"visibility":   "private",
				"account":      acctID,
				"msg_type":     msgType,
				"conversation": convPayload,
			},
		}
	default:
		cleanText := strings.TrimSpace(text)
		if cleanText == "" {
			if len(reactions) > 0 {
				emoji := reactions[0].Emoji
				convPayload["signal"] = "reaction"
				convPayload["reaction"] = emoji
				convPayload["is_resolution"] = isFromMe && isSignalResolutionEmoji(emoji)
				ev = FleetBusEvent{
					Type:      "bigboi.gmessages.reaction",
					Severity:  "info",
					Source:    "gmessages:" + acctID,
					Actor:     actor,
					Subject:   fmt.Sprintf("gmessages:%s:%s:%s", acctID, chatID, msgID),
					DedupeKey: fmt.Sprintf("gmessages:%s:react:%s:%s:%s", acctID, chatID, msgID, emoji),
					Title:     fmt.Sprintf("Google Messages reaction %s in %s", emoji, displayChat),
					Summary:   fmt.Sprintf("%s reacted %s", actor, emoji),
					CreatedAt: tsStr,
					Payload: map[string]any{
						"visibility":   "private",
						"account":      acctID,
						"emoji":        emoji,
						"conversation": convPayload,
					},
				}
				break
			}
			return
		}
		evType := "bigboi.gmessages.message"
		sigName := "incoming_message"
		title := fmt.Sprintf("Google Messages from %s", actor)
		if isGroup {
			title = fmt.Sprintf("Google Messages in %s from %s", displayChat, actor)
		}
		if isFromMe {
			evType = "bigboi.gmessages.self_message"
			sigName = "self_reply"
			title = fmt.Sprintf("Google Messages sent to %s", displayChat)
		}
		convPayload["signal"] = sigName
		ev = FleetBusEvent{
			Type:      evType,
			Severity:  "info",
			Source:    "gmessages:" + acctID,
			Actor:     actor,
			Subject:   fmt.Sprintf("gmessages:%s:%s:%s", acctID, chatID, msgID),
			DedupeKey: fmt.Sprintf("gmessages:%s:msg:%s:%s:%d", acctID, chatID, msgID, tsMs),
			Title:     title,
			Summary:   truncatePreview(cleanText, 240),
			CreatedAt: tsStr,
			Payload: map[string]any{
				"visibility":   "private",
				"account":      acctID,
				"msg_type":     msgType,
				"conversation": convPayload,
			},
		}
	}
	_, _, _ = c.History.AppendEvent(ctx, ev)
}

func isGMDeletedStatus(st gmproto.MessageStatusType) bool {
	return st == gmproto.MessageStatusType_MESSAGE_DELETED || st == gmproto.MessageStatusType_OUTGOING_DELETED
}

func isGMEventWorthyStatus(st gmproto.MessageStatusType) bool {
	switch st {
	case gmproto.MessageStatusType_INCOMING_COMPLETE,
		gmproto.MessageStatusType_INCOMING_DELIVERED,
		gmproto.MessageStatusType_INCOMING_DISPLAYED,
		gmproto.MessageStatusType_OUTGOING_COMPLETE,
		gmproto.MessageStatusType_OUTGOING_DELIVERED,
		gmproto.MessageStatusType_OUTGOING_DISPLAYED,
		gmproto.MessageStatusType_MESSAGE_DELETED,
		gmproto.MessageStatusType_OUTGOING_DELETED:
		return true
	default:
		return false
	}
}

func isGMOutgoing(rt *gmAccountRuntime, chatID string, msg *gmproto.Message, st gmproto.MessageStatusType) bool {
	if msg.GetSenderParticipant().GetIsMe() {
		return true
	}
	if st >= 1 && st < 100 {
		return true
	}
	if rt != nil && msg.GetParticipantID() != "" {
		if rt.defaultOutgoingID != "" && msg.GetParticipantID() == rt.defaultOutgoingID {
			return true
		}
		if p, ok := rt.participants[chatID][msg.GetParticipantID()]; ok && p.IsMe {
			return true
		}
	}
	return false
}

func resolveGMSender(rt *gmAccountRuntime, chatID string, msg *gmproto.Message, isFromMe bool) (string, string) {
	if isFromMe {
		return cmp.Or(msg.GetParticipantID(), "me"), "me"
	}
	sp := msg.GetSenderParticipant()
	sid := cmp.Or(strings.TrimSpace(sp.GetID().GetParticipantID()), strings.TrimSpace(msg.GetParticipantID()))
	snum := cmp.Or(strings.TrimSpace(sp.GetFormattedNumber()), strings.TrimSpace(sp.GetID().GetNumber()))
	sname := cmp.Or(strings.TrimSpace(sp.GetFullName()), strings.TrimSpace(sp.GetFirstName()), snum)
	if sname == "" && rt != nil && sid != "" {
		if p, ok := rt.participants[chatID][sid]; ok {
			sname = cmp.Or(p.Name, p.Number)
			sid = cmp.Or(p.Number, sid)
		}
	}
	return cmp.Or(snum, sid), cmp.Or(sname, snum, sid)
}

func extractGMMessageText(msg *gmproto.Message) string {
	var parts []string
	if subj := strings.TrimSpace(msg.GetSubject()); subj != "" {
		parts = append(parts, fmt.Sprintf("[Subject: %s]", subj))
	}
	for _, info := range msg.GetMessageInfo() {
		switch data := info.GetData().(type) {
		case *gmproto.MessageInfo_MessageContent:
			if txt := strings.TrimSpace(data.MessageContent.GetContent()); txt != "" {
				parts = append(parts, txt)
			}
		case *gmproto.MessageInfo_MediaContent:
			mc := data.MediaContent
			name := cmp.Or(strings.TrimSpace(mc.GetMediaName()), strings.TrimSpace(mc.GetMimeType()), "attachment")
			parts = append(parts, fmt.Sprintf("[media: %s]", name))
		case *gmproto.MessageInfo_LocationContent:
			lc := data.LocationContent
			locText := strings.TrimSpace(lc.GetMessageContent().GetContent())
			if locText != "" {
				parts = append(parts, locText)
			} else {
				parts = append(parts, "[location]")
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func extractGMReactions(msg *gmproto.Message) []GMessagesReaction {
	var out []GMessagesReaction
	for _, entry := range msg.GetReactions() {
		emoji := strings.TrimSpace(entry.GetData().GetUnicode())
		if emoji == "" {
			continue
		}
		pids := append([]string(nil), entry.GetParticipantIDs()...)
		out = append(out, GMessagesReaction{
			Emoji:        emoji,
			Participants: pids,
			Count:        max(len(pids), 1),
		})
	}
	return out
}

func gmMessageTypeLabel(code int64) string {
	switch code {
	case 1:
		return "sms"
	case 2, 3:
		return "mms"
	case 4:
		return "rcs"
	default:
		return "message"
	}
}

// HostStatus reports cross-platform support and current Google Messages pairing/connection status.
func (c *GMessagesClient) HostStatus() GMessagesHostStatus {
	st := GMessagesHostStatus{
		Supported:       true,
		OS:              c.effectiveOS(),
		PhoneResponding: true,
	}
	if c == nil {
		return st
	}
	pairedSet := make(map[string]bool)
	if c.Store != nil {
		for _, a := range c.Store.List(ProviderGMessages) {
			if a.AccessToken != "" {
				st.PairedAccounts = append(st.PairedAccounts, a.ID)
				pairedSet[a.ID] = true
			}
		}
	}
	c.mu.Lock()
	for id, rt := range c.runtimes {
		if rt.connected {
			st.ConnectedAccounts = append(st.ConnectedAccounts, id)
		}
		if !rt.phoneResponding {
			st.PhoneResponding = false
		}
		if rt.lastError != "" && st.LastError == "" {
			st.LastError = rt.lastError
		}
		if !pairedSet[id] {
			st.PairedAccounts = append(st.PairedAccounts, id)
			pairedSet[id] = true
		}
	}
	c.mu.Unlock()
	slices.Sort(st.PairedAccounts)
	slices.Sort(st.ConnectedAccounts)
	return st
}

// StartQRPair begins a Google Messages QR device-pairing flow and returns the initial pending session.
func (c *GMessagesClient) StartQRPair(ctx context.Context, accountID, label string) (GMessagesPairSession, error) {
	if c == nil || c.Store == nil {
		return GMessagesPairSession{}, errors.New("gmessages store is not initialized")
	}
	cleanID := cmp.Or(strings.TrimSpace(accountID), "personal")
	if !IsValidAccountID(cleanID) {
		return GMessagesPairSession{}, errors.New("invalid account id")
	}
	cleanLabel := cmp.Or(strings.TrimSpace(label), "Google Messages ("+cleanID+")")

	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	sessID := hex.EncodeToString(rnd[:])

	authData := libgm.NewAuthData()
	tr := c.transportFactory()(authData)
	pairedCh := make(chan *gmproto.PairedData, 1)
	tr.SetEventHandler(func(any) {})
	tr.SetPairCallback(func(data *gmproto.PairedData) {
		select {
		case pairedCh <- data:
		default:
		}
	})

	cfgCtx, cfgCancel := context.WithTimeout(ctx, 20*time.Second)
	err := tr.FetchConfig(cfgCtx)
	cfgCancel()
	if err != nil {
		return GMessagesPairSession{}, fmt.Errorf("fetch google messages config: %w", err)
	}

	parent := c.rootCtx
	if parent == nil {
		parent = context.Background()
	}
	pairCtx, pairCancel := context.WithTimeout(parent, 3*time.Minute)
	qrURL, err := tr.StartLogin(pairCtx)
	if err != nil {
		pairCancel()
		tr.Disconnect()
		return GMessagesPairSession{}, fmt.Errorf("start google messages qr login: %w", err)
	}
	qrDataURL, err := encodeQRDataURL(qrURL)
	if err != nil {
		pairCancel()
		tr.Disconnect()
		return GMessagesPairSession{}, err
	}

	sess := &GMessagesPairSession{
		ID:        sessID,
		Status:    "pending",
		AccountID: cleanID,
		Label:     cleanLabel,
		QRUrl:     qrURL,
		QRDataURL: qrDataURL,
		UpdatedAt: c.nowFn().UTC().Format(time.RFC3339),
	}

	c.pairMu.Lock()
	c.pairSession[sessID] = clonePairSession(sess)
	c.pairCancel[sessID] = func() {
		pairCancel()
		tr.Disconnect()
	}
	c.pairMu.Unlock()

	go c.awaitPairCompletion(pairCtx, sessID, cleanID, cleanLabel, tr, pairedCh)
	return *clonePairSession(sess), nil
}

func (c *GMessagesClient) awaitPairCompletion(
	ctx context.Context,
	sessID, accountID, label string,
	tr GMessagesTransport,
	pairedCh <-chan *gmproto.PairedData,
) {
	refreshEvery := c.QRRefreshInterval
	if refreshEvery <= 0 {
		refreshEvery = gmessagesQRRefreshInterval
	}
	maxRefreshes := c.MaxQRRefreshRounds
	if maxRefreshes <= 0 {
		maxRefreshes = gmessagesMaxQRRefreshes
	}

	ticker := time.NewTicker(refreshEvery)
	defer ticker.Stop()

	refreshes := 0
	for {
		select {
		case data := <-pairedCh:
			c.finishPairSession(sessID, accountID, label, tr, data)
			return
		case <-ticker.C:
			refreshes++
			if refreshes > maxRefreshes {
				tr.Disconnect()
				c.failPairSession(sessID, "qr pairing timed out waiting for phone scan")
				return
			}
			nextQR, err := tr.RefreshPhoneRelay()
			if err != nil {
				continue
			}
			if dataURL, qErr := encodeQRDataURL(nextQR); qErr == nil {
				c.pairMu.Lock()
				if cur, ok := c.pairSession[sessID]; ok && cur.Status == "pending" {
					cur.QRUrl = nextQR
					cur.QRDataURL = dataURL
					cur.UpdatedAt = c.nowFn().UTC().Format(time.RFC3339)
				}
				c.pairMu.Unlock()
			}
		case <-ctx.Done():
			tr.Disconnect()
			c.pairMu.Lock()
			if cur, ok := c.pairSession[sessID]; ok && cur.Status == "pending" {
				cur.Status = "error"
				cur.Error = ctx.Err().Error()
				cur.UpdatedAt = c.nowFn().UTC().Format(time.RFC3339)
			}
			delete(c.pairCancel, sessID)
			c.pairMu.Unlock()
			return
		}
	}
}

func (c *GMessagesClient) finishPairSession(
	sessID, accountID, label string,
	tr GMessagesTransport,
	data *gmproto.PairedData,
) {
	defer tr.Disconnect()
	phoneID := strings.TrimSpace(data.GetMobile().GetSourceID())
	auth := tr.AuthData()
	rawAuth, err := json.Marshal(auth)
	if err != nil {
		c.failPairSession(sessID, fmt.Sprintf("marshal paired auth data: %v", err))
		return
	}

	_, err = c.Store.Upsert(Account{
		ID:          accountID,
		Provider:    ProviderGMessages,
		Label:       label,
		Username:    phoneID,
		Enabled:     true,
		Default:     len(c.Store.List(ProviderGMessages)) == 0,
		AccessToken: string(rawAuth),
		Metadata: map[string]string{
			"phone_id":  phoneID,
			"pair_mode": "qr",
		},
	})
	if err != nil {
		c.failPairSession(sessID, err.Error())
		return
	}

	c.pairMu.Lock()
	if cur, ok := c.pairSession[sessID]; ok {
		cur.Status = "linked"
		cur.PhoneID = phoneID
		cur.QRUrl = ""
		cur.QRDataURL = ""
		cur.Error = ""
		cur.UpdatedAt = c.nowFn().UTC().Format(time.RFC3339)
	}
	delete(c.pairCancel, sessID)
	c.pairMu.Unlock()

	if c.PostPairDelay > 0 {
		time.Sleep(c.PostPairDelay)
	}
	c.Reload()
}

func (c *GMessagesClient) failPairSession(sessID, msg string) {
	c.pairMu.Lock()
	if cur, ok := c.pairSession[sessID]; ok && cur.Status == "pending" {
		cur.Status = "error"
		cur.Error = msg
		cur.UpdatedAt = c.nowFn().UTC().Format(time.RFC3339)
	}
	delete(c.pairCancel, sessID)
	c.pairMu.Unlock()
}

// GetPairStatus returns the current snapshot of a QR pairing session.
func (c *GMessagesClient) GetPairStatus(id string) (GMessagesPairSession, bool) {
	c.pairMu.Lock()
	defer c.pairMu.Unlock()
	sess, ok := c.pairSession[strings.TrimSpace(id)]
	if !ok {
		return GMessagesPairSession{}, false
	}
	return *clonePairSession(sess), true
}

// CancelPair aborts an active QR pairing session.
func (c *GMessagesClient) CancelPair(id string) (GMessagesPairSession, bool) {
	clean := strings.TrimSpace(id)
	c.pairMu.Lock()
	sess, ok := c.pairSession[clean]
	if !ok {
		c.pairMu.Unlock()
		return GMessagesPairSession{}, false
	}
	cancel := c.pairCancel[clean]
	delete(c.pairCancel, clean)
	if sess.Status == "pending" {
		sess.Status = "cancelled"
		sess.UpdatedAt = c.nowFn().UTC().Format(time.RFC3339)
	}
	snap := *clonePairSession(sess)
	c.pairMu.Unlock()

	if cancel != nil {
		cancel()
	}
	return snap, true
}

func clonePairSession(s *GMessagesPairSession) *GMessagesPairSession {
	cp := *s
	return &cp
}

func encodeQRDataURL(content string) (string, error) {
	pngBytes, err := qrcode.Encode(content, qrcode.Medium, 256)
	if err != nil {
		return "", fmt.Errorf("encode qr code: %w", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes), nil
}

func (c *GMessagesClient) resolveAccount(accountID string) (Account, error) {
	if c == nil || c.Store == nil {
		return Account{}, errors.New("gmessages store is not initialized")
	}
	if clean := strings.TrimSpace(accountID); clean != "" {
		acct, ok := c.Store.Get(ProviderGMessages, clean)
		if !ok {
			return Account{}, fmt.Errorf("gmessages account %q not found", clean)
		}
		if !acct.Enabled {
			return Account{}, fmt.Errorf("gmessages account %q is disabled", clean)
		}
		return acct, nil
	}
	for _, a := range c.Store.List(ProviderGMessages) {
		if a.Enabled && a.Default {
			return a, nil
		}
	}
	for _, a := range c.Store.List(ProviderGMessages) {
		if a.Enabled {
			return a, nil
		}
	}
	return Account{}, errors.New("no enabled gmessages account configured")
}

func (c *GMessagesClient) runtimeForAccount(accountID string) (*gmAccountRuntime, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rt, ok := c.runtimes[accountID]
	return rt, ok
}

// TestAccount verifies a paired Google Messages session, runtime connectivity, and SQLite stats.
func (c *GMessagesClient) TestAccount(ctx context.Context, accountID string) (map[string]any, error) {
	acct, err := c.resolveAccount(accountID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(acct.AccessToken) == "" {
		return nil, errors.New("gmessages account is not paired; use Pair Google Messages (QR) in Studio")
	}
	var auth libgm.AuthData
	if uErr := json.Unmarshal([]byte(acct.AccessToken), &auth); uErr != nil {
		return nil, fmt.Errorf("invalid gmessages session: %w", uErr)
	}
	if auth.TachyonAuthToken == nil || auth.Browser == nil {
		return nil, errors.New("gmessages paired credentials incomplete; please re-pair")
	}

	rt, hasRT := c.runtimeForAccount(acct.ID)
	connected := false
	phoneResp := false
	chatCount := 0
	if hasRT && rt.transport != nil {
		connected = rt.connected || rt.transport.IsConnected()
		phoneResp = rt.phoneResponding
		if connected {
			resp, lErr := rt.transport.ListConversations(ctx, &gmproto.ListConversationsRequest{
				Count:  25,
				Folder: gmproto.ListConversationsRequest_INBOX,
			})
			if lErr == nil && resp != nil {
				chatCount = len(resp.GetConversations())
			}
		}
	}
	var msgCount int64
	if c.History != nil {
		if st, sErr := c.History.Stats(ctx, acct.ID); sErr == nil {
			if chatCount == 0 {
				chatCount = int(st.ChatCount)
			}
			msgCount = st.MessageCount
		}
	}
	c.Store.UpdateSyncState(ProviderGMessages, acct.ID, "", "")
	return map[string]any{
		"ok":              true,
		"account":         acct.ID,
		"phoneId":         cmp.Or(acct.Metadata["phone_id"], acct.Username),
		"connected":       connected,
		"phoneResponding": phoneResp,
		"chatCount":       chatCount,
		"messageCount":    msgCount,
	}, nil
}

// ListChats returns Google Messages chats, refreshing from live libgm when connected.
func (c *GMessagesClient) ListChats(ctx context.Context, accountID string, limit int) ([]GMessagesChat, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	cleanAcct := strings.TrimSpace(accountID)
	if acct, err := c.resolveAccount(cleanAcct); err == nil {
		cleanAcct = acct.ID
		if rt, ok := c.runtimeForAccount(acct.ID); ok && rt.connected && rt.transport != nil {
			if resp, lErr := rt.transport.ListConversations(ctx, &gmproto.ListConversationsRequest{
				Count:  int64(limit),
				Folder: gmproto.ListConversationsRequest_INBOX,
			}); lErr == nil && resp != nil {
				for _, conv := range resp.GetConversations() {
					c.ingestConversation(ctx, rt, conv)
				}
			}
		}
	}
	if c.History == nil {
		return nil, errors.New("gmessages history store is not initialized")
	}
	return c.History.ListChats(ctx, cleanAcct, limit)
}

// ReadMessages reads recent messages for chatID as ConversationReadSnapshot, backfilling from phone when needed.
func (c *GMessagesClient) ReadMessages(ctx context.Context, accountID, chatID string, limit int, refresh bool) (ConversationReadSnapshot, error) {
	if c.History == nil {
		return ConversationReadSnapshot{}, errors.New("gmessages history store is not initialized")
	}
	cleanChat := strings.TrimSpace(chatID)
	if cleanChat == "" {
		return ConversationReadSnapshot{}, errors.New("chat_id (or channel) is required")
	}
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	resolvedAcct := strings.TrimSpace(accountID)
	if acct, err := c.resolveAccount(resolvedAcct); err == nil {
		resolvedAcct = acct.ID
	}

	snap, err := c.History.ReadMessages(ctx, resolvedAcct, cleanChat, limit)
	if err != nil {
		return ConversationReadSnapshot{}, err
	}
	if (refresh || len(snap.Messages) == 0) && resolvedAcct != "" {
		if rt, ok := c.runtimeForAccount(resolvedAcct); ok && rt.connected && rt.transport != nil {
			if resp, fErr := rt.transport.FetchMessages(ctx, cleanChat, int64(limit), nil); fErr == nil && resp != nil {
				for _, m := range resp.GetMessages() {
					c.ingestMessage(ctx, rt, &libgm.WrappedMessage{Message: m, IsOld: true})
				}
				return c.History.ReadMessages(ctx, resolvedAcct, cleanChat, limit)
			}
		}
	}
	return snap, nil
}

// SendMessage sends an RCS/SMS/MMS text message to a conversation ID or phone number.
func (c *GMessagesClient) SendMessage(ctx context.Context, accountID, target, text, replyToMessageID string) (map[string]any, error) {
	cleanTarget := strings.TrimSpace(target)
	if cleanTarget == "" {
		return nil, errors.New("recipient or chat_id is required")
	}
	cleanText := strings.TrimSpace(text)
	if cleanText == "" {
		return nil, errors.New("text is required")
	}
	acct, err := c.resolveAccount(accountID)
	if err != nil {
		return nil, err
	}
	rt, ok := c.runtimeForAccount(acct.ID)
	if !ok || !rt.connected || rt.transport == nil {
		return nil, fmt.Errorf("gmessages account %q is not connected", acct.ID)
	}

	chatID, outgoingID, simPayload, err := c.resolveTargetConversation(ctx, rt, cleanTarget)
	if err != nil {
		return nil, err
	}
	tmpID := "bb-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	req := &gmproto.SendMessageRequest{
		ConversationID: chatID,
		MessagePayload: &gmproto.MessagePayload{
			TmpID:          tmpID,
			ConversationID: chatID,
			ParticipantID:  outgoingID,
			TmpID2:         tmpID,
			MessageInfo: []*gmproto.MessageInfo{{
				Data: &gmproto.MessageInfo_MessageContent{
					MessageContent: &gmproto.MessageContent{Content: cleanText},
				},
			}},
		},
		SIMPayload: simPayload,
		TmpID:      tmpID,
	}
	if cleanReply := strings.TrimSpace(replyToMessageID); cleanReply != "" {
		req.Reply = &gmproto.ReplyPayload{MessageID: cleanReply}
	}

	resp, err := rt.transport.SendMessage(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp.GetStatus() != gmproto.SendMessageResponse_SUCCESS {
		return nil, fmt.Errorf("gmessages send rejected with status %s", resp.GetStatus().String())
	}

	nowMs := c.nowFn().UTC().UnixMilli()
	if c.History != nil {
		_ = c.History.UpsertMessage(ctx, GMessagesMessage{
			Account:     acct.ID,
			ChatID:      chatID,
			MessageID:   tmpID,
			SenderID:    cmp.Or(outgoingID, "me"),
			SenderName:  "me",
			IsFromMe:    true,
			TimestampMs: nowMs,
			Timestamp:   time.UnixMilli(nowMs).UTC().Format(time.RFC3339),
			Text:        cleanText,
		})
	}
	return map[string]any{
		"ok":        true,
		"account":   acct.ID,
		"chatId":    chatID,
		"tmpId":     tmpID,
		"status":    resp.GetStatus().String(),
		"timestamp": nowMs,
	}, nil
}

func (c *GMessagesClient) resolveTargetConversation(ctx context.Context, rt *gmAccountRuntime, target string) (chatID, outgoingID string, sim *gmproto.SIMPayload, err error) {
	if c.History != nil {
		if ch, ok, _ := c.History.GetChat(ctx, rt.accountID, target); ok {
			chatID = ch.ChatID
			outgoingID = ch.DefaultOutgoingID
		}
	}
	c.mu.Lock()
	sim = rt.simPayload
	rtDefaultOut := rt.defaultOutgoingID
	c.mu.Unlock()

	if chatID == "" && !looksLikePhoneNumber(target) {
		if conv, gErr := rt.transport.GetConversation(ctx, target); gErr == nil && conv != nil && conv.GetConversationID() != "" {
			c.ingestConversation(ctx, rt, conv)
			chatID = conv.GetConversationID()
			outgoingID = cmp.Or(outgoingID, conv.GetDefaultOutgoingID())
			if conv.GetSimCard().GetSIMData().GetSIMPayload() != nil {
				sim = conv.GetSimCard().GetSIMData().GetSIMPayload()
			}
		}
	}
	if chatID == "" {
		resp, cErr := rt.transport.GetOrCreateConversation(ctx, &gmproto.GetOrCreateConversationRequest{
			Numbers: []*gmproto.ContactNumber{{
				MysteriousInt: 2,
				Number:        target,
				Number2:       target,
			}},
		})
		if cErr != nil {
			return "", "", nil, fmt.Errorf("resolve google messages recipient %q: %w", target, cErr)
		}
		conv := resp.GetConversation()
		if conv == nil || strings.TrimSpace(conv.GetConversationID()) == "" {
			return "", "", nil, fmt.Errorf("no conversation returned for %q (status: %s)", target, resp.GetStatus().String())
		}
		c.ingestConversation(ctx, rt, conv)
		chatID = conv.GetConversationID()
		outgoingID = cmp.Or(conv.GetDefaultOutgoingID(), outgoingID)
		if conv.GetSimCard().GetSIMData().GetSIMPayload() != nil {
			sim = conv.GetSimCard().GetSIMData().GetSIMPayload()
		}
	}
	if outgoingID == "" {
		if conv, gErr := rt.transport.GetConversation(ctx, chatID); gErr == nil && conv != nil {
			outgoingID = conv.GetDefaultOutgoingID()
			if sim == nil {
				sim = conv.GetSimCard().GetSIMData().GetSIMPayload()
			}
		}
	}
	outgoingID = cmp.Or(outgoingID, rtDefaultOut)
	return chatID, outgoingID, sim, nil
}

func looksLikePhoneNumber(target string) bool {
	clean := strings.TrimSpace(target)
	if strings.HasPrefix(clean, "+") {
		return true
	}
	digits := 0
	for _, r := range clean {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	return digits >= 7 && digits <= 15 && !strings.ContainsAny(clean, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
}

// SendReaction adds or removes an emoji reaction on a Google Messages message.
func (c *GMessagesClient) SendReaction(ctx context.Context, accountID, messageID, emoji string, remove bool) (map[string]any, error) {
	cleanMsgID := strings.TrimSpace(messageID)
	if cleanMsgID == "" {
		return nil, errors.New("message_id is required")
	}
	cleanEmoji := strings.TrimSpace(emoji)
	if cleanEmoji == "" {
		return nil, errors.New("emoji is required")
	}
	acct, err := c.resolveAccount(accountID)
	if err != nil {
		return nil, err
	}
	rt, ok := c.runtimeForAccount(acct.ID)
	if !ok || !rt.connected || rt.transport == nil {
		return nil, fmt.Errorf("gmessages account %q is not connected", acct.ID)
	}

	action := gmproto.SendReactionRequest_ADD
	if remove {
		action = gmproto.SendReactionRequest_REMOVE
	}
	c.mu.Lock()
	sim := rt.simPayload
	c.mu.Unlock()

	resp, err := rt.transport.SendReaction(ctx, &gmproto.SendReactionRequest{
		MessageID:    cleanMsgID,
		ReactionData: gmproto.MakeReactionData(cleanEmoji),
		Action:       action,
		SIMPayload:   sim,
	})
	if err != nil {
		return nil, err
	}
	if resp == nil || !resp.GetSuccess() {
		return nil, errors.New("gmessages reaction was rejected by phone")
	}
	return map[string]any{
		"ok":        true,
		"account":   acct.ID,
		"messageId": cleanMsgID,
		"emoji":     cleanEmoji,
		"remove":    remove,
	}, nil
}

// StreamHandler serves /internal/stream/gmessages as a Fleet-compatible SSE stream.
func (c *GMessagesClient) StreamHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		initialCursor := cmp.Or(strings.TrimSpace(r.URL.Query().Get("cursor")), strings.TrimSpace(r.Header.Get("Last-Event-ID")))
		serveMessagingSSE(
			w,
			r,
			initialCursor,
			func(ctx context.Context, cursor string) ([]StreamEventRecord, string, error) {
				if c.History == nil {
					return nil, "", nil
				}
				afterSeq := int64(0)
				if cursor != "" {
					if parsed, err := strconv.ParseInt(cursor, 10, 64); err == nil && parsed >= 0 {
						afterSeq = parsed
					}
				}
				recs, err := c.History.EventsAfter(ctx, afterSeq, 200)
				if err != nil {
					return nil, "", err
				}
				next := ""
				if len(recs) > 0 {
					next = strconv.FormatInt(recs[len(recs)-1].Seq, 10)
				}
				return recs, next, nil
			},
			func() (<-chan struct{}, func()) {
				if c.History == nil {
					ch := make(chan struct{})
					return ch, func() { close(ch) }
				}
				return c.History.Subscribe()
			},
		)
	})
}

// MCPHandler serves the Streamable HTTP MCP endpoint for big-boi-gmessages (/mcp/gmessages).
func (c *GMessagesClient) MCPHandler() http.Handler {
	tools := gmessagesMCPTools()
	return newMCPHTTPHandler(gmessagesServerName, tools, func(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
		switch name {
		case "gmessages_health":
			return marshalMCPText(c.HostStatus())
		case "gmessages_list_accounts":
			var accts []PublicAccount
			if c.Store != nil {
				accts = c.Store.ListPublic(ProviderGMessages)
			}
			return marshalMCPText(map[string]any{
				"hostStatus": c.HostStatus(),
				"accounts":   accts,
			})
		case "gmessages_list_chats":
			var args struct {
				Account string `json:"account"`
				Limit   int    `json:"limit"`
			}
			_ = json.Unmarshal(rawArgs, &args)
			chats, err := c.ListChats(ctx, args.Account, args.Limit)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(map[string]any{"chats": chats})
		case "gmessages_read_messages":
			var args struct {
				Account string `json:"account"`
				Channel string `json:"channel"`
				ChatID  string `json:"chat_id"`
				Limit   int    `json:"limit"`
				Refresh bool   `json:"refresh"`
			}
			_ = json.Unmarshal(rawArgs, &args)
			snap, err := c.ReadMessages(ctx, args.Account, cmp.Or(args.ChatID, args.Channel), args.Limit, args.Refresh)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(snap)
		case "gmessages_search_messages":
			var args struct {
				Account string `json:"account"`
				Query   string `json:"query"`
				ChatID  string `json:"chat_id"`
				Limit   int    `json:"limit"`
			}
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
			if c.History == nil {
				return "gmessages history store is not initialized", true
			}
			msgs, err := c.History.SearchMessages(ctx, args.Account, args.Query, args.ChatID, args.Limit)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(map[string]any{"messages": msgs})
		case "gmessages_send_message":
			var args struct {
				Account          string `json:"account"`
				Recipient        string `json:"recipient"`
				PhoneNumber      string `json:"phone_number"`
				ChatID           string `json:"chat_id"`
				ConversationID   string `json:"conversation_id"`
				Text             string `json:"text"`
				ReplyToMessageID string `json:"reply_to_message_id"`
			}
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
			target := cmp.Or(args.ConversationID, args.ChatID, args.Recipient, args.PhoneNumber)
			res, err := c.SendMessage(ctx, args.Account, target, args.Text, args.ReplyToMessageID)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(res)
		case "gmessages_send_reaction":
			var args struct {
				Account   string `json:"account"`
				MessageID string `json:"message_id"`
				Emoji     string `json:"emoji"`
				Remove    bool   `json:"remove"`
			}
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
			res, err := c.SendReaction(ctx, args.Account, args.MessageID, args.Emoji, args.Remove)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(res)
		default:
			return "unknown tool: " + name, true
		}
	})
}

func gmessagesMCPTools() []mcpToolDefinition {
	return []mcpToolDefinition{
		{
			Name:        "gmessages_health",
			Description: "Check Google Messages (libgm) pairing status, connected sessions, and phone responsiveness.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "gmessages_list_accounts",
			Description: "List configured Google Messages accounts and runtime connection status.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "gmessages_list_chats",
			Description: "List recent Google Messages (RCS/SMS/MMS) DM and group conversations.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account": map[string]any{"type": "string"},
					"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
		},
		{
			Name:        "gmessages_read_messages",
			Description: "Read recent Google Messages messages for a chat (supports Fleet conversation reconciliation).",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account": map[string]any{"type": "string"},
					"channel": map[string]any{"type": "string", "description": "Conversation ID (alias for chat_id)."},
					"chat_id": map[string]any{"type": "string", "description": "Google Messages conversation ID."},
					"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
					"refresh": map[string]any{"type": "boolean", "description": "Force backfill from phone when connected."},
				},
			},
		},
		{
			Name:        "gmessages_search_messages",
			Description: "Search Google Messages history by keyword.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account": map[string]any{"type": "string"},
					"query":   map[string]any{"type": "string"},
					"chat_id": map[string]any{"type": "string"},
					"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "gmessages_send_message",
			Description: "Send an RCS or SMS message via Google Messages to a conversation ID or phone number.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account":             map[string]any{"type": "string"},
					"conversation_id":     map[string]any{"type": "string"},
					"chat_id":             map[string]any{"type": "string", "description": "Alias for conversation_id."},
					"recipient":           map[string]any{"type": "string", "description": "Phone number (E.164) to DM."},
					"phone_number":        map[string]any{"type": "string", "description": "Alias for recipient."},
					"text":                map[string]any{"type": "string"},
					"reply_to_message_id": map[string]any{"type": "string"},
				},
				"required": []string{"text"},
			},
		},
		{
			Name:        "gmessages_send_reaction",
			Description: "Add or remove an emoji reaction on a Google Messages message.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account":    map[string]any{"type": "string"},
					"message_id": map[string]any{"type": "string"},
					"emoji":      map[string]any{"type": "string"},
					"remove":     map[string]any{"type": "boolean"},
				},
				"required": []string{"message_id", "emoji"},
			},
		},
	}
}
