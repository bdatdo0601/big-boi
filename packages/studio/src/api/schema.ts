import { z } from "zod";

export const VisibilitySchema = z.enum(["private", "public"]);
export const ArtifactKindSchema = z.enum(["image", "diagram", "video", "pdf", "link"]);

export const ArtifactSchema = z.object({
  id: z.string().min(1),
  assetKey: z.string().min(1),
  kind: ArtifactKindSchema,
  title: z.string().min(1),
  caption: z.string().optional(),
  alt: z.string().optional(),
  url: z.string().optional(),
  mimeType: z.string().optional(),
  storageKey: z.string().optional(),
  width: z.number().int().positive().optional(),
  height: z.number().int().positive().optional(),
  visibility: VisibilitySchema,
  gallery: z.boolean().optional(),
  createdAt: z.string().min(1),
});

export type Artifact = z.infer<typeof ArtifactSchema>;

export const EvidenceItemSchema = z.object({
  id: z.string().min(1),
  summary: z.string().min(1),
  metrics: z.string().optional(),
  sourceNotePath: z.string().optional(),
  tags: z.array(z.string()).default([]),
  date: z.string().optional(),
});

export const PostFrontmatterSchema = z.object({
  id: z.string().min(1),
  title: z.string().min(1),
  slug: z.string().min(1),
  kind: z.enum(["article", "thought"]),
  source: z.enum([
    "obsidian",
    "studio",
    "bluesky",
    "linkedin",
    "instagram",
    "x",
    "notion",
    "github",
    "manual",
  ]),
  status: z.enum(["draft", "published", "archived"]),
  publish: z.boolean().default(false),
  summary: z.string().optional(),
  tags: z.array(z.string()).default([]),
  coverAssetKey: z.string().optional(),
  mediaAssetKeys: z.array(z.string()).default([]),
  embedStatus: z.string().optional(),
  externalUrl: z.string().optional(),
  publishedAt: z.string().optional(),
  updatedAt: z.string().min(1),
  giscusEnabled: z.boolean().default(true),
  sourceEventId: z.string().optional(),
});

export const PostDocumentSchema = z.object({
  frontmatter: PostFrontmatterSchema,
  bodyMdx: z.string(),
  sourceFilePath: z.string().optional(),
  contentHash: z.string().min(1),
  hasUnpublishedChanges: z.boolean().default(false),
});

export type PostDocument = z.infer<typeof PostDocumentSchema>;

