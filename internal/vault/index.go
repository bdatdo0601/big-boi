package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const (
	maxChunkRunes   = 1500
	maxIndexBytes   = 2 * 1024 * 1024
	vaultMinCosine  = 0.25
	vaultRRFK       = 60.0
	embedHTTPTimeout = 3 * time.Second
)

// Embedder computes dense vector embeddings for vault chunks and search queries.
type Embedder interface {
	ModelName() string
	Embed(ctx context.Context, text string) ([]float32, error)
}

// OllamaEmbedder calls a local Ollama /api/embeddings endpoint.
type OllamaEmbedder struct {
	BaseURL    string
	Model      string
	HTTPClient *http.Client
}

// NewOllamaEmbedder constructs an OllamaEmbedder with sane defaults.
func NewOllamaEmbedder(baseURL, model string) *OllamaEmbedder {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if b == "" {
		b = defaultEmbedBaseURL
	}
	m := strings.TrimSpace(model)
	if m == "" {
		m = defaultEmbedModel
	}
	return &OllamaEmbedder{
		BaseURL:    b,
		Model:      m,
		HTTPClient: &http.Client{Timeout: embedHTTPTimeout},
	}
}

// ModelName returns the configured embedding model name.
func (e *OllamaEmbedder) ModelName() string {
	if e == nil {
		return ""
	}
	return e.Model
}

// Embed requests an embedding vector from Ollama /api/embeddings.
func (e *OllamaEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if e == nil || strings.TrimSpace(e.BaseURL) == "" || strings.TrimSpace(e.Model) == "" {
		return nil, errors.New("ollama embedder is not configured")
	}
	body, err := json.Marshal(map[string]any{
		"model":  e.Model,
		"prompt": text,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.BaseURL+"/api/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := e.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: embedHTTPTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("ollama embeddings HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		Embedding []float32 `json:"embedding"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if len(out.Embedding) == 0 {
		return nil, errors.New("empty embedding vector returned")
	}
	return out.Embedding, nil
}

// SearchOptions filters vault search by path prefix.
type SearchOptions struct {
	PathPrefix string
}

// SearchHit represents one FTS5 chunk match in the personal vault index.
type SearchHit struct {
	Path    string  `json:"path"`
	Heading string  `json:"heading"`
	Snippet string  `json:"snippet"`
	Score   float64 `json:"score"`
}

// IndexStats summarizes the current SQLite FTS5 vault index state.
type IndexStats struct {
	FileCount      int    `json:"fileCount"`
	ChunkCount     int    `json:"chunkCount"`
	EmbeddedChunks int    `json:"embeddedChunks"`
	LastIndexedAt  string `json:"lastIndexedAt,omitempty"`
}

// SyncResult reports incremental changes applied during Index.Sync.
type SyncResult struct {
	Scanned int `json:"scanned"`
	Updated int `json:"updated"`
	Removed int `json:"removed"`
}

// Index is a pure-Go SQLite FTS5 + optional vector chunk index for Markdown/MDX notes.
type Index struct {
	db       *sql.DB
	mu       sync.Mutex
	embedMu  sync.RWMutex
	embedder Embedder
}

// SetEmbedder configures or clears the optional vector Embedder used for hybrid search.
func (idx *Index) SetEmbedder(e Embedder) {
	if idx == nil {
		return
	}
	idx.embedMu.Lock()
	idx.embedder = e
	idx.embedMu.Unlock()
}

func (idx *Index) currentEmbedder() Embedder {
	if idx == nil {
		return nil
	}
	idx.embedMu.RLock()
	defer idx.embedMu.RUnlock()
	return idx.embedder
}

// OpenIndex opens or initializes the SQLite FTS5 index at dbPath.
func OpenIndex(dbPath string) (*Index, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create vault index dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open vault index sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
PRAGMA journal_mode=WAL;
PRAGMA busy_timeout=5000;
PRAGMA synchronous=NORMAL;
`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure vault index pragmas: %w", err)
	}
	if _, err := db.Exec(indexSchemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init vault index schema: %w", err)
	}
	return &Index{db: db}, nil
}

const indexSchemaSQL = `
CREATE TABLE IF NOT EXISTS vault_files (
  path TEXT PRIMARY KEY,
  mtime_ns INTEGER NOT NULL,
  size INTEGER NOT NULL,
  sha256 TEXT NOT NULL,
  chunk_count INTEGER NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS vault_chunks (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  path TEXT NOT NULL,
  heading TEXT NOT NULL,
  chunk_idx INTEGER NOT NULL,
  content TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_vault_chunks_path ON vault_chunks(path);

CREATE VIRTUAL TABLE IF NOT EXISTS vault_chunks_fts USING fts5(
  path,
  heading,
  content,
  content='vault_chunks',
  content_rowid='id',
  tokenize='unicode61'
);

CREATE TRIGGER IF NOT EXISTS vault_chunks_ai AFTER INSERT ON vault_chunks BEGIN
  INSERT INTO vault_chunks_fts(rowid, path, heading, content)
  VALUES (new.id, new.path, new.heading, new.content);
END;

CREATE TRIGGER IF NOT EXISTS vault_chunks_ad AFTER DELETE ON vault_chunks BEGIN
  INSERT INTO vault_chunks_fts(vault_chunks_fts, rowid, path, heading, content)
  VALUES ('delete', old.id, old.path, old.heading, old.content);
END;

CREATE TRIGGER IF NOT EXISTS vault_chunks_au AFTER UPDATE ON vault_chunks BEGIN
  INSERT INTO vault_chunks_fts(vault_chunks_fts, rowid, path, heading, content)
  VALUES ('delete', old.id, old.path, old.heading, old.content);
  INSERT INTO vault_chunks_fts(rowid, path, heading, content)
  VALUES (new.id, new.path, new.heading, new.content);
END;

CREATE TABLE IF NOT EXISTS vault_meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS vault_chunk_embeddings (
  chunk_id INTEGER PRIMARY KEY,
  model TEXT NOT NULL,
  vec BLOB NOT NULL,
  updated_at TEXT NOT NULL
);
`

// Close closes the underlying SQLite connection.
func (idx *Index) Close() error {
	if idx == nil || idx.db == nil {
		return nil
	}
	return idx.db.Close()
}

// Clear removes all indexed files and chunks.
func (idx *Index) Clear(ctx context.Context) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	tx, err := idx.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM vault_chunk_embeddings`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vault_chunks`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vault_files`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vault_meta WHERE key = 'last_indexed_at'`); err != nil {
		return err
	}
	return tx.Commit()
}

