package integrations

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	messagesServerName   = "big-boi-messages"
	messagesReadToolName = "mcp__big-boi-messages__messages_read_messages"
	messagesSendToolName = "mcp__big-boi-messages__messages_send_message"
)

type unifiedChatItem struct {
	Provider        string `json:"provider"`
	Account         string `json:"account,omitempty"`
	ChatID          string `json:"chatId"`
	DisplayName     string `json:"displayName,omitempty"`
	IsGroup         bool   `json:"isGroup"`
	Service         string `json:"service,omitempty"`
	LastMessageAt   string `json:"lastMessageAt,omitempty"`
	LastMessageText string `json:"lastMessageText,omitempty"`
}

type unifiedMessageItem struct {
	Provider    string `json:"provider"`
	Account     string `json:"account,omitempty"`
	ChatID      string `json:"chatId"`
	ChatName    string `json:"chatName,omitempty"`
	MessageID   string `json:"messageId,omitempty"`
	Sender      string `json:"sender,omitempty"`
	IsFromMe    bool   `json:"isFromMe"`
	IsGroup     bool   `json:"isGroup"`
	Text        string `json:"text"`
	Timestamp   string `json:"timestamp"`
	TimestampMs int64  `json:"timestampMs,omitempty"`
}

// MessagesClient exposes one unified Streamable HTTP MCP endpoint (/mcp/messages)
// routing across macOS iMessage (darwin only), Signal, and Google Messages.
type MessagesClient struct {
	Store     *Store
	IMessage  *IMessageClient
	Signal    *SignalClient
	GMessages *GMessagesClient
	GOOS      string
}

// NewMessagesClient constructs a unified MessagesClient over the three messaging clients.
func NewMessagesClient(store *Store, im *IMessageClient, sig *SignalClient, gm *GMessagesClient) *MessagesClient {
	return &MessagesClient{
		Store:     store,
		IMessage:  im,
		Signal:    sig,
		GMessages: gm,
	}
}

func (c *MessagesClient) effectiveOS() string {
	if c != nil {
		if clean := strings.ToLower(strings.TrimSpace(c.GOOS)); clean != "" {
			return clean
		}
		if c.IMessage != nil {
			if osName := strings.ToLower(strings.TrimSpace(c.IMessage.effectiveOS())); osName != "" {
				return osName
			}
		}
	}
	return runtime.GOOS
}

func (c *MessagesClient) supportedProviders() []string {
	if c.effectiveOS() == "darwin" {
		return []string{ProviderIMessage, ProviderSignal, ProviderGMessages}
	}
	return []string{ProviderSignal, ProviderGMessages}
}

func (c *MessagesClient) isProviderSupported(provider string) bool {
	return slices.Contains(c.supportedProviders(), provider)
}

func unsupportedProviderError(prov, osName string) string {
	if prov == ProviderIMessage {
		return fmt.Sprintf("provider %q requires macOS (current host OS: %s)", prov, osName)
	}
	return fmt.Sprintf("provider %q is not supported on host OS %s", prov, osName)
}

func normalizeMessagingProvider(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "imessage", "imsg":
		return ProviderIMessage
	case "signal":
		return ProviderSignal
	case "gmessages", "google_messages", "google-messages", "rcs", "sms":
		return ProviderGMessages
	case "all":
		return "all"
	default:
		return ""
	}
}

// MCPHandler serves the unified Streamable HTTP MCP endpoint for big-boi-messages (/mcp/messages).
func (c *MessagesClient) MCPHandler() http.Handler {
	return newDynamicMCPHTTPHandler(messagesServerName, c.mcpTools, c.dispatchMCPTool)
}

