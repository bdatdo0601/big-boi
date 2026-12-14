import { createServer, type Server } from "node:http";

import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { z } from "zod";

import {
  artifactFileUrl,
  deriveImageTitle,
  fetchJson,
  isHeicFile,
  resolvePostBadge,
  setAuthExpiredHandler,
} from "../src/api/client.js";
import {
  EventStreamCatalogSchema,
  FleetBusEventsResponseSchema,
  FleetStreamConfigSchema,
  FleetStreamPreviewSchema,
  FleetStreamReplaySchema,
  FleetStreamResponseSchema,
  MediaReviewSchema,
  PostDocumentSchema,
  PosterOptionSchema,
  PosterSearchResponseSchema,
  PublishStatusSchema,
  ResumeDocumentSchema,
  ResumeRenderMetaSchema,
  ResumeVersionSchema,
  SiteConfigResponseSchema,
  XDiagnosticsSchema,
  XPullResultSchema,
  type PostDocument,
} from "../src/api/schema.js";
import { SocialMediaSyncReportSchema } from "../src/api/client.js";
import { RULE_PRESETS } from "../src/lib/eventRules.js";
import { resolveStudioRoute } from "../src/lib/studioRoutes.js";

function makePost(overrides: {
  readonly status: "draft" | "published" | "archived";
  readonly publish: boolean;
  readonly hasUnpublishedChanges: boolean;
}): PostDocument {
  return {
    frontmatter: {
      id: "p1",
      title: "Sample",
      slug: "sample",
      kind: "article",
      source: "obsidian",
      status: overrides.status,
      publish: overrides.publish,
      tags: [],
      mediaAssetKeys: [],
      updatedAt: "2026-12-09T12:00:00Z",
      giscusEnabled: true,
    },
    bodyMdx: "Hello",
    contentHash: "sha256:1",
    hasUnpublishedChanges: overrides.hasUnpublishedChanges,
  };
}

