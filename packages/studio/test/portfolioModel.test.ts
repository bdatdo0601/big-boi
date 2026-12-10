import { describe, expect, it } from "vitest";

import { MasterPortfolioSchema, type Artifact } from "../src/api/schema.js";
import {
  buildPublicPreview,
  createEmptyPortfolio,
  generateEntryId,
  moveItem,
  removeItem,
  replaceItem,
  sanitizePortfolioForSave,
  toPortfolioArtifact,
  validatePortfolio,
} from "../src/portfolio/model.js";

describe("portfolio model helpers", () => {
  it("creates an empty portfolio that validates cleanly", () => {
    const empty = createEmptyPortfolio();

    expect(MasterPortfolioSchema.safeParse(empty).success).toBe(true);
    expect(validatePortfolio(empty)).toEqual([]);
  });

  it("projects registry artifacts to strict $defs/artifact fields", () => {
    const registryArt: Artifact = {
      id: "art-1",
      assetKey: "asset://art-1",
      kind: "image",
      title: "Architecture Diagram",
      caption: "  System overview  ",
      alt: "   ",
      url: "/media/art-1.webp",
      mimeType: "image/webp",
      storageKey: "media/art-1.webp",
      width: 1200,
      height: 0,
      visibility: "public",
      gallery: true,
      createdAt: "2026-12-10T00:00:00Z",
    };

    const projected = toPortfolioArtifact(registryArt);

    expect(projected).toEqual({
      id: "art-1",
      assetKey: "asset://art-1",
      kind: "image",
      title: "Architecture Diagram",
      caption: "System overview",
      url: "/media/art-1.webp",
      storageKey: "media/art-1.webp",
      width: 1200,
      visibility: "public",
      createdAt: "2026-12-10T00:00:00Z",
    });
    expect("mimeType" in projected).toBe(false);
    expect("gallery" in projected).toBe(false);
    expect("alt" in projected).toBe(false);
    expect("height" in projected).toBe(false);
  });

  it("sanitizes empty tags, optional strings, and embedded artifacts before save", () => {
    const base = createEmptyPortfolio();

    const dirty = {
      ...base,
      basic: {
        ...base.basic,
        name: "  Sample User  ",
        picture: "   ",
      },
      work: [
        {
          id: "work-1",
          company: "  Acme Corp ",
          position: "Sr Backend Engineer",
          website: "  ",
          startDate: "02/2025",
          endDate: "Present",
          summary: " NYC ",
          highlights: [" Built pipelines "],
          tags: ["Go", "   ", "TypeScript"],
          artifacts: [
            {
              id: "art-work",
              assetKey: "asset://art-work",
              kind: "image" as const,
              title: "Diagram",
              mimeType: "image/png",
              gallery: false,
              visibility: "public" as const,
              createdAt: "2026-12-10T00:00:00Z",
            },
          ],
          evidence: [
            {
              id: "ev-1",
              summary: "  Cut p99 latency ",
              metrics: " ",
              tags: ["perf", ""],
            },
          ],
          visibility: "public" as const,
        },
      ],
      custom: {
        ...base.custom,
        keywordTags: ["Go", "  ", "AWS"],
      },
      artifacts: [
        {
          id: "art-top",
          assetKey: "asset://art-top",
          kind: "image" as const,
          title: "Top Image",
          mimeType: "image/webp",
          gallery: true,
          visibility: "private" as const,
          createdAt: "2026-12-10T00:00:00Z",
        },
      ],
    };

    const sanitized = sanitizePortfolioForSave(dirty);

    expect(sanitized.basic.name).toBe("Sample User");
    expect(sanitized.basic.picture).toBeUndefined();
    expect(sanitized.work[0]?.company).toBe("Acme Corp");
    expect(sanitized.work[0]?.website).toBeUndefined();
    expect(sanitized.work[0]?.tags).toEqual(["Go", "TypeScript"]);
    expect(sanitized.work[0]?.evidence[0]?.tags).toEqual(["perf"]);
    expect(sanitized.work[0]?.evidence[0]?.metrics).toBeUndefined();
    expect(sanitized.work[0]?.artifacts[0]?.mimeType).toBeUndefined();
    expect(sanitized.custom.keywordTags).toEqual(["Go", "AWS"]);
    expect(sanitized.artifacts[0]?.gallery).toBeUndefined();
    expect(validatePortfolio(sanitized)).toEqual([]);
  });

  it("validates required fields and maps issues to their section IDs", () => {
    const base = createEmptyPortfolio();

    const invalid = {
      ...base,
      basic: {
        ...base.basic,
        name: "",
      },
      work: [
        {
          id: "work-1",
          company: "",
          position: "Engineer",
          startDate: "2025-01",
          endDate: "Present",
          summary: "",
          highlights: [],
          artifacts: [],
          evidence: [],
          tags: ["Go", ""],
          visibility: "public" as const,
        },
      ],
      custom: {
        ...base.custom,
        contacts: [
          {
            key: "github",
            icon: { type: "lucide", value: "github" },
            value: "@dat",
            link: "",
          },
        ],
      },
    };

    const issues = validatePortfolio(invalid);
    const sections = issues.map((issue) => issue.section);

    expect(sections).toContain("basic");
    expect(sections).toContain("work");
    expect(sections).toContain("custom");
  });

  it("builds public preview by stripping PII, private entries, evidence, and private artifacts", () => {
    const base = createEmptyPortfolio();

    const master = {
      ...base,
      basic: {
        ...base.basic,
        phone: "+1-555-0100",
        location: {
          address: "100 Main St",
          postalCode: "10001",
          city: "New York",
          countryCode: "US",
          region: "NY",
        },
      },
      work: [
        {
          id: "w-pub",
          company: "Public Co",
          position: "Engineer",
          startDate: "2025-01",
          endDate: "Present",
          summary: "",
          highlights: ["Shipped"],
          artifacts: [
            {
              id: "a-pub",
              assetKey: "asset://a-pub",
              kind: "image" as const,
              title: "Public Diagram",
              visibility: "public" as const,
              createdAt: "2026-12-10T00:00:00Z",
            },
            {
              id: "a-priv",
              assetKey: "asset://a-priv",
              kind: "image" as const,
              title: "Private Diagram",
              visibility: "private" as const,
              createdAt: "2026-12-10T00:00:00Z",
            },
          ],
          evidence: [
            {
              id: "ev-1",
              summary: "Confidential metric",
              tags: [],
            },
          ],
          tags: ["Go"],
          visibility: "public" as const,
        },
        {
          id: "w-priv",
          company: "Stealth Co",
          position: "Advisor",
          startDate: "2024-01",
          endDate: "2024-12",
          summary: "",
          highlights: [],
          artifacts: [],
          evidence: [
            {
              id: "ev-2",
              summary: "Another private evidence item",
              tags: [],
            },
          ],
          tags: [],
          visibility: "private" as const,
        },
      ],
      artifacts: [
        {
          id: "top-priv",
          assetKey: "asset://top-priv",
          kind: "pdf" as const,
          title: "Private Offer",
          visibility: "private" as const,
          createdAt: "2026-12-10T00:00:00Z",
        },
      ],
    };

    const preview = buildPublicPreview(master);

    expect(preview.publicPortfolio.basic.phone).toBe("");
    expect(preview.publicPortfolio.basic.location.address).toBe("");
    expect(preview.publicPortfolio.basic.location.postalCode).toBe("");
    expect(preview.publicPortfolio.basic.location.city).toBe("New York");
    expect(preview.publicPortfolio.work).toHaveLength(1);
    expect(preview.publicPortfolio.work[0]?.evidence).toEqual([]);
    expect(preview.publicPortfolio.work[0]?.artifacts).toHaveLength(1);
    expect(preview.publicPortfolio.artifacts).toEqual([]);
    expect(preview.redaction.strippedPiiFields).toEqual([
      "basic.phone",
      "basic.location.address",
      "basic.location.postalCode",
    ]);
    expect(preview.redaction.hiddenEntriesCount).toBe(1);
    expect(preview.redaction.strippedEvidenceCount).toBe(2);
    expect(preview.redaction.hiddenArtifactsCount).toBe(2);
    expect(preview.redaction.publicEntriesCount).toBe(1);
  });

  it("generates collision-free IDs and handles immutable array operations", () => {
    expect(generateEntryId("work", ["work-1", "work-2"])).toBe("work-3");
    expect(moveItem(["a", "b", "c"], 1, -1)).toEqual(["b", "a", "c"]);
    expect(moveItem(["a", "b", "c"], 0, -1)).toEqual(["a", "b", "c"]);
    expect(replaceItem(["a", "b", "c"], 1, "x")).toEqual(["a", "x", "c"]);
    expect(removeItem(["a", "b", "c"], 1)).toEqual(["a", "c"]);
  });
});
