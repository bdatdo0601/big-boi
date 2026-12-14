import { z } from "zod";

import {
  ArtifactSchema,
  AssistantChannelSchema,
  AssistantFeedSchema,
  BlueskyDiagnosticsSchema,
  BlueskyPullResultSchema,
  MasterPortfolioSchema,
  MediaReviewSchema,
  ObsidianSyncResultSchema,
  PostDocumentSchema,
  PosterSearchResponseSchema,
  PublicEventSchema,
  PublishStatusSchema,
  CuratedEventSchema,
  EventRuleSchema,
  DoorDashAuthStartResponseSchema,
  EventRulesReapplySummarySchema,
  EventStreamCatalogSchema,
  ExprValidationResultSchema,
  FleetBusEventsResponseSchema,
  FleetHooksResponseSchema,
  FleetStreamPreviewSchema,
  FleetStreamReplaySchema,
  FleetStreamResponseSchema,
  GMessagesPairSessionSchema,
  GSuiteFlightsInstallResultSchema,
  GSuiteMapsKeyResultSchema,
  GSuiteMapsTestResultSchema,
  InboxTriageListResponseSchema,
  InboxTriageRunSchema,
  InboxTriageScanResponseSchema,
  PeopleListResponseSchema,
  PersonRecordSchema,
  SignalRunSchema,
  SignalRunsListResponseSchema,
  SignalsStatusResponseSchema,
  IntegrationAccountSchema,
  IntegrationsResponseSchema,
  IntegrationTestResultSchema,
  InterestStateResponseSchema,
  OutboundUpdateResponseSchema,
  SignalLinkSessionSchema,
  SiteConfigResponseSchema,
  VaultConfigResponseSchema,
  VaultStatusSchema,
  XDiagnosticsSchema,
  XPullResultSchema,
  type AssistantChannel,
  type AssistantFeed,
  type BlueskyDiagnostics,
  type BlueskyPullResult,
  type CuratedEvent,
  type DoorDashAuthStartResponse,
  type EventRule,
  type EventRuleAction,
  type EventRuleMatchMode,
  type EventRulesReapplySummary,
  type EventStreamCatalog,
  type ExprValidationResult,
  type FleetBusEventsResponse,
  type FleetHooksResponse,
  type FleetStreamConfig,
  type FleetStreamPreview,
  type FleetStreamReplay,
  type FleetStreamResponse,
  type GSuiteFlightsInstallResult,
  type GSuiteMapsKeyResult,
  type GSuiteMapsTestResult,
  type InboxTriageListResponse,
  type InboxTriageRun,
  type InboxTriageScanResponse,
  type PersonRecord,
  type SignalRun,
  type SignalsStatusResponse,
  type IntegrationAccount,
  type IntegrationProvider,
  type IntegrationTestResult,
  type InterestConfig,
  type InterestStateResponse,
  type MediaReview,
  type ObsidianSyncResult,
  type OutboundEventSpec,
  type PosterSearchResponse,
  type SignalLinkSession,
  type SiteConfig,
  type SiteConfigResponse,
  type GMessagesPairSession,
  type VaultConfig,
  type VaultConfigResponse,
  type VaultStatus,
  type XDiagnostics,
  type XPullResult,
  type PublishStatus,
  ReferenceSchema,
  ResumeCompilePreviewSchema,
  ResumeSVGResponseSchema,
  ResumeVersionSchema,
  type Artifact,
  type MasterPortfolio,
  type PostDocument,
  type PublicEvent,
  type Reference,
  type ResumeCompilePreview,
  type ResumeDocument,
  type ResumeSVGResponse,
  type ResumeVersion,
} from "./schema.js";

const AuthMeSchema = z.object({
  authenticated: z.boolean(),
  fleetUrl: z.string().default(""),
  user: z
    .object({
      sub: z.string(),
      email: z.string().optional(),
      name: z.string().optional(),
    })
    .nullable(),
});

export type AuthMeResponse = z.infer<typeof AuthMeSchema>;

const PostsListSchema = z.object({ posts: z.array(PostDocumentSchema) });
const PostSingleSchema = z.object({ post: PostDocumentSchema });

const PortfolioGetSchema = z.object({
  portfolio: MasterPortfolioSchema.nullable(),
  contentHash: z.string().nullable(),
});

const ArtifactsListSchema = z.object({ artifacts: z.array(ArtifactSchema) });
const ArtifactSingleSchema = z.object({ artifact: ArtifactSchema });
const ArtifactDeleteSchema = z.object({ ok: z.boolean(), id: z.string() });

const MediaGCReportSchema = z.object({
  scanned: z.number(),
  orphanCount: z.number(),
  cleanedCount: z.number(),
  dryRun: z.boolean(),
  orphanKeys: z.array(z.string()),
});

const MediaGCResponseSchema = z.object({ report: MediaGCReportSchema });

export type MediaGCReport = z.infer<typeof MediaGCReportSchema>;

const ResumesListSchema = z.object({ resumes: z.array(ResumeVersionSchema) });

const ResumeTailorResultSchema = z.object({
  version: ResumeVersionSchema,
  usedAgent: z.boolean().optional(),
  agentWarning: z.string().optional(),
});

export type ResumeTailorOutcome = z.infer<typeof ResumeTailorResultSchema>;

const ResumeDeleteResultSchema = z.object({
  deleted: z.boolean(),
  id: z.string(),
});

const AssistantChannelsListSchema = z.object({
  channels: z.array(AssistantChannelSchema).default([]),
});

const AssistantCancelSchema = z.object({ ok: z.boolean() });

const AssistantPostAckSchema = z.object({
  message: z.object({
    id: z.number().int(),
    topic_id: z.string().optional(),
  }),
});

const ReferencesListSchema = z.object({ references: z.array(ReferenceSchema) });
const ReferenceSingleSchema = z.object({ reference: ReferenceSchema });
const EventsPreviewSchema = z.object({ events: z.array(PublicEventSchema) });

