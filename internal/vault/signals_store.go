package vault

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Signal status constants.
const (
	SignalStatusBuffered  = "buffered"
	SignalStatusProcessed = "processed"
	SignalStatusIgnored   = "ignored"
)

// SignalRun status constants.
const (
	SignalRunStatusApplied = "applied"
	SignalRunStatusIgnored = "ignored"
	SignalRunStatusHandoff = "handoff"
	SignalRunStatusUndone  = "undone"
	SignalRunStatusError   = "error"
)

// PersonIdentity links a channel-specific handle/email/phone to a canonical PersonRecord.
type PersonIdentity struct {
	Channel     string  `json:"channel"`
	Identifier  string  `json:"identifier"`
	PersonID    string  `json:"personId"`
	DisplayName string  `json:"displayName,omitempty"`
	Confidence  float64 `json:"confidence"`
	CreatedAt   string  `json:"createdAt"`
}

// PersonRecord represents one resolved human contact in the second-brain identity graph.
type PersonRecord struct {
	ID              string           `json:"id"`
	CanonicalName   string           `json:"canonicalName"`
	Slug            string           `json:"slug"`
	NotePath        string           `json:"notePath,omitempty"`
	Company         string           `json:"company,omitempty"`
	Summary         string           `json:"summary,omitempty"`
	Channels        []string         `json:"channels,omitempty"`
	Identities      []PersonIdentity `json:"identities,omitempty"`
	TouchpointCount int              `json:"touchpointCount"`
	TwoWay          bool             `json:"twoWay"`
	KnownContact    bool             `json:"knownContact"`
	Muted           bool             `json:"muted"`
	LastContactAt   string           `json:"lastContactAt,omitempty"`
	CreatedAt       string           `json:"createdAt"`
	UpdatedAt       string           `json:"updatedAt"`
}

// SignalItem represents one buffered Fleet event waiting for or processed by batch distillation.
type SignalItem struct {
	ID             string `json:"id"`
	DedupeKey      string `json:"dedupeKey"`
	EventType      string `json:"eventType"`
	Source         string `json:"source"`
	Channel        string `json:"channel"`
	ActorID        string `json:"actorId,omitempty"`
	ActorName      string `json:"actorName,omitempty"`
	PersonID       string `json:"personId,omitempty"`
	Subject        string `json:"subject,omitempty"`
	ThreadKey      string `json:"threadKey,omitempty"`
	Summary        string `json:"summary,omitempty"`
	RawPayloadJSON string `json:"rawPayloadJson,omitempty"`
	IsOutbound     bool   `json:"isOutbound"`
	ClusterKey     string `json:"clusterKey"`
	Status         string `json:"status"`
	EventTS        string `json:"eventTs"`
	CreatedAt      string `json:"createdAt"`
}

// SignalCluster groups coalesced buffered signals for one conversation/person window.
type SignalCluster struct {
	ClusterKey string        `json:"clusterKey"`
	Channel    string        `json:"channel"`
	PersonID   string        `json:"personId,omitempty"`
	Person     *PersonRecord `json:"person,omitempty"`
	Signals    []SignalItem  `json:"signals"`
	LatestTS   string        `json:"latestTs"`
}

// SignalRun records the distilled outcome and undo ledger for one processed signal cluster.
type SignalRun struct {
	ID            string   `json:"id"`
	ClusterKey    string   `json:"clusterKey"`
	Status        string   `json:"status"`
	JevAction     string   `json:"jevAction,omitempty"`
	Confidence    float64  `json:"confidence"`
	JevJSON       string   `json:"jevJson,omitempty"`
	ExtractedJSON string   `json:"extractedJson,omitempty"`
	Summary       string   `json:"summary,omitempty"`
	Targets       []string `json:"targets,omitempty"`
	UndoJSON      string   `json:"undoJson,omitempty"`
	ErrorText     string   `json:"errorText,omitempty"`
	CreatedAt     string   `json:"createdAt"`
	UpdatedAt     string   `json:"updatedAt"`
}

