import { describe, expect, it } from "vitest";

import {
  buildAppSyncSubprotocolHeader,
  parseAppSyncEventFrame,
} from "../src/lib/appsync-events.js";
import {
  loadChangelogs,
  loadDocGraph,
  loadDocs,
  loadLatestPublicEvents,
  loadPublicPortfolio,
  loadPublicPosts,
  loadPublicReferences,
} from "../src/lib/content.js";
import { renderMarkdownHtml } from "../src/lib/markdown.js";

describe("Public site content loader & AppSync Events client", () => {
  it("loads and validates all bundled public data files", () => {
    const portfolio = loadPublicPortfolio();
    const posts = loadPublicPosts();
    const docs = loadDocs();
    const graph = loadDocGraph();
    const changelogs = loadChangelogs();
    const references = loadPublicReferences();
    const feed = loadLatestPublicEvents();

    expect(portfolio.basic.name).toBe("Dat Do");
    expect(posts.length).toBeGreaterThan(0);
    expect(docs.length).toBeGreaterThan(0);
    expect(graph.nodes.length).toBe(docs.length);
    expect(changelogs.length).toBeGreaterThan(0);
    expect(references.length).toBeGreaterThan(0);
    expect(feed.events.length).toBeGreaterThan(0);
  });

  it("builds base64url header subprotocol and parses AppSync data frames", () => {
    const headerProto = buildAppSyncSubprotocolHeader("http.appsync.local", "key-123");

    expect(headerProto.startsWith("header-")).toBe(true);
    expect(headerProto).not.toContain("=");

    const payload = {
      kind: "public.event",
      event: {
        id: "evt-live-1",
        type: "blog.published",
        source: "obsidian",
        title: "Live event",
        tags: [],
        timestamp: "2026-12-09T12:00:00Z",
      },
    };

    const parsed = parseAppSyncEventFrame(
      JSON.stringify({
        type: "data",
        event: JSON.stringify(payload),
      }),
    );

    expect(parsed?.kind).toBe("public.event");
    expect(parseAppSyncEventFrame(JSON.stringify({ type: "ka" }))).toBeNull();
  });

  it("renders markdown and strips script tags", () => {
    const html = renderMarkdownHtml(
      "# Hello\n\n![pic](/assets/legacy/a.png)\n<script>alert(1)</script>",
    );

    expect(html).toContain("<h1>Hello</h1>");
    expect(html).toContain('<img src="/assets/legacy/a.png" alt="pic">');
    expect(html).not.toContain("<script>");
  });
});
