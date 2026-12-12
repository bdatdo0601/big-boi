package integrations

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fsnotify/fsnotify"
	_ "modernc.org/sqlite" // Register pure-Go SQLite driver for read-only chat.db access.
)

const (
	imessageServerName    = "big-boi-imessage"
	imessageReadToolName  = "mcp__big-boi-imessage__imessage_read_messages"
	imessageSendToolName  = "mcp__big-boi-imessage__imessage_send_message"
	appleCoreDataEpochSec = int64(978307200) // 2001-01-01T00:00:00Z
)

// IMessageExecFn runs osascript or imsg commands (injectable for tests).
type IMessageExecFn func(ctx context.Context, bin string, args []string, extraEnv []string) (stdout, stderr string, err error)

// IMessageHostStatus summarizes whether the current host supports iMessage and has required macOS permissions.
type IMessageHostStatus struct {
	Supported        bool   `json:"supported"`
	OS               string `json:"os"`
	DBPath           string `json:"dbPath,omitempty"`
	DBExists         bool   `json:"dbExists"`
	DBReadable       bool   `json:"dbReadable"`
	MessagesAppFound bool   `json:"messagesAppFound"`
	CLIFound         bool   `json:"cliFound"`
	CLIPath          string `json:"cliPath,omitempty"`
	Reason           string `json:"reason,omitempty"`
}

// IMessageChat represents one conversation row from macOS Messages chat.db.
type IMessageChat struct {
	ChatID          string   `json:"chatId"`
	DisplayName     string   `json:"displayName,omitempty"`
	Service         string   `json:"service,omitempty"`
	IsGroup         bool     `json:"isGroup"`
	Participants    []string `json:"participants,omitempty"`
	LastMessageAt   string   `json:"lastMessageAt,omitempty"`
	LastMessageText string   `json:"lastMessageText,omitempty"`
}

// IMessageMessage represents one message row from macOS Messages chat.db.
type IMessageMessage struct {
	RowID       int64  `json:"rowId"`
	GUID        string `json:"guid,omitempty"`
	ChatID      string `json:"chatId,omitempty"`
	ChatName    string `json:"chatName,omitempty"`
	Service     string `json:"service,omitempty"`
	Sender      string `json:"sender,omitempty"`
	IsFromMe    bool   `json:"isFromMe"`
	IsGroup     bool   `json:"isGroup"`
	Text        string `json:"text"`
	ReplyToGUID string `json:"replyToGuid,omitempty"`
	AssocGUID   string `json:"associatedGuid,omitempty"`
	AssocType   int    `json:"associatedType,omitempty"`
	Timestamp   string `json:"timestamp"`
}

// IMessageClient reads macOS Messages chat.db, streams new messages as Fleet SSE events, and serves MCP tools.
type IMessageClient struct {
	Store          *Store
	GOOS           string
	DBPathOverride string
	ExecFn         IMessageExecFn
	nowFn          func() time.Time

	subMu      sync.Mutex
	subs       map[uint64]chan struct{}
	nextSubID  uint64
	watchMu    sync.Mutex
	watchCount int
	watchStop  context.CancelFunc
}

// NewIMessageClient constructs an IMessageClient backed by store.
func NewIMessageClient(store *Store) *IMessageClient {
	return &IMessageClient{
		Store:  store,
		GOOS:   runtime.GOOS,
		ExecFn: defaultIMessageExec,
		nowFn:  time.Now,
		subs:   make(map[uint64]chan struct{}),
	}
}

