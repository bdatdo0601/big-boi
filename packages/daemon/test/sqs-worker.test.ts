import * as fs from "node:fs/promises";
import * as os from "node:os";
import * as path from "node:path";
import type { FleetPluginEventEnvelope } from "@big-boi/schema";
import { describe, expect, it } from "vitest";

import { openBigBoiDatabase } from "../src/db/database.js";
import { BigBoiRepository } from "../src/db/repositories.js";
import {
  processIngestQueueBatch,
  type PolledSqsMessage,
  type SqsPollClient,
} from "../src/ingest/sqs-worker.js";
import { extractMetadataFromHtml } from "../src/ingest/url-metadata.js";

describe("URL metadata resolver & SQS ingest worker", () => {
  it("extracts og:title, og:description, and og:image from HTML", () => {
    const meta = extractMetadataFromHtml(`
      <html><head>
        <title>Fallback Title</title>
        <meta property="og:title" content="Cloudflare &amp; AWS" />
        <meta name="description" content="Edge architecture notes" />
        <meta property="og:image" content="https://example.com/og.png" />
      </head></html>
    `);

    expect(meta).toEqual({
      title: "Cloudflare & AWS",
      description: "Edge architecture notes",
      imageUrl: "https://example.com/og.png",
    });
  });

  it("processes mobile-share SQS messages, downloads media, saves Reference, and emits Fleet event", async () => {
    const tmpDir = await fs.mkdtemp(path.join(os.tmpdir(), "bigboi-sqs-"));
    const db = openBigBoiDatabase(":memory:");
    const repo = new BigBoiRepository(db);
    const deleted: string[] = [];
    const emitted: FleetPluginEventEnvelope[] = [];

    const queuedMessages: PolledSqsMessage[] = [
      {
        messageId: "msg-1",
        receiptHandle: "rh-1",
        body: JSON.stringify({
          kind: "mobile-share",
          id: "share-1",
          receivedAt: "2026-12-09T12:00:00Z",
          payload: {
            url: "https://example.com/post",
            tags: ["reading"],
            visibility: "private",
            mediaKeys: ["ingest-tmp/shot.png"],
            sharedAt: "2026-12-09T11:59:00Z",
          },
        }),
      },
    ];

    const sqs: SqsPollClient = {
      async receiveMessages(): Promise<readonly PolledSqsMessage[]> {
        return queuedMessages;
      },
      async deleteMessage(_queueUrl: string, receiptHandle: string): Promise<void> {
        deleted.push(receiptHandle);
      },
    };

    const result = await processIngestQueueBatch({
      sqs,
      s3Reader: {
        async downloadObject(): Promise<Uint8Array> {
          return new Uint8Array([1, 2, 3, 4]);
        },
      },
      repo,
      mediaDir: tmpDir,
      backupBucket: "big-private-backup-staging",
      queueUrl: "https://sqs.example/queue",
      fleetEmitter: {
        async emit(envelope: FleetPluginEventEnvelope): Promise<void> {
          emitted.push(envelope);
        },
      },
      fetchFn: async () =>
        new Response("<html><head><title>Example Post</title></head></html>", {
          status: 200,
          headers: { "content-type": "text/html" },
        }),
    });

    expect(result).toEqual({ processedCount: 1, failedCount: 0 });
    expect(deleted).toEqual(["rh-1"]);
    expect(emitted).toHaveLength(1);
    expect(emitted[0]?.type).toBe("bigboi.reference.saved");

    const refs = repo.listReferences("private");
    expect(refs).toHaveLength(1);
    expect(refs[0]?.title).toBe("Example Post");
    expect(refs[0]?.mediaAssetKeys).toHaveLength(1);

    db.close();
    await fs.rm(tmpDir, { recursive: true, force: true });
  });
});
