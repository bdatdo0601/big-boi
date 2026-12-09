import * as crypto from "node:crypto";
import type { LambdaFunctionURLEvent, LambdaFunctionURLResult } from "aws-lambda";
import { describe, expect, it } from "vitest";
import { z } from "zod";

import { createIngestHandler, type IngestDeps } from "../src/lambdas/ingest.js";

interface RecordedMessage {
  readonly queueUrl: string;
  readonly body: string;
}

interface RecordedPresign {
  readonly bucket: string;
  readonly key: string;
  readonly contentType: string;
  readonly expiresInSeconds: number;
}

interface TestHarness {
  readonly params: Map<string, string>;
  readonly messages: RecordedMessage[];
  readonly presigns: RecordedPresign[];
  readonly handler: (event: LambdaFunctionURLEvent) => Promise<LambdaFunctionURLResult>;
}

const StructuredResultSchema = z.object({
  statusCode: z.number(),
  body: z.string(),
});

type ParsedResponse = z.infer<typeof StructuredResultSchema>;

function createTestHarness(initialParams: ReadonlyArray<readonly [string, string]>): TestHarness {
  const params = new Map<string, string>(initialParams);
  const messages: RecordedMessage[] = [];
  const presigns: RecordedPresign[] = [];
  let idCounter = 0;

  const deps: IngestDeps = {
    ssm: {
      async getParameter(name: string): Promise<string | undefined> {
        return params.get(name);
      },
    },
    sqs: {
      async sendMessage(queueUrl: string, body: string): Promise<void> {
        messages.push({ queueUrl, body });
      },
    },
    presigner: {
      async createPresignedPutUrl(
        bucket: string,
        key: string,
        contentType: string,
        expiresInSeconds: number,
      ): Promise<string> {
        presigns.push({ bucket, key, contentType, expiresInSeconds });

        return `https://example-s3.local/${bucket}/${key}`;
      },
    },
    env: {
      queueUrl: "https://sqs.us-east-1.amazonaws.com/142037127835/big-ingest-queue-staging",
      backupBucket: "big-private-backup-staging",
      deviceTokensParamName: "/big-boi/staging/ingest-device-tokens",
      webhookSecretParamName: "/big-boi/staging/ingest-webhook-secret",
    },
    now: () => new Date("2026-12-09T12:00:00Z"),
    randomId: () => {
      idCounter += 1;

      return `id-${String(idCounter)}`;
    },
  };

  return {
    params,
    messages,
    presigns,
    handler: createIngestHandler(deps),
  };
}

function makeEvent(input: {
  readonly method: string;
  readonly rawPath: string;
  readonly headers?: Record<string, string>;
  readonly body?: string;
  readonly isBase64Encoded?: boolean;
}): LambdaFunctionURLEvent {
  return {
    version: "2.0",
    routeKey: "$default",
    rawPath: input.rawPath,
    rawQueryString: "",
    headers: input.headers ?? {},
    body: input.body,
    isBase64Encoded: input.isBase64Encoded ?? false,
    requestContext: {
      accountId: "142037127835",
      apiId: "fn-url",
      domainName: "example.lambda-url.us-east-1.on.aws",
      domainPrefix: "example",
      http: {
        method: input.method,
        path: input.rawPath,
        protocol: "HTTP/1.1",
        sourceIp: "127.0.0.1",
        userAgent: "vitest",
      },
      requestId: "req-1",
      routeKey: "$default",
      stage: "$default",
      time: "09/Dec/2026:12:00:00 +0000",
      timeEpoch: 1796817600000,
    },
  };
}

function parseJsonResponseBody(result: LambdaFunctionURLResult): ParsedResponse {
  return StructuredResultSchema.parse(result);
}

