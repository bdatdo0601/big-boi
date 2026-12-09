import * as crypto from "node:crypto";
import * as fs from "node:fs/promises";
import * as path from "node:path";
import {
  ChangelogEntrySchema,
  JsonValueSchema,
  MasterPortfolioSchema,
  PostDocumentSchema,
  PublicEventSchema,
  ReferenceSchema,
  type ChangelogEntry,
  type JsonValue,
  type MasterPortfolio,
  type PostDocument,
  type PublicEvent,
  type Reference,
} from "@big-boi/schema";
import { z } from "zod";

import { syncObsidianDocsFolder, type SyncDocsResult } from "../content/obsidian-sync.js";
import { computeSha256, type BigBoiRepository, type StoredArtifact } from "../db/repositories.js";

const LegacyResumeRawSchema = z.object({
  basic: z.object({
    name: z.string(),
    label: z.string(),
    picture: z.string().optional(),
    email: z.string(),
    phone: z.string().default(""),
    website: z.string().default("https://datbdo.com"),
    summary: z.string().default(""),
    location: z.object({
      address: z.string().default(""),
      postalCode: z.string().default(""),
      city: z.string().default(""),
      countryCode: z.string().default("US"),
      region: z.string().default(""),
    }),
    profiles: z
      .array(
        z.object({
          network: z.string(),
          username: z.string(),
          url: z.string(),
        }),
      )
      .default([]),
  }),
  work: z
    .array(
      z.object({
        company: z.string(),
        icon: z.string().optional(),
        position: z.string(),
        website: z.string().optional(),
        startDate: z.string(),
        endDate: z.string(),
        summary: z.string().default(""),
        highlights: z.array(z.string()).default([]),
      }),
    )
    .default([]),
  volunteer: z
    .array(
      z.object({
        organization: z.string(),
        position: z.string(),
        website: z.string().optional(),
        startDate: z.string(),
        endDate: z.string(),
        summary: z.string().default(""),
        highlights: z.array(z.string()).default([]),
      }),
    )
    .default([]),
  education: z
    .array(
      z.object({
        institution: z.string(),
        area: z.string(),
        studyType: z.string(),
        startDate: z.string(),
        endDate: z.string(),
        gpa: z.string().default(""),
        minors: z.array(z.string()).default([]),
        courses: z.array(z.string()).default([]),
      }),
    )
    .default([]),
  awards: z
    .array(
      z.object({
        title: z.string(),
        entity: z.string(),
        year: z.string(),
        snippet: z.string().default(""),
      }),
    )
    .default([]),
  publications: z
    .array(
      z.object({
        name: z.string().default("Publication"),
        publisher: z.string().optional(),
        releaseDate: z.string().optional(),
        website: z.string().optional(),
        summary: z.string().optional(),
      }),
    )
    .default([]),
  skills: z
    .array(
      z.object({
        name: z.string(),
        level: z.string().default("Intermediate"),
        keywords: z.array(z.string()).default([]),
      }),
    )
    .default([]),
  languages: z
    .array(
      z.object({
        language: z.string(),
        fluency: z.string(),
      }),
    )
    .default([]),
  projects: z
    .array(
      z.object({
        name: z.string(),
        description: z.string().default("Project"),
        highlights: z.array(z.string()).default([]),
        keywords: z.array(z.string()).default([]),
        startDate: z.string().default("2020-01"),
        endDate: z.string().default("Present"),
        url: z.string().optional(),
        roles: z.array(z.string()).default([]),
        entity: z.string().optional(),
        type: z.string().optional(),
      }),
    )
    .default([]),
  interests: z
    .array(
      z.object({
        name: z.string(),
        keywords: z.array(z.string()).default([]),
      }),
    )
    .default([]),
  custom: z
    .object({
      affiliations: z
        .array(
          z.object({
            title: z.string(),
            entity: z.string(),
            year: z.string(),
          }),
        )
        .default([]),
      bio: z.array(z.string()).default([]),
      keywordTags: z.array(z.string()).default([]),
      contacts: z
        .array(
          z.object({
            key: z.string(),
            icon: z.object({ type: z.string(), value: z.string() }),
            value: z.string(),
            link: z.string(),
          }),
        )
        .default([]),
    })
    .default({ affiliations: [], bio: [], keywordTags: [], contacts: [] }),
  faq: z
    .array(
      z.object({
        category: z.string().default("General"),
        question: z.string(),
        answer: z.string(),
      }),
    )
    .default([]),
});