const PublishResultSchema = z.object({
  uploadedFiles: z.number(),
  invalidated: z.boolean(),
  bundle: z.object({
    exportedPosts: z.number(),
    exportedDocs: z.number(),
    exportedReferences: z.number(),
    exportedEvents: z.number(),
    exportedMedia: z.number().optional(),
  }),
});

export type PublishResult = z.infer<typeof PublishResultSchema>;

export interface PostBadge {
  readonly label: string;
  readonly tone: "green" | "amber" | "slate" | "zinc";
}

export function resolvePostBadge(post: PostDocument): PostBadge {
  if (post.frontmatter.status === "archived") {
    return { label: "Archived", tone: "zinc" };
  }

  if (post.frontmatter.publish && post.frontmatter.status === "published") {
    return post.hasUnpublishedChanges
      ? { label: "Unpublished Changes", tone: "amber" }
      : { label: "Published", tone: "green" };
  }

  return { label: "Draft", tone: "slate" };
}

const ApiErrorBodySchema = z.object({
  error: z.string().optional(),
});

let authExpiredHandler: (() => void) | null = null;

/** Register a callback invoked whenever an authenticated API request receives HTTP 401. */
export function setAuthExpiredHandler(handler: (() => void) | null): void {
  authExpiredHandler = handler;
}

async function readApiErrorDetail(response: Response): Promise<string> {
  try {
    const parsedErr = ApiErrorBodySchema.safeParse(await response.json());

    if (parsedErr.success && parsedErr.data.error !== undefined) {
      return `: ${parsedErr.data.error}`;
    }
  } catch (err) {
    console.debug("Failed to parse API error response", err);
  }

  return "";
}

async function buildHttpError(response: Response, label: string): Promise<Error> {
  if (response.status === 401) {
    authExpiredHandler?.();
  }

  const detail = await readApiErrorDetail(response);

  return new Error(`${label} (${String(response.status)})${detail}`);
}

/** Perform an authenticated JSON request, validating the response body with Zod. */
export async function fetchJson<T>(
  url: string,
  schema: z.ZodType<T>,
  init?: RequestInit,
): Promise<T> {
  const response = await fetch(url, {
    credentials: "include",
    ...init,
  });

  if (!response.ok) {
    throw await buildHttpError(response, `Request ${url} failed`);
  }

  return schema.parse(await response.json());
}

export async function getAuthStatus(): Promise<AuthMeResponse | null> {
  const response = await fetch("/auth/me", { credentials: "include" });

  if (response.status === 401) {
    return null;
  }

  if (!response.ok) {
    throw new Error(`Auth check failed (${String(response.status)})`);
  }

  return AuthMeSchema.parse(await response.json());
}

/** End the current Studio session cookie on the server. */
export async function logout(): Promise<void> {
  const response = await fetch("/auth/logout", {
    method: "POST",
    credentials: "include",
  });

  if (!response.ok) {
    throw await buildHttpError(response, "Logout failed");
  }
}

export async function listPosts(): Promise<PostDocument[]> {
  return (await fetchJson("/api/posts", PostsListSchema)).posts;
}

export async function createPost(input: {
  readonly title: string;
  readonly kind: "article" | "thought";
  readonly bodyMdx: string;
  readonly tags: readonly string[];
  readonly summary?: string | undefined;
}): Promise<PostDocument> {
  return (
    await fetchJson("/api/posts", PostSingleSchema, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(input),
    })
  ).post;
}

export async function updatePost(
  id: string,
  patch: {
    readonly title?: string | undefined;
    readonly summary?: string | undefined;
    readonly tags?: readonly string[] | undefined;
    readonly status?: "draft" | "published" | "archived" | undefined;
    readonly publish?: boolean | undefined;
    readonly giscusEnabled?: boolean | undefined;
    readonly bodyMdx?: string | undefined;
  },
): Promise<PostDocument> {
  return (
    await fetchJson(`/api/posts/${encodeURIComponent(id)}`, PostSingleSchema, {
      method: "PATCH",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(patch),
    })
  ).post;
}

export async function deletePost(id: string): Promise<void> {
  await fetchJson(
    `/api/posts/${encodeURIComponent(id)}`,
    z.object({ deleted: z.boolean(), id: z.string() }),
    { method: "DELETE" },
  );
}

export const SocialMediaSyncReportSchema = z.object({
  checked: z.number().int().min(0),
  enriched: z.number().int().min(0),
  noMedia: z.number().int().min(0),
  failed: z.number().int().min(0),
  postsRepaired: z.number().int().min(0).optional(),
  eventsRepaired: z.number().int().min(0).optional(),
  metaUpdated: z.number().int().min(0).optional(),
});

export type SocialMediaSyncReport = z.infer<typeof SocialMediaSyncReportSchema>;

export async function syncSocialMedia(): Promise<SocialMediaSyncReport> {
  return fetchJson("/api/posts/sync-social-media", SocialMediaSyncReportSchema, {
    method: "POST",
  });
}

export async function syncObsidianVault(options?: {
  readonly retryMissingPosters?: boolean;
}): Promise<ObsidianSyncResult> {
  if (options?.retryMissingPosters === true) {
    return fetchJson("/api/obsidian/sync", ObsidianSyncResultSchema, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ retryMissingPosters: true }),
    });
  }

  return fetchJson("/api/obsidian/sync", ObsidianSyncResultSchema, {
    method: "POST",
  });
}

export async function getPortfolio(): Promise<MasterPortfolio | null> {
  return (await fetchJson("/api/portfolio", PortfolioGetSchema)).portfolio;
}

export async function savePortfolio(portfolio: MasterPortfolio): Promise<void> {
  await fetchJson("/api/portfolio", z.object({ ok: z.boolean() }), {
    method: "PUT",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(portfolio),
  });
}

export const IMAGE_FILE_ACCEPT = "image/*,.heic,.heif,image/heic,image/heif";

export const POSTER_FILE_ACCEPT =
  "image/jpeg,image/png,image/webp,image/gif,image/heic,image/heif,.heic,.heif";

