import { describe, expect, it } from "vitest";

import { PostDocumentSchema, PublicPostSchema } from "../src/index.js";

describe("PostDocumentSchema & PublicPostSchema", () => {
  it("parses an Obsidian draft with Giscus enabled", () => {
    const doc = PostDocumentSchema.parse({
      frontmatter: {
        id: "post-01",
        title: "Moving Private Realm to Fleet Lighthouse",
        slug: "private-realm-on-fleet",
        kind: "article",
        source: "obsidian",
        status: "draft",
        publish: false,
        tags: ["architecture", "fleet"],
        updatedAt: "2026-12-09T12:00:00Z",
      },
      bodyMdx: "# Hello\n\nContent here.",
      sourceFilePath: "Projects/Big Boi/Private Realm.mdx",
      contentHash: "sha256:deadbeef",
      hasUnpublishedChanges: true,
    });

    expect(doc.frontmatter.publish).toBe(false);
    expect(doc.frontmatter.giscusEnabled).toBe(true);
  });

  it("rejects uppercase or spaced slugs", () => {
    const result = PostDocumentSchema.safeParse({
      frontmatter: {
        id: "post-02",
        title: "Invalid Slug",
        slug: "Not Valid Slug",
        kind: "thought",
        source: "bluesky",
        status: "draft",
        updatedAt: "2026-12-09T12:00:00Z",
      },
      bodyMdx: "Short thought",
      contentHash: "sha256:1234",
    });

    expect(result.success).toBe(false);
  });

  it("requires publishedAt and publish=true on PublicPostSchema", () => {
    const missingPublishedAt = PublicPostSchema.safeParse({
      frontmatter: {
        id: "post-03",
        title: "Missing Timestamp",
        slug: "missing-timestamp",
        kind: "article",
        source: "studio",
        status: "published",
        publish: true,
        updatedAt: "2026-12-09T12:00:00Z",
      },
      bodyMdx: "Body",
      readingTimeMinutes: 3,
    });

    expect(missingPublishedAt.success).toBe(false);
  });
});
