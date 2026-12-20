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

export const SocialLinkCardSchema = z.object({
  url: z.string().min(1),
  title: z.string().optional(),
  description: z.string().optional(),
  domain: z.string().optional(),
  imageUrl: z.string().optional(),
});

export type SocialLinkCard = z.infer<typeof SocialLinkCardSchema>;

export const SocialQuoteSchema = z.object({
  authorName: z.string().optional(),
  authorHandle: z.string().optional(),
  text: z.string().optional(),
  url: z.string().optional(),
  createdAt: z.string().optional(),
});

export type SocialQuote = z.infer<typeof SocialQuoteSchema>;

export const SocialMetaSchema = z.object({
  authorName: z.string().optional(),
  authorHandle: z.string().optional(),
  authorAvatarUrl: z.string().optional(),
  verified: z.boolean().optional(),
  likes: z.number().int().min(0).optional(),
  reposts: z.number().int().min(0).optional(),
  replies: z.number().int().min(0).optional(),
  quotes: z.number().int().min(0).optional(),
  bookmarks: z.number().int().min(0).optional(),
  views: z.number().int().min(0).optional(),
  language: z.string().optional(),
  edited: z.boolean().optional(),
  mediaAlts: z.array(z.string()).optional(),
  linkCard: SocialLinkCardSchema.optional(),
  quote: SocialQuoteSchema.optional(),
  syncedAt: z.string().optional(),
});

export type SocialMeta = z.infer<typeof SocialMetaSchema>;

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
  socialMeta: SocialMetaSchema.optional(),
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

export const ResumeLinkKindSchema = z.enum([
  "email",
  "github",
  "linkedin",
  "website",
  "phone",
  "location",
  "link",
]);

export type ResumeLinkKind = z.infer<typeof ResumeLinkKindSchema>;

export const ResumeLinkSchema = z.object({
  kind: ResumeLinkKindSchema.default("link"),
  label: z.string().default(""),
  url: z.string().optional(),
});

export type ResumeLink = z.infer<typeof ResumeLinkSchema>;

export const ResumeHeaderSchema = z.object({
  name: z.string().default(""),
  label: z.string().optional(),
  email: z.string().optional(),
  phone: z.string().optional(),
  location: z.string().optional(),
  links: z.array(ResumeLinkSchema).default([]),
});

export type ResumeHeader = z.infer<typeof ResumeHeaderSchema>;

export const ResumeDensitySchema = z.enum(["auto", "comfortable", "balanced", "compact", "tight"]);

export type ResumeDensity = z.infer<typeof ResumeDensitySchema>;

export const ResumeFitModeSchema = z.enum(["auto_density", "strict"]);

export type ResumeFitMode = z.infer<typeof ResumeFitModeSchema>;

export const ResumeLayoutSchema = z.object({
  paper: z.enum(["us-letter"]).default("us-letter"),
  density: ResumeDensitySchema.default("auto"),
  fitMode: ResumeFitModeSchema.default("auto_density"),
  showHeaderIcons: z.boolean().default(true),
});

export type ResumeLayout = z.infer<typeof ResumeLayoutSchema>;

export const ResumeKeyValueItemSchema = z.object({
  id: z.string().optional(),
  sourceRef: z.string().optional(),
  label: z.string().default(""),
  values: z.array(z.string()).default([]),
});

export type ResumeKeyValueItem = z.infer<typeof ResumeKeyValueItemSchema>;

export const ResumeEntryItemSchema = z.object({
  id: z.string().optional(),
  sourceRef: z.string().optional(),
  title: z.string().default(""),
  subtitle: z.string().optional(),
  location: z.string().optional(),
  dateRange: z.string().optional(),
  url: z.string().optional(),
  summary: z.string().optional(),
  bullets: z.array(z.string()).default([]),
});

export type ResumeEntryItem = z.infer<typeof ResumeEntryItemSchema>;

export const ResumeEducationItemSchema = z.object({
  id: z.string().optional(),
  sourceRef: z.string().optional(),
  institution: z.string().default(""),
  studyType: z.string().optional(),
  area: z.string().optional(),
  dateRange: z.string().optional(),
  gpa: z.string().optional(),
  minors: z.array(z.string()).default([]),
  courses: z.array(z.string()).default([]),
});

export type ResumeEducationItem = z.infer<typeof ResumeEducationItemSchema>;

export const ResumeCompactItemSchema = z.object({
  id: z.string().optional(),
  sourceRef: z.string().optional(),
  title: z.string().default(""),
  entity: z.string().optional(),
  date: z.string().optional(),
  detail: z.string().optional(),
});

export type ResumeCompactItem = z.infer<typeof ResumeCompactItemSchema>;

export const ResumeSectionKindSchema = z.enum([
  "text",
  "key_value",
  "entries",
  "education",
  "compact_list",
]);

export type ResumeSectionKind = z.infer<typeof ResumeSectionKindSchema>;

export const ResumeSectionSchema = z.object({
  id: z.string().min(1),
  kind: ResumeSectionKindSchema,
  title: z.string().default(""),
  visible: z.boolean().default(true),
  body: z.string().optional(),
  keyValues: z.array(ResumeKeyValueItemSchema).optional(),
  entries: z.array(ResumeEntryItemSchema).optional(),
  education: z.array(ResumeEducationItemSchema).optional(),
  compactItems: z.array(ResumeCompactItemSchema).optional(),
});

export type ResumeSection = z.infer<typeof ResumeSectionSchema>;

export const ResumeDocumentSchema = z.object({
  schemaVersion: z.string().default("1.0.0"),
  header: ResumeHeaderSchema,
  layout: ResumeLayoutSchema.default({
    paper: "us-letter",
    density: "auto",
    fitMode: "auto_density",
    showHeaderIcons: true,
  }),
  sections: z.array(ResumeSectionSchema).default([]),
});

export type ResumeDocument = z.infer<typeof ResumeDocumentSchema>;

