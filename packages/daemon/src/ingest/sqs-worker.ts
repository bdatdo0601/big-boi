import * as crypto from "node:crypto";
import * as fs from "node:fs/promises";
import * as path from "node:path";
import { ShareIngestPayloadSchema, type Reference } from "@big-boi/schema";
import { z } from "zod";

import type { BigBoiRepository } from "../db/repositories.js";
import type { FleetEventEmitter } from "../fleet/event-bridge.js";
import { resolveUrlMetadata } from "./url-metadata.js";

export interface PolledSqsMessage {
  readonly messageId: string;
  readonly receiptHandle: string;
  readonly body: string;
}

export interface SqsPollClient {
  receiveMessages(queueUrl: string, maxMessages: number): Promise<readonly PolledSqsMessage[]>;
  deleteMessage(queueUrl: string, receiptHandle: string): Promise<void>;
}

export interface BackupObjectReader {
  downloadObject(bucket: string, key: string): Promise<Uint8Array>;
}

const IngestEnvelopeSchema = z.discriminatedUnion("kind", [
  z.object({
    kind: z.literal("mobile-share"),
    id: z.string().min(1),
    receivedAt: z.iso.datetime(),
    payload: ShareIngestPayloadSchema,
  }),
  z.object({
    kind: z.literal("webhook"),
    id: z.string().min(1),
    receivedAt: z.iso.datetime(),
    githubEvent: z.string().nullable(),
    rawBody: z.string(),
  }),
]);

export interface SqsWorkerDeps {
  readonly sqs: SqsPollClient;
  readonly s3Reader?: BackupObjectReader | undefined;
  readonly repo: BigBoiRepository;
  readonly mediaDir: string;
  readonly backupBucket: string;
  readonly queueUrl: string;
  readonly fleetEmitter?: FleetEventEmitter | undefined;
  readonly fetchFn?: typeof fetch | undefined;
  readonly now?: (() => Date) | undefined;
}

export interface ProcessIngestResult {
  readonly processedCount: number;
  readonly failedCount: number;
}

export async function processIngestQueueBatch(deps: SqsWorkerDeps): Promise<ProcessIngestResult> {
  const messages = await deps.sqs.receiveMessages(deps.queueUrl, 10);
  const nowFn = deps.now ?? (() => new Date());
  let processedCount = 0;
  let failedCount = 0;

  for (const msg of messages) {
    try {
      const parsedEnvelope = IngestEnvelopeSchema.parse(JSON.parse(msg.body));

      if (parsedEnvelope.kind === "mobile-share") {
        const share = parsedEnvelope.payload;

        const metadata =
          share.url !== undefined ? await resolveUrlMetadata(share.url, deps.fetchFn) : {};

        const mediaAssetKeys: string[] = [];

        if (deps.s3Reader !== undefined && share.mediaKeys.length > 0) {
          await fs.mkdir(deps.mediaDir, { recursive: true });

          for (const key of share.mediaKeys) {
            const bytes = await deps.s3Reader.downloadObject(deps.backupBucket, key);
            const filename = path.basename(key);
            const localPath = path.join(deps.mediaDir, filename);
            await fs.writeFile(localPath, bytes);
            const artifactId = `media-${crypto.randomBytes(6).toString("hex")}`;
            const assetKey = `asset://${artifactId}`;

            deps.repo.saveArtifact({
              id: artifactId,
              assetKey,
              kind: "image",
              title: share.title ?? filename,
              filePath: localPath,
              visibility: share.visibility,
              createdAt: nowFn().toISOString(),
            });

            mediaAssetKeys.push(assetKey);
          }
        }

        const reference: Reference = await deps.repo.upsertReference({
          id: `ref-${parsedEnvelope.id}`,
          url: share.url,
          title: share.title ?? metadata.title ?? share.url ?? "Shared Note",
          description: metadata.description,
          note: share.text,
          imageUrl: metadata.imageUrl,
          mediaAssetKeys,
          tags: share.tags,
          source: "mobile-share",
          readState: "unread",
          visibility: share.visibility,
          createdAt: share.sharedAt,
          updatedAt: nowFn().toISOString(),
        });

        if (deps.fleetEmitter !== undefined) {
          await deps.fleetEmitter.emit({
            type: "bigboi.reference.saved",
            source: "plugin:big-boi",
            subject: `reference/${reference.id}`,
            severity: "info",
            title: `Saved reference: ${reference.title}`,
            dedupeKey: `ref:${reference.id}:${reference.updatedAt}`,
            timestamp: reference.updatedAt,
            payload: {
              id: reference.id,
              visibility: reference.visibility,
              source: reference.source,
            },
          });
        }
      } else {
        deps.repo.setKvState(
          `webhook:last:${parsedEnvelope.id}`,
          parsedEnvelope.rawBody,
          nowFn().toISOString(),
        );
      }

      await deps.sqs.deleteMessage(deps.queueUrl, msg.receiptHandle);
      processedCount += 1;
    } catch (error) {
      failedCount += 1;
      console.error(`Failed processing SQS message ${msg.messageId}`, error);
    }
  }

  return { processedCount, failedCount };
}
