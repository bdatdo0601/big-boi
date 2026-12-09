import { MasterPortfolioSchema, type MasterPortfolio } from "@big-boi/schema";
import { describe, expect, it } from "vitest";

import { tailorResumeForJd } from "../src/resume/tailor.js";
import {
  compileSinglePageA4Resume,
  countPdfPages,
  renderResumeHtml,
  type TypstRunner,
} from "../src/resume/typst.js";

function sampleMaster(): MasterPortfolio {
  return MasterPortfolioSchema.parse({
    updatedAt: "2026-12-09T12:00:00Z",
    basic: {
      name: "Dat Do",
      label: "Staff Software Engineer",
      email: "dat@datbdo.com",
      phone: "(555) 111-2222",
      website: "https://datbdo.com",
      summary: "Cloud and AI systems engineer.",
      location: {
        address: "Secret Apt",
        postalCode: "07086",
        city: "Weehawken",
        countryCode: "US",
        region: "New Jersey",
      },
      profiles: [
        { network: "GitHub", username: "bdatdo0601", url: "https://github.com/bdatdo0601" },
      ],
    },
    work: [
      {
        id: "w1",
        company: "RobinAI",
        position: "Senior Backend Engineer",
        startDate: "2025-02",
        endDate: "Present",
        summary: "NYC",
        highlights: [
          "Built internal tool",
          "Scaled distributed Kubernetes and TypeScript services to 10k RPS",
          "Designed SQLite local-first agent orchestration",
          "Improved CI throughput",
          "Mentored 4 engineers",
        ],
        evidence: [{ id: "e1", summary: "Cut cloud spend by 90%" }],
        visibility: "public",
      },
    ],
    volunteer: [],
    education: [],
    awards: [],
    publications: [],
    skills: [
      { id: "s1", name: "Languages", level: "Expert", keywords: ["Python", "Go"] },
      {
        id: "s2",
        name: "Platform",
        level: "Expert",
        keywords: ["TypeScript", "Kubernetes", "AWS"],
      },
    ],
    languages: [],
    projects: [
      {
        id: "p1",
        name: "Big Boi",
        description: "Personal platform",
        highlights: ["Zero-DB AWS CDK + Fleet plugin"],
        keywords: ["TypeScript", "AWS"],
        startDate: "2026-01",
        endDate: "Present",
        featured: true,
        visibility: "public",
      },
    ],
    interests: [],
    references: [],
    custom: { affiliations: [], bio: [], keywordTags: [], contacts: [] },
  });
}

describe("Typst A4 resume compiler & JD tailor", () => {
  it("counts PDF leaf pages accurately", () => {
    const onePage = Buffer.from(
      "%PDF-1.4\n1 0 obj << /Type /Pages /Count 1 >>\n2 0 obj << /Type /Page >>",
      "latin1",
    );

    const twoPage = Buffer.from(
      "%PDF-1.4\n1 0 obj << /Type /Pages /Count 2 >>\n2 0 obj << /Type /Page >>\n3 0 obj << /Type /Page >>",
      "latin1",
    );

    expect(countPdfPages(onePage)).toBe(1);
    expect(countPdfPages(twoPage)).toBe(2);
  });

  it("auto-trims highlights until Typst compilation fits on 1 A4 page", async () => {
    let compileCalls = 0;

    const runner: TypstRunner = {
      async compile(): Promise<Uint8Array> {
        compileCalls += 1;

        if (compileCalls === 1) {
          return Buffer.from("/Type /Pages /Type /Page /Type /Page", "latin1");
        }

        return Buffer.from("/Type /Pages /Type /Page", "latin1");
      },
    };

    const master = sampleMaster();

    const result = await tailorResumeForJd({
      master,
      jdText: "Looking for TypeScript and Kubernetes platform expertise.",
      company: "Acme",
      roleTitle: "Staff Engineer",
      isPublicDefault: true,
      typstRunner: runner,
    });

    expect(compileCalls).toBe(2);
    expect(result.version.pageCount).toBe(1);
    expect(result.version.resume.work[0]?.highlights[0]).toContain("Kubernetes");
    expect("phone" in result.version.resume.basic).toBe(false);

    const html = renderResumeHtml(result.version.resume);
    expect(html).toContain("@page { size: A4;");
    expect(html).toContain("Dat Do");
  });

  it("keeps single-page output directly when already <= 1 page", async () => {
    const runner: TypstRunner = {
      async compile(): Promise<Uint8Array> {
        return Buffer.from("/Type /Pages /Type /Page", "latin1");
      },
    };

    const master = sampleMaster();

    const tailored = await tailorResumeForJd({
      master,
      jdText: "TypeScript",
    });

    const compiled = await compileSinglePageA4Resume(tailored.version.resume, runner);
    expect(compiled.pageCount).toBe(1);
  });
});
