import {
  Activity,
  Bookmark,
  Briefcase,
  FileText,
  Film,
  Images,
  Lock,
  MessageSquare,
  Rocket,
  ScrollText,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { z } from "zod";

import {
  getAuthStatus,
  getPortfolio,
  getPublishStatus,
  listArtifacts,
  listCuratedEvents,
  listMediaReviews,
  listPosts,
  listPublicEventsPreview,
  listReferences,
  listResumes,
  publishSiteNow,
  sendAssistantMessage,
  type AuthMeResponse,
} from "./api/client.js";
import {
  PublishStatusSchema,
  type Artifact,
  type CuratedEvent,
  type MasterPortfolio,
  type MediaReview,
  type PostDocument,
  type PublicEvent,
  type PublishStatus,
  type Reference,
  type ResumeVersion,
} from "./api/schema.js";
import { AssistantPanel, type StudioEmbedContext } from "./components/AssistantPanel.js";
import { BlogEditorView } from "./components/BlogEditorView.js";
import { EventCuratorView } from "./components/EventCuratorView.js";
import { GalleryView } from "./components/GalleryView.js";
import { MediaView } from "./components/MediaView.js";
import { PortfolioView } from "./components/PortfolioView.js";
import { ReferencesEventsView } from "./components/ReferencesEventsView.js";
import { ResumeStudioView } from "./components/ResumeStudioView.js";

type StudioTab = "posts" | "media" | "gallery" | "portfolio" | "resumes" | "references" | "events";

const EmbedContextEventSchema = z.object({
  type: z.literal("fleet:embed-context"),
  context: z.object({
    plugin: z.literal("big-boi").default("big-boi"),
    view: z.string().default("public-site"),
    title: z.string().default("datbdo.com"),
    url: z.string().default("https://datbdo.com"),
    entity_id: z.string().optional(),
    summary: z.string().optional(),
  }),
});

const SitePublishedEventSchema = z.object({
  uploadedFiles: z.number().optional(),
  invalidated: z.boolean().optional(),
});

const PublishFailedEventSchema = z.object({
  error: z.string().min(1),
});

function isAllowedEmbedParentOrigin(origin: string): boolean {
  try {
    const parsed = new URL(origin);

    if (parsed.protocol === "https:") {
      return parsed.hostname === "datbdo.com" || parsed.hostname.endsWith(".datbdo.com");
    }

    if (parsed.protocol === "http:") {
      return parsed.hostname === "localhost" || parsed.hostname === "127.0.0.1";
    }
  } catch (err) {
    console.debug("Rejected invalid embed origin", err);

    return false;
  }

  return false;
}

export function App() {
  const isAssistantEmbed = window.location.pathname === "/assistant-embed";
  const [auth, setAuth] = useState<AuthMeResponse | null>(null);
  const [authChecked, setAuthChecked] = useState(false);
  const [activeTab, setActiveTab] = useState<StudioTab>("posts");
  const [selectedPostId, setSelectedPostId] = useState<string | null>(null);
  const [selectedResumeId, setSelectedResumeId] = useState<string | null>(null);
  const [assistantOpen, setAssistantOpen] = useState(false);
  const [assistantChannel, setAssistantChannel] = useState("general");
  const [assistantRefreshNonce, setAssistantRefreshNonce] = useState(0);
  const [sseConnected, setSseConnected] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [publishStatus, setPublishStatus] = useState<PublishStatus | null>(null);
  const [statusBanner, setStatusBanner] = useState<string>("");
  const [statusError, setStatusError] = useState<string>("");
  const manualPublishingRef = useRef<boolean>(false);

  const [externalEmbedContext, setExternalEmbedContext] = useState<StudioEmbedContext>({
    plugin: "big-boi",
    view: "public-site",
    title: "datbdo.com",
    url: "https://datbdo.com",
  });

  const [posts, setPosts] = useState<PostDocument[]>([]);
  const [portfolio, setPortfolio] = useState<MasterPortfolio | null>(null);
  const [artifacts, setArtifacts] = useState<Artifact[]>([]);
  const [resumes, setResumes] = useState<ResumeVersion[]>([]);
  const [references, setReferences] = useState<Reference[]>([]);
  const [events, setEvents] = useState<PublicEvent[]>([]);
  const [curatedEvents, setCuratedEvents] = useState<CuratedEvent[]>([]);
  const [mediaReviews, setMediaReviews] = useState<MediaReview[]>([]);
  const suppressEventsSseUntilRef = useRef<number>(0);

  const applyCuratedEventsUpdate = useCallback((nextCurated: CuratedEvent[]) => {
    setCuratedEvents(nextCurated);
    const nextPreview: PublicEvent[] = [];

    for (const ev of nextCurated) {
      if (!ev.public) {
        continue;
      }

      nextPreview.push({
        id: ev.id,
        type: ev.kind,
        displayLabel: ev.displayLabel,
        displaySource: ev.displaySource,
        source: ev.source,
        title: ev.title,
        summary: ev.summary,
        bullets: ev.bullets,
        count: ev.count,
        url: ev.url,
        tags: ev.tags,
        timestamp: ev.timestamp,
      });
    }

    setEvents(nextPreview);
  }, []);

  const markLocalEventMutation = useCallback(() => {
    suppressEventsSseUntilRef.current = Date.now() + 1500;
  }, []);

  const refreshEventsOnly = useCallback(async () => {
    const [nextEvents, nextCuratedEvents] = await Promise.all([
      listPublicEventsPreview(),
      listCuratedEvents(),
    ]);

    setEvents(nextEvents);
    setCuratedEvents(nextCuratedEvents);
  }, []);

  const refreshAll = useCallback(async () => {
    const [
      nextPosts,
      nextPortfolio,
      nextArtifacts,
      nextResumes,
      nextRefs,
      nextEvents,
      nextCuratedEvents,
      nextMedia,
    ] = await Promise.all([
      listPosts(),
      getPortfolio(),
      listArtifacts(),
      listResumes(),
      listReferences(),
      listPublicEventsPreview(),
      listCuratedEvents(),
      listMediaReviews(),
    ]);

    setPosts(nextPosts);
    setPortfolio(nextPortfolio);
    setArtifacts(nextArtifacts);
    setResumes(nextResumes);
    setReferences(nextRefs);
    setEvents(nextEvents);
    setCuratedEvents(nextCuratedEvents);
    setMediaReviews(nextMedia);
  }, []);

  useEffect(() => {
    void getAuthStatus().then((status) => {
      setAuth(status);
      setAuthChecked(true);

      if (status !== null) {
        void refreshAll();
        void getPublishStatus().then(setPublishStatus);
      }
    });
  }, [refreshAll]);

  useEffect(() => {
    if (auth === null) {
      return;
    }

    let sseEventsTimer: ReturnType<typeof setTimeout> | null = null;

    function handleEventsSse(): void {
      if (Date.now() < suppressEventsSseUntilRef.current) {
        return;
      }

      if (sseEventsTimer !== null) {
        clearTimeout(sseEventsTimer);
      }

      sseEventsTimer = setTimeout(() => {
        sseEventsTimer = null;
        void refreshEventsOnly();
      }, 250);
    }

    const source = new EventSource("/api/sse");
    source.addEventListener("ready", () => setSseConnected(true));
    source.addEventListener("post.updated", () => void refreshAll());
    source.addEventListener("post.deleted", () => void refreshAll());
    source.addEventListener("doc.updated", () => void refreshAll());
    source.addEventListener("media.updated", () => void refreshAll());
    source.addEventListener("obsidian.synced", () => void refreshAll());
    source.addEventListener("artifact.updated", () => void refreshAll());
    source.addEventListener("reference.saved", () => void refreshAll());
    source.addEventListener("portfolio.updated", () => void refreshAll());
    source.addEventListener("resume.generated", (event) => {
      try {
        const parsed = z
          .object({ id: z.string().min(1).optional() })
          .safeParse(JSON.parse(event.data));

        if (parsed.success && parsed.data.id !== undefined) {
          setSelectedResumeId(parsed.data.id);
        }
      } catch (err) {
        console.debug("Ignored malformed resume.generated SSE payload", err);
      }

      void refreshAll();
    });
    source.addEventListener("publish.status", (event) => {
      try {
        const parsed = PublishStatusSchema.safeParse(JSON.parse(event.data));

        if (parsed.success) {
          setPublishStatus(parsed.data);

          if (parsed.data.state === "error" && parsed.data.lastError !== undefined) {
            setStatusError(parsed.data.lastError);
          } else if (parsed.data.state !== "error") {
            setStatusError("");
          }
        }
      } catch (err) {
        console.debug("Ignored malformed publish.status SSE payload", err);
      }
    });
    source.addEventListener("publish.failed", (event) => {
      try {
        const parsed = PublishFailedEventSchema.safeParse(JSON.parse(event.data));

        if (parsed.success) {
          setStatusError(parsed.data.error);
        }
      } catch (err) {
        console.debug("Ignored malformed publish.failed SSE payload", err);
      }
    });
    source.addEventListener("site.published", (event) => {
      void refreshAll();
      void getPublishStatus().then(setPublishStatus);

      if (!manualPublishingRef.current) {
        try {
          const parsed = SitePublishedEventSchema.safeParse(JSON.parse(event.data));

          if (parsed.success && (parsed.data.uploadedFiles ?? 0) > 0) {
            setStatusBanner(
              `Auto-published ${String(parsed.data.uploadedFiles)} files${parsed.data.invalidated === true ? " (CloudFront invalidated)" : ""}.`,
            );
          }
        } catch (err) {
          console.debug("Ignored malformed site.published SSE payload", err);
        }
      }
    });
    source.addEventListener("event.projected", handleEventsSse);
    source.addEventListener("event.deleted", handleEventsSse);
    source.onerror = () => setSseConnected(false);

    return () => {
      if (sseEventsTimer !== null) {
        clearTimeout(sseEventsTimer);
      }

      source.close();
    };
  }, [auth, refreshAll, refreshEventsOnly]);

  useEffect(() => {
    if (!isAssistantEmbed) {
      return;
    }

    const onMessage = (event: MessageEvent): void => {
      if (!isAllowedEmbedParentOrigin(event.origin)) {
        return;
      }

      const parsed = EmbedContextEventSchema.safeParse(event.data);

      if (parsed.success) {
        setExternalEmbedContext(parsed.data.context);
      }
    };

    window.addEventListener("message", onMessage);

    if (window.parent !== window) {
      window.parent.postMessage({ type: "fleet:embed-ready" }, "*");
    }

    return () => {
      window.removeEventListener("message", onMessage);
    };
  }, [isAssistantEmbed]);

  const embedContext = useMemo<StudioEmbedContext>(() => {
    const origin = window.location.origin;

    if (activeTab === "posts") {
      const post = posts.find((p) => p.frontmatter.id === selectedPostId) ?? posts[0];

      return {
        plugin: "big-boi",
        view: "studio_posts",
        title: post !== undefined ? post.frontmatter.title : "Posts & Thoughts",
        url: origin,
        entity_id: post?.frontmatter.id,
        summary: post?.frontmatter.summary ?? post?.bodyMdx.slice(0, 240),
      };
    }

    if (activeTab === "resumes") {
      const rv = resumes.find((r) => r.id === selectedResumeId) ?? resumes[0];

      return {
        plugin: "big-boi",
        view: "studio_resumes",
        title: rv !== undefined ? rv.name || rv.slug : "US Letter Resume Studio",
        url: origin,
        entity_id: rv?.id,
        summary: rv?.jdText?.slice(0, 240),
      };
    }

    if (activeTab === "gallery") {
      return {
        plugin: "big-boi",
        view: "studio_gallery",
        title: "Gallery & Images",
        url: origin,
        summary: `${String(artifacts.length)} stored artifacts`,
      };
    }

    if (activeTab === "portfolio") {
      return {
        plugin: "big-boi",
        view: "studio_portfolio",
        title: portfolio?.basic.name ?? "Master Portfolio",
        url: origin,
        entity_id: "master",
        summary: portfolio?.basic.summary,
      };
    }

    if (activeTab === "media") {
      return {
        plugin: "big-boi",
        view: "studio_media",
        title: "Hall of Media",
        url: origin,
        summary: `${String(mediaReviews.length)} tracked media items`,
      };
    }

    if (activeTab === "events") {
      return {
        plugin: "big-boi",
        view: "studio_events",
        title: "Public Stream",
        url: origin,
        summary: `${String(events.length)} public events, ${String(curatedEvents.length)} stored`,
      };
    }

    return {
      plugin: "big-boi",
      view: "studio_references",
      title: "References",
      url: origin,
      summary: `${String(references.length)} saved references, ${String(events.length)} public events`,
    };
  }, [
    activeTab,
    posts,
    selectedPostId,
    resumes,
    selectedResumeId,
    portfolio,
    artifacts.length,
    mediaReviews.length,
    references.length,
    events.length,
    curatedEvents.length,
  ]);

  const handleAskResumeAssistant = useCallback(
    async (input: { readonly prompt: string; readonly forceNewTopic?: boolean | undefined }) => {
      await sendAssistantMessage({
        channel: "big-boi-resume",
        content: input.prompt,
        forceNewTopic: input.forceNewTopic,
        clientContext: embedContext,
      });
      setAssistantChannel("big-boi-resume");
      setAssistantOpen(true);
      setAssistantRefreshNonce((prev) => prev + 1);
    },
    [embedContext],
  );

  async function handlePublish() {
    manualPublishingRef.current = true;
    setPublishing(true);
    setStatusBanner("");
    setStatusError("");

    try {
      const outcome = await publishSiteNow();
      setStatusBanner(
        `Published ${String(outcome.bundle.exportedPosts)} posts, ${String(outcome.bundle.exportedDocs)} docs, ${String(outcome.bundle.exportedReferences)} refs (${String(outcome.uploadedFiles)} files${outcome.invalidated ? ", CloudFront invalidated" : ""}).`,
      );
      await refreshAll();
      setPublishStatus(await getPublishStatus());
    } catch (error) {
      setStatusError(error instanceof Error ? error.message : String(error));
    } finally {
      manualPublishingRef.current = false;
      setPublishing(false);
    }
  }

  if (!authChecked) {
    return (
      <main className="flex min-h-screen items-center justify-center text-sm text-muted-foreground">
        Checking Pocket ID session...
      </main>
    );
  }

  if (auth === null) {
    if (isAssistantEmbed) {
      return (
        <main className="flex min-h-screen flex-col items-center justify-center gap-3 bg-background p-6 text-center">
          <Lock className="h-6 w-6 text-primary" />
          <h1 className="fn-heading text-base font-bold text-foreground">
            Sign in to use Fleet Assistant
          </h1>
          <p className="text-xs text-muted-foreground">
            Authenticate your Big Boi Studio session on the Fleet mesh, then reopen this drawer.
          </p>
          <div className="flex flex-wrap items-center justify-center gap-2">
            <a
              href="/auth/login"
              target="_blank"
              rel="noreferrer"
              className="rounded-lg bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
            >
              Sign in with Pocket ID
            </a>
            <a
              href="https://fleet.datbdo.com"
              target="_blank"
              rel="noreferrer"
              className="rounded-lg border border-border bg-popover px-3 py-1.5 text-xs font-semibold text-popover-foreground hover:border-primary"
            >
              Open Fleet
            </a>
          </div>
        </main>
      );
    }

    return (
      <main className="flex min-h-screen flex-col items-center justify-center gap-4 p-6">
        <Lock className="h-8 w-8 text-primary" />
        <h1 className="fn-heading text-xl font-bold text-foreground">Big Boi Private Studio</h1>
        <p className="text-sm text-muted-foreground">
          Authenticate with your Passkey via Pocket ID on the Fleet mesh.
        </p>
        <a
          href="/auth/login"
          className="rounded-xl bg-primary px-4 py-2 text-sm font-semibold text-primary-foreground hover:opacity-90"
        >
          Sign in with Pocket ID
        </a>
      </main>
    );
  }

  const fleetUrl = auth.fleetUrl;

  if (isAssistantEmbed) {
    return (
      <AssistantPanel
        open
        embedded
        fleetUrl={fleetUrl}
        embedContext={externalEmbedContext}
        onClose={() => undefined}
      />
    );
  }

  return (
    <div className="min-h-screen overflow-x-hidden bg-background text-input">
      <header className="border-b border-border bg-muted/95 px-4 py-3 shadow-sm">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <span className="fn-brand text-base font-bold text-foreground">Big Boi Studio</span>
            <span
              className={`rounded-full border px-2 py-0.5 text-[11px] font-semibold ${
                sseConnected
                  ? "border-success bg-popover text-input"
                  : "border-border bg-popover text-muted-foreground"
              }`}
            >
              {sseConnected ? "Live SSE" : "Connecting"}
            </span>
            {publishStatus !== null && publishStatus.enabled && (
              <span
                className={`rounded-full border px-2 py-0.5 text-[11px] font-semibold ${
                  publishStatus.state === "error"
                    ? "border-destructive bg-popover text-destructive"
                    : publishStatus.state === "scheduled" || publishStatus.state === "publishing"
                      ? "border-primary bg-popover text-primary"
                      : "border-border bg-popover text-muted-foreground"
                }`}
              >
                {publishStatus.state === "scheduled"
                  ? "Auto-publish queued"
                  : publishStatus.state === "publishing"
                    ? "Auto-publishing..."
                    : publishStatus.state === "error"
                      ? "Auto-publish failed"
                      : "Auto-publish on"}
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => setAssistantOpen((prev) => !prev)}
              className="inline-flex items-center gap-1.5 rounded-lg border border-border bg-popover px-3 py-1.5 text-xs font-semibold text-popover-foreground hover:border-primary"
            >
              <MessageSquare className="h-3.5 w-3.5 text-primary" />
              Fleet Assistant
            </button>
            <button
              type="button"
              disabled={publishing || publishStatus?.state === "publishing"}
              onClick={() => void handlePublish()}
              className="inline-flex items-center gap-1.5 rounded-lg bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
            >
              <Rocket className="h-3.5 w-3.5" />
              {publishing || publishStatus?.state === "publishing"
                ? "Publishing..."
                : publishStatus?.state === "scheduled"
                  ? "Publish Now"
                  : "Publish Public Site"}
            </button>
          </div>
        </div>
      </header>

      <nav className="border-b border-border bg-popover/70 px-4">
        <div className="mx-auto flex max-w-7xl gap-2 overflow-x-auto py-2">
          <button
            type="button"
            onClick={() => setActiveTab("posts")}
            className={`inline-flex shrink-0 items-center gap-1.5 rounded px-3 py-1.5 text-xs font-semibold ${
              activeTab === "posts"
                ? "bg-muted text-primary"
                : "text-muted-foreground hover:text-primary"
            }`}
          >
            <FileText className="h-3.5 w-3.5" />
            Posts &amp; Thoughts
          </button>
          <button
            type="button"
            onClick={() => setActiveTab("media")}
            className={`inline-flex shrink-0 items-center gap-1.5 rounded px-3 py-1.5 text-xs font-semibold ${
              activeTab === "media"
                ? "bg-muted text-primary"
                : "text-muted-foreground hover:text-primary"
            }`}
          >
            <Film className="h-3.5 w-3.5" />
            Hall of Media
            {mediaReviews.length > 0 && (
              <span className="rounded-full border border-border bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-primary">
                {String(mediaReviews.length)}
              </span>
            )}
          </button>
          <button
            type="button"
            onClick={() => setActiveTab("gallery")}
            className={`inline-flex shrink-0 items-center gap-1.5 rounded px-3 py-1.5 text-xs font-semibold ${
              activeTab === "gallery"
                ? "bg-muted text-primary"
                : "text-muted-foreground hover:text-primary"
            }`}
          >
            <Images className="h-3.5 w-3.5" />
            Gallery &amp; Images
          </button>
          <button
            type="button"
            onClick={() => setActiveTab("portfolio")}
            className={`inline-flex shrink-0 items-center gap-1.5 rounded px-3 py-1.5 text-xs font-semibold ${
              activeTab === "portfolio"
                ? "bg-muted text-primary"
                : "text-muted-foreground hover:text-primary"
            }`}
          >
            <Briefcase className="h-3.5 w-3.5" />
            Portfolio &amp; Artifacts
          </button>
          <button
            type="button"
            onClick={() => setActiveTab("resumes")}
            className={`inline-flex shrink-0 items-center gap-1.5 rounded px-3 py-1.5 text-xs font-semibold ${
              activeTab === "resumes"
                ? "bg-muted text-primary"
                : "text-muted-foreground hover:text-primary"
            }`}
          >
            <ScrollText className="h-3.5 w-3.5" />
            US Letter Resume Studio
          </button>
          <button
            type="button"
            onClick={() => setActiveTab("references")}
            className={`inline-flex shrink-0 items-center gap-1.5 rounded px-3 py-1.5 text-xs font-semibold ${
              activeTab === "references"
                ? "bg-muted text-primary"
                : "text-muted-foreground hover:text-primary"
            }`}
          >
            <Bookmark className="h-3.5 w-3.5" />
            References
          </button>
          <button
            type="button"
            onClick={() => setActiveTab("events")}
            className={`inline-flex shrink-0 items-center gap-1.5 rounded px-3 py-1.5 text-xs font-semibold ${
              activeTab === "events"
                ? "bg-muted text-primary"
                : "text-muted-foreground hover:text-primary"
            }`}
          >
            <Activity className="h-3.5 w-3.5" />
            Public Stream
            {events.length > 0 && (
              <span className="rounded-full border border-border bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-primary">
                {String(events.length)}
              </span>
            )}
          </button>
        </div>
      </nav>

      <main className="mx-auto max-w-7xl space-y-4 p-4">
        {statusBanner.length > 0 && (
          <div className="break-words rounded border border-success bg-card px-3 py-2 text-xs text-input [overflow-wrap:anywhere]">
            {statusBanner}
          </div>
        )}
        {statusError.length > 0 && (
          <div className="break-words rounded border border-destructive bg-card px-3 py-2 text-xs text-destructive [overflow-wrap:anywhere]">
            {statusError}
          </div>
        )}

        {activeTab === "posts" && (
          <BlogEditorView
            posts={posts}
            artifacts={artifacts}
            selectedId={selectedPostId}
            onSelectId={setSelectedPostId}
            onRefresh={refreshAll}
            onToast={setStatusBanner}
          />
        )}
        {activeTab === "media" && (
          <MediaView media={mediaReviews} onRefresh={refreshAll} onToast={setStatusBanner} />
        )}
        {activeTab === "gallery" && <GalleryView artifacts={artifacts} onRefresh={refreshAll} />}
        {activeTab === "portfolio" && (
          <PortfolioView portfolio={portfolio} artifacts={artifacts} onRefresh={refreshAll} />
        )}
        {activeTab === "resumes" && (
          <ResumeStudioView
            resumes={resumes}
            portfolio={portfolio}
            selectedId={selectedResumeId}
            onSelectId={setSelectedResumeId}
            onRefresh={refreshAll}
            onAskAssistant={handleAskResumeAssistant}
          />
        )}
        {activeTab === "references" && (
          <ReferencesEventsView references={references} onRefresh={refreshAll} />
        )}
        {activeTab === "events" && (
          <EventCuratorView
            events={curatedEvents}
            publicEvents={events}
            onEventsChange={applyCuratedEventsUpdate}
            onRefreshEvents={refreshEventsOnly}
            onPostPromoted={refreshAll}
            onLocalEventMutation={markLocalEventMutation}
            onToast={setStatusBanner}
          />
        )}
      </main>

      <AssistantPanel
        open={assistantOpen}
        fleetUrl={fleetUrl}
        embedContext={embedContext}
        channel={assistantChannel}
        onChannelChange={setAssistantChannel}
        refreshNonce={assistantRefreshNonce}
        onClose={() => setAssistantOpen(false)}
      />
    </div>
  );
}
