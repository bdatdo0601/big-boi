import * as crypto from "node:crypto";
import type { DatabaseSync, SQLOutputValue } from "node:sqlite";
import {
  ArtifactSchema,
  DocGraphSchema,
  DocNodeSchema,
  MasterPortfolioSchema,
  PostDocumentSchema,
  PublicEventSchema,
  PublicPortfolioSchema,
  ReferenceSchema,
  ResumeVersionSchema,
  type Artifact,
  type DocGraph,
  type DocNode,
  type MasterPortfolio,
  type PostDocument,
  type PublicEvent,
  type PublicPortfolio,
  type Reference,
  type ResumeVersion,
} from "@big-boi/schema";
import { z } from "zod";

const PortfolioRowSchema = z.object({
  data_json: z.string(),
  content_hash: z.string(),
  updated_at: z.string(),
});

const ArtifactRowSchema = z.object({
  id: z.string(),
  asset_key: z.string(),
  kind: z.string(),
  title: z.string(),
  caption: z.string().nullable(),
  alt: z.string().nullable(),
  url: z.string().nullable(),
  mime_type: z.string().nullable(),
  file_path: z.string().nullable(),
  sha256: z.string().nullable(),
  width: z.number().nullable(),
  height: z.number().nullable(),
  visibility: z.string(),
  created_at: z.string(),
});

const ResumeVersionRowSchema = z.object({
  id: z.string(),
  slug: z.string(),
  target_company: z.string().nullable(),
  role_title: z.string().nullable(),
  jd_text: z.string().nullable(),
  prompt: z.string().nullable(),
  is_public_default: z.number(),
  base_portfolio_hash: z.string(),
  resume_json: z.string(),
  pdf_asset_key: z.string().nullable(),
  page_count: z.number(),
  created_at: z.string(),
  updated_at: z.string(),
});

const PostRowSchema = z.object({
  id: z.string(),
  slug: z.string(),
  title: z.string(),
  kind: z.string(),
  source: z.string(),
  status: z.string(),
  publish: z.number(),
  summary: z.string().nullable(),
  tags_json: z.string(),
  cover_asset_key: z.string().nullable(),
  external_url: z.string().nullable(),
  published_at: z.string().nullable(),
  updated_at: z.string(),
  giscus_enabled: z.number(),
  body_mdx: z.string(),
  source_file_path: z.string().nullable(),
  content_hash: z.string(),
  last_published_hash: z.string().nullable(),
  has_unpublished_changes: z.number(),
});

const DocRowSchema = z.object({
  id: z.string(),
  slug: z.string(),
  title: z.string(),
  section: z.string(),
  tags_json: z.string(),
  body_mdx: z.string(),
  source_file_path: z.string().nullable(),
  content_hash: z.string(),
  updated_at: z.string(),
});

const DocEdgeRowSchema = z.object({
  source_id: z.string(),
  target_id: z.string(),
});

const ReferenceRowSchema = z.object({
  id: z.string(),
  url: z.string().nullable(),
  title: z.string(),
  description: z.string().nullable(),
  note: z.string().nullable(),
  image_url: z.string().nullable(),
  media_asset_keys_json: z.string(),
  tags_json: z.string(),
  category: z.string().nullable(),
  source: z.string(),
  read_state: z.string(),
  visibility: z.string(),
  created_at: z.string(),
  updated_at: z.string(),
});

const PublicEventRowSchema = z.object({
  id: z.string(),
  type: z.string(),
  source: z.string(),
  title: z.string(),
  summary: z.string().nullable(),
  url: z.string().nullable(),
  tags_json: z.string(),
  timestamp: z.string(),
});

const EmbeddingRowSchema = z.object({
  entity_type: z.string(),
  entity_id: z.string(),
  chunk_index: z.number(),
  text: z.string(),
  vector_json: z.string(),
});

const FtsIdRowSchema = z.object({
  id: z.string(),
});

const KvRowSchema = z.object({
  value: z.string(),
});

