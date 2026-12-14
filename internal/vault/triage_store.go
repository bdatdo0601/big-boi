package vault

import (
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

	_ "modernc.org/sqlite"
)

// Triage status constants for inbox triage runs.
const (
	TriageStatusPendingReview      = "pending_review"
	TriageStatusApplied            = "applied"
	TriageStatusEscalated          = "escalated"
	TriageStatusUndone             = "undone"
	TriageStatusDismissed          = "dismissed"
	TriageStatusResolvedExternally = "resolved_externally"
	TriageStatusError              = "error"
)

// TriageBusEvent matches Fleet's internal/events.Event JSON contract (fleet.event.v1) for SSE stream ingestion.
type TriageBusEvent struct {
	SchemaVersion string         `json:"schema_version,omitempty"`
	Type          string         `json:"type"`
	Kind          string         `json:"kind,omitempty"`
	Severity      string         `json:"severity,omitempty"`
	Source        string         `json:"source,omitempty"`
	Actor         string         `json:"actor,omitempty"`
	Subject       string         `json:"subject,omitempty"`
	ChannelHint   string         `json:"channel_hint,omitempty"`
	DedupeKey     string         `json:"dedupe_key,omitempty"`
	Title         string         `json:"title,omitempty"`
	Summary       string         `json:"summary,omitempty"`
	Tags          []string       `json:"tags,omitempty"`
	Visibility    string         `json:"visibility,omitempty"`
	OccurredAt    string         `json:"occurred_at,omitempty"`
	Payload       map[string]any `json:"payload,omitempty"`
	CreatedAt     string         `json:"created_at,omitempty"`
}

// TriageStreamRecord pairs a monotonic SSE cursor ID with a TriageBusEvent.
type TriageStreamRecord struct {
	Seq   int64
	Event TriageBusEvent
}

// InboxQueueItem tracks a debounced file waiting in the per-file quiet queue.
type InboxQueueItem struct {
	SourcePath string `json:"sourcePath"`
	MtimeNs    int64  `json:"mtimeNs"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	IsAudio    bool   `json:"isAudio"`
	FastTrack  bool   `json:"fastTrack"`
	SettleAt   int64  `json:"settleAt"`
	UpdatedAt  string `json:"updatedAt"`
}

// TriageRun represents one processed or pending Inbox triage item.
type TriageRun struct {
	ID             string  `json:"id"`
	SourcePath     string  `json:"sourcePath"`
	SourceSHA256   string  `json:"sourceSha256"`
	Status         string  `json:"status"`
	Route          string  `json:"route,omitempty"`
	ActionMode     string  `json:"actionMode,omitempty"`
	Confidence     float64 `json:"confidence"`
	Reason         string  `json:"reason,omitempty"`
	JevJSON        string  `json:"jevJson,omitempty"`
	ExtractedJSON  string  `json:"extractedJson,omitempty"`
	TargetPath     string  `json:"targetPath,omitempty"`
	TargetMode     string  `json:"targetMode,omitempty"`
	PreviewContent string  `json:"previewContent,omitempty"`
	ArchivePath    string  `json:"archivePath,omitempty"`
	UndoJSON       string  `json:"undoJson,omitempty"`
	ErrorText      string  `json:"errorText,omitempty"`
	CreatedAt      string  `json:"createdAt"`
	UpdatedAt      string  `json:"updatedAt"`
}

// TriageUndoOp captures one reversible vault mutation inside a bundle or interactive closeout.
type TriageUndoOp struct {
	Op              string `json:"op"` // "create_note" | "append_lines" | "append_section"
	TargetPath      string `json:"targetPath"`
	TargetExisted   bool   `json:"targetExisted,omitempty"`
	AppendedBlock   string `json:"appendedBlock,omitempty"`
	InsertedContent string `json:"insertedContent,omitempty"`
	PreviousContent string `json:"previousContent,omitempty"`
}

// TriageUndoRecord captures the information required to undo an applied triage run.
type TriageUndoRecord struct {
	Kind           string         `json:"kind"` // "created_file" | "appended_lines" | "reference" | "moved_file" | "bundle" | "complete"
	SourcePath     string         `json:"sourcePath"`
	ArchivePath    string         `json:"archivePath,omitempty"`
	TargetPath     string         `json:"targetPath,omitempty"`
	TargetExisted  bool           `json:"targetExisted,omitempty"`
	AppendedBlock  string         `json:"appendedBlock,omitempty"`
	ReferenceID    string         `json:"referenceId,omitempty"`
	ArchivedAsset  string         `json:"archivedAsset,omitempty"`
	OriginalTarget string         `json:"originalTarget,omitempty"`
	Operations     []TriageUndoOp `json:"operations,omitempty"`
}

// TriageStore persists the per-file debounce queue, triage runs, processed hashes, and Fleet SSE events.
type TriageStore struct {
	db *sql.DB
	mu sync.Mutex
}

// OpenTriageStore opens or initializes the SQLite triage store at dbPath.
func OpenTriageStore(dbPath string) (*TriageStore, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create triage store dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open triage store sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
PRAGMA journal_mode=WAL;
PRAGMA busy_timeout=5000;
PRAGMA synchronous=NORMAL;
`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure triage store pragmas: %w", err)
	}
	if _, err := db.Exec(triageSchemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init triage store schema: %w", err)
	}
	return &TriageStore{db: db}, nil
}

