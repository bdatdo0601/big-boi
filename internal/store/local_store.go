package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/bdatdo0601/big-boi/fleet-plugin/schemas"
	"github.com/santhosh-tekuri/jsonschema/v6"
	_ "modernc.org/sqlite" // Register pure-Go sqlite driver for --local mode.
)

const localStoreSchemaSQL = `
PRAGMA journal_mode = WAL;
PRAGMA busy_timeout = 5000;

CREATE TABLE IF NOT EXISTS records (
  collection TEXT NOT NULL,
  id         TEXT NOT NULL,
  data_json  TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (collection, id)
);
CREATE INDEX IF NOT EXISTS idx_records_collection_updated ON records(collection, updated_at DESC, id ASC);

CREATE VIRTUAL TABLE IF NOT EXISTS records_fts USING fts5(
  collection UNINDEXED,
  record_id  UNINDEXED,
  body,
  tokenize='unicode61'
);
`

var (
	localRecordIDPattern  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	localFieldPathPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)
)

type localCollectionSpec struct {
	Schema       string
	SearchFields []string
	FilterFields []string
}

var defaultLocalCollections = map[string]localCollectionSpec{
	CollectionPosts: {
		Schema:       "post.schema.json",
		SearchFields: []string{"title", "summary", "body", "tags"},
		FilterFields: []string{"published", "tags", "source"},
	},
	CollectionDocs: {
		Schema:       "doc.schema.json",
		SearchFields: []string{"title", "body", "tags"},
		FilterFields: []string{"published", "category", "tags"},
	},
	CollectionPortfolio: {
		Schema: "portfolio.schema.json",
	},
	CollectionResumeVariants: {
		Schema:       "resume_variant.schema.json",
		SearchFields: []string{"name", "targetCompany", "roleTitle", "job_description"},
		FilterFields: []string{"isPublicDefault", "density_hint"},
	},
	CollectionReferences: {
		Schema:       "reference.schema.json",
		SearchFields: []string{"title", "url", "notes", "category", "tags"},
		FilterFields: []string{"category", "tags", "read", "visibility"},
	},
	CollectionEvents: {
		Schema:       "event.schema.json",
		SearchFields: []string{"title", "summary", "source"},
		FilterFields: []string{"public", "kind", "source"},
	},
	CollectionEventRules: {
		Schema:       "event_rule.schema.json",
		SearchFields: []string{"name", "typePattern", "repo", "action"},
		FilterFields: []string{"enabled", "action"},
	},
	CollectionArtifacts: {
		Schema:       "artifact.schema.json",
		SearchFields: []string{"title", "caption", "assetKey"},
		FilterFields: []string{"kind", "visibility", "gallery"},
	},
	CollectionMediaReviews: {
		Schema:       "media_review.schema.json",
		SearchFields: []string{"title", "mediaType", "genres", "tags", "body"},
		FilterFields: []string{"status", "mediaType", "consumed", "started"},
	},
	CollectionInterestConfig: {
		Schema:       "interest_config.schema.json",
		SearchFields: []string{"title", "description"},
		FilterFields: []string{"visibility"},
	},
	CollectionFeedSources: {
		Schema:       "feed_source.schema.json",
		SearchFields: []string{"name", "url", "tags"},
		FilterFields: []string{"enabled"},
	},
	CollectionFeedItems: {
		Schema:       "feed_item.schema.json",
		SearchFields: []string{"title", "summary", "sourceName", "tags"},
		FilterFields: []string{"sourceId", "muted", "read"},
	},
}

type compiledLocalCollection struct {
	name   string
	spec   localCollectionSpec
	schema *jsonschema.Schema
}

type embedSchemaLoader struct {
	fsys fs.FS
}

func (l embedSchemaLoader) Load(rawURL string) (any, error) {
	name := strings.TrimPrefix(rawURL, "embed://schemas/")
	name = strings.TrimPrefix(name, "https://big-boi.local/schemas/")
	raw, err := fs.ReadFile(l.fsys, name)
	if err != nil {
		return nil, fmt.Errorf("read embedded schema %q: %w", rawURL, err)
	}
	return jsonschema.UnmarshalJSON(strings.NewReader(string(raw)))
}

