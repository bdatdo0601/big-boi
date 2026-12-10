import * as crypto from "node:crypto";
import { PutObjectCommand, S3Client } from "@aws-sdk/client-s3";
import { SendMessageCommand, SQSClient } from "@aws-sdk/client-sqs";
import { GetParameterCommand, SSMClient } from "@aws-sdk/client-ssm";
import { getSignedUrl } from "@aws-sdk/s3-request-presigner";
import { PresignRequestSchema, ShareIngestPayloadSchema, type JsonValue } from "./ingest-schema.js";
import type { LambdaFunctionURLEvent, LambdaFunctionURLResult } from "aws-lambda";
import { z } from "zod";

const UNCONFIGURED_MARKER = "UNCONFIGURED";
const PRESIGN_EXPIRY_SECONDS = 300;
const DEFAULT_CACHE_TTL_MS = 60_000;

export interface SsmParamReader {
  getParameter(name: string): Promise<string | undefined>;
}

export interface SqsEnqueueClient {
  sendMessage(queueUrl: string, body: string): Promise<void>;
}

export interface PresignPutClient {
  createPresignedPutUrl(
    bucket: string,
    key: string,
    contentType: string,
    expiresInSeconds: number,
  ): Promise<string>;
}

export interface IngestEnv {
  readonly queueUrl: string;
  readonly backupBucket: string;
  readonly deviceTokensParamName: string;
  readonly webhookSecretParamName: string;
}

export interface IngestDeps {
  readonly ssm: SsmParamReader;
  readonly sqs: SqsEnqueueClient;
  readonly presigner: PresignPutClient;
  readonly env: IngestEnv;
  readonly now: () => Date;
  readonly randomId: () => string;
  readonly cacheTtlMs?: number;
}

interface CachedParam {
  readonly value: string | undefined;
  readonly expiresAtMs: number;
}

const WebhookBodySchema = z.object({
  source: z.string().trim().min(1).optional(),
  eventType: z.string().trim().min(1).optional(),
});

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