export const ResumeSectionMetricSchema = z.object({
  id: z.string(),
  title: z.string(),
  heightPt: z.number(),
  startPage: z.number().int(),
  endPage: z.number().int(),
});

export type ResumeSectionMetric = z.infer<typeof ResumeSectionMetricSchema>;

export const ResumeRenderMetaSchema = z.object({
  pdfAssetKey: z.string().optional(),
  pageCount: z.number().int().positive().default(1),
  fitsOnePage: z.boolean().default(true),
  fillPercent: z.number().default(0),
  overflowPt: z.number().default(0),
  resolvedDensity: z.string().optional(),
  sectionHeights: z.array(ResumeSectionMetricSchema).default([]),
  documentHash: z.string().optional(),
  renderedAt: z.string().optional(),
});

export type ResumeRenderMeta = z.infer<typeof ResumeRenderMetaSchema>;

export const ResumeCompilePreviewSchema = z.object({
  render: ResumeRenderMetaSchema,
  svgPages: z.array(z.string()).default([]),
});

export type ResumeCompilePreview = z.infer<typeof ResumeCompilePreviewSchema>;

export const ResumeSVGResponseSchema = z.object({
  pages: z.array(z.string()).default([]),
  render: ResumeRenderMetaSchema,
});

export type ResumeSVGResponse = z.infer<typeof ResumeSVGResponseSchema>;

export const ResumeVersionSchema = z.object({
  id: z.string().min(1),
  slug: z.string().min(1),
  name: z.string().default(""),
  targetCompany: z.string().optional(),
  roleTitle: z.string().optional(),
  jdText: z.string().optional(),
  prompt: z.string().optional(),
  tailoringNotes: z.string().optional(),
  visibility: VisibilitySchema.default("private"),
  isPublicDefault: z.boolean().default(false),
  document: ResumeDocumentSchema,
  render: ResumeRenderMetaSchema.optional(),
  basePortfolioHash: z.string().default("base"),
  pdfAssetKey: z.string().optional(),
  pageCount: z.number().int().positive().default(1),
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
  faviconUrl: z.string().optional(),
  siteName: z.string().optional(),
  contentKind: z.string().optional(),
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
  bullets: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? undefined),
  count: z.number().optional(),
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
  displayLabel: z.string().optional(),
  displaySource: z.string().optional(),
  source: z.string().min(1),
  repo: z.string().optional(),
  repoPrivate: z.boolean().optional(),
  actor: z.string().optional(),
  subject: z.string().optional(),
  title: z.string().min(1),
  summary: z.string().optional(),
  bullets: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? undefined),
  count: z.number().optional(),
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

export const BlueskyPullStatusSchema = z.object({
  name: z.string(),
  kind: z.string().optional(),
  interval_minutes: z.number().optional(),
  last_sync_at: z.string().optional(),
  last_item_count: z.number().optional(),
  cursor: z.string().optional(),
  last_error: z.string().optional(),
});

export type BlueskyPullStatus = z.infer<typeof BlueskyPullStatusSchema>;

export const BlueskyDiagnosticsSchema = z.object({
  handle: z.string().default(""),
  handleSource: z.string().default(""),
  fleetAvailable: z.boolean().default(false),
  pullStatus: BlueskyPullStatusSchema.optional(),
  fleetError: z.string().optional(),
});

export type BlueskyDiagnostics = z.infer<typeof BlueskyDiagnosticsSchema>;

export const BlueskyPullResultSchema = z.object({
  handle: z.string().default(""),
  handleSource: z.string().default(""),
  directCount: z.number().optional(),
  directError: z.string().optional(),
  sampleTitles: z.array(z.string()).optional(),
  fleetTriggered: z.boolean().default(false),
  fleetError: z.string().optional(),
});

export type BlueskyPullResult = z.infer<typeof BlueskyPullResultSchema>;

export const XDiagnosticsSchema = z.object({
  handle: z.string().default(""),
  handleSource: z.string().default(""),
  userId: z.string().default(""),
  authMode: z.string().default(""),
  oauthConfigured: z.boolean().default(false),
  oauthConnected: z.boolean().default(false),
  tokenExpiresAt: z.string().optional(),
  redirectUri: z.string().optional(),
  fleetAvailable: z.boolean().default(false),
  pullStatus: BlueskyPullStatusSchema.optional(),
  fleetError: z.string().optional(),
});

export type XDiagnostics = z.infer<typeof XDiagnosticsSchema>;

export const XPullResultSchema = z.object({
  handle: z.string().default(""),
  handleSource: z.string().default(""),
  userId: z.string().default(""),
  authMode: z.string().default(""),
  directCount: z.number().optional(),
  directError: z.string().optional(),
  sampleTitles: z.array(z.string()).optional(),
  fleetTriggered: z.boolean().default(false),
  fleetError: z.string().optional(),
});

export type XPullResult = z.infer<typeof XPullResultSchema>;

export const FleetStreamRuleSchema = z.object({
  id: z.string(),
  name: z.string(),
  enabled: z.boolean().optional().default(true),
  priority: z.number().optional().default(0),
  action: z.enum(["allow", "mute"]),
  expr: z.string(),
  allow_private: z.boolean().optional().default(false),
  public_kind: z.string().optional(),
  label: z.string().optional(),
  source: z.string().optional(),
  title: z.string().optional(),
  summary: z.string().optional(),
  aggregate: z.boolean().optional().default(false),
  group_by: z.string().optional(),
  tags: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? undefined),
});

export type FleetStreamRule = z.infer<typeof FleetStreamRuleSchema>;

export const FleetStreamMuteSchema = z.object({
  id: z.string(),
  name: z.string().optional(),
  expr: z.string(),
  until: z.string().optional(),
  reason: z.string().optional(),
  created_at: z.string().optional(),
});

export type FleetStreamMute = z.infer<typeof FleetStreamMuteSchema>;

export const FleetStreamAggregateSchema = z.object({
  window_seconds: z.number().default(300),
  max_bullets: z.number().optional().default(5),
});

