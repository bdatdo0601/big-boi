import * as crypto from "node:crypto";
import * as fs from "node:fs/promises";
import * as path from "node:path";
import {
  MasterPortfolioSchema,
  PostDocumentSchema,
  ReferenceSchema,
  type JsonValue,
  type PostDocument,
} from "@big-boi/schema";
import { Hono, type Context } from "hono";
import { deleteCookie, getCookie, setCookie } from "hono/cookie";
import { z } from "zod";

import {
  buildAuthorizeUrl,
  createJoseIdTokenVerifier,
  createPkcePair,
  exchangeAuthorizationCode,
  signSessionCookie,
  verifySessionCookie,
  type OidcTokenVerifier,
  type PocketIdConfig,
  type SessionUser,
} from "../auth/pocket-id.js";
import { writePostAtomically } from "../content/obsidian-sync.js";
import { computeSha256, type BigBoiRepository } from "../db/repositories.js";
import type { FleetEventEmitter } from "../fleet/event-bridge.js";
import { resolveUrlMetadata } from "../ingest/url-metadata.js";
import { handleMcpHttpRequest, type BigBoiMcpDeps } from "../mcp/server.js";
import { publishPublicSite, type PublishSiteDeps } from "../publish/publisher.js";
import { tailorResumeForJd, type TailorLlmRewriter } from "../resume/tailor.js";
import { renderResumeHtml, type TypstRunner } from "../resume/typst.js";

const SESSION_COOKIE_NAME = "bigboi_session";
const PKCE_COOKIE_NAME = "bigboi_pkce";

const PkceCookieSchema = z.object({
  state: z.string().min(1),
  verifier: z.string().min(1),
});

const PostUpdatePayloadSchema = z.object({
  title: z.string().trim().min(1).optional(),
  slug: z.string().trim().min(1).optional(),
  kind: z.enum(["article", "thought"]).optional(),
  status: z.enum(["draft", "published", "archived"]).optional(),
  publish: z.boolean().optional(),
  summary: z.string().optional(),
  tags: z.array(z.string().trim().min(1)).optional(),
  giscusEnabled: z.boolean().optional(),
  bodyMdx: z.string().optional(),
});

const ReferenceCreatePayloadSchema = z.object({
  url: z.url().optional(),
  title: z.string().trim().min(1).optional(),
  note: z.string().optional(),
  tags: z.array(z.string().trim().min(1)).default([]),
  category: z.string().optional(),
  visibility: z.enum(["private", "public"]).default("private"),
});

const ReferencePatchPayloadSchema = z.object({
  title: z.string().trim().min(1).optional(),
  note: z.string().optional(),
  tags: z.array(z.string().trim().min(1)).optional(),
  readState: z.enum(["unread", "reading", "archived"]).optional(),
  visibility: z.enum(["private", "public"]).optional(),
});

const TailorRequestSchema = z.object({
  jdText: z.string().trim().min(1),
  company: z.string().optional(),
  roleTitle: z.string().optional(),
  prompt: z.string().optional(),
  isPublicDefault: z.boolean().default(false),
});

export interface StudioSseEvent {
  readonly type: string;
  readonly dataJson: string;
}

export interface StudioSseBroker {
  subscribe(listener: (event: StudioSseEvent) => void): () => void;
  publish(type: string, dataJson: string): void;
}

export function createStudioSseBroker(): StudioSseBroker {
  const listeners = new Set<(event: StudioSseEvent) => void>();

  return {
    subscribe(listener: (event: StudioSseEvent) => void): () => void {
      listeners.add(listener);

      return () => {
        listeners.delete(listener);
      };
    },
    publish(type: string, dataJson: string): void {
      const event: StudioSseEvent = { type, dataJson };

      for (const listener of listeners) {
        listener(event);
      }
    },
  };
}