// SignalsStats summarizes buffered signals, known people, and recent distillation runs.
type SignalsStats struct {
	BufferedSignals     int `json:"bufferedSignals"`
	ProcessedSignals    int `json:"processedSignals"`
	IgnoredSignals      int `json:"ignoredSignals"`
	PeopleCount         int `json:"peopleCount"`
	PromotedPeopleCount int `json:"promotedPeopleCount"`
	RunsCount           int `json:"runsCount"`
}

// SignalsStore persists buffered events, people, cross-channel identities, and undoable signal runs.
type SignalsStore struct {
	db *sql.DB
	mu sync.Mutex
}

// OpenSignalsStore opens or initializes the SQLite signals store at dbPath.
func OpenSignalsStore(dbPath string) (*SignalsStore, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create signals store dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open signals store sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
PRAGMA journal_mode=WAL;
PRAGMA busy_timeout=5000;
PRAGMA synchronous=NORMAL;
`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure signals store pragmas: %w", err)
	}
	if _, err := db.Exec(signalsSchemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init signals store schema: %w", err)
	}
	return &SignalsStore{db: db}, nil
}

const signalsSchemaSQL = `
CREATE TABLE IF NOT EXISTS people (
  id TEXT PRIMARY KEY,
  canonical_name TEXT NOT NULL,
  slug TEXT NOT NULL UNIQUE,
  note_path TEXT NOT NULL DEFAULT '',
  company TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL DEFAULT '',
  channels_json TEXT NOT NULL DEFAULT '[]',
  touchpoint_count INTEGER NOT NULL DEFAULT 0,
  two_way INTEGER NOT NULL DEFAULT 0,
  known_contact INTEGER NOT NULL DEFAULT 0,
  muted INTEGER NOT NULL DEFAULT 0,
  last_contact_at TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS person_identities (
  channel TEXT NOT NULL,
  identifier TEXT NOT NULL,
  person_id TEXT NOT NULL,
  display_name TEXT NOT NULL DEFAULT '',
  confidence REAL NOT NULL DEFAULT 1.0,
  created_at TEXT NOT NULL,
  PRIMARY KEY (channel, identifier)
);

CREATE INDEX IF NOT EXISTS idx_person_identities_person ON person_identities(person_id);

CREATE TABLE IF NOT EXISTS vault_signals (
  id TEXT PRIMARY KEY,
  dedupe_key TEXT NOT NULL UNIQUE,
  event_type TEXT NOT NULL,
  source TEXT NOT NULL DEFAULT '',
  channel TEXT NOT NULL,
  actor_id TEXT NOT NULL DEFAULT '',
  actor_name TEXT NOT NULL DEFAULT '',
  person_id TEXT NOT NULL DEFAULT '',
  subject TEXT NOT NULL DEFAULT '',
  thread_key TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL DEFAULT '',
  raw_payload_json TEXT NOT NULL DEFAULT '{}',
  is_outbound INTEGER NOT NULL DEFAULT 0,
  cluster_key TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'buffered',
  event_ts TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_vault_signals_status_cluster ON vault_signals(status, cluster_key, event_ts);

CREATE TABLE IF NOT EXISTS signal_runs (
  id TEXT PRIMARY KEY,
  cluster_key TEXT NOT NULL,
  status TEXT NOT NULL,
  jev_action TEXT NOT NULL DEFAULT '',
  confidence REAL NOT NULL DEFAULT 0,
  jev_json TEXT NOT NULL DEFAULT '',
  extracted_json TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL DEFAULT '',
  targets_json TEXT NOT NULL DEFAULT '[]',
  undo_json TEXT NOT NULL DEFAULT '',
  error_text TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_signal_runs_updated ON signal_runs(updated_at DESC);
`

// Close closes the underlying SQLite connection.
func (s *SignalsStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func newSignalUID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + "-" + hex.EncodeToString(b[:])
}

func slugifyPersonName(raw string) string {
	low := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range low {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case r == ' ' || r == '-' || r == '_' || r == '.':
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "contact-" + newSignalUID("p")
	}
	return out
}

func normalizeSignalChannel(ch string) string {
	return strings.ToLower(strings.TrimSpace(ch))
}

func normalizeSignalIdentifier(channel, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	ch := normalizeSignalChannel(channel)
	switch ch {
	case "imessage", "signal", "gmessages", "phone":
		// Preserve leading '+' if present and keep digits only for reliable E.164/10-digit matching.
		var b strings.Builder
		for i, r := range trimmed {
			if r == '+' && i == 0 {
				b.WriteRune(r)
			} else if r >= '0' && r <= '9' {
				b.WriteRune(r)
			}
		}
		digits := b.String()
		if digits != "" {
			if !strings.HasPrefix(digits, "+") && len(digits) == 10 {
				return "+1" + digits
			}
			if !strings.HasPrefix(digits, "+") && len(digits) == 11 && strings.HasPrefix(digits, "1") {
				return "+" + digits
			}
			return digits
		}
		return strings.ToLower(trimmed)
	case "email", "gmail", "gsuite", "calendar":
		return strings.ToLower(trimmed)
	case "github":
		return strings.ToLower(strings.TrimPrefix(trimmed, "@"))
	case "slack":
		return strings.TrimSpace(trimmed)
	default:
		return strings.ToLower(trimmed)
	}
}

// ResolveOrCreatePerson matches (channel, identifier) or canonical slug/name, updating touchpoints and channels.
func (s *SignalsStore) ResolveOrCreatePerson(
	ctx context.Context,
	channel string,
	identifier string,
	displayName string,
	isOutbound bool,
	knownContact bool,
	eventTS string,
) (PersonRecord, error) {
	if s == nil || s.db == nil {
		return PersonRecord{}, errors.New("signals store is closed")
	}
	ch := normalizeSignalChannel(channel)
	normID := normalizeSignalIdentifier(ch, identifier)
	cleanName := strings.TrimSpace(displayName)
	if cleanName == "" {
		cleanName = strings.TrimSpace(identifier)
	}
	if cleanName == "" {
		return PersonRecord{}, errors.New("identifier or displayName is required")
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(eventTS) == "" {
		eventTS = nowISO
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var personID string
	if ch != "" && normID != "" {
		err := s.db.QueryRowContext(ctx,
			`SELECT person_id FROM person_identities WHERE channel = ? AND identifier = ?`,
			ch, normID,
		).Scan(&personID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return PersonRecord{}, err
		}
	}

	// Cross-channel email/name fallback when exact (channel, identifier) has not been seen yet.
	if personID == "" && strings.Contains(normID, "@") {
		_ = s.db.QueryRowContext(ctx,
			`SELECT person_id FROM person_identities WHERE identifier = ? LIMIT 1`,
			normID,
		).Scan(&personID)
	}
	if personID == "" && cleanName != "" && !looksLikeRawPhoneOrID(cleanName) {
		slug := slugifyPersonName(cleanName)
		_ = s.db.QueryRowContext(ctx, `SELECT id FROM people WHERE slug = ? LIMIT 1`, slug).Scan(&personID)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PersonRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if personID == "" {
		personID = newSignalUID("per")
		baseSlug := slugifyPersonName(cleanName)
		slug := baseSlug
		for suffix := 2; suffix < 100; suffix++ {
			var existingID string
			qErr := tx.QueryRowContext(ctx, `SELECT id FROM people WHERE slug = ?`, slug).Scan(&existingID)
			if errors.Is(qErr, sql.ErrNoRows) {
				break
			}
			slug = fmt.Sprintf("%s-%d", baseSlug, suffix)
		}
		channelsJSON, _ := json.Marshal([]string{ch})
		twoWayInt := 0
		if isOutbound {
			twoWayInt = 1
		}
		knownInt := 0
		if knownContact {
			knownInt = 1
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO people(id, canonical_name, slug, note_path, company, summary, channels_json, touchpoint_count, two_way, known_contact, muted, last_contact_at, created_at, updated_at)
VALUES (?, ?, ?, '', '', '', ?, 1, ?, ?, 0, ?, ?, ?)`,
			personID, cleanName, slug, string(channelsJSON), twoWayInt, knownInt, eventTS, nowISO, nowISO,
		); err != nil {
			return PersonRecord{}, err
		}
	} else {
		var curName, channelsJSON, lastContact string
		var curCount, twoWay, knownInt int
		if err := tx.QueryRowContext(ctx,
			`SELECT canonical_name, channels_json, touchpoint_count, two_way, known_contact, last_contact_at FROM people WHERE id = ?`,
			personID,
		).Scan(&curName, &channelsJSON, &curCount, &twoWay, &knownInt, &lastContact); err != nil {
			return PersonRecord{}, err
		}
		var channels []string
		_ = json.Unmarshal([]byte(channelsJSON), &channels)
		if ch != "" && !containsFold(channels, ch) {
			channels = append(channels, ch)
		}
		nextChannelsJSON, _ := json.Marshal(channels)
		if isOutbound {
			twoWay = 1
		}
		if knownContact {
			knownInt = 1
		}
		// Upgrade raw identifier name to human-readable displayName when available.
		nextName := curName
		if looksLikeRawPhoneOrID(curName) && !looksLikeRawPhoneOrID(cleanName) {
			nextName = cleanName
		}
		nextLast := lastContact
		if eventTS > lastContact {
			nextLast = eventTS
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE people
SET canonical_name = ?, channels_json = ?, touchpoint_count = ?, two_way = ?, known_contact = ?, last_contact_at = ?, updated_at = ?
WHERE id = ?`,
			nextName, string(nextChannelsJSON), curCount+1, twoWay, knownInt, nextLast, nowISO, personID,
		); err != nil {
			return PersonRecord{}, err
		}
	}

	if ch != "" && normID != "" {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO person_identities(channel, identifier, person_id, display_name, confidence, created_at)
VALUES (?, ?, ?, ?, 1.0, ?)
ON CONFLICT(channel, identifier) DO UPDATE SET
  display_name = CASE WHEN excluded.display_name <> '' THEN excluded.display_name ELSE person_identities.display_name END`,
			ch, normID, personID, cleanName, nowISO,
		); err != nil {
			return PersonRecord{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return PersonRecord{}, err
	}
	return s.getPersonLocked(ctx, personID)
}

func looksLikeRawPhoneOrID(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return true
	}
	if strings.Contains(trimmed, "@") {
		return true
	}
	digits := 0
	for _, r := range trimmed {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	return digits >= 7 && digits >= len(trimmed)/2
}

func containsFold(items []string, target string) bool {
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item), strings.TrimSpace(target)) {
			return true
		}
	}
	return false
}