function slugify(value: string): string {
  const cleaned = value
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");

  return cleaned.length > 0 ? cleaned : "item";
}

const LEGACY_S3_MEDIA_URL_REGEX =
  /https:\/\/bigboicontent-bucketdev-dev\.s3(?:\.us-east-1)?\.amazonaws\.com\/public\//g;

/**
 * Rewrites legacy Amplify public S3 URLs to a target CDN path or domain prefix.
 */
export function rewriteLegacyMediaUrls(text: string, prefix: string): string {
  return text.replace(LEGACY_S3_MEDIA_URL_REGEX, prefix);
}

function optionalHttpUrl(raw: string | undefined): string | undefined {
  if (raw === undefined || raw.trim().length === 0) {
    return undefined;
  }

  const parsed = z.url().safeParse(raw.trim());

  return parsed.success ? parsed.data : undefined;
}

const DATA_URL_REGEX = /^data:(image\/[a-zA-Z0-9.+-]+);base64,([A-Za-z0-9+/=]+)$/;

async function extractDataUrlIcon(
  dataUrl: string | undefined,
  companySlug: string,
  mediaOutDir: string,
  nowIso: string,
): Promise<{ readonly assetKey?: string; readonly artifact?: StoredArtifact }> {
  if (dataUrl === undefined) {
    return {};
  }

  const match = DATA_URL_REGEX.exec(dataUrl);

  if (match === null) {
    return {};
  }

  const mimeType = match[1] ?? "image/png";
  const base64Body = match[2] ?? "";
  const ext = mimeType.includes("jpeg") || mimeType.includes("jpg") ? "jpg" : "png";
  const id = `icon-${companySlug}`;
  const fileName = `${id}.${ext}`;
  await fs.mkdir(mediaOutDir, { recursive: true });
  const filePath = path.join(mediaOutDir, fileName);
  const bytes = Buffer.from(base64Body, "base64");
  await fs.writeFile(filePath, bytes);
  const sha256 = `sha256:${crypto.createHash("sha256").update(bytes).digest("hex")}`;

  const artifact: StoredArtifact = {
    id,
    assetKey: `asset://${id}`,
    kind: "image",
    title: `${companySlug} icon`,
    url: `https://datbdo.com/assets/${fileName}`,
    mimeType,
    filePath,
    sha256,
    visibility: "public",
    createdAt: nowIso,
  };

  return { assetKey: artifact.assetKey, artifact };
}

export interface MigratedResumeResult {
  readonly portfolio: MasterPortfolio;
  readonly extractedArtifacts: readonly StoredArtifact[];
}

