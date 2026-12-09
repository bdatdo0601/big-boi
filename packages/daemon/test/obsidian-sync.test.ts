import * as fs from "node:fs/promises";
import * as os from "node:os";
import * as path from "node:path";
import { describe, expect, it } from "vitest";

import {
  parsePostMarkdown,
  serializePostMarkdown,
  syncObsidianDocsFolder,
  syncObsidianPostsFolder,
} from "../src/content/obsidian-sync.js";
import { openBigBoiDatabase } from "../src/db/database.js";
import { BigBoiRepository } from "../src/db/repositories.js";

describe("Obsidian two-way sync & DocGraph", () => {
  it("round-trips frontmatter while preserving custom Obsidian properties", () => {
    const raw = [
      "---",
      "id: post-obsidian-1",
      "title: Notes on Fleet",
      "slug: notes-on-fleet",
      "publish: false",
      "status: draft",
      "obsidianAlias: Fleet Notes",
      "tags:",
      "  - fleet",
      "---",
      "",
      "Body with [[Architecture]] reference.",
      "",
    ].join("\n");

    const parsed = parsePostMarkdown(raw, "/vault/posts/notes.mdx", "2026-12-09T12:00:00Z");

    expect(parsed.post.frontmatter.publish).toBe(false);
    expect(parsed.extraFrontmatter["obsidianAlias"]).toBe("Fleet Notes");

    const updatedMarkdown = serializePostMarkdown(
      {
        ...parsed.post,
        frontmatter: {
          ...parsed.post.frontmatter,
          publish: true,
          status: "published",
          publishedAt: "2026-12-09T12:05:00Z",
        },
      },
      parsed.extraFrontmatter,
    );

    const reparsed = parsePostMarkdown(
      updatedMarkdown,
      "/vault/posts/notes.mdx",
      "2026-12-09T12:05:00Z",
    );

    expect(reparsed.post.frontmatter.publish).toBe(true);
    expect(reparsed.post.frontmatter.status).toBe("published");
    expect(reparsed.extraFrontmatter["obsidianAlias"]).toBe("Fleet Notes");
  });

  it("syncs posts and docs folders and extracts DocGraph wikilinks", async () => {
    const tmpDir = await fs.mkdtemp(path.join(os.tmpdir(), "bigboi-obsidian-"));
    const postsDir = path.join(tmpDir, "posts");
    const docsDir = path.join(tmpDir, "docs");
    await fs.mkdir(postsDir, { recursive: true });
    await fs.mkdir(path.join(docsDir, "architecture"), { recursive: true });

    await fs.writeFile(
      path.join(postsDir, "hello.mdx"),
      "---\ntitle: Hello V2\npublish: true\n---\n\nFirst post!",
      "utf8",
    );
    await fs.writeFile(
      path.join(docsDir, "welcome.mdx"),
      "---\ntitle: Welcome\n---\n\nSee [[System Overview]] for details.",
      "utf8",
    );
    await fs.writeFile(
      path.join(docsDir, "architecture/system-overview.mdx"),
      "---\ntitle: System Overview\n---\n\nBack to [Welcome](../welcome.mdx).",
      "utf8",
    );

    const db = openBigBoiDatabase(":memory:");
    const repo = new BigBoiRepository(db);

    const postSync = await syncObsidianPostsFolder(postsDir, repo);
    const docSync = await syncObsidianDocsFolder(docsDir, repo, "2026-12-09T12:00:00Z");

    expect(postSync.syncedCount).toBe(1);
    expect(repo.listPosts(true)).toHaveLength(1);
    expect(docSync.syncedCount).toBe(2);
    expect(docSync.graph.nodes).toHaveLength(2);
    expect(docSync.graph.edges).toEqual(
      expect.arrayContaining([
        { source: "welcome", target: "system-overview" },
        { source: "system-overview", target: "welcome" },
      ]),
    );

    db.close();
    await fs.rm(tmpDir, { recursive: true, force: true });
  });
});