describe("Studio client helpers", () => {
  it("computes clear Obsidian sync badges for every post state", () => {
    expect(
      resolvePostBadge(makePost({ status: "draft", publish: false, hasUnpublishedChanges: false })),
    ).toEqual({ label: "Draft", tone: "slate" });

    expect(
      resolvePostBadge(
        makePost({ status: "published", publish: true, hasUnpublishedChanges: false }),
      ),
    ).toEqual({ label: "Published", tone: "green" });

    expect(
      resolvePostBadge(
        makePost({ status: "published", publish: true, hasUnpublishedChanges: true }),
      ),
    ).toEqual({ label: "Unpublished Changes", tone: "amber" });

    expect(
      resolvePostBadge(
        makePost({ status: "archived", publish: false, hasUnpublishedChanges: false }),
      ),
    ).toEqual({ label: "Archived", tone: "zinc" });
  });

  it("derives readable image titles and artifact file URLs", () => {
    expect(deriveImageTitle("PXL_2026-sunset_beach.jpg")).toBe("PXL 2026 sunset beach");
    expect(deriveImageTitle("IMG_1234.HEIC")).toBe("IMG 1234");
    expect(deriveImageTitle("vacation")).toBe("vacation");
    expect(deriveImageTitle(".png")).toBe("Untitled Image");
    expect(artifactFileUrl("art-123/4")).toBe("/api/artifacts/art-123%2F4/file");
  });

  it("detects HEIC and HEIF files by extension or MIME type", () => {
    expect(isHeicFile("IMG_1234.HEIC")).toBe(true);
    expect(isHeicFile("photo.heif")).toBe(true);
    expect(isHeicFile("camera.hif")).toBe(true);
    expect(isHeicFile("upload.bin", "image/heic")).toBe(true);
    expect(isHeicFile("upload.bin", "image/heif; charset=binary")).toBe(true);
    expect(isHeicFile("photo.jpg", "image/jpeg")).toBe(false);
    expect(isHeicFile("photo.avif", "image/avif")).toBe(false);
  });

  it("parses Hall of Media reviews and exposes the Bluesky thought preset", () => {
    const parsed = MediaReviewSchema.parse({
      id: "media-frieren",
      slug: "frieren",
      title: "Frieren",
      mediaType: "TV-Series",
      tags: ["TV-Series", "Media"],
      genres: ["Fantasy"],
      ended: true,
      priority: 75,
      addedDate: "2025-07-15",
      consumed: false,
      started: false,
      status: "queued",
      updatedAt: "2026-12-10T12:00:00Z",
    });

    expect(parsed.status).toBe("queued");
    expect(parsed.priority).toBe(75);
    const bskyPreset = RULE_PRESETS.find((p) => p.id === "preset-bluesky");

    expect(bskyPreset?.promoteToThought).toBe(true);
    const xPreset = RULE_PRESETS.find((p) => p.id === "preset-x");

    expect(xPreset?.promoteToThought).toBe(true);
    expect(RULE_PRESETS.find((p) => p.id === "preset-merged-prs")?.typePattern).toBe(
      "^bigboi\\.github\\.pr\\.merged$",
    );
    expect(RULE_PRESETS.find((p) => p.id === "preset-releases")?.typePattern).toBe(
      "^bigboi\\.github\\.release$",
    );
  });

  it("parses X diagnostics and pull result payloads", () => {
    const diag = XDiagnosticsSchema.parse({
      handle: "exampleuser",
      handleSource: "oauth2",
      userId: "112233",
      authMode: "oauth2",
      oauthConfigured: true,
      oauthConnected: true,
      tokenExpiresAt: "2026-12-11T16:00:00Z",
      redirectUri: "https://bigboi.fleet.example.com/api/events/x/oauth/callback",
      fleetAvailable: true,
      pullStatus: {
        name: "x",
        kind: "plugin_pull",
        interval_minutes: 3,
        last_item_count: 2,
        cursor: "987654",
      },
    });

    expect(diag.authMode).toBe("oauth2");
    expect(diag.oauthConfigured).toBe(true);
    expect(diag.oauthConnected).toBe(true);
    expect(diag.tokenExpiresAt).toBe("2026-12-11T16:00:00Z");
    expect(diag.redirectUri).toBe("https://bigboi.fleet.example.com/api/events/x/oauth/callback");
    expect(diag.pullStatus?.interval_minutes).toBe(3);

    const pullRes = XPullResultSchema.parse({
      handle: "exampleuser",
      handleSource: "oauth2",
      userId: "112233",
      authMode: "oauth2",
      directCount: 1,
      sampleTitles: ["Hello from X"],
      fleetTriggered: true,
    });

    expect(pullRes.directCount).toBe(1);
    expect(pullRes.fleetTriggered).toBe(true);
  });

  it("parses live auto-publish status payloads", () => {
    const parsed = PublishStatusSchema.parse({
      enabled: true,
      state: "scheduled",
      debounceMs: 10000,
      scheduledAt: "2026-12-10T15:00:10Z",
      pendingReasons: ["post.updated"],
      lastUploadedFiles: 3,
      lastInvalidated: true,
    });

    expect(parsed.enabled).toBe(true);
    expect(parsed.state).toBe("scheduled");
    expect(parsed.pendingReasons).toEqual(["post.updated"]);
    expect(parsed.lastUploadedFiles).toBe(3);
    expect(parsed.lastInvalidated).toBe(true);

    const errored = PublishStatusSchema.parse({
      enabled: true,
      state: "error",
      debounceMs: 10000,
      lastError: "s3 sync failed",
    });

    expect(errored.state).toBe("error");
    expect(errored.lastError).toBe("s3 sync failed");
    expect(errored.lastUploadedFiles).toBe(0);
    expect(errored.lastInvalidated).toBe(false);
  });

  it("accepts null array fields from Go nil slices in Fleet stream responses", () => {
    const preview = FleetStreamPreviewSchema.parse({
      evaluated: 5,
      projected: 0,
      items: null,
    });

    expect(preview.items).toEqual([]);

    const replay = FleetStreamReplaySchema.parse({
      evaluated: 5,
      projected: 0,
      upserted: 0,
      deleted: 1,
      items: null,
    });

    expect(replay.items).toEqual([]);

    const cfg = FleetStreamConfigSchema.parse({
      rules: null,
      mutes: null,
      sources: null,
    });

    expect(cfg.rules).toEqual([]);
    expect(cfg.mutes).toEqual([]);

    const resp = FleetStreamResponseSchema.parse({
      available: true,
      config: { rules: null, mutes: null },
      observed_categories: null,
      items: null,
    });

    expect(resp.available).toBe(true);
    expect(resp.observed_categories).toBeUndefined();
    expect(resp.items).toBeUndefined();

    const offlineBus = FleetBusEventsResponseSchema.parse({
      available: false,
      reason: "offline",
      events: null,
    });

    expect(offlineBus.available).toBe(false);
    expect(offlineBus.events).toEqual([]);

    const liveBus = FleetBusEventsResponseSchema.parse({
      available: true,
      has_more: true,
      events: [
        {
          schema_version: "fleet.event.v1",
          id: 99,
          type: "github.push",
          kind: "vcs",
          visibility: "private",
          tags: ["git"],
          source: "github",
          actor: "octocat",
          title: "Pushed commits",
          decision: {
            stage: "ingress",
            outcome: "digest",
            actor_type: "rule",
            actor_id: "default",
            reason: "Low-urgency commit batched",
          },
          payload: null,
          created_at: "2026-12-10T12:00:00Z",
        },
      ],
    });

    expect(liveBus.available).toBe(true);
    expect(liveBus.events).toHaveLength(1);
    expect(liveBus.events[0]?.schema_version).toBe("fleet.event.v1");
    expect(liveBus.events[0]?.decision?.outcome).toBe("digest");
    expect(liveBus.events[0]?.payload).toBeUndefined();

    const catalog = EventStreamCatalogSchema.parse({
      outbound: null,
      knownTypes: null,
      subscribes: null,
    });

    expect(catalog.outbound).toEqual([]);
    expect(catalog.knownTypes).toEqual([]);
    expect(catalog.subscribes).toEqual([]);
  });

  it("parses two-layer ResumeDocument, ResumeRenderMeta, and ResumeVersion payloads", () => {
    const doc = ResumeDocumentSchema.parse({
      schemaVersion: "1.0.0",
      header: {
        name: "Sample User",
        email: "user@example.com",
        location: "Springfield, IL",
        links: [{ kind: "github", label: "sampleuser", url: "https://github.com/sampleuser" }],
      },
      layout: {
        paper: "us-letter",
        density: "auto",
        fitMode: "auto_density",
        showHeaderIcons: true,
      },
      sections: [
        {
          id: "sec-skills",
          kind: "key_value",
          title: "Competencies",
          visible: true,
          keyValues: [{ id: "sk-1", label: "Languages", values: ["Go", "TypeScript"] }],
        },
      ],
    });

    expect(doc.sections[0]?.kind).toBe("key_value");

    const render = ResumeRenderMetaSchema.parse({
      pageCount: 1,
      fitsOnePage: true,
      fillPercent: 88.5,
      overflowPt: 0,
      resolvedDensity: "balanced",
      sectionHeights: [
        { id: "sec-skills", title: "Competencies", heightPt: 42.5, startPage: 1, endPage: 1 },
      ],
    });

    expect(render.fitsOnePage).toBe(true);
    expect(render.sectionHeights[0]?.heightPt).toBe(42.5);

    const rv = ResumeVersionSchema.parse({
      id: "rv-sample",
      slug: "sample",
      name: "Sample Resume",
      visibility: "private",
      isPublicDefault: false,
      document: doc,
      render,
      pageCount: 1,
      createdAt: "2026-12-10T00:00:00Z",
      updatedAt: "2026-12-10T00:00:00Z",
    });

    expect(rv.visibility).toBe("private");
    expect(rv.document.header.name).toBe("Sample User");
  });

  it("validates PosterOptionSchema and PosterSearchResponseSchema", () => {
    const opt = PosterOptionSchema.parse({
      title: "Andor",
      subtitle: "Scripted",
      year: "2022",
      mediaType: "TV-Series",
      source: "TMDB",
      imageUrl: "https://image.tmdb.org/t/p/w500/andor.jpg",
      thumbUrl: "https://image.tmdb.org/t/p/w342/andor.jpg",
    });

    expect(opt.source).toBe("TMDB");

    const res = PosterSearchResponseSchema.parse({
      query: "Andor",
      mediaType: "TV-Series",
      options: [opt],
    });

    expect(res.options).toHaveLength(1);
    expect(res.options[0]?.title).toBe("Andor");
  });

  it("parses PostDocumentSchema with socialMeta and SocialMediaSyncReportSchema", () => {
    const post = PostDocumentSchema.parse({
      frontmatter: {
        id: "post-x-1",
        title: "Sample X thought",
        slug: "sample-x-thought",
        kind: "thought",
        source: "x",
        status: "published",
        publish: true,
        tags: ["x"],
        externalUrl: "https://x.com/sampleuser/status/1885594574334103911",
        socialMeta: {
          authorName: "Sample User",
          authorHandle: "sampleuser",
          verified: true,
          likes: 42,
          reposts: 7,
          replies: 5,
          quotes: 3,
          bookmarks: 11,
          views: 12500,
          language: "en",
          edited: false,
          linkCard: {
            url: "https://example.com/release",
            title: "Example Release",
            domain: "example.com",
          },
          quote: {
            authorName: "Quote Author",
            authorHandle: "quoteauthor",
            text: "Quoted thought",
          },
          syncedAt: "2026-12-11T15:00:00Z",
        },
        updatedAt: "2026-12-11T15:00:00Z",
      },
      bodyMdx: "Sample X thought",
      contentHash: "abc123",
    });

    expect(post.frontmatter.socialMeta?.likes).toBe(42);
    expect(post.frontmatter.socialMeta?.linkCard?.domain).toBe("example.com");
    expect(post.frontmatter.socialMeta?.quote?.authorHandle).toBe("quoteauthor");

    const syncReport = SocialMediaSyncReportSchema.parse({
      checked: 10,
      enriched: 2,
      noMedia: 8,
      failed: 0,
      postsRepaired: 0,
      eventsRepaired: 0,
      metaUpdated: 9,
    });

    expect(syncReport.metaUpdated).toBe(9);
  });
});