export async function migrateLegacyResume(
  rawJsonText: string,
  mediaOutDir: string,
  nowIso: string = new Date().toISOString(),
): Promise<MigratedResumeResult> {
  const parsed = LegacyResumeRawSchema.parse(JSON.parse(rawJsonText));
  const extractedArtifacts: StoredArtifact[] = [];
  const workEntries: MasterPortfolio["work"] = [];

  for (let i = 0; i < parsed.work.length; i += 1) {
    const item = parsed.work[i];

    if (item === undefined) {
      continue;
    }

    const slug = slugify(`${item.company}-${String(i + 1)}`);
    const iconResult = await extractDataUrlIcon(item.icon, slug, mediaOutDir, nowIso);

    if (iconResult.artifact !== undefined) {
      extractedArtifacts.push(iconResult.artifact);
    }

    workEntries.push({
      id: `work-${slug}`,
      company: item.company,
      iconAssetKey: iconResult.assetKey,
      position: item.position,
      website: optionalHttpUrl(item.website),
      startDate: item.startDate,
      endDate: item.endDate,
      summary: item.summary,
      highlights: item.highlights,
      artifacts: iconResult.artifact !== undefined ? [iconResult.artifact] : [],
      evidence: [],
      tags: [],
      visibility: "public",
    });
  }

  const portfolio = MasterPortfolioSchema.parse({
    schemaVersion: "2.0.0",
    updatedAt: nowIso,
    basic: {
      name: parsed.basic.name,
      label: parsed.basic.label,
      picture: optionalHttpUrl(
        parsed.basic.picture !== undefined
          ? rewriteLegacyMediaUrls(parsed.basic.picture, "https://datbdo.com/assets/legacy/")
          : undefined,
      ),
      email: parsed.basic.email,
      phone: parsed.basic.phone,
      website: optionalHttpUrl(parsed.basic.website) ?? "https://datbdo.com",
      summary: parsed.basic.summary,
      location: parsed.basic.location,
      profiles: parsed.basic.profiles.flatMap((p) => {
        const url = optionalHttpUrl(p.url);

        return url !== undefined ? [{ network: p.network, username: p.username, url }] : [];
      }),
    },
    work: workEntries,
    volunteer: parsed.volunteer.map((v, idx) => ({
      id: `vol-${String(idx + 1)}`,
      organization: v.organization,
      position: v.position,
      website: optionalHttpUrl(v.website),
      startDate: v.startDate,
      endDate: v.endDate,
      summary: v.summary,
      highlights: v.highlights,
      visibility: "public" as const,
    })),
    education: parsed.education.map((e, idx) => ({
      id: `edu-${String(idx + 1)}`,
      institution: e.institution,
      area: e.area,
      studyType: e.studyType,
      startDate: e.startDate,
      endDate: e.endDate,
      gpa: e.gpa,
      minors: e.minors,
      courses: e.courses,
      visibility: "public" as const,
    })),
    awards: parsed.awards.map((a, idx) => ({
      id: `award-${String(idx + 1)}`,
      title: a.title,
      entity: a.entity,
      year: a.year,
      snippet: a.snippet,
      artifacts: [],
      visibility: "public" as const,
    })),
    publications: parsed.publications
      .filter((pub) => pub.name.trim().length > 0)
      .map((pub, idx) => ({
        id: `pub-${String(idx + 1)}`,
        name: pub.name,
        publisher: pub.publisher,
        releaseDate: pub.releaseDate,
        website: optionalHttpUrl(pub.website),
        summary: pub.summary,
        visibility: "public" as const,
      })),
    skills: parsed.skills.map((s, idx) => ({
      id: `skill-${String(idx + 1)}`,
      name: s.name,
      level: s.level,
      keywords: s.keywords.filter((k) => k.trim().length > 0),
      visibility: "public" as const,
    })),
    languages: parsed.languages.map((l, idx) => ({
      id: `lang-${String(idx + 1)}`,
      language: l.language,
      fluency: l.fluency,
      visibility: "public" as const,
    })),
    projects: parsed.projects.map((p, idx) => ({
      id: `proj-${slugify(p.name)}-${String(idx + 1)}`,
      name: p.name,
      description: p.description.trim().length > 0 ? p.description : p.name,
      highlights: p.highlights,
      keywords: p.keywords.filter((k) => k.trim().length > 0),
      startDate: p.startDate.trim().length > 0 ? p.startDate : "2020-01",
      endDate: p.endDate.trim().length > 0 ? p.endDate : "Present",
      url: optionalHttpUrl(p.url),
      roles: p.roles,
      entity: p.entity,
      type: p.type,
      artifacts: [],
      evidence: [],
      featured: idx < 4,
      visibility: "public" as const,
    })),
    interests: parsed.interests.map((i, idx) => ({
      id: `int-${String(idx + 1)}`,
      name: i.name,
      keywords: i.keywords,
      visibility: "public" as const,
    })),
    references: [],
    custom: parsed.custom,
    faq: parsed.faq.map((f, idx) => ({
      id: `faq-${String(idx + 1)}`,
      category: f.category,
      question: f.question,
      answer: f.answer,
      visibility: "public" as const,
    })),
    artifacts: extractedArtifacts,
  });

  return { portfolio, extractedArtifacts };
}