export const MasterPortfolioSchema = z.object({
  schemaVersion: z.literal("2.0.0").default("2.0.0"),
  updatedAt: z.string().min(1),
  basic: z.object({
    name: z.string().min(1),
    label: z.string().min(1),
    picture: z.string().optional(),
    pictureAssetKey: z.string().optional(),
    email: z.string().min(1),
    phone: z.string().default(""),
    website: z.string().min(1),
    summary: z.string(),
    location: z.object({
      address: z.string().default(""),
      postalCode: z.string().default(""),
      city: z.string(),
      countryCode: z.string(),
      region: z.string(),
    }),
    profiles: z.array(
      z.object({
        network: z.string().min(1),
        username: z.string().min(1),
        url: z.string().min(1),
      }),
    ),
  }),
  work: z.array(
    z.object({
      id: z.string().min(1),
      company: z.string().min(1),
      iconAssetKey: z.string().optional(),
      position: z.string().min(1),
      website: z.string().optional(),
      startDate: z.string().min(1),
      endDate: z.string().min(1),
      summary: z.string(),
      highlights: z.array(z.string()),
      artifacts: z.array(ArtifactSchema).default([]),
      evidence: z.array(EvidenceItemSchema).default([]),
      tags: z.array(z.string()).default([]),
      visibility: VisibilitySchema.default("public"),
    }),
  ),
  volunteer: z.array(
    z.object({
      id: z.string().min(1),
      organization: z.string().min(1),
      position: z.string().min(1),
      website: z.string().optional(),
      startDate: z.string().min(1),
      endDate: z.string().min(1),
      summary: z.string(),
      highlights: z.array(z.string()),
      visibility: VisibilitySchema.default("public"),
    }),
  ),
  education: z.array(
    z.object({
      id: z.string().min(1),
      institution: z.string().min(1),
      area: z.string().min(1),
      studyType: z.string().min(1),
      startDate: z.string().min(1),
      endDate: z.string().min(1),
      gpa: z.string(),
      minors: z.array(z.string()).default([]),
      courses: z.array(z.string()),
      visibility: VisibilitySchema.default("public"),
    }),
  ),
  awards: z.array(
    z.object({
      id: z.string().min(1),
      title: z.string().min(1),
      entity: z.string().min(1),
      year: z.string().min(1),
      snippet: z.string(),
      artifacts: z.array(ArtifactSchema).default([]),
      visibility: VisibilitySchema.default("public"),
    }),
  ),
  publications: z.array(
    z.object({
      id: z.string().min(1),
      name: z.string().min(1),
      publisher: z.string().optional(),
      releaseDate: z.string().optional(),
      website: z.string().optional(),
      summary: z.string().optional(),
      visibility: VisibilitySchema.default("public"),
    }),
  ),
  skills: z.array(
    z.object({
      id: z.string().min(1),
      name: z.string().min(1),
      level: z.string().min(1),
      keywords: z.array(z.string()),
      visibility: VisibilitySchema.default("public"),
    }),
  ),
  languages: z.array(
    z.object({
      id: z.string().min(1),
      language: z.string().min(1),
      fluency: z.string().min(1),
      visibility: VisibilitySchema.default("public"),
    }),
  ),
  projects: z.array(
    z.object({
      id: z.string().min(1),
      name: z.string().min(1),
      description: z.string().min(1),
      highlights: z.array(z.string()).default([]),
      keywords: z.array(z.string()).default([]),
      startDate: z.string().min(1),
      endDate: z.string().min(1),
      url: z.string().optional(),
      roles: z.array(z.string()).default([]),
      entity: z.string().optional(),
      type: z.string().optional(),
      artifacts: z.array(ArtifactSchema).default([]),
      evidence: z.array(EvidenceItemSchema).default([]),
      featured: z.boolean().default(false),
      visibility: VisibilitySchema.default("public"),
    }),
  ),
  interests: z.array(
    z.object({
      id: z.string().min(1),
      name: z.string().min(1),
      keywords: z.array(z.string()),
      visibility: VisibilitySchema.default("public"),
    }),
  ),
  references: z.array(
    z.object({
      id: z.string().min(1),
      name: z.string().min(1),
      reference: z.string().min(1),
      title: z.string().optional(),
      company: z.string().optional(),
      visibility: VisibilitySchema.default("public"),
    }),
  ),
  custom: z.object({
    affiliations: z.array(
      z.object({
        title: z.string().min(1),
        entity: z.string().min(1),
        year: z.string().min(1),
      }),
    ),
    bio: z.array(z.string()),
    keywordTags: z.array(z.string()),
    contacts: z.array(
      z.object({
        key: z.string().min(1),
        icon: z.object({ type: z.string().min(1), value: z.string().min(1) }),
        value: z.string().min(1),
        link: z.string().min(1),
      }),
    ),
  }),
  faq: z
    .array(
      z.object({
        id: z.string().min(1),
        category: z.string().min(1),
        question: z.string().min(1),
        answer: z.string().min(1),
        visibility: VisibilitySchema.default("public"),
      }),
    )
    .default([]),
  artifacts: z.array(ArtifactSchema).default([]),
});

export type MasterPortfolio = z.infer<typeof MasterPortfolioSchema>;

export const ResumeOverridesSchema = z.object({
  label: z.string().optional(),
  summary: z.string().optional(),
  workOrder: z.array(z.string()).optional(),
  workHighlights: z.record(z.string(), z.array(z.string())).optional(),
  projectOrder: z.array(z.string()).optional(),
  projectHighlights: z.record(z.string(), z.array(z.string())).optional(),
  skillOrder: z.array(z.string()).optional(),
});