const StringArraySchema = z.array(z.string());
const NumberArraySchema = z.array(z.number());

export interface StoredArtifact extends Artifact {
  readonly mimeType?: string | undefined;
  readonly filePath?: string | undefined;
  readonly sha256?: string | undefined;
}

export interface StoredDoc {
  readonly node: DocNode;
  readonly bodyMdx: string;
  readonly sourceFilePath?: string | undefined;
  readonly contentHash: string;
}

export interface KnowledgeSearchHit {
  readonly entityType: "post" | "doc" | "reference" | "portfolio";
  readonly entityId: string;
  readonly title: string;
  readonly snippet: string;
  readonly score: number;
}

export interface Embedder {
  embed(text: string): Promise<readonly number[]>;
}

const HASH_VECTOR_DIMENSIONS = 64;

export function createDeterministicHashEmbedder(): Embedder {
  return {
    async embed(text: string): Promise<readonly number[]> {
      const vector = Array.from({ length: HASH_VECTOR_DIMENSIONS }, () => 0);

      const tokens = text
        .toLowerCase()
        .split(/[^a-z0-9]+/)
        .filter((token) => token.length > 1);

      for (const token of tokens) {
        const digest = crypto.createHash("sha256").update(token, "utf8").digest();
        const firstByte = digest[0] ?? 0;
        const secondByte = digest[1] ?? 0;
        const bucket = firstByte % HASH_VECTOR_DIMENSIONS;
        const sign = secondByte % 2 === 0 ? 1 : -1;
        vector[bucket] = (vector[bucket] ?? 0) + sign;
      }

      const norm = Math.hypot(...vector);

      if (norm === 0) {
        return vector;
      }

      return vector.map((val) => val / norm);
    },
  };
}

function cosineSimilarity(a: readonly number[], b: readonly number[]): number {
  const len = Math.min(a.length, b.length);
  let dot = 0;
  let normA = 0;
  let normB = 0;

  for (let i = 0; i < len; i += 1) {
    const va = a[i] ?? 0;
    const vb = b[i] ?? 0;
    dot += va * vb;
    normA += va * va;
    normB += vb * vb;
  }

  const denom = Math.sqrt(normA) * Math.sqrt(normB);

  if (denom === 0) {
    return 0;
  }

  return dot / denom;
}

export function computeSha256(content: string): string {
  return `sha256:${crypto.createHash("sha256").update(content, "utf8").digest("hex")}`;
}

function sanitizeFtsQuery(rawQuery: string): string {
  const tokens = rawQuery
    .trim()
    .split(/[^a-zA-Z0-9_-]+/)
    .filter((token) => token.length > 0);

  if (tokens.length === 0) {
    return "";
  }

  return tokens.map((token) => `"${token}"*`).join(" OR ");
}

function rowToPostDocument(rawRow: Record<string, SQLOutputValue>): PostDocument {
  const row = PostRowSchema.parse(rawRow);
  const tags = StringArraySchema.parse(JSON.parse(row.tags_json));

  return PostDocumentSchema.parse({
    frontmatter: {
      id: row.id,
      title: row.title,
      slug: row.slug,
      kind: row.kind,
      source: row.source,
      status: row.status,
      publish: row.publish === 1,
      summary: row.summary ?? undefined,
      tags,
      coverAssetKey: row.cover_asset_key ?? undefined,
      externalUrl: row.external_url ?? undefined,
      publishedAt: row.published_at ?? undefined,
      updatedAt: row.updated_at,
      giscusEnabled: row.giscus_enabled === 1,
    },
    bodyMdx: row.body_mdx,
    sourceFilePath: row.source_file_path ?? undefined,
    contentHash: row.content_hash,
    hasUnpublishedChanges: row.has_unpublished_changes === 1,
  });
}