type indexedFileMeta struct {
	mtimeNs int64
	size    int64
}

// Sync incrementally indexes Markdown/MDX notes under vaultRoot.
func (idx *Index) Sync(ctx context.Context, vaultRoot string) (SyncResult, error) {
	var res SyncResult
	if idx == nil || idx.db == nil {
		return res, errors.New("vault index is closed")
	}
	root := strings.TrimSpace(vaultRoot)
	if root == "" {
		return res, nil
	}
	info, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return res, nil
		}
		return res, err
	}
	if !info.IsDir() {
		return res, fmt.Errorf("vault root %q is not a directory", root)
	}

	idx.mu.Lock()
	defer idx.mu.Unlock()

	existing := make(map[string]indexedFileMeta)
	rows, err := idx.db.QueryContext(ctx, `SELECT path, mtime_ns, size FROM vault_files`)
	if err != nil {
		return res, err
	}
	for rows.Next() {
		var p string
		var m indexedFileMeta
		if scanErr := rows.Scan(&p, &m.mtimeNs, &m.size); scanErr != nil {
			_ = rows.Close()
			return res, scanErr
		}
		existing[p] = m
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		_ = rows.Close()
		return res, rowsErr
	}
	_ = rows.Close()

	seen := make(map[string]struct{})
	type pendingUpsert struct {
		rel     string
		mtimeNs int64
		size    int64
		shaHex  string
		chunks  []noteChunk
	}
	var toUpsert []pendingUpsert

	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := d.Name()
		if p != root && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".md" && ext != ".mdx" {
			return nil
		}
		rel, rErr := filepath.Rel(root, p)
		if rErr != nil {
			return nil
		}
		normRel := filepath.ToSlash(rel)
		fi, fErr := d.Info()
		if fErr != nil {
			return nil
		}
		if fi.Size() > maxIndexBytes {
			return nil
		}
		res.Scanned++
		seen[normRel] = struct{}{}

		mtimeNs := fi.ModTime().UnixNano()
		if prev, ok := existing[normRel]; ok && prev.mtimeNs == mtimeNs && prev.size == fi.Size() {
			return nil
		}
		raw, readErr := os.ReadFile(p)
		if readErr != nil {
			return nil
		}
		if !utf8.Valid(raw) {
			return nil
		}
		sum := sha256.Sum256(raw)
		toUpsert = append(toUpsert, pendingUpsert{
			rel:     normRel,
			mtimeNs: mtimeNs,
			size:    fi.Size(),
			shaHex:  hex.EncodeToString(sum[:]),
			chunks:  chunkMarkdown(normRel, string(raw)),
		})
		return nil
	})
	if walkErr != nil {
		return res, walkErr
	}

	var toRemove []string
	for p := range existing {
		if _, ok := seen[p]; !ok {
			toRemove = append(toRemove, p)
		}
	}

	tx, err := idx.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()

	nowISO := time.Now().UTC().Format(time.RFC3339)
	for _, delPath := range toRemove {
		if _, err := tx.ExecContext(ctx, `DELETE FROM vault_chunk_embeddings WHERE chunk_id IN (SELECT id FROM vault_chunks WHERE path = ?)`, delPath); err != nil {
			return res, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM vault_chunks WHERE path = ?`, delPath); err != nil {
			return res, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM vault_files WHERE path = ?`, delPath); err != nil {
			return res, err
		}
		res.Removed++
	}
	for _, item := range toUpsert {
		if err := upsertIndexedFileTx(ctx, tx, item.rel, item.mtimeNs, item.size, item.shaHex, item.chunks, nowISO); err != nil {
			return res, err
		}
		res.Updated++
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO vault_meta(key, value) VALUES('last_indexed_at', ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`, nowISO); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}

// IndexOneFile incrementally re-indexes a single Markdown/MDX note.
func (idx *Index) IndexOneFile(ctx context.Context, vaultRoot, rel string) error {
	if idx == nil || idx.db == nil {
		return nil
	}
	abs, normRel, err := ResolveJailedPath(vaultRoot, rel)
	if err != nil {
		return err
	}
	ext := strings.ToLower(filepath.Ext(normRel))
	if ext != ".md" && ext != ".mdx" {
		return nil
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if fi.IsDir() || fi.Size() > maxIndexBytes {
		return nil
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return err
	}
	if !utf8.Valid(raw) {
		return nil
	}
	sum := sha256.Sum256(raw)
	chunks := chunkMarkdown(normRel, string(raw))
	nowISO := time.Now().UTC().Format(time.RFC3339)

	idx.mu.Lock()
	defer idx.mu.Unlock()
	tx, err := idx.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := upsertIndexedFileTx(ctx, tx, normRel, fi.ModTime().UnixNano(), fi.Size(), hex.EncodeToString(sum[:]), chunks, nowISO); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveOneFile deletes a single file from the FTS index.
func (idx *Index) RemoveOneFile(ctx context.Context, normRel string) error {
	if idx == nil || idx.db == nil {
		return nil
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	tx, err := idx.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM vault_chunk_embeddings WHERE chunk_id IN (SELECT id FROM vault_chunks WHERE path = ?)`, normRel); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vault_chunks WHERE path = ?`, normRel); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vault_files WHERE path = ?`, normRel); err != nil {
		return err
	}
	return tx.Commit()
}

