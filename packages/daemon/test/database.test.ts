import { MasterPortfolioSchema } from "@big-boi/schema";
import { describe, expect, it } from "vitest";

import { openBigBoiDatabase } from "../src/db/database.js";
import { BigBoiRepository, computeSha256 } from "../src/db/repositories.js";

function makeMasterPortfolio() {
  return MasterPortfolioSchema.parse({
    updatedAt: "2026-12-09T12:00:00Z",
    basic: {
      name: "Dat Do",
      label: "Senior Backend Engineer",
      email: "dat@datbdo.com",
      phone: "(555) 123-4567",
      website: "https://datbdo.com",
      summary: "Distributed systems and TypeScript developer tooling.",
      location: {
        address: "123 Private St",
        postalCode: "07086",
        city: "Weehawken",
        countryCode: "US",
        region: "New Jersey",
      },
      profiles: [],
    },
    work: [
      {
        id: "work-robinai",
        company: "RobinAI",
        position: "Senior Backend Engineer",
        startDate: "2025-02",
        endDate: "Present",
        summary: "NYC",
        highlights: ["Built durable OCR extraction pipelines with TypeScript and Postgres"],
        visibility: "public",
      },
    ],
    volunteer: [],
    education: [],
    awards: [],
    publications: [],
    skills: [
      {
        id: "skill-1",
        name: "Backend",
        level: "Expert",
        keywords: ["TypeScript", "AWS CDK", "SQLite"],
      },
    ],
    languages: [],
    projects: [],
    interests: [],
    references: [],
    custom: {
      affiliations: [],
      bio: ["Engineer"],
      keywordTags: ["TypeScript"],
      contacts: [],
    },
  });
}

describe("BigBoiRepository & SQLite FTS5", () => {
  it("persists portfolio, posts, references, and supports hybrid knowledgeSearch", async () => {
    const db = openBigBoiDatabase(":memory:");
    const repo = new BigBoiRepository(db);

    const hash = await repo.savePortfolio(makeMasterPortfolio());
    const fetched = repo.getPortfolio();

    expect(fetched?.contentHash).toBe(hash);
    expect(fetched?.portfolio.basic.name).toBe("Dat Do");

    await repo.upsertPost({
      frontmatter: {
        id: "post-1",
        title: "Zero-DB AWS CDK Architecture",
        slug: "zero-db-aws-cdk",
        kind: "article",
        source: "obsidian",
        status: "published",
        publish: true,
        summary: "How CloudFront, S3, and AppSync Events replaced 12 DynamoDB tables",
        tags: ["aws", "cdk"],
        publishedAt: "2026-12-09T12:00:00Z",
        updatedAt: "2026-12-09T12:00:00Z",
        giscusEnabled: true,
      },
      bodyMdx: "Migrating from provisioned DynamoDB tables to SQLite on Fleet Lighthouse.",
      contentHash: computeSha256("zero-db"),
      hasUnpublishedChanges: false,
    });

    await repo.upsertReference({
      id: "ref-1",
      url: "https://typst.app",
      title: "Typst Single-Page Resume Engine",
      description: "Fast deterministic PDF compilation",
      mediaAssetKeys: [],
      tags: ["resume"],
      source: "assistant",
      readState: "unread",
      visibility: "private",
      createdAt: "2026-12-09T12:00:00Z",
      updatedAt: "2026-12-09T12:00:00Z",
    });

    const hits = await repo.knowledgeSearch("DynamoDB", 5);

    expect(hits.length).toBeGreaterThanOrEqual(1);
    expect(hits[0]?.entityType).toBe("post");
    expect(hits[0]?.entityId).toBe("post-1");

    const refHits = await repo.knowledgeSearch("Typst", 5);

    expect(refHits.some((h) => h.entityId === "ref-1")).toBe(true);
    db.close();
  });
});