function rowToReference(rawRow: Record<string, SQLOutputValue>): Reference {
  const row = ReferenceRowSchema.parse(rawRow);
  const mediaAssetKeys = StringArraySchema.parse(JSON.parse(row.media_asset_keys_json));
  const tags = StringArraySchema.parse(JSON.parse(row.tags_json));

  return ReferenceSchema.parse({
    id: row.id,
    url: row.url ?? undefined,
    title: row.title,
    description: row.description ?? undefined,
    note: row.note ?? undefined,
    imageUrl: row.image_url ?? undefined,
    mediaAssetKeys,
    tags,
    category: row.category ?? undefined,
    source: row.source,
    readState: row.read_state,
    visibility: row.visibility,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  });
}

function rowToArtifact(rawRow: Record<string, SQLOutputValue>): StoredArtifact {
  const row = ArtifactRowSchema.parse(rawRow);

  const parsed = ArtifactSchema.parse({
    id: row.id,
    assetKey: row.asset_key,
    kind: row.kind,
    title: row.title,
    caption: row.caption ?? undefined,
    alt: row.alt ?? undefined,
    url: row.url ?? undefined,
    width: row.width ?? undefined,
    height: row.height ?? undefined,
    visibility: row.visibility,
    createdAt: row.created_at,
  });

  const stored: StoredArtifact = {
    ...parsed,
    mimeType: row.mime_type ?? undefined,
    filePath: row.file_path ?? undefined,
    sha256: row.sha256 ?? undefined,
  };

  return stored;
}

function rowToResumeVersion(rawRow: Record<string, SQLOutputValue>): ResumeVersion {
  const row = ResumeVersionRowSchema.parse(rawRow);
  const resumeParsed: PublicPortfolio = PublicPortfolioSchema.parse(JSON.parse(row.resume_json));

  return ResumeVersionSchema.parse({
    id: row.id,
    slug: row.slug,
    targetCompany: row.target_company ?? undefined,
    roleTitle: row.role_title ?? undefined,
    jdText: row.jd_text ?? undefined,
    prompt: row.prompt ?? undefined,
    isPublicDefault: row.is_public_default === 1,
    basePortfolioHash: row.base_portfolio_hash,
    resume: resumeParsed,
    pdfAssetKey: row.pdf_asset_key ?? undefined,
    pageCount: row.page_count,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  });
}

export class BigBoiRepository {
  private readonly db: DatabaseSync;
  private readonly embedder: Embedder;

  constructor(db: DatabaseSync, embedder: Embedder = createDeterministicHashEmbedder()) {
    this.db = db;
    this.embedder = embedder;
  }

  public getPortfolio(): {
    readonly portfolio: MasterPortfolio;
    readonly contentHash: string;
  } | null {
    const raw = this.db
      .prepare("SELECT data_json, content_hash, updated_at FROM portfolio_master WHERE id = 1")
      .get();

    if (raw === undefined) {
      return null;
    }

    const row = PortfolioRowSchema.parse(raw);
    const portfolio = MasterPortfolioSchema.parse(JSON.parse(row.data_json));

    return { portfolio, contentHash: row.content_hash };
  }

  public async savePortfolio(portfolio: MasterPortfolio): Promise<string> {
    const validated = MasterPortfolioSchema.parse(portfolio);
    const serialized = JSON.stringify(validated);
    const contentHash = computeSha256(serialized);

    this.db
      .prepare(
        `INSERT INTO portfolio_master (id, data_json, content_hash, updated_at)
         VALUES (1, ?, ?, ?)
         ON CONFLICT(id) DO UPDATE SET
           data_json = excluded.data_json,
           content_hash = excluded.content_hash,
           updated_at = excluded.updated_at`,
      )
      .run(serialized, contentHash, validated.updatedAt);

    const searchText = [
      validated.basic.name,
      validated.basic.label,
      validated.basic.summary,
      ...validated.work.flatMap((w) => [w.company, w.position, w.summary, ...w.highlights]),
      ...validated.projects.flatMap((p) => [p.name, p.description, ...p.highlights]),
    ].join("\n");

    await this.upsertEmbedding("portfolio", "master", searchText, validated.updatedAt);

    return contentHash;
  }