export function isHeicFile(filename: string, mimeType = ""): boolean {
  const lowerName = filename.trim().toLowerCase();

  if (lowerName.endsWith(".heic") || lowerName.endsWith(".heif") || lowerName.endsWith(".hif")) {
    return true;
  }

  const baseMime = mimeType.split(";")[0]?.trim().toLowerCase() ?? "";

  return (
    baseMime === "image/heic" ||
    baseMime === "image/heif" ||
    baseMime === "image/heic-sequence" ||
    baseMime === "image/heif-sequence"
  );
}

export function artifactFileUrl(id: string): string {
  return `/api/artifacts/${encodeURIComponent(id)}/file`;
}

export function deriveImageTitle(filename: string): string {
  const base = filename.split(/[/\\]/).pop() ?? filename;
  const dotIdx = base.lastIndexOf(".");
  const stem = dotIdx >= 0 ? base.slice(0, dotIdx) : base;
  const cleaned = stem.replace(/[_-]+/g, " ").replace(/\s+/g, " ").trim();

  return cleaned.length > 0 ? cleaned : "Untitled Image";
}

export async function listArtifacts(): Promise<Artifact[]> {
  return (await fetchJson("/api/artifacts", ArtifactsListSchema)).artifacts;
}

export async function uploadArtifact(input: {
  readonly title?: string | undefined;
  readonly kind: "image" | "diagram" | "video" | "pdf";
  readonly visibility: "private" | "public";
  readonly gallery?: boolean | undefined;
  readonly caption?: string | undefined;
  readonly alt?: string | undefined;
  readonly file: File;
}): Promise<Artifact> {
  const form = new FormData();
  const title = input.title?.trim() ?? "";

  if (title.length > 0) {
    form.set("title", title);
  }

  if (input.caption !== undefined && input.caption.trim().length > 0) {
    form.set("caption", input.caption.trim());
  }

  if (input.alt !== undefined && input.alt.trim().length > 0) {
    form.set("alt", input.alt.trim());
  }

  form.set("kind", input.kind);
  form.set("visibility", input.visibility);
  form.set("gallery", input.gallery === true ? "true" : "false");
  form.set("file", input.file);

  const response = await fetch("/api/artifacts", {
    method: "POST",
    credentials: "include",
    body: form,
  });

  if (!response.ok) {
    throw await buildHttpError(response, "Artifact upload failed");
  }

  return ArtifactSingleSchema.parse(await response.json()).artifact;
}

export async function updateArtifact(
  id: string,
  patch: {
    readonly title?: string | undefined;
    readonly caption?: string | undefined;
    readonly alt?: string | undefined;
    readonly visibility?: "private" | "public" | undefined;
    readonly gallery?: boolean | undefined;
  },
): Promise<Artifact> {
  return (
    await fetchJson(`/api/artifacts/${encodeURIComponent(id)}`, ArtifactSingleSchema, {
      method: "PATCH",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(patch),
    })
  ).artifact;
}

export async function deleteArtifact(id: string): Promise<void> {
  await fetchJson(`/api/artifacts/${encodeURIComponent(id)}`, ArtifactDeleteSchema, {
    method: "DELETE",
  });
}

export async function runMediaGC(dryRun: boolean): Promise<MediaGCReport> {
  return (
    await fetchJson("/api/artifacts/gc", MediaGCResponseSchema, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ dryRun }),
    })
  ).report;
}

export async function listResumes(): Promise<ResumeVersion[]> {
  return (await fetchJson("/api/resumes", ResumesListSchema)).resumes;
}

export async function createResumeVariant(input: {
  readonly name?: string | undefined;
  readonly targetCompany?: string | undefined;
  readonly roleTitle?: string | undefined;
  readonly visibility?: "private" | "public" | undefined;
  readonly isPublicDefault?: boolean | undefined;
  readonly document?: ResumeDocument | undefined;
  readonly includePhone?: boolean | undefined;
  readonly includePrivate?: boolean | undefined;
  readonly includeSummary?: boolean | undefined;
  readonly density?: string | undefined;
  readonly fitMode?: string | undefined;
}): Promise<ResumeVersion> {
  return (
    await fetchJson("/api/resumes", ResumeTailorResultSchema, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(input),
    })
  ).version;
}

export async function compileResumePreview(
  document: ResumeDocument,
): Promise<ResumeCompilePreview> {
  return fetchJson("/api/resumes/compile", ResumeCompilePreviewSchema, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ document }),
  });
}

export async function fetchResumeSVG(id: string): Promise<ResumeSVGResponse> {
  return fetchJson(`/api/resumes/${encodeURIComponent(id)}/svg`, ResumeSVGResponseSchema);
}

export async function tailorResume(input: {
  readonly name?: string | undefined;
  readonly jdText?: string | undefined;
  readonly company?: string | undefined;
  readonly roleTitle?: string | undefined;
  readonly prompt?: string | undefined;
  readonly visibility?: "private" | "public" | undefined;
  readonly densityHint?: string | undefined;
  readonly document?: ResumeDocument | undefined;
  readonly useAgent?: boolean | undefined;
  readonly isPublicDefault: boolean;
}): Promise<ResumeTailorOutcome> {
  return fetchJson("/api/resumes/tailor", ResumeTailorResultSchema, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(input),
  });
}

export async function updateResumeVariant(
  id: string,
  patch: {
    readonly name?: string | undefined;
    readonly targetCompany?: string | undefined;
    readonly roleTitle?: string | undefined;
    readonly jdText?: string | undefined;
    readonly prompt?: string | undefined;
    readonly tailoringNotes?: string | undefined;
    readonly visibility?: "private" | "public" | undefined;
    readonly isPublicDefault?: boolean | undefined;
    readonly document?: ResumeDocument | undefined;
    readonly syncFromPortfolio?: boolean | undefined;
    readonly includePhone?: boolean | undefined;
    readonly useAgent?: boolean | undefined;
  },
): Promise<ResumeTailorOutcome> {
  return fetchJson(`/api/resumes/${encodeURIComponent(id)}`, ResumeTailorResultSchema, {
    method: "PUT",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(patch),
  });
}

