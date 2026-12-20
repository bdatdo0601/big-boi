import { describe, expect, it } from "vitest";

import {
  type SwupHookRegistrar,
  type SwupHookVisit,
  cleanupPageIslands,
  wireSwupLifecycle,
} from "../src/app.js";
import { clampCarouselIndex, masonryColsForWidth, resolveBlogsColumnCount } from "../src/blogs.js";
import {
  type ObsidianCanvasNode,
  computeArrowPolygon,
  computeCanvasBounds,
  computeEdgeBezier,
  computeFitTransform,
  parseCanvasPayload,
  resolveAutoEdgeSides,
  resolveCanvasColor,
  resolveEdgeAnchor,
} from "../src/canvas.js";
import { changelogCardMatchesCategory } from "../src/changelogs.js";
import {
  isSearchShortcutKey,
  resolveViewportWidth,
  safeHref,
  safeHttpUrl,
  safeMediaUrl,
  scaledVisualViewportWidth,
} from "../src/dom.js";
import {
  extractDocSlugFromHref,
  filterDocSearch,
  parseDocsPagesPayload,
  parseStackParam,
  pushStackSlug,
  removeStackSlug,
  resolveInitialDocsViewMode,
  serializeStackParam,
} from "../src/docs.js";
import {
  buildAppSyncSubprotocolHeader,
  findEventInsertIndex,
  parseAppSyncMessage,
  parseEventTimestampMs,
  parsePublicEventFeed,
} from "../src/events.js";
import {
  buildNeighborSet,
  filterLocalSubgraph,
  parseDocGraphPayload,
  stepForceSimulation,
} from "../src/graph.js";
import { isNavTargetActive, resolveEffectiveNavPath } from "../src/header.js";
import { eventIconSvg, uiIconSvg } from "../src/icons.js";
import {
  interestCardMatches,
  parseInterestJsonFeed,
  uniqueInterestSources,
} from "../src/interest.js";
import {
  computeBubblePosition,
  countActiveMediaFilters,
  formatMediaCountText,
  fuzzyTextMatches,
  matchesMediaFilter,
  mediaMasonryColsForWidth,
} from "../src/media.js";
import { parseMeshPing, resolveEmbedTargetOrigin } from "../src/mesh.js";
import {
  buildReferenceTree,
  estimateTreeNodeWeight,
  matchesReferenceQuery,
  packMasonryColumns,
  parseReferencesJson,
  resolveReferencesColumnCount,
  sortReferences,
  type TreeNode,
} from "../src/references.js";
import { extractShareFields, parsePendingShareItem } from "../src/share.js";
import { resolveCardDismissDirection } from "../src/spring.js";
import { type JsonRecord, isUnknownJsonRecord } from "../src/validate.js";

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

  it("filters Hall of Media cards by status, type, genre, and query", () => {
    const card = {
      status: "queued",
      mediaType: "TV-Series",
      genres: ["Fantasy", "Drama"],
      searchText: "frieren tv-series fantasy",
    };

    expect(
      matchesMediaFilter(card, {
        status: "queued",
        mediaType: "TV-Series",
        genre: "Fantasy",
        query: "frie",
      }),
    ).toBe(true);

    expect(
      matchesMediaFilter(card, {
        status: "consumed",
        mediaType: "TV-Series",
        genre: "Fantasy",
        query: "",
      }),
    ).toBe(false);

    expect(
      matchesMediaFilter(
        {
          status: "consumed",
          mediaType: "Anime",
          genres: ["Sci-Fi"],
          searchText: "steins;gate anime sci-fi attack on titan",
        },
        {
          status: "all",
          mediaType: "all",
          genre: "all",
          query: "steins gate",
        },
      ),
    ).toBe(true);

    expect(fuzzyTextMatches("freiren", "Frieren Beyond Journey's End")).toBe(true);
    expect(fuzzyTextMatches("aot", "Attack on Titan")).toBe(true);
    expect(fuzzyTextMatches("xyz987", "Frieren Beyond Journey's End")).toBe(false);
  });

  it("clamps carousel indices and computes responsive masonry columns", () => {
    expect(clampCarouselIndex(-1, 5)).toBe(0);
    expect(clampCarouselIndex(2, 5)).toBe(2);
    expect(clampCarouselIndex(9, 5)).toBe(4);
    expect(clampCarouselIndex(0, 0)).toBe(0);

    expect(masonryColsForWidth(375)).toBe(1);
    expect(masonryColsForWidth(900)).toBe(2);
    expect(masonryColsForWidth(1200)).toBe(2);
    expect(masonryColsForWidth(1280)).toBe(3);

    expect(resolveBlogsColumnCount(1280, false, false)).toBe(1);
    expect(resolveBlogsColumnCount(390, true, true)).toBe(1);
    expect(resolveBlogsColumnCount(900, true, false)).toBe(2);
    expect(resolveBlogsColumnCount(1280, true, true)).toBe(3);

    expect(scaledVisualViewportWidth(390, 1)).toBe(390);
    expect(scaledVisualViewportWidth(1180, 0.3305)).toBe(390);
    expect(scaledVisualViewportWidth(195, 2)).toBe(390);
    expect(scaledVisualViewportWidth(undefined, 1)).toBeUndefined();
    expect(scaledVisualViewportWidth(0, 1)).toBeUndefined();

    expect(resolveViewportWidth(1200, 390, 390)).toBe(390);
    expect(resolveViewportWidth(390, 390, undefined)).toBe(390);

    expect(mediaMasonryColsForWidth(375)).toBe(2);
    expect(mediaMasonryColsForWidth(520)).toBe(3);
    expect(mediaMasonryColsForWidth(700)).toBe(4);
    expect(mediaMasonryColsForWidth(1000)).toBe(5);
    expect(mediaMasonryColsForWidth(1280)).toBe(6);
    expect(mediaMasonryColsForWidth(1440)).toBe(7);
    expect(mediaMasonryColsForWidth(1640)).toBe(8);

    expect(
      matchesMediaFilter(
        {
          status: "consumed",
          mediaType: "Movie",
          genres: ["Sci-Fi"],
          searchText: "arrival movie sci-fi s masterpiece",
          gradeTier: "S",
        },
        {
          status: "all",
          mediaType: "all",
          genre: "all",
          gradeTier: "S",
          query: "",
        },
      ),
    ).toBe(true);

    expect(
      matchesMediaFilter(
        {
          status: "consumed",
          mediaType: "Movie",
          genres: ["Sci-Fi"],
          searchText: "arrival movie sci-fi s masterpiece",
          gradeTier: "S",
        },
        {
          status: "all",
          mediaType: "all",
          genre: "all",
          gradeTier: "A",
          query: "",
        },
      ),
    ).toBe(false);

    const topPlaced = computeBubblePosition(
      { left: 400, top: 360, width: 160, height: 32 },
      320,
      140,
      1280,
      800,
    );

    expect(topPlaced.placement).toBe("top");
    expect(topPlaced.left).toBe(320);
    expect(topPlaced.top).toBe(208);
    expect(topPlaced.arrowX).toBe(160);

    const flippedBottom = computeBubblePosition(
      { left: 400, top: 40, width: 160, height: 32 },
      320,
      140,
      1280,
      800,
    );

    expect(flippedBottom.placement).toBe("bottom");
    expect(flippedBottom.top).toBe(84);

    const clampedLeft = computeBubblePosition(
      { left: 4, top: 300, width: 20, height: 24 },
      320,
      120,
      1280,
      800,
    );

    expect(clampedLeft.left).toBe(12);
    expect(clampedLeft.arrowX).toBe(20);

    const clampedRight = computeBubblePosition(
      { left: 1250, top: 300, width: 24, height: 24 },
      320,
      120,
      1280,
      800,
    );

    expect(clampedRight.left).toBe(948);
    expect(clampedRight.arrowX).toBe(300);
  });

  it("computes click fling direction for keyword cards and builds SVG icons", () => {
    expect(resolveCardDismissDirection(120, 100, 340, 0)).toBe(-1);
    expect(resolveCardDismissDirection(320, 100, 340, 0)).toBe(1);
    expect(resolveCardDismissDirection(0, 0, 0, 0)).toBe(1);
    expect(resolveCardDismissDirection(0, 0, 0, 1)).toBe(-1);

    expect(eventIconSvg("github.pr.merged", "github").startsWith("<svg")).toBe(true);
    expect(eventIconSvg("github.release.published", "github").startsWith("<svg")).toBe(true);
    expect(eventIconSvg("bluesky.post", "bluesky").startsWith("<svg")).toBe(true);
    expect(eventIconSvg("thought.posted", "instagram").startsWith("<svg")).toBe(true);
    expect(eventIconSvg("unknown.event", "custom").startsWith("<svg")).toBe(true);

    expect(uiIconSvg("copy").startsWith("<svg")).toBe(true);
    expect(uiIconSvg("tree").startsWith("<svg")).toBe(true);
    expect(uiIconSvg("external-link").startsWith("<svg")).toBe(true);
  });

  it("counts active Hall of Media filters, formats counts, and checks search shortcuts", () => {
    expect(
      countActiveMediaFilters({
        mediaType: "all",
        genre: "all",
        gradeTier: "all",
        query: "   ",
        groupMode: "grade",
      }),
    ).toBe(0);

    expect(
      countActiveMediaFilters({
        mediaType: "Anime",
        genre: "Sci-Fi",
        gradeTier: "S",
        query: "frieren",
        groupMode: "type",
      }),
    ).toBe(5);

    expect(formatMediaCountText(24, 24)).toBe("24 entries");
    expect(formatMediaCountText(6, 24)).toBe("6 / 24 entries");

    expect(isSearchShortcutKey("/", false, false)).toBe(true);
    expect(isSearchShortcutKey("/", true, false)).toBe(false);
    expect(isSearchShortcutKey("/", false, true)).toBe(false);
    expect(isSearchShortcutKey("k", false, false)).toBe(false);
  });

  it("inserts incoming public events in strict reverse-chronological order", () => {
    const existing = ["2026-12-11T10:00:00Z", "2026-12-10T18:00:00+00:00", "2025-02-01T07:42:33Z"];

    expect(findEventInsertIndex(existing, parseEventTimestampMs("2026-12-11T12:00:00Z"))).toBe(0);
    expect(findEventInsertIndex(existing, parseEventTimestampMs("2026-12-10T19:00:00Z"))).toBe(1);
    expect(findEventInsertIndex(existing, parseEventTimestampMs("2026-12-10T12:00:00-05:00"))).toBe(
      2,
    );
    expect(findEventInsertIndex(existing, parseEventTimestampMs("2018-04-05T04:30:47Z"))).toBe(3);
    expect(findEventInsertIndex(existing, parseEventTimestampMs("invalid-ts"))).toBe(3);
  });

  it("matches changelog cards against selected category filters", () => {
    expect(changelogCardMatchesCategory("feat,fix", "all")).toBe(true);
    expect(changelogCardMatchesCategory("feat,fix", "feat")).toBe(true);
    expect(changelogCardMatchesCategory("feat,fix", "fix")).toBe(true);
    expect(changelogCardMatchesCategory("feat,fix", "perf")).toBe(false);
    expect(changelogCardMatchesCategory("", "feat")).toBe(false);
  });

  it("manages stacked doc pane URLs, navigation, and instant doc search", () => {
    expect(resolveInitialDocsViewMode("", null)).toBe("stack");
    expect(resolveInitialDocsViewMode("", "single")).toBe("single");
    expect(resolveInitialDocsViewMode("?stack=overview,v2/architecture", "single")).toBe("stack");

    expect(parseStackParam("?stack=v2/architecture,v1/welcome", "overview")).toEqual([
      "overview",
      "v2/architecture",
      "v1/welcome",
    ]);
    expect(serializeStackParam(["overview", "v2/architecture", "overview"])).toBe(
      "overview,v2/architecture",
    );

    // Clicking a link from pane 0 trims panes > 0 and appends the new target.
    expect(
      pushStackSlug(["overview", "v2/architecture", "v1/welcome"], 0, "v1/deployment"),
    ).toEqual(["overview", "v1/deployment"]);
    // Focusing an already-open ancestor in the prefix keeps it without duplicating.
    expect(pushStackSlug(["overview", "v2/architecture", "v1/welcome"], 1, "overview")).toEqual([
      "overview",
      "v2/architecture",
    ]);
    expect(removeStackSlug(["overview", "v2/architecture", "v1/welcome"], 1)).toEqual([
      "overview",
      "v1/welcome",
    ]);

    expect(extractDocSlugFromHref("/docs/v2/big-boi-v2-architecture#private-realm")).toBe(
      "v2/big-boi-v2-architecture",
    );
    expect(extractDocSlugFromHref("https://example.com/docs/foo")).toBeNull();

    const matches = filterDocSearch(
      [
        {
          id: "overview",
          slug: "overview",
          title: "Big Boi Documentation",
          category: "root",
          format: "markdown",
          tags: ["v2"],
          updatedAt: "",
          readingTimeMinutes: 1,
          html: "<p>Entry point</p>",
          outgoingLinks: [],
          backlinks: [],
        },
        {
          id: "v2-arch",
          slug: "v2/big-boi-v2-architecture",
          title: "Big Boi v2 Architecture",
          category: "v2",
          format: "markdown",
          tags: ["architecture", "fleet"],
          updatedAt: "",
          readingTimeMinutes: 2,
          html: "<p>Zero-DB AWS CDK and Fleet Lighthouse</p>",
          outgoingLinks: [],
          backlinks: [],
        },
      ],
      "lighthouse",
    );

    expect(matches).toHaveLength(1);
    expect(matches[0]?.slug).toBe("v2/big-boi-v2-architecture");
  });

  it("filters 1-hop local subgraphs and advances force-directed simulation", () => {
    const graph = {
      generatedAt: "2026-12-11T12:00:00Z",
      nodes: [
        { id: "a", slug: "a", title: "A", section: "root", tags: [], updatedAt: "" },
        { id: "b", slug: "b", title: "B", section: "v2", tags: [], updatedAt: "" },
        { id: "c", slug: "c", title: "C", section: "v1", tags: [], updatedAt: "" },
      ],
      edges: [
        { source: "a", target: "b" },
        { source: "b", target: "c" },
      ],
    };

    expect([...buildNeighborSet(graph.edges, "a")].sort()).toEqual(["a", "b"]);
    const local = filterLocalSubgraph(graph, "a");
    expect(local.nodes.map((n) => n.id)).toEqual(["a", "b"]);
    expect(local.edges).toEqual([{ source: "a", target: "b" }]);

    const simNodes = [
      {
        id: "a",
        slug: "a",
        title: "A",
        section: "root",
        degree: 1,
        x: -20,
        y: 0,
        vx: 0,
        vy: 0,
        pinned: false,
      },
      {
        id: "b",
        slug: "b",
        title: "B",
        section: "v2",
        degree: 1,
        x: 20,
        y: 0,
        vx: 0,
        vy: 0,
        pinned: false,
      },
    ];

    const energy = stepForceSimulation(simNodes, [{ source: "a", target: "b" }]);
    expect(energy).toBeGreaterThan(0);
  });

  it("matches multi-token reference queries, #tags, and domains", () => {
    const item = {
      id: "r1",
      url: "https://github.com/acme/nebula-cli",
      title: "Acme Nebula CLI",
      description: "Mesh networking helper written in Go",
      siteName: "GitHub",
      contentKind: "repo",
      tags: ["dev.go", "dev.infra"],
      source: "share-target",
      visibility: "public",
      createdAt: "2026-12-10T10:00:00Z",
      updatedAt: "2026-12-11T10:00:00Z",
    };

    expect(matchesReferenceQuery(item, "github #dev.go", "all")).toBe(true);
    expect(matchesReferenceQuery(item, "mesh cli", "dev")).toBe(true);
    expect(matchesReferenceQuery(item, "mesh cli", "ai.llm")).toBe(false);
    expect(matchesReferenceQuery(item, "#rust", "all")).toBe(false);

    const sorted = sortReferences(
      [item, { ...item, id: "r2", title: "Alpha Note", updatedAt: "2026-12-09T10:00:00Z" }],
      "alpha",
    );

    expect(sorted[0]?.id).toBe("r1");
  });

  it("extracts URLs embedded inside Android share text payloads", () => {
    const extracted = extractShareFields(
      new URLSearchParams({
        title: "Interesting post",
        text: "Worth reading later https://example.com/posts/hello. Check section 2!",
      }),
    );

    expect(extracted.url).toBe("https://example.com/posts/hello");
    expect(extracted.title).toBe("Interesting post");
    expect(extracted.text).toBe("Worth reading later Check section 2!");
  });

  it("packs reference tree branches into balanced responsive masonry columns", () => {
    expect(resolveReferencesColumnCount(375, false, false, false)).toBe(1);
    expect(resolveReferencesColumnCount(900, true, false, false)).toBe(2);
    expect(resolveReferencesColumnCount(1280, true, true, false)).toBe(3);
    expect(resolveReferencesColumnCount(1600, true, true, true)).toBe(4);
    expect(resolveReferencesColumnCount(1600, true, false, false)).toBe(2);

    const makeRef = (id: string) => ({
      id,
      title: `Ref ${id}`,
      tags: ["x"],
      source: "studio",
      visibility: "public",
      createdAt: "2026-12-11T10:00:00Z",
      updatedAt: "2026-12-11T10:00:00Z",
    });

    const tallBranch: TreeNode = {
      key: "tall",
      name: "Tall",
      rawTag: "tall",
      references: [makeRef("1"), makeRef("2"), makeRef("3"), makeRef("4")],
      children: [
        {
          key: "sub",
          name: "Sub",
          rawTag: "tall.sub",
          references: [makeRef("5"), makeRef("6")],
          children: [],
        },
      ],
    };

    const shortBranch = (key: string): TreeNode => ({
      key,
      name: key,
      rawTag: key,
      references: [makeRef(key)],
      children: [],
    });

    const shortA = shortBranch("a");
    const shortB = shortBranch("b");
    const shortC = shortBranch("c");

    expect(estimateTreeNodeWeight(tallBranch)).toBeGreaterThan(estimateTreeNodeWeight(shortA));

    const packedTwo = packMasonryColumns(
      [tallBranch, shortA, shortB, shortC],
      2,
      estimateTreeNodeWeight,
    );

    expect(packedTwo).toHaveLength(2);
    expect(packedTwo[0]?.map((n) => n.key)).toEqual(["tall"]);
    expect(packedTwo[1]?.map((n) => n.key)).toEqual(["a", "b", "c"]);

    const capped = packMasonryColumns([tallBranch, shortA], 4, estimateTreeNodeWeight);

    expect(capped).toHaveLength(2);
  });

  it("validates hrefs and blocks javascript:, data:, and protocol-relative URLs", () => {
    expect(safeHref("https://example.com/docs?q=1")).toBe("https://example.com/docs?q=1");
    expect(safeHref("http://localhost:8080/api/ping")).toBe("http://localhost:8080/api/ping");
    expect(safeHref("mailto:dat@example.com")).toBe("mailto:dat@example.com");
    expect(safeHref("/docs/v2/architecture")).toBe("/docs/v2/architecture");
    expect(safeHref("/")).toBe("/");

    expect(safeHref("javascript:alert(1)")).toBeNull();
    expect(safeHref("JAVASCRIPT:alert(1)")).toBeNull();
    expect(safeHref("java\tscript:alert(1)")).toBeNull();
    expect(safeHref("data:text/html,<script>alert(1)</script>")).toBeNull();
    expect(safeHref("vbscript:msgbox(1)")).toBeNull();
    expect(safeHref("//evil.example/phish")).toBeNull();
    expect(safeHref("/\\evil.example/phish")).toBeNull();
    expect(safeHref("   ")).toBeNull();
    expect(safeHref("example.com/no-scheme")).toBeNull();

    expect(safeHttpUrl("https://studio.example.com")).toBe("https://studio.example.com");
    expect(safeHttpUrl("mailto:user@example.com")).toBeNull();
    expect(safeHttpUrl("/docs")).toBeNull();

    expect(safeMediaUrl("/images/poster.png")).toBe("/images/poster.png");
    expect(safeMediaUrl("https://cdn.example.com/a.webp")).toBe("https://cdn.example.com/a.webp");
    expect(safeMediaUrl("mailto:user@example.com")).toBeNull();
    expect(safeMediaUrl("data:image/svg+xml,<svg/>")).toBeNull();
  });

  it("validates event, reference, share, docs, graph, and mesh payloads without zod", () => {
    const rawFeed: JsonRecord = {
      generatedAt: "2026-12-11T12:00:00Z",
      events: [
        {
          id: "e1",
          type: "github.push",
          source: "github",
          title: "Pushed commit",
          timestamp: "2026-12-11T12:00:00Z",
        },
      ],
    };

    const feed = parsePublicEventFeed(rawFeed);
    expect(feed?.events).toHaveLength(1);
    expect(feed?.events[0]?.tags).toEqual([]);

    const badFeed: JsonRecord = {
      generatedAt: "2026-12-11T12:00:00Z",
      events: [{ id: "e1", type: 42, source: "github", title: "Bad", timestamp: "now" }],
    };

    expect(parsePublicEventFeed(badFeed)).toBeNull();

    const rawSyncEvent: JsonRecord = {
      kind: "public.event.removed",
      id: "e1",
    };

    expect(parseAppSyncMessage(rawSyncEvent)).toEqual({
      kind: "public.event.removed",
      id: "e1",
    });

    expect(parseReferencesJson("not json{")).toEqual([]);
    expect(parseReferencesJson('{"not":"array"}')).toEqual([]);

    const parsedRefs = parseReferencesJson(
      JSON.stringify([
        {
          id: "r1",
          title: "Valid Ref",
          url: "https://example.com",
          source: "studio",
          visibility: "public",
          createdAt: "2026-12-10T00:00:00Z",
          updatedAt: "2026-12-11T00:00:00Z",
        },
      ]),
    );

    expect(parsedRefs).toHaveLength(1);
    expect(parsedRefs[0]?.tags).toEqual([]);

    const rawShare: JsonRecord = {
      id: "pending-1",
      url: "https://example.com",
      createdAt: "2026-12-11T00:00:00Z",
    };

    const share = parsePendingShareItem(rawShare);
    expect(share?.visibility).toBe("private");
    expect(share?.tags).toEqual([]);

    const badShare: JsonRecord = {
      id: "",
      createdAt: "2026-12-11T00:00:00Z",
    };

    expect(parsePendingShareItem(badShare)).toBeNull();

    const rawDocs: JsonRecord = {
      pages: [{ id: "overview", slug: "overview", title: "Overview" }],
    };

    const docs = parseDocsPagesPayload(rawDocs);
    expect(docs?.pages[0]?.category).toBe("root");
    expect(docs?.pages[0]?.readingTimeMinutes).toBe(1);

    const rawGraph: JsonRecord = {
      nodes: [{ id: "n1", slug: "overview", title: "Overview" }],
      edges: [{ source: "n1", target: "n1" }],
    };

    const graph = parseDocGraphPayload(rawGraph);
    expect(graph?.nodes[0]?.section).toBe("root");
    expect(graph?.edges).toHaveLength(1);

    const rawPing: JsonRecord = { ok: true, studioUrl: "https://studio.example.com" };

    expect(parseMeshPing(rawPing)).toEqual({
      ok: true,
      studioUrl: "https://studio.example.com",
      fleetUrl: undefined,
    });

    const decodedFromJson: unknown = JSON.parse('{"ok":true}');
    expect(isUnknownJsonRecord(decodedFromJson) ? parseMeshPing(decodedFromJson) : null).toEqual({
      ok: true,
      studioUrl: undefined,
      fleetUrl: undefined,
    });

    expect(resolveEmbedTargetOrigin("https://studio.example.com/path")).toBe(
      "https://studio.example.com",
    );
    expect(resolveEmbedTargetOrigin("javascript:alert(1)")).toBeNull();
    expect(resolveEmbedTargetOrigin("not-a-url")).toBeNull();
  });

  it("highlights active nav links accurately on apex and subdomain roots", () => {
    expect(resolveEffectiveNavPath("example.com", "/", "example.com")).toBe("/");
    expect(isNavTargetActive("example.com", "/", "/", "example.com")).toBe(true);
    expect(isNavTargetActive("example.com", "/", "/blogs", "example.com")).toBe(false);

    expect(resolveEffectiveNavPath("blogs.example.com", "/", "example.com")).toBe("/blogs");
    expect(isNavTargetActive("blogs.example.com", "/", "/", "example.com")).toBe(false);
    expect(isNavTargetActive("blogs.example.com", "/", "/blogs", "example.com")).toBe(true);
    expect(isNavTargetActive("blogs.example.com", "/my-post", "/blogs", "example.com")).toBe(true);

    expect(resolveEffectiveNavPath("docs.example.com", "/", "example.com")).toBe("/docs");
    expect(isNavTargetActive("docs.example.com", "/", "/docs", "example.com")).toBe(true);
    expect(isNavTargetActive("docs.example.com", "/v2/architecture", "/docs", "example.com")).toBe(
      true,
    );

    expect(resolveEffectiveNavPath("reference.example.com", "/", "example.com")).toBe("/reference");
    expect(isNavTargetActive("reference.example.com", "/", "/reference", "example.com")).toBe(true);
    expect(
      isNavTargetActive("reference.example.com", "/share-target", "/reference", "example.com"),
    ).toBe(false);
  });

  it("registers Swup visit:start cleanup and page:view initialization hooks", () => {
    let visitStartHandler: ((visit: SwupHookVisit) => void) | undefined;
    let pageViewHandler: ((visit: SwupHookVisit) => void) | undefined;

    const registrar: SwupHookRegistrar = {
      on(hook: "visit:start" | "page:view", handler: (visit: SwupHookVisit) => void) {
        if (hook === "visit:start") {
          visitStartHandler = handler;
        } else {
          pageViewHandler = handler;
        }

        return () => undefined;
      },
    };

    let cleanedCount = 0;
    let viewedCount = 0;

    wireSwupLifecycle(registrar, {
      onVisitStart: () => {
        cleanedCount += 1;
        cleanupPageIslands();
      },
      onPageView: () => {
        viewedCount += 1;
      },
    });

    expect(visitStartHandler).toBeDefined();
    expect(pageViewHandler).toBeDefined();

    visitStartHandler?.({ to: {} });
    pageViewHandler?.({ to: {} });

    expect(cleanedCount).toBe(1);
    expect(viewedCount).toBe(1);
  });

  it("builds sorted multi-level reference trees and preserves tagless items", () => {
    const tree = buildReferenceTree([
      {
        id: "r1",
        title: "Zed",
        tags: ["dev-tools.editors", "ai.agents"],
        source: "studio",
        visibility: "public",
        createdAt: "2026-12-09T12:00:00Z",
        updatedAt: "2026-12-09T12:00:00Z",
      },
      {
        id: "r2",
        title: "Empty Tag Item",
        tags: ["   ", "."],
        source: "studio",
        visibility: "public",
        createdAt: "2026-12-09T12:00:00Z",
        updatedAt: "2026-12-09T12:00:00Z",
      },
    ]);

    expect(tree.tagless).toHaveLength(1);
    expect(tree.nodes.map((n) => n.name)).toEqual(["Ai", "Dev Tools"]);
    expect(tree.nodes[1]?.children[0]?.name).toBe("Editors");
    expect(tree.nodes[1]?.children[0]?.rawTag).toBe("dev-tools.editors");
  });

  it("parses canvas payloads, resolves colors, fits bounds, and computes edge geometry", () => {
    const rawCanvas: JsonRecord = {
      title: "System Map",
      slug: "v2/system-map",
      nodes: [
        {
          id: "n1",
          type: "text",
          x: 100,
          y: 120,
          width: 260,
          height: 140,
          color: "4",
          html: "<p>Entry</p>",
        },
        {
          id: "n2",
          type: "file",
          x: 520,
          y: 120,
          width: 300,
          height: 200,
          color: "#22d3ee",
          fileKind: "doc",
          docSlug: "v2/architecture",
          docHref: "/docs/v2/architecture",
          label: "Architecture",
          html: "<p>Full body</p>",
        },
      ],
      edges: [
        {
          id: "e1",
          fromNode: "n1",
          toNode: "n2",
          label: "calls",
        },
      ],
    };

    const parsed = parseCanvasPayload(rawCanvas);
    expect(parsed?.title).toBe("System Map");
    expect(parsed?.nodes).toHaveLength(2);
    expect(parsed?.edges[0]?.fromEnd).toBe("none");
    expect(parsed?.edges[0]?.toEnd).toBe("arrow");

    expect(resolveCanvasColor("4")).toEqual({ stroke: "var(--canvas-c4)", isPreset: true });
    expect(resolveCanvasColor("#22d3ee")).toEqual({ stroke: "#22d3ee", isPreset: false });
    expect(resolveCanvasColor("red; background:url(x)")).toBeNull();

    const nodes = parsed?.nodes ?? [];
    const bounds = computeCanvasBounds(nodes);

    const expectedBounds = {
      minX: 100,
      minY: 120,
      maxX: 820,
      maxY: 320,
      width: 720,
      height: 200,
    };

    expect(bounds).toEqual(expectedBounds);

    const fit = computeFitTransform(expectedBounds, 800, 400);
    expect(fit.zoom).toBeGreaterThan(0.15);
    expect(fit.zoom).toBeLessThanOrEqual(1.25);

    const baseNode: ObsidianCanvasNode = {
      id: "n1",
      type: "text",
      x: 100,
      y: 120,
      width: 260,
      height: 140,
      color: "4",
      html: "<p>Entry</p>",
      label: "",
      fileKind: "",
      filePath: "",
      docSlug: "",
      docHref: "",
      subpath: "",
      mediaUrl: "",
      backgroundUrl: "",
      backgroundStyle: "cover",
      url: "",
      linkDomain: "",
    };

    const targetNode: ObsidianCanvasNode = {
      id: "n2",
      type: "file",
      x: 520,
      y: 120,
      width: 300,
      height: 200,
      color: "#22d3ee",
      html: "<p>Full body</p>",
      label: "Architecture",
      fileKind: "doc",
      filePath: "",
      docSlug: "v2/architecture",
      docHref: "/docs/v2/architecture",
      subpath: "",
      mediaUrl: "",
      backgroundUrl: "",
      backgroundStyle: "cover",
      url: "",
      linkDomain: "",
    };

    const sides = resolveAutoEdgeSides(baseNode, targetNode);
    expect(sides).toEqual({ fromSide: "right", toSide: "left" });

    const fromPt = resolveEdgeAnchor(baseNode, sides.fromSide);
    const toPt = resolveEdgeAnchor(targetNode, sides.toSide);
    expect(fromPt).toEqual({ x: 360, y: 190 });
    expect(toPt).toEqual({ x: 520, y: 220 });

    const geom = computeEdgeBezier(fromPt, sides.fromSide, toPt, sides.toSide);
    expect(geom.pathD.startsWith("M 360 190 C ")).toBe(true);
    expect(computeArrowPolygon(geom.toTip, geom.toControl)).not.toBe("");
  });

  it("parses canvas doc format and ignores script JSON payloads during docs search", () => {
    const rawDocs: JsonRecord = {
      pages: [
        {
          id: "v2-map",
          slug: "v2/map",
          title: "System Map",
          format: "canvas",
          html: '<div data-canvas-fallback><p>Gateway Service</p></div><script type="application/json">{"fromSide":"secret_json_token"}</script>',
        },
      ],
    };

    const docs = parseDocsPagesPayload(rawDocs);
    expect(docs?.pages[0]?.format).toBe("canvas");

    const pages = docs?.pages ?? [];
    expect(filterDocSearch(pages, "Gateway")).toHaveLength(1);
    expect(filterDocSearch(pages, "secret_json_token")).toHaveLength(0);
  });

  it("parses JSON Feed 1.1 payloads and filters interest stream cards", () => {
    const parsed = parseInterestJsonFeed({
      version: "https://jsonfeed.org/version/1.1",
      title: "Interest Stream",
      generated_at: "2026-12-11T12:00:00Z",
      items: [
        {
          id: "item-1",
          url: "https://hn.example/1",
          title: "Go 1.25 Release",
          summary: "Compiler improvements",
          date_published: "2026-12-11T11:00:00Z",
          source: "HN",
          kind: "feed",
          tags: ["go"],
        },
        {
          id: "item-2",
          url: "https://lobsters.example/2",
          title: "Rust Async Notes",
          content_text: "Pinning details",
          date_published: "2026-12-11T10:00:00Z",
          source: "Lobsters",
          kind: "feed",
        },
      ],
    });

    expect(parsed).not.toBeNull();
    expect(parsed?.items).toHaveLength(2);
    expect(uniqueInterestSources(parsed?.items ?? [])).toEqual(["HN", "Lobsters"]);
    expect(interestCardMatches("HN", "go 1.25 release hn", "all", "compiler")).toBe(false);
    expect(interestCardMatches("HN", "go 1.25 release compiler hn", "HN", "compiler")).toBe(true);
    expect(interestCardMatches("Lobsters", "rust async notes", "HN", "")).toBe(false);
  });
});