const triageSchemaSQL = `
CREATE TABLE IF NOT EXISTS inbox_queue (
  source_path TEXT PRIMARY KEY,
  mtime_ns INTEGER NOT NULL,
  size INTEGER NOT NULL,
  sha256 TEXT NOT NULL,
  is_audio INTEGER NOT NULL DEFAULT 0,
  fast_track INTEGER NOT NULL DEFAULT 0,
  settle_at INTEGER NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS inbox_triage_runs (
  id TEXT PRIMARY KEY,
  source_path TEXT NOT NULL,
  source_sha256 TEXT NOT NULL,
  status TEXT NOT NULL,
  route TEXT NOT NULL DEFAULT '',
  action_mode TEXT NOT NULL DEFAULT '',
  confidence REAL NOT NULL DEFAULT 0,
  reason TEXT NOT NULL DEFAULT '',
  jev_json TEXT NOT NULL DEFAULT '',
  extracted_json TEXT NOT NULL DEFAULT '',
  target_path TEXT NOT NULL DEFAULT '',
  target_mode TEXT NOT NULL DEFAULT '',
  preview_content TEXT NOT NULL DEFAULT '',
  archive_path TEXT NOT NULL DEFAULT '',
  undo_json TEXT NOT NULL DEFAULT '',
  error_text TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_inbox_triage_runs_status ON inbox_triage_runs(status, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_inbox_triage_runs_source ON inbox_triage_runs(source_path, updated_at DESC);

CREATE TABLE IF NOT EXISTS inbox_processed_hashes (
  sha256 TEXT PRIMARY KEY,
  run_id TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS inbox_stream_events (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  event_json TEXT NOT NULL,
  created_at TEXT NOT NULL
);
`