// LocalStore implements Fleet's JSON-Schema-validated SQLite+FTS5 store for --local mode.
type LocalStore struct {
	mu          sync.Mutex
	db          *sql.DB
	collections map[string]*compiledLocalCollection
}

// OpenLocalStore opens (or creates) a local SQLite store compiled against embedded schemas.
func OpenLocalStore(dbPath string) (*LocalStore, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create local store dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(localStoreSchemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init local store schema: %w", err)
	}

	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(embedSchemaLoader{fsys: schemas.FS})

	compiled := make(map[string]*compiledLocalCollection, len(defaultLocalCollections))
	for name, spec := range defaultLocalCollections {
		sch, err := compiler.Compile("embed://schemas/" + spec.Schema)
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("compile embedded schema %s: %w", spec.Schema, err)
		}
		compiled[name] = &compiledLocalCollection{
			name:   name,
			spec:   spec,
			schema: sch,
		}
	}

	return &LocalStore{
		db:          db,
		collections: compiled,
	}, nil
}

// Close closes the SQLite connection.
func (s *LocalStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

func (s *LocalStore) lookupCollection(name string) (*compiledLocalCollection, error) {
	clean := strings.ToLower(strings.TrimSpace(name))
	col, ok := s.collections[clean]
	if !ok {
		return nil, fmt.Errorf("%w: collection %s", ErrNotFound, clean)
	}
	return col, nil
}

// Collections returns declared collection metadata and record counts.
func (s *LocalStore) Collections(ctx context.Context) ([]CollectionInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errors.New("local store closed")
	}
	counts := make(map[string]int, len(s.collections))
	rows, err := s.db.QueryContext(ctx, `SELECT collection, COUNT(*) FROM records GROUP BY collection`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		var cnt int
		if err := rows.Scan(&name, &cnt); err != nil {
			return nil, err
		}
		counts[name] = cnt
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	names := make([]string, 0, len(s.collections))
	for name := range s.collections {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]CollectionInfo, 0, len(names))
	for _, name := range names {
		col := s.collections[name]
		out = append(out, CollectionInfo{
			Name:         name,
			Schema:       "schemas/" + col.spec.Schema,
			SearchFields: slices.Clone(col.spec.SearchFields),
			FilterFields: slices.Clone(col.spec.FilterFields),
			Count:        counts[name],
		})
	}
	return out, nil
}