func (c *MessagesClient) mcpTools(context.Context) []mcpToolDefinition {
	supported := c.supportedProviders()
	providerDesc := "Messaging provider (" + strings.Join(supported, ", ") + ")"
	providerProp := map[string]any{
		"type":        "string",
		"enum":        supported,
		"description": providerDesc,
	}

	return []mcpToolDefinition{
		{
			Name:        "messages_health",
			Description: "Check host capability, daemon/pairing status, and readiness across iMessage (macOS), Signal, and Google Messages.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"provider": providerProp,
				},
			},
		},
		{
			Name:        "messages_list_accounts",
			Description: "List configured accounts and host status for one or all personal messaging providers.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"provider": providerProp,
				},
			},
		},
		{
			Name:        "messages_list_chats",
			Description: "List recent DM and group chats for one provider or merged across all enabled messaging providers.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"provider": providerProp,
					"account":  map[string]any{"type": "string", "description": "Optional Big Boi account ID."},
					"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
		},
		{
			Name:        "messages_read_messages",
			Description: "Read recent messages from a chat across iMessage, Signal, or Google Messages (supports Fleet conversation reconciliation).",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"provider":  providerProp,
					"account":   map[string]any{"type": "string"},
					"channel":   map[string]any{"type": "string", "description": "Chat/conversation ID, GUID, phone number, or group ID (alias for chat_id)."},
					"chat_id":   map[string]any{"type": "string", "description": "Chat/conversation ID, GUID, phone number, or group ID."},
					"thread_ts": map[string]any{"type": "string"},
					"oldest":    map[string]any{"type": "string"},
					"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
					"refresh":   map[string]any{"type": "boolean", "description": "Force backfill from paired phone for Google Messages when connected."},
				},
			},
		},
		{
			Name:        "messages_search_messages",
			Description: "Search message history by keyword in one provider or across all enabled messaging providers.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"provider": providerProp,
					"account":  map[string]any{"type": "string"},
					"query":    map[string]any{"type": "string"},
					"chat_id":  map[string]any{"type": "string"},
					"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "messages_send_message",
			Description: "Send a message via iMessage (macOS), Signal, or Google Messages (requires approval).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"provider":            providerProp,
					"account":             map[string]any{"type": "string"},
					"recipient":           map[string]any{"type": "string", "description": "E.164 phone number, email handle, Signal group ID, or chat GUID."},
					"phone_number":        map[string]any{"type": "string", "description": "Alias for recipient."},
					"chat_id":             map[string]any{"type": "string", "description": "Chat/conversation ID or GUID."},
					"conversation_id":     map[string]any{"type": "string", "description": "Alias for chat_id."},
					"text":                map[string]any{"type": "string"},
					"reply_to_message_id": map[string]any{"type": "string", "description": "Optional target message ID when replying in Google Messages."},
				},
				"required": []string{"text"},
			},
		},
		{
			Name:        "messages_send_reaction",
			Description: "Add or remove an emoji reaction on Signal or Google Messages (requires approval; iMessage is not supported).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"provider": map[string]any{
						"type":        "string",
						"enum":        []string{ProviderSignal, ProviderGMessages},
						"description": "Messaging provider (signal or gmessages; iMessage does not support programmatic reactions).",
					},
					"account":          map[string]any{"type": "string"},
					"recipient":        map[string]any{"type": "string", "description": "Signal recipient phone number or group ID."},
					"chat_id":          map[string]any{"type": "string", "description": "Alias for recipient (Signal)."},
					"target_author":    map[string]any{"type": "string", "description": "Signal target message sender phone/UUID."},
					"target_timestamp": map[string]any{"type": "integer", "description": "Signal target message timestamp in milliseconds."},
					"message_id":       map[string]any{"type": "string", "description": "Google Messages target message ID."},
					"emoji":            map[string]any{"type": "string"},
					"remove":           map[string]any{"type": "boolean"},
				},
				"required": []string{"emoji"},
			},
		},
	}
}

func (c *MessagesClient) dispatchMCPTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, *mcpRPCError) {
	text, isErr := c.callMCPTool(ctx, name, rawArgs)
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isErr,
	}, nil
}

func (c *MessagesClient) callMCPTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
	switch name {
	case "messages_health":
		return c.handleHealth(ctx, rawArgs)
	case "messages_list_accounts":
		return c.handleListAccounts(ctx, rawArgs)
	case "messages_list_chats":
		return c.handleListChats(ctx, rawArgs)
	case "messages_read_messages":
		return c.handleReadMessages(ctx, rawArgs)
	case "messages_search_messages":
		return c.handleSearchMessages(ctx, rawArgs)
	case "messages_send_message":
		return c.handleSendMessage(ctx, rawArgs)
	case "messages_send_reaction":
		return c.handleSendReaction(ctx, rawArgs)
	default:
		return "unknown tool: " + name, true
	}
}

