import { z } from "zod";

import {
  AssetKeySchema,
  IsoDateTimeSchema,
  NonEmptyStringSchema,
  VisibilitySchema,
} from "./common.js";

export const ReferenceSourceSchema = z.enum([
  "mobile-share",
  "studio",
  "assistant",
  "obsidian",
  "import",
]);

export type ReferenceSource = z.infer<typeof ReferenceSourceSchema>;

export const ReferenceReadStateSchema = z.enum(["unread", "reading", "archived"]);

export type ReferenceReadState = z.infer<typeof ReferenceReadStateSchema>;

export const ReferenceSchema = z.object({
  id: NonEmptyStringSchema,
  url: z.url().optional(),
  title: NonEmptyStringSchema,
  description: z.string().optional(),
  note: z.string().optional(),
  imageUrl: z.url().optional(),
  mediaAssetKeys: z.array(AssetKeySchema).default([]),
  tags: z.array(NonEmptyStringSchema).default([]),
  category: z.string().optional(),
  source: ReferenceSourceSchema,
  readState: ReferenceReadStateSchema.default("unread"),
  visibility: VisibilitySchema.default("private"),
  createdAt: IsoDateTimeSchema,
  updatedAt: IsoDateTimeSchema,
});

export type Reference = z.infer<typeof ReferenceSchema>;

export const PublicReferenceSchema = ReferenceSchema.omit({
  readState: true,
}).extend({
  visibility: z.literal("public"),
});

export type PublicReference = z.infer<typeof PublicReferenceSchema>;

/**
 * Projects a Reference to its public representation, or returns null if private.
 */
export function toPublicReference(reference: Reference): PublicReference | null {
  if (reference.visibility !== "public") {
    return null;
  }

  const { readState: _readState, ...publicFields } = reference;

  return {
    ...publicFields,
    visibility: "public",
  };
}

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

export type ShareIngestPayload = z.infer<typeof ShareIngestPayloadSchema>;

export const PresignRequestSchema = z.object({
  filename: NonEmptyStringSchema.max(180),
  contentType: z.string().regex(/^[a-z0-9.+-]+\/[a-z0-9.+-]+$/i, {
    message: "Invalid MIME contentType",
  }),
  contentLength: z.number().int().positive().max(MAX_INGEST_PRESIGN_BYTES),
});

export type PresignRequest = z.infer<typeof PresignRequestSchema>;

export const PresignResponseSchema = z.object({
  uploadUrl: z.url(),
  objectKey: NonEmptyStringSchema,
  expiresAt: IsoDateTimeSchema,
});

export type PresignResponse = z.infer<typeof PresignResponseSchema>;