export async function deleteResumeVariant(id: string): Promise<void> {
  await fetchJson(`/api/resumes/${encodeURIComponent(id)}`, ResumeDeleteResultSchema, {
    method: "DELETE",
  });
}

export async function listAssistantChannels(): Promise<AssistantChannel[]> {
  return (await fetchJson("/api/assistant/channels", AssistantChannelsListSchema)).channels;
}

export async function getAssistantMessages(channel: string, limit = 50): Promise<AssistantFeed> {
  const params = new URLSearchParams();
  params.set("channel", channel);
  params.set("limit", String(limit));

  return fetchJson(`/api/assistant/messages?${params.toString()}`, AssistantFeedSchema);
}

export interface AssistantSendContext {
  readonly plugin: "big-boi";
  readonly view: string;
  readonly title: string;
  readonly url: string;
  readonly entity_id?: string | undefined;
  readonly summary?: string | undefined;
}

export async function sendAssistantMessage(input: {
  readonly channel: string;
  readonly content: string;
  readonly forceNewTopic?: boolean | undefined;
  readonly clientContext?: AssistantSendContext | undefined;
}): Promise<{ readonly id: number; readonly topicId: string }> {
  const res = await fetchJson("/api/assistant/messages", AssistantPostAckSchema, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({
      channel: input.channel,
      content: input.content,
      force_new_topic: input.forceNewTopic,
      client_context: input.clientContext,
    }),
  });

  return {
    id: res.message.id,
    topicId: res.message.topic_id ?? "",
  };
}

export async function cancelAssistantRun(channel: string): Promise<void> {
  await fetchJson(
    `/api/assistant/channels/${encodeURIComponent(channel)}/cancel`,
    AssistantCancelSchema,
    {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ clear_queued: true }),
    },
  );
}

export async function listReferences(): Promise<Reference[]> {
  return (await fetchJson("/api/references", ReferencesListSchema)).references;
}

export async function createReference(input: {
  readonly url?: string | undefined;
  readonly title?: string | undefined;
  readonly note?: string | undefined;
  readonly tags: readonly string[];
  readonly visibility: "private" | "public";
}): Promise<Reference> {
  return (
    await fetchJson("/api/references", ReferenceSingleSchema, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(input),
    })
  ).reference;
}

const EnrichReferenceResultSchema = z.object({
  reference: ReferenceSchema,
  updated: z.boolean().default(false),
});

const EnrichBatchResultSchema = z.object({
  processed: z.number().default(0),
  updated: z.number().default(0),
  skipped: z.number().default(0),
  failed: z.number().default(0),
});

export type EnrichBatchResult = z.infer<typeof EnrichBatchResultSchema>;

export async function patchReference(
  id: string,
  patch: {
    readonly title?: string | undefined;
    readonly note?: string | undefined;
    readonly tags?: readonly string[] | undefined;
    readonly readState?: "unread" | "reading" | "archived" | undefined;
    readonly visibility?: "private" | "public" | undefined;
  },
): Promise<Reference> {
  return (
    await fetchJson(`/api/references/${encodeURIComponent(id)}`, ReferenceSingleSchema, {
      method: "PATCH",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(patch),
    })
  ).reference;
}

export async function deleteReference(id: string): Promise<void> {
  await fetchJson(`/api/references/${encodeURIComponent(id)}`, ArtifactDeleteSchema, {
    method: "DELETE",
  });
}

export async function enrichReference(
  id: string,
): Promise<{ readonly reference: Reference; readonly updated: boolean }> {
  return fetchJson(
    `/api/references/${encodeURIComponent(id)}/enrich`,
    EnrichReferenceResultSchema,
    {
      method: "POST",
    },
  );
}

export async function enrichUntaggedReferences(): Promise<EnrichBatchResult> {
  return fetchJson("/api/references/enrich-untagged", EnrichBatchResultSchema, {
    method: "POST",
  });
}

export async function listPublicEventsPreview(): Promise<PublicEvent[]> {
  return (await fetchJson("/api/events/public-preview", EventsPreviewSchema)).events;
}

const CuratedEventsListSchema = z.object({ events: z.array(CuratedEventSchema) });

const CuratedEventPatchResultSchema = z.object({
  event: CuratedEventSchema,
  livePublished: z.boolean().default(false),
});

const EventRulesListSchema = z.object({ rules: z.array(EventRuleSchema) });

const EventRuleSingleSchema = z.object({
  rule: EventRuleSchema,
  reapply: EventRulesReapplySummarySchema.optional(),
  events: z.array(CuratedEventSchema).optional(),
  rules: z.array(EventRuleSchema).optional(),
  publicEvents: z.array(PublicEventSchema).optional(),
});

const DeleteAckSchema = z.object({
  deleted: z.boolean(),
  id: z.string(),
  reapply: EventRulesReapplySummarySchema.optional(),
  events: z.array(CuratedEventSchema).optional(),
  rules: z.array(EventRuleSchema).optional(),
  publicEvents: z.array(PublicEventSchema).optional(),
});

export interface PatchEventPayload {
  readonly public?: boolean | undefined;
  readonly title?: string | undefined;
  readonly summary?: string | undefined;
  readonly kind?: string | undefined;
  readonly tags?: readonly string[] | undefined;
  readonly ruleAction?: string | undefined;
}

export interface UpsertEventRulePayload {
  readonly id?: string | undefined;
  readonly name: string;
  readonly enabled: boolean;
  readonly priority?: number | undefined;
  readonly matchMode?: EventRuleMatchMode | undefined;
  readonly typePattern?: string | undefined;
  readonly source?: string | undefined;
  readonly repo?: string | undefined;
  readonly titlePattern?: string | undefined;
  readonly allowPrivate?: boolean | undefined;
  readonly action: EventRuleAction;
  readonly publicKind?: string | undefined;
  readonly promoteToThought?: boolean | undefined;
  readonly tags?: readonly string[] | undefined;
}

