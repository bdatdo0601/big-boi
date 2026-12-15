import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import type {
  Artifact,
  CuratedEvent,
  FleetStreamConfig,
  FleetStreamItem,
  FleetStreamRule,
  IntegrationProvider,
  InterestStateResponse,
  MediaReview,
  PostDocument,
  PublicEvent,
  Reference,
  VaultConfigResponse,
} from "../src/api/schema.js";
import { BlogEditorView } from "../src/components/BlogEditorView.js";
import { classifyEventDisposition, EventCuratorView } from "../src/components/EventCuratorView.js";
import { computePublicStreamDiff, describeRuleScope } from "../src/components/FleetStreamPanel.js";
import { GalleryView } from "../src/components/GalleryView.js";
import { IntegrationsView } from "../src/components/IntegrationsView.js";
import { InterestStreamView } from "../src/components/InterestStreamView.js";
import { MediaView } from "../src/components/MediaView.js";
import { PublicPreviewPanel } from "../src/components/portfolio/PublicPreviewPanel.js";
import { ReferencesEventsView } from "../src/components/ReferencesEventsView.js";
import { AlertBanner, Badge } from "../src/components/ui.js";
import {
  VaultInboxTriagePanel,
  buildDefaultInboxConfig,
} from "../src/components/VaultInboxTriagePanel.js";
import {
  VaultSignalsPanel,
  buildDefaultEmbeddingsConfig,
  buildDefaultSignalsConfig,
} from "../src/components/VaultSignalsPanel.js";
import { VaultSettingsView } from "../src/components/VaultSettingsView.js";
import type { StudioTab } from "../src/lib/studioRoutes.js";
import { createEmptyPortfolio } from "../src/portfolio/model.js";

async function noopRefresh(): Promise<void> {}

function noopToast(_message: string): void {}

function noopInterestChange(_next: InterestStateResponse): void {}

function noopVaultChange(_next: VaultConfigResponse): void {}

function noopNavigateTab(_tab: StudioTab): void {}

function noopSelectId(_id: string | null): void {}

function noopEventsChange(_events: CuratedEvent[]): void {}

function noopLocalEventMutation(): void {}