export type ResumeOverrides = z.infer<typeof ResumeOverridesSchema>;

export const ResumeVersionSchema = z.object({
  id: z.string().min(1),
  slug: z.string().min(1),
  name: z.string().default(""),
  targetCompany: z.string().optional(),
  roleTitle: z.string().optional(),
  jdText: z.string().optional(),
  prompt: z.string().optional(),
  tailoringNotes: z.string().optional(),
  isPublicDefault: z.boolean().default(false),
  overrides: ResumeOverridesSchema.optional(),
  hiddenIds: z.array(z.string()).optional(),
  densityHint: z.string().optional(),
  basePortfolioHash: z.string().default("base"),
  resume: z.record(z.string(), z.any()),
  pdfAssetKey: z.string().optional(),
  pageCount: z.number().int().positive(),
  createdAt: z.string().min(1),
  updatedAt: z.string().min(1),
});

export type ResumeVersion = z.infer<typeof ResumeVersionSchema>;

export const ReferenceSchema = z.object({
  id: z.string().min(1),
  url: z.string().optional(),
  title: z.string().min(1),
  description: z.string().optional(),
  note: z.string().optional(),
  imageUrl: z.string().optional(),
  mediaAssetKeys: z.array(z.string()).default([]),
  tags: z.array(z.string()).default([]),
  category: z.string().optional(),
  source: z.string(),
  readState: z.enum(["unread", "reading", "archived"]).default("unread"),
  visibility: VisibilitySchema.default("private"),
  createdAt: z.string().min(1),
  updatedAt: z.string().min(1),
});

export type Reference = z.infer<typeof ReferenceSchema>;

export const PublicEventSchema = z.object({
  id: z.string().min(1),
  type: z.string().min(1),
  displayLabel: z.string().optional(),
  source: z.string().min(1),
  displaySource: z.string().optional(),
  title: z.string().min(1),
  summary: z.string().optional(),
  url: z.string().optional(),
  tags: z.array(z.string()).default([]),
  timestamp: z.string().min(1),
});

export type PublicEvent = z.infer<typeof PublicEventSchema>;

export const EventRuleActionSchema = z.enum(["auto_public", "private_review", "ignore"]);

export type EventRuleAction = z.infer<typeof EventRuleActionSchema>;

export const EventRuleMatchModeSchema = z.enum(["glob", "regex"]);

export type EventRuleMatchMode = z.infer<typeof EventRuleMatchModeSchema>;

export const CuratedEventSchema = z.object({
  id: z.string().min(1),
  kind: z.string().min(1),
  rawType: z.string().optional(),
  source: z.string().min(1),
  repo: z.string().optional(),
  repoPrivate: z.boolean().optional(),
  actor: z.string().optional(),
  subject: z.string().optional(),
  title: z.string().min(1),
  summary: z.string().optional(),
  url: z.string().optional(),
  tags: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  public: z.boolean(),
  ruleAction: z.string().optional(),
  ruleId: z.string().optional(),
  fleetEventId: z.number().optional(),
  promotedPostId: z.string().optional(),
  timestamp: z.string().min(1),
});

export type CuratedEvent = z.infer<typeof CuratedEventSchema>;

export const EventRuleSchema = z.object({
  id: z.string().min(1),
  name: z.string().min(1),
  enabled: z.boolean(),
  priority: z.number().optional(),
  matchMode: EventRuleMatchModeSchema.optional(),
  typePattern: z.string().optional(),
  source: z.string().optional(),
  repo: z.string().optional(),
  titlePattern: z.string().optional(),
  allowPrivate: z.boolean().optional(),
  action: EventRuleActionSchema,
  publicKind: z.string().optional(),
  promoteToThought: z.boolean().optional(),
  tags: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  createdAt: z.string().optional(),
  updatedAt: z.string().optional(),
});

export type EventRule = z.infer<typeof EventRuleSchema>;