  public saveArtifact(artifact: StoredArtifact): StoredArtifact {
    const validated = ArtifactSchema.parse(artifact);

    this.db
      .prepare(
        `INSERT INTO artifacts (
           id, asset_key, kind, title, caption, alt, url, mime_type, file_path,
           sha256, width, height, visibility, created_at
         ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT(id) DO UPDATE SET
           asset_key = excluded.asset_key,
           kind = excluded.kind,
           title = excluded.title,
           caption = excluded.caption,
           alt = excluded.alt,
           url = excluded.url,
           mime_type = excluded.mime_type,
           file_path = excluded.file_path,
           sha256 = excluded.sha256,
           width = excluded.width,
           height = excluded.height,
           visibility = excluded.visibility`,
      )
      .run(
        validated.id,
        validated.assetKey,
        validated.kind,
        validated.title,
        validated.caption ?? null,
        validated.alt ?? null,
        validated.url ?? null,
        artifact.mimeType ?? null,
        artifact.filePath ?? null,
        artifact.sha256 ?? null,
        validated.width ?? null,
        validated.height ?? null,
        validated.visibility,
        validated.createdAt,
      );

    return artifact;
  }

  public listArtifacts(visibility?: "private" | "public"): StoredArtifact[] {
    const rows =
      visibility !== undefined
        ? this.db
            .prepare("SELECT * FROM artifacts WHERE visibility = ? ORDER BY created_at DESC")
            .all(visibility)
        : this.db.prepare("SELECT * FROM artifacts ORDER BY created_at DESC").all();

    return rows.map((row) => rowToArtifact(row));
  }

  public getArtifactByKey(assetKey: string): StoredArtifact | null {
    const row = this.db.prepare("SELECT * FROM artifacts WHERE asset_key = ?").get(assetKey);

    if (row === undefined) {
      return null;
    }

    return rowToArtifact(row);
  }

  public saveResumeVersion(version: ResumeVersion): ResumeVersion {
    const validated = ResumeVersionSchema.parse(version);

    if (validated.isPublicDefault) {
      this.db.prepare("UPDATE resume_versions SET is_public_default = 0").run();
    }

    this.db
      .prepare(
        `INSERT INTO resume_versions (
           id, slug, target_company, role_title, jd_text, prompt,
           is_public_default, base_portfolio_hash, resume_json, pdf_asset_key,
           page_count, created_at, updated_at
         ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT(id) DO UPDATE SET
           slug = excluded.slug,
           target_company = excluded.target_company,
           role_title = excluded.role_title,
           jd_text = excluded.jd_text,
           prompt = excluded.prompt,
           is_public_default = excluded.is_public_default,
           base_portfolio_hash = excluded.base_portfolio_hash,
           resume_json = excluded.resume_json,
           pdf_asset_key = excluded.pdf_asset_key,
           page_count = excluded.page_count,
           updated_at = excluded.updated_at`,
      )
      .run(
        validated.id,
        validated.slug,
        validated.targetCompany ?? null,
        validated.roleTitle ?? null,
        validated.jdText ?? null,
        validated.prompt ?? null,
        validated.isPublicDefault ? 1 : 0,
        validated.basePortfolioHash,
        JSON.stringify(validated.resume),
        validated.pdfAssetKey ?? null,
        validated.pageCount,
        validated.createdAt,
        validated.updatedAt,
      );

    return validated;
  }

  public listResumeVersions(): ResumeVersion[] {
    const rows = this.db.prepare("SELECT * FROM resume_versions ORDER BY updated_at DESC").all();

    return rows.map((row) => rowToResumeVersion(row));
  }

  public getPublicDefaultResume(): ResumeVersion | null {
    const row = this.db
      .prepare("SELECT * FROM resume_versions WHERE is_public_default = 1 LIMIT 1")
      .get();

    if (row === undefined) {
      return null;
    }

    return rowToResumeVersion(row);
  }