function decodeBody(event: LambdaFunctionURLEvent): string {
  const raw = event.body ?? "";

  if (event.isBase64Encoded) {
    return Buffer.from(raw, "base64").toString("utf8");
  }

  return raw;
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

function timingSafeHexEqual(aHex: string, bHex: string): boolean {
  if (aHex.length !== bHex.length) {
    return false;
  }

  const aBuf = Buffer.from(aHex, "utf8");
  const bBuf = Buffer.from(bHex, "utf8");

  return crypto.timingSafeEqual(aBuf, bBuf);
}

function parseDeviceTokens(rawParam: string | undefined): string[] | null {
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

function parseWebhookSecret(rawParam: string | undefined): string | null {
  if (rawParam === undefined) {
    return null;
  }

  const trimmed = rawParam.trim();

  if (trimmed.length === 0 || trimmed === UNCONFIGURED_MARKER) {
    return null;
  }

  return trimmed;
}

function sanitizeFilename(filename: string): string {
  const baseName = filename.split(/[\\/]/).pop() ?? "upload";
  const cleaned = baseName.replace(/[^a-zA-Z0-9._-]/g, "_").replace(/^\.+/, "");

  if (cleaned.length === 0) {
    return "upload";
  }

  return cleaned.slice(0, 120);
}

function parseJsonBody<T>(
  rawBody: string,
  schema: z.ZodType<T>,
): { readonly ok: true; readonly data: T } | { readonly ok: false; readonly message: string } {
  try {
    const parsedJson: JsonValue = JSON.parse(rawBody);
    const result = schema.safeParse(parsedJson);

    if (!result.success) {
      return {
        ok: false,
        message: result.error.issues.map((issue) => issue.message).join("; "),
      };
    }

    return { ok: true, data: result.data };
  } catch (error) {
    const detail = error instanceof Error ? error.message : "Invalid JSON";

    return {
      ok: false,
      message: `Invalid JSON payload: ${detail}`,
    };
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

  async function authenticateBearer(
    event: LambdaFunctionURLEvent,
  ): Promise<LambdaFunctionURLResult | null> {
    const rawParam = await readParamCached(deps.env.deviceTokensParamName);
    const allowedTokens = parseDeviceTokens(rawParam);

    if (allowedTokens === null) {
      return jsonResponse(503, { error: "Ingest authentication is not configured" });
    }

    const authHeader = getHeader(event.headers, "authorization");

    if (authHeader === undefined || !authHeader.startsWith("Bearer ")) {
      return jsonResponse(401, { error: "Missing Bearer token" });
    }

    const presentedToken = authHeader.slice("Bearer ".length).trim();

    if (presentedToken.length === 0 || !timingSafeMatchesAnyToken(presentedToken, allowedTokens)) {
      return jsonResponse(401, { error: "Invalid Bearer token" });
    }

    return null;
  }

  return async (event: LambdaFunctionURLEvent): Promise<LambdaFunctionURLResult> => {
    const method = event.requestContext.http.method.toUpperCase();
    const rawPath = event.rawPath;

    if (method === "GET" && rawPath === "/api/ingest/health") {
      return jsonResponse(200, { ok: true });
    }

    if (method === "POST" && rawPath === "/api/ingest/share") {
      const authError = await authenticateBearer(event);

      if (authError !== null) {
        return authError;
      }

      const rawBody = decodeBody(event);
      const parsed = parseJsonBody(rawBody, ShareIngestPayloadSchema);

      if (!parsed.ok) {
        return jsonResponse(400, { error: parsed.message });
      }

      const messageId = deps.randomId();

      const envelope = JSON.stringify({
        kind: "mobile-share",
        id: messageId,
        receivedAt: deps.now().toISOString(),
        payload: parsed.data,
      });

      await deps.sqs.sendMessage(deps.env.queueUrl, envelope);

      return jsonResponse(202, { accepted: true, id: messageId });
    }

    if (method === "POST" && rawPath === "/api/ingest/presign") {
      const authError = await authenticateBearer(event);

      if (authError !== null) {
        return authError;
      }

      const rawBody = decodeBody(event);
      const parsed = parseJsonBody(rawBody, PresignRequestSchema);

      if (!parsed.ok) {
        return jsonResponse(400, { error: parsed.message });
      }

      const safeFilename = sanitizeFilename(parsed.data.filename);
      const objectKey = `ingest-tmp/${deps.randomId()}-${safeFilename}`;

      const uploadUrl = await deps.presigner.createPresignedPutUrl(
        deps.env.backupBucket,
        objectKey,
        parsed.data.contentType,
        PRESIGN_EXPIRY_SECONDS,
      );

      const expiresAt = new Date(
        deps.now().getTime() + PRESIGN_EXPIRY_SECONDS * 1000,
      ).toISOString();

      return jsonResponse(200, {
        uploadUrl,
        objectKey,
        expiresAt,
      });
    }

    if (method === "POST" && rawPath === "/api/ingest/webhook") {
      const secret = parseWebhookSecret(await readParamCached(deps.env.webhookSecretParamName));

      if (secret === null) {
        return jsonResponse(503, { error: "Webhook secret is not configured" });
      }

      const signatureHeader =
        getHeader(event.headers, "x-bigboi-signature-256") ??
        getHeader(event.headers, "x-hub-signature-256");

      if (signatureHeader === undefined || !signatureHeader.startsWith("sha256=")) {
        return jsonResponse(401, { error: "Missing sha256 webhook signature" });
      }

      const rawBody = decodeBody(event);
      const expectedHex = crypto.createHmac("sha256", secret).update(rawBody, "utf8").digest("hex");
      const providedHex = signatureHeader.slice("sha256=".length).trim().toLowerCase();

      if (!timingSafeHexEqual(providedHex, expectedHex)) {
        return jsonResponse(401, { error: "Invalid webhook signature" });
      }

      const parsed = parseJsonBody(rawBody, WebhookBodySchema);

      if (!parsed.ok) {
        return jsonResponse(400, { error: parsed.message });
      }

      const messageId = deps.randomId();
      const githubEvent = getHeader(event.headers, "x-github-event");

      const envelope = JSON.stringify({
        kind: "webhook",
        id: messageId,
        receivedAt: deps.now().toISOString(),
        githubEvent: githubEvent ?? null,
        rawBody,
      });

      await deps.sqs.sendMessage(deps.env.queueUrl, envelope);

      return jsonResponse(202, { accepted: true, id: messageId });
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
      const sqsClient = new SQSClient({});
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
        sqs: {
          async sendMessage(queueUrl: string, body: string): Promise<void> {
            await sqsClient.send(
              new SendMessageCommand({
                QueueUrl: queueUrl,
                MessageBody: body,
              }),
            );
          },
        },
        presigner: {
          async createPresignedPutUrl(
            bucket: string,
            key: string,
            contentType: string,
            expiresInSeconds: number,
          ): Promise<string> {
            const command = new PutObjectCommand({
              Bucket: bucket,
              Key: key,
              ContentType: contentType,
            });

            return getSignedUrl(s3Client, command, { expiresIn: expiresInSeconds });
          },
        },
        env: {
          queueUrl: readRequiredEnv("INGEST_QUEUE_URL"),
          backupBucket: readRequiredEnv("BACKUP_BUCKET_NAME"),
          deviceTokensParamName: readRequiredEnv("DEVICE_TOKENS_PARAM_NAME"),
          webhookSecretParamName: readRequiredEnv("WEBHOOK_SECRET_PARAM_NAME"),
        },
        now: () => new Date(),
        randomId: () => crypto.randomUUID(),
      });
    }

    return cachedHandler(event);
  };
}

export const handler = createRuntimeHandler();