export function parseCsvRows(csvText: string): string[][] {
  const rows: string[][] = [];
  let row: string[] = [];
  let field = "";
  let inQuotes = false;

  for (let i = 0; i < csvText.length; i += 1) {
    const ch = csvText[i] ?? "";
    const next = csvText[i + 1] ?? "";

    if (inQuotes) {
      if (ch === '"' && next === '"') {
        field += '"';
        i += 1;
      } else if (ch === '"') {
        inQuotes = false;
      } else {
        field += ch;
      }
    } else if (ch === '"') {
      inQuotes = true;
    } else if (ch === ",") {
      row.push(field);
      field = "";
    } else if (ch === "\n") {
      row.push(field);

      if (row.some((cell) => cell.length > 0)) {
        rows.push(row);
      }

      row = [];
      field = "";
    } else if (ch !== "\r") {
      field += ch;
    }
  }

  if (field.length > 0 || row.length > 0) {
    row.push(field);
    rows.push(row);
  }

  return rows;
}

const DdbStringSchema = z.object({ S: z.string() });
const DdbNumberSchema = z.object({ N: z.string() });
const DdbBoolSchema = z.object({ BOOL: z.boolean() });
const DdbNullSchema = z.object({ NULL: z.literal(true) });
const DdbListSchema = z.object({ L: z.array(JsonValueSchema) });
const DdbMapSchema = z.object({ M: z.record(z.string(), JsonValueSchema) });

export function unmarshalDdbValue(value: JsonValue): JsonValue {
  const s = DdbStringSchema.safeParse(value);

  if (s.success) {
    return s.data.S;
  }

  const n = DdbNumberSchema.safeParse(value);

  if (n.success) {
    return Number(n.data.N);
  }

  const b = DdbBoolSchema.safeParse(value);

  if (b.success) {
    return b.data.BOOL;
  }

  if (DdbNullSchema.safeParse(value).success) {
    return null;
  }

  const l = DdbListSchema.safeParse(value);

  if (l.success) {
    return l.data.L.map((item) => unmarshalDdbValue(item));
  }

  const m = DdbMapSchema.safeParse(value);

  if (m.success) {
    const out: Record<string, JsonValue> = {};

    for (const [k, v] of Object.entries(m.data.M)) {
      out[k] = unmarshalDdbValue(v);
    }

    return out;
  }

  if (Array.isArray(value)) {
    return value.map((item) => unmarshalDdbValue(item));
  }

  if (value !== null && z.record(z.string(), JsonValueSchema).safeParse(value).success) {
    const rec = z.record(z.string(), JsonValueSchema).parse(value);
    const out: Record<string, JsonValue> = {};

    for (const [k, v] of Object.entries(rec)) {
      out[k] = unmarshalDdbValue(v);
    }

    return out;
  }

  return value;
}

function parseDdbJsonField(raw: string | undefined): JsonValue {
  if (raw === undefined || raw.trim().length === 0) {
    return {};
  }

  try {
    const parsed = JsonValueSchema.parse(JSON.parse(raw));

    return unmarshalDdbValue(parsed);
  } catch (error) {
    console.warn("Skipping malformed DynamoDB JSON field", error);

    return {};
  }
}

