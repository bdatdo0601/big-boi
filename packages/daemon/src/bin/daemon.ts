import * as crypto from "node:crypto";
import * as fs from "node:fs/promises";
import * as path from "node:path";
import { serve } from "@hono/node-server";

import { applyLoadedEnvToProcess, loadRuntimeEnv } from "../config/env-loader.js";
import { syncObsidianDocsFolder, syncObsidianPostsFolder } from "../content/obsidian-sync.js";
import { openBigBoiDatabase } from "../db/database.js";
import { BigBoiRepository } from "../db/repositories.js";
import { createHttpFleetEventEmitter } from "../fleet/event-bridge.js";
import { processIngestQueueBatch } from "../ingest/sqs-worker.js";
import {
  createAppSyncHttpPublisher,
  createAstroSiteBuilder,
  createAwsBackupObjectReader,
  createAwsSqsPollClient,
  createCloudFrontInvalidator,
  createS3SiteSyncClient,
} from "../publish/aws-adapters.js";
import type { PublishSiteDeps } from "../publish/publisher.js";
import { createCliTypstRunner } from "../resume/typst.js";
import { createBigBoiDaemonApp } from "../server/app.js";

function envOrDefault(name: string, fallback: string): string {
  const val = process.env[name];

  return val !== undefined && val.length > 0 ? val : fallback;
}

function optionalEnv(name: string): string | undefined {
  const val = process.env[name];

  return val !== undefined && val.length > 0 ? val : undefined;
}

function resolveSiteBucketName(): string {
  const explicitSiteBucket = optionalEnv("BIGBOI_SITE_BUCKET");

  if (explicitSiteBucket !== undefined) {
    return explicitSiteBucket;
  }

  return envOrDefault("BIGBOI_PUBLIC_BUCKET", "big-public-site-prod");
}

function buildPublishDefaults(
  bundleOutDir: string,
  awsRegion: string,
): Omit<PublishSiteDeps, "repo"> {
  const siteBucketName = resolveSiteBucketName();
  const distributionId = envOrDefault("BIGBOI_DISTRIBUTION_ID", "UNCONFIGURED");
  const webPackageDir = optionalEnv("BIGBOI_WEB_PACKAGE_DIR");
  const appSyncHttpDns = optionalEnv("BIGBOI_APPSYNC_HTTP_DNS");
  const appSyncApiKey = optionalEnv("BIGBOI_APPSYNC_API_KEY");
  const awsPublishDisabled = process.env["BIGBOI_DISABLE_AWS_PUBLISH"] === "true";

  const astroExtraEnv = {
    PUBLIC_APPSYNC_REALTIME_DNS: optionalEnv("BIGBOI_APPSYNC_REALTIME_DNS"),
    PUBLIC_APPSYNC_HTTP_DNS: appSyncHttpDns,
    PUBLIC_APPSYNC_API_KEY: appSyncApiKey,
    PUBLIC_GISCUS_REPO: optionalEnv("BIGBOI_GISCUS_REPO") ?? optionalEnv("PUBLIC_GISCUS_REPO"),
    PUBLIC_GISCUS_REPO_ID:
      optionalEnv("BIGBOI_GISCUS_REPO_ID") ?? optionalEnv("PUBLIC_GISCUS_REPO_ID"),
    PUBLIC_GISCUS_CATEGORY:
      optionalEnv("BIGBOI_GISCUS_CATEGORY") ?? optionalEnv("PUBLIC_GISCUS_CATEGORY"),
    PUBLIC_GISCUS_CATEGORY_ID:
      optionalEnv("BIGBOI_GISCUS_CATEGORY_ID") ?? optionalEnv("PUBLIC_GISCUS_CATEGORY_ID"),
  };

  return {
    bundleOutDir,
    siteBucketName,
    distributionId,
    siteBuilder:
      webPackageDir !== undefined
        ? createAstroSiteBuilder(webPackageDir, astroExtraEnv)
        : undefined,
    s3Sync:
      !awsPublishDisabled && siteBucketName !== "UNCONFIGURED"
        ? createS3SiteSyncClient(awsRegion)
        : undefined,
    cloudFront:
      !awsPublishDisabled && distributionId !== "UNCONFIGURED"
        ? createCloudFrontInvalidator(awsRegion)
        : undefined,
    appSync:
      appSyncHttpDns !== undefined && appSyncApiKey !== undefined
        ? createAppSyncHttpPublisher(appSyncHttpDns, appSyncApiKey)
        : undefined,
  };
}

async function sleep(ms: number): Promise<void> {
  await new Promise<void>((resolve) => {
    setTimeout(resolve, ms);
  });
}

function startSqsWorkerLoop(
  repo: BigBoiRepository,
  mediaDir: string,
  awsRegion: string,
  queueUrl: string,
  backupBucket: string,
  fleetEmitter: ReturnType<typeof createHttpFleetEventEmitter> | undefined,
): () => void {
  const sqs = createAwsSqsPollClient(awsRegion);
  const s3Reader = createAwsBackupObjectReader(awsRegion);
  let stopped = false;

  const loop = async (): Promise<void> => {
    while (!stopped) {
      try {
        const result = await processIngestQueueBatch({
          sqs,
          s3Reader,
          repo,
          mediaDir,
          backupBucket,
          queueUrl,
          fleetEmitter,
        });

        if (result.processedCount > 0 || result.failedCount > 0) {
          console.info(
            `SQS ingest batch processed=${String(result.processedCount)} failed=${String(result.failedCount)}`,
          );
        }
      } catch (error) {
        console.warn("SQS ingest poll error; retrying shortly", error);
        await sleep(5000);
      }
    }
  };

  void loop();

  return () => {
    stopped = true;
  };
}

