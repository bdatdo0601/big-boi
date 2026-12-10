import { describe, expect, it } from "vitest";

import { artifactFileUrl, deriveImageTitle, resolvePostBadge } from "../src/api/client.js";
import {
  FleetStreamConfigSchema,
  FleetStreamPreviewSchema,
  FleetStreamReplaySchema,
  FleetStreamResponseSchema,
  MediaReviewSchema,
  PublishStatusSchema,
  type PostDocument,
} from "../src/api/schema.js";
import { RULE_PRESETS } from "../src/lib/eventRules.js";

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
    expect(deriveImageTitle("vacation")).toBe("vacation");
    expect(deriveImageTitle(".png")).toBe("Untitled Image");
    expect(artifactFileUrl("art-123/4")).toBe("/api/artifacts/art-123%2F4/file");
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
  });
});