function csvRowsToObjects(csvText: string): ReadonlyArray<Record<string, string>> {
  const matrix = parseCsvRows(csvText);
  const header = matrix[0];

  if (header === undefined) {
    return [];
  }

  const records: Record<string, string>[] = [];

  for (let i = 1; i < matrix.length; i += 1) {
    const row = matrix[i];

    if (row === undefined) {
      continue;
    }

    const obj: Record<string, string> = {};

    for (let col = 0; col < header.length; col += 1) {
      const key = header[col];

      if (key !== undefined && key.length > 0) {
        obj[key] = row[col] ?? "";
      }
    }

    records.push(obj);
  }

  return records;
}

function normalizeIsoTimestamp(raw: string | undefined, fallback: string): string {
  if (raw === undefined || raw.trim().length === 0) {
    return fallback;
  }

  const date = new Date(raw.trim());

  if (Number.isNaN(date.getTime())) {
    return fallback;
  }

  return date.toISOString();
}

const UUID_FRAGMENT_REGEX = /[0-9a-f]{8}-[0-9a-f]{4}/i;

interface ClassifiedLegacyPost {
  readonly kind: PostDocument["frontmatter"]["kind"];
  readonly source: PostDocument["frontmatter"]["source"];
}

function classifyLegacyPost(rawPostType: string | undefined): ClassifiedLegacyPost {
  const normalized = rawPostType?.trim().toLowerCase() ?? "";

  if (normalized === "instagram") {
    return { kind: "thought", source: "instagram" };
  }

  if (normalized === "twitter" || normalized === "x") {
    return { kind: "thought", source: "x" };
  }

  if (normalized === "notion") {
    return { kind: "article", source: "notion" };
  }

  return { kind: "article", source: "manual" };
}

function deriveLegacyPostTitle(
  rawTitle: string,
  description: string | undefined,
  bodyMdx: string,
  kind: PostDocument["frontmatter"]["kind"],
  source: PostDocument["frontmatter"]["source"],
): string {
  const cleaned = rawTitle.trim();

  if (kind !== "thought" || !UUID_FRAGMENT_REGEX.test(cleaned)) {
    return cleaned.length > 0 ? cleaned : "Untitled Post";
  }

  const candidateText =
    description !== undefined && description.trim().length > 0 ? description : bodyMdx;

  const firstLine = candidateText
    .split(/\r?\n/)
    .map((line) => line.trim())
    .find((line) => line.length > 0);

  if (firstLine !== undefined) {
    return firstLine.length > 88 ? `${firstLine.slice(0, 87).trimEnd()}…` : firstLine;
  }

  if (source === "instagram") {
    return "Instagram Post";
  }

  if (source === "x") {
    return "Tweet";
  }

  return "Thought";
}

export function migrateLegacyPostsCsv(
  csvText: string,
  nowIso: string = new Date().toISOString(),
): PostDocument[] {
  const records = csvRowsToObjects(csvText);
  const posts: PostDocument[] = [];
  const usedSlugs = new Set<string>();

  for (const row of records) {
    const id = row["id"] ?? "";
    const rawTitle = row["title"]?.trim() || "Untitled Post";

    if (id.length === 0) {
      continue;
    }

    const { kind, source } = classifyLegacyPost(row["postType"]);
    const description = row["description"]?.trim() || undefined;
    const externalUrl = optionalHttpUrl(row["externalLink"]);

    const dataObj = z
      .object({ text: z.string().optional() })
      .safeParse(parseDdbJsonField(row["data"]));

    const rawBodyMdx = dataObj.success && dataObj.data.text !== undefined ? dataObj.data.text : "";
    let bodyMdx = rewriteLegacyMediaUrls(rawBodyMdx, "/assets/legacy/");
    const title = deriveLegacyPostTitle(rawTitle, description, bodyMdx, kind, source);

    if (source === "notion" && bodyMdx.trim().length === 0 && externalUrl !== undefined) {
      bodyMdx = `Originally written in Notion: [${title}](${externalUrl})`;
    }

    let slug = slugify(title);

    if (usedSlugs.has(slug)) {
      slug = `${slug}-${id.slice(0, 6).toLowerCase()}`;
    }

    usedSlugs.add(slug);

    const rawTags = z.array(z.string()).safeParse(parseDdbJsonField(row["tags"]));
    const tags = rawTags.success ? rawTags.data.filter((t) => t.trim().length > 0) : [];

    const rawStatus = row["status"]?.toUpperCase() ?? "DRAFT";

    const status =
      rawStatus === "PUBLISHED" ? "published" : rawStatus === "ARCHIVED" ? "archived" : "draft";

    const publish = status === "published";
    const updatedAt = normalizeIsoTimestamp(row["updatedAt"], nowIso);
    const publishedAt = publish ? normalizeIsoTimestamp(row["createdAt"], updatedAt) : undefined;

    posts.push(
      PostDocumentSchema.parse({
        frontmatter: {
          id,
          title,
          slug,
          kind,
          source,
          status,
          publish,
          summary: description,
          tags,
          externalUrl,
          publishedAt,
          updatedAt,
          giscusEnabled: true,
        },
        bodyMdx,
        contentHash: computeSha256(`${title}\n${bodyMdx}`),
        hasUnpublishedChanges: false,
      }),
    );
  }

  return posts;
}