// SyncPersonFromFrontmatter registers identities parsed from a People markdown note into SQLite.
func (s *SignalsStore) SyncPersonFromFrontmatter(ctx context.Context, notePath string, fm PersonFrontmatter) error {
	if s == nil || s.db == nil || strings.TrimSpace(fm.CanonicalName) == "" {
		return nil
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)
	s.mu.Lock()
	defer s.mu.Unlock()

	var personID string
	_ = s.db.QueryRowContext(ctx, `SELECT id FROM people WHERE note_path = ? LIMIT 1`, notePath).Scan(&personID)
	if personID == "" {
		_ = s.db.QueryRowContext(ctx, `SELECT id FROM people WHERE slug = ? LIMIT 1`, slugifyPersonName(fm.CanonicalName)).Scan(&personID)
	}
	if personID == "" {
		for _, email := range fm.Emails {
			norm := normalizeSignalIdentifier("email", email)
			if norm == "" {
				continue
			}
			_ = s.db.QueryRowContext(ctx, `SELECT person_id FROM person_identities WHERE identifier = ? LIMIT 1`, norm).Scan(&personID)
			if personID != "" {
				break
			}
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if personID == "" {
		personID = newSignalUID("per")
		slug := slugifyPersonName(fm.CanonicalName)
		channelsJSON, _ := json.Marshal(fm.Channels)
		if _, err := tx.ExecContext(ctx, `
INSERT INTO people(id, canonical_name, slug, note_path, company, summary, channels_json, touchpoint_count, two_way, known_contact, muted, last_contact_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, '', ?, 1, 1, 1, 0, ?, ?, ?)
ON CONFLICT(slug) DO UPDATE SET
  canonical_name = excluded.canonical_name,
  note_path = excluded.note_path,
  company = CASE WHEN excluded.company <> '' THEN excluded.company ELSE people.company END,
  known_contact = 1,
  updated_at = excluded.updated_at`,
			personID, fm.CanonicalName, slug, notePath, fm.Company, string(channelsJSON), fm.LastContact, nowISO, nowISO,
		); err != nil {
			return err
		}
		_ = tx.QueryRowContext(ctx, `SELECT id FROM people WHERE slug = ?`, slug).Scan(&personID)
	} else {
		if _, err := tx.ExecContext(ctx, `
UPDATE people
SET canonical_name = ?,
    note_path = ?,
    company = CASE WHEN ? <> '' THEN ? ELSE company END,
    known_contact = 1,
    updated_at = ?
WHERE id = ?`,
			fm.CanonicalName, notePath, fm.Company, fm.Company, nowISO, personID,
		); err != nil {
			return err
		}
	}

	linkID := func(ch, raw string) {
		norm := normalizeSignalIdentifier(ch, raw)
		if norm == "" {
			return
		}
		_, _ = tx.ExecContext(ctx, `
INSERT INTO person_identities(channel, identifier, person_id, display_name, confidence, created_at)
VALUES (?, ?, ?, ?, 1.0, ?)
ON CONFLICT(channel, identifier) DO UPDATE SET
  person_id = excluded.person_id,
  display_name = excluded.display_name`,
			ch, norm, personID, fm.CanonicalName, nowISO,
		)
	}
	for _, em := range fm.Emails {
		linkID("gmail", em)
		linkID("calendar", em)
	}
	for _, ph := range fm.Phones {
		linkID("imessage", ph)
		linkID("signal", ph)
		linkID("gmessages", ph)
	}
	for ch, handle := range fm.Handles {
		linkID(ch, handle)
	}
	return tx.Commit()
}

// UpdatePersonVaultMeta updates a person's note path, company, or summary after rendering.
func (s *SignalsStore) UpdatePersonVaultMeta(ctx context.Context, personID, notePath, company, summary string) error {
	if s == nil || s.db == nil || strings.TrimSpace(personID) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `
UPDATE people
SET note_path = CASE WHEN ? <> '' THEN ? ELSE note_path END,
    company = CASE WHEN ? <> '' THEN ? ELSE company END,
    summary = CASE WHEN ? <> '' THEN ? ELSE summary END,
    updated_at = ?
WHERE id = ?`,
		notePath, notePath, company, company, summary, summary, time.Now().UTC().Format(time.RFC3339), personID,
	)
	return err
}

// InsertSignal stores a normalized event if its dedupeKey has not been seen before.
func (s *SignalsStore) InsertSignal(ctx context.Context, item SignalItem) (inserted bool, err error) {
	if s == nil || s.db == nil {
		return false, errors.New("signals store is closed")
	}
	if strings.TrimSpace(item.ID) == "" {
		item.ID = newSignalUID("sig")
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(item.CreatedAt) == "" {
		item.CreatedAt = nowISO
	}
	if strings.TrimSpace(item.EventTS) == "" {
		item.EventTS = nowISO
	}
	if strings.TrimSpace(item.Status) == "" {
		item.Status = SignalStatusBuffered
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.ExecContext(ctx, `
INSERT OR IGNORE INTO vault_signals(
  id, dedupe_key, event_type, source, channel, actor_id, actor_name, person_id,
  subject, thread_key, summary, raw_payload_json, is_outbound, cluster_key, status, event_ts, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.DedupeKey, item.EventType, item.Source, item.Channel,
		item.ActorID, item.ActorName, item.PersonID, item.Subject, item.ThreadKey,
		item.Summary, item.RawPayloadJSON, boolToInt(item.IsOutbound),
		item.ClusterKey, item.Status, item.EventTS, item.CreatedAt,
	)
	if err != nil {
		return false, err
	}
	rowsAffected, _ := res.RowsAffected()
	return rowsAffected > 0, nil
}

// ListDueClusters returns buffered signal clusters grouped by cluster_key.
func (s *SignalsStore) ListDueClusters(ctx context.Context, limit int) ([]SignalCluster, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.QueryContext(ctx, `
SELECT id, dedupe_key, event_type, source, channel, actor_id, actor_name, person_id,
       subject, thread_key, summary, raw_payload_json, is_outbound, cluster_key, status, event_ts, created_at
FROM vault_signals
WHERE status = ?
ORDER BY event_ts ASC`, SignalStatusBuffered)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	byKey := make(map[string]*SignalCluster)
	var keys []string
	for rows.Next() {
		var sig SignalItem
		var outInt int
		if sErr := rows.Scan(
			&sig.ID, &sig.DedupeKey, &sig.EventType, &sig.Source, &sig.Channel,
			&sig.ActorID, &sig.ActorName, &sig.PersonID, &sig.Subject, &sig.ThreadKey,
			&sig.Summary, &sig.RawPayloadJSON, &outInt, &sig.ClusterKey, &sig.Status, &sig.EventTS, &sig.CreatedAt,
		); sErr != nil {
			return nil, sErr
		}
		sig.IsOutbound = outInt == 1
		c := byKey[sig.ClusterKey]
		if c == nil {
			if len(keys) >= limit {
				continue
			}
			c = &SignalCluster{
				ClusterKey: sig.ClusterKey,
				Channel:    sig.Channel,
				PersonID:   sig.PersonID,
			}
			byKey[sig.ClusterKey] = c
			keys = append(keys, sig.ClusterKey)
		}
		if c.PersonID == "" && sig.PersonID != "" {
			c.PersonID = sig.PersonID
		}
		if sig.EventTS > c.LatestTS {
			c.LatestTS = sig.EventTS
		}
		c.Signals = append(c.Signals, sig)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]SignalCluster, 0, len(keys))
	for _, k := range keys {
		c := byKey[k]
		if c.PersonID != "" {
			if p, pErr := s.getPersonLocked(ctx, c.PersonID); pErr == nil {
				c.Person = &p
			}
		}
		out = append(out, *c)
	}
	return out, nil
}

// MarkClusterStatus updates status for all buffered signals matching clusterKey.
func (s *SignalsStore) MarkClusterStatus(ctx context.Context, clusterKey, status string) error {
	if s == nil || s.db == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx,
		`UPDATE vault_signals SET status = ? WHERE cluster_key = ? AND status = ?`,
		status, clusterKey, SignalStatusBuffered,
	)
	return err
}

// GetPerson returns one PersonRecord with its linked identities.
func (s *SignalsStore) GetPerson(ctx context.Context, id string) (PersonRecord, error) {
	if s == nil || s.db == nil {
		return PersonRecord{}, errors.New("signals store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getPersonLocked(ctx, id)
}

func (s *SignalsStore) getPersonLocked(ctx context.Context, id string) (PersonRecord, error) {
	var p PersonRecord
	var channelsJSON string
	var twoWay, known, muted int
	err := s.db.QueryRowContext(ctx, `
SELECT id, canonical_name, slug, note_path, company, summary, channels_json,
       touchpoint_count, two_way, known_contact, muted, last_contact_at, created_at, updated_at
FROM people WHERE id = ?`, id,
	).Scan(
		&p.ID, &p.CanonicalName, &p.Slug, &p.NotePath, &p.Company, &p.Summary, &channelsJSON,
		&p.TouchpointCount, &twoWay, &known, &muted, &p.LastContactAt, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return PersonRecord{}, err
	}
	_ = json.Unmarshal([]byte(channelsJSON), &p.Channels)
	p.TwoWay = twoWay == 1
	p.KnownContact = known == 1
	p.Muted = muted == 1

	rows, err := s.db.QueryContext(ctx, `
SELECT channel, identifier, person_id, display_name, confidence, created_at
FROM person_identities WHERE person_id = ? ORDER BY channel, identifier`, id)
	if err != nil {
		return p, nil
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var ident PersonIdentity
		if sErr := rows.Scan(&ident.Channel, &ident.Identifier, &ident.PersonID, &ident.DisplayName, &ident.Confidence, &ident.CreatedAt); sErr == nil {
			p.Identities = append(p.Identities, ident)
		}
	}
	return p, nil
}

// ListPeople lists resolved contacts sorted by most recent contact.
func (s *SignalsStore) ListPeople(ctx context.Context, query string, limit int) ([]PersonRecord, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	q := strings.ToLower(strings.TrimSpace(query))
	rows, err := s.db.QueryContext(ctx, `
SELECT id FROM people ORDER BY last_contact_at DESC, touchpoint_count DESC, canonical_name ASC`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if sErr := rows.Scan(&id); sErr == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()

	out := make([]PersonRecord, 0, min(len(ids), limit))
	for _, id := range ids {
		p, pErr := s.getPersonLocked(ctx, id)
		if pErr != nil {
			continue
		}
		if q != "" && !personMatchesQuery(p, q) {
			continue
		}
		out = append(out, p)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func personMatchesQuery(p PersonRecord, q string) bool {
	if strings.Contains(strings.ToLower(p.CanonicalName), q) ||
		strings.Contains(strings.ToLower(p.Company), q) ||
		strings.Contains(strings.ToLower(p.Summary), q) {
		return true
	}
	for _, ident := range p.Identities {
		if strings.Contains(strings.ToLower(ident.Identifier), q) ||
			strings.Contains(strings.ToLower(ident.DisplayName), q) {
			return true
		}
	}
	return false
}

// SetPersonMuted updates the muted flag on a person record.
func (s *SignalsStore) SetPersonMuted(ctx context.Context, personID string, muted bool) (PersonRecord, error) {
	if s == nil || s.db == nil {
		return PersonRecord{}, errors.New("signals store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.ExecContext(ctx,
		`UPDATE people SET muted = ?, updated_at = ? WHERE id = ?`,
		boolToInt(muted), time.Now().UTC().Format(time.RFC3339), personID,
	)
	if err != nil {
		return PersonRecord{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return PersonRecord{}, sql.ErrNoRows
	}
	return s.getPersonLocked(ctx, personID)
}

// MergePeople merges mergeID into keepID, moving all identities and signal references onto keepID.
func (s *SignalsStore) MergePeople(ctx context.Context, keepID, mergeID string) (PersonRecord, error) {
	if s == nil || s.db == nil {
		return PersonRecord{}, errors.New("signals store is closed")
	}
	keepID = strings.TrimSpace(keepID)
	mergeID = strings.TrimSpace(mergeID)
	if keepID == "" || mergeID == "" || keepID == mergeID {
		return PersonRecord{}, errors.New("distinct keepId and mergeId are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	keep, err := s.getPersonLocked(ctx, keepID)
	if err != nil {
		return PersonRecord{}, err
	}
	merge, err := s.getPersonLocked(ctx, mergeID)
	if err != nil {
		return PersonRecord{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PersonRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `UPDATE person_identities SET person_id = ? WHERE person_id = ?`, keepID, mergeID); err != nil {
		return PersonRecord{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE vault_signals SET person_id = ? WHERE person_id = ?`, keepID, mergeID); err != nil {
		return PersonRecord{}, err
	}

	channels := append([]string(nil), keep.Channels...)
	for _, ch := range merge.Channels {
		if !containsFold(channels, ch) {
			channels = append(channels, ch)
		}
	}
	sort.Strings(channels)
	channelsJSON, _ := json.Marshal(channels)
	lastContact := keep.LastContactAt
	if merge.LastContactAt > lastContact {
		lastContact = merge.LastContactAt
	}
	company := keep.Company
	if company == "" {
		company = merge.Company
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, `
UPDATE people
SET company = ?,
    channels_json = ?,
    touchpoint_count = ?,
    two_way = ?,
    known_contact = ?,
    last_contact_at = ?,
    updated_at = ?
WHERE id = ?`,
		company, string(channelsJSON), keep.TouchpointCount+merge.TouchpointCount,
		boolToInt(keep.TwoWay || merge.TwoWay), boolToInt(keep.KnownContact || merge.KnownContact),
		lastContact, nowISO, keepID,
	); err != nil {
		return PersonRecord{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM people WHERE id = ?`, mergeID); err != nil {
		return PersonRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return PersonRecord{}, err
	}
	return s.getPersonLocked(ctx, keepID)
}

// SaveRun inserts or updates a SignalRun record.
func (s *SignalsStore) SaveRun(ctx context.Context, run SignalRun) (SignalRun, error) {
	if s == nil || s.db == nil {
		return SignalRun{}, errors.New("signals store is closed")
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(run.ID) == "" {
		run.ID = newSignalUID("srun")
	}
	if strings.TrimSpace(run.CreatedAt) == "" {
		run.CreatedAt = nowISO
	}
	run.UpdatedAt = nowISO
	targetsJSON, _ := json.Marshal(run.Targets)

	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `
INSERT INTO signal_runs(
  id, cluster_key, status, jev_action, confidence, jev_json, extracted_json,
  summary, targets_json, undo_json, error_text, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  status = excluded.status,
  jev_action = excluded.jev_action,
  confidence = excluded.confidence,
  jev_json = excluded.jev_json,
  extracted_json = excluded.extracted_json,
  summary = excluded.summary,
  targets_json = excluded.targets_json,
  undo_json = excluded.undo_json,
  error_text = excluded.error_text,
  updated_at = excluded.updated_at`,
		run.ID, run.ClusterKey, run.Status, run.JevAction, run.Confidence,
		run.JevJSON, run.ExtractedJSON, run.Summary, string(targetsJSON),
		run.UndoJSON, run.ErrorText, run.CreatedAt, run.UpdatedAt,
	)
	return run, err
}

// GetRun returns one SignalRun by ID.
func (s *SignalsStore) GetRun(ctx context.Context, id string) (SignalRun, error) {
	if s == nil || s.db == nil {
		return SignalRun{}, errors.New("signals store is closed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var run SignalRun
	var targetsJSON string
	err := s.db.QueryRowContext(ctx, `
SELECT id, cluster_key, status, jev_action, confidence, jev_json, extracted_json,
       summary, targets_json, undo_json, error_text, created_at, updated_at
FROM signal_runs WHERE id = ?`, id,
	).Scan(
		&run.ID, &run.ClusterKey, &run.Status, &run.JevAction, &run.Confidence,
		&run.JevJSON, &run.ExtractedJSON, &run.Summary, &targetsJSON,
		&run.UndoJSON, &run.ErrorText, &run.CreatedAt, &run.UpdatedAt,
	)
	if err != nil {
		return SignalRun{}, err
	}
	_ = json.Unmarshal([]byte(targetsJSON), &run.Targets)
	return run, nil
}

// ListRuns returns recent SignalRuns ordered by updated_at descending.
func (s *SignalsStore) ListRuns(ctx context.Context, status string, limit int) ([]SignalRun, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var (
		rows *sql.Rows
		err  error
	)
	st := strings.TrimSpace(status)
	if st != "" && st != "all" {
		rows, err = s.db.QueryContext(ctx, `
SELECT id, cluster_key, status, jev_action, confidence, jev_json, extracted_json,
       summary, targets_json, undo_json, error_text, created_at, updated_at
FROM signal_runs WHERE status = ? ORDER BY updated_at DESC LIMIT ?`, st, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
SELECT id, cluster_key, status, jev_action, confidence, jev_json, extracted_json,
       summary, targets_json, undo_json, error_text, created_at, updated_at
FROM signal_runs ORDER BY updated_at DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []SignalRun
	for rows.Next() {
		var run SignalRun
		var targetsJSON string
		if sErr := rows.Scan(
			&run.ID, &run.ClusterKey, &run.Status, &run.JevAction, &run.Confidence,
			&run.JevJSON, &run.ExtractedJSON, &run.Summary, &targetsJSON,
			&run.UndoJSON, &run.ErrorText, &run.CreatedAt, &run.UpdatedAt,
		); sErr != nil {
			return nil, sErr
		}
		_ = json.Unmarshal([]byte(targetsJSON), &run.Targets)
		out = append(out, run)
	}
	return out, rows.Err()
}

// Stats returns aggregate counts across vault_signals, people, and signal_runs.
func (s *SignalsStore) Stats(ctx context.Context) (SignalsStats, error) {
	var st SignalsStats
	if s == nil || s.db == nil {
		return st, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM vault_signals WHERE status = ?`, SignalStatusBuffered).Scan(&st.BufferedSignals)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM vault_signals WHERE status = ?`, SignalStatusProcessed).Scan(&st.ProcessedSignals)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM vault_signals WHERE status = ?`, SignalStatusIgnored).Scan(&st.IgnoredSignals)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM people`).Scan(&st.PeopleCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM people WHERE note_path <> ''`).Scan(&st.PromotedPeopleCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM signal_runs`).Scan(&st.RunsCount)
	return st, nil
}