func upsertIndexedFileTx(ctx context.Context, tx *sql.Tx, normRel string, mtimeNs, size int64, shaHex string, chunks []noteChunk, nowISO string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM vault_chunk_embeddings WHERE chunk_id IN (SELECT id FROM vault_chunks WHERE path = ?)`, normRel); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vault_chunks WHERE path = ?`, normRel); err != nil {
		return err
	}
	for i, c := range chunks {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO vault_chunks(path, heading, chunk_idx, content) VALUES (?, ?, ?, ?)`,
			normRel, c.heading, i, c.content,
		); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `
INSERT INTO vault_files(path, mtime_ns, size, sha256, chunk_count, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(path) DO UPDATE SET
  mtime_ns = excluded.mtime_ns,
  size = excluded.size,
  sha256 = excluded.sha256,
  chunk_count = excluded.chunk_count,
  updated_at = excluded.updated_at`,
		normRel, mtimeNs, size, shaHex, len(chunks), nowISO,
	)
	return err
}

// BackfillEmbeddings computes missing chunk vectors using the configured Embedder up to limit chunks.
func (idx *Index) BackfillEmbeddings(ctx context.Context, limit int) (int, error) {
	emb := idx.currentEmbedder()
	if idx == nil || idx.db == nil || emb == nil {
		return 0, nil
	}
	if limit <= 0 {
		limit = 64
	}
	model := emb.ModelName()

	type chunkWork struct {
		id      int64
		path    string
		heading string
		content string
	}
	idx.mu.Lock()
	rows, err := idx.db.QueryContext(ctx, `
SELECT c.id, c.path, c.heading, c.content
FROM vault_chunks c
LEFT JOIN vault_chunk_embeddings e ON e.chunk_id = c.id AND e.model = ?
WHERE e.chunk_id IS NULL
LIMIT ?`, model, limit)
	if err != nil {
		idx.mu.Unlock()
		return 0, err
	}
	var work []chunkWork
	for rows.Next() {
		var w chunkWork
		if sErr := rows.Scan(&w.id, &w.path, &w.heading, &w.content); sErr != nil {
			_ = rows.Close()
			idx.mu.Unlock()
			return 0, sErr
		}
		work = append(work, w)
	}
	_ = rows.Close()
	idx.mu.Unlock()

	if len(work) == 0 {
		return 0, nil
	}

	updated := 0
	for _, w := range work {
		if ctx.Err() != nil {
			break
		}
		prompt := strings.TrimSpace(w.path + "\n" + w.heading + "\n" + w.content)
		vec, eErr := emb.Embed(ctx, prompt)
		if eErr != nil {
			// Graceful fail-open when Ollama is offline.
			if updated == 0 {
				return 0, eErr
			}
			break
		}
		blob := encodeFloat32Slice(vec)
		nowISO := time.Now().UTC().Format(time.RFC3339)
		idx.mu.Lock()
		_, wErr := idx.db.ExecContext(ctx, `
INSERT INTO vault_chunk_embeddings(chunk_id, model, vec, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(chunk_id) DO UPDATE SET model = excluded.model, vec = excluded.vec, updated_at = excluded.updated_at`,
			w.id, model, blob, nowISO,
		)
		idx.mu.Unlock()
		if wErr != nil {
			return updated, wErr
		}
		updated++
	}
	return updated, nil
}

// Search queries the FTS5 (and optional hybrid vector) index and returns ranked chunks.
func (idx *Index) Search(ctx context.Context, query string, limit int) ([]SearchHit, error) {
	return idx.SearchWithOptions(ctx, query, limit, SearchOptions{})
}

type scoredChunkHit struct {
	chunkID int64
	hit     SearchHit
}

// SearchWithOptions queries FTS5 and optionally fuses cosine vector similarity via Reciprocal Rank Fusion.
func (idx *Index) SearchWithOptions(ctx context.Context, query string, limit int, opts SearchOptions) ([]SearchHit, error) {
	if idx == nil || idx.db == nil {
		return nil, errors.New("vault index is closed")
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 30 {
		limit = 30
	}
	prefix := strings.Trim(strings.ReplaceAll(strings.TrimSpace(opts.PathPrefix), `\`, "/"), "/")
	ftsQuery := buildSafeFTSQuery(query)
	if ftsQuery == "" && strings.TrimSpace(query) == "" {
		return []SearchHit{}, nil
	}

	ftsHits, err := idx.searchFTS(ctx, ftsQuery, prefix, limit*2)
	if err != nil {
		return nil, err
	}

	emb := idx.currentEmbedder()
	if emb == nil || strings.TrimSpace(query) == "" {
		return trimScoredHits(ftsHits, limit), nil
	}

	vecHits, vErr := idx.searchVectors(ctx, emb, query, prefix, limit*2)
	if vErr != nil || len(vecHits) == 0 {
		return trimScoredHits(ftsHits, limit), nil
	}
	return fuseRRFHits(ftsHits, vecHits, limit), nil
}

func (idx *Index) searchFTS(ctx context.Context, ftsQuery, prefix string, limit int) ([]scoredChunkHit, error) {
	if ftsQuery == "" {
		return nil, nil
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()

	var (
		rows *sql.Rows
		err  error
	)
	if prefix != "" {
		rows, err = idx.db.QueryContext(ctx, `
SELECT
  c.id,
  c.path,
  c.heading,
  snippet(vault_chunks_fts, 2, '', '', '...', 24) AS snip,
  c.content,
  bm25(vault_chunks_fts) AS rank
FROM vault_chunks_fts
JOIN vault_chunks c ON c.id = vault_chunks_fts.rowid
WHERE vault_chunks_fts MATCH ? AND (c.path = ? OR c.path LIKE ?)
ORDER BY rank ASC
LIMIT ?`, ftsQuery, prefix, prefix+"/%", limit)
	} else {
		rows, err = idx.db.QueryContext(ctx, `
SELECT
  c.id,
  c.path,
  c.heading,
  snippet(vault_chunks_fts, 2, '', '', '...', 24) AS snip,
  c.content,
  bm25(vault_chunks_fts) AS rank
FROM vault_chunks_fts
JOIN vault_chunks c ON c.id = vault_chunks_fts.rowid
WHERE vault_chunks_fts MATCH ?
ORDER BY rank ASC
LIMIT ?`, ftsQuery, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("fts search failed: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var hits []scoredChunkHit
	for rows.Next() {
		var cid int64
		var pathStr, heading, snip, content string
		var rank float64
		if scanErr := rows.Scan(&cid, &pathStr, &heading, &snip, &content, &rank); scanErr != nil {
			return nil, scanErr
		}
		if strings.TrimSpace(snip) == "" {
			snip = truncateRunes(content, 240)
		}
		hits = append(hits, scoredChunkHit{
			chunkID: cid,
			hit: SearchHit{
				Path:    pathStr,
				Heading: heading,
				Snippet: snip,
				Score:   -rank,
			},
		})
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return hits, nil
}

func (idx *Index) searchVectors(ctx context.Context, emb Embedder, query, prefix string, limit int) ([]scoredChunkHit, error) {
	model := emb.ModelName()
	// Check quickly whether any chunk embeddings exist before hitting Ollama.
	idx.mu.Lock()
	var count int
	_ = idx.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM vault_chunk_embeddings WHERE model = ?`, model).Scan(&count)
	idx.mu.Unlock()
	if count == 0 {
		return nil, nil
	}

	qVec, err := emb.Embed(ctx, query)
	if err != nil {
		return nil, err
	}

	idx.mu.Lock()
	var (
		rows *sql.Rows
		qErr error
	)
	if prefix != "" {
		rows, qErr = idx.db.QueryContext(ctx, `
SELECT c.id, c.path, c.heading, c.content, e.vec
FROM vault_chunk_embeddings e
JOIN vault_chunks c ON c.id = e.chunk_id
WHERE e.model = ? AND (c.path = ? OR c.path LIKE ?)`, model, prefix, prefix+"/%")
	} else {
		rows, qErr = idx.db.QueryContext(ctx, `
SELECT c.id, c.path, c.heading, c.content, e.vec
FROM vault_chunk_embeddings e
JOIN vault_chunks c ON c.id = e.chunk_id
WHERE e.model = ?`, model)
	}
	if qErr != nil {
		idx.mu.Unlock()
		return nil, qErr
	}
	var cands []scoredChunkHit
	for rows.Next() {
		var cid int64
		var pathStr, heading, content string
		var blob []byte
		if sErr := rows.Scan(&cid, &pathStr, &heading, &content, &blob); sErr != nil {
			_ = rows.Close()
			idx.mu.Unlock()
			return nil, sErr
		}
		vec := decodeFloat32Slice(blob)
		sim := cosineSimilarity(qVec, vec)
		if sim < vaultMinCosine {
			continue
		}
		cands = append(cands, scoredChunkHit{
			chunkID: cid,
			hit: SearchHit{
				Path:    pathStr,
				Heading: heading,
				Snippet: truncateRunes(content, 240),
				Score:   sim,
			},
		})
	}
	_ = rows.Close()
	idx.mu.Unlock()

	sort.Slice(cands, func(i, j int) bool {
		return cands[i].hit.Score > cands[j].hit.Score
	})
	if len(cands) > limit {
		cands = cands[:limit]
	}
	return cands, nil
}

func trimScoredHits(hits []scoredChunkHit, limit int) []SearchHit {
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]SearchHit, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.hit)
	}
	return out
}