describe("fetchJson auth and error handling", () => {
  let server: Server;
  let baseUrl = "";

  beforeAll(async () => {
    server = createServer((req, res) => {
      if (req.url === "/ok") {
        res.writeHead(200, { "content-type": "application/json" });
        res.end(JSON.stringify({ value: "hello" }));

        return;
      }

      if (req.url === "/unauthorized") {
        res.writeHead(401, { "content-type": "application/json" });
        res.end(JSON.stringify({ error: "session expired" }));

        return;
      }

      if (req.url === "/server-error") {
        res.writeHead(500, { "content-type": "application/json" });
        res.end(JSON.stringify({ error: "database unavailable" }));

        return;
      }

      res.writeHead(502, { "content-type": "text/plain" });
      res.end("bad gateway");
    });

    await new Promise<void>((resolve) => {
      server.listen(0, "127.0.0.1", () => {
        const info = z.object({ port: z.number().int().positive() }).parse(server.address());
        baseUrl = `http://127.0.0.1:${String(info.port)}`;
        resolve();
      });
    });
  });

  afterAll(async () => {
    setAuthExpiredHandler(null);
    await new Promise<void>((resolve, reject) => {
      server.close((err) => {
        if (err !== undefined) {
          reject(err);

          return;
        }

        resolve();
      });
    });
  });

  it("parses valid JSON responses and triggers auth-expired callback only on 401", async () => {
    const schema = z.object({ value: z.string() });
    const ok = await fetchJson(`${baseUrl}/ok`, schema);

    expect(ok).toEqual({ value: "hello" });

    let expiredCalls = 0;
    setAuthExpiredHandler(() => {
      expiredCalls += 1;
    });

    await expect(fetchJson(`${baseUrl}/unauthorized`, schema)).rejects.toThrow(
      `Request ${baseUrl}/unauthorized failed (401): session expired`,
    );
    expect(expiredCalls).toBe(1);

    await expect(fetchJson(`${baseUrl}/server-error`, schema)).rejects.toThrow(
      `Request ${baseUrl}/server-error failed (500): database unavailable`,
    );
    expect(expiredCalls).toBe(1);

    await expect(fetchJson(`${baseUrl}/bad-gateway`, schema)).rejects.toThrow(
      `Request ${baseUrl}/bad-gateway failed (502)`,
    );
    expect(expiredCalls).toBe(1);

    setAuthExpiredHandler(null);
    await expect(fetchJson(`${baseUrl}/unauthorized`, schema)).rejects.toThrow("(401)");
    expect(expiredCalls).toBe(1);
  });

  it("parses SiteConfigResponse with omitted optional fields and resolves /site route", () => {
    const parsed = SiteConfigResponseSchema.parse({
      config: {},
      effective: {
        ownerName: "Alex Rivera",
        siteTitle: "alexrivera.dev",
        publicOrigin: "https://alexrivera.dev",
        enableSubdomainRouting: true,
        studioUrl: "https://bigboi.fleet.example.com",
        fleetUrl: "https://fleet.example.com",
        pingUrl: "https://bigboi.fleet.example.com/api/ping",
        allowedOrigins: ["https://alexrivera.dev"],
      },
      detectedFleetDomain: "fleet.example.com",
      configSource: "file",
      oauthCallbacks: {
        pocketIdRedirectUri: "https://bigboi.fleet.example.com/auth/callback",
      },
    });

    expect(parsed.config.ownerName).toBe("");
    expect(parsed.config.allowedOrigins).toEqual([]);
    expect(parsed.effective.siteTitle).toBe("alexrivera.dev");
    expect(parsed.oauthCallbacks.pocketIdRedirectUri).toBe(
      "https://bigboi.fleet.example.com/auth/callback",
    );

    const route = resolveStudioRoute("/site", "");
    expect(route.tab).toBe("site");
    expect(route.canonicalPath).toBe("/site");
    expect(route.needsReplace).toBe(false);
  });
});