func defaultIMessageExec(ctx context.Context, bin string, args []string, extraEnv []string) (string, string, error) {
	runCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(runCtx, bin, args...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return outBuf.String(), errBuf.String(), err
}

func (c *IMessageClient) effectiveOS() string {
	if c != nil && strings.TrimSpace(c.GOOS) != "" {
		return strings.ToLower(strings.TrimSpace(c.GOOS))
	}
	return runtime.GOOS
}

func (c *IMessageClient) execRunner() IMessageExecFn {
	if c != nil && c.ExecFn != nil {
		return c.ExecFn
	}
	return defaultIMessageExec
}

func (c *IMessageClient) resolveDBPath(acct *Account) string {
	if acct != nil {
		if p := expandHomePath(acct.Metadata["db_path"]); p != "" {
			return p
		}
	}
	if c != nil && strings.TrimSpace(c.DBPathOverride) != "" {
		return expandHomePath(c.DBPathOverride)
	}
	if c != nil && c.Store != nil {
		if p := expandHomePath(c.Store.Defaults().IMessageDBPath); p != "" {
			return p
		}
	}
	return expandHomePath("~/Library/Messages/chat.db")
}

func (c *IMessageClient) resolveIMsgCLIBin() string {
	if c != nil && c.Store != nil {
		if p := expandHomePath(c.Store.Defaults().IMessageCLIBin); p != "" && fileExists(p) {
			return p
		}
	}
	if found, err := exec.LookPath("imsg"); err == nil && found != "" {
		return found
	}
	for _, cand := range []string{"/opt/homebrew/bin/imsg", "/usr/local/bin/imsg", "~/.local/bin/imsg"} {
		exp := expandHomePath(cand)
		if fileExists(exp) {
			return exp
		}
	}
	return ""
}

func detectMessagesApp() bool {
	for _, cand := range []string{"/System/Applications/Messages.app", "/Applications/Messages.app"} {
		if info, err := os.Stat(cand); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

// HostStatus probes macOS availability, chat.db readability, Messages.app presence, and optional imsg CLI.
func (c *IMessageClient) HostStatus(ctx context.Context) IMessageHostStatus {
	goos := c.effectiveOS()
	st := IMessageHostStatus{
		OS: goos,
	}
	if goos != "darwin" {
		st.Supported = false
		st.Reason = fmt.Sprintf("iMessage requires macOS (current host OS: %s)", goos)
		return st
	}

	var acctPtr *Account
	if c != nil && c.Store != nil {
		if acct, err := c.Store.Resolve(ProviderIMessage, ""); err == nil {
			acctPtr = &acct
		}
	}
	dbPath := c.resolveDBPath(acctPtr)
	st.DBPath = dbPath

	if info, err := os.Stat(dbPath); err == nil && !info.IsDir() {
		st.DBExists = true
	}
	if st.DBExists {
		if db, err := c.openChatDB(ctx, dbPath); err == nil {
			var count int
			if qErr := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM chat").Scan(&count); qErr == nil {
				st.DBReadable = true
			}
			_ = db.Close()
		}
	}
	st.MessagesAppFound = detectMessagesApp()
	if cliPath := c.resolveIMsgCLIBin(); cliPath != "" {
		st.CLIFound = true
		st.CLIPath = cliPath
	}

	st.Supported = true
	switch {
	case !st.DBExists:
		st.Reason = "Messages database not found at " + dbPath
	case !st.DBReadable:
		st.Reason = "Cannot read chat.db; grant Full Disk Access to the Big Boi runtime user"
	case !st.MessagesAppFound:
		st.Reason = "Messages.app not found (sending disabled)"
	}
	return st
}

// Close releases background watchers held by IMessageClient.
func (c *IMessageClient) Close() error {
	if c == nil {
		return nil
	}
	c.watchMu.Lock()
	stop := c.watchStop
	c.watchStop = nil
	c.watchCount = 0
	c.watchMu.Unlock()
	if stop != nil {
		stop()
	}
	return nil
}

func (c *IMessageClient) openChatDB(ctx context.Context, dbPath string) (*sql.DB, error) {
	if c.effectiveOS() != "darwin" {
		return nil, fmt.Errorf("iMessage is only supported on macOS (current host OS: %s)", c.effectiveOS())
	}
	cleanPath := strings.TrimSpace(dbPath)
	if cleanPath == "" {
		return nil, errors.New("iMessage chat.db path is empty")
	}
	u := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(cleanPath),
		RawQuery: "mode=ro&_pragma=busy_timeout(2000)",
	}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open iMessage chat.db: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("read iMessage chat.db (check Full Disk Access): %w", err)
	}
	return db, nil
}

func (c *IMessageClient) resolveAccount(accountID string) (Account, error) {
	if c.Store != nil {
		if strings.TrimSpace(accountID) != "" || len(c.Store.List(ProviderIMessage)) > 0 {
			return c.Store.Resolve(ProviderIMessage, accountID)
		}
	}
	return Account{ID: "default", Provider: ProviderIMessage, Label: "macOS Messages", Enabled: true}, nil
}

func (c *IMessageClient) resolveAccountAndDB(ctx context.Context, accountID string) (Account, *sql.DB, error) {
	if c.effectiveOS() != "darwin" {
		return Account{}, nil, fmt.Errorf("iMessage is only supported on macOS (current host OS: %s)", c.effectiveOS())
	}
	acct, err := c.resolveAccount(accountID)
	if err != nil {
		return Account{}, nil, err
	}
	dbPath := c.resolveDBPath(&acct)
	db, err := c.openChatDB(ctx, dbPath)
	if err != nil {
		return acct, nil, err
	}
	return acct, db, nil
}

// TestAccount verifies macOS support, chat.db readability, and Messages.app Automation permissions.
func (c *IMessageClient) TestAccount(ctx context.Context, accountID string) (map[string]any, error) {
	if c.effectiveOS() != "darwin" {
		return nil, fmt.Errorf("iMessage is only supported on macOS (current host OS: %s)", c.effectiveOS())
	}
	acct, db, err := c.resolveAccountAndDB(ctx, accountID)
	if err != nil {
		if c.Store != nil && accountID != "" {
			c.Store.UpdateSyncState(ProviderIMessage, accountID, "", err.Error())
		}
		return nil, err
	}
	defer func() { _ = db.Close() }()

	var chatCount, msgCount int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM chat").Scan(&chatCount); err != nil {
		c.Store.UpdateSyncState(ProviderIMessage, acct.ID, "", err.Error())
		return nil, fmt.Errorf("query chat table: %w", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM message").Scan(&msgCount); err != nil {
		c.Store.UpdateSyncState(ProviderIMessage, acct.ID, "", err.Error())
		return nil, fmt.Errorf("query message table: %w", err)
	}

	automationOK := false
	automationErr := ""
	if detectMessagesApp() || c.ExecFn != nil {
		stdout, stderr, aErr := c.execRunner()(ctx, "osascript", []string{"-e", `tell application "Messages" to count of services`}, nil)
		if aErr != nil {
			automationErr = cmp.Or(strings.TrimSpace(stderr), aErr.Error())
		} else if strings.TrimSpace(stdout) != "" {
			automationOK = true
		} else {
			automationOK = true
		}
	}

	c.Store.UpdateSyncState(ProviderIMessage, acct.ID, "", "")
	out := map[string]any{
		"ok":           true,
		"account":      acct.ID,
		"dbPath":       c.resolveDBPath(&acct),
		"chatCount":    chatCount,
		"messageCount": msgCount,
		"automationOk": automationOK,
	}
	if automationErr != "" {
		out["automationWarning"] = automationErr
	}
	return out, nil
}