export interface MutateEventRuleResult {
  readonly rule: EventRule;
  readonly reapply?: EventRulesReapplySummary | undefined;
  readonly events?: readonly CuratedEvent[] | undefined;
  readonly rules?: readonly EventRule[] | undefined;
  readonly publicEvents?: readonly PublicEvent[] | undefined;
}

export interface DeleteEventRuleResult {
  readonly deleted: boolean;
  readonly id: string;
  readonly reapply?: EventRulesReapplySummary | undefined;
  readonly events?: readonly CuratedEvent[] | undefined;
  readonly rules?: readonly EventRule[] | undefined;
  readonly publicEvents?: readonly PublicEvent[] | undefined;
}

export async function listCuratedEvents(publicFilter?: boolean): Promise<CuratedEvent[]> {
  const qs = publicFilter === undefined ? "" : `?public=${publicFilter ? "true" : "false"}`;

  return (await fetchJson(`/api/events${qs}`, CuratedEventsListSchema)).events;
}

export async function patchCuratedEvent(
  id: string,
  patch: PatchEventPayload,
): Promise<{ readonly event: CuratedEvent; readonly livePublished: boolean }> {
  return fetchJson(`/api/events/${encodeURIComponent(id)}`, CuratedEventPatchResultSchema, {
    method: "PATCH",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(patch),
  });
}

export async function deleteCuratedEvent(id: string): Promise<void> {
  await fetchJson(`/api/events/${encodeURIComponent(id)}`, DeleteAckSchema, {
    method: "DELETE",
  });
}

const PromoteThoughtResultSchema = z.object({
  post: PostDocumentSchema,
  event: CuratedEventSchema,
});

export async function promoteEventToThought(
  id: string,
): Promise<{ readonly post: PostDocument; readonly event: CuratedEvent }> {
  return fetchJson(
    `/api/events/${encodeURIComponent(id)}/promote-thought`,
    PromoteThoughtResultSchema,
    {
      method: "POST",
    },
  );
}

export async function getBlueskyStatus(): Promise<BlueskyDiagnostics> {
  return fetchJson("/api/events/bluesky/status", BlueskyDiagnosticsSchema);
}

export async function triggerBlueskyPull(): Promise<BlueskyPullResult> {
  return fetchJson("/api/events/bluesky/pull", BlueskyPullResultSchema, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({}),
  });
}

export async function getXStatus(): Promise<XDiagnostics> {
  return fetchJson("/api/events/x/status", XDiagnosticsSchema);
}

export async function triggerXPull(): Promise<XPullResult> {
  return fetchJson("/api/events/x/pull", XPullResultSchema, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({}),
  });
}

export async function disconnectXOAuth(): Promise<{ readonly ok: boolean }> {
  return fetchJson("/api/events/x/oauth/disconnect", z.object({ ok: z.boolean() }), {
    method: "POST",
  });
}

export async function getFleetEventStream(): Promise<FleetStreamResponse> {
  return fetchJson("/api/event-stream", FleetStreamResponseSchema);
}

export async function saveFleetEventStream(
  config: FleetStreamConfig,
  replay = true,
): Promise<FleetStreamResponse> {
  const qs = replay ? "?replay=true" : "";

  return fetchJson(`/api/event-stream${qs}`, FleetStreamResponseSchema, {
    method: "PUT",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(config),
  });
}

export async function resetFleetEventStream(replay = true): Promise<FleetStreamResponse> {
  const qs = replay ? "?replay=true" : "";

  return fetchJson(`/api/event-stream${qs}`, FleetStreamResponseSchema, {
    method: "DELETE",
  });
}

export async function previewFleetEventStream(
  config: FleetStreamConfig,
): Promise<FleetStreamPreview> {
  return fetchJson("/api/event-stream/preview", FleetStreamPreviewSchema, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(config),
  });
}

export async function replayFleetEventStream(): Promise<FleetStreamReplay> {
  return fetchJson("/api/event-stream/replay", FleetStreamReplaySchema, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({}),
  });
}

export async function validateStreamExpr(
  expr: string,
  until?: string,
): Promise<ExprValidationResult> {
  return fetchJson("/api/event-stream/validate", ExprValidationResultSchema, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ expr, until: until ?? "" }),
  });
}

export async function getEventStreamCatalog(): Promise<EventStreamCatalog> {
  return fetchJson("/api/event-stream/catalog", EventStreamCatalogSchema);
}

export async function updateOutboundEvents(
  enabled: Record<string, boolean>,
): Promise<OutboundEventSpec[]> {
  return (
    await fetchJson("/api/event-stream/outbound", OutboundUpdateResponseSchema, {
      method: "PUT",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ enabled }),
    })
  ).outbound;
}

export async function getFleetBusEvents(opts?: {
  readonly limit?: number;
  readonly type?: string;
}): Promise<FleetBusEventsResponse> {
  const params = new URLSearchParams();

  if (opts?.limit !== undefined) {
    params.set("limit", String(opts.limit));
  }

  if (opts?.type !== undefined && opts.type.trim().length > 0) {
    params.set("type", opts.type.trim());
  }

  const qs = params.toString();

  return fetchJson(
    qs.length > 0 ? `/api/event-stream/fleet-events?${qs}` : "/api/event-stream/fleet-events",
    FleetBusEventsResponseSchema,
  );
}

const MediaReviewsResponseSchema = z.object({ media: z.array(MediaReviewSchema) });
const MediaReviewSingleSchema = z.object({ media: MediaReviewSchema });

export async function listMediaReviews(): Promise<MediaReview[]> {
  return (await fetchJson("/api/media", MediaReviewsResponseSchema)).media;
}

export async function updateMediaReview(
  id: string,
  patch: {
    readonly title?: string | undefined;
    readonly body?: string | undefined;
    readonly rating?: string | undefined;
    readonly consumed?: boolean | undefined;
    readonly started?: boolean | undefined;
    readonly ended?: boolean | undefined;
    readonly priority?: number | undefined;
    readonly posterUrl?: string | undefined;
  },
): Promise<MediaReview> {
  return (
    await fetchJson(`/api/media/${encodeURIComponent(id)}`, MediaReviewSingleSchema, {
      method: "PATCH",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(patch),
    })
  ).media;
}

