import { z } from "zod";

import { IsoDateTimeSchema, JsonRecordSchema, NonEmptyStringSchema } from "./common.js";
import { PublicReferenceSchema } from "./reference.js";

export const BigBoiEventTypeSchema = z.enum([
  "bigboi.portfolio.updated",
  "bigboi.resume.generated",
  "bigboi.post.drafted",
  "bigboi.post.published",
  "bigboi.doc.published",
  "bigboi.reference.saved",
  "bigboi.public.published",
  "bigboi.ingest.received",
  "bigboi.ingest.failed",
]);

export type BigBoiEventType = z.infer<typeof BigBoiEventTypeSchema>;

export const EventSeveritySchema = z.enum(["info", "warn", "error", "critical"]);

export type EventSeverity = z.infer<typeof EventSeveritySchema>;

export const FleetPluginEventEnvelopeSchema = z.object({
  type: BigBoiEventTypeSchema,
  source: z.literal("plugin:big-boi"),
  subject: NonEmptyStringSchema,
  severity: EventSeveritySchema.default("info"),
  title: NonEmptyStringSchema,
  summary: z.string().optional(),
  dedupeKey: NonEmptyStringSchema,
  timestamp: IsoDateTimeSchema,
  payload: JsonRecordSchema,
});

export type FleetPluginEventEnvelope = z.infer<typeof FleetPluginEventEnvelopeSchema>;

export const PublicEventTypeSchema = z.enum([
  "github.pr.merged",
  "github.release.published",
  "blog.published",
  "thought.posted",
  "doc.updated",
  "portfolio.updated",
  "reference.published",
]);

export type PublicEventType = z.infer<typeof PublicEventTypeSchema>;

export const PublicEventSchema = z.object({
  id: NonEmptyStringSchema,
  type: PublicEventTypeSchema,
  source: NonEmptyStringSchema,
  title: NonEmptyStringSchema,
  summary: z.string().optional(),
  url: z.url().optional(),
  tags: z.array(NonEmptyStringSchema).default([]),
  timestamp: IsoDateTimeSchema,
});

export type PublicEvent = z.infer<typeof PublicEventSchema>;

export const PublicEventFeedSchema = z.object({
  generatedAt: IsoDateTimeSchema,
  events: z.array(PublicEventSchema),
  totalCount: z.number().int().nonnegative().optional(),
  page: z.number().int().nonnegative().optional(),
  pageSize: z.number().int().positive().optional(),
  hasMore: z.boolean().optional(),
  nextPageUrl: z.string().optional(),
});

export type PublicEventFeed = z.infer<typeof PublicEventFeedSchema>;

export const AppSyncPublicMessageSchema = z.discriminatedUnion("kind", [
  z.object({
    kind: z.literal("public.event"),
    event: PublicEventSchema,
  }),
  z.object({
    kind: z.literal("public.reference"),
    reference: PublicReferenceSchema,
  }),
]);

export type AppSyncPublicMessage = z.infer<typeof AppSyncPublicMessageSchema>;