export function migrateLegacyReferencesCsv(
  csvText: string,
  visibility: "private" | "public",
  nowIso: string = new Date().toISOString(),
): Reference[] {
  const records = csvRowsToObjects(csvText);
  const references: Reference[] = [];

  for (const row of records) {
    const id = row["id"] ?? "";

    if (id.length === 0) {
      continue;
    }

    const rawTags = z.array(z.string()).safeParse(parseDdbJsonField(row["tags"]));
    const tags = rawTags.success ? rawTags.data.filter((t) => t.trim().length > 0) : [];
    const url = optionalHttpUrl(row["url"]);
    const title = row["title"]?.trim() || url || "Saved Reference";

    references.push(
      ReferenceSchema.parse({
        id,
        url,
        title,
        tags,
        category: row["type"]?.trim() || undefined,
        source: "import",
        readState: "unread",
        visibility,
        createdAt: normalizeIsoTimestamp(row["createdAt"], nowIso),
        updatedAt: normalizeIsoTimestamp(row["updatedAt"], nowIso),
      }),
    );
  }

  return references;
}

export function migrateLegacyPublicEventsCsv(
  csvText: string,
  nowIso: string = new Date().toISOString(),
): PublicEvent[] {
  const records = csvRowsToObjects(csvText);
  const events: PublicEvent[] = [];

  for (const row of records) {
    const id = row["id"] ?? "";

    if (id.length === 0) {
      continue;
    }

    const publishInfo = z
      .object({
        message: z.string().optional(),
        targetLink: z.string().optional(),
      })
      .safeParse(parseDdbJsonField(row["publishInfo"]));

    const title =
      (publishInfo.success ? publishInfo.data.message?.trim() : undefined) ||
      row["eventType"]?.trim() ||
      "Public Event";

    events.push(
      PublicEventSchema.parse({
        id: `legacy-${id}`,
        type: "github.pr.merged",
        source: row["source"]?.trim() || "legacy",
        title,
        url: optionalHttpUrl(publishInfo.success ? publishInfo.data.targetLink : undefined),
        tags: [],
        timestamp: normalizeIsoTimestamp(row["timestamp"] ?? row["createdAt"], nowIso),
      }),
    );
  }

  return events;
}

