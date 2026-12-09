import { z } from "zod";

import { IsoDateTimeSchema, NonEmptyStringSchema } from "./common.js";

export const DocNodeSchema = z.object({
  id: NonEmptyStringSchema,
  slug: NonEmptyStringSchema,
  title: NonEmptyStringSchema,
  section: NonEmptyStringSchema,
  tags: z.array(NonEmptyStringSchema).default([]),
  updatedAt: IsoDateTimeSchema.optional(),
});

export type DocNode = z.infer<typeof DocNodeSchema>;

export const DocGraphEdgeSchema = z.object({
  source: NonEmptyStringSchema,
  target: NonEmptyStringSchema,
});

export type DocGraphEdge = z.infer<typeof DocGraphEdgeSchema>;

export const DocGraphSchema = z.object({
  generatedAt: IsoDateTimeSchema,
  nodes: z.array(DocNodeSchema),
  edges: z.array(DocGraphEdgeSchema),
});

export type DocGraph = z.infer<typeof DocGraphSchema>;

export const ChangelogEntrySchema = z.object({
  id: NonEmptyStringSchema,
  repo: NonEmptyStringSchema,
  version: NonEmptyStringSchema,
  title: NonEmptyStringSchema,
  bodyMarkdown: z.string(),
  releaseUrl: z.url(),
  publishedAt: IsoDateTimeSchema,
});

export type ChangelogEntry = z.infer<typeof ChangelogEntrySchema>;