describe("ingest lambda handler", () => {
  it("returns 200 on health check", async () => {
    const harness = createTestHarness([]);

    const response = parseJsonResponseBody(
      await harness.handler(makeEvent({ method: "GET", rawPath: "/api/ingest/health" })),
    );

    expect(response.statusCode).toBe(200);
    expect(JSON.parse(response.body)).toEqual({ ok: true });
  });

  it("fails closed with 503 when SSM parameters are UNCONFIGURED", async () => {
    const harness = createTestHarness([
      ["/big-boi/staging/ingest-device-tokens", "UNCONFIGURED"],
      ["/big-boi/staging/ingest-webhook-secret", "UNCONFIGURED"],
    ]);

    const shareResp = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "POST",
          rawPath: "/api/ingest/share",
          headers: { authorization: "Bearer UNCONFIGURED" },
          body: JSON.stringify({ url: "https://datbdo.com", sharedAt: "2026-12-09T12:00:00Z" }),
        }),
      ),
    );

    const webhookResp = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "POST",
          rawPath: "/api/ingest/webhook",
          body: JSON.stringify({ source: "github" }),
        }),
      ),
    );

    expect(shareResp.statusCode).toBe(503);
    expect(webhookResp.statusCode).toBe(503);
    expect(harness.messages).toHaveLength(0);
  });

  it("rejects invalid bearer tokens and invalid share payloads", async () => {
    const harness = createTestHarness([
      ["/big-boi/staging/ingest-device-tokens", "token-alpha,token-beta"],
    ]);

    const badToken = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "POST",
          rawPath: "/api/ingest/share",
          headers: { authorization: "Bearer wrong-token" },
          body: JSON.stringify({ url: "https://datbdo.com", sharedAt: "2026-12-09T12:00:00Z" }),
        }),
      ),
    );

    const badPayload = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "POST",
          rawPath: "/api/ingest/share",
          headers: { authorization: "Bearer token-beta" },
          body: JSON.stringify({ sharedAt: "2026-12-09T12:00:00Z" }),
        }),
      ),
    );

    expect(badToken.statusCode).toBe(401);
    expect(badPayload.statusCode).toBe(400);
    expect(harness.messages).toHaveLength(0);
  });

  it("enqueues valid base64 mobile shares to SQS", async () => {
    const harness = createTestHarness([
      ["/big-boi/staging/ingest-device-tokens", "device-secret-123"],
    ]);

    const rawPayload = JSON.stringify({
      url: "https://datbdo.com/blogs/architecture",
      title: "Architecture",
      tags: ["aws"],
      visibility: "private",
      sharedAt: "2026-12-09T12:00:00Z",
    });

    const resp = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "POST",
          rawPath: "/api/ingest/share",
          headers: { Authorization: "Bearer device-secret-123" },
          body: Buffer.from(rawPayload, "utf8").toString("base64"),
          isBase64Encoded: true,
        }),
      ),
    );

    expect(resp.statusCode).toBe(202);
    expect(harness.messages).toHaveLength(1);
    expect(harness.messages[0]?.body).toContain("https://datbdo.com/blogs/architecture");
  });

  it("generates a sanitized presigned PUT URL under ingest-tmp/", async () => {
    const harness = createTestHarness([
      ["/big-boi/staging/ingest-device-tokens", "device-secret-123"],
    ]);

    const resp = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "POST",
          rawPath: "/api/ingest/presign",
          headers: { authorization: "Bearer device-secret-123" },
          body: JSON.stringify({
            filename: "../../my photo?.png",
            contentType: "image/png",
            contentLength: 1024,
          }),
        }),
      ),
    );

    expect(resp.statusCode).toBe(200);
    expect(harness.presigns).toHaveLength(1);
    expect(harness.presigns[0]?.key).toBe("ingest-tmp/id-1-my_photo_.png");
  });

  it("verifies HMAC-SHA256 signature on webhooks before enqueueing", async () => {
    const secret = "webhook-hmac-secret";
    const harness = createTestHarness([["/big-boi/staging/ingest-webhook-secret", secret]]);
    const body = JSON.stringify({ source: "github", eventType: "release" });
    const validSig = `sha256=${crypto.createHmac("sha256", secret).update(body, "utf8").digest("hex")}`;

    const badSigResp = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "POST",
          rawPath: "/api/ingest/webhook",
          headers: { "x-hub-signature-256": "sha256=deadbeef" },
          body,
        }),
      ),
    );

    const goodSigResp = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "POST",
          rawPath: "/api/ingest/webhook",
          headers: {
            "x-hub-signature-256": validSig,
            "x-github-event": "release",
          },
          body,
        }),
      ),
    );

    expect(badSigResp.statusCode).toBe(401);
    expect(goodSigResp.statusCode).toBe(202);
    expect(harness.messages).toHaveLength(1);
  });
});