export const FleetStreamConfigSchema = z.object({
  exclude_private: z.boolean().optional().default(true),
  sources: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? undefined),
  rules: z
    .array(FleetStreamRuleSchema)
    .nullish()
    .transform((val) => val ?? []),
  mutes: z
    .array(FleetStreamMuteSchema)
    .nullish()
    .transform((val) => val ?? []),
  aggregate: FleetStreamAggregateSchema.optional(),
});

export type FleetStreamConfig = z.infer<typeof FleetStreamConfigSchema>;

export const FleetStreamObservedCategorySchema = z.object({
  source: z.string(),
  type: z.string(),
  count: z.number(),
  latest_at: z.string().optional(),
});

export type FleetStreamObservedCategory = z.infer<typeof FleetStreamObservedCategorySchema>;

export const FleetStreamItemSchema = z.object({
  id: z.string(),
  kind: z.string(),
  rawType: z.string().optional(),
  displayLabel: z.string().optional(),
  displaySource: z.string().optional(),
  source: z.string(),
  repo: z.string().optional(),
  title: z.string(),
  summary: z.string().optional(),
  bullets: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? undefined),
  url: z.string().optional(),
  ruleId: z.string().optional(),
  count: z.number().optional(),
  timestamp: z.string(),
});

export type FleetStreamItem = z.infer<typeof FleetStreamItemSchema>;

export const FleetStreamPreviewSchema = z.object({
  evaluated: z.number(),
  projected: z.number(),
  items: z
    .array(FleetStreamItemSchema)
    .nullish()
    .transform((val) => val ?? []),
});

export type FleetStreamPreview = z.infer<typeof FleetStreamPreviewSchema>;

export const FleetStreamReplaySchema = z.object({
  evaluated: z.number(),
  projected: z.number(),
  upserted: z.number(),
  deleted: z.number(),
  items: z
    .array(FleetStreamItemSchema)
    .nullish()
    .transform((val) => val ?? []),
});

export type FleetStreamReplay = z.infer<typeof FleetStreamReplaySchema>;

export const FleetStreamResponseSchema = z.object({
  available: z.boolean(),
  reason: z.string().optional(),
  plugin: z.string().optional(),
  config: FleetStreamConfigSchema.optional(),
  has_override: z.boolean().optional(),
  observed_categories: z
    .array(FleetStreamObservedCategorySchema)
    .nullish()
    .transform((val) => val ?? undefined),
  items: z
    .array(FleetStreamItemSchema)
    .nullish()
    .transform((val) => val ?? undefined),
  replay: FleetStreamReplaySchema.optional(),
});

export type FleetStreamResponse = z.infer<typeof FleetStreamResponseSchema>;

export const ExprValidationResultSchema = z.object({
  valid: z.boolean(),
  error: z.string().optional(),
  hint: z.string().optional(),
});

export type ExprValidationResult = z.infer<typeof ExprValidationResultSchema>;

export const OutboundEventSpecSchema = z.object({
  type: z.string(),
  label: z.string(),
  description: z.string(),
  transport: z.enum(["push", "pull", "sse"]),
  enabled: z.boolean(),
});

export type OutboundEventSpec = z.infer<typeof OutboundEventSpecSchema>;

export const KnownStreamEventTypeSchema = z.object({
  type: z.string(),
  group: z.string(),
  label: z.string(),
  description: z.string(),
  defaultPublicKind: z.string(),
  defaultDisplayLabel: z.string(),
  defaultDisplaySource: z.string(),
  defaultExpr: z.string(),
  supportsAutoThought: z.boolean().optional(),
});

export type KnownStreamEventType = z.infer<typeof KnownStreamEventTypeSchema>;

export const EventStreamCatalogSchema = z.object({
  outbound: z
    .array(OutboundEventSpecSchema)
    .nullish()
    .transform((val) => val ?? []),
  knownTypes: z
    .array(KnownStreamEventTypeSchema)
    .nullish()
    .transform((val) => val ?? []),
  subscribes: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
});

export type EventStreamCatalog = z.infer<typeof EventStreamCatalogSchema>;

export const OutboundUpdateResponseSchema = z.object({
  outbound: z
    .array(OutboundEventSpecSchema)
    .nullish()
    .transform((val) => val ?? []),
});

export const FleetBusEventSchema = z.object({
  schema_version: z.string().optional(),
  id: z.number(),
  type: z.string(),
  kind: z.string().optional(),
  severity: z.string().optional().default("info"),
  source: z.string(),
  actor: z.string().optional(),
  subject: z.string().optional(),
  channel_hint: z.string().optional(),
  dedupe_key: z.string().optional(),
  title: z.string().optional(),
  summary: z.string().optional(),
  tags: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? undefined),
  visibility: z.string().optional(),
  occurred_at: z.string().optional(),
  trust: z
    .object({
      verdict: z.string(),
      source: z.string(),
    })
    .nullish()
    .transform((val) => val ?? undefined),
  entity: z
    .record(z.string(), z.unknown())
    .nullish()
    .transform((val) => val ?? undefined),
  decision: z
    .object({
      stage: z.string(),
      outcome: z.string(),
      actor_type: z.string(),
      actor_id: z.string().optional(),
      reason: z.string().optional(),
    })
    .nullish()
    .transform((val) => val ?? undefined),
  payload: z
    .object({
      url: z.string().optional().catch(undefined),
      html_url: z.string().optional().catch(undefined),
      repo_private: z.boolean().optional().catch(undefined),
      visibility: z.string().optional().catch(undefined),
    })
    .catchall(z.unknown())
    .nullish()
    .transform((val) => val ?? undefined),
  created_at: z.string(),
});

export type FleetBusEvent = z.infer<typeof FleetBusEventSchema>;

export const FleetBusEventsResponseSchema = z.object({
  available: z.boolean(),
  reason: z.string().optional(),
  events: z
    .array(FleetBusEventSchema)
    .nullish()
    .transform((val) => val ?? []),
  has_more: z.boolean().optional().default(false),
});

