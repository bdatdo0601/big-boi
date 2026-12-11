import { describe, expect, it } from "vitest";

import type { CuratedEvent, PostDocument } from "../src/api/schema.js";
import {
  buildPostSourceFilterOptions,
  filterPostsBySource,
  formatPostListDate,
  sortPostsReverseChronological,
} from "../src/lib/posts.js";

function makePost(overrides: {
  readonly id: string;
  readonly title: string;
  readonly source: PostDocument["frontmatter"]["source"];
  readonly kind?: PostDocument["frontmatter"]["kind"];
  readonly publishedAt?: string;
  readonly updatedAt: string;
  readonly sourceEventId?: string;
}): PostDocument {
  return {
    frontmatter: {
      id: overrides.id,
      title: overrides.title,
      slug: overrides.id,
      kind: overrides.kind ?? "thought",
      source: overrides.source,
      status: "published",
      publish: true,
      tags: [],
      mediaAssetKeys: [],
      publishedAt: overrides.publishedAt,
      updatedAt: overrides.updatedAt,
      giscusEnabled: true,
      sourceEventId: overrides.sourceEventId,
    },
    bodyMdx: overrides.title,
    contentHash: overrides.id,
    hasUnpublishedChanges: false,
  };
}

const SAMPLE_POSTS: readonly PostDocument[] = [
  makePost({
    id: "p-x-old",
    title: "Old X tweet",
    source: "x",
    publishedAt: "2023-04-01T12:29:14Z",
    updatedAt: "2026-12-11T14:39:03Z",
    sourceEventId: "evt-x-old",
  }),
  makePost({
    id: "p-manual-est",
    title: "Manual post in EST",
    source: "manual",
    kind: "article",
    publishedAt: "2026-12-10T10:00:00-05:00",
    updatedAt: "2026-12-10T15:00:00Z",
  }),
  makePost({
    id: "p-bsky-latest",
    title: "Latest Bluesky post",
    source: "bluesky",
    publishedAt: "2026-12-11T03:42:30Z",
    updatedAt: "2026-12-11T03:45:00Z",
    sourceEventId: "evt-bsky-latest",
  }),
  makePost({
    id: "p-ig-archive",
    title: "Instagram throwback",
    source: "instagram",
    publishedAt: "2025-12-01T00:00:00Z",
    updatedAt: "2026-12-10T01:00:00Z",
  }),
  makePost({
    id: "p-draft-fallback",
    title: "Draft without publishedAt",
    source: "obsidian",
    kind: "article",
    updatedAt: "2026-12-10T20:00:00Z",
  }),
];

const SAMPLE_EVENTS: readonly CuratedEvent[] = [
  {
    id: "evt-x-old",
    kind: "post",
    rawType: "x.post",
    displaySource: "X",
    source: "pull:x",
    title: "Old X tweet",
    bullets: undefined,
    tags: [],
    public: true,
    timestamp: "2023-04-01T12:29:14Z",
  },
  {
    id: "evt-bsky-latest",
    kind: "post",
    rawType: "bluesky.post",
    displaySource: "Bluesky",
    source: "pull:bluesky",
    title: "Latest Bluesky post",
    bullets: undefined,
    tags: [],
    public: true,
    timestamp: "2026-12-11T03:42:30Z",
  },
  {
    id: "evt-gh-1",
    kind: "code",
    rawType: "github.pr.merged",
    displaySource: "GitHub",
    source: "example-user/big-boi",
    repo: "example-user/big-boi",
    title: "PR #160",
    bullets: undefined,
    tags: [],
    public: true,
    timestamp: "2026-12-10T18:03:29Z",
  },
  {
    id: "evt-strava-1",
    kind: "activity",
    rawType: "strava.run",
    displaySource: "Strava",
    source: "strava",
    title: "Morning run",
    bullets: undefined,
    tags: [],
    public: true,
    timestamp: "2026-12-09T07:00:00Z",
  },
];

describe("Studio posts sorting and source filtering", () => {
  it("sorts posts strictly reverse-chronological across mixed timezones", () => {
    const sorted = sortPostsReverseChronological(SAMPLE_POSTS);
    const ids: string[] = [];

    for (const post of sorted) {
      ids.push(post.frontmatter.id);
    }

    expect(ids).toEqual([
      "p-bsky-latest",
      "p-draft-fallback",
      "p-manual-est",
      "p-ig-archive",
      "p-x-old",
    ]);
  });

  it("builds dynamic filter options including x, instagram, event-promoted, and custom event sources", () => {
    const options = buildPostSourceFilterOptions(SAMPLE_POSTS, SAMPLE_EVENTS);
    const values: string[] = [];

    for (const opt of options) {
      values.push(opt.value);
    }

    expect(options[0]).toEqual({ value: "all", label: "All sources", count: 5 });
    expect(options[1]).toEqual({ value: "event:any", label: "All event sources", count: 2 });
    expect(values).toContain("x");
    expect(values).toContain("instagram");
    expect(values).toContain("bluesky");
    expect(values).toContain("obsidian");
    expect(values).toContain("manual");
    expect(values).toContain("strava");
  });

  it("filters posts by source, event:any, and linked event source", () => {
    const xPosts = filterPostsBySource(SAMPLE_POSTS, "x", SAMPLE_EVENTS);
    expect(xPosts).toHaveLength(1);
    expect(xPosts[0]?.frontmatter.id).toBe("p-x-old");

    const pullXPosts = filterPostsBySource(SAMPLE_POSTS, "pull:x", SAMPLE_EVENTS);
    expect(pullXPosts).toHaveLength(1);
    expect(pullXPosts[0]?.frontmatter.id).toBe("p-x-old");

    const igPosts = filterPostsBySource(SAMPLE_POSTS, "instagram", SAMPLE_EVENTS);
    expect(igPosts).toHaveLength(1);
    expect(igPosts[0]?.frontmatter.id).toBe("p-ig-archive");

    const eventPosts = filterPostsBySource(SAMPLE_POSTS, "event:any", SAMPLE_EVENTS);
    expect(eventPosts).toHaveLength(2);

    expect(
      formatPostListDate(
        makePost({
          id: "p-date",
          title: "Date test",
          source: "x",
          publishedAt: "2023-04-01T12:29:14Z",
          updatedAt: "2026-12-11T14:39:03Z",
        }),
      ),
    ).toBe("2023-04-01");
  });
});
