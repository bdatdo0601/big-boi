import * as crypto from "node:crypto";
import * as fs from "node:fs/promises";
import * as path from "node:path";
import {
  ArtifactKindSchema,
  EvidenceItemSchema,
  MasterPortfolioSchema,
  VisibilitySchema,
  type PostDocument,
  type Reference,
} from "@big-boi/schema";
import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { WebStandardStreamableHTTPServerTransport } from "@modelcontextprotocol/sdk/server/webStandardStreamableHttp.js";
import { z } from "zod";

import { writePostAtomically } from "../content/obsidian-sync.js";
import { computeSha256, type BigBoiRepository } from "../db/repositories.js";
import type { FleetEventEmitter } from "../fleet/event-bridge.js";
import { resolveUrlMetadata } from "../ingest/url-metadata.js";
import { publishPublicSite, type PublishSiteDeps } from "../publish/publisher.js";
import { tailorResumeForJd, type TailorLlmRewriter } from "../resume/tailor.js";
import type { TypstRunner } from "../resume/typst.js";

export interface BigBoiMcpDeps {
  readonly repo: BigBoiRepository;
  readonly obsidianPostsDir: string;
  readonly mediaDir: string;
  readonly publishDefaults: Omit<PublishSiteDeps, "repo">;
  readonly fleetEmitter?: FleetEventEmitter | undefined;
  readonly typstRunner?: TypstRunner | undefined;
  readonly llmRewriter?: TailorLlmRewriter | undefined;
  readonly fetchFn?: typeof fetch | undefined;
  readonly onStudioEvent?: ((eventType: string, dataJson: string) => void) | undefined;
}

function slugify(value: string): string {
  const cleaned = value
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");

  return cleaned.length > 0 ? cleaned : "untitled";
}

function textResult(text: string) {
  return {
    content: [{ type: "text" as const, text }],
  };
}

function jsonTextResult(payload: Readonly<Record<string, string | number | boolean | null>>) {
  return textResult(JSON.stringify(payload, null, 2));
}