export type FleetBusEventsResponse = z.infer<typeof FleetBusEventsResponseSchema>;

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
  run_id: z.string().optional(),
  event_id: z.number().int().default(0),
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
  active_runs: z
    .array(AssistantActiveRunSchema)
    .nullish()
    .transform((val) => val ?? []),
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

export const PosterOptionSchema = z.object({
  title: z.string().min(1),
  subtitle: z.string().optional(),
  year: z.string().optional(),
  mediaType: z.string().optional(),
  source: z.string().min(1),
  imageUrl: z.string().min(1),
  thumbUrl: z.string().optional(),
});

export type PosterOption = z.infer<typeof PosterOptionSchema>;

export const PosterSearchResponseSchema = z.object({
  query: z.string(),
  mediaType: z.string(),
  options: z.array(PosterOptionSchema),
});

export type PosterSearchResponse = z.infer<typeof PosterSearchResponseSchema>;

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

export const InterestConfigSchema = z.object({
  id: z.string().min(1),
  title: z.string().min(1),
  description: z.string().optional().default(""),
  visibility: z.enum(["private", "public"]).catch("private"),
  maxItems: z.number().int().min(10).max(200),
  pollIntervalMinutes: z.number().int().min(5).max(1440),
  includeStoredEvents: z.boolean().default(true),
  includeFleetBusEvents: z.boolean().default(false),
  eventTypes: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  eventSources: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  includePosts: z.boolean().default(false),
  includeReferences: z.boolean().default(false),
  updatedAt: z.string().min(1),
});

export type InterestConfig = z.infer<typeof InterestConfigSchema>;

export const FeedSourceSchema = z.object({
  id: z.string().min(1),
  name: z.string().min(1),
  url: z.string().min(1),
  enabled: z.boolean(),
  tags: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  etag: z.string().optional(),
  lastModified: z.string().optional(),
  lastFetchedAt: z.string().optional(),
  lastItemCount: z.number().int().optional(),
  lastError: z.string().optional(),
  createdAt: z.string().min(1),
  updatedAt: z.string().min(1),
});

export type FeedSource = z.infer<typeof FeedSourceSchema>;

export const FeedItemSchema = z.object({
  id: z.string().min(1),
  sourceId: z.string().min(1),
  sourceName: z.string().min(1),
  guid: z.string().min(1),
  title: z.string().min(1),
  url: z.string().optional(),
  summary: z.string().optional(),
  author: z.string().optional(),
  tags: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  publishedAt: z.string().min(1),
  fetchedAt: z.string().min(1),
  muted: z.boolean(),
  read: z.boolean(),
});

export type FeedItem = z.infer<typeof FeedItemSchema>;

export const MergedFeedItemSchema = z.object({
  id: z.string().min(1),
  guid: z.string().min(1),
  origin: z.string().min(1),
  kind: z.string().min(1),
  sourceId: z.string().optional(),
  sourceName: z.string().min(1),
  title: z.string().min(1),
  url: z.string().optional(),
  summary: z.string().optional(),
  author: z.string().optional(),
  tags: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  publishedAt: z.string().min(1),
  read: z.boolean().optional().default(false),
  muted: z.boolean().optional().default(false),
});

export type MergedFeedItem = z.infer<typeof MergedFeedItemSchema>;

export const InterestStateResponseSchema = z.object({
  config: InterestConfigSchema,
  sources: z
    .array(FeedSourceSchema)
    .nullish()
    .transform((val) => val ?? []),
  items: z
    .array(FeedItemSchema)
    .nullish()
    .transform((val) => val ?? []),
  mergedItems: z
    .array(MergedFeedItemSchema)
    .nullish()
    .transform((val) => val ?? []),
  feedUrls: z
    .object({
      publicRss: z.string().default("/interest/rss.xml"),
      publicJson: z.string().default("/interest/feed.json"),
      publicPage: z.string().default("/interest/"),
    })
    .default({
      publicRss: "/interest/rss.xml",
      publicJson: "/interest/feed.json",
      publicPage: "/interest/",
    }),
});

export type InterestStateResponse = z.infer<typeof InterestStateResponseSchema>;

export const ObsidianSyncConfigSchema = z.object({
  enabled: z.boolean().default(false),
  obBin: z.string().optional(),
});

export type ObsidianSyncConfig = z.infer<typeof ObsidianSyncConfigSchema>;

export const InboxRouteModeSchema = z.enum(["", "suggest", "auto"]);

export type InboxRouteMode = z.infer<typeof InboxRouteModeSchema>;

export const InboxRouteConfigSchema = z.object({
  enabled: z.boolean().optional().default(true),
  mode: InboxRouteModeSchema.catch("").optional().default(""),
  target: z.string().optional().default(""),
  promptHint: z.string().optional().default(""),
});

export type InboxRouteConfig = z.infer<typeof InboxRouteConfigSchema>;

export const InboxCustomRouteConfigSchema = z.object({
  id: z.string().optional().default(""),
  name: z.string().optional().default(""),
  enabled: z.boolean().optional().default(true),
  mode: InboxRouteModeSchema.catch("").optional().default(""),
  target: z.string().optional().default(""),
  description: z.string().optional().default(""),
  promptHint: z.string().optional().default(""),
});

export type InboxCustomRouteConfig = z.infer<typeof InboxCustomRouteConfigSchema>;

export const InboxRoutesConfigSchema = z.object({
  media: InboxRouteConfigSchema.optional().default({
    enabled: true,
    mode: "",
    target: "Hall of Media/items",
    promptHint: "",
  }),
  budget: InboxRouteConfigSchema.optional().default({
    enabled: true,
    mode: "",
    target: "Budgeting/items",
    promptHint: "",
  }),
  todo: InboxRouteConfigSchema.optional().default({
    enabled: true,
    mode: "",
    target: "Lists/Todos.md",
    promptHint: "",
  }),
  grocery: InboxRouteConfigSchema.optional().default({
    enabled: true,
    mode: "",
    target: "Lists/Groceries.md",
    promptHint: "",
  }),
  blogDraft: InboxRouteConfigSchema.optional().default({
    enabled: true,
    mode: "",
    target: "Drafts",
    promptHint: "",
  }),
  reference: InboxRouteConfigSchema.optional().default({
    enabled: true,
    mode: "",
    target: "",
    promptHint: "",
  }),
  note: InboxRouteConfigSchema.optional().default({
    enabled: true,
    mode: "",
    target: "Personal/Notes",
    promptHint: "",
  }),
});