export interface DaemonAppConfig {
  readonly repo: BigBoiRepository;
  readonly pocketId: PocketIdConfig;
  readonly oidcVerifier?: OidcTokenVerifier | undefined;
  readonly obsidianPostsDir: string;
  readonly mediaDir: string;
  readonly studioDistDir?: string | undefined;
  readonly fleetUrl: string;
  readonly publishDefaults: Omit<PublishSiteDeps, "repo">;
  readonly fleetEmitter?: FleetEventEmitter | undefined;
  readonly typstRunner?: TypstRunner | undefined;
  readonly llmRewriter?: TailorLlmRewriter | undefined;
  readonly fetchFn?: typeof fetch | undefined;
  readonly sseBroker?: StudioSseBroker | undefined;
}

const MIME_BY_EXTENSION = new Map<string, string>([
  [".html", "text/html; charset=utf-8"],
  [".js", "application/javascript; charset=utf-8"],
  [".css", "text/css; charset=utf-8"],
  [".json", "application/json; charset=utf-8"],
  [".svg", "image/svg+xml"],
  [".png", "image/png"],
  [".jpg", "image/jpeg"],
  [".webp", "image/webp"],
  [".ico", "image/x-icon"],
]);

const DATBDO_ORIGIN_RE = /^https:\/\/([a-z0-9-]+\.)?datbdo\.com$/i;

function applyMeshCorsHeaders(c: Context, originHeader: string | undefined): void {
  const isAllowedOrigin =
    originHeader !== undefined &&
    (originHeader === "http://localhost:4321" || DATBDO_ORIGIN_RE.test(originHeader));

  const allowedOrigin = isAllowedOrigin ? originHeader : "https://datbdo.com";

  c.header("Access-Control-Allow-Origin", allowedOrigin);
  c.header("Access-Control-Allow-Methods", "GET, POST, OPTIONS");
  c.header("Access-Control-Allow-Headers", "Content-Type, Authorization");
  c.header("Access-Control-Allow-Private-Network", "true");
  c.header("Vary", "Origin");
}

function slugify(value: string): string {
  const cleaned = value
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");

  return cleaned.length > 0 ? cleaned : "untitled";
}

function resolveSessionUser(c: Context, config: DaemonAppConfig): SessionUser | null {
  if (config.pocketId.devBypassAuth) {
    return {
      sub: "dev-local-user",
      email: "dat@datbdo.com",
      name: "Dat Do (Dev)",
      exp: Math.floor(Date.now() / 1000) + 86_400,
    };
  }

  const token = getCookie(c, SESSION_COOKIE_NAME);

  return verifySessionCookie(token, config.pocketId.sessionSecret);
}