// ListChats lists recent conversations from chat.db.
func (c *IMessageClient) ListChats(ctx context.Context, accountID string, limit int) ([]IMessageChat, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	_, db, err := c.resolveAccountAndDB(ctx, accountID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	rows, err := db.QueryContext(ctx, `
		SELECT
			c.ROWID,
			COALESCE(c.guid, ''),
			COALESCE(c.chat_identifier, ''),
			COALESCE(c.display_name, ''),
			COALESCE(c.service_name, ''),
			COALESCE(c.style, 0),
			COALESCE((SELECT MAX(m.date) FROM chat_message_join cmj JOIN message m ON m.ROWID = cmj.message_id WHERE cmj.chat_id = c.ROWID), 0),
			COALESCE((SELECT m.text FROM chat_message_join cmj JOIN message m ON m.ROWID = cmj.message_id WHERE cmj.chat_id = c.ROWID ORDER BY m.date DESC, m.ROWID DESC LIMIT 1), ''),
			(SELECT m.attributedBody FROM chat_message_join cmj JOIN message m ON m.ROWID = cmj.message_id WHERE cmj.chat_id = c.ROWID ORDER BY m.date DESC, m.ROWID DESC LIMIT 1)
		FROM chat c
		ORDER BY 7 DESC, c.ROWID DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("list iMessage chats: %w", err)
	}
	defer func() { _ = rows.Close() }()

	type chatRow struct {
		rowID int64
		chat  IMessageChat
	}
	var collected []chatRow
	for rows.Next() {
		var (
			rowID   int64
			guid    string
			ident   string
			display string
			service string
			style   int
			maxDate int64
			rawText string
			attr    []byte
		)
		if sErr := rows.Scan(&rowID, &guid, &ident, &display, &service, &style, &maxDate, &rawText, &attr); sErr != nil {
			return nil, sErr
		}
		text := resolveIMessageText(rawText, attr)
		chatID := cmp.Or(guid, ident)
		isGroup := style == 43 || strings.Contains(guid, ";+;")
		collected = append(collected, chatRow{
			rowID: rowID,
			chat: IMessageChat{
				ChatID:          chatID,
				DisplayName:     cmp.Or(display, ident, chatID),
				Service:         service,
				IsGroup:         isGroup,
				LastMessageAt:   formatAppleTimestamp(maxDate),
				LastMessageText: truncatePreview(text, 160),
			},
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]IMessageChat, 0, len(collected))
	for _, item := range collected {
		parts, _ := queryChatParticipants(ctx, db, item.rowID)
		item.chat.Participants = parts
		if item.chat.DisplayName == item.chat.ChatID && len(parts) > 0 {
			item.chat.DisplayName = strings.Join(parts, ", ")
		}
		out = append(out, item.chat)
	}
	return out, nil
}

func queryChatParticipants(ctx context.Context, db *sql.DB, chatRowID int64) ([]string, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(h.id, '')
		FROM chat_handle_join chj
		JOIN handle h ON h.ROWID = chj.handle_id
		WHERE chj.chat_id = ?
		ORDER BY h.ROWID ASC
	`, chatRowID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if sErr := rows.Scan(&id); sErr == nil && strings.TrimSpace(id) != "" {
			out = append(out, strings.TrimSpace(id))
		}
	}
	return out, rows.Err()
}

// ReadMessages returns recent messages for a chat as a Fleet ConversationReadSnapshot.
func (c *IMessageClient) ReadMessages(ctx context.Context, accountID, chatID string, limit int) (ConversationReadSnapshot, error) {
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	cleanChat := strings.TrimSpace(chatID)
	if cleanChat == "" {
		return ConversationReadSnapshot{}, errors.New("chat_id (or channel) is required")
	}
	acct, db, err := c.resolveAccountAndDB(ctx, accountID)
	if err != nil {
		return ConversationReadSnapshot{}, err
	}
	defer func() { _ = db.Close() }()

	rows, err := db.QueryContext(ctx, `
		SELECT
			m.ROWID,
			COALESCE(m.guid, ''),
			COALESCE(c.guid, c.chat_identifier, ''),
			COALESCE(NULLIF(c.display_name, ''), c.chat_identifier, c.guid, ''),
			COALESCE(h.id, ''),
			COALESCE(m.is_from_me, 0),
			COALESCE(m.text, ''),
			m.attributedBody,
			COALESCE(m.thread_originator_guid, ''),
			COALESCE(m.associated_message_guid, ''),
			COALESCE(m.associated_message_type, 0),
			COALESCE(m.date, 0)
		FROM message m
		JOIN chat_message_join cmj ON cmj.message_id = m.ROWID
		JOIN chat c ON c.ROWID = cmj.chat_id
		LEFT JOIN handle h ON h.ROWID = m.handle_id
		WHERE c.guid = ? OR c.chat_identifier = ?
		ORDER BY m.ROWID DESC
		LIMIT ?
	`, cleanChat, cleanChat, limit)
	if err != nil {
		return ConversationReadSnapshot{}, fmt.Errorf("read iMessage messages: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var raw []IMessageMessage
	for rows.Next() {
		var (
			m          IMessageMessage
			isFromMe   int
			rawText    string
			attr       []byte
			appleDate  int64
		)
		if sErr := rows.Scan(
			&m.RowID, &m.GUID, &m.ChatID, &m.ChatName, &m.Sender,
			&isFromMe, &rawText, &attr, &m.ReplyToGUID, &m.AssocGUID, &m.AssocType, &appleDate,
		); sErr != nil {
			return ConversationReadSnapshot{}, sErr
		}
		m.IsFromMe = isFromMe != 0
		m.Text = resolveIMessageText(rawText, attr)
		m.Timestamp = formatAppleTimestamp(appleDate)
		raw = append(raw, m)
	}
	if err := rows.Err(); err != nil {
		return ConversationReadSnapshot{}, err
	}

	// Reverse into chronological order.
	msgs := make([]ConversationReadMessage, 0, len(raw))
	chName := ""
	for i := len(raw) - 1; i >= 0; i-- {
		it := raw[i]
		if chName == "" && it.ChatName != "" {
			chName = it.ChatName
		}
		sender := it.Sender
		if it.IsFromMe {
			sender = "me"
		}
		text := it.Text
		if text == "" && it.AssocType != 0 {
			if emoji, _, ok := mapIMessageTapback(it.AssocType); ok {
				text = fmt.Sprintf("[reaction: %s]", emoji)
			}
		}
		msgs = append(msgs, ConversationReadMessage{
			ChannelID:   cmp.Or(it.ChatID, cleanChat),
			ChannelName: it.ChatName,
			User:        sender,
			AuthorName:  sender,
			TS:          strconv.FormatInt(it.RowID, 10),
			ThreadTS:    it.ReplyToGUID,
			Text:        text,
		})
	}
	return ConversationReadSnapshot{
		Account:     acct.ID,
		ChannelID:   cleanChat,
		ChannelName: cmp.Or(chName, cleanChat),
		Mode:        "channel",
		Messages:    msgs,
	}, nil
}

// SearchMessages searches text messages in chat.db (including decoded attributedBody fallback on recent matches).
func (c *IMessageClient) SearchMessages(ctx context.Context, accountID, query, chatID string, limit int) ([]IMessageMessage, error) {
	cleanQ := strings.TrimSpace(query)
	if cleanQ == "" {
		return nil, errors.New("query is required")
	}
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	_, db, err := c.resolveAccountAndDB(ctx, accountID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	// Scan recent messages with optional chat filter so attributedBody-only rows are also searchable.
	scanLimit := max(limit*20, 400)
	var (
		rows *sql.Rows
		qErr error
	)
	if strings.TrimSpace(chatID) != "" {
		rows, qErr = db.QueryContext(ctx, `
			SELECT
				m.ROWID,
				COALESCE(m.guid, ''),
				COALESCE(c.guid, c.chat_identifier, ''),
				COALESCE(NULLIF(c.display_name, ''), c.chat_identifier, c.guid, ''),
				COALESCE(h.id, ''),
				COALESCE(m.is_from_me, 0),
				COALESCE(m.text, ''),
				m.attributedBody,
				COALESCE(m.date, 0)
			FROM message m
			JOIN chat_message_join cmj ON cmj.message_id = m.ROWID
			JOIN chat c ON c.ROWID = cmj.chat_id
			LEFT JOIN handle h ON h.ROWID = m.handle_id
			WHERE c.guid = ? OR c.chat_identifier = ?
			ORDER BY m.ROWID DESC
			LIMIT ?
		`, strings.TrimSpace(chatID), strings.TrimSpace(chatID), scanLimit)
	} else {
		rows, qErr = db.QueryContext(ctx, `
			SELECT
				m.ROWID,
				COALESCE(m.guid, ''),
				COALESCE(c.guid, c.chat_identifier, ''),
				COALESCE(NULLIF(c.display_name, ''), c.chat_identifier, c.guid, ''),
				COALESCE(h.id, ''),
				COALESCE(m.is_from_me, 0),
				COALESCE(m.text, ''),
				m.attributedBody,
				COALESCE(m.date, 0)
			FROM message m
			JOIN chat_message_join cmj ON cmj.message_id = m.ROWID
			JOIN chat c ON c.ROWID = cmj.chat_id
			LEFT JOIN handle h ON h.ROWID = m.handle_id
			ORDER BY m.ROWID DESC
			LIMIT ?
		`, scanLimit)
	}
	if qErr != nil {
		return nil, fmt.Errorf("search iMessage messages: %w", qErr)
	}
	defer func() { _ = rows.Close() }()

	lowerQ := strings.ToLower(cleanQ)
	var out []IMessageMessage
	for rows.Next() {
		var (
			m         IMessageMessage
			isFromMe  int
			rawText   string
			attr      []byte
			appleDate int64
		)
		if sErr := rows.Scan(&m.RowID, &m.GUID, &m.ChatID, &m.ChatName, &m.Sender, &isFromMe, &rawText, &attr, &appleDate); sErr != nil {
			return nil, sErr
		}
		m.IsFromMe = isFromMe != 0
		m.Text = resolveIMessageText(rawText, attr)
		if m.Text == "" || !strings.Contains(strings.ToLower(m.Text), lowerQ) {
			continue
		}
		m.Timestamp = formatAppleTimestamp(appleDate)
		out = append(out, m)
		if len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

// SendMessage sends an iMessage (or SMS fallback chat) via AppleScript using argument-bound osascript.
func (c *IMessageClient) SendMessage(ctx context.Context, accountID, recipient, text string) (map[string]any, error) {
	if c.effectiveOS() != "darwin" {
		return nil, fmt.Errorf("iMessage sending is only supported on macOS (current host OS: %s)", c.effectiveOS())
	}
	cleanTarget := strings.TrimSpace(recipient)
	cleanText := strings.TrimSpace(text)
	if cleanTarget == "" {
		return nil, errors.New("recipient or chat_id is required")
	}
	if cleanText == "" {
		return nil, errors.New("text is required")
	}
	if c.ExecFn == nil && !detectMessagesApp() {
		return nil, errors.New("macOS Messages.app is not available on this host")
	}

	acct, err := c.resolveAccount(accountID)
	if err != nil {
		return nil, err
	}
	acctID := acct.ID

	// Pass target and message body strictly via argv so untrusted text is never interpolated into AppleScript.
	var script string
	if strings.Contains(cleanTarget, ";") {
		script = `on run argv
	set targetChat to item 1 of argv
	set msgText to item 2 of argv
	tell application "Messages"
		set targetRef to a reference to chat id targetChat
		send msgText to targetRef
	end tell
end run`
	} else {
		script = `on run argv
	set targetHandle to item 1 of argv
	set msgText to item 2 of argv
	tell application "Messages"
		set targetService to 1st account whose service type = iMessage
		set targetBuddy to participant targetHandle of targetService
		send msgText to targetBuddy
	end tell
end run`
	}

	_, stderr, err := c.execRunner()(ctx, "osascript", []string{"-e", script, "--", cleanTarget, cleanText}, nil)
	if err != nil {
		return nil, fmt.Errorf("osascript send iMessage failed: %s", cmp.Or(strings.TrimSpace(stderr), err.Error()))
	}
	return map[string]any{
		"sent":      true,
		"account":   acctID,
		"recipient": cleanTarget,
	}, nil
}

// StreamHandler serves /internal/stream/imessage as a Fleet-compatible SSE stream.
func (c *IMessageClient) StreamHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		initialCursor := cmp.Or(strings.TrimSpace(r.URL.Query().Get("cursor")), strings.TrimSpace(r.Header.Get("Last-Event-ID")))
		if initialCursor == "" {
			// Default to current tail on first connect so existing chat history is not replayed as new notifications.
			if tail, ok := c.currentTailRowID(r.Context()); ok {
				initialCursor = strconv.FormatInt(tail, 10)
			}
		}

		serveMessagingSSE(
			w,
			r,
			initialCursor,
			func(ctx context.Context, cursor string) ([]StreamEventRecord, string, error) {
				return c.fetchEventsAfter(ctx, cursor, 100)
			},
			func() (<-chan struct{}, func()) {
				return c.subscribeStream()
			},
		)
	})
}

func (c *IMessageClient) currentTailRowID(ctx context.Context) (int64, bool) {
	if c.effectiveOS() != "darwin" {
		return 0, false
	}
	_, db, err := c.resolveAccountAndDB(ctx, "")
	if err != nil {
		return 0, false
	}
	defer func() { _ = db.Close() }()
	var maxID int64
	if err := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(ROWID), 0) FROM message").Scan(&maxID); err != nil {
		return 0, false
	}
	return maxID, true
}

func (c *IMessageClient) fetchEventsAfter(ctx context.Context, cursor string, limit int) ([]StreamEventRecord, string, error) {
	if c.effectiveOS() != "darwin" {
		return nil, "", nil
	}
	if c.Store != nil && len(c.Store.List(ProviderIMessage)) == 0 {
		return nil, "", nil
	}
	afterID := int64(0)
	if cursor != "" {
		parsed, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || parsed < 0 {
			parsed = 0
		}
		afterID = parsed
	}
	acct, db, err := c.resolveAccountAndDB(ctx, "")
	if err != nil {
		return nil, "", nil
	}
	defer func() { _ = db.Close() }()

	ignoreSelf := strings.EqualFold(strings.TrimSpace(acct.Metadata["ignore_self"]), "true")
	rows, err := db.QueryContext(ctx, `
		SELECT
			m.ROWID,
			COALESCE(m.guid, ''),
			COALESCE(c.guid, c.chat_identifier, ''),
			COALESCE(NULLIF(c.display_name, ''), c.chat_identifier, c.guid, ''),
			COALESCE(c.service_name, 'iMessage'),
			COALESCE(c.style, 0),
			COALESCE(h.id, ''),
			COALESCE(m.is_from_me, 0),
			COALESCE(m.text, ''),
			m.attributedBody,
			COALESCE(m.thread_originator_guid, ''),
			COALESCE(m.associated_message_guid, ''),
			COALESCE(m.associated_message_type, 0),
			COALESCE(m.date, 0)
		FROM message m
		JOIN chat_message_join cmj ON cmj.message_id = m.ROWID
		JOIN chat c ON c.ROWID = cmj.chat_id
		LEFT JOIN handle h ON h.ROWID = m.handle_id
		WHERE m.ROWID > ?
		ORDER BY m.ROWID ASC
		LIMIT ?
	`, afterID, limit)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = rows.Close() }()

	var out []StreamEventRecord
	maxID := afterID
	for rows.Next() {
		var (
			rowID     int64
			guid      string
			chatID    string
			chatName  string
			service   string
			style     int
			sender    string
			isFromMe  int
			rawText   string
			attr      []byte
			threadID  string
			assocGUID string
			assocType int
			appleDate int64
		)
		if sErr := rows.Scan(
			&rowID, &guid, &chatID, &chatName, &service, &style, &sender,
			&isFromMe, &rawText, &attr, &threadID, &assocGUID, &assocType, &appleDate,
		); sErr != nil {
			return nil, "", sErr
		}
		if rowID > maxID {
			maxID = rowID
		}
		fromMe := isFromMe != 0
		if ignoreSelf && fromMe {
			continue
		}
		text := resolveIMessageText(rawText, attr)
		isGroup := style == 43 || strings.Contains(chatID, ";+;")
		actor := sender
		if fromMe {
			actor = "me"
		}
		tsStr := strconv.FormatInt(rowID, 10)
		createdAt := formatAppleTimestamp(appleDate)

		evType := "bigboi.imessage.message"
		signal := "message"
		if fromMe {
			signal = "self"
		}
		reaction := ""
		isResolution := false
		title := fmt.Sprintf("iMessage from %s", cmp.Or(actor, chatName, chatID))
		if fromMe {
			title = fmt.Sprintf("iMessage sent to %s", cmp.Or(chatName, chatID))
		}
		summary := truncatePreview(text, 240)

		if emoji, isRes, isTapback := mapIMessageTapback(assocType); isTapback {
			evType = "bigboi.imessage.reaction"
			signal = "reaction"
			reaction = emoji
			isResolution = fromMe && isRes
			title = fmt.Sprintf("iMessage reaction %s in %s", emoji, cmp.Or(chatName, chatID))
			if summary == "" {
				summary = fmt.Sprintf("%s reacted with %s", cmp.Or(actor, "someone"), emoji)
			}
		} else if text == "" {
			// Skip attachment-only or empty internal rows without text/reaction.
			continue
		}

		rootID := cmp.Or(strings.TrimSpace(threadID), strings.TrimSpace(assocGUID), tsStr)
		ev := FleetBusEvent{
			Type:      evType,
			Severity:  "info",
			Source:    "imessage:" + acct.ID,
			Actor:     actor,
			Subject:   fmt.Sprintf("imessage:%s:%s:%s", acct.ID, chatID, tsStr),
			DedupeKey: fmt.Sprintf("imessage:%s:%d", acct.ID, rowID),
			Title:     title,
			Summary:   summary,
			CreatedAt: createdAt,
			Payload: map[string]any{
				"visibility": "private",
				"account":    acct.ID,
				"service":    service,
				"row_id":     rowID,
				"guid":       guid,
				"text":       text,
				"conversation": map[string]any{
					"provider":      ProviderIMessage,
					"account":       acct.ID,
					"channel_id":    chatID,
					"channel_name":  cmp.Or(chatName, chatID),
					"channel_type":  boolChannelType(isGroup),
					"thread_id":     strings.TrimSpace(threadID),
					"root_id":       rootID,
					"message_id":    tsStr,
					"signal":        signal,
					"is_self":       fromMe,
					"is_dm":         !isGroup,
					"is_resolution": isResolution,
					"reaction":      reaction,
					"mute_scope":    fmt.Sprintf("imessage:%s:%s:*", acct.ID, chatID),
					"read_tool":     imessageReadToolName,
					"send_tool":     imessageSendToolName,
				},
			},
		}
		out = append(out, StreamEventRecord{Seq: rowID, Event: ev})
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	nextCursor := ""
	if maxID > afterID {
		nextCursor = strconv.FormatInt(maxID, 10)
	}
	return out, nextCursor, nil
}

func (c *IMessageClient) subscribeStream() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	c.subMu.Lock()
	id := c.nextSubID
	c.nextSubID++
	c.subs[id] = ch
	c.subMu.Unlock()

	c.ensureWatcherStarted()

	return ch, func() {
		c.subMu.Lock()
		delete(c.subs, id)
		c.subMu.Unlock()
		close(ch)
		c.releaseWatcher()
	}
}

