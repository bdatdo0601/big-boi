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
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // Register pure-Go SQLite driver for Signal local history and SSE backlog.
)

// SignalChat represents one Signal conversation (DM or group).
type SignalChat struct {
	Account         string `json:"account"`
	ChatID          string `json:"chatId"`
	DisplayName     string `json:"displayName,omitempty"`
	IsGroup         bool   `json:"isGroup"`
	LastMessageAt   string `json:"lastMessageAt,omitempty"`
	LastMessageText string `json:"lastMessageText,omitempty"`
}

// SignalMessage represents one stored Signal message, reaction, or deletion record.
type SignalMessage struct {
	ID            int64  `json:"id,omitempty"`
	Account       string `json:"account"`
	ChatID        string `json:"chatId"`
	ChatName      string `json:"chatName,omitempty"`
	Sender        string `json:"sender"`
	IsFromMe      bool   `json:"isFromMe"`
	IsGroup       bool   `json:"isGroup"`
	TimestampMs   int64  `json:"timestampMs"`
	Timestamp     string `json:"timestamp"`
	Text          string `json:"text"`
	ReactionEmoji string `json:"reactionEmoji,omitempty"`
	TargetTsMs    int64  `json:"targetTimestampMs,omitempty"`
	Deleted       bool   `json:"deleted,omitempty"`
}

// SignalHistoryStore persists Signal chats, messages, and Fleet SSE stream events in SQLite.
type SignalHistoryStore struct {
	db     *sql.DB
	subMu  sync.Mutex
	subs   map[uint64]chan struct{}
	nextID uint64
}

// OpenSignalHistoryStore opens (and migrates) the SQLite store at dbPath.
func OpenSignalHistoryStore(dbPath string) (*SignalHistoryStore, error) {
	clean := strings.TrimSpace(dbPath)
	if clean == "" {
		return nil, errors.New("signal history db path is required")
	}
	if clean != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(clean), 0o700); err != nil {
			return nil, fmt.Errorf("create signal db dir: %w", err)
		}
	}
	dsn := clean
	if clean != ":memory:" {
		dsn = clean + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open signal sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	schema := `
CREATE TABLE IF NOT EXISTS signal_chats (
	account TEXT NOT NULL,
	chat_id TEXT NOT NULL,
	display_name TEXT NOT NULL DEFAULT '',
	is_group INTEGER NOT NULL DEFAULT 0,
	last_ts TEXT NOT NULL DEFAULT '',
	last_text TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (account, chat_id)
);
CREATE TABLE IF NOT EXISTS signal_messages (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	account TEXT NOT NULL,
	chat_id TEXT NOT NULL,
	chat_name TEXT NOT NULL DEFAULT '',
	sender TEXT NOT NULL DEFAULT '',
	is_from_me INTEGER NOT NULL DEFAULT 0,
	is_group INTEGER NOT NULL DEFAULT 0,
	ts_ms INTEGER NOT NULL DEFAULT 0,
	ts_str TEXT NOT NULL DEFAULT '',
	text TEXT NOT NULL DEFAULT '',
	reaction_emoji TEXT NOT NULL DEFAULT '',
	target_ts_ms INTEGER NOT NULL DEFAULT 0,
	deleted INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL DEFAULT '',
	UNIQUE (account, chat_id, sender, ts_ms, text, reaction_emoji, deleted)
);
CREATE INDEX IF NOT EXISTS idx_signal_messages_chat ON signal_messages (account, chat_id, ts_ms DESC, id DESC);
CREATE TABLE IF NOT EXISTS signal_events (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	dedupe_key TEXT NOT NULL UNIQUE,
	event_json TEXT NOT NULL,
	created_at TEXT NOT NULL DEFAULT ''
);
`
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate signal sqlite schema: %w", err)
	}
	return &SignalHistoryStore{
		db:   db,
		subs: make(map[uint64]chan struct{}),
	}, nil
}