  public getResumeVersionById(id: string): ResumeVersion | null {
    const row = this.db.prepare("SELECT * FROM resume_versions WHERE id = ?").get(id);

    if (row === undefined) {
      return null;
    }

    return rowToResumeVersion(row);
  }

  public async upsertPost(post: PostDocument, lastPublishedHash?: string): Promise<PostDocument> {
    const validated = PostDocumentSchema.parse(post);
    const fm = validated.frontmatter;
    const isPublished = fm.publish && fm.status === "published";
    const resolvedPublishedHash = lastPublishedHash ?? (isPublished ? validated.contentHash : null);

    this.db
      .prepare(
        `INSERT INTO posts (
           id, slug, title, kind, source, status, publish, summary, tags_json,
           cover_asset_key, external_url, published_at, updated_at, giscus_enabled,
           body_mdx, source_file_path, content_hash, last_published_hash, has_unpublished_changes
         ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT(id) DO UPDATE SET
           slug = excluded.slug,
           title = excluded.title,
           kind = excluded.kind,
           source = excluded.source,
           status = excluded.status,
           publish = excluded.publish,
           summary = excluded.summary,
           tags_json = excluded.tags_json,
           cover_asset_key = excluded.cover_asset_key,
           external_url = excluded.external_url,
           published_at = excluded.published_at,
           updated_at = excluded.updated_at,
           giscus_enabled = excluded.giscus_enabled,
           body_mdx = excluded.body_mdx,
           source_file_path = excluded.source_file_path,
           content_hash = excluded.content_hash,
           last_published_hash = COALESCE(excluded.last_published_hash, posts.last_published_hash),
           has_unpublished_changes = excluded.has_unpublished_changes`,
      )
      .run(
        fm.id,
        fm.slug,
        fm.title,
        fm.kind,
        fm.source,
        fm.status,
        fm.publish ? 1 : 0,
        fm.summary ?? null,
        JSON.stringify(fm.tags),
        fm.coverAssetKey ?? null,
        fm.externalUrl ?? null,
        fm.publishedAt ?? null,
        fm.updatedAt,
        fm.giscusEnabled ? 1 : 0,
        validated.bodyMdx,
        validated.sourceFilePath ?? null,
        validated.contentHash,
        resolvedPublishedHash,
        validated.hasUnpublishedChanges ? 1 : 0,
      );

    this.db.prepare("DELETE FROM posts_fts WHERE id = ?").run(fm.id);
    this.db
      .prepare("INSERT INTO posts_fts (id, title, summary, tags, body_mdx) VALUES (?, ?, ?, ?, ?)")
      .run(fm.id, fm.title, fm.summary ?? "", fm.tags.join(" "), validated.bodyMdx);

    await this.upsertEmbedding(
      "post",
      fm.id,
      `${fm.title}\n${fm.summary ?? ""}\n${fm.tags.join(" ")}\n${validated.bodyMdx}`,
      fm.updatedAt,
    );

    return validated;
  }

  public listPosts(onlyPublished = false): PostDocument[] {
    const rows = onlyPublished
      ? this.db
          .prepare(
            "SELECT * FROM posts WHERE publish = 1 AND status = 'published' ORDER BY COALESCE(published_at, updated_at) DESC",
          )
          .all()
      : this.db.prepare("SELECT * FROM posts ORDER BY updated_at DESC").all();

    return rows.map((row) => rowToPostDocument(row));
  }

  public getPostById(id: string): PostDocument | null {
    const row = this.db.prepare("SELECT * FROM posts WHERE id = ?").get(id);

    if (row === undefined) {
      return null;
    }

    return rowToPostDocument(row);
  }

  public markPostsPublished(publishedAt: string): void {
    this.db
      .prepare(
        `UPDATE posts
         SET last_published_hash = content_hash,
             has_unpublished_changes = 0,
             published_at = COALESCE(published_at, ?)
         WHERE publish = 1 AND status = 'published'`,
      )
      .run(publishedAt);
  }

