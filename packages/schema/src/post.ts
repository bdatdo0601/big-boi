import { z } from "zod";

import { AssetKeySchema, IsoDateTimeSchema, NonEmptyStringSchema } from "./common.js";

export const PostKindSchema = z.enum(["article", "thought"]);

export type PostKind = z.infer<typeof PostKindSchema>;

export const PostSourceSchema = z.enum([
  "obsidian",
  "studio",
  "bluesky",
  "linkedin",
  "instagram",
  "x",
  "notion",
  "github",
  "manual",
]);

export type PostSource = z.infer<typeof PostSourceSchema>;

export const PostStatusSchema = z.enum(["draft", "published", "archived"]);

export type PostStatus = z.infer<typeof PostStatusSchema>;

export const SlugSchema = z
  .string()
  .trim()
  .regex(/^[a-z0-9]+(?:-[a-z0-9]+)*$/, {
    message: "Slug must be lowercase alphanumeric kebab-case",
  });

export type Slug = z.infer<typeof SlugSchema>;

export const PostFrontmatterSchema = z.object({
  id: NonEmptyStringSchema,
  title: NonEmptyStringSchema,
  slug: SlugSchema,
  kind: PostKindSchema,
  source: PostSourceSchema,
  status: PostStatusSchema,
  publish: z.boolean().default(false),
  summary: z.string().optional(),
  tags: z.array(NonEmptyStringSchema).default([]),
  coverAssetKey: AssetKeySchema.optional(),
  externalUrl: z.url().optional(),
  publishedAt: IsoDateTimeSchema.optional(),
  updatedAt: IsoDateTimeSchema,
  giscusEnabled: z.boolean().default(true),
});

export type PostFrontmatter = z.infer<typeof PostFrontmatterSchema>;

export const PostDocumentSchema = z.object({
  frontmatter: PostFrontmatterSchema,
  bodyMdx: z.string(),
  sourceFilePath: z.string().optional(),
  contentHash: NonEmptyStringSchema,
  hasUnpublishedChanges: z.boolean().default(false),
});

export type PostDocument = z.infer<typeof PostDocumentSchema>;

export const PublicPostFrontmatterSchema = PostFrontmatterSchema.extend({
  status: z.literal("published"),
  publish: z.literal(true),
  publishedAt: IsoDateTimeSchema,
});

export type PublicPostFrontmatter = z.infer<typeof PublicPostFrontmatterSchema>;

export const PublicPostSchema = z.object({
  frontmatter: PublicPostFrontmatterSchema,
  bodyMdx: z.string(),
  readingTimeMinutes: z.number().nonnegative(),
});

export type PublicPost = z.infer<typeof PublicPostSchema>;

export const PublicPostSummarySchema = PublicPostFrontmatterSchema.extend({
  readingTimeMinutes: z.number().nonnegative(),
});

export type PublicPostSummary = z.infer<typeof PublicPostSummarySchema>;
