import * as fs from "node:fs/promises";
import * as os from "node:os";
import * as path from "node:path";
import { describe, expect, it } from "vitest";

import {
  migrateChangelogMarkdown,
  migrateLegacyPostsCsv,
  migrateLegacyPublicEventsCsv,
  migrateLegacyReferencesCsv,
  migrateLegacyResume,
  rewriteLegacyMediaUrls,
  unmarshalDdbValue,
} from "../src/migration/legacy-import.js";

describe("Legacy v1 data migration", () => {
  it("extracts base64 icons from legacy resume JSON into asset:// artifacts", async () => {
    const tmpDir = await fs.mkdtemp(path.join(os.tmpdir(), "bigboi-mig-"));

    const onePixelPng =
      "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=";

    const rawResume = JSON.stringify({
      basic: {
        name: "Dat Do",
        label: "Software Engineer",
        email: "dat@datbdo.com",
        phone: "(555) 123-4567",
        website: "https://datbdo.com",
        summary: "Summary",
        location: {
          address: "Apt 2",
          postalCode: "07086",
          city: "Weehawken",
          countryCode: "US",
          region: "NJ",
        },
        profiles: [],
      },
      work: [
        {
          company: "RobinAI",
          icon: `data:image/png;base64,${onePixelPng}`,
          position: "Sr Backend Engineer",
          startDate: "02/2025",
          endDate: "Present",
          summary: "NYC",
          highlights: ["Shipped v2"],
        },
      ],
    });

    const result = await migrateLegacyResume(rawResume, tmpDir, "2026-12-09T12:00:00Z");

    expect(result.extractedArtifacts).toHaveLength(1);
    expect(result.portfolio.work[0]?.iconAssetKey).toBe("asset://icon-robinai-1");

    const filePath = result.extractedArtifacts[0]?.filePath ?? "";
    const diskStat = await fs.stat(filePath);
    expect(diskStat.size).toBeGreaterThan(0);

    await fs.rm(tmpDir, { recursive: true, force: true });
  });

  it("unmarshals DynamoDB JSON values and parses Amplify CSV exports", () => {
    expect(unmarshalDdbValue({ M: { text: { S: "hello" }, count: { N: "42" } } })).toEqual({
      text: "hello",
      count: 42,
    });

    const postsCsv = [
      '"id","__typename","createdAt","data","description","externalLink","owner","postType","status","tags","title","updatedAt"',
      '"p1","Post","2024-01-01T00:00:00Z","{""text"":{""S"":""Hello world""}}","Summary","","owner-1","blog","PUBLISHED","[{""S"":""aws""}]","Hello V1","2024-01-02T00:00:00Z"',
      '"p2","Post","2024-01-03T00:00:00Z","{""text"":{""S"":""Life in a picture""}}","Life in a picture","https://instagr.am/p/abc","owner-1","Instagram","PUBLISHED","[]","acf1621f-4deb-4009-a862-a9a0c8b684e4 Instgram Post","2024-01-03T00:00:00Z"',
    ].join("\n");

    const posts = migrateLegacyPostsCsv(postsCsv);
    expect(posts).toHaveLength(2);
    expect(posts[0]?.frontmatter.publish).toBe(true);
    expect(posts[0]?.bodyMdx).toBe("Hello world");
    expect(posts[1]?.frontmatter.kind).toBe("thought");
    expect(posts[1]?.frontmatter.source).toBe("instagram");
    expect(posts[1]?.frontmatter.title).toBe("Life in a picture");

    const refsCsv = [
      '"id","__typename","clickCount","createdAt","owner","tags","title","type","updatedAt","url"',
      '"r1","Reference","3","2024-01-01T00:00:00Z","owner","[{""S"":""tools""}]","Hak5","REFERENCES","2024-01-02T00:00:00Z","https://shop.hak5.org"',
    ].join("\n");

    const refs = migrateLegacyReferencesCsv(refsCsv, "public");
    expect(refs).toHaveLength(1);
    expect(refs[0]?.visibility).toBe("public");

    const eventsCsv = [
      '"id","__typename","content","createdAt","eventType","metadata","publishInfo","source","sourceID","timestamp","type","updatedAt"',
      '"e1","EventMessage","{}","2024-01-01T00:00:00Z","PR","{}","{""message"":{""S"":""Merged PR #69""},""targetLink"":{""S"":""https://github.com/bdatdo0601/big-boi/pull/69""}}","github","1","2024-01-01T00:00:00Z","Event","2024-01-01T00:00:00Z"',
    ].join("\n");

    const events = migrateLegacyPublicEventsCsv(eventsCsv);
    expect(events).toHaveLength(1);
    expect(events[0]?.title).toBe("Merged PR #69");

    const rewritten = rewriteLegacyMediaUrls(
      "![img](https://bigboicontent-bucketdev-dev.s3.amazonaws.com/public/foo/bar.png)",
      "/assets/legacy/",
    );

    expect(rewritten).toBe("![img](/assets/legacy/foo/bar.png)");
  });

  it("parses CHANGELOG.md releases into ChangelogEntry records", () => {
    const entries = migrateChangelogMarkdown(
      `## [1.37.0](https://github.com/bdatdo0601/big-boi/compare/v1.36.5...v1.37.0) (2025-07-21)\n\n### Features\n\n* add deployment`,
    );

    expect(entries).toHaveLength(1);
    expect(entries[0]?.version).toBe("v1.37.0");
    expect(entries[0]?.publishedAt).toBe("2025-07-21T00:00:00.000Z");
  });
});
