import * as crypto from "node:crypto";
import { GetObjectCommand, S3Client } from "@aws-sdk/client-s3";
import { GetParameterCommand, SSMClient } from "@aws-sdk/client-ssm";
import type { LambdaFunctionURLEvent, LambdaFunctionURLResult } from "aws-lambda";
import { z } from "zod";

const UNCONFIGURED_MARKER = "UNCONFIGURED";
const DEFAULT_CACHE_TTL_MS = 60_000;

export type JsonValue =
  | string
  | number
  | boolean
  | null
  | JsonValue[]
  | { [key: string]: JsonValue };

export interface SsmParamReader {
  getParameter(name: string): Promise<string | undefined>;
}

export interface S3ObjectReader {
  getObjectText(bucket: string, key: string): Promise<string | null>;
}

export interface IngestEnv {
  readonly backupBucket: string;
  readonly interestFeedTokensParamName?: string;
}

export interface IngestDeps {
  readonly ssm: SsmParamReader;
  readonly s3Reader?: S3ObjectReader;
  readonly env: IngestEnv;
  readonly now: () => Date;
  readonly cacheTtlMs?: number;
}

interface CachedParam {
  readonly value: string | undefined;
  readonly expiresAtMs: number;
}

function jsonResponse(
  statusCode: number,
  payload: Record<string, string | boolean | number>,
): LambdaFunctionURLResult {
  return {
    statusCode,
    headers: {
      "content-type": "application/json; charset=utf-8",
      "cache-control": "no-store",
    },
    body: JSON.stringify(payload),
  };
}

function getHeader(
  headers: Readonly<Record<string, string | undefined>>,
  targetName: string,
): string | undefined {
  const loweredTarget = targetName.toLowerCase();

  for (const [key, value] of Object.entries(headers)) {
    if (key.toLowerCase() === loweredTarget && value !== undefined) {
      return value;
    }
  }

  return undefined;
}

function sha256Digest(value: string): Buffer {
  return crypto.createHash("sha256").update(value, "utf8").digest();
}

function timingSafeMatchesAnyToken(
  presentedToken: string,
  allowedTokens: readonly string[],
): boolean {
  const presentedDigest = sha256Digest(presentedToken);
  let matched = false;

  for (const candidate of allowedTokens) {
    const candidateDigest = sha256Digest(candidate);

    if (crypto.timingSafeEqual(presentedDigest, candidateDigest)) {
      matched = true;
    }
  }

  return matched;
}

function parseTokens(rawParam: string | undefined): string[] | null {
  if (rawParam === undefined) {
    return null;
  }

  const trimmed = rawParam.trim();

  if (trimmed.length === 0 || trimmed === UNCONFIGURED_MARKER) {
    return null;
  }

  const tokens: string[] = [];

  for (const part of trimmed.split(",")) {
    const token = part.trim();

    if (token.length > 0 && token !== UNCONFIGURED_MARKER) {
      tokens.push(token);
    }
  }

  if (tokens.length === 0) {
    return null;
  }

  return tokens;
}

const PRIVATE_FEED_RSS_KEY = "private-feeds/interest/rss.xml";
const PRIVATE_FEED_JSON_KEY = "private-feeds/interest/feed.json";

const JsonFeedLimitSchema = z
  .object({
    items: z.array(z.json()),
    count: z.number().optional(),
  })
  .catchall(z.json());

function feedResponse(
  statusCode: number,
  contentType: string,
  body: string,
): LambdaFunctionURLResult {
  return {
    statusCode,
    headers: {
      "content-type": contentType,
      "cache-control": "private, no-store",
      "x-robots-tag": "noindex, nofollow",
    },
    body,
  };
}

function extractInterestTokenCandidates(event: LambdaFunctionURLEvent): string[] {
  const candidates: string[] = [];
  const queryToken = event.queryStringParameters?.["token"];

  if (queryToken !== undefined && queryToken.trim().length > 0) {
    candidates.push(queryToken.trim());
  }

  const authHeader = getHeader(event.headers, "authorization");

  if (authHeader !== undefined) {
    if (authHeader.startsWith("Bearer ")) {
      const bearer = authHeader.slice("Bearer ".length).trim();

      if (bearer.length > 0) {
        candidates.push(bearer);
      }
    } else if (authHeader.startsWith("Basic ")) {
      const encoded = authHeader.slice("Basic ".length).trim();
      const decoded = Buffer.from(encoded, "base64").toString("utf8");
      const sepIndex = decoded.indexOf(":");

      if (sepIndex >= 0) {
        const user = decoded.slice(0, sepIndex).trim();
        const pass = decoded.slice(sepIndex + 1).trim();

        if (pass.length > 0) {
          candidates.push(pass);
        }

        if (user.length > 0) {
          candidates.push(user);
        }
      } else if (decoded.trim().length > 0) {
        candidates.push(decoded.trim());
      }
    }
  }

  return candidates;
}

function parseInterestLimit(event: LambdaFunctionURLEvent): number | null {
  const rawLimit = event.queryStringParameters?.["limit"];

  if (rawLimit === undefined || rawLimit.trim().length === 0) {
    return null;
  }

  const parsed = Number.parseInt(rawLimit.trim(), 10);

  if (!Number.isFinite(parsed) || parsed < 1) {
    return null;
  }

  return Math.min(parsed, 200);
}

function applyJsonFeedLimit(rawBody: string, limit: number): string {
  try {
    const parsedJson: JsonValue = JSON.parse(rawBody);
    const result = JsonFeedLimitSchema.safeParse(parsedJson);

    if (!result.success) {
      return rawBody;
    }

    const sliced = result.data.items.slice(0, limit);

    const nextPayload = {
      ...result.data,
      count: sliced.length,
      items: sliced,
    };

    return `${JSON.stringify(nextPayload, null, 2)}\n`;
  } catch (err) {
    console.warn("Failed to parse JSON feed for limit slicing", err);

    return rawBody;
  }
}