async function main(): Promise<void> {
  const loadedEnv = await loadRuntimeEnv();
  applyLoadedEnvToProcess(loadedEnv);

  const dataDir = envOrDefault(
    "BIGBOI_DATA_DIR",
    path.join(process.env["HOME"] ?? ".", ".local/share/big-boi"),
  );

  const dbPath = envOrDefault("BIGBOI_DB_PATH", path.join(dataDir, "bigboi.db"));
  const mediaDir = envOrDefault("BIGBOI_MEDIA_DIR", path.join(dataDir, "media"));

  const obsidianPostsDir = envOrDefault(
    "BIGBOI_OBSIDIAN_POSTS_DIR",
    path.join(dataDir, "obsidian/posts"),
  );

  const obsidianDocsDir = envOrDefault(
    "BIGBOI_OBSIDIAN_DOCS_DIR",
    path.join(dataDir, "obsidian/docs"),
  );

  const bundleOutDir = envOrDefault("BIGBOI_BUNDLE_OUT_DIR", path.join(dataDir, "public-bundle"));
  const port = Number(envOrDefault("BIGBOI_PORT", "7810"));
  const host = envOrDefault("BIGBOI_HOST", "127.0.0.1");
  const awsRegion = envOrDefault("AWS_REGION", "us-east-1");

  await fs.mkdir(dataDir, { recursive: true });
  await fs.mkdir(mediaDir, { recursive: true });
  await fs.mkdir(obsidianPostsDir, { recursive: true });
  await fs.mkdir(obsidianDocsDir, { recursive: true });

  const db = openBigBoiDatabase(dbPath);
  const repo = new BigBoiRepository(db);

  await syncObsidianPostsFolder(obsidianPostsDir, repo);
  await syncObsidianDocsFolder(obsidianDocsDir, repo);

  const fleetApiUrl = optionalEnv("FLEET_API_URL");

  const fleetEmitter =
    fleetApiUrl !== undefined ? createHttpFleetEventEmitter(fleetApiUrl) : undefined;

  const publishDefaults = buildPublishDefaults(bundleOutDir, awsRegion);

  const app = createBigBoiDaemonApp({
    repo,
    pocketId: {
      issuerUrl: envOrDefault("POCKET_ID_ISSUER", "https://auth.fleet.datbdo.com"),
      clientId: envOrDefault("POCKET_ID_CLIENT_ID", "big-boi-studio"),
      clientSecret: optionalEnv("POCKET_ID_CLIENT_SECRET"),
      redirectUri: envOrDefault(
        "POCKET_ID_REDIRECT_URI",
        "https://bigboi.fleet.datbdo.com/auth/callback",
      ),
      sessionSecret: envOrDefault("BIGBOI_SESSION_SECRET", crypto.randomBytes(32).toString("hex")),
      devBypassAuth: process.env["BIGBOI_DEV_BYPASS_AUTH"] === "true",
    },
    obsidianPostsDir,
    mediaDir,
    studioDistDir: optionalEnv("BIGBOI_STUDIO_DIST_DIR"),
    fleetUrl: envOrDefault("FLEET_UI_URL", "https://fleet.datbdo.com"),
    publishDefaults,
    fleetEmitter,
    typstRunner: createCliTypstRunner(envOrDefault("TYPST_BIN", "typst")),
  });

  const ingestQueueUrl = optionalEnv("BIGBOI_INGEST_QUEUE_URL");
  const backupBucket = envOrDefault("BIGBOI_BACKUP_BUCKET", "big-private-backup-prod");

  const sqsEnabled =
    ingestQueueUrl !== undefined && process.env["BIGBOI_DISABLE_SQS_WORKER"] !== "true";

  const stopSqs = sqsEnabled
    ? startSqsWorkerLoop(repo, mediaDir, awsRegion, ingestQueueUrl, backupBucket, fleetEmitter)
    : () => {};

  const server = serve({
    fetch: app.fetch,
    port,
    hostname: host,
  });

  const shutdown = (): void => {
    stopSqs();

    server.close();

    db.close();
  };

  process.on("SIGINT", shutdown);
  process.on("SIGTERM", shutdown);

  console.info(
    JSON.stringify({
      msg: "big-boi daemon listening",
      url: `http://${host}:${String(port)}`,
      configFile: loadedEnv.configFileLoaded,
      opTokenSource: loadedEnv.opTokenSource,
      resolvedOpRefsCount: loadedEnv.resolvedOpRefs.length,
      skippedOptionalOpRefsCount: loadedEnv.skippedOptionalOpRefs.length,
      awsPublishConfigured:
        publishDefaults.s3Sync !== undefined && publishDefaults.cloudFront !== undefined,
      appSyncConfigured: publishDefaults.appSync !== undefined,
      sqsWorkerEnabled: sqsEnabled,
    }),
  );
}

void main();
