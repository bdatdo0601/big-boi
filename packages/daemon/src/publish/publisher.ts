import * as fs from "node:fs/promises";
import * as path from "node:path";
import {
  AppSyncPublicMessageSchema,
  PublicEventFeedSchema,
  toPublicPortfolio,
  toPublicReference,
  type AppSyncPublicMessage,
  type ChangelogEntry,
  type PublicPost,
  type PublicReference,
} from "@big-boi/schema";

import type { BigBoiRepository } from "../db/repositories.js";
import type { FleetEventEmitter } from "../fleet/event-bridge.js";
import { renderResumeHtml } from "../resume/typst.js";

export interface PublicBundleResult {
  readonly outDir: string;
  readonly exportedPosts: number;
  readonly exportedDocs: number;
  readonly exportedReferences: number;
  readonly exportedEvents: number;
}

export interface SiteBuilder {
  build(bundleDir: string): Promise<string>;
}

export interface CloudSiteSyncClient {
  syncDirectory(localDir: string, bucketName: string): Promise<number>;
}

export interface CloudFrontInvalidator {
  invalidate(distributionId: string, paths: readonly string[]): Promise<void>;
}

export interface AppSyncPublisher {
  publish(channel: string, message: AppSyncPublicMessage): Promise<void>;
}

function estimateReadingTimeMinutes(bodyMdx: string): number {
  const words = bodyMdx
    .trim()
    .split(/\s+/)
    .filter((word) => word.length > 0).length;

  return Math.max(1, Math.ceil(words / 220));
}

export async function exportPublicBundle(
  repo: BigBoiRepository,
  outDir: string,
  changelogs: readonly ChangelogEntry[] = [],
  nowIso: string = new Date().toISOString(),
): Promise<PublicBundleResult> {
  const dataDir = path.join(outDir, "data");
  const eventsDir = path.join(dataDir, "events");
  const postsDir = path.join(outDir, "posts");
  const docsDir = path.join(outDir, "docs");
  const assetsDir = path.join(outDir, "assets");

  await fs.mkdir(eventsDir, { recursive: true });
  await fs.mkdir(postsDir, { recursive: true });
  await fs.mkdir(docsDir, { recursive: true });
  await fs.mkdir(assetsDir, { recursive: true });

  const portfolioEntry = repo.getPortfolio();

  if (portfolioEntry !== null) {
    const publicPortfolio = toPublicPortfolio(portfolioEntry.portfolio);
    await fs.writeFile(
      path.join(dataDir, "portfolio.json"),
      `${JSON.stringify(publicPortfolio, null, 2)}\n`,
      "utf8",
    );
  }

  const defaultResume = repo.getPublicDefaultResume();

  if (defaultResume !== null) {
    await fs.writeFile(
      path.join(dataDir, "resume.json"),
      `${JSON.stringify(defaultResume.resume, null, 2)}\n`,
      "utf8",
    );
    await fs.writeFile(
      path.join(outDir, "resume.html"),
      renderResumeHtml(defaultResume.resume),
      "utf8",
    );
  }

  const publishedPosts = repo.listPosts(true);
  const publicPosts: PublicPost[] = [];

  for (const post of publishedPosts) {
    const publishedAt = post.frontmatter.publishedAt ?? post.frontmatter.updatedAt;

    const publicPost: PublicPost = {
      frontmatter: {
        ...post.frontmatter,
        status: "published",
        publish: true,
        publishedAt,
      },
      bodyMdx: post.bodyMdx,
      readingTimeMinutes: estimateReadingTimeMinutes(post.bodyMdx),
    };

    publicPosts.push(publicPost);

    await fs.writeFile(
      path.join(postsDir, `${post.frontmatter.slug}.json`),
      `${JSON.stringify(publicPost, null, 2)}\n`,
      "utf8",
    );
  }

  await fs.writeFile(
    path.join(dataDir, "posts.json"),
    `${JSON.stringify(publicPosts, null, 2)}\n`,
    "utf8",
  );

  const docs = repo.listDocs();

  for (const doc of docs) {
    const targetPath = path.join(docsDir, `${doc.node.slug}.json`);
    await fs.mkdir(path.dirname(targetPath), { recursive: true });
    await fs.writeFile(targetPath, `${JSON.stringify(doc, null, 2)}\n`, "utf8");
  }

  const graph = repo.getDocGraph(nowIso);
  await fs.writeFile(
    path.join(dataDir, "graph.json"),
    `${JSON.stringify(graph, null, 2)}\n`,
    "utf8",
  );

  await fs.writeFile(
    path.join(dataDir, "changelogs.json"),
    `${JSON.stringify(changelogs, null, 2)}\n`,
    "utf8",
  );

  const publicRefs: PublicReference[] = [];

  for (const ref of repo.listReferences("public")) {
    const projected = toPublicReference(ref);

    if (projected !== null) {
      publicRefs.push(projected);
    }
  }

  await fs.writeFile(
    path.join(dataDir, "references.json"),
    `${JSON.stringify(publicRefs, null, 2)}\n`,
    "utf8",
  );

  const pageSize = 50;
  const totalCount = repo.countPublicEvents();
  const pageZeroEvents = repo.listPublicEvents(pageSize, 0);
  const firstHasMore = totalCount > pageSize;

  const feed = PublicEventFeedSchema.parse({
    generatedAt: nowIso,
    events: pageZeroEvents,
    totalCount,
    page: 0,
    pageSize,
    hasMore: firstHasMore,
    nextPageUrl: firstHasMore ? "/data/events/page-1.json" : undefined,
  });

  await fs.writeFile(
    path.join(eventsDir, "latest.json"),
    `${JSON.stringify(feed, null, 2)}\n`,
    "utf8",
  );

  let exportedEventsCount = pageZeroEvents.length;
  let pageIndex = 1;

  while (pageIndex * pageSize < totalCount) {
    const offset = pageIndex * pageSize;
    const chunk = repo.listPublicEvents(pageSize, offset);
    const hasMore = (pageIndex + 1) * pageSize < totalCount;

    const pageFeed = PublicEventFeedSchema.parse({
      generatedAt: nowIso,
      events: chunk,
      totalCount,
      page: pageIndex,
      pageSize,
      hasMore,
      nextPageUrl: hasMore ? `/data/events/page-${String(pageIndex + 1)}.json` : undefined,
    });

    await fs.writeFile(
      path.join(eventsDir, `page-${String(pageIndex)}.json`),
      `${JSON.stringify(pageFeed, null, 2)}\n`,
      "utf8",
    );

    exportedEventsCount += chunk.length;
    pageIndex += 1;
  }

  const recentForMonth = repo.listPublicEvents(100, 0);
  const currentMonth = nowIso.slice(0, 7);
  const monthEvents = recentForMonth.filter((e) => e.timestamp.startsWith(currentMonth));

  await fs.writeFile(
    path.join(eventsDir, `${currentMonth}.json`),
    `${JSON.stringify({ generatedAt: nowIso, events: monthEvents }, null, 2)}\n`,
    "utf8",
  );

  for (const artifact of repo.listArtifacts("public")) {
    if (artifact.filePath !== undefined) {
      try {
        const bytes = await fs.readFile(artifact.filePath);
        await fs.writeFile(path.join(assetsDir, path.basename(artifact.filePath)), bytes);
      } catch (error) {
        console.warn(`Skipping missing artifact file ${artifact.filePath}`, error);
      }
    }
  }

  return {
    outDir,
    exportedPosts: publicPosts.length,
    exportedDocs: docs.length,
    exportedReferences: publicRefs.length,
    exportedEvents: exportedEventsCount,
  };
}