func (c *MessagesClient) handleHealth(ctx context.Context, rawArgs json.RawMessage) (string, bool) {
	var args struct {
		Provider string `json:"provider"`
	}
	if len(rawArgs) > 0 {
		_ = json.Unmarshal(rawArgs, &args)
	}
	if strings.TrimSpace(args.Provider) != "" {
		prov := normalizeMessagingProvider(args.Provider)
		if prov == "" {
			return fmt.Sprintf("unsupported messaging provider %q", args.Provider), true
		}
		if prov != "all" {
			status, err := c.providerHealth(ctx, prov)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(map[string]any{
				"os":       c.effectiveOS(),
				"provider": prov,
				"status":   status,
			})
		}
	}

	providers := make(map[string]any, 3)
	for _, p := range []string{ProviderIMessage, ProviderSignal, ProviderGMessages} {
		status, err := c.providerHealth(ctx, p)
		if err != nil {
			providers[p] = map[string]any{"supported": false, "error": err.Error()}
			continue
		}
		providers[p] = status
	}
	return marshalMCPText(map[string]any{
		"os":                 c.effectiveOS(),
		"supportedProviders": c.supportedProviders(),
		"providers":          providers,
	})
}

func (c *MessagesClient) providerHealth(ctx context.Context, provider string) (any, error) {
	switch provider {
	case ProviderIMessage:
		if c.IMessage == nil {
			return IMessageHostStatus{Supported: false, OS: c.effectiveOS(), Reason: "iMessage client not configured"}, nil
		}
		return c.IMessage.HostStatus(ctx), nil
	case ProviderSignal:
		if c.Signal == nil {
			return SignalHostStatus{Supported: false, OS: c.effectiveOS(), Reason: "Signal client not configured"}, nil
		}
		return c.Signal.HostStatus(ctx), nil
	case ProviderGMessages:
		if c.GMessages == nil {
			return GMessagesHostStatus{Supported: false, OS: c.effectiveOS(), Reason: "Google Messages client not configured"}, nil
		}
		return c.GMessages.HostStatus(), nil
	default:
		return nil, fmt.Errorf("unsupported messaging provider %q", provider)
	}
}

func (c *MessagesClient) handleListAccounts(ctx context.Context, rawArgs json.RawMessage) (string, bool) {
	var args struct {
		Provider string `json:"provider"`
	}
	if len(rawArgs) > 0 {
		_ = json.Unmarshal(rawArgs, &args)
	}

	targetProviders := []string{ProviderIMessage, ProviderSignal, ProviderGMessages}
	if strings.TrimSpace(args.Provider) != "" {
		prov := normalizeMessagingProvider(args.Provider)
		if prov == "" {
			return fmt.Sprintf("unsupported messaging provider %q", args.Provider), true
		}
		if prov != "all" {
			targetProviders = []string{prov}
		}
	}

	accounts := make([]PublicAccount, 0)
	hostStatus := make(map[string]any, len(targetProviders))
	for _, p := range targetProviders {
		if c.Store != nil {
			accounts = append(accounts, c.Store.ListPublic(p)...)
		}
		if st, err := c.providerHealth(ctx, p); err == nil {
			hostStatus[p] = st
		}
	}
	return marshalMCPText(map[string]any{
		"os":                 c.effectiveOS(),
		"supportedProviders": c.supportedProviders(),
		"accounts":           accounts,
		"hostStatus":         hostStatus,
	})
}

