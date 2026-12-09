import * as fs from "node:fs";
import * as path from "node:path";
import { fileURLToPath } from "node:url";
import {
  ChangelogEntrySchema,
  DocGraphSchema,
  DocNodeSchema,
  PublicEventFeedSchema,
  PublicPortfolioSchema,
  PublicPostSchema,
  PublicReferenceSchema,
  type ChangelogEntry,
  type DocGraph,
  type DocNode,
  type PublicEventFeed,
  type PublicPortfolio,
  type PublicPost,
  type PublicReference,
} from "@big-boi/schema";
import { z } from "zod";

const CURRENT_DIR = path.dirname(fileURLToPath(import.meta.url));

function resolveDefaultDataDir(): string {
  const candidates = [
    path.join(CURRENT_DIR, "../data"),
    path.resolve(process.cwd(), "src/data"),
    path.resolve(process.cwd(), "packages/web/src/data"),
  ];

  for (const dir of candidates) {
    if (fs.existsSync(path.join(dir, "portfolio.json"))) {
      return dir;
    }
  }

  return path.join(CURRENT_DIR, "../data");
}

const DEFAULT_DATA_DIR = resolveDefaultDataDir();

export const StoredDocEntrySchema = z.object({
  node: DocNodeSchema,
  bodyMdx: z.string(),
  sourceFilePath: z.string().optional(),
  contentHash: z.string(),
});

export type StoredDocEntry = z.infer<typeof StoredDocEntrySchema>;

function resolveBundleDataFile(bundleRelativePath: string, fallbackRelativePath: string): string {
  const bundleDir = process.env["BIGBOI_BUNDLE_DIR"];

  if (bundleDir !== undefined && bundleDir.length > 0) {
    const candidate = path.join(bundleDir, bundleRelativePath);

    if (fs.existsSync(candidate)) {
      return candidate;
    }
  }

  return path.join(DEFAULT_DATA_DIR, fallbackRelativePath);
}

function readJsonValidated<T>(filePath: string, schema: z.ZodType<T>): T {
  const raw = fs.readFileSync(filePath, "utf8");

  return schema.parse(JSON.parse(raw));
}

export function loadPublicPortfolio(): PublicPortfolio {
  const filePath = resolveBundleDataFile("data/portfolio.json", "portfolio.json");

  return readJsonValidated(filePath, PublicPortfolioSchema);
}

export function loadPublicResume(): PublicPortfolio {
  const bundleDir = process.env["BIGBOI_BUNDLE_DIR"];

  if (bundleDir !== undefined && bundleDir.length > 0) {
    const resumeFile = path.join(bundleDir, "data/resume.json");

    if (fs.existsSync(resumeFile)) {
      return readJsonValidated(resumeFile, PublicPortfolioSchema);
    }
  }

  return loadPublicPortfolio();
}

export function loadPublicPosts(): PublicPost[] {
  const filePath = resolveBundleDataFile("data/posts.json", "posts.json");

  return readJsonValidated(filePath, z.array(PublicPostSchema));
}

export function loadDocs(): StoredDocEntry[] {
  const bundleDir = process.env["BIGBOI_BUNDLE_DIR"];

  if (bundleDir !== undefined && bundleDir.length > 0) {
    const docsDir = path.join(bundleDir, "docs");

    if (fs.existsSync(docsDir)) {
      const entries: StoredDocEntry[] = [];

      const walk = (dir: string): void => {
        for (const item of fs.readdirSync(dir, { withFileTypes: true })) {
          const full = path.join(dir, item.name);

          if (item.isDirectory()) {
            walk(full);
          } else if (item.isFile() && item.name.endsWith(".json")) {
            entries.push(readJsonValidated(full, StoredDocEntrySchema));
          }
        }
      };

      walk(docsDir);

      if (entries.length > 0) {
        return entries;
      }
    }
  }

  return readJsonValidated(path.join(DEFAULT_DATA_DIR, "docs.json"), z.array(StoredDocEntrySchema));
}

export function loadDocGraph(): DocGraph {
  const filePath = resolveBundleDataFile("data/graph.json", "graph.json");

  return readJsonValidated(filePath, DocGraphSchema);
}

export function loadChangelogs(): ChangelogEntry[] {
  const filePath = resolveBundleDataFile("data/changelogs.json", "changelogs.json");

  return readJsonValidated(filePath, z.array(ChangelogEntrySchema));
}

export function loadPublicReferences(): PublicReference[] {
  const filePath = resolveBundleDataFile("data/references.json", "references.json");

  return readJsonValidated(filePath, z.array(PublicReferenceSchema));
}

export function loadLatestPublicEvents(): PublicEventFeed {
  const filePath = resolveBundleDataFile("data/events/latest.json", "events-latest.json");

  return readJsonValidated(filePath, PublicEventFeedSchema);
}

export type PublicDocNode = DocNode;
