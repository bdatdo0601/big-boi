import { execFile } from "node:child_process";
import * as fs from "node:fs/promises";
import * as os from "node:os";
import * as path from "node:path";
import { promisify } from "node:util";
import { z } from "zod";
import { CloudFrontClient, CreateInvalidationCommand } from "@aws-sdk/client-cloudfront";
import { GetObjectCommand, PutObjectCommand, S3Client } from "@aws-sdk/client-s3";
import { DeleteMessageCommand, ReceiveMessageCommand, SQSClient } from "@aws-sdk/client-sqs";
import type { AppSyncPublicMessage } from "@big-boi/schema";

import type { BackupObjectReader, PolledSqsMessage, SqsPollClient } from "../ingest/sqs-worker.js";
import type {
  AppSyncPublisher,
  CloudFrontInvalidator,
  CloudSiteSyncClient,
  SiteBuilder,
} from "./publisher.js";

const execFileAsync = promisify(execFile);

const CONTENT_TYPES = new Map<string, string>([
  [".html", "text/html; charset=utf-8"],
  [".css", "text/css; charset=utf-8"],
  [".js", "application/javascript; charset=utf-8"],
  [".mjs", "application/javascript; charset=utf-8"],
  [".json", "application/json; charset=utf-8"],
  [".xml", "application/xml; charset=utf-8"],
  [".txt", "text/plain; charset=utf-8"],
  [".svg", "image/svg+xml"],
  [".png", "image/png"],
  [".jpg", "image/jpeg"],
  [".jpeg", "image/jpeg"],
  [".webp", "image/webp"],
  [".gif", "image/gif"],
  [".ico", "image/x-icon"],
  [".pdf", "application/pdf"],
  [".woff2", "font/woff2"],
  [".wasm", "application/wasm"],
]);

function inferContentType(filePath: string): string {
  const ext = path.extname(filePath).toLowerCase();

  return CONTENT_TYPES.get(ext) ?? "application/octet-stream";
}

function inferCacheControl(relativeKey: string): string {
  if (relativeKey.startsWith("_astro/") || relativeKey.startsWith("assets/")) {
    return "public, max-age=31536000, immutable";
  }

  return "public, max-age=60";
}

async function collectFiles(currentDir: string): Promise<string[]> {
  const entries = await fs.readdir(currentDir, { withFileTypes: true });
  const results: string[] = [];

  for (const entry of entries) {
    const fullPath = path.join(currentDir, entry.name);

    if (entry.isDirectory()) {
      const nested = await collectFiles(fullPath);

      for (const item of nested) {
        results.push(item);
      }
    } else if (entry.isFile()) {
      results.push(fullPath);
    }
  }

  return results;
}

async function pathExists(targetPath: string): Promise<boolean> {
  try {
    await fs.access(targetPath);

    return true;
  } catch (error) {
    const msg = error instanceof Error ? error.message : String(error);

    if (!msg.includes("ENOENT")) {
      console.debug(`Path access failed for ${targetPath}: ${msg}`);
    }

    return false;
  }
}

const ExecErrorStderrSchema = z.object({
  stderr: z.union([z.string(), z.instanceof(Buffer)]).optional(),
});

function buildChildPathEnv(basePath: string | undefined): string {
  const extraDirs = [
    path.dirname(process.execPath),
    "/opt/homebrew/bin",
    "/usr/local/bin",
    path.join(os.homedir(), ".local", "share", "pnpm"),
  ];

  const existing = (basePath ?? "").split(path.delimiter).filter((p) => p.length > 0);
  const merged = new Set<string>([...extraDirs, ...existing]);

  return Array.from(merged).join(path.delimiter);
}

async function runPnpmCommand(
  args: readonly string[],
  env: NodeJS.ProcessEnv,
  label: string,
): Promise<void> {
  try {
    await execFileAsync("pnpm", [...args], {
      env,
      maxBuffer: 16 * 1024 * 1024,
    });
  } catch (error) {
    const parsed = ExecErrorStderrSchema.safeParse(error);

    const rawStderr =
      parsed.success && parsed.data.stderr !== undefined ? String(parsed.data.stderr).trim() : "";

    const baseMsg = error instanceof Error ? error.message : String(error);
    const snippet = rawStderr.length > 0 ? `: ${rawStderr.slice(-600)}` : "";

    throw new Error(`${label} failed (${baseMsg})${snippet}`, { cause: error });
  }
}