func (c *IMessageClient) notifySubscribers() {
	c.subMu.Lock()
	for _, ch := range c.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	c.subMu.Unlock()
}

func (c *IMessageClient) ensureWatcherStarted() {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	c.watchCount++
	if c.watchStop != nil || c.effectiveOS() != "darwin" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.watchStop = cancel
	go c.runWatcherLoop(ctx)
}

func (c *IMessageClient) releaseWatcher() {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	if c.watchCount > 0 {
		c.watchCount--
	}
	if c.watchCount == 0 && c.watchStop != nil {
		c.watchStop()
		c.watchStop = nil
	}
}

func (c *IMessageClient) runWatcherLoop(ctx context.Context) {
	dbPath := c.resolveDBPath(nil)
	var watcher *fsnotify.Watcher
	if w, err := fsnotify.NewWatcher(); err == nil {
		if addErr := w.Add(filepath.Dir(dbPath)); addErr == nil {
			watcher = w
			defer func() { _ = watcher.Close() }()
		} else {
			_ = w.Close()
		}
	}

	pollTicker := time.NewTicker(2 * time.Second)
	defer pollTicker.Stop()

	baseName := filepath.Base(dbPath)
	walName := baseName + "-wal"
	var eventCh <-chan fsnotify.Event
	if watcher != nil {
		eventCh = watcher.Events
	}

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-eventCh:
			if !ok {
				eventCh = nil
				continue
			}
			name := filepath.Base(ev.Name)
			if name == baseName || name == walName {
				c.notifySubscribers()
			}
		case <-pollTicker.C:
			c.notifySubscribers()
		}
	}
}