// Upsert validates doc against the collection's Draft 2020-12 JSON Schema and writes SQLite + FTS5.
func (s *LocalStore) Upsert(ctx context.Context, collection, id string, doc any) (Record, error) {
	col, err := s.lookupCollection(collection)
	if err != nil {
		return Record{}, err
	}
	cleanID := strings.TrimSpace(id)
	if !localRecordIDPattern.MatchString(cleanID) {
		return Record{}, fmt.Errorf("%w: invalid record id %q", ErrValidation, id)
	}
	rawBytes, err := json.Marshal(doc)
	if err != nil {
		return Record{}, fmt.Errorf("%w: %w", ErrValidation, err)
	}
	decoded, err := jsonschema.UnmarshalJSON(strings.NewReader(string(rawBytes)))
	if err != nil {
		return Record{}, fmt.Errorf("%w: %w", ErrValidation, err)
	}
	if err := col.schema.Validate(decoded); err != nil {
		return Record{}, fmt.Errorf("%w: %w", ErrValidation, err)
	}
	var docMap map[string]any
	if err := json.Unmarshal(rawBytes, &docMap); err != nil {
		return Record{}, fmt.Errorf("%w: document must be a JSON object", ErrValidation)
	}
	searchBody := extractLocalSearchText(docMap, col.spec.SearchFields)
	now := time.Now().UTC().Format(time.RFC3339)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return Record{}, errors.New("local store closed")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Record{}, err
	}
	defer func() { _ = tx.Rollback() }()

	createdAt := now
	var existingCreated string
	if qErr := tx.QueryRowContext(
		ctx,
		`SELECT created_at FROM records WHERE collection = ? AND id = ?`,
		col.name,
		cleanID,
	).Scan(&existingCreated); qErr == nil && existingCreated != "" {
		createdAt = existingCreated
	} else if qErr != nil && !errors.Is(qErr, sql.ErrNoRows) {
		return Record{}, qErr
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO records(collection, id, data_json, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(collection, id) DO UPDATE SET
		   data_json = excluded.data_json,
		   updated_at = excluded.updated_at`,
		col.name,
		cleanID,
		string(rawBytes),
		createdAt,
		now,
	); err != nil {
		return Record{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM records_fts WHERE collection = ? AND record_id = ?`, col.name, cleanID); err != nil {
		return Record{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO records_fts(collection, record_id, body) VALUES (?, ?, ?)`, col.name, cleanID, searchBody); err != nil {
		return Record{}, err
	}
	if err := tx.Commit(); err != nil {
		return Record{}, err
	}
	return Record{
		Collection: col.name,
		ID:         cleanID,
		Data:       rawBytes,
		CreatedAt:  createdAt,
		UpdatedAt:  now,
	}, nil
}

// Get fetches one record by collection and ID.
func (s *LocalStore) Get(ctx context.Context, collection, id string) (Record, error) {
	col, err := s.lookupCollection(collection)
	if err != nil {
		return Record{}, err
	}
	cleanID := strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return Record{}, errors.New("local store closed")
	}
	row := s.db.QueryRowContext(
		ctx,
		`SELECT collection, id, data_json, created_at, updated_at FROM records WHERE collection = ? AND id = ?`,
		col.name,
		cleanID,
	)
	var rec Record
	var dataJSON string
	if err := row.Scan(&rec.Collection, &rec.ID, &dataJSON, &rec.CreatedAt, &rec.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Record{}, ErrNotFound
		}
		return Record{}, err
	}
	rec.Data = json.RawMessage(dataJSON)
	return rec, nil
}

// Delete deletes one record and its FTS entry.
func (s *LocalStore) Delete(ctx context.Context, collection, id string) error {
	col, err := s.lookupCollection(collection)
	if err != nil {
		return err
	}
	cleanID := strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return errors.New("local store closed")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `DELETE FROM records WHERE collection = ? AND id = ?`, col.name, cleanID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM records_fts WHERE collection = ? AND record_id = ?`, col.name, cleanID); err != nil {
		return err
	}
	return tx.Commit()
}

// List returns matching records sorted by updated_at DESC, id ASC.
func (s *LocalStore) List(ctx context.Context, collection string, opts ListOptions) ([]Record, error) {
	col, err := s.lookupCollection(collection)
	if err != nil {
		return nil, err
	}
	whereParts := []string{`collection = ?`}
	args := []any{col.name}

	filterKeys := make([]string, 0, len(opts.Filters))
	for k := range opts.Filters {
		filterKeys = append(filterKeys, k)
	}
	sort.Strings(filterKeys)
	for _, field := range filterKeys {
		if !isValidLocalFieldPath(field) {
			return nil, fmt.Errorf("invalid filter field %q", field)
		}
		if len(col.spec.FilterFields) > 0 && !slices.Contains(col.spec.FilterFields, field) {
			return nil, fmt.Errorf("field %q is not in filter_fields for collection %q", field, col.name)
		}
		clause, clauseArgs := buildLocalJSONFilterClause(field, opts.Filters[field])
		whereParts = append(whereParts, clause)
		args = append(args, clauseArgs...)
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	offset := max(opts.Offset, 0)
	query := `SELECT collection, id, data_json, created_at, updated_at FROM records WHERE ` +
		strings.Join(whereParts, " AND ") + ` ORDER BY updated_at DESC, id ASC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errors.New("local store closed")
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return collectLocalRecords(rows)
}

// Search executes FTS5 search across one or all collections.
func (s *LocalStore) Search(ctx context.Context, opts SearchOptions) ([]Record, error) {
	var colName string
	if strings.TrimSpace(opts.Collection) != "" {
		col, err := s.lookupCollection(opts.Collection)
		if err != nil {
			return nil, err
		}
		colName = col.name
	}
	matchQuery := buildLocalFTSQuery(opts.Query)
	if matchQuery == "" {
		return []Record{}, nil
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	var query string
	var args []any
	if colName != "" {
		query = `SELECT r.collection, r.id, r.data_json, r.created_at, r.updated_at
			FROM records_fts f
			JOIN records r ON r.collection = f.collection AND r.id = f.record_id
			WHERE records_fts MATCH ? AND f.collection = ?
			ORDER BY bm25(records_fts), r.updated_at DESC, r.id ASC
			LIMIT ?`
		args = []any{matchQuery, colName, limit}
	} else {
		query = `SELECT r.collection, r.id, r.data_json, r.created_at, r.updated_at
			FROM records_fts f
			JOIN records r ON r.collection = f.collection AND r.id = f.record_id
			WHERE records_fts MATCH ?
			ORDER BY bm25(records_fts), r.updated_at DESC, r.id ASC
			LIMIT ?`
		args = []any{matchQuery, limit}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errors.New("local store closed")
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return collectLocalRecords(rows)
}

func collectLocalRecords(rows *sql.Rows) ([]Record, error) {
	out := make([]Record, 0)
	for rows.Next() {
		var rec Record
		var dataJSON string
		if err := rows.Scan(&rec.Collection, &rec.ID, &dataJSON, &rec.CreatedAt, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		rec.Data = json.RawMessage(dataJSON)
		out = append(out, rec)
	}
	return out, rows.Err()
}

func isValidLocalFieldPath(field string) bool {
	if field == "" || strings.HasPrefix(field, ".") || strings.HasSuffix(field, ".") || strings.Contains(field, "..") {
		return false
	}
	return localFieldPathPattern.MatchString(field)
}

func localJSONPathExpr(field string) string {
	parts := strings.Split(field, ".")
	var b strings.Builder
	b.WriteByte('$')
	for _, p := range parts {
		b.WriteString(`."`)
		b.WriteString(strings.ReplaceAll(p, `"`, `""`))
		b.WriteByte('"')
	}
	return b.String()
}

func buildLocalJSONFilterClause(field, value string) (string, []any) {
	jpath := localJSONPathExpr(field)
	scalarExpr := `(json_type(data_json, ?) IN ('text', 'integer', 'real') AND CAST(json_extract(data_json, ?) AS TEXT) = ?)`
	arrayExpr := `(json_type(data_json, ?) = 'array' AND EXISTS (SELECT 1 FROM json_each(data_json, ?) WHERE CAST(value AS TEXT) = ?))`
	switch value {
	case "true", "false":
		boolExpr := `(json_type(data_json, ?) = ?)`
		return `(` + boolExpr + ` OR ` + scalarExpr + ` OR ` + arrayExpr + `)`, []any{jpath, value, jpath, jpath, value, jpath, jpath, value}
	default:
		return `(` + scalarExpr + ` OR ` + arrayExpr + `)`, []any{jpath, jpath, value, jpath, jpath, value}
	}
}

func buildLocalFTSQuery(raw string) string {
	tokens := strings.FieldsFunc(strings.TrimSpace(raw), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '_'
	})
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		parts = append(parts, `"`+tok+`"*`)
	}
	return strings.Join(parts, " ")
}

func extractLocalSearchText(data map[string]any, fields []string) string {
	var parts []string
	if len(fields) == 0 {
		appendLocalScalarStrings(&parts, data)
		return strings.Join(parts, " ")
	}
	for _, f := range fields {
		if val, ok := lookupLocalFieldPath(data, f); ok {
			appendLocalScalarStrings(&parts, val)
		}
	}
	return strings.Join(parts, " ")
}

func lookupLocalFieldPath(data map[string]any, path string) (any, bool) {
	var cur any = data
	for part := range strings.SplitSeq(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		next, exists := m[part]
		if !exists {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

func appendLocalScalarStrings(out *[]string, v any) {
	switch val := v.(type) {
	case string:
		if s := strings.TrimSpace(val); s != "" {
			*out = append(*out, s)
		}
	case bool:
		*out = append(*out, strconv.FormatBool(val))
	case float64:
		*out = append(*out, strconv.FormatFloat(val, 'f', -1, 64))
	case []any:
		for _, item := range val {
			appendLocalScalarStrings(out, item)
		}
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			appendLocalScalarStrings(out, val[k])
		}
	}
}
