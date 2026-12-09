import { describe, expect, it } from "vitest";

import {
  AppSyncPublicMessageSchema,
  DocGraphSchema,
  FleetPluginEventEnvelopeSchema,
  PublicEventFeedSchema,
} from "../src/index.js";

describe("Event & DocGraph Schemas", () => {
  it("validates a FleetPluginEventEnvelope", () => {
    const envelope = FleetPluginEventEnvelopeSchema.parse({
      type: "bigboi.portfolio.updated",
      source: "plugin:big-boi",
      subject: "portfolio/work/robinai",
      title: "Updated RobinAI work entry",
      dedupeKey: "bigboi.portfolio.updated:robinai:1",
      timestamp: "2026-12-09T12:00:00Z",
      payload: {
        visibility: "public",
        changedSections: ["work"],
      },
    });

    expect(envelope.severity).toBe("info");
    expect(envelope.source).toBe("plugin:big-boi");
  });

  it("validates AppSyncPublicMessage discriminated union and PublicEventFeed", () => {
    const feed = PublicEventFeedSchema.parse({
      generatedAt: "2026-12-09T12:00:00Z",
      events: [
        {
          id: "evt-1",
          type: "blog.published",
          source: "obsidian",
          title: "Published Big Boi v2 post",
          url: "https://datbdo.com/blogs/big-boi-v2",
          tags: ["aws", "fleet"],
          timestamp: "2026-12-09T12:00:00Z",
        },
      ],
    });

    const firstEvent = feed.events[0];
    expect(firstEvent).toBeDefined();

    const msg = AppSyncPublicMessageSchema.parse({
      kind: "public.event",
      event: firstEvent,
    });

    expect(msg.kind).toBe("public.event");
  });

  it("validates DocGraphSchema", () => {
    const graph = DocGraphSchema.parse({
      generatedAt: "2026-12-09T12:00:00Z",
      nodes: [
        {
          id: "welcome",
          slug: "welcome",
          title: "Welcome",
          section: "root",
        },
      ],
      edges: [],
    });

    expect(graph.nodes).toHaveLength(1);
  });
});