export type InboxRoutesConfig = z.infer<typeof InboxRoutesConfigSchema>;

export const InboxTriageConfigSchema = z.object({
  enabled: z.boolean().default(false),
  inboxSubpath: z.string().optional().default("Inbox"),
  debounceSeconds: z.number().int().min(2).max(600).optional().default(20),
  audioGraceSeconds: z.number().int().min(5).max(600).optional().default(45),
  emptyUntitledDeleteMinutes: z.number().int().min(0).max(1440).optional().default(10),
  defaultMode: z.enum(["suggest", "auto"]).optional().default("suggest"),
  jevModel: z.string().optional().default(""),
  extractModel: z.string().optional().default(""),
  confidenceThreshold: z.number().min(0.1).max(0.99).optional().default(0.75),
  customInstructions: z.string().optional().default(""),
  routes: InboxRoutesConfigSchema.optional().default({
    media: { enabled: true, mode: "", target: "Hall of Media/items", promptHint: "" },
    budget: { enabled: true, mode: "", target: "Budgeting/items", promptHint: "" },
    todo: { enabled: true, mode: "", target: "Lists/Todos.md", promptHint: "" },
    grocery: { enabled: true, mode: "", target: "Lists/Groceries.md", promptHint: "" },
    blogDraft: { enabled: true, mode: "", target: "Drafts", promptHint: "" },
    reference: { enabled: true, mode: "", target: "", promptHint: "" },
    note: { enabled: true, mode: "", target: "Personal/Notes", promptHint: "" },
  }),
  customRoutes: z
    .array(InboxCustomRouteConfigSchema)
    .nullish()
    .transform((val) => val ?? []),
});

export type InboxTriageConfig = z.infer<typeof InboxTriageConfigSchema>;

export const InboxTriageRunSchema = z.object({
  id: z.string(),
  sourcePath: z.string(),
  sourceSha256: z.string(),
  status: z.string(),
  route: z.string().optional().default(""),
  actionMode: z.string().optional().default(""),
  confidence: z.number().optional().default(0),
  reason: z.string().optional().default(""),
  jevJson: z.string().optional().default(""),
  extractedJson: z.string().optional().default(""),
  targetPath: z.string().optional().default(""),
  targetMode: z.string().optional().default(""),
  previewContent: z.string().optional().default(""),
  archivePath: z.string().optional().default(""),
  errorText: z.string().optional().default(""),
  createdAt: z.string(),
  updatedAt: z.string(),
});

export type InboxTriageRun = z.infer<typeof InboxTriageRunSchema>;

export const InboxTriageListResponseSchema = z.object({
  runs: z
    .array(InboxTriageRunSchema)
    .nullish()
    .transform((val) => val ?? []),
  queuedCount: z.number().int().min(0).default(0),
  enabled: z.boolean().default(false),
  defaultMode: z.string().optional().default("suggest"),
});

export type InboxTriageListResponse = z.infer<typeof InboxTriageListResponseSchema>;

export const InboxTriageScanResponseSchema = z.object({
  scanned: z.number().int().min(0),
  queuedCount: z.number().int().min(0).default(0),
  runs: z
    .array(InboxTriageRunSchema)
    .nullish()
    .transform((val) => val ?? []),
});

export type InboxTriageScanResponse = z.infer<typeof InboxTriageScanResponseSchema>;

export const VaultSignalsConfigSchema = z.object({
  enabled: z.boolean().default(false),
  autoSubpath: z.string().default("Auto"),
  dailySubpath: z.string().default("Auto/Daily"),
  peopleSubpath: z.string().default("Auto/People"),
  batchIntervalMinutes: z.number().int().min(1).max(1440).default(30),
  coalesceWindowSeconds: z.number().int().min(15).max(3600).default(300),
  promotionThreshold: z.number().int().min(1).max(20).default(2),
  allowedPrefixes: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? undefined),
  mutedSenders: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  jevModel: z.string().optional(),
  extractModel: z.string().optional(),
  localLlmUrl: z.string().optional(),
  localLlmModel: z.string().optional(),
});

export type VaultSignalsConfig = z.infer<typeof VaultSignalsConfigSchema>;

export const VaultEmbeddingsConfigSchema = z.object({
  enabled: z.boolean().default(false),
  baseUrl: z.string().default("http://127.0.0.1:11434"),
  model: z.string().default("nomic-embed-text"),
});

export type VaultEmbeddingsConfig = z.infer<typeof VaultEmbeddingsConfigSchema>;

export const PersonIdentitySchema = z.object({
  channel: z.string(),
  identifier: z.string(),
  personId: z.string(),
  displayName: z.string().optional(),
  confidence: z.number().default(1),
  createdAt: z.string(),
});

export type PersonIdentity = z.infer<typeof PersonIdentitySchema>;

export const PersonRecordSchema = z.object({
  id: z.string(),
  canonicalName: z.string(),
  slug: z.string(),
  notePath: z.string().optional(),
  company: z.string().optional(),
  summary: z.string().optional(),
  channels: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  identities: z
    .array(PersonIdentitySchema)
    .nullish()
    .transform((val) => val ?? []),
  touchpointCount: z.number().int().min(0).default(0),
  twoWay: z.boolean().default(false),
  knownContact: z.boolean().default(false),
  muted: z.boolean().default(false),
  lastContactAt: z.string().optional(),
  createdAt: z.string(),
  updatedAt: z.string(),
});

export type PersonRecord = z.infer<typeof PersonRecordSchema>;