export async function refreshMediaPoster(id: string): Promise<MediaReview> {
  return (
    await fetchJson(
      `/api/media/${encodeURIComponent(id)}/refresh-poster`,
      MediaReviewSingleSchema,
      {
        method: "POST",
      },
    )
  ).media;
}

export async function searchMediaPosters(
  query: string,
  mediaType?: string,
  limit?: number,
): Promise<PosterSearchResponse> {
  const params = new URLSearchParams({ q: query });

  if (mediaType !== undefined && mediaType.trim().length > 0) {
    params.set("mediaType", mediaType.trim());
  }

  if (limit !== undefined) {
    params.set("limit", String(limit));
  }

  return fetchJson(`/api/media/poster-search?${params.toString()}`, PosterSearchResponseSchema);
}

export async function applyMediaPosterUrl(id: string, imageUrl: string): Promise<MediaReview> {
  return (
    await fetchJson(`/api/media/${encodeURIComponent(id)}/poster`, MediaReviewSingleSchema, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ imageUrl }),
    })
  ).media;
}

export async function uploadMediaPoster(id: string, file: File): Promise<MediaReview> {
  const form = new FormData();
  form.set("file", file);

  return (
    await fetchJson(`/api/media/${encodeURIComponent(id)}/poster`, MediaReviewSingleSchema, {
      method: "POST",
      body: form,
    })
  ).media;
}

export async function listEventRules(): Promise<EventRule[]> {
  return (await fetchJson("/api/event-rules", EventRulesListSchema)).rules;
}

export async function createEventRule(
  input: UpsertEventRulePayload,
  reapply = false,
): Promise<MutateEventRuleResult> {
  const qs = reapply ? "?reapply=true" : "";

  return fetchJson(`/api/event-rules${qs}`, EventRuleSingleSchema, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(input),
  });
}

export async function updateEventRule(
  id: string,
  patch: Partial<UpsertEventRulePayload>,
  reapply = false,
): Promise<MutateEventRuleResult> {
  const qs = reapply ? "?reapply=true" : "";

  return fetchJson(`/api/event-rules/${encodeURIComponent(id)}${qs}`, EventRuleSingleSchema, {
    method: "PATCH",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(patch),
  });
}

export async function deleteEventRule(id: string, reapply = false): Promise<DeleteEventRuleResult> {
  const qs = reapply ? "?reapply=true" : "";

  return fetchJson(`/api/event-rules/${encodeURIComponent(id)}${qs}`, DeleteAckSchema, {
    method: "DELETE",
  });
}

export async function reapplyEventRules(): Promise<EventRulesReapplySummary> {
  return fetchJson("/api/event-rules/reapply", EventRulesReapplySummarySchema, {
    method: "POST",
  });
}

export async function getPublishStatus(): Promise<PublishStatus> {
  return fetchJson("/api/publish/status", PublishStatusSchema);
}

export async function publishSiteNow(): Promise<PublishResult> {
  return fetchJson("/api/publish", PublishResultSchema, { method: "POST" });
}

export async function getInterestState(): Promise<InterestStateResponse> {
  return fetchJson("/api/interest", InterestStateResponseSchema);
}

export async function updateInterestConfig(config: InterestConfig): Promise<InterestStateResponse> {
  return fetchJson("/api/interest/config", InterestStateResponseSchema, {
    method: "PUT",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(config),
  });
}

export interface CreateFeedSourceInput {
  readonly name: string;
  readonly url: string;
  readonly tags: readonly string[];
}

export async function createFeedSource(input: CreateFeedSourceInput): Promise<void> {
  await fetchJson("/api/interest/sources", z.looseObject({}), {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(input),
  });
}

export interface PatchFeedSourceInput {
  readonly name?: string;
  readonly url?: string;
  readonly enabled?: boolean;
  readonly tags?: readonly string[];
}

export async function patchFeedSource(id: string, patch: PatchFeedSourceInput): Promise<void> {
  await fetchJson(`/api/interest/sources/${encodeURIComponent(id)}`, z.looseObject({}), {
    method: "PATCH",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(patch),
  });
}

export async function deleteFeedSource(id: string): Promise<void> {
  await fetchJson(`/api/interest/sources/${encodeURIComponent(id)}`, z.looseObject({}), {
    method: "DELETE",
  });
}

export async function refreshInterestStream(sourceId?: string): Promise<InterestStateResponse> {
  const res = await fetchJson(
    "/api/interest/refresh",
    z.object({ state: InterestStateResponseSchema }),
    {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(sourceId !== undefined ? { sourceId } : {}),
    },
  );

  return res.state;
}

export interface PatchFeedItemInput {
  readonly muted?: boolean;
  readonly read?: boolean;
}

export async function patchFeedItem(id: string, patch: PatchFeedItemInput): Promise<void> {
  await fetchJson(`/api/interest/items/${encodeURIComponent(id)}`, z.looseObject({}), {
    method: "PATCH",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(patch),
  });
}

export async function getVaultConfig(): Promise<VaultConfigResponse> {
  return fetchJson("/api/config/vault", VaultConfigResponseSchema);
}

export async function updateVaultConfig(config: VaultConfig): Promise<VaultConfigResponse> {
  return fetchJson("/api/config/vault", VaultConfigResponseSchema, {
    method: "PUT",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(config),
  });
}

export async function getSiteConfig(): Promise<SiteConfigResponse> {
  return fetchJson("/api/config/site", SiteConfigResponseSchema);
}

export async function updateSiteConfig(config: SiteConfig): Promise<SiteConfigResponse> {
  return fetchJson("/api/config/site", SiteConfigResponseSchema, {
    method: "PUT",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(config),
  });
}

export async function getVaultStatus(): Promise<VaultStatus> {
  return fetchJson("/api/vault/status", VaultStatusSchema);
}