// MCPHandler serves the Streamable HTTP MCP endpoint for big-boi-imessage (/mcp/imessage).
func (c *IMessageClient) MCPHandler() http.Handler {
	tools := []mcpToolDefinition{
		{
			Name:        "imessage_health",
			Description: "Check macOS iMessage capability, chat.db readability, Messages.app presence, and Full Disk Access status.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "imessage_list_accounts",
			Description: "List configured Big Boi iMessage accounts and host capability summary.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "imessage_list_chats",
			Description: "List recent iMessage / SMS chats from macOS Messages chat.db.",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account": map[string]any{"type": "string", "description": "Optional Big Boi account ID."},
					"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
		},
		{
			Name:        "imessage_read_messages",
			Description: "Read recent messages from an iMessage chat (supports Fleet conversation reconciliation).",
			Annotations: &mcpToolAnnotations{ReadOnlyHint: true},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account": map[string]any{"type": "string"},
					"channel": map[string]any{"type": "string", "description": "Chat GUID or identifier (alias for chat_id)."},
					"chat_id": map[string]any{"type": "string", "description": "Chat GUID or identifier."},
					"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				},
			},
		},
		{
			Name:        "imessage_search_messages",
			Description: "Search recent iMessage messages by keyword, optionally scoped to one chat.",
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
			Name:        "imessage_send_message",
			Description: "Send an iMessage to a phone number, email handle, or chat GUID via macOS Messages.app.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account":   map[string]any{"type": "string"},
					"recipient": map[string]any{"type": "string", "description": "Phone number, email address, or chat GUID."},
					"chat_id":   map[string]any{"type": "string", "description": "Alias for recipient when replying to a chat GUID."},
					"text":      map[string]any{"type": "string"},
				},
				"required": []string{"text"},
			},
		},
	}

	return newMCPHTTPHandler(imessageServerName, tools, func(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
		switch name {
		case "imessage_health":
			return marshalMCPText(c.HostStatus(ctx))
		case "imessage_list_accounts":
			return marshalMCPText(map[string]any{
				"hostStatus": c.HostStatus(ctx),
				"accounts":   c.Store.ListPublic(ProviderIMessage),
			})
		case "imessage_list_chats":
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
		case "imessage_read_messages":
			var args struct {
				Account string `json:"account"`
				Channel string `json:"channel"`
				ChatID  string `json:"chat_id"`
				Limit   int    `json:"limit"`
			}
			_ = json.Unmarshal(rawArgs, &args)
			snap, err := c.ReadMessages(ctx, args.Account, cmp.Or(args.ChatID, args.Channel), args.Limit)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(snap)
		case "imessage_search_messages":
			var args struct {
				Account string `json:"account"`
				Query   string `json:"query"`
				ChatID  string `json:"chat_id"`
				Limit   int    `json:"limit"`
			}
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
			msgs, err := c.SearchMessages(ctx, args.Account, args.Query, args.ChatID, args.Limit)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(map[string]any{"messages": msgs})
		case "imessage_send_message":
			var args struct {
				Account   string `json:"account"`
				Recipient string `json:"recipient"`
				ChatID    string `json:"chat_id"`
				Text      string `json:"text"`
			}
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
			res, err := c.SendMessage(ctx, args.Account, cmp.Or(args.Recipient, args.ChatID), args.Text)
			if err != nil {
				return err.Error(), true
			}
			return marshalMCPText(res)
		default:
			return "unknown tool: " + name, true
		}
	})
}