describe("Studio UI components", () => {
  it("renders Badge and AlertBanner semantic roles and content", () => {
    const badgeHtml = renderToStaticMarkup(<Badge variant="ok">Published</Badge>);

    const statusBannerHtml = renderToStaticMarkup(
      <AlertBanner variant="info">Sync idle</AlertBanner>,
    );

    const alertBannerHtml = renderToStaticMarkup(
      <AlertBanner variant="danger">Sync failed</AlertBanner>,
    );

    expect(badgeHtml).toContain("Published");
    expect(statusBannerHtml).toContain('role="status"');
    expect(statusBannerHtml).toContain("Sync idle");
    expect(alertBannerHtml).toContain('role="alert"');
    expect(alertBannerHtml).toContain("Sync failed");
  });

  it("renders PublicPreviewPanel with PII redaction counts and sanitized work entries", () => {
    const base = createEmptyPortfolio();

    const portfolio = {
      ...base,
      basic: {
        ...base.basic,
        name: "Sample User",
        label: "Systems Engineer",
        email: "user@example.com",
        phone: "555-0100",
        website: "https://example.com",
        location: {
          address: "123 Main St",
          postalCode: "90210",
          city: "Los Angeles",
          region: "CA",
          countryCode: "US",
        },
      },
      custom: {
        ...base.custom,
        bio: ["Distributed systems builder."],
        keywordTags: ["Go", "CloudFront"],
        contacts: [
          {
            key: "email",
            icon: { type: "lucide", value: "mail" },
            value: "user@example.com",
            link: "mailto:user@example.com",
          },
        ],
      },
      work: [
        {
          id: "w-pub",
          company: "Public Systems Inc",
          position: "Staff Engineer",
          location: "Remote",
          website: "https://example.com",
          startDate: "2024-01",
          endDate: "Present",
          summary: "Built edge platform.",
          highlights: ["Reduced p99 latency"],
          tags: ["Go"],
          visibility: "public" as const,
          artifacts: [],
          artifactKeys: [],
          evidence: [
            {
              id: "ev-1",
              title: "Private brag",
              summary: "Confidential metrics",
              links: [],
              tags: [],
              artifactKeys: [],
            },
          ],
        },
        {
          id: "w-priv",
          company: "Hidden Stealth Co",
          position: "Advisor",
          location: "Remote",
          website: "",
          startDate: "2023-01",
          endDate: "2023-12",
          summary: "Private entry.",
          highlights: [],
          tags: [],
          visibility: "private" as const,
          artifacts: [],
          artifactKeys: [],
          evidence: [],
        },
      ],
    };

    const html = renderToStaticMarkup(<PublicPreviewPanel portfolio={portfolio} />);

    expect(html).toContain("Sample User");
    expect(html).toContain("Systems Engineer");
    expect(html).toContain("Public Systems Inc");
    expect(html).not.toContain("Hidden Stealth Co");
    expect(html).not.toContain("555-0100");
    expect(html).not.toContain("123 Main St");
    expect(html).not.toContain("90210");
    expect(html).not.toContain("Confidential metrics");
    expect(html).toContain("Private Entries Hidden");
    expect(html).toContain("Evidence Items Stripped");
  });

  it("renders InterestStreamView loading placeholder on initial render", () => {
    const emptyHtml = renderToStaticMarkup(
      <InterestStreamView
        state={null}
        onStateChange={noopInterestChange}
        onRefresh={noopRefresh}
        onToast={noopToast}
      />,
    );

    expect(emptyHtml).toContain("Loading Interest Stream...");
  });

  it("renders VaultSettingsView loading and configured status panels", () => {
    const emptyHtml = renderToStaticMarkup(
      <VaultSettingsView
        state={null}
        onStateChange={noopVaultChange}
        onRefresh={noopRefresh}
        onToast={noopToast}
      />,
    );

    expect(emptyHtml).toContain("Loading personal vault configuration...");
    expect(emptyHtml).toContain("Disabled");

    const state: VaultConfigResponse = {
      config: {
        enabled: true,
        path: "/Users/sample/Obsidian",
        draftsSubpath: "00 - Inbox/Drafts",
        archiveSubpath: "99 - Archive",
        mediaSubpath: "Media",
        docsSubpath: "Docs",
        readOnly: false,
        autoWriteDirs: ["00 - Inbox/Assistant"],
        obsidianSync: { enabled: true, obBin: "ob" },
      },
      effective: {
        enabled: true,
        source: "config",
        vaultDir: "/Users/sample/Obsidian",
        draftsDir: "/Users/sample/Obsidian/00 - Inbox/Drafts",
        archiveDir: "/Users/sample/Obsidian/99 - Archive",
        mediaDir: "/Users/sample/Obsidian/Media",
        docsDir: "/Users/sample/Obsidian/Docs",
        inboxDir: "/Users/sample/Obsidian/Inbox",
        autoDir: "/Users/sample/Obsidian/Auto",
        autoDailyDir: "/Users/sample/Obsidian/Auto/Daily",
        autoPeopleDir: "/Users/sample/Obsidian/Auto/People",
        readOnly: false,
        autoWriteDirs: ["00 - Inbox/Assistant"],
        obsidianSync: { enabled: true, obBin: "ob" },
      },
      source: "config",
      configSource: "sqlite",
      status: {
        enabled: true,
        source: "config",
        configSource: "sqlite",
        effective: {
          enabled: true,
          source: "config",
          vaultDir: "/Users/sample/Obsidian",
          draftsDir: "/Users/sample/Obsidian/00 - Inbox/Drafts",
          archiveDir: "/Users/sample/Obsidian/99 - Archive",
          mediaDir: "/Users/sample/Obsidian/Media",
          docsDir: "/Users/sample/Obsidian/Docs",
          inboxDir: "/Users/sample/Obsidian/Inbox",
          autoDir: "/Users/sample/Obsidian/Auto",
          autoDailyDir: "/Users/sample/Obsidian/Auto/Daily",
          autoPeopleDir: "/Users/sample/Obsidian/Auto/People",
          readOnly: false,
          autoWriteDirs: ["00 - Inbox/Assistant"],
          obsidianSync: { enabled: true, obBin: "ob" },
        },
        index: { fileCount: 12, chunkCount: 48, lastIndexedAt: "2026-12-11T10:00:00Z" },
        sync: {
          enabled: true,
          running: true,
          obBin: "ob",
          obFound: true,
          hasDotObsidian: true,
          restartCount: 0,
          recentLogs: ["Sync healthy"],
        },
      },
    };

    const html = renderToStaticMarkup(
      <VaultSettingsView
        state={state}
        onStateChange={noopVaultChange}
        onRefresh={noopRefresh}
        onToast={noopToast}
      />,
    );

    expect(html).toContain("Enabled");
    expect(html).toContain("Source: config (sqlite)");
    expect(html).toContain("/Users/sample/Obsidian");
    expect(html).toContain("Sync healthy");
    expect(html).toContain("48");
    expect(html).toContain("Overview &amp; Sync");
    expect(html).toContain("Inbox Triage");
    expect(html).toContain("Signals &amp; Search");
    expect(html).not.toContain("Inbox Triage Queue &amp; Log");

    const inboxTabHtml = renderToStaticMarkup(
      <VaultSettingsView
        state={state}
        initialSection="inbox"
        onStateChange={noopVaultChange}
        onRefresh={noopRefresh}
        onToast={noopToast}
      />,
    );

    expect(inboxTabHtml).toContain("Inbox Triage Queue &amp; Log");

    const signalsTabHtml = renderToStaticMarkup(
      <VaultSettingsView
        state={state}
        initialSection="signals"
        onStateChange={noopVaultChange}
        onRefresh={noopRefresh}
        onToast={noopToast}
      />,
    );

    expect(signalsTabHtml).toContain("Second-Brain Signals, People");

    const panelHtml = renderToStaticMarkup(
      <VaultInboxTriagePanel
        vaultEnabled
        inbox={buildDefaultInboxConfig("Drafts", "Media")}
        saving={false}
        triageNonce={0}
        onChange={() => {}}
        onSave={noopRefresh}
        onToast={noopToast}
      />,
    );

    expect(panelHtml).toContain("Inbox Triage Queue &amp; Log");
    expect(panelHtml).toContain("Custom Known Folder Mappings");
    expect(panelHtml).toContain("Left in Inbox");
    expect(panelHtml).toContain("Resolved Externally");
    expect(panelHtml).not.toContain("Assistant Only");
    expect(panelHtml).not.toContain("Escalation Threshold");
    expect(panelHtml).not.toContain("Fleet Assistant Channel");
  });

  it("renders GalleryView, MediaView, ReferencesEventsView, and IntegrationsView", () => {
    const artifacts: Artifact[] = [
      {
        id: "art-1",
        assetKey: "asset://art-1",
        kind: "image",
        title: "Sample Architecture Photo",
        caption: "Edge deployment",
        alt: "Diagram",
        url: "/media/public/gallery/sample.webp",
        mimeType: "image/webp",
        visibility: "public",
        gallery: true,
        createdAt: "2026-12-11T00:00:00Z",
      },
    ];

    const galleryHtml = renderToStaticMarkup(
      <GalleryView artifacts={artifacts} onRefresh={noopRefresh} />,
    );

    expect(galleryHtml).toContain("Sample Architecture Photo");
    expect(galleryHtml).toContain("Edge deployment");

    const media: MediaReview[] = [
      {
        id: "med-1",
        slug: "sample-film",
        title: "Sample Sci-Fi Film",
        mediaType: "movie",
        tags: ["sci-fi"],
        genres: ["Sci-Fi"],
        ended: false,
        rating: "9/10",
        ratingValue: 9,
        consumed: true,
        started: true,
        status: "consumed",
        body: "Great visual world-building.",
        posterUrl: "https://example.com/poster.jpg",
        updatedAt: "2026-12-11T00:00:00Z",
      },
    ];

    const mediaHtml = renderToStaticMarkup(<MediaView media={media} onRefresh={noopRefresh} />);

    expect(mediaHtml).toContain("Sample Sci-Fi Film");
    expect(mediaHtml).toContain("Completed");

    const references: Reference[] = [
      {
        id: "ref-1",
        url: "https://example.com/article",
        title: "Sample Distributed Systems Article",
        description: "Overview of consensus protocols.",
        mediaAssetKeys: [],
        tags: ["distributed"],
        source: "studio",
        readState: "unread",
        visibility: "public",
        createdAt: "2026-12-11T00:00:00Z",
        updatedAt: "2026-12-11T00:00:00Z",
      },
    ];

    const refsHtml = renderToStaticMarkup(
      <ReferencesEventsView references={references} onRefresh={noopRefresh} />,
    );

    expect(refsHtml).toContain("Sample Distributed Systems Article");
    expect(refsHtml).toContain("example.com");

    const providers: IntegrationProvider[] = [
      {
        id: "github",
        name: "GitHub",
        description: "Repository activity and webhooks.",
        category: "domain",
        mcpServer: "big-boi-github",
        supportsOAuth: true,
        oauthConfigured: true,
        readOnly: false,
        statusSummary: "1 account connected",
        accounts: [
          {
            id: "acc-1",
            provider: "github",
            label: "Sample GitHub",
            username: "sampleuser",
            enabled: true,
            default: true,
            scopes: ["repo"],
            hasToken: true,
            hasRefreshToken: false,
            hasWebhookSecret: false,
            connected: true,
            envManaged: false,
          },
        ],
      },
    ];

    const integrationsHtml = renderToStaticMarkup(
      <IntegrationsView
        providers={providers}
        fleetUrl="https://fleet.example.com"
        onRefresh={noopRefresh}
        onNavigateTab={noopNavigateTab}
        onToast={noopToast}
      />,
    );

    expect(integrationsHtml).toContain("GitHub");
    expect(integrationsHtml).toContain("Sample GitHub");
    expect(integrationsHtml).toContain("big-boi-github");

    const posts: PostDocument[] = [
      {
        frontmatter: {
          id: "post-1",
          slug: "sample-post",
          title: "Sample Architecture Post",
          kind: "article",
          source: "studio",
          status: "published",
          publish: true,
          summary: "Summary of edge architecture.",
          tags: ["architecture"],
          mediaAssetKeys: [],
          giscusEnabled: true,
          publishedAt: "2026-12-11T00:00:00Z",
          updatedAt: "2026-12-11T00:00:00Z",
        },
        bodyMdx: "# Hello\n\nBody text.",
        contentHash: "hash-post-1",
        hasUnpublishedChanges: false,
      },
    ];

    const blogHtml = renderToStaticMarkup(
      <BlogEditorView
        posts={posts}
        artifacts={artifacts}
        selectedId="post-1"
        onSelectId={noopSelectId}
        onRefresh={noopRefresh}
      />,
    );

    expect(blogHtml).toContain("Sample Architecture Post");
    expect(blogHtml).toContain("Published");

    const events: CuratedEvent[] = [
      {
        id: "evt-1",
        kind: "github.push",
        source: "github",
        repoPrivate: false,
        title: "Sample Release Pushed",
        summary: "Deployed zero-Lambda stack.",
        bullets: [],
        tags: ["release"],
        public: true,
        ruleAction: "auto_public",
        timestamp: "2026-12-11T00:00:00Z",
      },
    ];

    const publicEvents: PublicEvent[] = [
      {
        id: "evt-1",
        type: "github.push",
        source: "github",
        title: "Sample Release Pushed",
        summary: "Deployed zero-Lambda stack.",
        bullets: [],
        tags: ["release"],
        timestamp: "2026-12-11T00:00:00Z",
      },
    ];

    const eventsHtml = renderToStaticMarkup(
      <EventCuratorView
        events={events}
        publicEvents={publicEvents}
        onEventsChange={noopEventsChange}
        onRefreshEvents={noopRefresh}
        onLocalEventMutation={noopLocalEventMutation}
        onToast={noopToast}
      />,
    );

    expect(eventsHtml).toContain("Sample Release Pushed");
    expect(eventsHtml).toContain("Public Stream (1)");
    expect(eventsHtml).toContain("Event Stream (1)");
  });

  it("computes public stream diff and event dispositions accurately", () => {
    const currentPublic: PublicEvent[] = [
      {
        id: "evt-keep",
        type: "portfolio.updated",
        source: "plugin:big-boi",
        title: "Updated master portfolio",
        bullets: [],
        tags: [],
        timestamp: "2026-12-13T10:00:00Z",
      },
      {
        id: "evt-remove",
        type: "github.pr.merged",
        source: "github",
        title: "Old PR merge",
        bullets: [],
        tags: [],
        timestamp: "2026-12-12T10:00:00Z",
      },
      {
        id: "evt-manual",
        type: "github.pr.merged",
        source: "github",
        title: "Manual highlight",
        bullets: [],
        tags: [],
        timestamp: "2026-12-12T11:00:00Z",
      },
    ];

    const curated: CuratedEvent[] = [
      {
        id: "evt-manual",
        kind: "github.pr.merged",
        source: "github",
        repoPrivate: false,
        title: "Manual highlight",
        bullets: [],
        tags: [],
        public: true,
        ruleAction: "manual_public",
        timestamp: "2026-12-12T11:00:00Z",
      },
      {
        id: "evt-dismissed",
        kind: "bluesky.post",
        source: "bluesky",
        repoPrivate: false,
        title: "Hidden post",
        bullets: [],
        tags: [],
        public: false,
        ruleAction: "dismissed",
        timestamp: "2026-12-13T09:00:00Z",
      },
    ];

    const previewItems: FleetStreamItem[] = [
      {
        id: "evt-keep",
        kind: "portfolio.updated",
        rawType: "bigboi.portfolio.updated",
        source: "plugin:big-boi",
        title: "Updated master portfolio",
        bullets: undefined,
        timestamp: "2026-12-13T10:00:00Z",
      },
      {
        id: "evt-dismissed",
        kind: "thought.posted",
        rawType: "bluesky.post",
        source: "bluesky",
        title: "Hidden post",
        bullets: undefined,
        timestamp: "2026-12-13T09:00:00Z",
      },
      {
        id: "evt-new",
        kind: "blog.published",
        rawType: "bigboi.post.published",
        source: "plugin:big-boi",
        title: "New Blog Post",
        bullets: undefined,
        timestamp: "2026-12-13T12:00:00Z",
      },
    ];

    const diff = computePublicStreamDiff(currentPublic, curated, previewItems);

    expect(diff.added.map((item) => item.id)).toEqual(["evt-new"]);
    expect(diff.removed.map((item) => item.id)).toEqual(["evt-remove"]);

    const firstRule: FleetStreamRule = {
      id: "r1",
      name: "Portfolio",
      enabled: true,
      priority: 90,
      action: "allow",
      expr: "type == 'bigboi.portfolio.updated'",
      allow_private: false,
      aggregate: false,
      tags: undefined,
    };

    const cfg: FleetStreamConfig = {
      exclude_private: true,
      sources: undefined,
      rules: [firstRule],
      mutes: [
        {
          id: "m1",
          expr: "type == 'github.push'",
        },
      ],
    };

    expect(describeRuleScope(firstRule, true)).toBe("Public only");

    expect(
      classifyEventDisposition(
        {
          isPublic: true,
          isPrivate: false,
          eventType: "bigboi.portfolio.updated",
          storedEvent: undefined,
        },
        cfg,
      ),
    ).toBe("public");

    expect(
      classifyEventDisposition(
        {
          isPublic: false,
          isPrivate: false,
          eventType: "bluesky.post",
          storedEvent: curated[1],
        },
        cfg,
      ),
    ).toBe("hidden_manual");

    expect(
      classifyEventDisposition(
        {
          isPublic: false,
          isPrivate: false,
          eventType: "github.push",
          storedEvent: undefined,
        },
        cfg,
      ),
    ).toBe("muted");

    expect(
      classifyEventDisposition(
        {
          isPublic: false,
          isPrivate: true,
          eventType: "github.pr.merged",
          storedEvent: undefined,
        },
        cfg,
      ),
    ).toBe("private_excluded");

    expect(
      classifyEventDisposition(
        {
          isPublic: false,
          isPrivate: false,
          eventType: "bigboi.portfolio.updated",
          storedEvent: undefined,
        },
        cfg,
      ),
    ).toBe("not_allowed");
  });

  it("renders VaultSignalsPanel controls for signals, people, and hybrid search", () => {
    const html = renderToStaticMarkup(
      <VaultSignalsPanel
        vaultEnabled
        signals={buildDefaultSignalsConfig()}
        embeddings={buildDefaultEmbeddingsConfig()}
        saving={false}
        signalsNonce={0}
        onSignalsChange={() => {}}
        onEmbeddingsChange={() => {}}
        onSave={noopRefresh}
        onToast={noopToast}
      />,
    );

    expect(html).toContain("Second-Brain Signals, People");
    expect(html).toContain("Flush Signals Now");
    expect(html).toContain("Enable Hybrid Vector Search");
  });
});