export async function resyncVault(): Promise<VaultStatus> {
  return fetchJson("/api/vault/resync", VaultStatusSchema, { method: "POST" });
}

export async function restartVaultSync(): Promise<VaultStatus> {
  return fetchJson("/api/vault/sync/restart", VaultStatusSchema, { method: "POST" });
}

export async function listInboxTriage(status = ""): Promise<InboxTriageListResponse> {
  const qs = status.length > 0 && status !== "all" ? `?status=${encodeURIComponent(status)}` : "";

  return fetchJson(`/api/vault/inbox/triage${qs}`, InboxTriageListResponseSchema);
}

export async function scanVaultInbox(): Promise<InboxTriageScanResponse> {
  return fetchJson("/api/vault/inbox/scan", InboxTriageScanResponseSchema, { method: "POST" });
}

export async function applyInboxTriage(id: string): Promise<InboxTriageRun> {
  return fetchJson(
    `/api/vault/inbox/triage/${encodeURIComponent(id)}/apply`,
    InboxTriageRunSchema,
    {
      method: "POST",
    },
  );
}

export async function undoInboxTriage(id: string): Promise<InboxTriageRun> {
  return fetchJson(`/api/vault/inbox/triage/${encodeURIComponent(id)}/undo`, InboxTriageRunSchema, {
    method: "POST",
  });
}

export async function escalateInboxTriage(id: string, reason = ""): Promise<InboxTriageRun> {
  return fetchJson(
    `/api/vault/inbox/triage/${encodeURIComponent(id)}/escalate`,
    InboxTriageRunSchema,
    {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ reason }),
    },
  );
}

export async function dismissInboxTriage(id: string): Promise<InboxTriageRun> {
  return fetchJson(
    `/api/vault/inbox/triage/${encodeURIComponent(id)}/dismiss`,
    InboxTriageRunSchema,
    {
      method: "POST",
    },
  );
}

export async function retryInboxTriage(id: string): Promise<InboxTriageRun> {
  return fetchJson(
    `/api/vault/inbox/triage/${encodeURIComponent(id)}/retry`,
    InboxTriageRunSchema,
    {
      method: "POST",
    },
  );
}

export async function getVaultSignalsStatus(): Promise<SignalsStatusResponse> {
  return fetchJson("/api/vault/signals/status", SignalsStatusResponseSchema);
}

export async function listVaultSignalRuns(status = ""): Promise<SignalRun[]> {
  const qs = status.length > 0 && status !== "all" ? `?status=${encodeURIComponent(status)}` : "";
  const res = await fetchJson(`/api/vault/signals/runs${qs}`, SignalRunsListResponseSchema);

  return res.runs;
}

export async function flushVaultSignals(): Promise<SignalRun[]> {
  const res = await fetchJson(
    "/api/vault/signals/flush",
    z.object({
      runs: z
        .array(SignalRunSchema)
        .nullish()
        .transform((val) => val ?? []),
    }),
    { method: "POST" },
  );

  return res.runs;
}

export async function undoVaultSignalRun(id: string): Promise<SignalRun> {
  return fetchJson(`/api/vault/signals/runs/${encodeURIComponent(id)}/undo`, SignalRunSchema, {
    method: "POST",
  });
}

export async function listVaultPeople(query = ""): Promise<PersonRecord[]> {
  const qs = query.length > 0 ? `?q=${encodeURIComponent(query)}` : "";
  const res = await fetchJson(`/api/vault/people${qs}`, PeopleListResponseSchema);

  return res.people;
}

export async function mergeVaultPeople(keepId: string, mergeId: string): Promise<PersonRecord> {
  return fetchJson("/api/vault/people/merge", PersonRecordSchema, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ keepId, mergeId }),
  });
}

export async function muteVaultPerson(id: string, muted: boolean): Promise<PersonRecord> {
  return fetchJson(`/api/vault/people/${encodeURIComponent(id)}/mute`, PersonRecordSchema, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ muted }),
  });
}

export interface UpsertIntegrationAccountInput {
  readonly id: string;
  readonly label?: string | undefined;
  readonly email?: string | undefined;
  readonly username?: string | undefined;
  readonly enabled?: boolean | undefined;
  readonly default?: boolean | undefined;
  readonly apiKey?: string | undefined;
  readonly webhookSecret?: string | undefined;
  readonly metadata?:
    | {
        readonly api_base_url?: string;
        readonly mcp_url?: string;
        readonly db_path?: string;
        readonly ignore_self?: string;
        readonly account?: string;
        readonly rpc_url?: string;
      }
    | undefined;
}

export interface PatchIntegrationAccountInput {
  readonly label?: string | undefined;
  readonly email?: string | undefined;
  readonly username?: string | undefined;
  readonly enabled?: boolean | undefined;
  readonly default?: boolean | undefined;
  readonly apiKey?: string | undefined;
  readonly webhookSecret?: string | undefined;
}

export async function getIntegrations(baseUrl = ""): Promise<IntegrationProvider[]> {
  const res = await fetchJson(`${baseUrl}/api/integrations`, IntegrationsResponseSchema);

  return res.providers;
}

export async function getFleetHooks(baseUrl = ""): Promise<FleetHooksResponse> {
  return fetchJson(`${baseUrl}/api/fleet-hooks`, FleetHooksResponseSchema);
}

export async function upsertIntegrationAccount(
  provider: string,
  input: UpsertIntegrationAccountInput,
  baseUrl = "",
): Promise<IntegrationAccount> {
  const res = await fetchJson(
    `${baseUrl}/api/integrations/${encodeURIComponent(provider)}/accounts`,
    z.object({ account: IntegrationAccountSchema }),
    {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(input),
    },
  );

  return res.account;
}

export async function patchIntegrationAccount(
  provider: string,
  accountId: string,
  patch: PatchIntegrationAccountInput,
  baseUrl = "",
): Promise<IntegrationAccount> {
  const res = await fetchJson(
    `${baseUrl}/api/integrations/${encodeURIComponent(provider)}/accounts/${encodeURIComponent(accountId)}`,
    z.object({ account: IntegrationAccountSchema }),
    {
      method: "PATCH",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(patch),
    },
  );

  return res.account;
}