func (c *MessagesClient) handleListChats(ctx context.Context, rawArgs json.RawMessage) (string, bool) {
	var args struct {
		Provider string `json:"provider"`
		Account  string `json:"account"`
		Limit    int    `json:"limit"`
	}
	if len(rawArgs) > 0 {
		_ = json.Unmarshal(rawArgs, &args)
	}
	limit := args.Limit
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	if strings.TrimSpace(args.Provider) != "" {
		prov := normalizeMessagingProvider(args.Provider)
		if prov == "" {
			return fmt.Sprintf("unsupported messaging provider %q", args.Provider), true
		}
		if prov != "all" {
			if !c.isProviderSupported(prov) {
				return unsupportedProviderError(prov, c.effectiveOS()), true
			}
			items, err := c.listProviderChats(ctx, prov, args.Account, limit)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(map[string]any{
				"provider": prov,
				"chats":    items,
			})
		}
	}

	candidates := c.supportedProviders()
	if matched := c.findProvidersByAccount(args.Account, false); len(matched) > 0 {
		candidates = matched
	}
	merged := make([]unifiedChatItem, 0)
	errs := make(map[string]string)
	for _, p := range candidates {
		items, err := c.listProviderChats(ctx, p, args.Account, limit)
		if err != nil {
			errs[p] = err.Error()
			continue
		}
		merged = append(merged, items...)
	}
	sort.SliceStable(merged, func(i, j int) bool {
		return compareTimestampDesc(merged[i].LastMessageAt, merged[j].LastMessageAt)
	})
	if len(merged) > limit {
		merged = merged[:limit]
	}
	out := map[string]any{"chats": merged}
	if len(errs) > 0 {
		out["errors"] = errs
	}
	return marshalMCPText(out)
}