export function createBigBoiDaemonApp(config: DaemonAppConfig): Hono {
  const app = new Hono();
  const sseBroker = config.sseBroker ?? createStudioSseBroker();

  const verifier =
    config.oidcVerifier ??
    createJoseIdTokenVerifier(config.pocketId.issuerUrl, config.pocketId.clientId);

  const mcpDeps: BigBoiMcpDeps = {
    repo: config.repo,
    obsidianPostsDir: config.obsidianPostsDir,
    mediaDir: config.mediaDir,
    publishDefaults: config.publishDefaults,
    fleetEmitter: config.fleetEmitter,
    typstRunner: config.typstRunner,
    llmRewriter: config.llmRewriter,
    fetchFn: config.fetchFn,
    onStudioEvent: (type, dataJson) => sseBroker.publish(type, dataJson),
  };

  app.get("/healthz", (c) => c.json({ ok: true, service: "big-boi-daemon" }));

  app.options("/api/ping", (c) => {
    applyMeshCorsHeaders(c, c.req.header("origin"));

    return c.body(null, 204);
  });

  app.get("/api/ping", (c) => {
    applyMeshCorsHeaders(c, c.req.header("origin"));

    return c.json({
      ok: true,
      mesh: true,
      service: "big-boi",
      studioUrl: "https://bigboi.fleet.datbdo.com",
      fleetUrl: config.fleetUrl,
    });
  });

  app.get("/auth/login", (c) => {
    if (config.pocketId.devBypassAuth) {
      return c.redirect("/");
    }

    const state = crypto.randomBytes(16).toString("base64url");
    const pkce = createPkcePair();

    setCookie(c, PKCE_COOKIE_NAME, JSON.stringify({ state, verifier: pkce.verifier }), {
      httpOnly: true,
      sameSite: "Lax",
      path: "/",
      maxAge: 300,
    });

    return c.redirect(buildAuthorizeUrl(config.pocketId, state, pkce.challenge));
  });

  app.get("/auth/callback", async (c) => {
    const code = c.req.query("code");
    const state = c.req.query("state");
    const rawPkce = getCookie(c, PKCE_COOKIE_NAME);

    if (code === undefined || state === undefined || rawPkce === undefined) {
      return c.json({ error: "Missing OIDC callback parameters" }, 400);
    }

    const parsedPkce = PkceCookieSchema.safeParse(JSON.parse(rawPkce));

    if (!parsedPkce.success || parsedPkce.data.state !== state) {
      return c.json({ error: "Invalid OIDC state" }, 400);
    }

    const idToken = await exchangeAuthorizationCode(
      config.pocketId,
      code,
      parsedPkce.data.verifier,
      config.fetchFn,
    );

    const user = await verifier.verifyIdToken(idToken);
    const signedCookie = signSessionCookie(user, config.pocketId.sessionSecret);

    deleteCookie(c, PKCE_COOKIE_NAME, { path: "/" });
    setCookie(c, SESSION_COOKIE_NAME, signedCookie, {
      httpOnly: true,
      sameSite: "Lax",
      path: "/",
      maxAge: 86_400 * 7,
    });

    return c.redirect("/");
  });

  app.post("/auth/logout", (c) => {
    deleteCookie(c, SESSION_COOKIE_NAME, { path: "/" });

    return c.json({ ok: true });
  });

  app.get("/auth/me", (c) => {
    const user = resolveSessionUser(c, config);

    if (user === null) {
      return c.json({ authenticated: false, user: null }, 401);
    }

    return c.json({
      authenticated: true,
      user,
      fleetUrl: config.fleetUrl,
    });
  });

  app.all("/mcp", async (c) => handleMcpHttpRequest(mcpDeps, c.req.raw));

  app.use("/api/*", async (c, next) => {
    if (c.req.path === "/api/ping") {
      await next();

      return;
    }

    const user = resolveSessionUser(c, config);

    if (user === null) {
      return c.json({ error: "Unauthorized" }, 401);
    }

    await next();
  });

  app.get("/api/sse", (_c) => {
    const encoder = new TextEncoder();
    let unsubscribe: (() => void) | undefined;
    let heartbeat: ReturnType<typeof setInterval> | undefined;

    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(
          encoder.encode(`event: ready\ndata: ${JSON.stringify({ ok: true })}\n\n`),
        );

        unsubscribe = sseBroker.subscribe((event) => {
          controller.enqueue(encoder.encode(`event: ${event.type}\ndata: ${event.dataJson}\n\n`));
        });

        heartbeat = setInterval(() => {
          controller.enqueue(encoder.encode(": keepalive\n\n"));
        }, 25_000);
      },
      cancel() {
        unsubscribe?.();

        if (heartbeat !== undefined) {
          clearInterval(heartbeat);
        }
      },
    });

    return new Response(stream, {
      headers: {
        "content-type": "text/event-stream; charset=utf-8",
        "cache-control": "no-cache",
        connection: "keep-alive",
      },
    });
  });

  app.get("/api/portfolio", (c) => {
    const entry = config.repo.getPortfolio();

    return c.json({ portfolio: entry?.portfolio ?? null, contentHash: entry?.contentHash ?? null });
  });

  app.put("/api/portfolio", async (c) => {
    const body = MasterPortfolioSchema.parse(await c.req.json());
    const contentHash = await config.repo.savePortfolio(body);

    if (config.fleetEmitter !== undefined) {
      await config.fleetEmitter.emit({
        type: "bigboi.portfolio.updated",
        source: "plugin:big-boi",
        subject: "portfolio/master",
        severity: "info",
        title: "Updated master portfolio",
        dedupeKey: `portfolio:${contentHash}`,
        timestamp: body.updatedAt,
        payload: { visibility: "public", contentHash },
      });
    }

    sseBroker.publish("portfolio.updated", JSON.stringify({ contentHash }));

    return c.json({ ok: true, contentHash });
  });

  app.get("/api/artifacts", (c) => c.json({ artifacts: config.repo.listArtifacts() }));

  app.post("/api/artifacts", async (c) => {
    const formData = await c.req.formData();
    const parsedTitle = z.string().trim().min(1).safeParse(formData.get("title"));
    const kindEntry = formData.get("kind");
    const visibilityEntry = formData.get("visibility");
    const fileEntry = formData.get("file");

    if (!parsedTitle.success || !(fileEntry instanceof File)) {
      return c.json({ error: "Expected multipart form fields: title and file" }, 400);
    }

    const titleEntry = parsedTitle.data;

    const kind =
      kindEntry === "diagram" ||
      kindEntry === "video" ||
      kindEntry === "pdf" ||
      kindEntry === "link"
        ? kindEntry
        : "image";

    const visibility = visibilityEntry === "public" ? "public" : "private";
    const id = `art-${crypto.randomBytes(6).toString("hex")}`;
    const ext = path.extname(fileEntry.name) || ".bin";
    const safeFilename = `${id}${ext.replace(/[^a-zA-Z0-9.]/g, "")}`;

    await fs.mkdir(config.mediaDir, { recursive: true });
    const filePath = path.join(config.mediaDir, safeFilename);
    const bytes = new Uint8Array(await fileEntry.arrayBuffer());
    await fs.writeFile(filePath, bytes);
    const sha256 = `sha256:${crypto.createHash("sha256").update(bytes).digest("hex")}`;

    const saved = config.repo.saveArtifact({
      id,
      assetKey: `asset://${id}`,
      kind,
      title: titleEntry,
      mimeType: fileEntry.type || "application/octet-stream",
      filePath,
      sha256,
      visibility,
      createdAt: new Date().toISOString(),
    });

    return c.json({ artifact: saved }, 201);
  });

  app.get("/api/resumes", (c) => c.json({ resumes: config.repo.listResumeVersions() }));

  app.post("/api/resumes/tailor", async (c) => {
    const entry = config.repo.getPortfolio();

    if (entry === null) {
      return c.json({ error: "Initialize master portfolio before tailoring resumes" }, 400);
    }

    const input = TailorRequestSchema.parse(await c.req.json());

    const result = await tailorResumeForJd({
      master: entry.portfolio,
      jdText: input.jdText,
      company: input.company,
      roleTitle: input.roleTitle,
      prompt: input.prompt,
      isPublicDefault: input.isPublicDefault,
      typstRunner: config.typstRunner,
      llmRewriter: config.llmRewriter,
    });

    if (result.pdfBytes !== undefined && result.version.pdfAssetKey !== undefined) {
      await fs.mkdir(config.mediaDir, { recursive: true });
      const pdfPath = path.join(config.mediaDir, `resume-${result.version.id}.pdf`);
      await fs.writeFile(pdfPath, result.pdfBytes);
      config.repo.saveArtifact({
        id: `resume-${result.version.id}`,
        assetKey: result.version.pdfAssetKey,
        kind: "pdf",
        title: `${input.company ?? "Tailored"} ${input.roleTitle ?? "Resume"}`.trim(),
        filePath: pdfPath,
        mimeType: "application/pdf",
        visibility: input.isPublicDefault ? "public" : "private",
        createdAt: result.version.createdAt,
      });
    }

    const saved = config.repo.saveResumeVersion(result.version);
    sseBroker.publish("resume.generated", JSON.stringify(saved));

    return c.json({ version: saved }, 201);
  });

  app.get("/api/resumes/:id/html", (c) => {
    const version = config.repo.getResumeVersionById(c.req.param("id"));

    if (version === null) {
      return c.json({ error: "Resume version not found" }, 404);
    }

    return c.html(renderResumeHtml(version.resume));
  });

  app.get("/api/resumes/:id/pdf", async (c) => {
    const version = config.repo.getResumeVersionById(c.req.param("id"));

    if (version === null || version.pdfAssetKey === undefined) {
      return c.json({ error: "Resume PDF not available" }, 404);
    }

    const artifact = config.repo.getArtifactByKey(version.pdfAssetKey);

    if (artifact?.filePath === undefined) {
      return c.json({ error: "PDF file missing on disk" }, 404);
    }

    const pdfBytes = await fs.readFile(artifact.filePath);

    return new Response(pdfBytes, {
      headers: {
        "content-type": "application/pdf",
        "content-disposition": `inline; filename="${version.slug}.pdf"`,
      },
    });
  });

  app.get("/api/posts", (c) => c.json({ posts: config.repo.listPosts(false) }));

  app.post("/api/posts", async (c) => {
    const input = PostUpdatePayloadSchema.extend({
      title: z.string().trim().min(1),
      bodyMdx: z.string().default(""),
    }).parse(await c.req.json());

    const nowIso = new Date().toISOString();
    const id = `post-${crypto.randomBytes(6).toString("hex")}`;
    const slug = slugify(input.slug ?? input.title);
    const filePath = path.join(config.obsidianPostsDir, `${slug}.mdx`);
    const publish = input.publish ?? false;
    const status = input.status ?? (publish ? "published" : "draft");

    const draft: PostDocument = PostDocumentSchema.parse({
      frontmatter: {
        id,
        title: input.title,
        slug,
        kind: input.kind ?? "article",
        source: "studio",
        status,
        publish,
        summary: input.summary,
        tags: input.tags ?? [],
        publishedAt: publish ? nowIso : undefined,
        updatedAt: nowIso,
        giscusEnabled: input.giscusEnabled ?? true,
      },
      bodyMdx: input.bodyMdx,
      sourceFilePath: filePath,
      contentHash: computeSha256(`${input.title}\n${input.bodyMdx}`),
      hasUnpublishedChanges: true,
    });

    const writtenHash = await writePostAtomically(filePath, draft);
    const saved = await config.repo.upsertPost({ ...draft, contentHash: writtenHash });
    sseBroker.publish("post.updated", JSON.stringify(saved));

    return c.json({ post: saved }, 201);
  });

  app.patch("/api/posts/:id", async (c) => {
    const existing = config.repo.getPostById(c.req.param("id"));

    if (existing === null) {
      return c.json({ error: "Post not found" }, 404);
    }

    const patch = PostUpdatePayloadSchema.parse(await c.req.json());
    const nowIso = new Date().toISOString();
    const nextPublish = patch.publish ?? existing.frontmatter.publish;
    const nextStatus = patch.status ?? (nextPublish ? "published" : existing.frontmatter.status);
    const nextBody = patch.bodyMdx ?? existing.bodyMdx;

    const updated: PostDocument = PostDocumentSchema.parse({
      frontmatter: {
        ...existing.frontmatter,
        title: patch.title ?? existing.frontmatter.title,
        slug: patch.slug !== undefined ? slugify(patch.slug) : existing.frontmatter.slug,
        kind: patch.kind ?? existing.frontmatter.kind,
        status: nextStatus,
        publish: nextPublish,
        summary: patch.summary ?? existing.frontmatter.summary,
        tags: patch.tags ?? existing.frontmatter.tags,
        giscusEnabled: patch.giscusEnabled ?? existing.frontmatter.giscusEnabled,
        publishedAt: existing.frontmatter.publishedAt ?? (nextPublish ? nowIso : undefined),
        updatedAt: nowIso,
      },
      bodyMdx: nextBody,
      sourceFilePath: existing.sourceFilePath,
      contentHash: computeSha256(`${patch.title ?? existing.frontmatter.title}\n${nextBody}`),
      hasUnpublishedChanges: true,
    });

    const targetPath =
      updated.sourceFilePath ??
      path.join(config.obsidianPostsDir, `${updated.frontmatter.slug}.mdx`);

    const writtenHash = await writePostAtomically(targetPath, updated);

    const saved = await config.repo.upsertPost({
      ...updated,
      sourceFilePath: targetPath,
      contentHash: writtenHash,
    });

    sseBroker.publish("post.updated", JSON.stringify(saved));

    return c.json({ post: saved });
  });

  app.get("/api/docs", (c) =>
    c.json({
      docs: config.repo.listDocs(),
      graph: config.repo.getDocGraph(new Date().toISOString()),
    }),
  );

  app.get("/api/references", (c) => c.json({ references: config.repo.listReferences() }));

  app.post("/api/references", async (c) => {
    const input = ReferenceCreatePayloadSchema.parse(await c.req.json());
    const nowIso = new Date().toISOString();

    const metadata =
      input.url !== undefined ? await resolveUrlMetadata(input.url, config.fetchFn) : {};

    const saved = await config.repo.upsertReference(
      ReferenceSchema.parse({
        id: `ref-${crypto.randomBytes(6).toString("hex")}`,
        url: input.url,
        title: input.title ?? metadata.title ?? input.url ?? "Saved Note",
        description: metadata.description,
        note: input.note,
        imageUrl: metadata.imageUrl,
        mediaAssetKeys: [],
        tags: input.tags,
        category: input.category,
        source: "studio",
        readState: "unread",
        visibility: input.visibility,
        createdAt: nowIso,
        updatedAt: nowIso,
      }),
    );

    sseBroker.publish("reference.saved", JSON.stringify(saved));

    return c.json({ reference: saved }, 201);
  });

  app.patch("/api/references/:id", async (c) => {
    const existing = config.repo.getReferenceById(c.req.param("id"));

    if (existing === null) {
      return c.json({ error: "Reference not found" }, 404);
    }

    const patch = ReferencePatchPayloadSchema.parse(await c.req.json());

    const saved = await config.repo.upsertReference({
      ...existing,
      title: patch.title ?? existing.title,
      note: patch.note ?? existing.note,
      tags: patch.tags ?? existing.tags,
      readState: patch.readState ?? existing.readState,
      visibility: patch.visibility ?? existing.visibility,
      updatedAt: new Date().toISOString(),
    });

    sseBroker.publish("reference.saved", JSON.stringify(saved));

    return c.json({ reference: saved });
  });

  app.get("/api/events/public-preview", (c) =>
    c.json({ events: config.repo.listPublicEvents(100) }),
  );

  app.get("/api/search", async (c) => {
    const query = c.req.query("q") ?? "";

    if (query.trim().length === 0) {
      return c.json({ hits: [] });
    }

    const hits = await config.repo.knowledgeSearch(query, 15);

    return c.json({ hits });
  });

  app.post("/api/publish", async (c) => {
    try {
      const outcome = await publishPublicSite({
        ...config.publishDefaults,
        repo: config.repo,
        fleetEmitter: config.fleetEmitter,
      });

      sseBroker.publish("site.published", JSON.stringify(outcome));

      return c.json(outcome);
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      console.error("Publish public site failed", error);

      return c.json({ error: message }, 500);
    }
  });

  if (config.studioDistDir !== undefined) {
    const distRoot = path.resolve(config.studioDistDir);

    app.get("*", async (c) => {
      const reqPath = c.req.path === "/" ? "/index.html" : c.req.path;
      const candidate = path.resolve(distRoot, `.${reqPath}`);

      if (!candidate.startsWith(distRoot)) {
        return c.text("Forbidden", 403);
      }

      const tryRead = async (target: string) => {
        try {
          return await fs.readFile(target);
        } catch (error) {
          console.debug(`Static asset miss for ${target}`, error);

          return null;
        }
      };

      const direct = await tryRead(candidate);
      const body = direct ?? (await tryRead(path.join(distRoot, "index.html")));

      if (body === null) {
        return c.text("Studio UI not built yet", 404);
      }

      const ext = direct !== null ? path.extname(candidate) : ".html";
      const contentType = MIME_BY_EXTENSION.get(ext) ?? "application/octet-stream";

      return new Response(Uint8Array.from(body), {
        headers: { "content-type": contentType },
      });
    });
  }

  return app;
}

export type JsonFieldValue = JsonValue;
