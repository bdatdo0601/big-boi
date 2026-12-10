import { describe, expect, it } from "vitest";

import { clampCarouselIndex, masonryColsForWidth, resolveBlogsColumnCount } from "../src/blogs.js";
import { resolveViewportWidth, scaledVisualViewportWidth } from "../src/dom.js";
import { buildAppSyncSubprotocolHeader } from "../src/events.js";
import { matchesMediaFilter, mediaMasonryColsForWidth } from "../src/media.js";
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
  });
});
