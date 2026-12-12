package integrations

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // Register pure-Go SQLite driver for Google Messages local history and SSE backlog.
)

// GMessagesParticipant summarizes one participant in a Google Messages conversation.
type GMessagesParticipant struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Number string `json:"number,omitempty"`
	IsMe   bool   `json:"isMe,omitempty"`
}

// GMessagesChat represents one Google Messages conversation (SMS, MMS, or RCS).
type GMessagesChat struct {
	Account           string                 `json:"account"`
	ChatID            string                 `json:"chatId"`
	DisplayName       string                 `json:"displayName,omitempty"`
	IsGroup           bool                   `json:"isGroup"`
	ConvType          string                 `json:"convType,omitempty"`
	DefaultOutgoingID string                 `json:"defaultOutgoingId,omitempty"`
	LastMessageAt     string                 `json:"lastMessageAt,omitempty"`
	LastMessageText   string                 `json:"lastMessageText,omitempty"`
	Participants      []GMessagesParticipant `json:"participants,omitempty"`
}

// GMessagesReaction records an emoji reaction aggregate on a Google Messages message.
type GMessagesReaction struct {
	Emoji        string   `json:"emoji"`
	Participants []string `json:"participants,omitempty"`
	Count        int      `json:"count"`
}

// GMessagesMessage represents one stored Google Messages message record.
type GMessagesMessage struct {
	ID          int64               `json:"id,omitempty"`
	Account     string              `json:"account"`
	ChatID      string              `json:"chatId"`
	ChatName    string              `json:"chatName,omitempty"`
	MessageID   string              `json:"messageId"`
	SenderID    string              `json:"senderId,omitempty"`
	SenderName  string              `json:"senderName,omitempty"`
	IsFromMe    bool                `json:"isFromMe"`
	IsGroup     bool                `json:"isGroup"`
	MsgType     string              `json:"msgType,omitempty"`
	TimestampMs int64               `json:"timestampMs"`
	Timestamp   string              `json:"timestamp"`
	Text        string              `json:"text"`
	Reactions   []GMessagesReaction `json:"reactions,omitempty"`
	Deleted     bool                `json:"deleted,omitempty"`
}

// GMessagesStoreStats reports row counts stored for an account or across all accounts.
type GMessagesStoreStats struct {
	ChatCount    int64 `json:"chatCount"`
	MessageCount int64 `json:"messageCount"`
	EventCount   int64 `json:"eventCount"`
}

// GMessagesHistoryStore persists Google Messages chats, messages, and Fleet SSE events in SQLite.
type GMessagesHistoryStore struct {
	db     *sql.DB
	subMu  sync.Mutex
	subs   map[uint64]chan struct{}
	nextID uint64
}

// OpenGMessagesHistoryStore opens (and migrates) the Google Messages SQLite store at dbPath.
func OpenGMessagesHistoryStore(dbPath string) (*GMessagesHistoryStore, error) {
	clean := strings.TrimSpace(dbPath)
	if clean == "" {
		return nil, errors.New("gmessages history db path is required")
	}
	if clean != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(clean), 0o700); err != nil {
			return nil, fmt.Errorf("create gmessages db dir: %w", err)
		}
	}
	dsn := clean
	if clean != ":memory:" {
		dsn = clean + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open gmessages sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	schema := `
CREATE TABLE IF NOT EXISTS gmessages_chats (
	account TEXT NOT NULL,
	chat_id TEXT NOT NULL,
	display_name TEXT NOT NULL DEFAULT '',
	is_group INTEGER NOT NULL DEFAULT 0,
	conv_type TEXT NOT NULL DEFAULT '',
	default_outgoing_id TEXT NOT NULL DEFAULT '',
	last_ts TEXT NOT NULL DEFAULT '',
	last_text TEXT NOT NULL DEFAULT '',
	participants_json TEXT NOT NULL DEFAULT '[]',
	updated_at TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (account, chat_id)
);
CREATE TABLE IF NOT EXISTS gmessages_messages (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	account TEXT NOT NULL,
	chat_id TEXT NOT NULL,
	chat_name TEXT NOT NULL DEFAULT '',
	message_id TEXT NOT NULL,
	sender_id TEXT NOT NULL DEFAULT '',
	sender_name TEXT NOT NULL DEFAULT '',
	is_from_me INTEGER NOT NULL DEFAULT 0,
	is_group INTEGER NOT NULL DEFAULT 0,
	msg_type TEXT NOT NULL DEFAULT '',
	ts_ms INTEGER NOT NULL DEFAULT 0,
	ts_str TEXT NOT NULL DEFAULT '',
	text TEXT NOT NULL DEFAULT '',
	reactions_json TEXT NOT NULL DEFAULT '[]',
	deleted INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL DEFAULT '',
	UNIQUE (account, chat_id, message_id)
);
CREATE INDEX IF NOT EXISTS idx_gmessages_messages_chat ON gmessages_messages (account, chat_id, ts_ms DESC, id DESC);
CREATE TABLE IF NOT EXISTS gmessages_events (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	dedupe_key TEXT NOT NULL UNIQUE,
	event_json TEXT NOT NULL,
	created_at TEXT NOT NULL DEFAULT ''
);
`
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate gmessages sqlite schema: %w", err)
	}
	return &GMessagesHistoryStore{
		db:   db,
		subs: make(map[uint64]chan struct{}),
	}, nil
}

