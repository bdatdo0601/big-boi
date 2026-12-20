import { describe, expect, it } from "vitest";

import { InterestStateResponseSchema } from "../src/api/schema.js";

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
      feedUrls: {
        publicRss: "https://example.com/interest/rss.xml",
        publicJson: "https://example.com/interest/feed.json",
        publicPage: "https://example.com/interest/",
      },
    });

    expect(parsed.config.visibility).toBe("private");
    expect(parsed.feedUrls.publicRss).toBe("https://example.com/interest/rss.xml");
    expect(parsed.config.eventTypes).toEqual([]);
    expect(parsed.config.eventSources).toEqual([]);
    expect(parsed.sources).toEqual([]);
    expect(parsed.items).toEqual([]);
    expect(parsed.mergedItems).toHaveLength(1);
    expect(parsed.mergedItems[0]?.tags).toEqual([]);
    expect(parsed.mergedItems[0]?.read).toBe(false);
    expect(parsed.mergedItems[0]?.muted).toBe(false);
  });
});