export const EventRulesReapplySummarySchema = z.object({
  evaluated: z.number(),
  promoted: z.number(),
  demoted: z.number(),
  deleted: z.number(),
  unchanged: z.number(),
  thoughtsPromoted: z.number().optional(),
  events: z.array(CuratedEventSchema).optional(),
  rules: z.array(EventRuleSchema).optional(),
  publicEvents: z.array(PublicEventSchema).optional(),
});

export type EventRulesReapplySummary = z.infer<typeof EventRulesReapplySummarySchema>;

export const MediaStatusSchema = z.enum(["queued", "started", "consumed"]);

export type MediaStatus = z.infer<typeof MediaStatusSchema>;

export const AssistantChannelSchema = z.object({
  id: z.string().min(1),
  title: z.string().default(""),
  description: z.string().default(""),
  model: z.string().default(""),
  attention_count: z.number().optional(),
});

export type AssistantChannel = z.infer<typeof AssistantChannelSchema>;

export const AssistantMessageSchema = z.object({
  id: z.number().int(),
  channel_id: z.string().default(""),
  topic_id: z.string().optional(),
  role: z.string().min(1),
  content: z.string().default(""),
  model: z.string().optional(),
  created_at: z.string().optional(),
});

export type AssistantMessage = z.infer<typeof AssistantMessageSchema>;

export const AssistantActiveRunSchema = z.object({
  event_id: z.number().int(),
  channel_id: z.string().default(""),
  topic_id: z.string().optional(),
  phase: z.string().optional(),
  tool_name: z.string().optional(),
  round: z.number().int().optional(),
  max_rounds: z.number().int().optional(),
});

export type AssistantActiveRun = z.infer<typeof AssistantActiveRunSchema>;

export const AssistantFeedSchema = z.object({
  channel: z.string().default("general"),
  topic_id: z.string().optional(),
  messages: z.array(AssistantMessageSchema).default([]),
  active_run: AssistantActiveRunSchema.nullable().optional(),
  active_runs: z.array(AssistantActiveRunSchema).default([]),
  queued_count: z.number().int().default(0),
});

export type AssistantFeed = z.infer<typeof AssistantFeedSchema>;

export const MediaReviewSchema = z.object({
  id: z.string().min(1),
  slug: z.string().min(1),
  title: z.string().min(1),
  mediaType: z.string().min(1),
  tags: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  genres: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  ended: z.boolean().default(false),
  rating: z.string().optional(),
  ratingValue: z.number().optional(),
  priority: z.number().int().optional(),
  addedDate: z.string().optional(),
  consumed: z.boolean().default(false),
  started: z.boolean().default(false),
  status: MediaStatusSchema,
  body: z.string().optional(),
  posterUrl: z.string().optional(),
  posterAssetKey: z.string().optional(),
  posterStatus: z.enum(["", "found", "not_found", "manual"]).optional(),
  sourceFilePath: z.string().optional(),
  contentHash: z.string().optional(),
  updatedAt: z.string().min(1),
});

export type MediaReview = z.infer<typeof MediaReviewSchema>;

export const ObsidianSyncResultSchema = z.object({
  drafts: z.object({
    synced: z.number(),
    deleted: z.number(),
    skipped: z.number(),
  }),
  media: z.object({
    synced: z.number(),
    deleted: z.number(),
    skipped: z.number(),
    postersLoaded: z.number(),
  }),
  docsSynced: z.number(),
  attachmentsSynced: z.number(),
});

export type ObsidianSyncResult = z.infer<typeof ObsidianSyncResultSchema>;

export const PublishStatusSchema = z.object({
  enabled: z.boolean(),
  state: z.enum(["idle", "scheduled", "publishing", "error"]),
  debounceMs: z.number(),
  scheduledAt: z.string().optional(),
  pendingReasons: z.array(z.string()).optional(),
  lastPublishedAt: z.string().optional(),
  lastTrigger: z.string().optional(),
  lastUploadedFiles: z.number().default(0),
  lastInvalidated: z.boolean().default(false),
  lastError: z.string().optional(),
});

export type PublishStatus = z.infer<typeof PublishStatusSchema>;