  public async upsertDoc(doc: StoredDoc, linkedDocIds: readonly string[]): Promise<StoredDoc> {
    const validatedNode = DocNodeSchema.parse(doc.node);
    const updatedAt = validatedNode.updatedAt ?? new Date().toISOString();

    this.db
      .prepare(
        `INSERT INTO docs (id, slug, title, section, tags_json, body_mdx, source_file_path, content_hash, updated_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT(id) DO UPDATE SET
           slug = excluded.slug,
           title = excluded.title,
           section = excluded.section,
           tags_json = excluded.tags_json,
           body_mdx = excluded.body_mdx,
           source_file_path = excluded.source_file_path,
           content_hash = excluded.content_hash,
           updated_at = excluded.updated_at`,
      )
      .run(
        validatedNode.id,
        validatedNode.slug,
        validatedNode.title,
        validatedNode.section,
        JSON.stringify(validatedNode.tags),
        doc.bodyMdx,
        doc.sourceFilePath ?? null,
        doc.contentHash,
        updatedAt,
      );

    this.db.prepare("DELETE FROM docs_fts WHERE id = ?").run(validatedNode.id);
    this.db
      .prepare("INSERT INTO docs_fts (id, title, section, tags, body_mdx) VALUES (?, ?, ?, ?, ?)")
      .run(
        validatedNode.id,
        validatedNode.title,
        validatedNode.section,
        validatedNode.tags.join(" "),
        doc.bodyMdx,
      );

    this.db.prepare("DELETE FROM doc_edges WHERE source_id = ?").run(validatedNode.id);

    const insertEdge = this.db.prepare(
      "INSERT OR IGNORE INTO doc_edges (source_id, target_id) VALUES (?, ?)",
    );

    for (const targetId of linkedDocIds) {
      if (targetId !== validatedNode.id) {
        insertEdge.run(validatedNode.id, targetId);
      }
    }

    await this.upsertEmbedding(
      "doc",
      validatedNode.id,
      `${validatedNode.title}\n${validatedNode.section}\n${doc.bodyMdx}`,
      updatedAt,
    );

    return doc;
  }

  public listDocs(): StoredDoc[] {
    const rows = this.db.prepare("SELECT * FROM docs ORDER BY section ASC, title ASC").all();

    return rows.map((raw) => {
      const row = DocRowSchema.parse(raw);
      const tags = StringArraySchema.parse(JSON.parse(row.tags_json));

      return {
        node: DocNodeSchema.parse({
          id: row.id,
          slug: row.slug,
          title: row.title,
          section: row.section,
          tags,
          updatedAt: row.updated_at,
        }),
        bodyMdx: row.body_mdx,
        sourceFilePath: row.source_file_path ?? undefined,
        contentHash: row.content_hash,
      };
    });
  }

  public getDocGraph(generatedAt: string): DocGraph {
    const docs = this.listDocs();
    const edgeRows = this.db.prepare("SELECT source_id, target_id FROM doc_edges").all();

    const edges = edgeRows.map((raw) => {
      const row = DocEdgeRowSchema.parse(raw);

      return { source: row.source_id, target: row.target_id };
    });

    return DocGraphSchema.parse({
      generatedAt,
      nodes: docs.map((d) => d.node),
      edges,
    });
  }