// Close closes the underlying SQLite connection.
func (s *TriageStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// EnqueueOrTouch upserts a file into the quiet debounce queue.
func (s *TriageStore) EnqueueOrTouch(ctx context.Context, item InboxQueueItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	nowISO := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(item.UpdatedAt) == "" {
		item.UpdatedAt = nowISO
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO inbox_queue(source_path, mtime_ns, size, sha256, is_audio, fast_track, settle_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(source_path) DO UPDATE SET
  mtime_ns = excluded.mtime_ns,
  size = excluded.size,
  sha256 = excluded.sha256,
  is_audio = excluded.is_audio,
  fast_track = excluded.fast_track,
  settle_at = excluded.settle_at,
  updated_at = excluded.updated_at
`, item.SourcePath, item.MtimeNs, item.Size, item.SHA256, boolToInt(item.IsAudio), boolToInt(item.FastTrack), item.SettleAt, item.UpdatedAt)
	return err
}

// ListDueQueue returns queued items whose settle_at <= nowUnix.
func (s *TriageStore) ListDueQueue(ctx context.Context, nowUnix int64, limit int) ([]InboxQueueItem, error) {
	if limit <= 0 {
		limit = 20
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `
SELECT source_path, mtime_ns, size, sha256, is_audio, fast_track, settle_at, updated_at
FROM inbox_queue
WHERE settle_at <= ?
ORDER BY settle_at ASC, source_path ASC
LIMIT ?
`, nowUnix, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []InboxQueueItem
	for rows.Next() {
		var it InboxQueueItem
		var isAudio, fastTrack int
		if err := rows.Scan(&it.SourcePath, &it.MtimeNs, &it.Size, &it.SHA256, &isAudio, &fastTrack, &it.SettleAt, &it.UpdatedAt); err != nil {
			return nil, err
		}
		it.IsAudio = isAudio != 0
		it.FastTrack = fastTrack != 0
		out = append(out, it)
	}
	return out, rows.Err()
}

// QueueCount returns the number of files currently waiting in the debounce queue.
func (s *TriageStore) QueueCount(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbox_queue`).Scan(&count)
	return count, err
}

// DeleteQueue removes a file from the debounce queue.
func (s *TriageStore) DeleteQueue(ctx context.Context, sourcePath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM inbox_queue WHERE source_path = ?`, sourcePath)
	return err
}

// CreateRun inserts a new triage run record.
func (s *TriageStore) CreateRun(ctx context.Context, run TriageRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	nowISO := time.Now().UTC().Format(time.RFC3339)
	if run.CreatedAt == "" {
		run.CreatedAt = nowISO
	}
	if run.UpdatedAt == "" {
		run.UpdatedAt = nowISO
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO inbox_triage_runs(
  id, source_path, source_sha256, status, route, action_mode, confidence, reason,
  jev_json, extracted_json, target_path, target_mode, preview_content, archive_path, undo_json, error_text,
  created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`, run.ID, run.SourcePath, run.SourceSHA256, run.Status, run.Route, run.ActionMode, run.Confidence, run.Reason,
		run.JevJSON, run.ExtractedJSON, run.TargetPath, run.TargetMode, run.PreviewContent, run.ArchivePath, run.UndoJSON, run.ErrorText,
		run.CreatedAt, run.UpdatedAt)
	return err
}

// UpdateRun updates a triage run record by ID.
func (s *TriageStore) UpdateRun(ctx context.Context, run TriageRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	run.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
UPDATE inbox_triage_runs SET
  source_path = ?, source_sha256 = ?, status = ?, route = ?, action_mode = ?, confidence = ?, reason = ?,
  jev_json = ?, extracted_json = ?, target_path = ?, target_mode = ?, preview_content = ?, archive_path = ?, undo_json = ?, error_text = ?,
  updated_at = ?
WHERE id = ?
`, run.SourcePath, run.SourceSHA256, run.Status, run.Route, run.ActionMode, run.Confidence, run.Reason,
		run.JevJSON, run.ExtractedJSON, run.TargetPath, run.TargetMode, run.PreviewContent, run.ArchivePath, run.UndoJSON, run.ErrorText,
		run.UpdatedAt, run.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("triage run not found")
	}
	return nil
}

// GetRun retrieves a single triage run by ID.
func (s *TriageStore) GetRun(ctx context.Context, id string) (TriageRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var r TriageRun
	err := s.db.QueryRowContext(ctx, `
SELECT id, source_path, source_sha256, status, route, action_mode, confidence, reason,
  jev_json, extracted_json, target_path, target_mode, preview_content, archive_path, undo_json, error_text,
  created_at, updated_at
FROM inbox_triage_runs
WHERE id = ?
`, id).Scan(
		&r.ID, &r.SourcePath, &r.SourceSHA256, &r.Status, &r.Route, &r.ActionMode, &r.Confidence, &r.Reason,
		&r.JevJSON, &r.ExtractedJSON, &r.TargetPath, &r.TargetMode, &r.PreviewContent, &r.ArchivePath, &r.UndoJSON, &r.ErrorText,
		&r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return TriageRun{}, err
	}
	return r, nil
}

// DeleteRun removes a triage run record by ID.
func (s *TriageStore) DeleteRun(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM inbox_triage_runs WHERE id = ?`, id)
	return err
}

