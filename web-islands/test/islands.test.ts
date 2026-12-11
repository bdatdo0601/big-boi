import { describe, expect, it } from "vitest";

import { clampCarouselIndex, masonryColsForWidth, resolveBlogsColumnCount } from "../src/blogs.js";
import { changelogCardMatchesCategory } from "../src/changelogs.js";
import {
  isSearchShortcutKey,
  resolveViewportWidth,
  scaledVisualViewportWidth,
} from "../src/dom.js";
import {
  buildAppSyncSubprotocolHeader,
  findEventInsertIndex,
  parseEventTimestampMs,
} from "../src/events.js";
import { eventIconSvg, uiIconSvg } from "../src/icons.js";
import { interestCardMatches } from "../src/interest.js";
import {
  computeBubblePosition,
  countActiveMediaFilters,
  formatMediaCountText,
  fuzzyTextMatches,
  matchesMediaFilter,
  mediaMasonryColsForWidth,
} from "../src/media.js";
import { buildReferenceTree } from "../src/references.js";
import { resolveCardDismissDirection } from "../src/spring.js";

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

  it("matches public interest stream cards by source and search query", () => {
    expect(interestCardMatches("r/golang", "go 1.27 release notes", "all", "")).toBe(true);
    expect(interestCardMatches("r/golang", "go 1.27 release notes", "r/golang", "1.27")).toBe(true);
    expect(interestCardMatches("r/golang", "go 1.27 release notes", "r/trmnl", "")).toBe(false);
    expect(interestCardMatches("r/golang", "go 1.27 release notes", "all", "rust")).toBe(false);
  });
});