// Close closes the underlying SQLite connection.
func (s *SignalHistoryStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// UpsertChat creates or updates metadata for one Signal conversation.
func (s *SignalHistoryStore) UpsertChat(ctx context.Context, ch SignalChat) error {
	if s == nil || s.db == nil {
		return errors.New("signal history store is closed")
	}
	acct := cmp.Or(strings.TrimSpace(ch.Account), "default")
	chatID := strings.TrimSpace(ch.ChatID)
	if chatID == "" {
		return errors.New("chat_id is required")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO signal_chats (account, chat_id, display_name, is_group, last_ts, last_text, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account, chat_id) DO UPDATE SET
			display_name = CASE WHEN excluded.display_name != '' THEN excluded.display_name ELSE signal_chats.display_name END,
			is_group = CASE WHEN excluded.is_group != 0 THEN 1 ELSE signal_chats.is_group END,
			last_ts = CASE WHEN excluded.last_ts != '' THEN excluded.last_ts ELSE signal_chats.last_ts END,
			last_text = CASE WHEN excluded.last_text != '' THEN excluded.last_text ELSE signal_chats.last_text END,
			updated_at = excluded.updated_at
	`, acct, chatID, strings.TrimSpace(ch.DisplayName), boolToInt(ch.IsGroup), strings.TrimSpace(ch.LastMessageAt), strings.TrimSpace(ch.LastMessageText), now)
	return err
}

// InsertMessage records one Signal message/reaction/deletion and updates its parent chat summary.
func (s *SignalHistoryStore) InsertMessage(ctx context.Context, msg SignalMessage) error {
	if s == nil || s.db == nil {
		return errors.New("signal history store is closed")
	}
	acct := cmp.Or(strings.TrimSpace(msg.Account), "default")
	chatID := strings.TrimSpace(msg.ChatID)
	if chatID == "" {
		return errors.New("chat_id is required")
	}
	tsMs := msg.TimestampMs
	if tsMs <= 0 {
		tsMs = time.Now().UTC().UnixMilli()
	}
	tsStr := cmp.Or(strings.TrimSpace(msg.Timestamp), time.UnixMilli(tsMs).UTC().Format(time.RFC3339))
	now := time.Now().UTC().Format(time.RFC3339)

	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO signal_messages (
			account, chat_id, chat_name, sender, is_from_me, is_group,
			ts_ms, ts_str, text, reaction_emoji, target_ts_ms, deleted, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, acct, chatID, strings.TrimSpace(msg.ChatName), strings.TrimSpace(msg.Sender),
		boolToInt(msg.IsFromMe), boolToInt(msg.IsGroup), tsMs, tsStr,
		strings.TrimSpace(msg.Text), strings.TrimSpace(msg.ReactionEmoji),
		msg.TargetTsMs, boolToInt(msg.Deleted), now)
	if err != nil {
		return err
	}
	preview := strings.TrimSpace(msg.Text)
	if preview == "" && msg.ReactionEmoji != "" {
		preview = fmt.Sprintf("[reaction: %s]", msg.ReactionEmoji)
	}
	if msg.Deleted {
		preview = "[message deleted]"
	}
	return s.UpsertChat(ctx, SignalChat{
		Account:         acct,
		ChatID:          chatID,
		DisplayName:     cmp.Or(strings.TrimSpace(msg.ChatName), chatID),
		IsGroup:         msg.IsGroup,
		LastMessageAt:   tsStr,
		LastMessageText: truncatePreview(preview, 160),
	})
}

// ListChats returns recent chats for account (or across all accounts when empty).
func (s *SignalHistoryStore) ListChats(ctx context.Context, account string, limit int) ([]SignalChat, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("signal history store is closed")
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
			SELECT account, chat_id, display_name, is_group, last_ts, last_text
			FROM signal_chats
			WHERE account = ?
			ORDER BY last_ts DESC, updated_at DESC
			LIMIT ?
		`, cleanAcct, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT account, chat_id, display_name, is_group, last_ts, last_text
			FROM signal_chats
			ORDER BY last_ts DESC, updated_at DESC
			LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []SignalChat
	for rows.Next() {
		var (
			ch      SignalChat
			isGroup int
		)
		if sErr := rows.Scan(&ch.Account, &ch.ChatID, &ch.DisplayName, &isGroup, &ch.LastMessageAt, &ch.LastMessageText); sErr != nil {
			return nil, sErr
		}
		ch.IsGroup = isGroup != 0
		out = append(out, ch)
	}
	return out, rows.Err()
}

// ReadMessages returns chronological message history for one Signal chat as ConversationReadSnapshot.
func (s *SignalHistoryStore) ReadMessages(ctx context.Context, account, chatID string, limit int) (ConversationReadSnapshot, error) {
	if s == nil || s.db == nil {
		return ConversationReadSnapshot{}, errors.New("signal history store is closed")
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
			SELECT account, chat_id, chat_name, sender, is_from_me, ts_ms, text, reaction_emoji, deleted
			FROM signal_messages
			WHERE account = ? AND chat_id = ?
			ORDER BY ts_ms DESC, id DESC
			LIMIT ?
		`, cleanAcct, cleanChat, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT account, chat_id, chat_name, sender, is_from_me, ts_ms, text, reaction_emoji, deleted
			FROM signal_messages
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
		account  string
		chatID   string
		chatName string
		sender   string
		isFromMe bool
		tsMs     int64
		text     string
		reaction string
		deleted  bool
	}
	var collected []rowItem
	for rows.Next() {
		var (
			it      rowItem
			fromMe  int
			deleted int
		)
		if sErr := rows.Scan(&it.account, &it.chatID, &it.chatName, &it.sender, &fromMe, &it.tsMs, &it.text, &it.reaction, &deleted); sErr != nil {
			return ConversationReadSnapshot{}, sErr
		}
		it.isFromMe = fromMe != 0
		it.deleted = deleted != 0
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
		sender := it.sender
		if it.isFromMe {
			sender = "me"
		}
		txt := it.text
		if txt == "" && it.reaction != "" {
			txt = fmt.Sprintf("[reaction: %s]", it.reaction)
		}
		if it.deleted {
			txt = "[message deleted]"
		}
		msgs = append(msgs, ConversationReadMessage{
			ChannelID:   it.chatID,
			ChannelName: it.chatName,
			User:        sender,
			AuthorName:  sender,
			TS:          strconv.FormatInt(it.tsMs, 10),
			Text:        txt,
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

// SearchMessages searches stored Signal messages by substring.
func (s *SignalHistoryStore) SearchMessages(ctx context.Context, account, query, chatID string, limit int) ([]SignalMessage, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("signal history store is closed")
	}
	cleanQ := strings.TrimSpace(query)
	if cleanQ == "" {
		return nil, errors.New("query is required")
	}
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	likePattern := "%" + escapeSQLiteLike(cleanQ) + "%"
	var (
		clauses []string
		args    []any
	)
	clauses = append(clauses, "text LIKE ? ESCAPE '\\'")
	args = append(args, likePattern)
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
		SELECT id, account, chat_id, chat_name, sender, is_from_me, is_group, ts_ms, ts_str, text, reaction_emoji, target_ts_ms, deleted
		FROM signal_messages
		WHERE %s
		ORDER BY ts_ms DESC, id DESC
		LIMIT ?
	`, strings.Join(clauses, " AND "))
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []SignalMessage
	for rows.Next() {
		var (
			m                SignalMessage
			fromMe, isGrp, d int
		)
		if sErr := rows.Scan(
			&m.ID, &m.Account, &m.ChatID, &m.ChatName, &m.Sender,
			&fromMe, &isGrp, &m.TimestampMs, &m.Timestamp,
			&m.Text, &m.ReactionEmoji, &m.TargetTsMs, &d,
		); sErr != nil {
			return nil, sErr
		}
		m.IsFromMe = fromMe != 0
		m.IsGroup = isGrp != 0
		m.Deleted = d != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// AppendEvent persists a FleetBusEvent into the SSE backlog and wakes subscribers.
func (s *SignalHistoryStore) AppendEvent(ctx context.Context, ev FleetBusEvent) (int64, bool, error) {
	if s == nil || s.db == nil {
		return 0, false, errors.New("signal history store is closed")
	}
	if strings.TrimSpace(ev.CreatedAt) == "" {
		ev.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	dedupe := strings.TrimSpace(ev.DedupeKey)
	if dedupe == "" {
		dedupe = fmt.Sprintf("signal:%s:%d", ev.Type, time.Now().UTC().UnixNano())
		ev.DedupeKey = dedupe
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return 0, false, err
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO signal_events (dedupe_key, event_json, created_at)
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

// ListEventsAfter returns SSE backlog records strictly after afterSeq.
func (s *SignalHistoryStore) ListEventsAfter(ctx context.Context, afterSeq int64, limit int) ([]StreamEventRecord, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT seq, event_json
		FROM signal_events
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

// SubscribeEvents registers an SSE wakeup channel.
func (s *SignalHistoryStore) SubscribeEvents() (<-chan struct{}, func()) {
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

func (s *SignalHistoryStore) notifySubscribers() {
	s.subMu.Lock()
	for _, ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	s.subMu.Unlock()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func escapeSQLiteLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
