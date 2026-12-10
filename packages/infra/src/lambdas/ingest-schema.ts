import { z } from "zod";

export type JsonPrimitive = string | number | boolean | null;

export type JsonValue = JsonPrimitive | JsonValue[] | { [key: string]: JsonValue };

export const VisibilitySchema = z.enum(["private", "public"]);
export const IsoDateTimeSchema = z.iso.datetime();
export const NonEmptyStringSchema = z.string().trim().min(1);

export const MAX_INGEST_PRESIGN_BYTES = 50 * 1024 * 1024;

export const ShareIngestPayloadSchema = z
  .object({
    url: z.url().optional(),
    title: z.string().trim().min(1).optional(),
    text: z.string().trim().min(1).optional(),
    tags: z.array(NonEmptyStringSchema).default([]),
    visibility: VisibilitySchema.default("private"),
    mediaKeys: z.array(NonEmptyStringSchema).default([]),
    sharedAt: IsoDateTimeSchema,
  })
  .refine(
    (payload) =>
      payload.url !== undefined || payload.text !== undefined || payload.mediaKeys.length > 0,
    { message: "Share ingest payload must include url, text, or at least one mediaKey" },
  );

export const PresignRequestSchema = z.object({
  filename: NonEmptyStringSchema.max(180),
  contentType: z.string().regex(/^[a-z0-9.+-]+\/[a-z0-9.+-]+$/i, {
    message: "Invalid MIME contentType",
  }),
  contentLength: z.number().int().positive().max(MAX_INGEST_PRESIGN_BYTES),
});