func fuseRRFHits(ftsHits, vecHits []scoredChunkHit, limit int) []SearchHit {
	type fusedEntry struct {
		hit   SearchHit
		score float64
	}
	byID := make(map[int64]*fusedEntry, len(ftsHits)+len(vecHits))
	for rank, h := range ftsHits {
		entry := byID[h.chunkID]
		if entry == nil {
			entry = &fusedEntry{hit: h.hit}
			byID[h.chunkID] = entry
		}
		entry.score += 1.0 / (vaultRRFK + float64(rank+1))
	}
	for rank, h := range vecHits {
		entry := byID[h.chunkID]
		if entry == nil {
			entry = &fusedEntry{hit: h.hit}
			byID[h.chunkID] = entry
		}
		entry.score += 1.0 / (vaultRRFK + float64(rank+1))
	}
	merged := make([]fusedEntry, 0, len(byID))
	for _, e := range byID {
		e.hit.Score = e.score
		merged = append(merged, *e)
	}
	sort.Slice(merged, func(i, j int) bool {
		if merged[i].score != merged[j].score {
			return merged[i].score > merged[j].score
		}
		return merged[i].hit.Path < merged[j].hit.Path
	})
	if len(merged) > limit {
		merged = merged[:limit]
	}
	out := make([]SearchHit, 0, len(merged))
	for _, m := range merged {
		out = append(out, m.hit)
	}
	return out
}

