import * as fs from "node:fs/promises";
import * as path from "node:path";

import type { BigBoiRepository } from "../db/repositories.js";
import { writePostAtomically } from "./obsidian-sync.js";

export async function exportGitMirror(
  repo: BigBoiRepository,
  mirrorDir: string,
): Promise<{ readonly postCount: number; readonly docCount: number }> {
  await fs.mkdir(mirrorDir, { recursive: true });
  const portfolioEntry = repo.getPortfolio();

  if (portfolioEntry !== null) {
    await fs.writeFile(
      path.join(mirrorDir, "portfolio.json"),
      `${JSON.stringify(portfolioEntry.portfolio, null, 2)}\n`,
      "utf8",
    );
  }

  const postsDir = path.join(mirrorDir, "posts");
  await fs.mkdir(postsDir, { recursive: true });
  const posts = repo.listPosts(false);

  for (const post of posts) {
    await writePostAtomically(path.join(postsDir, `${post.frontmatter.slug}.mdx`), post);
  }

  const docsDir = path.join(mirrorDir, "docs");
  await fs.mkdir(docsDir, { recursive: true });
  const docs = repo.listDocs();

  for (const doc of docs) {
    const outPath = path.join(docsDir, `${doc.node.slug}.mdx`);
    await fs.mkdir(path.dirname(outPath), { recursive: true });
    await fs.writeFile(
      outPath,
      `---\ntitle: ${JSON.stringify(doc.node.title)}\n---\n\n${doc.bodyMdx}\n`,
      "utf8",
    );
  }

  const versionsDir = path.join(mirrorDir, "resume-versions");
  await fs.mkdir(versionsDir, { recursive: true });

  for (const version of repo.listResumeVersions()) {
    await fs.writeFile(
      path.join(versionsDir, `${version.slug}.json`),
      `${JSON.stringify(version, null, 2)}\n`,
      "utf8",
    );
  }

  return {
    postCount: posts.length,
    docCount: docs.length,
  };
}
