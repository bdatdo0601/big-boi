import * as crypto from "node:crypto";
import * as fs from "node:fs/promises";
import * as path from "node:path";
import {
  DocGraphSchema,
  JsonValueSchema,
  PostDocumentSchema,
  PostFrontmatterSchema,
  PostKindSchema,
  PostSourceSchema,
  PostStatusSchema,
  type DocGraph,
  type DocGraphEdge,
  type JsonRecord,
  type PostDocument,
} from "@big-boi/schema";
import matter from "gray-matter";
import { z } from "zod";

import { computeSha256, type BigBoiRepository, type StoredDoc } from "../db/repositories.js";

const FrontmatterFieldsSchema = z
  .object({
    id: z.string().trim().min(1).optional(),
    title: z.string().trim().min(1).optional(),
    slug: z.string().trim().min(1).optional(),
    kind: PostKindSchema.optional(),
    source: PostSourceSchema.optional(),
    status: PostStatusSchema.optional(),
    publish: z.boolean().optional(),
    summary: z.string().optional(),
    tags: z.array(z.string().trim().min(1)).optional(),
    coverAssetKey: z.string().optional(),
    externalUrl: z.string().optional(),
    publishedAt: z.string().optional(),
    updatedAt: z.string().optional(),
    giscusEnabled: z.boolean().optional(),
  })
  .catchall(JsonValueSchema);

const DocFrontmatterSchema = z.object({
  title: z.string().trim().min(1).optional(),
  tags: z.array(z.string().trim().min(1)).optional(),
});

function slugify(value: string): string {
  const cleaned = value
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");

  return cleaned.length > 0 ? cleaned : "untitled";
}

export interface ParsedPostResult {
  readonly post: PostDocument;
  readonly extraFrontmatter: JsonRecord;
}

export function parsePostMarkdown(
  rawMarkdown: string,
  sourceFilePath: string,
  fallbackNowIso: string = new Date().toISOString(),
): ParsedPostResult {
  const parsed = matter(rawMarkdown);
  const parsedData = FrontmatterFieldsSchema.safeParse(parsed.data);
  const data = parsedData.success ? parsedData.data : {};

  const filenameBase = path.basename(sourceFilePath, path.extname(sourceFilePath));
  const title = data.title ?? filenameBase;
  const slug = slugify(data.slug ?? title);

  const id =
    data.id ??
    `post-${crypto.createHash("sha256").update(sourceFilePath).digest("hex").slice(0, 12)}`;

  const publish = data.publish ?? false;
  const status = data.status ?? (publish ? "published" : "draft");
  const kind = data.kind ?? "article";
  const source = data.source ?? "obsidian";

  const frontmatter = PostFrontmatterSchema.parse({
    id,
    title,
    slug,
    kind,
    source,
    status,
    publish,
    summary: data.summary,
    tags: data.tags ?? [],
    coverAssetKey: data.coverAssetKey,
    externalUrl: data.externalUrl,
    publishedAt: data.publishedAt ?? (publish ? fallbackNowIso : undefined),
    updatedAt: data.updatedAt ?? fallbackNowIso,
    giscusEnabled: data.giscusEnabled ?? true,
  });

  const bodyMdx = parsed.content.trim();
  const contentHash = computeSha256(`${JSON.stringify(frontmatter)}\n${bodyMdx}`);

  const knownKeys = new Set([
    "id",
    "title",
    "slug",
    "kind",
    "source",
    "status",
    "publish",
    "summary",
    "tags",
    "coverAssetKey",
    "externalUrl",
    "publishedAt",
    "updatedAt",
    "giscusEnabled",
  ]);

  const extraFrontmatter: JsonRecord = {};

  for (const [key, val] of Object.entries(data)) {
    if (!knownKeys.has(key)) {
      const validatedVal = JsonValueSchema.safeParse(val);

      if (validatedVal.success) {
        extraFrontmatter[key] = validatedVal.data;
      }
    }
  }

  return {
    post: PostDocumentSchema.parse({
      frontmatter,
      bodyMdx,
      sourceFilePath,
      contentHash,
      hasUnpublishedChanges: false,
    }),
    extraFrontmatter,
  };
}

export function serializePostMarkdown(
  post: PostDocument,
  extraFrontmatter: Readonly<JsonRecord> = {},
): string {
  const fm = post.frontmatter;

  const frontmatterRecord: JsonRecord = {
    ...extraFrontmatter,
    id: fm.id,
    title: fm.title,
    slug: fm.slug,
    kind: fm.kind,
    source: fm.source,
    status: fm.status,
    publish: fm.publish,
    tags: fm.tags,
    updatedAt: fm.updatedAt,
    giscusEnabled: fm.giscusEnabled,
  };

  if (fm.summary !== undefined) {
    frontmatterRecord["summary"] = fm.summary;
  }

  if (fm.coverAssetKey !== undefined) {
    frontmatterRecord["coverAssetKey"] = fm.coverAssetKey;
  }

  if (fm.externalUrl !== undefined) {
    frontmatterRecord["externalUrl"] = fm.externalUrl;
  }

  if (fm.publishedAt !== undefined) {
    frontmatterRecord["publishedAt"] = fm.publishedAt;
  }

  return matter.stringify(`${post.bodyMdx.trim()}\n`, frontmatterRecord);
}

export async function writePostAtomically(
  filePath: string,
  post: PostDocument,
  extraFrontmatter: Readonly<JsonRecord> = {},
): Promise<string> {
  const content = serializePostMarkdown(post, extraFrontmatter);
  await fs.mkdir(path.dirname(filePath), { recursive: true });
  const tmpPath = `${filePath}.${crypto.randomBytes(6).toString("hex")}.tmp`;
  await fs.writeFile(tmpPath, content, "utf8");
  await fs.rename(tmpPath, filePath);

  return computeSha256(content);
}