// Close closes the underlying SQLite connection.
func (s *GMessagesHistoryStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// UpsertChat creates or updates metadata for one Google Messages conversation.
func (s *GMessagesHistoryStore) UpsertChat(ctx context.Context, ch GMessagesChat) error {
	if s == nil || s.db == nil {
		return errors.New("gmessages history store is closed")
	}
	acct := cmp.Or(strings.TrimSpace(ch.Account), "default")
	chatID := strings.TrimSpace(ch.ChatID)
	if chatID == "" {
		return errors.New("chat_id is required")
	}
	partJSON := "[]"
	if len(ch.Participants) > 0 {
		if encoded, err := json.Marshal(ch.Participants); err == nil {
			partJSON = string(encoded)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO gmessages_chats (
			account, chat_id, display_name, is_group, conv_type,
			default_outgoing_id, last_ts, last_text, participants_json, updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account, chat_id) DO UPDATE SET
			display_name = CASE WHEN excluded.display_name != '' THEN excluded.display_name ELSE gmessages_chats.display_name END,
			is_group = CASE WHEN excluded.is_group != 0 THEN 1 ELSE gmessages_chats.is_group END,
			conv_type = CASE WHEN excluded.conv_type != '' THEN excluded.conv_type ELSE gmessages_chats.conv_type END,
			default_outgoing_id = CASE WHEN excluded.default_outgoing_id != '' THEN excluded.default_outgoing_id ELSE gmessages_chats.default_outgoing_id END,
			last_ts = CASE WHEN excluded.last_ts != '' THEN excluded.last_ts ELSE gmessages_chats.last_ts END,
			last_text = CASE WHEN excluded.last_text != '' THEN excluded.last_text ELSE gmessages_chats.last_text END,
			participants_json = CASE WHEN excluded.participants_json != '[]' THEN excluded.participants_json ELSE gmessages_chats.participants_json END,
			updated_at = excluded.updated_at
	`, acct, chatID, strings.TrimSpace(ch.DisplayName), boolToInt(ch.IsGroup),
		strings.TrimSpace(ch.ConvType), strings.TrimSpace(ch.DefaultOutgoingID),
		strings.TrimSpace(ch.LastMessageAt), strings.TrimSpace(ch.LastMessageText),
		partJSON, now)
	return err
}

// GetChat retrieves one stored Google Messages conversation.
func (s *GMessagesHistoryStore) GetChat(ctx context.Context, account, chatID string) (GMessagesChat, bool, error) {
	if s == nil || s.db == nil {
		return GMessagesChat{}, false, errors.New("gmessages history store is closed")
	}
	cleanChat := strings.TrimSpace(chatID)
	if cleanChat == "" {
		return GMessagesChat{}, false, errors.New("chat_id is required")
	}
	cleanAcct := strings.TrimSpace(account)
	var row *sql.Row
	if cleanAcct != "" {
		row = s.db.QueryRowContext(ctx, `
			SELECT account, chat_id, display_name, is_group, conv_type, default_outgoing_id, last_ts, last_text, participants_json
			FROM gmessages_chats
			WHERE account = ? AND chat_id = ?
			LIMIT 1
		`, cleanAcct, cleanChat)
	} else {
		row = s.db.QueryRowContext(ctx, `
			SELECT account, chat_id, display_name, is_group, conv_type, default_outgoing_id, last_ts, last_text, participants_json
			FROM gmessages_chats
			WHERE chat_id = ?
			ORDER BY updated_at DESC
			LIMIT 1
		`, cleanChat)
	}
	var (
		ch       GMessagesChat
		isGroup  int
		partJSON string
	)
	err := row.Scan(
		&ch.Account, &ch.ChatID, &ch.DisplayName, &isGroup, &ch.ConvType,
		&ch.DefaultOutgoingID, &ch.LastMessageAt, &ch.LastMessageText, &partJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return GMessagesChat{}, false, nil
	}
	if err != nil {
		return GMessagesChat{}, false, err
	}
	ch.IsGroup = isGroup != 0
	if partJSON != "" && partJSON != "[]" {
		_ = json.Unmarshal([]byte(partJSON), &ch.Participants)
	}
	return ch, true, nil
}

// UpsertMessage inserts or updates one Google Messages message record and refreshes its parent chat summary.
func (s *GMessagesHistoryStore) UpsertMessage(ctx context.Context, msg GMessagesMessage) error {
	if s == nil || s.db == nil {
		return errors.New("gmessages history store is closed")
	}
	acct := cmp.Or(strings.TrimSpace(msg.Account), "default")
	chatID := strings.TrimSpace(msg.ChatID)
	if chatID == "" {
		return errors.New("chat_id is required")
	}
	msgID := strings.TrimSpace(msg.MessageID)
	if msgID == "" {
		return errors.New("message_id is required")
	}
	tsMs := msg.TimestampMs
	if tsMs <= 0 {
		tsMs = time.Now().UTC().UnixMilli()
	}
	tsStr := cmp.Or(strings.TrimSpace(msg.Timestamp), time.UnixMilli(tsMs).UTC().Format(time.RFC3339))
	reactJSON := "[]"
	if len(msg.Reactions) > 0 {
		if encoded, err := json.Marshal(msg.Reactions); err == nil {
			reactJSON = string(encoded)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO gmessages_messages (
			account, chat_id, chat_name, message_id, sender_id, sender_name,
			is_from_me, is_group, msg_type, ts_ms, ts_str, text, reactions_json, deleted, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account, chat_id, message_id) DO UPDATE SET
			chat_name = CASE WHEN excluded.chat_name != '' THEN excluded.chat_name ELSE gmessages_messages.chat_name END,
			sender_id = CASE WHEN excluded.sender_id != '' THEN excluded.sender_id ELSE gmessages_messages.sender_id END,
			sender_name = CASE WHEN excluded.sender_name != '' THEN excluded.sender_name ELSE gmessages_messages.sender_name END,
			is_from_me = CASE WHEN excluded.is_from_me != 0 THEN 1 ELSE gmessages_messages.is_from_me END,
			is_group = CASE WHEN excluded.is_group != 0 THEN 1 ELSE gmessages_messages.is_group END,
			msg_type = CASE WHEN excluded.msg_type != '' THEN excluded.msg_type ELSE gmessages_messages.msg_type END,
			ts_ms = CASE WHEN excluded.ts_ms > gmessages_messages.ts_ms THEN excluded.ts_ms ELSE gmessages_messages.ts_ms END,
			ts_str = CASE WHEN excluded.ts_ms > gmessages_messages.ts_ms AND excluded.ts_str != '' THEN excluded.ts_str ELSE gmessages_messages.ts_str END,
			text = CASE WHEN excluded.text != '' THEN excluded.text ELSE gmessages_messages.text END,
			reactions_json = CASE WHEN excluded.reactions_json != '[]' OR excluded.deleted != 0 THEN excluded.reactions_json ELSE gmessages_messages.reactions_json END,
			deleted = CASE WHEN excluded.deleted != 0 THEN 1 ELSE gmessages_messages.deleted END
	`, acct, chatID, strings.TrimSpace(msg.ChatName), msgID,
		strings.TrimSpace(msg.SenderID), strings.TrimSpace(msg.SenderName),
		boolToInt(msg.IsFromMe), boolToInt(msg.IsGroup), strings.TrimSpace(msg.MsgType),
		tsMs, tsStr, strings.TrimSpace(msg.Text), reactJSON, boolToInt(msg.Deleted), now)
	if err != nil {
		return err
	}

	preview := strings.TrimSpace(msg.Text)
	if msg.Deleted {
		preview = "[message deleted]"
	} else if preview == "" && len(msg.Reactions) > 0 {
		preview = fmt.Sprintf("[reaction: %s]", msg.Reactions[0].Emoji)
	}
	return s.UpsertChat(ctx, GMessagesChat{
		Account:         acct,
		ChatID:          chatID,
		DisplayName:     cmp.Or(strings.TrimSpace(msg.ChatName), chatID),
		IsGroup:         msg.IsGroup,
		LastMessageAt:   tsStr,
		LastMessageText: truncatePreview(preview, 160),
	})
}

// ListChats returns recent Google Messages chats for account (or across all accounts when empty).
func (s *GMessagesHistoryStore) ListChats(ctx context.Context, account string, limit int) ([]GMessagesChat, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("gmessages history store is closed")
	}
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	cleanAcct := strings.TrimSpace(account)
	var (
		rows *sql.Rows
		err  error
	)
	if cleanAcct != "" {
		rows, err = s.db.QueryContext(ctx, `
			SELECT account, chat_id, display_name, is_group, conv_type, default_outgoing_id, last_ts, last_text, participants_json
			FROM gmessages_chats
			WHERE account = ?
			ORDER BY last_ts DESC, updated_at DESC
			LIMIT ?
		`, cleanAcct, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT account, chat_id, display_name, is_group, conv_type, default_outgoing_id, last_ts, last_text, participants_json
			FROM gmessages_chats
			ORDER BY last_ts DESC, updated_at DESC
			LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []GMessagesChat
	for rows.Next() {
		var (
			ch       GMessagesChat
			isGroup  int
			partJSON string
		)
		if sErr := rows.Scan(
			&ch.Account, &ch.ChatID, &ch.DisplayName, &isGroup, &ch.ConvType,
			&ch.DefaultOutgoingID, &ch.LastMessageAt, &ch.LastMessageText, &partJSON,
		); sErr != nil {
			return nil, sErr
		}
		ch.IsGroup = isGroup != 0
		if partJSON != "" && partJSON != "[]" {
			_ = json.Unmarshal([]byte(partJSON), &ch.Participants)
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

// ReadMessages returns chronological message history for one Google Messages chat as ConversationReadSnapshot.
func (s *GMessagesHistoryStore) ReadMessages(ctx context.Context, account, chatID string, limit int) (ConversationReadSnapshot, error) {
	if s == nil || s.db == nil {
		return ConversationReadSnapshot{}, errors.New("gmessages history store is closed")
	}
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	cleanChat := strings.TrimSpace(chatID)
	if cleanChat == "" {
		return ConversationReadSnapshot{}, errors.New("chat_id (or channel) is required")
	}
	cleanAcct := strings.TrimSpace(account)
	var (
		rows *sql.Rows
		err  error
	)
	if cleanAcct != "" {
		rows, err = s.db.QueryContext(ctx, `
			SELECT account, chat_id, chat_name, message_id, sender_id, sender_name, is_from_me, ts_ms, text, reactions_json, deleted
			FROM gmessages_messages
			WHERE account = ? AND chat_id = ?
			ORDER BY ts_ms DESC, id DESC
			LIMIT ?
		`, cleanAcct, cleanChat, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT account, chat_id, chat_name, message_id, sender_id, sender_name, is_from_me, ts_ms, text, reactions_json, deleted
			FROM gmessages_messages
			WHERE chat_id = ?
			ORDER BY ts_ms DESC, id DESC
			LIMIT ?
		`, cleanChat, limit)
	}
	if err != nil {
		return ConversationReadSnapshot{}, err
	}
	defer func() { _ = rows.Close() }()

	type rowItem struct {
		account   string
		chatID    string
		chatName  string
		msgID     string
		senderID  string
		senderNm  string
		isFromMe  bool
		tsMs      int64
		text      string
		reactions []GMessagesReaction
		deleted   bool
	}
	var collected []rowItem
	for rows.Next() {
		var (
			it        rowItem
			fromMe    int
			reactJSON string
			deleted   int
		)
		if sErr := rows.Scan(
			&it.account, &it.chatID, &it.chatName, &it.msgID, &it.senderID,
			&it.senderNm, &fromMe, &it.tsMs, &it.text, &reactJSON, &deleted,
		); sErr != nil {
			return ConversationReadSnapshot{}, sErr
		}
		it.isFromMe = fromMe != 0
		it.deleted = deleted != 0
		if reactJSON != "" && reactJSON != "[]" {
			_ = json.Unmarshal([]byte(reactJSON), &it.reactions)
		}
		collected = append(collected, it)
	}
	if err := rows.Err(); err != nil {
		return ConversationReadSnapshot{}, err
	}

	msgs := make([]ConversationReadMessage, 0, len(collected))
	chName := ""
	resolvedAcct := cmp.Or(cleanAcct, "default")
	for i := len(collected) - 1; i >= 0; i-- {
		it := collected[i]
		if chName == "" && it.chatName != "" {
			chName = it.chatName
		}
		if cleanAcct == "" && it.account != "" {
			resolvedAcct = it.account
		}
		user := cmp.Or(it.senderID, it.senderNm)
		author := cmp.Or(it.senderNm, it.senderID)
		if it.isFromMe {
			user = "me"
			author = "me"
		}
		txt := it.text
		if it.deleted {
			txt = "[message deleted]"
		}
		var readReacts []ConversationReadReaction
		for _, r := range it.reactions {
			if strings.TrimSpace(r.Emoji) == "" {
				continue
			}
			readReacts = append(readReacts, ConversationReadReaction{
				Name:  r.Emoji,
				Count: max(r.Count, len(r.Participants)),
				Users: r.Participants,
			})
		}
		msgs = append(msgs, ConversationReadMessage{
			ChannelID:   it.chatID,
			ChannelName: it.chatName,
			User:        user,
			AuthorName:  author,
			TS:          cmp.Or(it.msgID, fmt.Sprintf("%d", it.tsMs)),
			Text:        txt,
			Reactions:   readReacts,
		})
	}
	return ConversationReadSnapshot{
		Account:     resolvedAcct,
		ChannelID:   cleanChat,
		ChannelName: cmp.Or(chName, cleanChat),
		Mode:        "channel",
		Messages:    msgs,
	}, nil
}

// SearchMessages searches stored Google Messages messages by substring.
func (s *GMessagesHistoryStore) SearchMessages(ctx context.Context, account, query, chatID string, limit int) ([]GMessagesMessage, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("gmessages history store is closed")
	}
	cleanQ := strings.TrimSpace(query)
	if cleanQ == "" {
		return nil, errors.New("query is required")
	}
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	likePattern := "%" + escapeSQLiteLike(cleanQ) + "%"
	clauses := []string{"text LIKE ? ESCAPE '\\'"}
	args := []any{likePattern}
	if cleanAcct := strings.TrimSpace(account); cleanAcct != "" {
		clauses = append(clauses, "account = ?")
		args = append(args, cleanAcct)
	}
	if cleanChat := strings.TrimSpace(chatID); cleanChat != "" {
		clauses = append(clauses, "chat_id = ?")
		args = append(args, cleanChat)
	}
	args = append(args, limit)
	q := fmt.Sprintf(`
		SELECT id, account, chat_id, chat_name, message_id, sender_id, sender_name, is_from_me, is_group, msg_type, ts_ms, ts_str, text, reactions_json, deleted
		FROM gmessages_messages
		WHERE %s
		ORDER BY ts_ms DESC, id DESC
		LIMIT ?
	`, strings.Join(clauses, " AND "))
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []GMessagesMessage
	for rows.Next() {
		var (
			m                GMessagesMessage
			fromMe, isGrp, d int
			reactJSON        string
		)
		if sErr := rows.Scan(
			&m.ID, &m.Account, &m.ChatID, &m.ChatName, &m.MessageID,
			&m.SenderID, &m.SenderName, &fromMe, &isGrp, &m.MsgType,
			&m.TimestampMs, &m.Timestamp, &m.Text, &reactJSON, &d,
		); sErr != nil {
			return nil, sErr
		}
		m.IsFromMe = fromMe != 0
		m.IsGroup = isGrp != 0
		m.Deleted = d != 0
		if reactJSON != "" && reactJSON != "[]" {
			_ = json.Unmarshal([]byte(reactJSON), &m.Reactions)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AppendEvent persists a FleetBusEvent into the Google Messages SSE backlog and wakes subscribers.
func (s *GMessagesHistoryStore) AppendEvent(ctx context.Context, ev FleetBusEvent) (int64, bool, error) {
	if s == nil || s.db == nil {
		return 0, false, errors.New("gmessages history store is closed")
	}
	if strings.TrimSpace(ev.CreatedAt) == "" {
		ev.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	dedupe := strings.TrimSpace(ev.DedupeKey)
	if dedupe == "" {
		dedupe = fmt.Sprintf("gmessages:%s:%d", ev.Type, time.Now().UTC().UnixNano())
		ev.DedupeKey = dedupe
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return 0, false, err
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO gmessages_events (dedupe_key, event_json, created_at)
		VALUES (?, ?, ?)
	`, dedupe, string(raw), time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, false, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return 0, false, nil
	}
	seq, _ := res.LastInsertId()
	s.notifySubscribers()
	return seq, true, nil
}

// EventsAfter returns SSE backlog records strictly after afterSeq.
func (s *GMessagesHistoryStore) EventsAfter(ctx context.Context, afterSeq int64, limit int) ([]StreamEventRecord, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT seq, event_json
		FROM gmessages_events
		WHERE seq > ?
		ORDER BY seq ASC
		LIMIT ?
	`, afterSeq, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []StreamEventRecord
	for rows.Next() {
		var (
			seq     int64
			rawJSON string
			ev      FleetBusEvent
		)
		if sErr := rows.Scan(&seq, &rawJSON); sErr != nil {
			return nil, sErr
		}
		if uErr := json.Unmarshal([]byte(rawJSON), &ev); uErr != nil {
			continue
		}
		out = append(out, StreamEventRecord{Seq: seq, Event: ev})
	}
	return out, rows.Err()
}

// Subscribe registers an SSE wakeup channel.
func (s *GMessagesHistoryStore) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	s.subMu.Lock()
	id := s.nextID
	s.nextID++
	s.subs[id] = ch
	s.subMu.Unlock()
	return ch, func() {
		s.subMu.Lock()
		delete(s.subs, id)
		s.subMu.Unlock()
		close(ch)
	}
}

// Stats returns persisted chat, message, and event counts for account (or all accounts when empty).
func (s *GMessagesHistoryStore) Stats(ctx context.Context, account string) (GMessagesStoreStats, error) {
	if s == nil || s.db == nil {
		return GMessagesStoreStats{}, errors.New("gmessages history store is closed")
	}
	var st GMessagesStoreStats
	cleanAcct := strings.TrimSpace(account)
	if cleanAcct != "" {
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gmessages_chats WHERE account = ?`, cleanAcct).Scan(&st.ChatCount); err != nil {
			return st, err
		}
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gmessages_messages WHERE account = ?`, cleanAcct).Scan(&st.MessageCount); err != nil {
			return st, err
		}
	} else {
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gmessages_chats`).Scan(&st.ChatCount); err != nil {
			return st, err
		}
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gmessages_messages`).Scan(&st.MessageCount); err != nil {
			return st, err
		}
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gmessages_events`).Scan(&st.EventCount); err != nil {
		return st, err
	}
	return st, nil
}

func (s *GMessagesHistoryStore) notifySubscribers() {
	s.subMu.Lock()
	for _, ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	s.subMu.Unlock()
}