export function createIngestHandler(
  deps: IngestDeps,
): (event: LambdaFunctionURLEvent) => Promise<LambdaFunctionURLResult> {
  const cache = new Map<string, CachedParam>();
  const cacheTtlMs = deps.cacheTtlMs ?? DEFAULT_CACHE_TTL_MS;

  async function readParamCached(name: string): Promise<string | undefined> {
    const nowMs = deps.now().getTime();
    const cached = cache.get(name);

    if (cached !== undefined && cached.expiresAtMs > nowMs) {
      return cached.value;
    }

    const value = await deps.ssm.getParameter(name);
    cache.set(name, { value, expiresAtMs: nowMs + cacheTtlMs });

    return value;
  }

  async function authenticateInterestFeed(
    event: LambdaFunctionURLEvent,
  ): Promise<LambdaFunctionURLResult | null> {
    const paramName = deps.env.interestFeedTokensParamName;

    if (paramName === undefined || paramName.trim().length === 0) {
      return jsonResponse(503, { error: "Interest feed authentication is not configured" });
    }

    const rawParam = await readParamCached(paramName);
    const allowedTokens = parseTokens(rawParam);

    if (allowedTokens === null) {
      return jsonResponse(503, { error: "Interest feed authentication is not configured" });
    }

    const candidates = extractInterestTokenCandidates(event);

    for (const candidate of candidates) {
      if (timingSafeMatchesAnyToken(candidate, allowedTokens)) {
        return null;
      }
    }

    return jsonResponse(401, { error: "Missing or invalid interest feed token" });
  }

  return async (event: LambdaFunctionURLEvent): Promise<LambdaFunctionURLResult> => {
    const method = event.requestContext.http.method.toUpperCase();
    const rawPath = event.rawPath;

    if (method === "GET" && rawPath === "/api/ingest/health") {
      return jsonResponse(200, { ok: true });
    }

    const isInterestRSS = rawPath === "/api/interest/rss.xml" || rawPath === "/api/interest/rss";

    const isInterestJSON =
      rawPath === "/api/interest/feed.json" || rawPath === "/api/interest/json";

    if ((method === "GET" || method === "HEAD") && (isInterestRSS || isInterestJSON)) {
      const authError = await authenticateInterestFeed(event);

      if (authError !== null) {
        return authError;
      }

      if (deps.s3Reader === undefined) {
        return jsonResponse(503, { error: "Interest feed reader is not configured" });
      }

      const objectKey = isInterestRSS ? PRIVATE_FEED_RSS_KEY : PRIVATE_FEED_JSON_KEY;

      const contentType = isInterestRSS
        ? "application/rss+xml; charset=utf-8"
        : "application/feed+json; charset=utf-8";

      const content = await deps.s3Reader.getObjectText(deps.env.backupBucket, objectKey);

      if (content === null) {
        return jsonResponse(404, { error: "Interest feed has not been published yet" });
      }

      if (method === "HEAD") {
        return feedResponse(200, contentType, "");
      }

      if (isInterestJSON) {
        const limit = parseInterestLimit(event);

        if (limit !== null) {
          return feedResponse(200, contentType, applyJsonFeedLimit(content, limit));
        }
      }

      return feedResponse(200, contentType, content);
    }

    return jsonResponse(404, { error: "Not found" });
  };
}

function readRequiredEnv(name: string): string {
  const value = process.env[name];

  if (value === undefined || value.length === 0) {
    throw new Error(`Missing required environment variable: ${name}`);
  }

  return value;
}

function createRuntimeHandler(): (
  event: LambdaFunctionURLEvent,
) => Promise<LambdaFunctionURLResult> {
  let cachedHandler:
    | ((event: LambdaFunctionURLEvent) => Promise<LambdaFunctionURLResult>)
    | undefined;

  return async (event: LambdaFunctionURLEvent): Promise<LambdaFunctionURLResult> => {
    if (cachedHandler === undefined) {
      const ssmClient = new SSMClient({});
      const s3Client = new S3Client({});

      cachedHandler = createIngestHandler({
        ssm: {
          async getParameter(name: string): Promise<string | undefined> {
            const response = await ssmClient.send(
              new GetParameterCommand({ Name: name, WithDecryption: true }),
            );

            return response.Parameter?.Value;
          },
        },
        s3Reader: {
          async getObjectText(bucket: string, key: string): Promise<string | null> {
            try {
              const response = await s3Client.send(
                new GetObjectCommand({
                  Bucket: bucket,
                  Key: key,
                }),
              );

              if (response.Body === undefined) {
                return null;
              }

              return await response.Body.transformToString("utf8");
            } catch (err) {
              const NotFoundErrSchema = z.object({
                name: z.string().optional(),
                $metadata: z.object({ httpStatusCode: z.number().optional() }).optional(),
              });

              const parsed = NotFoundErrSchema.safeParse(err);

              if (
                parsed.success &&
                (parsed.data.name === "NoSuchKey" || parsed.data.$metadata?.httpStatusCode === 404)
              ) {
                return null;
              }

              throw err;
            }
          },
        },
        env: {
          backupBucket: readRequiredEnv("BACKUP_BUCKET_NAME"),
          interestFeedTokensParamName: process.env["INTEREST_FEED_TOKENS_PARAM_NAME"],
        },
        now: () => new Date(),
      });
    }

    return cachedHandler(event);
  };
}

export const handler = createRuntimeHandler();