func (c *MessagesClient) listProviderChats(ctx context.Context, provider, account string, limit int) ([]unifiedChatItem, error) {
	switch provider {
	case ProviderIMessage:
		if c.IMessage == nil {
			return nil, errors.New("iMessage client not configured")
		}
		chats, err := c.IMessage.ListChats(ctx, account, limit)
		if err != nil {
			return nil, err
		}
		out := make([]unifiedChatItem, 0, len(chats))
		for _, ch := range chats {
			out = append(out, unifiedChatItem{
				Provider:        ProviderIMessage,
				Account:         cmp.Or(strings.TrimSpace(account), "default"),
				ChatID:          ch.ChatID,
				DisplayName:     ch.DisplayName,
				IsGroup:         ch.IsGroup,
				Service:         ch.Service,
				LastMessageAt:   ch.LastMessageAt,
				LastMessageText: ch.LastMessageText,
			})
		}
		return out, nil
	case ProviderSignal:
		if c.Signal == nil {
			return nil, errors.New("signal client not configured")
		}
		chats, err := c.Signal.ListChats(ctx, account, limit)
		if err != nil {
			return nil, err
		}
		out := make([]unifiedChatItem, 0, len(chats))
		for _, ch := range chats {
			out = append(out, unifiedChatItem{
				Provider:        ProviderSignal,
				Account:         ch.Account,
				ChatID:          ch.ChatID,
				DisplayName:     ch.DisplayName,
				IsGroup:         ch.IsGroup,
				LastMessageAt:   ch.LastMessageAt,
				LastMessageText: ch.LastMessageText,
			})
		}
		return out, nil
	case ProviderGMessages:
		if c.GMessages == nil {
			return nil, errors.New("google messages client not configured")
		}
		chats, err := c.GMessages.ListChats(ctx, account, limit)
		if err != nil {
			return nil, err
		}
		out := make([]unifiedChatItem, 0, len(chats))
		for _, ch := range chats {
			out = append(out, unifiedChatItem{
				Provider:        ProviderGMessages,
				Account:         ch.Account,
				ChatID:          ch.ChatID,
				DisplayName:     ch.DisplayName,
				IsGroup:         ch.IsGroup,
				Service:         ch.ConvType,
				LastMessageAt:   ch.LastMessageAt,
				LastMessageText: ch.LastMessageText,
			})
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported messaging provider %q", provider)
	}
}

func (c *MessagesClient) handleReadMessages(ctx context.Context, rawArgs json.RawMessage) (string, bool) {
	var args struct {
		Provider string `json:"provider"`
		Account  string `json:"account"`
		Channel  string `json:"channel"`
		ChatID   string `json:"chat_id"`
		Limit    int    `json:"limit"`
		Refresh  bool   `json:"refresh"`
	}
	if len(rawArgs) > 0 {
		_ = json.Unmarshal(rawArgs, &args)
	}
	chatID := cmp.Or(strings.TrimSpace(args.ChatID), strings.TrimSpace(args.Channel))
	if chatID == "" {
		return "chat_id (or channel) is required", true
	}
	limit := args.Limit
	if limit <= 0 || limit > 200 {
		limit = 30
	}

	if strings.TrimSpace(args.Provider) != "" {
		prov := normalizeMessagingProvider(args.Provider)
		if prov == "" || prov == "all" {
			return fmt.Sprintf("invalid messaging provider %q; specify imessage, signal, or gmessages", args.Provider), true
		}
		if !c.isProviderSupported(prov) {
			return unsupportedProviderError(prov, c.effectiveOS()), true
		}
		snap, err := c.readProviderMessages(ctx, prov, args.Account, chatID, limit, args.Refresh)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(snap)
	}

	if looksLikeIMessageChatGUID(chatID) && c.isProviderSupported(ProviderIMessage) {
		snap, err := c.readProviderMessages(ctx, ProviderIMessage, args.Account, chatID, limit, args.Refresh)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(snap)
	}

	if matched := c.findProvidersByAccount(args.Account, false); len(matched) == 1 {
		snap, err := c.readProviderMessages(ctx, matched[0], args.Account, chatID, limit, args.Refresh)
		if err != nil {
			return err.Error(), true
		}
		return marshalMCPText(snap)
	}

	// Probe candidate providers when Fleet reconciliation or a caller omits provider.
	var (
		emptySnaps []ConversationReadSnapshot
		probeErrs  []string
	)
	for _, p := range c.supportedProviders() {
		snap, err := c.readProviderMessages(ctx, p, args.Account, chatID, limit, args.Refresh)
		if err != nil {
			probeErrs = append(probeErrs, fmt.Sprintf("%s: %v", p, err))
			continue
		}
		if len(snap.Messages) > 0 {
			return marshalMCPText(snap)
		}
		emptySnaps = append(emptySnaps, snap)
	}
	if len(emptySnaps) == 1 {
		return marshalMCPText(emptySnaps[0])
	}
	if len(emptySnaps) > 1 {
		return "multiple providers returned empty history for chat_id; specify provider (imessage, signal, or gmessages)", true
	}
	return "unable to read chat_id from any provider (" + strings.Join(probeErrs, "; ") + ")", true
}

func (c *MessagesClient) normalizeAccountFilter(provider, account string) string {
	clean := strings.TrimSpace(account)
	if strings.EqualFold(clean, "default") && c.Store != nil {
		if _, ok := c.Store.Get(provider, clean); !ok {
			return ""
		}
	}
	return clean
}

func (c *MessagesClient) readProviderMessages(ctx context.Context, provider, account, chatID string, limit int, refresh bool) (ConversationReadSnapshot, error) {
	acctFilter := c.normalizeAccountFilter(provider, account)
	switch provider {
	case ProviderIMessage:
		if c.IMessage == nil {
			return ConversationReadSnapshot{}, errors.New("iMessage client not configured")
		}
		return c.IMessage.ReadMessages(ctx, acctFilter, chatID, limit)
	case ProviderSignal:
		if c.Signal == nil || c.Signal.History == nil {
			return ConversationReadSnapshot{}, errors.New("signal history store is not initialized")
		}
		return c.Signal.History.ReadMessages(ctx, acctFilter, chatID, limit)
	case ProviderGMessages:
		if c.GMessages == nil {
			return ConversationReadSnapshot{}, errors.New("google messages client not configured")
		}
		return c.GMessages.ReadMessages(ctx, acctFilter, chatID, limit, refresh)
	default:
		return ConversationReadSnapshot{}, fmt.Errorf("unsupported messaging provider %q", provider)
	}
}

func (c *MessagesClient) handleSearchMessages(ctx context.Context, rawArgs json.RawMessage) (string, bool) {
	var args struct {
		Provider string `json:"provider"`
		Account  string `json:"account"`
		Query    string `json:"query"`
		ChatID   string `json:"chat_id"`
		Limit    int    `json:"limit"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid arguments", true
		}
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return "query is required", true
	}
	limit := args.Limit
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	if strings.TrimSpace(args.Provider) != "" {
		prov := normalizeMessagingProvider(args.Provider)
		if prov == "" {
			return fmt.Sprintf("unsupported messaging provider %q", args.Provider), true
		}
		if prov != "all" {
			if !c.isProviderSupported(prov) {
				return unsupportedProviderError(prov, c.effectiveOS()), true
			}
			msgs, err := c.searchProviderMessages(ctx, prov, args.Account, query, args.ChatID, limit)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(map[string]any{
				"provider": prov,
				"messages": msgs,
			})
		}
	}

	candidates := c.supportedProviders()
	if matched := c.findProvidersByAccount(args.Account, false); len(matched) > 0 {
		candidates = matched
	}
	merged := make([]unifiedMessageItem, 0)
	errs := make(map[string]string)
	for _, p := range candidates {
		msgs, err := c.searchProviderMessages(ctx, p, args.Account, query, args.ChatID, limit)
		if err != nil {
			errs[p] = err.Error()
			continue
		}
		merged = append(merged, msgs...)
	}
	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].TimestampMs != 0 && merged[j].TimestampMs != 0 && merged[i].TimestampMs != merged[j].TimestampMs {
			return merged[i].TimestampMs > merged[j].TimestampMs
		}
		return compareTimestampDesc(merged[i].Timestamp, merged[j].Timestamp)
	})
	if len(merged) > limit {
		merged = merged[:limit]
	}
	out := map[string]any{"messages": merged}
	if len(errs) > 0 {
		out["errors"] = errs
	}
	return marshalMCPText(out)
}

func (c *MessagesClient) searchProviderMessages(ctx context.Context, provider, account, query, chatID string, limit int) ([]unifiedMessageItem, error) {
	switch provider {
	case ProviderIMessage:
		if c.IMessage == nil {
			return nil, errors.New("iMessage client not configured")
		}
		msgs, err := c.IMessage.SearchMessages(ctx, account, query, chatID, limit)
		if err != nil {
			return nil, err
		}
		out := make([]unifiedMessageItem, 0, len(msgs))
		for _, m := range msgs {
			var tsMs int64
			if parsed, ok := parseRFC3339Time(m.Timestamp); ok {
				tsMs = parsed.UnixMilli()
			}
			out = append(out, unifiedMessageItem{
				Provider:    ProviderIMessage,
				Account:     cmp.Or(strings.TrimSpace(account), "default"),
				ChatID:      m.ChatID,
				ChatName:    m.ChatName,
				MessageID:   cmp.Or(m.GUID, strconv.FormatInt(m.RowID, 10)),
				Sender:      m.Sender,
				IsFromMe:    m.IsFromMe,
				IsGroup:     m.IsGroup,
				Text:        m.Text,
				Timestamp:   m.Timestamp,
				TimestampMs: tsMs,
			})
		}
		return out, nil
	case ProviderSignal:
		if c.Signal == nil || c.Signal.History == nil {
			return nil, errors.New("signal history store is not initialized")
		}
		msgs, err := c.Signal.History.SearchMessages(ctx, account, query, chatID, limit)
		if err != nil {
			return nil, err
		}
		out := make([]unifiedMessageItem, 0, len(msgs))
		for _, m := range msgs {
			out = append(out, unifiedMessageItem{
				Provider:    ProviderSignal,
				Account:     m.Account,
				ChatID:      m.ChatID,
				ChatName:    m.ChatName,
				MessageID:   strconv.FormatInt(m.TimestampMs, 10),
				Sender:      m.Sender,
				IsFromMe:    m.IsFromMe,
				IsGroup:     m.IsGroup,
				Text:        m.Text,
				Timestamp:   m.Timestamp,
				TimestampMs: m.TimestampMs,
			})
		}
		return out, nil
	case ProviderGMessages:
		if c.GMessages == nil || c.GMessages.History == nil {
			return nil, errors.New("gmessages history store is not initialized")
		}
		msgs, err := c.GMessages.History.SearchMessages(ctx, account, query, chatID, limit)
		if err != nil {
			return nil, err
		}
		out := make([]unifiedMessageItem, 0, len(msgs))
		for _, m := range msgs {
			out = append(out, unifiedMessageItem{
				Provider:    ProviderGMessages,
				Account:     m.Account,
				ChatID:      m.ChatID,
				ChatName:    m.ChatName,
				MessageID:   m.MessageID,
				Sender:      cmp.Or(m.SenderName, m.SenderID),
				IsFromMe:    m.IsFromMe,
				IsGroup:     m.IsGroup,
				Text:        m.Text,
				Timestamp:   m.Timestamp,
				TimestampMs: m.TimestampMs,
			})
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported messaging provider %q", provider)
	}
}

func (c *MessagesClient) handleSendMessage(ctx context.Context, rawArgs json.RawMessage) (string, bool) {
	var args struct {
		Provider         string `json:"provider"`
		Account          string `json:"account"`
		Recipient        string `json:"recipient"`
		PhoneNumber      string `json:"phone_number"`
		ChatID           string `json:"chat_id"`
		ConversationID   string `json:"conversation_id"`
		Text             string `json:"text"`
		ReplyToMessageID string `json:"reply_to_message_id"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid arguments", true
		}
	}
	target := cmp.Or(
		strings.TrimSpace(args.ConversationID),
		strings.TrimSpace(args.ChatID),
		strings.TrimSpace(args.Recipient),
		strings.TrimSpace(args.PhoneNumber),
	)
	if target == "" {
		return "recipient, phone_number, chat_id, or conversation_id is required", true
	}
	if strings.TrimSpace(args.Text) == "" {
		return "text is required", true
	}

	prov, err := c.resolveWriteProvider(args.Provider, args.Account, target)
	if err != nil {
		return err.Error(), true
	}

	var res map[string]any
	switch prov {
	case ProviderIMessage:
		if c.IMessage == nil {
			return "iMessage client not configured", true
		}
		res, err = c.IMessage.SendMessage(ctx, args.Account, target, args.Text)
	case ProviderSignal:
		if c.Signal == nil {
			return "Signal client not configured", true
		}
		res, err = c.Signal.SendMessage(ctx, args.Account, target, args.Text)
	case ProviderGMessages:
		if c.GMessages == nil {
			return "Google Messages client not configured", true
		}
		res, err = c.GMessages.SendMessage(ctx, args.Account, target, args.Text, args.ReplyToMessageID)
	default:
		return fmt.Sprintf("unsupported messaging provider %q", prov), true
	}
	if err != nil {
		return err.Error(), true
	}
	if res == nil {
		res = map[string]any{}
	}
	res["provider"] = prov
	return marshalMCPText(res)
}

