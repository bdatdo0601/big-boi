import * as crypto from "node:crypto";
import * as fs from "node:fs/promises";
import * as path from "node:path";
import { serve } from "@hono/node-server";

import { syncObsidianDocsFolder, syncObsidianPostsFolder } from "../content/obsidian-sync.js";
import { openBigBoiDatabase } from "../db/database.js";
import { BigBoiRepository } from "../db/repositories.js";
import { createHttpFleetEventEmitter } from "../fleet/event-bridge.js";
import { createCliTypstRunner } from "../resume/typst.js";
import { createBigBoiDaemonApp } from "../server/app.js";

function envOrDefault(name: string, fallback: string): string {
  const val = process.env[name];

  return val !== undefined && val.length > 0 ? val : fallback;
}

async function main(): Promise<void> {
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

  await fs.mkdir(dataDir, { recursive: true });
  await fs.mkdir(mediaDir, { recursive: true });
  await fs.mkdir(obsidianPostsDir, { recursive: true });
  await fs.mkdir(obsidianDocsDir, { recursive: true });

  const db = openBigBoiDatabase(dbPath);
  const repo = new BigBoiRepository(db);

  await syncObsidianPostsFolder(obsidianPostsDir, repo);
  await syncObsidianDocsFolder(obsidianDocsDir, repo);

  const fleetApiUrl = process.env["FLEET_API_URL"];

  const app = createBigBoiDaemonApp({
    repo,
    pocketId: {
      issuerUrl: envOrDefault("POCKET_ID_ISSUER", "https://auth.fleet.datbdo.com"),
      clientId: envOrDefault("POCKET_ID_CLIENT_ID", "big-boi-studio"),
      redirectUri: envOrDefault(
        "POCKET_ID_REDIRECT_URI",
        "https://bigboi.fleet.datbdo.com/auth/callback",
      ),
      sessionSecret: envOrDefault("BIGBOI_SESSION_SECRET", crypto.randomBytes(32).toString("hex")),
      devBypassAuth: process.env["BIGBOI_DEV_BYPASS_AUTH"] === "true",
    },
    obsidianPostsDir,
    mediaDir,
    studioDistDir: process.env["BIGBOI_STUDIO_DIST_DIR"],
    fleetUrl: envOrDefault("FLEET_UI_URL", "https://fleet.datbdo.com"),
    publishDefaults: {
      bundleOutDir,
      siteBucketName: envOrDefault("BIGBOI_PUBLIC_BUCKET", "big-public-site-staging"),
      distributionId: envOrDefault("BIGBOI_DISTRIBUTION_ID", "UNCONFIGURED"),
    },
    fleetEmitter:
      fleetApiUrl !== undefined && fleetApiUrl.length > 0
        ? createHttpFleetEventEmitter(fleetApiUrl)
        : undefined,
    typstRunner: createCliTypstRunner(envOrDefault("TYPST_BIN", "typst")),
  });

  serve({
    fetch: app.fetch,
    port,
    hostname: host,
  });

  console.info(`big-boi daemon listening on http://${host}:${String(port)}`);
}

void main();
