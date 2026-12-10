import { describe, expect, it } from "vitest";

import type { MediaReview } from "../src/api/schema.js";
import { fuzzyTextScore, normalizeFuzzyText, rankMediaReviews } from "../src/utils/fuzzySearch.js";

function makeMedia(input: {
  readonly id: string;
  readonly title: string;
  readonly mediaType?: string;
  readonly genres?: string[];
  readonly body?: string;
}): MediaReview {
  return {
    id: input.id,
    slug: input.id,
    title: input.title,
    mediaType: input.mediaType ?? "TV-Series",
    tags: [],
    genres: input.genres ?? [],
    ended: false,
    consumed: false,
    started: false,
    status: "queued",
    body: input.body,
    updatedAt: "2026-12-10T00:00:00Z",
  };
}

describe("fuzzySearch", () => {
  it("normalizes diacritics and punctuation cleanly", () => {
    expect(normalizeFuzzyText("Steins;Gate")).toBe("steins gate");
    expect(normalizeFuzzyText("Pokémon: Indigo League")).toBe("pokemon indigo league");
    expect(normalizeFuzzyText("  Spider-Man: Across the Spider-Verse  ")).toBe(
      "spider man across the spider verse",
    );
  });

  it("matches typos, punctuation differences, and acronyms while rejecting unrelated text", () => {
    expect(fuzzyTextScore("steins gate", "Steins;Gate")).toBe(1000);
    expect(fuzzyTextScore("pokemon", "Pokémon")).toBe(1000);
    expect(fuzzyTextScore("freiren", "Frieren: Beyond Journey's End")).toBeGreaterThan(0);
    expect(fuzzyTextScore("aot", "Attack on Titan")).toBeGreaterThan(0);
    expect(fuzzyTextScore("brkbad", "Breaking Bad")).toBeGreaterThan(0);
    expect(fuzzyTextScore("zzz999", "Breaking Bad")).toBe(0);
  });

  it("ranks title matches ahead of genre or body matches", () => {
    const items = [
      makeMedia({
        id: "m-body",
        title: "Andor",
        genres: ["Sci-Fi"],
        body: "Inspired partly by Dune worldbuilding.",
      }),
      makeMedia({
        id: "m-genre",
        title: "Arrival",
        genres: ["Dune-like Sci-Fi"],
      }),
      makeMedia({
        id: "m-title",
        title: "Dune: Part Two",
        mediaType: "Movie",
        genres: ["Sci-Fi"],
      }),
      makeMedia({
        id: "m-other",
        title: "Severance",
        genres: ["Thriller"],
      }),
    ];

    const ranked = rankMediaReviews(items, "dune");

    expect(ranked.map((item) => item.id)).toEqual(["m-title", "m-genre", "m-body"]);
    expect(rankMediaReviews(items, "   ")).toHaveLength(4);
  });
});