export const SignalRunSchema = z.object({
  id: z.string(),
  clusterKey: z.string(),
  status: z.string(),
  jevAction: z.string().optional(),
  confidence: z.number().default(0),
  summary: z.string().optional(),
  targets: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  errorText: z.string().optional(),
  createdAt: z.string(),
  updatedAt: z.string(),
});

export type SignalRun = z.infer<typeof SignalRunSchema>;

export const SignalsStatsSchema = z.object({
  bufferedSignals: z.number().int().min(0).default(0),
  processedSignals: z.number().int().min(0).default(0),
  ignoredSignals: z.number().int().min(0).default(0),
  peopleCount: z.number().int().min(0).default(0),
  promotedPeopleCount: z.number().int().min(0).default(0),
  runsCount: z.number().int().min(0).default(0),
});

export type SignalsStats = z.infer<typeof SignalsStatsSchema>;

export const SignalsStatusResponseSchema = z.object({
  configured: z.boolean(),
  enabled: z.boolean().optional(),
  stats: SignalsStatsSchema,
});

export type SignalsStatusResponse = z.infer<typeof SignalsStatusResponseSchema>;

export const SignalRunsListResponseSchema = z.object({
  runs: z
    .array(SignalRunSchema)
    .nullish()
    .transform((val) => val ?? []),
});

export const PeopleListResponseSchema = z.object({
  people: z
    .array(PersonRecordSchema)
    .nullish()
    .transform((val) => val ?? []),
});

export const VaultConfigSchema = z.object({
  enabled: z.boolean().default(false),
  path: z.string().default(""),
  draftsSubpath: z.string().default("Drafts"),
  archiveSubpath: z.string().default("Archive"),
  mediaSubpath: z.string().default("Media"),
  docsSubpath: z.string().default("Docs"),
  readOnly: z.boolean().default(false),
  autoWriteDirs: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  obsidianSync: ObsidianSyncConfigSchema.optional().default({ enabled: false }),
  inbox: InboxTriageConfigSchema.optional(),
  signals: VaultSignalsConfigSchema.optional(),
  embeddings: VaultEmbeddingsConfigSchema.optional(),
});

export type VaultConfig = z.infer<typeof VaultConfigSchema>;

export const EffectiveVaultConfigSchema = z.object({
  enabled: z.boolean(),
  source: z.string(),
  vaultDir: z.string().default(""),
  draftsDir: z.string().default(""),
  archiveDir: z.string().default(""),
  mediaDir: z.string().default(""),
  docsDir: z.string().default(""),
  inboxDir: z.string().default(""),
  autoDir: z.string().default(""),
  autoDailyDir: z.string().default(""),
  autoPeopleDir: z.string().default(""),
  readOnly: z.boolean(),
  autoWriteDirs: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  obsidianSync: ObsidianSyncConfigSchema.optional().default({ enabled: false }),
  inbox: InboxTriageConfigSchema.optional(),
  signals: VaultSignalsConfigSchema.optional(),
  embeddings: VaultEmbeddingsConfigSchema.optional(),
});

export type EffectiveVaultConfig = z.infer<typeof EffectiveVaultConfigSchema>;

export const VaultIndexStatsSchema = z.object({
  fileCount: z.number().int().min(0),
  chunkCount: z.number().int().min(0),
  embeddedChunks: z.number().int().min(0).optional(),
  lastIndexedAt: z.string().optional(),
});

export type VaultIndexStats = z.infer<typeof VaultIndexStatsSchema>;

export const VaultSyncStatusSchema = z.object({
  enabled: z.boolean(),
  running: z.boolean(),
  obBin: z.string().optional(),
  obFound: z.boolean(),
  hasDotObsidian: z.boolean(),
  lastError: z.string().optional(),
  restartCount: z.number().int().min(0),
  lastStartedAt: z.string().optional(),
  recentLogs: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
});

export type VaultSyncStatus = z.infer<typeof VaultSyncStatusSchema>;

export const VaultStatusSchema = z.object({
  enabled: z.boolean(),
  source: z.string(),
  configSource: z.string(),
  effective: EffectiveVaultConfigSchema,
  index: VaultIndexStatsSchema,
  sync: VaultSyncStatusSchema,
  lastError: z.string().optional(),
});

export type VaultStatus = z.infer<typeof VaultStatusSchema>;

export const VaultConfigResponseSchema = z.object({
  config: VaultConfigSchema,
  effective: EffectiveVaultConfigSchema,
  source: z.string(),
  configSource: z.string(),
  status: VaultStatusSchema,
});

export type VaultConfigResponse = z.infer<typeof VaultConfigResponseSchema>;

export const SiteConfigSchema = z.object({
  ownerName: z.string().default(""),
  siteTitle: z.string().default(""),
  siteDescription: z.string().default(""),
  publicOrigin: z.string().default(""),
  enableSubdomainRouting: z.boolean().default(false),
  changelogRepo: z.string().default(""),
  studioUrl: z.string().default(""),
  fleetUrl: z.string().default(""),
  allowedOrigins: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
});

export type SiteConfig = z.infer<typeof SiteConfigSchema>;

export const EffectiveSiteConfigSchema = SiteConfigSchema.extend({
  pingUrl: z.string().default(""),
});

export type EffectiveSiteConfig = z.infer<typeof EffectiveSiteConfigSchema>;

export const SiteOAuthCallbacksSchema = z.object({
  pocketIdIssuer: z.string().default(""),
  pocketIdRedirectUri: z.string().default(""),
  googleRedirectUri: z.string().default(""),
  githubRedirectUri: z.string().default(""),
  xRedirectUri: z.string().default(""),
});

export type SiteOAuthCallbacks = z.infer<typeof SiteOAuthCallbacksSchema>;

export const SiteConfigResponseSchema = z.object({
  config: SiteConfigSchema,
  effective: EffectiveSiteConfigSchema,
  detectedFleetDomain: z.string().default(""),
  configSource: z.string().default("none"),
  oauthCallbacks: SiteOAuthCallbacksSchema,
});

