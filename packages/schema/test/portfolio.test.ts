import { describe, expect, it } from "vitest";

import {
  MasterPortfolioSchema,
  PublicPortfolioSchema,
  ResumeVersionSchema,
  toPublicPortfolio,
  type MasterPortfolio,
} from "../src/index.js";

function buildSampleMasterPortfolio(): MasterPortfolio {
  return MasterPortfolioSchema.parse({
    updatedAt: "2026-12-09T12:00:00Z",
    basic: {
      name: "Dat Do",
      label: "Senior Software Engineer",
      pictureAssetKey: "asset://avatar-main",
      email: "dat@datbdo.com",
      phone: "(555) 123-4567",
      website: "https://datbdo.com",
      summary: "Building distributed systems and developer tooling.",
      location: {
        address: "123 Private St",
        postalCode: "07086",
        city: "Weehawken",
        countryCode: "US",
        region: "New Jersey",
      },
      profiles: [
        {
          network: "GitHub",
          username: "bdatdo0601",
          url: "https://github.com/bdatdo0601",
        },
      ],
    },
    work: [
      {
        id: "work-robinai",
        company: "RobinAI",
        position: "Senior Backend Engineer",
        startDate: "2025-02",
        endDate: "Present",
        summary: "NYC, New York",
        highlights: ["Shipped workflow automation"],
        visibility: "public",
        artifacts: [
          {
            id: "art-pub",
            assetKey: "asset://robin-arch",
            kind: "diagram",
            title: "Public Diagram",
            visibility: "public",
            createdAt: "2026-12-09T12:00:00Z",
          },
          {
            id: "art-priv",
            assetKey: "asset://robin-internal",
            kind: "image",
            title: "Private Screenshot",
            visibility: "private",
            createdAt: "2026-12-09T12:00:00Z",
          },
        ],
        evidence: [
          {
            id: "ev-1",
            summary: "Cut latency by 45% in Q3",
            metrics: "p99 420ms -> 230ms",
            sourceNotePath: "Inbox/Brag Notes/2026-Q3.md",
            tags: ["performance"],
          },
        ],
      },
      {
        id: "work-secret",
        company: "Stealth Co",
        position: "Advisor",
        startDate: "2024-01",
        endDate: "2024-06",
        summary: "Confidential",
        highlights: ["Advised founders"],
        visibility: "private",
      },
    ],
    volunteer: [],
    education: [
      {
        id: "edu-wit",
        institution: "Wentworth Institute of Technology",
        area: "Computer Science",
        studyType: "B.S.",
        startDate: "2015-09",
        endDate: "2019-05",
        gpa: "3.8",
        courses: ["Distributed Systems"],
      },
    ],
    awards: [],
    publications: [],
    skills: [
      {
        id: "skill-ts",
        name: "TypeScript & Cloud",
        level: "Expert",
        keywords: ["TypeScript", "AWS CDK", "SQLite"],
      },
    ],
    languages: [{ id: "lang-en", language: "English", fluency: "Native" }],
    projects: [
      {
        id: "proj-bigboi",
        name: "Big Boi v2",
        description: "Personal site and second brain",
        startDate: "2026-12",
        endDate: "Present",
        featured: true,
        visibility: "public",
        evidence: [
          {
            id: "ev-proj",
            summary: "Reduced AWS bill by 95%",
          },
        ],
      },
    ],
    interests: [{ id: "int-1", name: "Systems", keywords: ["Local-first"] }],
    references: [
      {
        id: "end-1",
        name: "Jane Doe",
        reference: "Great collaborator",
        visibility: "private",
      },
    ],
    custom: {
      affiliations: [],
      bio: ["Engineer"],
      keywordTags: ["TypeScript", "AWS"],
      contacts: [
        {
          key: "email",
          icon: { type: "lucide", value: "mail" },
          value: "dat@datbdo.com",
          link: "mailto:dat@datbdo.com",
        },
      ],
    },
    faq: [
      {
        id: "faq-1",
        category: "General",
        question: "What stack?",
        answer: "Astro + AWS CDK + Fleet",
      },
    ],
    artifacts: [
      {
        id: "top-pub",
        assetKey: "asset://demo",
        kind: "image",
        title: "Demo",
        visibility: "public",
        createdAt: "2026-12-09T12:00:00Z",
      },
      {
        id: "top-priv",
        assetKey: "asset://private-doc",
        kind: "pdf",
        title: "Private PDF",
        visibility: "private",
        createdAt: "2026-12-09T12:00:00Z",
      },
    ],
  });
}

describe("MasterPortfolio & toPublicPortfolio", () => {
  it("strips PII, private entries, private artifacts, and all evidence", () => {
    const master = buildSampleMasterPortfolio();
    const publicPortfolio = toPublicPortfolio(master);
    const parsed = PublicPortfolioSchema.parse(publicPortfolio);

    expect("phone" in parsed.basic).toBe(false);
    expect("address" in parsed.basic.location).toBe(false);
    expect("postalCode" in parsed.basic.location).toBe(false);
    expect(parsed.basic.location.city).toBe("Weehawken");

    expect(parsed.work).toHaveLength(1);
    expect(parsed.work[0]?.company).toBe("RobinAI");
    expect(parsed.work[0]?.artifacts.map((item) => item.id)).toEqual(["art-pub"]);
    expect("evidence" in (parsed.work[0] ?? {})).toBe(false);

    expect(parsed.projects).toHaveLength(1);
    expect("evidence" in (parsed.projects[0] ?? {})).toBe(false);
    expect(parsed.references).toHaveLength(0);
    expect(parsed.artifacts.map((item) => item.id)).toEqual(["top-pub"]);
  });

  it("validates a single-page A4 ResumeVersion snapshot", () => {
    const publicPortfolio = toPublicPortfolio(buildSampleMasterPortfolio());

    const version = ResumeVersionSchema.parse({
      id: "rv-01",
      slug: "robinai-staff-2026",
      targetCompany: "Example Corp",
      roleTitle: "Staff Backend Engineer",
      jdText: "Looking for distributed systems expertise.",
      isPublicDefault: true,
      basePortfolioHash: "sha256:abc123",
      resume: publicPortfolio,
      pdfAssetKey: "asset://resume-default",
      pageCount: 1,
      createdAt: "2026-12-09T12:00:00Z",
      updatedAt: "2026-12-09T12:00:00Z",
    });

    expect(version.pageCount).toBe(1);
    expect(version.isPublicDefault).toBe(true);
  });

  it("rejects unsafe traversal paths in AssetKeySchema", () => {
    const invalid = MasterPortfolioSchema.safeParse({
      ...buildSampleMasterPortfolio(),
      basic: {
        ...buildSampleMasterPortfolio().basic,
        pictureAssetKey: "/../secrets.txt",
      },
    });

    expect(invalid.success).toBe(false);
  });
});
