import { describe, expect, it } from "vitest";

import {
  InterestStateResponseSchema,
  InterestTokenRotateResponseSchema,
} from "../src/api/schema.js";

describe("Interest stream Studio schemas", () => {
  it("parses interest state with nullish lists defaulting to empty arrays", () => {
    const parsed = InterestStateResponseSchema.parse({
      config: {
        id: "default",
        title: "Interest Stream",
        visibility: "private",
        maxItems: 50,
        pollIntervalMinutes: 15,
        includeStoredEvents: true,
        includeFleetBusEvents: false,
        eventTypes: null,
        eventSources: null,
        includePosts: false,
        includeReferences: false,
        updatedAt: "2026-12-11T12:00:00Z",
      },
      sources: null,
      items: null,
      mergedItems: [
        {
          id: "fi-1",
          guid: "guid-1",
          origin: "rss",
          kind: "feed",
          sourceId: "src-1",
          sourceName: "Hacker News",
          title: "Show HN: E-ink TRMNL RSS",
          url: "https://news.ycombinator.com/item?id=1",
          tags: null,
          publishedAt: "2026-12-11T11:30:00Z",
        },
      ],
      tokenConfigured: false,
      feedUrls: {
        privateRss: "https://datbdo.com/api/interest/rss.xml",
        privateJson: "https://datbdo.com/api/interest/feed.json",
        publicRss: "https://datbdo.com/interest/rss.xml",
        publicJson: "https://datbdo.com/interest/feed.json",
        publicPage: "https://datbdo.com/interest/",
      },
    });

    expect(parsed.config.visibility).toBe("private");
    expect(parsed.config.eventTypes).toEqual([]);
    expect(parsed.config.eventSources).toEqual([]);
    expect(parsed.sources).toEqual([]);
    expect(parsed.items).toEqual([]);
    expect(parsed.mergedItems).toHaveLength(1);
    expect(parsed.mergedItems[0]?.tags).toEqual([]);
    expect(parsed.mergedItems[0]?.read).toBe(false);
    expect(parsed.mergedItems[0]?.muted).toBe(false);
  });

  it("parses rotated TRMNL token response", () => {
    const rotated = InterestTokenRotateResponseSchema.parse({
      token: "abc123secret",
      rssUrl: "https://datbdo.com/api/interest/rss.xml?token=abc123secret",
      jsonUrl: "https://datbdo.com/api/interest/feed.json?token=abc123secret&limit=15",
    });

    expect(rotated.token).toBe("abc123secret");
    expect(rotated.jsonUrl).toContain("limit=15");
  });

  it("parses Reddit OAuth feed sources and redditConfigured flag", () => {
    const parsed = InterestStateResponseSchema.parse({
      config: {
        id: "default",
        title: "Interest Stream",
        visibility: "private",
        maxItems: 50,
        pollIntervalMinutes: 15,
        updatedAt: "2026-12-11T12:00:00Z",
      },
      sources: [
        {
          id: "src-reddit-abc",
          name: "Reddit Tech",
          url: "https://www.reddit.com/r/trmnl+golang",
          enabled: true,
          kind: "reddit",
          subreddits: ["trmnl", "golang"],
          redditSort: "top",
          redditTimeframe: "day",
          redditLimit: 5,
          tags: ["builder"],
          createdAt: "2026-12-11T12:00:00Z",
          updatedAt: "2026-12-11T12:00:00Z",
        },
      ],
      items: [],
      mergedItems: [],
      tokenConfigured: true,
      redditConfigured: true,
      feedUrls: {
        privateRss: "https://datbdo.com/api/interest/rss.xml",
        privateJson: "https://datbdo.com/api/interest/feed.json",
        publicRss: "https://datbdo.com/interest/rss.xml",
        publicJson: "https://datbdo.com/interest/feed.json",
        publicPage: "https://datbdo.com/interest/",
      },
    });

    expect(parsed.redditConfigured).toBe(true);
    expect(parsed.sources[0]?.kind).toBe("reddit");
    expect(parsed.sources[0]?.subreddits).toEqual(["trmnl", "golang"]);
  });
});