export type SiteConfigResponse = z.infer<typeof SiteConfigResponseSchema>;

export const IntegrationAccountSchema = z.object({
  id: z.string(),
  provider: z.string(),
  label: z.string(),
  email: z.string().optional(),
  username: z.string().optional(),
  enabled: z.boolean(),
  default: z.boolean(),
  scopes: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  hasToken: z.boolean(),
  hasRefreshToken: z.boolean(),
  hasWebhookSecret: z.boolean(),
  connected: z.boolean(),
  envManaged: z.boolean(),
  tokenExpiry: z.string().optional(),
  metadata: z.record(z.string(), z.string()).optional(),
  lastSyncAt: z.string().optional(),
  lastSyncCursor: z.string().optional(),
  lastError: z.string().optional(),
  createdAt: z.string().optional(),
  updatedAt: z.string().optional(),
});

export type IntegrationAccount = z.infer<typeof IntegrationAccountSchema>;

export const IntegrationCLIStatusSchema = z.object({
  cliFound: z.boolean(),
  cliPath: z.string().optional(),
  bridgeConnected: z.boolean(),
  bridgeSocket: z.string().optional(),
  mcpWrapperFound: z.boolean(),
  mcpWrapperPath: z.string().optional(),
});

export type IntegrationCLIStatus = z.infer<typeof IntegrationCLIStatusSchema>;

export const GSuiteExtrasStatusSchema = z.object({
  mapsConfigured: z.boolean(),
  mapsMcpUrl: z.string().optional(),
  mapsKeySource: z.string().optional(),
  mapsStudioOverride: z.boolean().optional(),
  flightsFound: z.boolean(),
  flightsBinPath: z.string().optional(),
  flightsSource: z.string().optional(),
  flightsManagedDir: z.string().optional(),
  pushConfigured: z.boolean().optional(),
  pubsubTopic: z.string().optional(),
  watchActiveCount: z.number().optional(),
  nextWatchExpiry: z.string().optional(),
});

export type GSuiteExtrasStatus = z.infer<typeof GSuiteExtrasStatusSchema>;

export const IMessageHostStatusSchema = z.object({
  supported: z.boolean(),
  os: z.string(),
  dbPath: z.string().optional(),
  dbExists: z.boolean(),
  dbReadable: z.boolean(),
  messagesAppFound: z.boolean(),
  cliFound: z.boolean(),
  cliPath: z.string().optional(),
  reason: z.string().optional(),
});

export type IMessageHostStatus = z.infer<typeof IMessageHostStatusSchema>;

export const SignalHostStatusSchema = z.object({
  supported: z.boolean(),
  os: z.string(),
  cliFound: z.boolean(),
  cliPath: z.string().optional(),
  version: z.string().optional(),
  configDir: z.string().optional(),
  daemonRunning: z.boolean(),
  daemonMode: z.string().optional(),
  daemonEndpoint: z.string().optional(),
  linkedAccounts: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  reason: z.string().optional(),
});

export type SignalHostStatus = z.infer<typeof SignalHostStatusSchema>;

export const SignalLinkSessionSchema = z.object({
  id: z.string(),
  status: z.string(),
  deviceName: z.string(),
  accountId: z.string(),
  label: z.string(),
  linkUri: z.string().optional(),
  qrDataUrl: z.string().optional(),
  linkedNumber: z.string().optional(),
  error: z.string().optional(),
  updatedAt: z.string(),
});

export type SignalLinkSession = z.infer<typeof SignalLinkSessionSchema>;

export const GMessagesHostStatusSchema = z.object({
  supported: z.boolean(),
  os: z.string(),
  pairedAccounts: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  connectedAccounts: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  phoneResponding: z.boolean(),
  lastError: z.string().optional(),
  reason: z.string().optional(),
});

export type GMessagesHostStatus = z.infer<typeof GMessagesHostStatusSchema>;

export const GMessagesPairSessionSchema = z.object({
  id: z.string(),
  status: z.string(),
  accountId: z.string(),
  label: z.string(),
  email: z.string().optional(),
  emoji: z.string().optional(),
  emojiSvgUrl: z.string().optional(),
  phoneId: z.string().optional(),
  error: z.string().optional(),
  updatedAt: z.string(),
});

export type GMessagesPairSession = z.infer<typeof GMessagesPairSessionSchema>;

export const GSuiteMapsKeyResultSchema = z.object({
  ok: z.boolean(),
  googleExtras: GSuiteExtrasStatusSchema,
});

export type GSuiteMapsKeyResult = z.infer<typeof GSuiteMapsKeyResultSchema>;

export const GSuiteMapsTestResultSchema = z.object({
  ok: z.boolean().optional(),
  error: z.string().optional(),
  keySource: z.string().optional(),
  mcpUrl: z.string().optional(),
  toolCount: z.number().optional(),
  tools: z.array(z.string()).optional(),
});

export type GSuiteMapsTestResult = z.infer<typeof GSuiteMapsTestResultSchema>;

export const GSuiteFlightsInstallResultSchema = z.object({
  ok: z.boolean().optional(),
  error: z.string().optional(),
  googleExtras: GSuiteExtrasStatusSchema.optional(),
  toolCount: z.number().optional(),
  tools: z.array(z.string()).optional(),
});

export type GSuiteFlightsInstallResult = z.infer<typeof GSuiteFlightsInstallResultSchema>;

export const IntegrationProviderSchema = z.object({
  id: z.string(),
  name: z.string(),
  description: z.string(),
  category: z.string(),
  mcpServer: z.string().optional(),
  skillName: z.string().optional(),
  eventSource: z.string().optional(),
  eventTransport: z.string().optional(),
  supportsOAuth: z.boolean(),
  oauthConfigured: z.boolean(),
  readOnly: z.boolean(),
  hostSupported: z.boolean().optional(),
  hostReason: z.string().optional(),
  statusSummary: z.string(),
  studioTab: z.string().optional(),
  cliStatus: IntegrationCLIStatusSchema.optional(),
  googleExtras: GSuiteExtrasStatusSchema.optional(),
  imessageStatus: IMessageHostStatusSchema.optional(),
  signalStatus: SignalHostStatusSchema.optional(),
  gmessagesStatus: GMessagesHostStatusSchema.optional(),
  accounts: z
    .array(IntegrationAccountSchema)
    .nullish()
    .transform((val) => val ?? []),
});

