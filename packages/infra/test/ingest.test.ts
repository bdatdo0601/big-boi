import type { LambdaFunctionURLEvent, LambdaFunctionURLResult } from "aws-lambda";
import { describe, expect, it } from "vitest";
import { z } from "zod";

import { createIngestHandler, type IngestDeps } from "../src/lambdas/ingest.js";

interface TestHarness {
  readonly params: Map<string, string>;
  readonly objects: Map<string, string>;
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

  const deps: IngestDeps = {
    ssm: {
      async getParameter(name: string): Promise<string | undefined> {
        return params.get(name);
      },
    },
    s3Reader: {
      async getObjectText(bucket: string, key: string): Promise<string | null> {
        return objects.get(`${bucket}/${key}`) ?? null;
      },
    },
    env: {
      backupBucket: "big-private-backup-staging",
      interestFeedTokensParamName: "/big-boi/staging/interest-feed-tokens",
    },
    now: () => new Date("2026-12-09T12:00:00Z"),
  };

  return {
    params,
    objects,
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

describe("private feed lambda handler", () => {
  it("returns 200 on health check", async () => {
    const harness = createTestHarness([]);

    const response = parseJsonResponseBody(
      await harness.handler(makeEvent({ method: "GET", rawPath: "/api/ingest/health" })),
    );

    expect(response.statusCode).toBe(200);
    expect(JSON.parse(response.body)).toEqual({ ok: true });
  });

  it("returns 404 for removed mobile-share, presign, and webhook routes", async () => {
    const harness = createTestHarness([]);

    for (const rawPath of ["/api/ingest/share", "/api/ingest/presign", "/api/ingest/webhook"]) {
      const resp = parseJsonResponseBody(
        await harness.handler(
          makeEvent({
            method: "POST",
            rawPath,
            body: JSON.stringify({ url: "https://example.com" }),
          }),
        ),
      );

      expect(resp.statusCode).toBe(404);
    }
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