export function extractDocLinks(markdownBody: string): string[] {
  const targets = new Set<string>();
  const wikilinkPattern = /\[\[([^\]|#]+)(?:#[^\]|]+)?(?:\|[^\]]+)?\]\]/g;

  for (const match of markdownBody.matchAll(wikilinkPattern)) {
    const rawTarget = match[1]?.trim();

    if (rawTarget !== undefined && rawTarget.length > 0) {
      targets.add(slugify(rawTarget));
    }
  }

  const mdLinkPattern = /\[[^\]]+\]\(([^)#:\s]+\.mdx?)\)/g;

  for (const match of markdownBody.matchAll(mdLinkPattern)) {
    const rawHref = match[1]?.trim();

    if (rawHref !== undefined && rawHref.length > 0) {
      const base = path.basename(rawHref, path.extname(rawHref));
      targets.add(slugify(base));
    }
  }

  return Array.from(targets);
}

export async function collectMarkdownFiles(rootDir: string): Promise<string[]> {
  const results: string[] = [];

  async function walk(currentDir: string): Promise<void> {
    let entries;

    try {
      entries = await fs.readdir(currentDir, { withFileTypes: true });
    } catch (error) {
      console.warn(`Unable to read directory ${currentDir}`, error);

      return;
    }

    for (const entry of entries) {
      if (entry.name.startsWith(".")) {
        continue;
      }

      const fullPath = path.join(currentDir, entry.name);

      if (entry.isDirectory()) {
        await walk(fullPath);
      } else if (entry.isFile() && (entry.name.endsWith(".md") || entry.name.endsWith(".mdx"))) {
        results.push(fullPath);
      }
    }
  }

  await walk(rootDir);

  return results.sort();
}

export async function syncObsidianPostsFolder(
  postsDir: string,
  repo: BigBoiRepository,
): Promise<{ readonly syncedCount: number }> {
  const files = await collectMarkdownFiles(postsDir);
  let syncedCount = 0;

  for (const filePath of files) {
    const raw = await fs.readFile(filePath, "utf8");
    const parsed = parsePostMarkdown(raw, filePath);
    const existing = repo.getPostById(parsed.post.frontmatter.id);

    const hasUnpublishedChanges =
      existing !== null && existing.contentHash !== parsed.post.contentHash
        ? true
        : parsed.post.frontmatter.publish && parsed.post.frontmatter.status === "published"
          ? existing === null
          : false;

    await repo.upsertPost({
      ...parsed.post,
      hasUnpublishedChanges,
    });
    syncedCount += 1;
  }

  return { syncedCount };
}

export interface SyncDocsResult {
  readonly syncedCount: number;
  readonly graph: DocGraph;
}

export async function syncObsidianDocsFolder(
  docsDir: string,
  repo: BigBoiRepository,
  generatedAt: string = new Date().toISOString(),
): Promise<SyncDocsResult> {
  const files = await collectMarkdownFiles(docsDir);
  const stagedDocs: { readonly doc: StoredDoc; readonly linkSlugs: readonly string[] }[] = [];
  const slugToId = new Map<string, string>();

  for (const filePath of files) {
    const relPath = path.relative(docsDir, filePath);
    const section = path.dirname(relPath) === "." ? "root" : path.dirname(relPath);
    const raw = await fs.readFile(filePath, "utf8");
    const parsed = matter(raw);
    const docMeta = DocFrontmatterSchema.safeParse(parsed.data);
    const baseName = path.basename(filePath, path.extname(filePath));
    const title = (docMeta.success ? docMeta.data.title : undefined) ?? baseName;
    const tags = (docMeta.success ? docMeta.data.tags : undefined) ?? [];
    const slug = slugify(relPath.replace(/\.(md|mdx)$/i, ""));
    const id = slugify(baseName);
    const stat = await fs.stat(filePath);
    const bodyMdx = parsed.content.trim();

    slugToId.set(id, id);
    slugToId.set(slug, id);

    stagedDocs.push({
      doc: {
        node: {
          id,
          slug,
          title,
          section,
          tags,
          updatedAt: stat.mtime.toISOString(),
        },
        bodyMdx,
        sourceFilePath: relPath,
        contentHash: computeSha256(raw),
      },
      linkSlugs: extractDocLinks(bodyMdx),
    });
  }

  for (const item of stagedDocs) {
    const targetIds: string[] = [];

    for (const linkSlug of item.linkSlugs) {
      const targetId = slugToId.get(linkSlug);

      if (targetId !== undefined) {
        targetIds.push(targetId);
      }
    }

    await repo.upsertDoc(item.doc, targetIds);
  }

  return {
    syncedCount: stagedDocs.length,
    graph: repo.getDocGraph(generatedAt),
  };
}

export function buildDocGraphFromDocs(docs: readonly StoredDoc[], generatedAt: string): DocGraph {
  const slugToId = new Map<string, string>();

  for (const doc of docs) {
    slugToId.set(doc.node.id, doc.node.id);
    slugToId.set(doc.node.slug, doc.node.id);
  }

  const edges: DocGraphEdge[] = [];
  const seen = new Set<string>();

  for (const doc of docs) {
    for (const linkSlug of extractDocLinks(doc.bodyMdx)) {
      const targetId = slugToId.get(linkSlug);

      if (targetId !== undefined && targetId !== doc.node.id) {
        const edgeKey = `${doc.node.id}->${targetId}`;

        if (!seen.has(edgeKey)) {
          seen.add(edgeKey);
          edges.push({ source: doc.node.id, target: targetId });
        }
      }
    }
  }

  return DocGraphSchema.parse({
    generatedAt,
    nodes: docs.map((d) => d.node),
    edges,
  });
}