func encodeFloat32Slice(v []float32) []byte {
	buf := make([]byte, len(v)*4)
	for i, f := range v {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(f))
	}
	return buf
}

func decodeFloat32Slice(b []byte) []float32 {
	if len(b)%4 != 0 || len(b) == 0 {
		return nil
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

func cosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		fa := float64(a[i])
		fb := float64(b[i])
		dot += fa * fb
		normA += fa * fa
		normB += fb * fb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

// Stats returns file count, chunk count, embedded chunk count, and last sync timestamp.
func (idx *Index) Stats(ctx context.Context) (IndexStats, error) {
	var stats IndexStats
	if idx == nil || idx.db == nil {
		return stats, nil
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()

	if err := idx.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM vault_files`).Scan(&stats.FileCount); err != nil {
		return stats, err
	}
	if err := idx.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM vault_chunks`).Scan(&stats.ChunkCount); err != nil {
		return stats, err
	}
	_ = idx.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM vault_chunk_embeddings`).Scan(&stats.EmbeddedChunks)
	var last string
	err := idx.db.QueryRowContext(ctx, `SELECT value FROM vault_meta WHERE key = 'last_indexed_at'`).Scan(&last)
	if err == nil {
		stats.LastIndexedAt = last
	} else if !errors.Is(err, sql.ErrNoRows) {
		return stats, err
	}
	return stats, nil
}

func buildSafeFTSQuery(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(fields))
	for _, f := range fields {
		clean := strings.ReplaceAll(f, `"`, `""`)
		clean = strings.TrimSpace(clean)
		if clean == "" {
			continue
		}
		quoted = append(quoted, `"`+clean+`"`)
	}
	return strings.Join(quoted, " ")
}

type noteChunk struct {
	heading string
	content string
}

func chunkMarkdown(relPath, markdown string) []noteChunk {
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	currentHeading := strings.TrimSuffix(filepath.Base(relPath), filepath.Ext(relPath))
	var currentLines []string
	var sections []noteChunk

	flush := func() {
		body := strings.TrimSpace(strings.Join(currentLines, "\n"))
		currentLines = nil
		if body == "" {
			return
		}
		for _, part := range splitChunkBySize(body, maxChunkRunes) {
			sections = append(sections, noteChunk{
				heading: currentHeading,
				content: part,
			})
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") || strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "### ") {
			flush()
			currentHeading = strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			currentLines = append(currentLines, line)
			continue
		}
		currentLines = append(currentLines, line)
	}
	flush()

	if len(sections) == 0 {
		sections = append(sections, noteChunk{
			heading: currentHeading,
			content: strings.TrimSpace(markdown),
		})
	}
	return sections
}

func splitChunkBySize(text string, maxRunes int) []string {
	if utf8.RuneCountInString(text) <= maxRunes {
		return []string{text}
	}
	runes := []rune(text)
	var parts []string
	for start := 0; start < len(runes); {
		end := start + maxRunes
		if end >= len(runes) {
			parts = append(parts, strings.TrimSpace(string(runes[start:])))
			break
		}
		splitAt := end
		for i := end; i > start+maxRunes/2; i-- {
			if runes[i-1] == '\n' || runes[i-1] == ' ' {
				splitAt = i
				break
			}
		}
		part := strings.TrimSpace(string(runes[start:splitAt]))
		if part != "" {
			parts = append(parts, part)
		}
		start = splitAt
	}
	return parts
}

func truncateRunes(s string, maxRunes int) string {
	trimmed := strings.TrimSpace(s)
	if utf8.RuneCountInString(trimmed) <= maxRunes {
		return trimmed
	}
	runes := []rune(trimmed)
	return strings.TrimSpace(string(runes[:maxRunes])) + "..."
}