func resolveIMessageText(rawText string, attributedBody []byte) string {
	clean := strings.TrimSpace(rawText)
	if clean != "" {
		return clean
	}
	return extractAttributedBodyText(attributedBody)
}

// extractAttributedBodyText extracts the plain UTF-8 message string from macOS typedstream/NSKeyedArchiver attributedBody blobs.
func extractAttributedBodyText(blob []byte) string {
	if len(blob) == 0 {
		return ""
	}
	// Fast path for macOS typedstream NSAttributedString payloads: "...NSString...+<len><utf8>..."
	if nsIdx := bytes.Index(blob, []byte("NSString")); nsIdx >= 0 {
		searchEnd := min(len(blob), nsIdx+32)
		if plusRel := bytes.IndexByte(blob[nsIdx:searchEnd], '+'); plusRel >= 0 {
			lenIdx := nsIdx + plusRel + 1
			if lenIdx < len(blob) {
				var textLen, start int
				b := blob[lenIdx]
				switch {
				case b > 0 && b < 0x80:
					textLen = int(b)
					start = lenIdx + 1
				case b == 0x81 && lenIdx+3 <= len(blob):
					textLen = int(binary.LittleEndian.Uint16(blob[lenIdx+1 : lenIdx+3]))
					start = lenIdx + 3
				case b == 0x82 && lenIdx+5 <= len(blob):
					textLen = int(binary.LittleEndian.Uint32(blob[lenIdx+1 : lenIdx+5]))
					start = lenIdx + 5
				}
				if textLen > 0 && start > 0 && start+textLen <= len(blob) {
					cand := blob[start : start+textLen]
					if utf8.Valid(cand) {
						if trimmed := strings.TrimSpace(string(cand)); trimmed != "" {
							return trimmed
						}
					}
				}
			}
		}
	}

	// Fallback: find the longest printable UTF-8 run not matching Cocoa class metadata.
	best := ""
	i := 0
	for i < len(blob) {
		r, sz := utf8.DecodeRune(blob[i:])
		if r == utf8.RuneError && sz == 1 || (!unicode.IsPrint(r) && r != '\n' && r != '\t') {
			i += sz
			continue
		}
		j := i
		for j < len(blob) {
			rj, szj := utf8.DecodeRune(blob[j:])
			if rj == utf8.RuneError && szj == 1 || (!unicode.IsPrint(rj) && rj != '\n' && rj != '\t') {
				break
			}
			j += szj
		}
		seg := strings.TrimSpace(string(blob[i:j]))
		if len(seg) > len(best) && !isCocoaMetadataToken(seg) {
			best = seg
		}
		i = j
	}
	return best
}