  public async upsertReference(reference: Reference): Promise<Reference> {
    const validated = ReferenceSchema.parse(reference);

    this.db
      .prepare(
        `INSERT INTO references_table (
           id, url, title, description, note, image_url, media_asset_keys_json,
           tags_json, category, source, read_state, visibility, created_at, updated_at
         ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT(id) DO UPDATE SET
           url = excluded.url,
           title = excluded.title,
           description = excluded.description,
           note = excluded.note,
           image_url = excluded.image_url,
           media_asset_keys_json = excluded.media_asset_keys_json,
           tags_json = excluded.tags_json,
           category = excluded.category,
           read_state = excluded.read_state,
           visibility = excluded.visibility,
           updated_at = excluded.updated_at`,
      )
      .run(
        validated.id,
        validated.url ?? null,
        validated.title,
        validated.description ?? null,
        validated.note ?? null,
        validated.imageUrl ?? null,
        JSON.stringify(validated.mediaAssetKeys),
        JSON.stringify(validated.tags),
        validated.category ?? null,
        validated.source,
        validated.readState,
        validated.visibility,
        validated.createdAt,
        validated.updatedAt,
      );

    this.db.prepare("DELETE FROM references_fts WHERE id = ?").run(validated.id);
    this.db
      .prepare(
        "INSERT INTO references_fts (id, title, description, note, tags, url) VALUES (?, ?, ?, ?, ?, ?)",
      )
      .run(
        validated.id,
        validated.title,
        validated.description ?? "",
        validated.note ?? "",
        validated.tags.join(" "),
        validated.url ?? "",
      );

    await this.upsertEmbedding(
      "reference",
      validated.id,
      `${validated.title}\n${validated.description ?? ""}\n${validated.note ?? ""}\n${validated.tags.join(" ")}`,
      validated.updatedAt,
    );

    return validated;
  }

  public listReferences(visibility?: "private" | "public"): Reference[] {
    const rows =
      visibility !== undefined
        ? this.db
            .prepare("SELECT * FROM references_table WHERE visibility = ? ORDER BY updated_at DESC")
            .all(visibility)
        : this.db.prepare("SELECT * FROM references_table ORDER BY updated_at DESC").all();

    return rows.map((row) => rowToReference(row));
  }

  public getReferenceById(id: string): Reference | null {
    const row = this.db.prepare("SELECT * FROM references_table WHERE id = ?").get(id);

    if (row === undefined) {
      return null;
    }

    return rowToReference(row);
  }

  public savePublicEvent(event: PublicEvent): PublicEvent {
    const validated = PublicEventSchema.parse(event);

    this.db
      .prepare(
        `INSERT INTO public_events (id, type, source, title, summary, url, tags_json, timestamp)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT(id) DO UPDATE SET
           type = excluded.type,
           source = excluded.source,
           title = excluded.title,
           summary = excluded.summary,
           url = excluded.url,
           tags_json = excluded.tags_json,
           timestamp = excluded.timestamp`,
      )
      .run(
        validated.id,
        validated.type,
        validated.source,
        validated.title,
        validated.summary ?? null,
        validated.url ?? null,
        JSON.stringify(validated.tags),
        validated.timestamp,
      );

    return validated;
  }

  public countPublicEvents(): number {
    const row = this.db.prepare("SELECT COUNT(*) AS count FROM public_events").get();
    const parsed = z.object({ count: z.number() }).parse(row);

    return parsed.count;
  }

  public listPublicEvents(limit = 100, offset = 0): PublicEvent[] {
    const rows = this.db
      .prepare("SELECT * FROM public_events ORDER BY timestamp DESC LIMIT ? OFFSET ?")
      .all(limit, offset);

    return rows.map((raw) => {
      const row = PublicEventRowSchema.parse(raw);
      const tags = StringArraySchema.parse(JSON.parse(row.tags_json));

      return PublicEventSchema.parse({
        id: row.id,
        type: row.type,
        source: row.source,
        title: row.title,
        summary: row.summary ?? undefined,
        url: row.url ?? undefined,
        tags,
        timestamp: row.timestamp,
      });
    });
  }

  public getKvState(key: string): string | null {
    const row = this.db.prepare("SELECT value FROM kv_state WHERE key = ?").get(key);

    if (row === undefined) {
      return null;
    }

    return KvRowSchema.parse(row).value;
  }