func (c *MessagesClient) handleSendReaction(ctx context.Context, rawArgs json.RawMessage) (string, bool) {
	var args struct {
		Provider        string `json:"provider"`
		Account         string `json:"account"`
		Recipient       string `json:"recipient"`
		ChatID          string `json:"chat_id"`
		TargetAuthor    string `json:"target_author"`
		TargetTimestamp int64  `json:"target_timestamp"`
		MessageID       string `json:"message_id"`
		Emoji           string `json:"emoji"`
		Remove          bool   `json:"remove"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid arguments", true
		}
	}
	if strings.TrimSpace(args.Emoji) == "" {
		return "emoji is required", true
	}

	prov, err := c.resolveReactionProvider(args.Provider, args.Account, args.MessageID, args.TargetTimestamp)
	if err != nil {
		return err.Error(), true
	}
	if prov == ProviderIMessage {
		return "iMessage does not support programmatic Tapback reactions via macOS Messages AppleScript", true
	}

	var res map[string]any
	switch prov {
	case ProviderSignal:
		if c.Signal == nil {
			return "Signal client not configured", true
		}
		res, err = c.Signal.SendReaction(ctx, args.Account, cmp.Or(args.Recipient, args.ChatID), args.TargetAuthor, args.TargetTimestamp, args.Emoji, args.Remove)
	case ProviderGMessages:
		if c.GMessages == nil {
			return "Google Messages client not configured", true
		}
		res, err = c.GMessages.SendReaction(ctx, args.Account, args.MessageID, args.Emoji, args.Remove)
	default:
		return fmt.Sprintf("unsupported messaging provider %q", prov), true
	}
	if err != nil {
		return err.Error(), true
	}
	if res == nil {
		res = map[string]any{}
	}
	res["provider"] = prov
	return marshalMCPText(res)
}

func (c *MessagesClient) resolveWriteProvider(explicit, account, target string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		prov := normalizeMessagingProvider(explicit)
		if prov == "" || prov == "all" {
			return "", fmt.Errorf("unsupported messaging provider %q; specify imessage, signal, or gmessages", explicit)
		}
		if !c.isProviderSupported(prov) {
			return "", errors.New(unsupportedProviderError(prov, c.effectiveOS()))
		}
		return prov, nil
	}

	if looksLikeIMessageChatGUID(target) && c.isProviderSupported(ProviderIMessage) {
		return ProviderIMessage, nil
	}

	if cleanAcct := strings.TrimSpace(account); cleanAcct != "" {
		matched := c.findProvidersByAccount(cleanAcct, true)
		if len(matched) == 1 {
			return matched[0], nil
		}
		if len(matched) > 1 {
			return "", fmt.Errorf("account %q matches multiple providers (%s); specify provider", cleanAcct, strings.Join(matched, ", "))
		}
	}

	enabled := c.enabledProviders()
	if len(enabled) == 1 {
		return enabled[0], nil
	}
	return "", errors.New("ambiguous or missing provider; specify provider (imessage, signal, or gmessages)")
}

func (c *MessagesClient) resolveReactionProvider(explicit, account, messageID string, targetTimestamp int64) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		prov := normalizeMessagingProvider(explicit)
		if prov == "" || prov == "all" {
			return "", fmt.Errorf("unsupported messaging provider %q; specify signal or gmessages", explicit)
		}
		return prov, nil
	}
	if strings.TrimSpace(messageID) != "" {
		return ProviderGMessages, nil
	}
	if targetTimestamp > 0 {
		return ProviderSignal, nil
	}
	if cleanAcct := strings.TrimSpace(account); cleanAcct != "" {
		if matched := c.findProvidersByAccount(cleanAcct, true); len(matched) == 1 {
			return matched[0], nil
		}
	}
	return "", errors.New("ambiguous or missing provider for reaction; specify provider (signal or gmessages)")
}

func (c *MessagesClient) findProvidersByAccount(accountID string, enabledOnly bool) []string {
	clean := strings.TrimSpace(accountID)
	if clean == "" || strings.EqualFold(clean, "default") || c.Store == nil {
		return nil
	}
	var out []string
	for _, p := range c.supportedProviders() {
		for _, acct := range c.Store.List(p) {
			if enabledOnly && !acct.Enabled {
				continue
			}
			if acct.ID == clean {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

func (c *MessagesClient) enabledProviders() []string {
	if c.Store == nil {
		return nil
	}
	var out []string
	for _, p := range c.supportedProviders() {
		for _, acct := range c.Store.List(p) {
			if acct.Enabled {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

func looksLikeIMessageChatGUID(target string) bool {
	trimmed := strings.TrimSpace(target)
	return strings.HasPrefix(trimmed, "iMessage;") ||
		strings.HasPrefix(trimmed, "SMS;") ||
		strings.HasPrefix(trimmed, "any;")
}

func parseRFC3339Time(raw string) (time.Time, bool) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, clean); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, clean); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func compareTimestampDesc(a, b string) bool {
	ta, oka := parseRFC3339Time(a)
	tb, okb := parseRFC3339Time(b)
	if oka && okb && !ta.Equal(tb) {
		return ta.After(tb)
	}
	if oka != okb {
		return oka
	}
	return strings.TrimSpace(a) > strings.TrimSpace(b)
}