export function createBigBoiMcpServer(deps: BigBoiMcpDeps): McpServer {
  const server = new McpServer({
    name: "big-boi",
    version: "2.0.0",
  });

  server.registerTool(
    "reference_save",
    {
      title: "Save Reference",
      description:
        "Save a URL, note, or reading item to Big Boi (private by default) with automatic metadata extraction and FTS/vector indexing.",
      inputSchema: {
        url: z.url().optional(),
        title: z.string().trim().min(1).optional(),
        note: z.string().optional(),
        tags: z.array(z.string().trim().min(1)).default([]),
        category: z.string().optional(),
        visibility: VisibilitySchema.default("private"),
      },
    },
    async (args) => {
      const nowIso = new Date().toISOString();

      const metadata =
        args.url !== undefined ? await resolveUrlMetadata(args.url, deps.fetchFn) : {};

      const id = `ref-${crypto.randomBytes(6).toString("hex")}`;

      const reference: Reference = await deps.repo.upsertReference({
        id,
        url: args.url,
        title: args.title ?? metadata.title ?? args.url ?? "Saved Note",
        description: metadata.description,
        note: args.note,
        imageUrl: metadata.imageUrl,
        mediaAssetKeys: [],
        tags: args.tags,
        category: args.category,
        source: "assistant",
        readState: "unread",
        visibility: args.visibility,
        createdAt: nowIso,
        updatedAt: nowIso,
      });

      if (deps.fleetEmitter !== undefined) {
        await deps.fleetEmitter.emit({
          type: "bigboi.reference.saved",
          source: "plugin:big-boi",
          subject: `reference/${reference.id}`,
          severity: "info",
          title: `Saved reference: ${reference.title}`,
          dedupeKey: `ref:${reference.id}:${nowIso}`,
          timestamp: nowIso,
          payload: { id: reference.id, visibility: reference.visibility },
        });
      }

      deps.onStudioEvent?.("reference.saved", JSON.stringify(reference));

      return textResult(JSON.stringify(reference, null, 2));
    },
  );

  server.registerTool(
    "knowledge_search",
    {
      title: "Search Knowledge Base",
      description:
        "Hybrid FTS5 and semantic vector search across saved references, Obsidian blog posts, docs, and portfolio evidence.",
      inputSchema: {
        query: z.string().trim().min(1),
        limit: z.number().int().min(1).max(30).default(10),
      },
    },
    async (args) => {
      const hits = await deps.repo.knowledgeSearch(args.query, args.limit);

      return textResult(JSON.stringify({ hits }, null, 2));
    },
  );

  server.registerTool(
    "post_draft",
    {
      title: "Draft Blog Post or Thought",
      description:
        "Create a Markdown/MDX draft in the Obsidian posts folder (publish=false) and index it in Big Boi Studio.",
      inputSchema: {
        title: z.string().trim().min(1),
        kind: z.enum(["article", "thought"]).default("article"),
        summary: z.string().optional(),
        tags: z.array(z.string().trim().min(1)).default([]),
        bodyMdx: z.string(),
        giscusEnabled: z.boolean().default(true),
      },
    },
    async (args) => {
      const nowIso = new Date().toISOString();
      const slug = slugify(args.title);
      const id = `post-${crypto.randomBytes(6).toString("hex")}`;
      const filePath = path.join(deps.obsidianPostsDir, `${slug}.mdx`);
      const contentHash = computeSha256(`${args.title}\n${args.bodyMdx}`);

      const draft: PostDocument = {
        frontmatter: {
          id,
          title: args.title,
          slug,
          kind: args.kind,
          source: "obsidian",
          status: "draft",
          publish: false,
          summary: args.summary,
          tags: args.tags,
          updatedAt: nowIso,
          giscusEnabled: args.giscusEnabled,
        },
        bodyMdx: args.bodyMdx,
        sourceFilePath: filePath,
        contentHash,
        hasUnpublishedChanges: true,
      };

      const writtenHash = await writePostAtomically(filePath, draft);
      const saved = await deps.repo.upsertPost({ ...draft, contentHash: writtenHash });

      if (deps.fleetEmitter !== undefined) {
        await deps.fleetEmitter.emit({
          type: "bigboi.post.drafted",
          source: "plugin:big-boi",
          subject: `post/${saved.frontmatter.slug}`,
          severity: "info",
          title: `Drafted post: ${saved.frontmatter.title}`,
          dedupeKey: `draft:${saved.frontmatter.id}:${nowIso}`,
          timestamp: nowIso,
          payload: { id: saved.frontmatter.id, slug: saved.frontmatter.slug },
        });
      }

      deps.onStudioEvent?.("post.updated", JSON.stringify(saved));

      return textResult(JSON.stringify(saved, null, 2));
    },
  );

  server.registerTool(
    "portfolio_get",
    {
      title: "Get Master Portfolio",
      description: "Read the master portfolio JSON including private work/project evidence.",
      inputSchema: {},
    },
    async () => {
      const entry = deps.repo.getPortfolio();

      return textResult(
        JSON.stringify(
          entry ?? { portfolio: null, message: "No master portfolio initialized yet" },
          null,
          2,
        ),
      );
    },
  );

  server.registerTool(
    "portfolio_upsert",
    {
      title: "Update Portfolio or Append Evidence",
      description:
        "Save an updated MasterPortfolio JSON or append a private brag evidence item to a work or project entry.",
      inputSchema: {
        portfolioJson: z.string().optional(),
        appendEvidence: z
          .object({
            targetType: z.enum(["work", "project"]),
            targetId: z.string().min(1),
            evidence: EvidenceItemSchema,
          })
          .optional(),
      },
    },
    async (args) => {
      const nowIso = new Date().toISOString();

      if (args.portfolioJson !== undefined) {
        const parsed = MasterPortfolioSchema.parse(JSON.parse(args.portfolioJson));
        const hash = await deps.repo.savePortfolio({ ...parsed, updatedAt: nowIso });

        deps.onStudioEvent?.("portfolio.updated", JSON.stringify({ contentHash: hash }));

        return jsonTextResult({ updated: true, contentHash: hash });
      }

      const existing = deps.repo.getPortfolio();

      if (existing === null || args.appendEvidence === undefined) {
        return jsonTextResult({
          updated: false,
          reason: "Missing existing portfolio or evidence input",
        });
      }

      const { targetType, targetId, evidence } = args.appendEvidence;

      const updatedMaster = {
        ...existing.portfolio,
        updatedAt: nowIso,
        work:
          targetType === "work"
            ? existing.portfolio.work.map((w) =>
                w.id === targetId ? { ...w, evidence: [...w.evidence, evidence] } : w,
              )
            : existing.portfolio.work,
        projects:
          targetType === "project"
            ? existing.portfolio.projects.map((p) =>
                p.id === targetId ? { ...p, evidence: [...p.evidence, evidence] } : p,
              )
            : existing.portfolio.projects,
      };

      const hash = await deps.repo.savePortfolio(updatedMaster);

      if (deps.fleetEmitter !== undefined) {
        await deps.fleetEmitter.emit({
          type: "bigboi.portfolio.updated",
          source: "plugin:big-boi",
          subject: `portfolio/${targetType}/${targetId}`,
          severity: "info",
          title: `Updated portfolio evidence on ${targetId}`,
          dedupeKey: `portfolio:${targetId}:${nowIso}`,
          timestamp: nowIso,
          payload: { visibility: "private", targetType, targetId },
        });
      }

      deps.onStudioEvent?.("portfolio.updated", JSON.stringify({ contentHash: hash }));

      return jsonTextResult({ updated: true, contentHash: hash });
    },
  );

  server.registerTool(
    "artifact_attach",
    {
      title: "Register Artifact Metadata",
      description: "Register a media or diagram artifact in the Big Boi artifact registry.",
      inputSchema: {
        id: z.string().min(1),
        title: z.string().min(1),
        kind: ArtifactKindSchema,
        filePath: z.string().optional(),
        url: z.url().optional(),
        caption: z.string().optional(),
        visibility: VisibilitySchema.default("private"),
      },
    },
    async (args) => {
      const nowIso = new Date().toISOString();

      const saved = deps.repo.saveArtifact({
        id: args.id,
        assetKey: `asset://${args.id}`,
        kind: args.kind,
        title: args.title,
        filePath: args.filePath,
        url: args.url,
        caption: args.caption,
        visibility: args.visibility,
        createdAt: nowIso,
      });

      return textResult(JSON.stringify(saved, null, 2));
    },
  );

  server.registerTool(
    "resume_tailor",
    {
      title: "Generate JD-Tailored Single-Page A4 Resume",
      description:
        "Tailor the master portfolio to a job description and optional prompt, validate against the schema, compile A4 PDF, and store a ResumeVersion snapshot.",
      inputSchema: {
        jdText: z.string().min(1),
        company: z.string().optional(),
        roleTitle: z.string().optional(),
        prompt: z.string().optional(),
        isPublicDefault: z.boolean().default(false),
      },
    },
    async (args) => {
      const existing = deps.repo.getPortfolio();

      if (existing === null) {
        return jsonTextResult({ error: "No master portfolio found in database" });
      }

      const tailored = await tailorResumeForJd({
        master: existing.portfolio,
        jdText: args.jdText,
        company: args.company,
        roleTitle: args.roleTitle,
        prompt: args.prompt,
        isPublicDefault: args.isPublicDefault,
        typstRunner: deps.typstRunner,
        llmRewriter: deps.llmRewriter,
      });

      if (tailored.pdfBytes !== undefined && tailored.version.pdfAssetKey !== undefined) {
        await fs.mkdir(deps.mediaDir, { recursive: true });
        const pdfPath = path.join(deps.mediaDir, `resume-${tailored.version.id}.pdf`);
        await fs.writeFile(pdfPath, tailored.pdfBytes);
        deps.repo.saveArtifact({
          id: `resume-${tailored.version.id}`,
          assetKey: tailored.version.pdfAssetKey,
          kind: "pdf",
          title: `${args.company ?? "Tailored"} ${args.roleTitle ?? "Resume"}`.trim(),
          filePath: pdfPath,
          mimeType: "application/pdf",
          visibility: args.isPublicDefault ? "public" : "private",
          createdAt: tailored.version.createdAt,
        });
      }

      const saved = deps.repo.saveResumeVersion(tailored.version);

      if (deps.fleetEmitter !== undefined) {
        await deps.fleetEmitter.emit({
          type: "bigboi.resume.generated",
          source: "plugin:big-boi",
          subject: `resume/${saved.slug}`,
          severity: "info",
          title: `Generated tailored A4 resume: ${saved.slug}`,
          dedupeKey: `resume:${saved.id}`,
          timestamp: saved.createdAt,
          payload: { id: saved.id, pageCount: saved.pageCount, company: args.company ?? null },
        });
      }

      deps.onStudioEvent?.("resume.generated", JSON.stringify(saved));

      return textResult(
        JSON.stringify(
          {
            id: saved.id,
            slug: saved.slug,
            pageCount: saved.pageCount,
            pdfAssetKey: saved.pdfAssetKey ?? null,
          },
          null,
          2,
        ),
      );
    },
  );

  server.registerTool(
    "public_events_preview",
    {
      title: "Preview Public Event Stream",
      description: "Inspect sanitized public events currently staged for datbdo.com.",
      inputSchema: {
        limit: z.number().int().min(1).max(100).default(25),
      },
    },
    async (args) => {
      const events = deps.repo.listPublicEvents(args.limit);

      return textResult(JSON.stringify({ events }, null, 2));
    },
  );

  server.registerTool(
    "publish_site",
    {
      title: "Publish Public Site Bundle",
      description:
        "Export sanitized public content and publish to AWS S3 + CloudFront + AppSync Events. Requires confirmPublic=true.",
      inputSchema: {
        confirmPublic: z.boolean(),
      },
    },
    async (args) => {
      if (!args.confirmPublic) {
        return jsonTextResult({
          published: false,
          reason:
            "Explicit confirmation (confirmPublic: true) is required before publishing publicly.",
        });
      }

      const outcome = await publishPublicSite({
        ...deps.publishDefaults,
        repo: deps.repo,
        fleetEmitter: deps.fleetEmitter,
      });

      deps.onStudioEvent?.("site.published", JSON.stringify(outcome));

      return textResult(JSON.stringify(outcome, null, 2));
    },
  );

  return server;
}

export async function handleMcpHttpRequest(
  deps: BigBoiMcpDeps,
  request: Request,
): Promise<Response> {
  const server = createBigBoiMcpServer(deps);

  const transport = new WebStandardStreamableHTTPServerTransport({
    enableJsonResponse: true,
  });

  await server.connect(transport);

  try {
    return await transport.handleRequest(request);
  } finally {
    await server.close();
  }
}