export async function deleteIntegrationAccount(
  provider: string,
  accountId: string,
  baseUrl = "",
): Promise<void> {
  await fetchJson(
    `${baseUrl}/api/integrations/${encodeURIComponent(provider)}/accounts/${encodeURIComponent(accountId)}`,
    z.looseObject({}),
    { method: "DELETE" },
  );
}

export async function testIntegrationAccount(
  provider: string,
  accountId: string,
  baseUrl = "",
): Promise<IntegrationTestResult> {
  return fetchJson(
    `${baseUrl}/api/integrations/${encodeURIComponent(provider)}/accounts/${encodeURIComponent(accountId)}/test`,
    IntegrationTestResultSchema,
    { method: "POST" },
  );
}

function buildProviderOAuthStartUrl(provider: string, accountId?: string, label?: string): string {
  const params = new URLSearchParams();

  if (accountId && accountId.trim().length > 0) {
    params.set("accountId", accountId.trim());
  }

  if (label && label.trim().length > 0) {
    params.set("label", label.trim());
  }

  const qs = params.toString();
  const base = `/api/integrations/${provider}/oauth/start`;

  return qs.length > 0 ? `${base}?${qs}` : base;
}

export function buildGSuiteOAuthStartUrl(accountId?: string, label?: string): string {
  return buildProviderOAuthStartUrl("gsuite", accountId, label);
}

export function buildGitHubOAuthStartUrl(accountId?: string, label?: string): string {
  return buildProviderOAuthStartUrl("github", accountId, label);
}

export interface StartDoorDashAuthInput {
  readonly accountId?: string | undefined;
  readonly label?: string | undefined;
}

export interface FinishDoorDashAuthInput {
  readonly accountId?: string | undefined;
  readonly label?: string | undefined;
  readonly callbackUrl: string;
}

export async function startDoorDashCLISignIn(
  input: StartDoorDashAuthInput,
  baseUrl = "",
): Promise<DoorDashAuthStartResponse> {
  return fetchJson(
    `${baseUrl}/api/integrations/doordash/auth/start`,
    DoorDashAuthStartResponseSchema,
    {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(input),
    },
  );
}

export async function finishDoorDashCLISignIn(
  input: FinishDoorDashAuthInput,
  baseUrl = "",
): Promise<IntegrationAccount> {
  const res = await fetchJson(
    `${baseUrl}/api/integrations/doordash/auth/finish`,
    z.object({ account: IntegrationAccountSchema }),
    {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(input),
    },
  );

  return res.account;
}

export interface StartSignalLinkInput {
  readonly deviceName?: string | undefined;
  readonly accountId?: string | undefined;
  readonly label?: string | undefined;
}

export async function startSignalDeviceLink(
  input: StartSignalLinkInput,
  baseUrl = "",
): Promise<SignalLinkSession> {
  const res = await fetchJson(
    `${baseUrl}/api/integrations/signal/link/start`,
    z.object({ session: SignalLinkSessionSchema }),
    {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(input),
    },
  );

  return res.session;
}

export async function getSignalDeviceLinkStatus(
  id: string,
  baseUrl = "",
): Promise<SignalLinkSession> {
  const res = await fetchJson(
    `${baseUrl}/api/integrations/signal/link/${encodeURIComponent(id)}`,
    z.object({ session: SignalLinkSessionSchema }),
  );

  return res.session;
}

export async function cancelSignalDeviceLink(id: string, baseUrl = ""): Promise<SignalLinkSession> {
  const res = await fetchJson(
    `${baseUrl}/api/integrations/signal/link/${encodeURIComponent(id)}/cancel`,
    z.object({ session: SignalLinkSessionSchema }),
    { method: "POST" },
  );

  return res.session;
}

export interface StartGMessagesPairInput {
  readonly accountId?: string | undefined;
  readonly label?: string | undefined;
  readonly cookiesInput?: string | undefined;
  readonly cookies?: Record<string, string> | undefined;
}

export async function startGMessagesPair(
  input: StartGMessagesPairInput,
  baseUrl = "",
): Promise<GMessagesPairSession> {
  const res = await fetchJson(
    `${baseUrl}/api/integrations/gmessages/pair/start`,
    z.object({ session: GMessagesPairSessionSchema }),
    {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(input),
    },
  );

  return res.session;
}

export async function getGMessagesPairStatus(
  id: string,
  baseUrl = "",
): Promise<GMessagesPairSession> {
  const res = await fetchJson(
    `${baseUrl}/api/integrations/gmessages/pair/${encodeURIComponent(id)}`,
    z.object({ session: GMessagesPairSessionSchema }),
  );

  return res.session;
}

export async function cancelGMessagesPair(id: string, baseUrl = ""): Promise<GMessagesPairSession> {
  const res = await fetchJson(
    `${baseUrl}/api/integrations/gmessages/pair/${encodeURIComponent(id)}/cancel`,
    z.object({ session: GMessagesPairSessionSchema }),
    { method: "POST" },
  );

  return res.session;
}

export async function setGSuiteMapsKey(apiKey: string, baseUrl = ""): Promise<GSuiteMapsKeyResult> {
  return fetchJson(`${baseUrl}/api/integrations/gsuite/maps-key`, GSuiteMapsKeyResultSchema, {
    method: "PUT",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ apiKey }),
  });
}

export async function testGSuiteMaps(baseUrl = ""): Promise<GSuiteMapsTestResult> {
  return fetchJson(`${baseUrl}/api/integrations/gsuite/maps/test`, GSuiteMapsTestResultSchema, {
    method: "POST",
  });
}

export async function installGSuiteFlightsRuntime(
  baseUrl = "",
): Promise<GSuiteFlightsInstallResult> {
  return fetchJson(
    `${baseUrl}/api/integrations/gsuite/flights/install`,
    GSuiteFlightsInstallResultSchema,
    {
      method: "POST",
    },
  );
}
