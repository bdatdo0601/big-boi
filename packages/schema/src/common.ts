import { z } from "zod";

export const VisibilitySchema = z.enum(["private", "public"]);

export type Visibility = z.infer<typeof VisibilitySchema>;

export const IsoDateTimeSchema = z.iso.datetime();

export type IsoDateTime = z.infer<typeof IsoDateTimeSchema>;

export const NonEmptyStringSchema = z.string().trim().min(1);

export const AssetKeySchema = z
  .string()
  .trim()
  .refine(
    (value) =>
      value.startsWith("asset://") ||
      (value.startsWith("/") && !value.startsWith("//") && !value.includes("..")),
    { message: "AssetKey must be an asset://<id> URI or a safe relative path" },
  );

export type AssetKey = z.infer<typeof AssetKeySchema>;

export const JsonPrimitiveSchema = z.union([z.string(), z.number(), z.boolean(), z.null()]);

export type JsonPrimitive = z.infer<typeof JsonPrimitiveSchema>;

export type JsonValue = JsonPrimitive | JsonValue[] | { [key: string]: JsonValue };

export const JsonValueSchema: z.ZodType<JsonValue> = z.lazy(() =>
  z.union([JsonPrimitiveSchema, z.array(JsonValueSchema), z.record(z.string(), JsonValueSchema)]),
);

export const JsonRecordSchema = z.record(z.string(), JsonValueSchema);

export type JsonRecord = z.infer<typeof JsonRecordSchema>;

export const ArtifactKindSchema = z.enum(["image", "diagram", "video", "pdf", "link"]);

export type ArtifactKind = z.infer<typeof ArtifactKindSchema>;

export const ArtifactSchema = z.object({
  id: NonEmptyStringSchema,
  assetKey: AssetKeySchema,
  kind: ArtifactKindSchema,
  title: NonEmptyStringSchema,
  caption: z.string().optional(),
  alt: z.string().optional(),
  url: z.url().optional(),
  width: z.number().int().positive().optional(),
  height: z.number().int().positive().optional(),
  visibility: VisibilitySchema,
  createdAt: IsoDateTimeSchema,
});

export type Artifact = z.infer<typeof ArtifactSchema>;

export const PublicArtifactSchema = ArtifactSchema.extend({
  visibility: z.literal("public"),
});

export type PublicArtifact = z.infer<typeof PublicArtifactSchema>;

export const EvidenceItemSchema = z.object({
  id: NonEmptyStringSchema,
  summary: NonEmptyStringSchema,
  metrics: z.string().optional(),
  sourceNotePath: z.string().optional(),
  tags: z.array(NonEmptyStringSchema).default([]),
  date: z.string().optional(),
});

export type EvidenceItem = z.infer<typeof EvidenceItemSchema>;
