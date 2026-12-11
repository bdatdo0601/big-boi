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
  readonly objects: Map<string, string>;
  readonly messages: RecordedMessage[];
  readonly presigns: RecordedPresign[];
  readonly handler: (event: LambdaFunctionURLEvent) => Promise<LambdaFunctionURLResult>;
}

const StructuredResultSchema = z.object({
  statusCode: z.number(),
  headers: z.record(z.string(), z.union([z.string(), z.boolean(), z.number()])).optional(),
  body: z.string(),
});

type ParsedResponse = z.infer<typeof StructuredResultSchema>;

function createTestHarness(
  initialParams: ReadonlyArray<readonly [string, string]>,
  initialObjects: ReadonlyArray<readonly [string, string]> = [],
): TestHarness {
  const params = new Map<string, string>(initialParams);
  const objects = new Map<string, string>(initialObjects);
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
    s3Reader: {
      async getObjectText(bucket: string, key: string): Promise<string | null> {
        return objects.get(`${bucket}/${key}`) ?? null;
      },
    },
    env: {
      queueUrl: "https://sqs.us-east-1.amazonaws.com/142037127835/big-ingest-queue-staging",
      backupBucket: "big-private-backup-staging",
      deviceTokensParamName: "/big-boi/staging/ingest-device-tokens",
      interestFeedTokensParamName: "/big-boi/staging/interest-feed-tokens",
    },
    now: () => new Date("2026-12-09T12:00:00Z"),
    randomId: () => {
      idCounter += 1;

      return `id-${String(idCounter)}`;
    },
  };

  return {
    params,
    objects,
    messages,
    presigns,
    handler: createIngestHandler(deps),
  };
}

function makeEvent(input: {
  readonly method: string;
  readonly rawPath: string;
  readonly headers?: Record<string, string>;
  readonly queryStringParameters?: Record<string, string>;
  readonly body?: string;
  readonly isBase64Encoded?: boolean;
}): LambdaFunctionURLEvent {
  return {
    version: "2.0",
    routeKey: "$default",
    rawPath: input.rawPath,
    rawQueryString: "",
    queryStringParameters: input.queryStringParameters,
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
    const harness = createTestHarness([["/big-boi/staging/ingest-device-tokens", "UNCONFIGURED"]]);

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

    expect(shareResp.statusCode).toBe(503);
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

  it("returns 404 for removed /api/ingest/webhook route", async () => {
    const harness = createTestHarness([]);

    const resp = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "POST",
          rawPath: "/api/ingest/webhook",
          body: JSON.stringify({ source: "github" }),
        }),
      ),
    );

    expect(resp.statusCode).toBe(404);
    expect(harness.messages).toHaveLength(0);
  });

  it("gates private interest feeds with SSM token via query, Bearer, and Basic auth", async () => {
    const rssXML =
      '<?xml version="1.0"?><rss version="2.0"><channel><title>Interest</title></channel></rss>';

    const feedJSON = JSON.stringify({
      version: "https://jsonfeed.org/version/1.1",
      title: "Interest",
      count: 3,
      items: [
        { id: "1", title: "One" },
        { id: "2", title: "Two" },
        { id: "3", title: "Three" },
      ],
    });

    const unconfigured = createTestHarness([
      ["/big-boi/staging/interest-feed-tokens", "UNCONFIGURED"],
    ]);

    const unconfResp = parseJsonResponseBody(
      await unconfigured.handler(
        makeEvent({
          method: "GET",
          rawPath: "/api/interest/rss.xml",
          queryStringParameters: { token: "UNCONFIGURED" },
        }),
      ),
    );

    expect(unconfResp.statusCode).toBe(503);

    const harness = createTestHarness(
      [["/big-boi/staging/interest-feed-tokens", "secret-trmnl-token"]],
      [
        ["big-private-backup-staging/private-feeds/interest/rss.xml", rssXML],
        ["big-private-backup-staging/private-feeds/interest/feed.json", feedJSON],
      ],
    );

    const unauthorized = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "GET",
          rawPath: "/api/interest/rss.xml",
          queryStringParameters: { token: "wrong" },
        }),
      ),
    );

    expect(unauthorized.statusCode).toBe(401);

    const rssQuery = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "GET",
          rawPath: "/api/interest/rss",
          queryStringParameters: { token: "secret-trmnl-token" },
        }),
      ),
    );

    expect(rssQuery.statusCode).toBe(200);
    expect(rssQuery.headers?.["content-type"]).toBe("application/rss+xml; charset=utf-8");
    expect(rssQuery.headers?.["cache-control"]).toBe("private, no-store");
    expect(rssQuery.headers?.["x-robots-tag"]).toBe("noindex, nofollow");
    expect(rssQuery.body).toBe(rssXML);

    const headReq = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "HEAD",
          rawPath: "/api/interest/rss.xml",
          headers: { authorization: "Bearer secret-trmnl-token" },
        }),
      ),
    );

    expect(headReq.statusCode).toBe(200);
    expect(headReq.body).toBe("");

    const basicCreds = Buffer.from("trmnl:secret-trmnl-token", "utf8").toString("base64");

    const jsonLimited = parseJsonResponseBody(
      await harness.handler(
        makeEvent({
          method: "GET",
          rawPath: "/api/interest/feed.json",
          headers: { authorization: `Basic ${basicCreds}` },
          queryStringParameters: { limit: "2" },
        }),
      ),
    );

    expect(jsonLimited.statusCode).toBe(200);
    expect(jsonLimited.headers?.["content-type"]).toBe("application/feed+json; charset=utf-8");

    const parsedJson = z
      .object({
        count: z.number(),
        items: z.array(z.object({ id: z.string() })),
      })
      .parse(JSON.parse(jsonLimited.body));

    expect(parsedJson.count).toBe(2);
    expect(parsedJson.items.map((item) => item.id)).toEqual(["1", "2"]);

    const missingFeed = createTestHarness([
      ["/big-boi/staging/interest-feed-tokens", "secret-trmnl-token"],
    ]);

    const notFoundResp = parseJsonResponseBody(
      await missingFeed.handler(
        makeEvent({
          method: "GET",
          rawPath: "/api/interest/json",
          headers: { authorization: "Bearer secret-trmnl-token" },
        }),
      ),
    );

    expect(notFoundResp.statusCode).toBe(404);
  });
});