export function migrateChangelogMarkdown(changelogText: string): ChangelogEntry[] {
  const entries: ChangelogEntry[] = [];
  const headingRegex = /^#{2,3}\s+\[?v?([0-9]+\.[0-9]+\.[0-9]+)\]?(?:\([^)]*\))?\s+\(([^)]+)\)/gm;
  const matches = Array.from(changelogText.matchAll(headingRegex));

  for (let i = 0; i < matches.length; i += 1) {
    const current = matches[i];

    if (current === undefined) {
      continue;
    }

    const version = current[1] ?? "0.0.0";
    const dateStr = current[2] ?? "2025-01-01";
    const startIdx = (current.index ?? 0) + current[0].length;
    const endIdx = matches[i + 1]?.index ?? changelogText.length;
    const bodyMarkdown = changelogText.slice(startIdx, endIdx).trim();

    entries.push(
      ChangelogEntrySchema.parse({
        id: `v${version}`,
        repo: "bdatdo0601/big-boi",
        version: `v${version}`,
        title: `Release v${version}`,
        bodyMarkdown,
        releaseUrl: `https://github.com/bdatdo0601/big-boi/releases/tag/v${version}`,
        publishedAt: normalizeIsoTimestamp(`${dateStr}T00:00:00Z`, "2025-01-01T00:00:00Z"),
      }),
    );
  }

  return entries;
}

export async function runLegacyImport(input: {
  readonly repo: BigBoiRepository;
  readonly mediaOutDir: string;
  readonly resumeJsonPath?: string | undefined;
  readonly docsDir?: string | undefined;
  readonly postsCsvPath?: string | undefined;
  readonly publicRefsCsvPath?: string | undefined;
  readonly privateRefsCsvPath?: string | undefined;
  readonly publicEventsCsvPath?: string | undefined;
  readonly changelogPath?: string | undefined;
}): Promise<{
  readonly resumeImported: boolean;
  readonly artifactsExtracted: number;
  readonly docsSynced: number;
  readonly postsImported: number;
  readonly referencesImported: number;
  readonly eventsImported: number;
  readonly changelogs: readonly ChangelogEntry[];
}> {
  let resumeImported = false;
  let artifactsExtracted = 0;

  if (input.resumeJsonPath !== undefined) {
    const rawResume = await fs.readFile(input.resumeJsonPath, "utf8");
    const migrated = await migrateLegacyResume(rawResume, input.mediaOutDir);
    await input.repo.savePortfolio(migrated.portfolio);

    for (const artifact of migrated.extractedArtifacts) {
      input.repo.saveArtifact(artifact);
    }

    resumeImported = true;
    artifactsExtracted = migrated.extractedArtifacts.length;
  }

  let docsResult: SyncDocsResult | undefined;

  if (input.docsDir !== undefined) {
    docsResult = await syncObsidianDocsFolder(input.docsDir, input.repo);
  }

  let postsImported = 0;

  if (input.postsCsvPath !== undefined) {
    const csv = await fs.readFile(input.postsCsvPath, "utf8");

    for (const post of migrateLegacyPostsCsv(csv)) {
      await input.repo.upsertPost(post);
      postsImported += 1;
    }
  }

  let referencesImported = 0;

  if (input.publicRefsCsvPath !== undefined) {
    const csv = await fs.readFile(input.publicRefsCsvPath, "utf8");

    for (const ref of migrateLegacyReferencesCsv(csv, "public")) {
      await input.repo.upsertReference(ref);
      referencesImported += 1;
    }
  }

  if (input.privateRefsCsvPath !== undefined) {
    const csv = await fs.readFile(input.privateRefsCsvPath, "utf8");

    for (const ref of migrateLegacyReferencesCsv(csv, "private")) {
      await input.repo.upsertReference(ref);
      referencesImported += 1;
    }
  }

  let eventsImported = 0;

  if (input.publicEventsCsvPath !== undefined) {
    const csv = await fs.readFile(input.publicEventsCsvPath, "utf8");

    for (const evt of migrateLegacyPublicEventsCsv(csv)) {
      input.repo.savePublicEvent(evt);
      eventsImported += 1;
    }
  }

  const changelogs =
    input.changelogPath !== undefined
      ? migrateChangelogMarkdown(await fs.readFile(input.changelogPath, "utf8")).slice(0, 50)
      : [];

  return {
    resumeImported,
    artifactsExtracted,
    docsSynced: docsResult?.syncedCount ?? 0,
    postsImported,
    referencesImported,
    eventsImported,
    changelogs,
  };
}