  public setKvState(key: string, value: string, updatedAt: string): void {
    this.db
      .prepare(
        `INSERT INTO kv_state (key, value, updated_at)
         VALUES (?, ?, ?)
         ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
      )
      .run(key, value, updatedAt);
  }

  public async knowledgeSearch(query: string, limit = 10): Promise<KnowledgeSearchHit[]> {
    const ftsQuery = sanitizeFtsQuery(query);
    const scoreMap = new Map<string, { hit: KnowledgeSearchHit }>();

    if (ftsQuery.length > 0) {
      const postIds = this.db
        .prepare("SELECT id FROM posts_fts WHERE posts_fts MATCH ? LIMIT ?")
        .all(ftsQuery, limit);

      for (const raw of postIds) {
        const id = FtsIdRowSchema.parse(raw).id;
        const post = this.getPostById(id);

        if (post !== null) {
          scoreMap.set(`post:${id}`, {
            hit: {
              entityType: "post",
              entityId: id,
              title: post.frontmatter.title,
              snippet: (post.frontmatter.summary ?? post.bodyMdx).slice(0, 180),
              score: 1.0,
            },
          });
        }
      }

      const refIds = this.db
        .prepare("SELECT id FROM references_fts WHERE references_fts MATCH ? LIMIT ?")
        .all(ftsQuery, limit);

      for (const raw of refIds) {
        const id = FtsIdRowSchema.parse(raw).id;
        const ref = this.getReferenceById(id);

        if (ref !== null) {
          scoreMap.set(`reference:${id}`, {
            hit: {
              entityType: "reference",
              entityId: id,
              title: ref.title,
              snippet: (ref.description ?? ref.note ?? ref.url ?? "").slice(0, 180),
              score: 1.0,
            },
          });
        }
      }

      const docIds = this.db
        .prepare("SELECT id FROM docs_fts WHERE docs_fts MATCH ? LIMIT ?")
        .all(ftsQuery, limit);

      for (const raw of docIds) {
        const id = FtsIdRowSchema.parse(raw).id;
        const doc = this.listDocs().find((item) => item.node.id === id);

        if (doc !== undefined) {
          scoreMap.set(`doc:${id}`, {
            hit: {
              entityType: "doc",
              entityId: id,
              title: doc.node.title,
              snippet: doc.bodyMdx.slice(0, 180),
              score: 1.0,
            },
          });
        }
      }
    }

    const queryVector = await this.embedder.embed(query);
    const embeddingRows = this.db.prepare("SELECT * FROM embeddings").all();

    for (const raw of embeddingRows) {
      const row = EmbeddingRowSchema.parse(raw);
      const vector = NumberArraySchema.parse(JSON.parse(row.vector_json));
      const sim = cosineSimilarity(queryVector, vector);

      if (sim > 0.15) {
        const key = `${row.entity_type}:${row.entity_id}`;
        const existing = scoreMap.get(key);

        if (existing !== undefined) {
          scoreMap.set(key, {
            hit: {
              ...existing.hit,
              score: existing.hit.score + sim,
            },
          });
        } else {
          const entityType =
            row.entity_type === "post" ||
            row.entity_type === "doc" ||
            row.entity_type === "reference" ||
            row.entity_type === "portfolio"
              ? row.entity_type
              : "doc";

          scoreMap.set(key, {
            hit: {
              entityType,
              entityId: row.entity_id,
              title: `${entityType}:${row.entity_id}`,
              snippet: row.text.slice(0, 180),
              score: sim,
            },
          });
        }
      }
    }

    return Array.from(scoreMap.values())
      .map((entry) => entry.hit)
      .sort((a, b) => b.score - a.score)
      .slice(0, limit);
  }

  private async upsertEmbedding(
    entityType: string,
    entityId: string,
    text: string,
    updatedAt: string,
  ): Promise<void> {
    const vector = await this.embedder.embed(text);

    this.db
      .prepare(
        `INSERT INTO embeddings (entity_type, entity_id, chunk_index, text, vector_json, updated_at)
         VALUES (?, ?, 0, ?, ?, ?)
         ON CONFLICT(entity_type, entity_id, chunk_index) DO UPDATE SET
           text = excluded.text,
           vector_json = excluded.vector_json,
           updated_at = excluded.updated_at`,
      )
      .run(entityType, entityId, text, JSON.stringify(vector), updatedAt);
  }
}