// ListRuns returns recent triage runs, optionally filtered by status.
func (s *TriageStore) ListRuns(ctx context.Context, statusFilter string, limit int) ([]TriageRun, error) {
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
	trimmedStatus := strings.TrimSpace(statusFilter)
	if trimmedStatus != "" && trimmedStatus != "all" {
		rows, err = s.db.QueryContext(ctx, `
SELECT id, source_path, source_sha256, status, route, action_mode, confidence, reason,
  jev_json, extracted_json, target_path, target_mode, preview_content, archive_path, undo_json, error_text,
  created_at, updated_at
FROM inbox_triage_runs
WHERE status = ?
ORDER BY updated_at DESC, created_at DESC
LIMIT ?
`, trimmedStatus, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
SELECT id, source_path, source_sha256, status, route, action_mode, confidence, reason,
  jev_json, extracted_json, target_path, target_mode, preview_content, archive_path, undo_json, error_text,
  created_at, updated_at
FROM inbox_triage_runs
ORDER BY updated_at DESC, created_at DESC
LIMIT ?
`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]TriageRun, 0)
	for rows.Next() {
		var r TriageRun
		if err := rows.Scan(
			&r.ID, &r.SourcePath, &r.SourceSHA256, &r.Status, &r.Route, &r.ActionMode, &r.Confidence, &r.Reason,
			&r.JevJSON, &r.ExtractedJSON, &r.TargetPath, &r.TargetMode, &r.PreviewContent, &r.ArchivePath, &r.UndoJSON, &r.ErrorText,
			&r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListActiveRuns returns all unresolved (pending_review or escalated) triage runs.
func (s *TriageStore) ListActiveRuns(ctx context.Context) ([]TriageRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `
SELECT id, source_path, source_sha256, status, route, action_mode, confidence, reason,
  jev_json, extracted_json, target_path, target_mode, preview_content, archive_path, undo_json, error_text,
  created_at, updated_at
FROM inbox_triage_runs
WHERE status IN ('pending_review', 'escalated')
ORDER BY updated_at DESC, created_at DESC
`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]TriageRun, 0)
	for rows.Next() {
		var r TriageRun
		if err := rows.Scan(
			&r.ID, &r.SourcePath, &r.SourceSHA256, &r.Status, &r.Route, &r.ActionMode, &r.Confidence, &r.Reason,
			&r.JevJSON, &r.ExtractedJSON, &r.TargetPath, &r.TargetMode, &r.PreviewContent, &r.ArchivePath, &r.UndoJSON, &r.ErrorText,
			&r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FindActiveRunBySourceAndHash checks if an unresolved run already exists for (source_path, sha256).
func (s *TriageStore) FindActiveRunBySourceAndHash(ctx context.Context, sourcePath, sha256Hex string) (TriageRun, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var r TriageRun
	err := s.db.QueryRowContext(ctx, `
SELECT id, source_path, source_sha256, status, route, action_mode, confidence, reason,
  jev_json, extracted_json, target_path, target_mode, preview_content, archive_path, undo_json, error_text,
  created_at, updated_at
FROM inbox_triage_runs
WHERE source_path = ? AND source_sha256 = ? AND status IN ('pending_review', 'escalated')
ORDER BY updated_at DESC
LIMIT 1
`, sourcePath, sha256Hex).Scan(
		&r.ID, &r.SourcePath, &r.SourceSHA256, &r.Status, &r.Route, &r.ActionMode, &r.Confidence, &r.Reason,
		&r.JevJSON, &r.ExtractedJSON, &r.TargetPath, &r.TargetMode, &r.PreviewContent, &r.ArchivePath, &r.UndoJSON, &r.ErrorText,
		&r.CreatedAt, &r.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return TriageRun{}, false, nil
	}
	if err != nil {
		return TriageRun{}, false, err
	}
	return r, true, nil
}

// HasProcessedHash reports whether sha256Hex has already been processed/applied/dismissed.
func (s *TriageStore) HasProcessedHash(ctx context.Context, sha256Hex string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var dummy string
	err := s.db.QueryRowContext(ctx, `SELECT sha256 FROM inbox_processed_hashes WHERE sha256 = ?`, sha256Hex).Scan(&dummy)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// MarkProcessedHash records sha256Hex so unchanged re-scans skip it.
func (s *TriageStore) MarkProcessedHash(ctx context.Context, sha256Hex, runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	nowISO := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
INSERT INTO inbox_processed_hashes(sha256, run_id, created_at)
VALUES (?, ?, ?)
ON CONFLICT(sha256) DO UPDATE SET run_id = excluded.run_id
`, sha256Hex, runID, nowISO)
	return err
}

// DeleteProcessedHash removes sha256Hex so an undone item can be re-evaluated if edited/re-scanned.
func (s *TriageStore) DeleteProcessedHash(ctx context.Context, sha256Hex string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM inbox_processed_hashes WHERE sha256 = ?`, sha256Hex)
	return err
}

// AppendStreamEvent stores a FleetBusEvent JSON record and returns its monotonic cursor ID.
func (s *TriageStore) AppendStreamEvent(ctx context.Context, ev TriageBusEvent) (int64, error) {
	if strings.TrimSpace(ev.CreatedAt) == "" {
		ev.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if strings.TrimSpace(ev.OccurredAt) == "" {
		ev.OccurredAt = ev.CreatedAt
	}
	if strings.TrimSpace(ev.SchemaVersion) == "" {
		ev.SchemaVersion = "fleet.event.v1"
	}
	if strings.TrimSpace(ev.Kind) == "" {
		ev.Kind = "custom"
	}
	if strings.TrimSpace(ev.Visibility) == "" {
		ev.Visibility = "private"
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.ExecContext(ctx, `
INSERT INTO inbox_stream_events(event_json, created_at)
VALUES (?, ?)
`, string(raw), ev.CreatedAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListStreamEventsAfter returns stored stream events with seq > afterSeq.
func (s *TriageStore) ListStreamEventsAfter(ctx context.Context, afterSeq int64, limit int) ([]TriageStreamRecord, int64, error) {
	if limit <= 0 {
		limit = 100
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `
SELECT seq, event_json
FROM inbox_stream_events
WHERE seq > ?
ORDER BY seq ASC
LIMIT ?
`, afterSeq, limit)
	if err != nil {
		return nil, afterSeq, err
	}
	defer func() { _ = rows.Close() }()

	var out []TriageStreamRecord
	maxSeq := afterSeq
	for rows.Next() {
		var seq int64
		var raw string
		if err := rows.Scan(&seq, &raw); err != nil {
			return nil, maxSeq, err
		}
		var ev TriageBusEvent
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			continue
		}
		out = append(out, TriageStreamRecord{Seq: seq, Event: ev})
		if seq > maxSeq {
			maxSeq = seq
		}
	}
	return out, maxSeq, rows.Err()
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