export interface PublishSiteDeps {
  readonly repo: BigBoiRepository;
  readonly bundleOutDir: string;
  readonly siteBucketName: string;
  readonly distributionId: string;
  readonly changelogs?: readonly ChangelogEntry[] | undefined;
  readonly siteBuilder?: SiteBuilder | undefined;
  readonly s3Sync?: CloudSiteSyncClient | undefined;
  readonly cloudFront?: CloudFrontInvalidator | undefined;
  readonly appSync?: AppSyncPublisher | undefined;
  readonly fleetEmitter?: FleetEventEmitter | undefined;
  readonly nowIso?: string | undefined;
}

export interface PublishSiteOutcome {
  readonly bundle: PublicBundleResult;
  readonly uploadedFiles: number;
  readonly invalidated: boolean;
}

async function copyDirRecursive(srcDir: string, dstDir: string): Promise<void> {
  try {
    await fs.access(srcDir);
  } catch {
    return;
  }

  await fs.mkdir(dstDir, { recursive: true });
  const entries = await fs.readdir(srcDir, { withFileTypes: true });

  for (const entry of entries) {
    const srcPath = path.join(srcDir, entry.name);
    const dstPath = path.join(dstDir, entry.name);

    if (entry.isDirectory()) {
      await copyDirRecursive(srcPath, dstPath);
    } else if (entry.isFile()) {
      await fs.copyFile(srcPath, dstPath);
    }
  }
}

export async function publishPublicSite(deps: PublishSiteDeps): Promise<PublishSiteOutcome> {
  const nowIso = deps.nowIso ?? new Date().toISOString();

  const bundle = await exportPublicBundle(
    deps.repo,
    deps.bundleOutDir,
    deps.changelogs ?? [],
    nowIso,
  );

  const builtDir =
    deps.siteBuilder !== undefined
      ? await deps.siteBuilder.build(deps.bundleOutDir)
      : deps.bundleOutDir;

  if (path.resolve(builtDir) !== path.resolve(deps.bundleOutDir)) {
    await copyDirRecursive(path.join(deps.bundleOutDir, "data"), path.join(builtDir, "data"));
    await copyDirRecursive(path.join(deps.bundleOutDir, "assets"), path.join(builtDir, "assets"));
  }

  let uploadedFiles = 0;

  if (deps.s3Sync !== undefined) {
    uploadedFiles = await deps.s3Sync.syncDirectory(builtDir, deps.siteBucketName);
  }

  let invalidated = false;

  if (deps.cloudFront !== undefined) {
    await deps.cloudFront.invalidate(deps.distributionId, ["/*"]);
    invalidated = true;
  }

  if (deps.appSync !== undefined) {
    try {
      const latestEvent = deps.repo.listPublicEvents(1)[0];

      if (latestEvent !== undefined) {
        const msg = AppSyncPublicMessageSchema.parse({
          kind: "public.event",
          event: latestEvent,
        });

        await deps.appSync.publish("/public/events", msg);
      }
    } catch (error) {
      console.warn("AppSync publish notification failed (continuing)", error);
    }
  }

  deps.repo.markPostsPublished(nowIso);

  if (deps.fleetEmitter !== undefined) {
    try {
      await deps.fleetEmitter.emit({
        type: "bigboi.public.published",
        source: "plugin:big-boi",
        subject: "public-site",
        severity: "info",
        title: "Published Big Boi public site",
        dedupeKey: `publish:${nowIso}`,
        timestamp: nowIso,
        payload: {
          exportedPosts: bundle.exportedPosts,
          exportedDocs: bundle.exportedDocs,
          exportedReferences: bundle.exportedReferences,
          exportedEvents: bundle.exportedEvents,
          uploadedFiles,
        },
      });
    } catch (error) {
      console.warn("Fleet event emission failed (continuing)", error);
    }
  }

  return { bundle, uploadedFiles, invalidated };
}