func isCocoaMetadataToken(s string) bool {
	if s == "" {
		return true
	}
	for _, tok := range []string{
		"streamtyped",
		"NSAttributedString",
		"NSMutableAttributedString",
		"NSString",
		"NSMutableString",
		"NSDictionary",
		"NSObject",
		"NSNumber",
		"NSValue",
		"__kIM",
		"bplist",
	} {
		if strings.Contains(s, tok) {
			return true
		}
	}
	return false
}

func formatAppleTimestamp(raw int64) string {
	if raw <= 0 {
		return ""
	}
	// Modern macOS stores nanoseconds since 2001-01-01; older/mock DBs may store seconds.
	if raw > 1_000_000_000_000 {
		sec := raw / 1_000_000_000
		nsec := raw % 1_000_000_000
		return time.Unix(appleCoreDataEpochSec+sec, nsec).UTC().Format(time.RFC3339)
	}
	return time.Unix(appleCoreDataEpochSec+raw, 0).UTC().Format(time.RFC3339)
}

func mapIMessageTapback(assocType int) (emoji string, isResolution bool, ok bool) {
	base := assocType
	if base >= 3000 && base <= 3005 {
		base -= 1000
	}
	switch base {
	case 2000:
		return "heart", false, true
	case 2001:
		return "+1", true, true
	case 2002:
		return "-1", false, true
	case 2003:
		return "laughing", false, true
	case 2004:
		return "exclamation", false, true
	case 2005:
		return "question", false, true
	default:
		return "", false, false
	}
}

func boolChannelType(isGroup bool) string {
	if isGroup {
		return "group"
	}
	return "im"
}

func truncatePreview(s string, maxLen int) string {
	clean := strings.TrimSpace(s)
	if maxLen <= 0 || len(clean) <= maxLen {
		return clean
	}
	if maxLen <= 3 {
		return clean[:maxLen]
	}
	return clean[:maxLen-3] + "..."
}