export type IntegrationProvider = z.infer<typeof IntegrationProviderSchema>;

export const IntegrationsResponseSchema = z.object({
  providers: z
    .array(IntegrationProviderSchema)
    .nullish()
    .transform((val) => val ?? []),
});

export type IntegrationsResponse = z.infer<typeof IntegrationsResponseSchema>;

export const IntegrationTestResultSchema = z.object({
  ok: z.boolean().optional(),
  error: z.string().optional(),
  account: z.string().optional(),
  login: z.string().optional(),
  emailAddress: z.string().optional(),
  orderCount: z.number().optional(),
  authSource: z.string().optional(),
  chatCount: z.number().optional(),
  messageCount: z.number().optional(),
  automationOk: z.boolean().optional(),
  automationWarning: z.string().optional(),
  phoneNumber: z.string().optional(),
  version: z.string().optional(),
  connected: z.boolean().optional(),
  phoneId: z.string().optional(),
  phoneResponding: z.boolean().optional(),
});

export type IntegrationTestResult = z.infer<typeof IntegrationTestResultSchema>;

export const DoorDashAuthStartResponseSchema = z.object({
  authorizeUrl: z.string(),
  accountId: z.string(),
  label: z.string(),
});

export type DoorDashAuthStartResponse = z.infer<typeof DoorDashAuthStartResponseSchema>;

export const FleetHookToolSchema = z.object({
  name: z.string(),
  description: z.string().optional(),
  readOnly: z.boolean(),
  requiresApproval: z.boolean(),
});

export type FleetHookTool = z.infer<typeof FleetHookToolSchema>;

export const FleetHookMCPServerSchema = z.object({
  name: z.string(),
  endpointPath: z.string(),
  manifestUrl: z.string(),
  transport: z.string(),
  exposure: z.string().optional(),
  loadMode: z.string().optional(),
  approvalPolicy: z.string().optional(),
  requireApprovalTools: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  tags: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  os: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  hostSupported: z.boolean(),
  linkedProviders: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  linkedSkills: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  localReady: z.boolean(),
  localError: z.string().optional(),
  tools: z
    .array(FleetHookToolSchema)
    .nullish()
    .transform((val) => val ?? []),
  fleetHooked: z.boolean(),
  fleetState: z.string().optional(),
  fleetToolCount: z.number(),
  fleetError: z.string().optional(),
});

export type FleetHookMCPServer = z.infer<typeof FleetHookMCPServerSchema>;

export const FleetHookSkillSchema = z.object({
  name: z.string(),
  description: z.string().optional(),
  exposure: z.string().optional(),
  mcpServers: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  markdown: z.string(),
  fleetHooked: z.boolean(),
  fleetSource: z.string().optional(),
});

export type FleetHookSkill = z.infer<typeof FleetHookSkillSchema>;

export const FleetHookEventStreamSchema = z.object({
  name: z.string(),
  url: z.string(),
  os: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  hostSupported: z.boolean(),
  defaultChannel: z.string().optional(),
});

export type FleetHookEventStream = z.infer<typeof FleetHookEventStreamSchema>;

export const FleetHookEventPullSchema = z.object({
  name: z.string(),
  kind: z.string(),
  intervalMinutes: z.number(),
  url: z.string(),
  defaultChannel: z.string().optional(),
});

export type FleetHookEventPull = z.infer<typeof FleetHookEventPullSchema>;

export const FleetHookEventPushSchema = z.object({
  name: z.string(),
  kind: z.string(),
  forwardOnly: z.boolean(),
  forwardUrl: z.string(),
  defaultChannel: z.string().optional(),
});

export type FleetHookEventPush = z.infer<typeof FleetHookEventPushSchema>;

export const FleetHookPrerequisiteSchema = z.object({
  id: z.string(),
  kind: z.string(),
  name: z.string().optional(),
  description: z.string().optional(),
  os: z
    .array(z.string())
    .nullish()
    .transform((val) => val ?? []),
  optional: z.boolean(),
  hostApplicable: z.boolean(),
  brewFormula: z.string().optional(),
  probePath: z.string().optional(),
  app: z.string().optional(),
  help: z.string().optional(),
});

export type FleetHookPrerequisite = z.infer<typeof FleetHookPrerequisiteSchema>;

export const FleetHooksResponseSchema = z.object({
  plugin: z.object({
    name: z.string(),
    version: z.string(),
    os: z.string(),
    capabilities: z
      .array(z.string())
      .nullish()
      .transform((val) => val ?? []),
  }),
  fleet: z.object({
    reachable: z.boolean(),
    fleetUrl: z.string(),
    error: z.string().optional(),
  }),
  mcpServers: z
    .array(FleetHookMCPServerSchema)
    .nullish()
    .transform((val) => val ?? []),
  skills: z
    .array(FleetHookSkillSchema)
    .nullish()
    .transform((val) => val ?? []),
  eventHooks: z.object({
    emitsPrefix: z.string(),
    subscribes: z
      .array(z.string())
      .nullish()
      .transform((val) => val ?? []),
    streamSources: z
      .array(FleetHookEventStreamSchema)
      .nullish()
      .transform((val) => val ?? []),
    pullSources: z
      .array(FleetHookEventPullSchema)
      .nullish()
      .transform((val) => val ?? []),
    pushSources: z
      .array(FleetHookEventPushSchema)
      .nullish()
      .transform((val) => val ?? []),
  }),
  prerequisites: z
    .array(FleetHookPrerequisiteSchema)
    .nullish()
    .transform((val) => val ?? []),
});

export type FleetHooksResponse = z.infer<typeof FleetHooksResponseSchema>;
