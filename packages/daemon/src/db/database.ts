import { DatabaseSync } from "node:sqlite";

const SCHEMA_SQL = `
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS portfolio_master (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  data_json TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS artifacts (
  id TEXT PRIMARY KEY,
  asset_key TEXT NOT NULL UNIQUE,
  kind TEXT NOT NULL,
  title TEXT NOT NULL,
  caption TEXT,
  alt TEXT,
  url TEXT,
  mime_type TEXT,
  file_path TEXT,
  sha256 TEXT,
  width INTEGER,
  height INTEGER,
  visibility TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS resume_versions (
  id TEXT PRIMARY KEY,
  slug TEXT NOT NULL UNIQUE,
  target_company TEXT,
  role_title TEXT,
  jd_text TEXT,
  prompt TEXT,
  is_public_default INTEGER NOT NULL DEFAULT 0,
  base_portfolio_hash TEXT NOT NULL,
  resume_json TEXT NOT NULL,
  pdf_asset_key TEXT,
  page_count INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS posts (
  id TEXT PRIMARY KEY,
  slug TEXT NOT NULL UNIQUE,
  title TEXT NOT NULL,
  kind TEXT NOT NULL,
  source TEXT NOT NULL,
  status TEXT NOT NULL,
  publish INTEGER NOT NULL DEFAULT 0,
  summary TEXT,
  tags_json TEXT NOT NULL,
  cover_asset_key TEXT,
  external_url TEXT,
  published_at TEXT,
  updated_at TEXT NOT NULL,
  giscus_enabled INTEGER NOT NULL DEFAULT 1,
  body_mdx TEXT NOT NULL,
  source_file_path TEXT,
  content_hash TEXT NOT NULL,
  last_published_hash TEXT,
  has_unpublished_changes INTEGER NOT NULL DEFAULT 0
);

CREATE VIRTUAL TABLE IF NOT EXISTS posts_fts USING fts5(
  id UNINDEXED,
  title,
  summary,
  tags,
  body_mdx
);

CREATE TABLE IF NOT EXISTS docs (
  id TEXT PRIMARY KEY,
  slug TEXT NOT NULL UNIQUE,
  title TEXT NOT NULL,
  section TEXT NOT NULL,
  tags_json TEXT NOT NULL,
  body_mdx TEXT NOT NULL,
  source_file_path TEXT,
  content_hash TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE VIRTUAL TABLE IF NOT EXISTS docs_fts USING fts5(
  id UNINDEXED,
  title,
  section,
  tags,
  body_mdx
);

CREATE TABLE IF NOT EXISTS doc_edges (
  source_id TEXT NOT NULL,
  target_id TEXT NOT NULL,
  PRIMARY KEY (source_id, target_id)
);

CREATE TABLE IF NOT EXISTS references_table (
  id TEXT PRIMARY KEY,
  url TEXT,
  title TEXT NOT NULL,
  description TEXT,
  note TEXT,
  image_url TEXT,
  media_asset_keys_json TEXT NOT NULL,
  tags_json TEXT NOT NULL,
  category TEXT,
  source TEXT NOT NULL,
  read_state TEXT NOT NULL,
  visibility TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE VIRTUAL TABLE IF NOT EXISTS references_fts USING fts5(
  id UNINDEXED,
  title,
  description,
  note,
  tags,
  url
);

CREATE TABLE IF NOT EXISTS embeddings (
  entity_type TEXT NOT NULL,
  entity_id TEXT NOT NULL,
  chunk_index INTEGER NOT NULL,
  text TEXT NOT NULL,
  vector_json TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (entity_type, entity_id, chunk_index)
);

CREATE TABLE IF NOT EXISTS public_events (
  id TEXT PRIMARY KEY,
  type TEXT NOT NULL,
  source TEXT NOT NULL,
  title TEXT NOT NULL,
  summary TEXT,
  url TEXT,
  tags_json TEXT NOT NULL,
  timestamp TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS kv_state (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
`;

export function openBigBoiDatabase(dbPath: string): DatabaseSync {
  const db = new DatabaseSync(dbPath);
  db.exec(SCHEMA_SQL);

  return db;
}
