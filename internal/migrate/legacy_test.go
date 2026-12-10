package migrate

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/bdatdo0601/big-boi/internal/store"
	_ "modernc.org/sqlite"
)

func TestMigrateLegacySQLiteIdempotent(t *testing.T) {
	ctx := context.Background()
	legacyPath := filepath.Join(t.TempDir(), "bigboi.db")
	db, err := sql.Open("sqlite", legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	seedSQL := `
CREATE TABLE portfolio_master (id INTEGER PRIMARY KEY, data_json TEXT NOT NULL, content_hash TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE artifacts (id TEXT PRIMARY KEY, asset_key TEXT NOT NULL, kind TEXT NOT NULL, title TEXT NOT NULL, caption TEXT, alt TEXT, url TEXT, mime_type TEXT, file_path TEXT, sha256 TEXT, width INTEGER, height INTEGER, visibility TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE resume_versions (id TEXT PRIMARY KEY, slug TEXT NOT NULL, target_company TEXT, role_title TEXT, jd_text TEXT, prompt TEXT, is_public_default INTEGER NOT NULL, base_portfolio_hash TEXT NOT NULL, resume_json TEXT NOT NULL, pdf_asset_key TEXT, page_count INTEGER NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE posts (id TEXT PRIMARY KEY, slug TEXT NOT NULL, title TEXT NOT NULL, kind TEXT NOT NULL, source TEXT NOT NULL, status TEXT NOT NULL, publish INTEGER NOT NULL, summary TEXT, tags_json TEXT NOT NULL, cover_asset_key TEXT, external_url TEXT, published_at TEXT, updated_at TEXT NOT NULL, giscus_enabled INTEGER NOT NULL, body_mdx TEXT NOT NULL, source_file_path TEXT, content_hash TEXT NOT NULL, has_unpublished_changes INTEGER NOT NULL);
CREATE TABLE docs (id TEXT PRIMARY KEY, slug TEXT NOT NULL, title TEXT NOT NULL, section TEXT NOT NULL, tags_json TEXT NOT NULL, body_mdx TEXT NOT NULL, source_file_path TEXT, content_hash TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE references_table (id TEXT PRIMARY KEY, url TEXT, title TEXT NOT NULL, description TEXT, note TEXT, image_url TEXT, media_asset_keys_json TEXT NOT NULL, tags_json TEXT NOT NULL, category TEXT, source TEXT NOT NULL, read_state TEXT NOT NULL, visibility TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE public_events (id TEXT PRIMARY KEY, type TEXT NOT NULL, source TEXT NOT NULL, title TEXT NOT NULL, summary TEXT, url TEXT, tags_json TEXT NOT NULL, timestamp TEXT NOT NULL);

INSERT INTO portfolio_master VALUES (1, '{"schemaVersion":"2.0.0","updatedAt":"2026-12-09T12:00:00Z","basic":{"name":"Sample User","label":"SWE","email":"user@example.com","website":"https://example.com","summary":"Hi","location":{"city":"NYC","countryCode":"US","region":"NY"},"profiles":[]},"work":[],"volunteer":[],"education":[],"awards":[],"publications":[],"skills":[],"languages":[],"projects":[],"interests":[],"references":[],"custom":{"affiliations":[],"bio":[],"keywordTags":[],"contacts":[]}}', 'h1', '2026-12-09T12:00:00Z');
INSERT INTO posts VALUES ('p-1', 'migrated-post', 'Migrated Post', 'article', 'obsidian', 'published', 1, 'sum', '["go"]', NULL, NULL, '2026-12-09T12:00:00Z', '2026-12-09T12:00:00Z', 1, 'Hello legacy', NULL, 'hash1', 0);
INSERT INTO references_table VALUES ('r-1', 'https://go.dev', 'Go Lang', NULL, 'note', NULL, '[]', '["go"]', 'lang', 'studio', 'unread', 'public', '2026-12-09T12:00:00Z', '2026-12-09T12:00:00Z');
INSERT INTO public_events VALUES ('e-1', 'blog.published', 'obsidian', 'Published', NULL, NULL, '["go"]', '2026-12-09T12:00:00Z');
`
	if _, err := db.Exec(seedSQL); err != nil {
		t.Fatalf("seed legacy db: %v", err)
	}
	_ = db.Close()

	targetStore, err := store.OpenLocalStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = targetStore.Close() }()
	repo := store.NewRepository(targetStore)

	sum1, err := MigrateLegacySQLite(ctx, legacyPath, repo)
	if err != nil {
		t.Fatalf("MigrateLegacySQLite #1: %v", err)
	}
	if !sum1.Portfolio || sum1.Posts != 1 || sum1.References != 1 || sum1.Events != 1 {
		t.Fatalf("unexpected summary #1: %+v", sum1)
	}

	// Second run must succeed idempotently.
	sum2, err := MigrateLegacySQLite(ctx, legacyPath, repo)
	if err != nil {
		t.Fatalf("MigrateLegacySQLite #2: %v", err)
	}
	if sum2 != sum1 {
		t.Fatalf("expected identical summary on second run: got %+v vs %+v", sum2, sum1)
	}
	posts, err := repo.ListPosts(ctx, false)
	if err != nil || len(posts) != 1 || posts[0].Title != "Migrated Post" {
		t.Fatalf("unexpected migrated posts: %+v err=%v", posts, err)
	}
}
