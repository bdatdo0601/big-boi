import { describe, expect, it } from "vitest";

import { buildAppSyncSubprotocolHeader } from "../src/events.js";
import { buildReferenceTree } from "../src/references.js";

describe("web-islands utilities", () => {
  it("builds nested reference trees from dotted tags", () => {
    const tree = buildReferenceTree([
      {
        id: "r1",
        title: "templ",
        tags: ["go.web"],
        source: "studio",
        visibility: "public",
        createdAt: "2026-12-09T12:00:00Z",
        updatedAt: "2026-12-09T12:00:00Z",
      },
      {
        id: "r2",
        title: "Untagged",
        tags: [],
        source: "studio",
        visibility: "public",
        createdAt: "2026-12-09T12:00:00Z",
        updatedAt: "2026-12-09T12:00:00Z",
      },
    ]);

    expect(tree.tagless).toHaveLength(1);
    expect(tree.nodes).toHaveLength(1);
    expect(tree.nodes[0]?.name).toBe("Go");
    expect(tree.nodes[0]?.children[0]?.name).toBe("Web");
    expect(tree.nodes[0]?.children[0]?.references[0]?.id).toBe("r1");
  });

  it("encodes AppSync WebSocket subprotocol headers cleanly", () => {
    const header = buildAppSyncSubprotocolHeader(
      "example.appsync-api.us-east-1.amazonaws.com",
      "da2-secret",
    );

    expect(header.startsWith("header-")).toBe(true);
    expect(header.includes("=")).toBe(false);
  });
});