export function createAstroSiteBuilder(
  webPackageDir: string,
  extraEnv?: Readonly<Record<string, string | undefined>>,
): SiteBuilder {
  return {
    async build(bundleDir: string): Promise<string> {
      const childEnv: NodeJS.ProcessEnv = {
        ...process.env,
        BIGBOI_BUNDLE_DIR: bundleDir,
        PATH: buildChildPathEnv(process.env["PATH"]),
      };

      if (extraEnv !== undefined) {
        for (const [k, v] of Object.entries(extraEnv)) {
          if (v !== undefined && v.length > 0) {
            childEnv[k] = v;
          }
        }
      }

      const webModules = path.join(webPackageDir, "node_modules");

      if (!(await pathExists(webModules))) {
        const candidateRoot = path.resolve(webPackageDir, "../..");

        const installRoot = (await pathExists(path.join(candidateRoot, "pnpm-workspace.yaml")))
          ? candidateRoot
          : webPackageDir;

        try {
          await runPnpmCommand(
            ["--dir", installRoot, "install", "--filter", "@big-boi/web...", "--frozen-lockfile"],
            childEnv,
            "pnpm web install (--frozen-lockfile)",
          );
        } catch (frozenError) {
          console.warn(
            "Frozen-lockfile web install failed; retrying with --no-frozen-lockfile",
            frozenError,
          );
          await runPnpmCommand(
            [
              "--dir",
              installRoot,
              "install",
              "--filter",
              "@big-boi/web...",
              "--no-frozen-lockfile",
            ],
            childEnv,
            "pnpm web install (--no-frozen-lockfile)",
          );
        }
      }

      await runPnpmCommand(["--dir", webPackageDir, "build"], childEnv, "pnpm web build");

      const distDir = path.join(webPackageDir, "dist");
      const astroAssetsDir = path.join(distDir, "_astro");
      const assetFiles = await fs.readdir(astroAssetsDir);
      const cssFiles = assetFiles.filter((name) => name.endsWith(".css"));

      let hasTailwindUtilities = false;

      for (const cssFile of cssFiles) {
        const cssText = await fs.readFile(path.join(astroAssetsDir, cssFile), "utf8");

        if (cssText.includes("@layer utilities") && cssText.includes(".bg-card")) {
          hasTailwindUtilities = true;
          break;
        }
      }

      if (!hasTailwindUtilities) {
        throw new Error(
          `Built web CSS in ${astroAssetsDir} is missing Tailwind utilities (.bg-card); aborting S3 publish`,
        );
      }

      return distDir;
    },
  };
}

export function createS3SiteSyncClient(region: string): CloudSiteSyncClient {
  const s3 = new S3Client({ region });

  return {
    async syncDirectory(localDir: string, bucketName: string): Promise<number> {
      const rootDir = path.resolve(localDir);
      const files = await collectFiles(rootDir);
      let uploaded = 0;

      for (const filePath of files) {
        const key = path.relative(rootDir, filePath).split(path.sep).join("/");
        const body = await fs.readFile(filePath);

        await s3.send(
          new PutObjectCommand({
            Bucket: bucketName,
            Key: key,
            Body: body,
            ContentType: inferContentType(filePath),
            CacheControl: inferCacheControl(key),
          }),
        );

        uploaded += 1;
      }

      return uploaded;
    },
  };
}

export function createCloudFrontInvalidator(region: string): CloudFrontInvalidator {
  const cf = new CloudFrontClient({ region });

  return {
    async invalidate(distributionId: string, paths: readonly string[]): Promise<void> {
      const items = [...paths];

      await cf.send(
        new CreateInvalidationCommand({
          DistributionId: distributionId,
          InvalidationBatch: {
            CallerReference: `big-boi-${String(Date.now())}`,
            Paths: {
              Quantity: items.length,
              Items: items,
            },
          },
        }),
      );
    },
  };
}

export function createAppSyncHttpPublisher(
  httpDns: string,
  apiKey: string,
  fetchFn: typeof fetch = fetch,
): AppSyncPublisher {
  return {
    async publish(channel: string, message: AppSyncPublicMessage): Promise<void> {
      const baseUrl =
        httpDns.startsWith("http://") || httpDns.startsWith("https://")
          ? httpDns.replace(/\/+$/, "")
          : `https://${httpDns}`;

      const response = await fetchFn(`${baseUrl}/event`, {
        method: "POST",
        headers: {
          "content-type": "application/json",
          "x-api-key": apiKey,
        },
        body: JSON.stringify({
          channel,
          events: [JSON.stringify(message)],
        }),
      });

      if (!response.ok) {
        throw new Error(`AppSync publish failed with status ${String(response.status)}`);
      }
    },
  };
}

export function createAwsSqsPollClient(region: string): SqsPollClient {
  const sqs = new SQSClient({ region });

  return {
    async receiveMessages(
      queueUrl: string,
      maxMessages: number,
    ): Promise<readonly PolledSqsMessage[]> {
      const response = await sqs.send(
        new ReceiveMessageCommand({
          QueueUrl: queueUrl,
          MaxNumberOfMessages: maxMessages,
          WaitTimeSeconds: 20,
        }),
      );

      const polled: PolledSqsMessage[] = [];

      for (const msg of response.Messages ?? []) {
        if (
          msg.MessageId !== undefined &&
          msg.ReceiptHandle !== undefined &&
          msg.Body !== undefined
        ) {
          polled.push({
            messageId: msg.MessageId,
            receiptHandle: msg.ReceiptHandle,
            body: msg.Body,
          });
        }
      }

      return polled;
    },
    async deleteMessage(queueUrl: string, receiptHandle: string): Promise<void> {
      await sqs.send(
        new DeleteMessageCommand({
          QueueUrl: queueUrl,
          ReceiptHandle: receiptHandle,
        }),
      );
    },
  };
}

export function createAwsBackupObjectReader(region: string): BackupObjectReader {
  const s3 = new S3Client({ region });

  return {
    async downloadObject(bucket: string, key: string): Promise<Uint8Array> {
      const response = await s3.send(
        new GetObjectCommand({
          Bucket: bucket,
          Key: key,
        }),
      );

      if (response.Body === undefined) {
        throw new Error(`Empty S3 object body for s3://${bucket}/${key}`);
      }

      return response.Body.transformToByteArray();
    },
  };
}
