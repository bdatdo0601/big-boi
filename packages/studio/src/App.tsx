import {
  Activity,
  Bookmark,
  Briefcase,
  FileText,
  Film,
  FolderKey,
  Images,
  Lock,
  LogOut,
  MessageSquare,
  Plug,
  RefreshCw,
  Rocket,
  Rss,
  ScrollText,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent } from "react";
import { z } from "zod";

import {
  getAuthStatus,
  getIntegrations,
  getInterestState,
  getPortfolio,
  getPublishStatus,
  getVaultConfig,
  listArtifacts,
  listCuratedEvents,
  listMediaReviews,
  listPosts,
  listPublicEventsPreview,
  listReferences,
  listResumes,
  logout,
  publishSiteNow,
  sendAssistantMessage,
  setAuthExpiredHandler,
  type AuthMeResponse,
} from "./api/client.js";
import {
  PublishStatusSchema,
  VaultStatusSchema,
  type Artifact,
  type CuratedEvent,
  type IntegrationProvider,
  type InterestStateResponse,
  type MasterPortfolio,
  type MediaReview,
  type PostDocument,
  type PublicEvent,
  type PublishStatus,
  type Reference,
  type ResumeVersion,
  type VaultConfigResponse,
} from "./api/schema.js";
import { AssistantPanel, type StudioEmbedContext } from "./components/AssistantPanel.js";
import { BlogEditorView } from "./components/BlogEditorView.js";
import { AlertBanner, Badge, tabBtnCls } from "./components/ui.js";
import { EventCuratorView } from "./components/EventCuratorView.js";
import { GalleryView } from "./components/GalleryView.js";
import { IntegrationsView } from "./components/IntegrationsView.js";
import { InterestStreamView } from "./components/InterestStreamView.js";
import { MediaView } from "./components/MediaView.js";
import { PortfolioView } from "./components/PortfolioView.js";
import { ReferencesEventsView } from "./components/ReferencesEventsView.js";
import { ResumeStudioView } from "./components/ResumeStudioView.js";
import { VaultSettingsView } from "./components/VaultSettingsView.js";
import { resolveAllowedParentOrigin } from "./lib/safeUrl.js";
import {
  buildStudioLoginHref,
  isAssistantEmbedPath,
  resolveStudioRoute,
  studioTabPath,
  type StudioTab,
} from "./lib/studioRoutes.js";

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

interface InitialOAuthBanner {
  readonly banner: string;
  readonly error: string;
}

function initialOAuthBanner(search: string): InitialOAuthBanner {
  const params = new URLSearchParams(search);
  const gsuite = params.get("gsuite");
  const github = params.get("github");

  if (gsuite === "connected") {
    return { banner: "Connected Google Workspace account via OAuth.", error: "" };
  }

  if (gsuite === "error") {
    return { banner: "", error: "Google Workspace OAuth failed or was cancelled." };
  }

  if (github === "connected") {
    return { banner: "Connected GitHub account via OAuth.", error: "" };
  }

  if (github === "error") {
    return { banner: "", error: "GitHub OAuth failed or was cancelled." };
  }

  return { banner: "", error: "" };
}

export function App() {
  const isAssistantEmbed = isAssistantEmbedPath(window.location.pathname);
  const [auth, setAuth] = useState<AuthMeResponse | null>(null);
  const [authChecked, setAuthChecked] = useState(false);

  const [activeTab, setActiveTab] = useState<StudioTab>(
    () => resolveStudioRoute(window.location.pathname, window.location.search).tab,
  );

  const [selectedPostId, setSelectedPostId] = useState<string | null>(null);
  const [selectedResumeId, setSelectedResumeId] = useState<string | null>(null);
  const [assistantOpen, setAssistantOpen] = useState(false);
  const [assistantChannel, setAssistantChannel] = useState("general");
  const [assistantRefreshNonce, setAssistantRefreshNonce] = useState(0);
  const [sseConnected, setSseConnected] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [publishStatus, setPublishStatus] = useState<PublishStatus | null>(null);

  const [statusBanner, setStatusBanner] = useState<string>(
    () => initialOAuthBanner(window.location.search).banner,
  );

  const [statusError, setStatusError] = useState<string>(
    () => initialOAuthBanner(window.location.search).error,
  );

  const [authError, setAuthError] = useState<string>("");
  const [loadError, setLoadError] = useState<string>("");
  const [loggingOut, setLoggingOut] = useState(false);
  const manualPublishingRef = useRef<boolean>(false);
  const refreshSeqRef = useRef(0);
  const authExpiredRef = useRef(false);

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
  const [interestState, setInterestState] = useState<InterestStateResponse | null>(null);
  const [integrations, setIntegrations] = useState<IntegrationProvider[]>([]);
  const [vaultState, setVaultState] = useState<VaultConfigResponse | null>(null);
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

  const refreshInterestOnly = useCallback(async () => {
    const nextInterest = await getInterestState();

    setInterestState(nextInterest);
  }, []);

  const refreshIntegrationsOnly = useCallback(async () => {
    try {
      const nextIntegrations = await getIntegrations();

      setIntegrations(nextIntegrations);
    } catch (err) {
      console.debug("Integrations unavailable", err);
    }
  }, []);

  const refreshVaultOnly = useCallback(async () => {
    try {
      const nextVault = await getVaultConfig();

      setVaultState(nextVault);
    } catch (err) {
      console.debug("Vault config unavailable", err);
    }
  }, []);

  const navigateToTab = useCallback((tab: StudioTab) => {
    setActiveTab(tab);

    const targetPath = studioTabPath(tab);

    if (
      window.location.pathname !== targetPath ||
      window.location.search.length > 0 ||
      window.location.hash.length > 0
    ) {
      window.history.pushState(null, "", targetPath);
    }
  }, []);

  const handleTabClick = useCallback(
    (event: MouseEvent<HTMLAnchorElement>, tab: StudioTab) => {
      if (
        event.defaultPrevented ||
        event.button !== 0 ||
        event.metaKey ||
        event.ctrlKey ||
        event.shiftKey ||
        event.altKey
      ) {
        return;
      }

      event.preventDefault();
      navigateToTab(tab);
    },
    [navigateToTab],
  );

  useEffect(() => {
    if (isAssistantEmbed) {
      return;
    }

    const resolved = resolveStudioRoute(window.location.pathname, window.location.search);
    const params = new URLSearchParams(window.location.search);
    const hasOAuthStatus = params.has("gsuite") || params.has("github");

    if (hasOAuthStatus) {
      params.delete("gsuite");
      params.delete("github");
      const cleanQs = params.toString();
      const targetSearch = cleanQs.length > 0 ? `?${cleanQs}` : "";

      window.history.replaceState(
        null,
        "",
        `${resolved.canonicalPath}${targetSearch}${window.location.hash}`,
      );

      return;
    }

    if (resolved.needsReplace) {
      window.history.replaceState(
        null,
        "",
        `${resolved.canonicalPath}${window.location.search}${window.location.hash}`,
      );
    }
  }, [isAssistantEmbed]);

  useEffect(() => {
    if (isAssistantEmbed) {
      return;
    }

    const onPopState = (): void => {
      const resolved = resolveStudioRoute(window.location.pathname, window.location.search);

      setActiveTab(resolved.tab);

      if (resolved.needsReplace) {
        window.history.replaceState(
          null,
          "",
          `${resolved.canonicalPath}${window.location.search}${window.location.hash}`,
        );
      }
    };

    window.addEventListener("popstate", onPopState);

    return () => {
      window.removeEventListener("popstate", onPopState);
    };
  }, [isAssistantEmbed]);

  const refreshAll = useCallback(async () => {
    const seq = ++refreshSeqRef.current;

    try {
      const [
        nextPosts,
        nextPortfolio,
        nextArtifacts,
        nextResumes,
        nextRefs,
        nextEvents,
        nextCuratedEvents,
        nextMedia,
        nextInterest,
        nextIntegrations,
        nextVault,
      ] = await Promise.all([
        listPosts(),
        getPortfolio(),
        listArtifacts(),
        listResumes(),
        listReferences(),
        listPublicEventsPreview(),
        listCuratedEvents(),
        listMediaReviews(),
        getInterestState(),
        getIntegrations().catch((err) => {
          console.debug("Integrations unavailable", err);
          const fallback: IntegrationProvider[] = [];

          return fallback;
        }),
        getVaultConfig().catch((err) => {
          console.debug("Vault config unavailable", err);

          return null;
        }),
      ]);

      if (seq !== refreshSeqRef.current || authExpiredRef.current) {
        return;
      }

      setPosts(nextPosts);
      setPortfolio(nextPortfolio);
      setArtifacts(nextArtifacts);
      setResumes(nextResumes);
      setReferences(nextRefs);
      setEvents(nextEvents);
      setCuratedEvents(nextCuratedEvents);
      setMediaReviews(nextMedia);
      setInterestState(nextInterest);
      setIntegrations(nextIntegrations);
      setLoadError("");

      if (nextVault !== null) {
        setVaultState(nextVault);
      }
    } catch (error) {
      if (seq === refreshSeqRef.current && !authExpiredRef.current) {
        setLoadError(error instanceof Error ? error.message : String(error));
      }

      throw error;
    }
  }, []);

  const loadSession = useCallback(async () => {
    setAuthChecked(false);
    setAuthError("");
    setLoadError("");

    try {
      const status = await getAuthStatus();
      authExpiredRef.current = status === null;
      setAuth(status);
      setAuthChecked(true);

      if (status !== null) {
        await Promise.all([
          refreshAll().catch((err) => {
            console.debug("Initial refreshAll failed", err);
          }),
          getPublishStatus()
            .then(setPublishStatus)
            .catch((err) => {
              console.debug("Publish status unavailable", err);
            }),
        ]);
      }
    } catch (error) {
      setAuth(null);
      setAuthChecked(true);
      setAuthError(error instanceof Error ? error.message : String(error));
    }
  }, [refreshAll]);

  useEffect(() => {
    setAuthExpiredHandler(() => {
      authExpiredRef.current = true;
      refreshSeqRef.current += 1;
      setAuth(null);
      setAuthChecked(true);
      setSseConnected(false);
      setLoadError("");
      setAuthError("");
    });

    return () => {
      setAuthExpiredHandler(null);
    };
  }, []);

  useEffect(() => {
    void loadSession();
  }, [loadSession]);

  useEffect(() => {
    if (auth === null) {
      return;
    }

    let sseEventsTimer: ReturnType<typeof setTimeout> | null = null;
    let sseRefreshAllTimer: ReturnType<typeof setTimeout> | null = null;

    function scheduleRefreshAll(): void {
      if (sseRefreshAllTimer !== null) {
        clearTimeout(sseRefreshAllTimer);
      }

      sseRefreshAllTimer = setTimeout(() => {
        sseRefreshAllTimer = null;
        void refreshAll().catch((err) => {
          console.debug("SSE refreshAll failed", err);
        });
      }, 200);
    }

    function handleEventsSse(): void {
      if (Date.now() < suppressEventsSseUntilRef.current) {
        return;
      }

      if (sseEventsTimer !== null) {
        clearTimeout(sseEventsTimer);
      }

      sseEventsTimer = setTimeout(() => {
        sseEventsTimer = null;
        void refreshEventsOnly().catch((err) => {
          console.debug("SSE refreshEventsOnly failed", err);
        });
      }, 250);
    }

    const source = new EventSource("/api/sse");
    source.addEventListener("ready", () => setSseConnected(true));
    source.addEventListener("post.updated", scheduleRefreshAll);
    source.addEventListener("post.deleted", scheduleRefreshAll);
    source.addEventListener("doc.updated", scheduleRefreshAll);
    source.addEventListener("media.updated", scheduleRefreshAll);
    source.addEventListener("obsidian.synced", scheduleRefreshAll);
    source.addEventListener("artifact.updated", scheduleRefreshAll);
    source.addEventListener("reference.saved", scheduleRefreshAll);
    source.addEventListener("portfolio.updated", scheduleRefreshAll);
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

      scheduleRefreshAll();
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
      scheduleRefreshAll();
      void getPublishStatus()
        .then(setPublishStatus)
        .catch((err) => {
          console.debug("Failed refreshing publish status", err);
        });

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
    source.addEventListener("interest.updated", () => {
      void refreshInterestOnly().catch((err) => {
        console.debug("SSE refreshInterestOnly failed", err);
      });
    });
    source.addEventListener("vault.status", (event) => {
      try {
        const parsed = VaultStatusSchema.safeParse(JSON.parse(event.data));

        if (parsed.success) {
          setVaultState((prev) =>
            prev !== null
              ? {
                  ...prev,
                  effective: parsed.data.effective,
                  source: parsed.data.source,
                  configSource: parsed.data.configSource,
                  status: parsed.data,
                }
              : null,
          );
        }
      } catch (err) {
        console.debug("Ignored malformed vault.status SSE payload", err);
      }
    });
    source.onerror = () => setSseConnected(false);

    return () => {
      if (sseEventsTimer !== null) {
        clearTimeout(sseEventsTimer);
      }

      if (sseRefreshAllTimer !== null) {
        clearTimeout(sseRefreshAllTimer);
      }

      source.close();
    };
  }, [auth, refreshAll, refreshEventsOnly, refreshInterestOnly]);

  useEffect(() => {
    if (!isAssistantEmbed) {
      return;
    }

    const onMessage = (event: MessageEvent): void => {
      if (event.source !== window.parent || !isAllowedEmbedParentOrigin(event.origin)) {
        return;
      }

      const parsed = EmbedContextEventSchema.safeParse(event.data);

      if (parsed.success) {
        setExternalEmbedContext(parsed.data.context);
      }
    };

    window.addEventListener("message", onMessage);

    if (window.parent !== window) {
      const targetOrigin = resolveAllowedParentOrigin(
        document.referrer,
        isAllowedEmbedParentOrigin,
      );

      if (targetOrigin !== null) {
        window.parent.postMessage({ type: "fleet:embed-ready" }, targetOrigin);
      }
    }

    return () => {
      window.removeEventListener("message", onMessage);
    };
  }, [isAssistantEmbed]);

  const embedContext = useMemo<StudioEmbedContext>(() => {
    const origin = window.location.origin;
    const tabUrl = `${origin}${studioTabPath(activeTab)}`;

    if (activeTab === "posts") {
      const post = posts.find((p) => p.frontmatter.id === selectedPostId) ?? posts[0];

      return {
        plugin: "big-boi",
        view: "studio_posts",
        title: post !== undefined ? post.frontmatter.title : "Posts & Thoughts",
        url: tabUrl,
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
        url: tabUrl,
        entity_id: rv?.id,
        summary: rv?.jdText?.slice(0, 240),
      };
    }

    if (activeTab === "gallery") {
      return {
        plugin: "big-boi",
        view: "studio_gallery",
        title: "Gallery & Images",
        url: tabUrl,
        summary: `${String(artifacts.length)} stored artifacts`,
      };
    }

    if (activeTab === "portfolio") {
      return {
        plugin: "big-boi",
        view: "studio_portfolio",
        title: portfolio?.basic.name ?? "Master Portfolio",
        url: tabUrl,
        entity_id: "master",
        summary: portfolio?.basic.summary,
      };
    }

    if (activeTab === "media") {
      return {
        plugin: "big-boi",
        view: "studio_media",
        title: "Hall of Media",
        url: tabUrl,
        summary: `${String(mediaReviews.length)} tracked media items`,
      };
    }

    if (activeTab === "events") {
      return {
        plugin: "big-boi",
        view: "studio_events",
        title: "Public Stream",
        url: tabUrl,
        summary: `${String(events.length)} public events, ${String(curatedEvents.length)} stored`,
      };
    }

    if (activeTab === "interest") {
      return {
        plugin: "big-boi",
        view: "studio_interest",
        title: "Interest Stream",
        url: tabUrl,
        summary:
          interestState !== null
            ? `${String(interestState.mergedItems.length)} stream items`
            : "Interest stream",
      };
    }

    if (activeTab === "integrations") {
      return {
        plugin: "big-boi",
        view: "studio_integrations",
        title: "Integrations",
        url: tabUrl,
        summary: `${String(integrations.length)} configured integration groups`,
      };
    }

    if (activeTab === "vault") {
      return {
        plugin: "big-boi",
        view: "studio_vault",
        title: "Personal Vault",
        url: tabUrl,
        summary:
          vaultState !== null
            ? `${vaultState.status.enabled ? "enabled" : "disabled"}, ${String(vaultState.status.index.fileCount)} notes indexed`
            : "Personal vault settings",
      };
    }

    return {
      plugin: "big-boi",
      view: "studio_references",
      title: "References",
      url: tabUrl,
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
    interestState,
    integrations.length,
    vaultState,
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

  async function handleLogout() {
    if (loggingOut) {
      return;
    }

    setLoggingOut(true);

    try {
      await logout();
      authExpiredRef.current = true;
      refreshSeqRef.current += 1;
      setAuth(null);
      setSseConnected(false);
      setLoadError("");
    } catch (error) {
      setStatusError(error instanceof Error ? error.message : String(error));
    } finally {
      setLoggingOut(false);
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
    if (authError.length > 0) {
      return (
        <main className="flex min-h-screen flex-col items-center justify-center gap-4 p-6">
          <div className="w-full max-w-md">
            <AlertBanner variant="danger">
              <span>Failed to verify Pocket ID session: {authError}</span>
              <button
                type="button"
                onClick={() => void loadSession()}
                className="btn btn-sm btn-primary"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                Retry
              </button>
            </AlertBanner>
          </div>
        </main>
      );
    }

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
              className="btn btn-sm btn-primary"
            >
              Sign in with Pocket ID
            </a>
            <a
              href="https://fleet.datbdo.com"
              target="_blank"
              rel="noreferrer"
              className="btn btn-sm"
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
          href={buildStudioLoginHref(window.location.pathname, window.location.search)}
          className="btn btn-primary"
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
    <div className="min-h-screen overflow-x-hidden bg-background text-foreground">
      <header className="border-b border-border bg-muted/95 px-4 py-3 shadow-sm">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <span className="fn-brand text-base font-bold text-foreground">Big Boi Studio</span>
            <Badge variant={sseConnected ? "ok" : "neutral"}>
              {sseConnected ? "Live SSE" : "Connecting"}
            </Badge>
            {publishStatus !== null && publishStatus.enabled && (
              <Badge
                variant={
                  publishStatus.state === "error"
                    ? "danger"
                    : publishStatus.state === "scheduled" || publishStatus.state === "publishing"
                      ? "warn"
                      : "neutral"
                }
              >
                {publishStatus.state === "scheduled"
                  ? "Auto-publish queued"
                  : publishStatus.state === "publishing"
                    ? "Auto-publishing..."
                    : publishStatus.state === "error"
                      ? "Auto-publish failed"
                      : "Auto-publish on"}
              </Badge>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => setAssistantOpen((prev) => !prev)}
              className="btn btn-sm"
            >
              <MessageSquare className="h-3.5 w-3.5 text-accent-text" />
              Fleet Assistant
            </button>
            <button
              type="button"
              disabled={publishing || publishStatus?.state === "publishing"}
              onClick={() => void handlePublish()}
              className="btn btn-sm btn-primary"
            >
              <Rocket className="h-3.5 w-3.5" />
              {publishing || publishStatus?.state === "publishing"
                ? "Publishing..."
                : publishStatus?.state === "scheduled"
                  ? "Publish Now"
                  : "Publish Public Site"}
            </button>
            <button
              type="button"
              disabled={loggingOut}
              onClick={() => void handleLogout()}
              className="btn btn-sm"
            >
              <LogOut className="h-3.5 w-3.5" />
              {loggingOut ? "Signing out..." : "Logout"}
            </button>
          </div>
        </div>
      </header>

      <nav className="border-b border-border bg-popover/70 px-4">
        <div className="mx-auto flex max-w-7xl gap-1.5 overflow-x-auto py-2">
          <a
            href={studioTabPath("posts")}
            aria-current={activeTab === "posts" ? "page" : undefined}
            onClick={(event) => handleTabClick(event, "posts")}
            className={tabBtnCls(activeTab === "posts")}
          >
            <FileText className="h-3.5 w-3.5" />
            Posts &amp; Thoughts
          </a>
          <a
            href={studioTabPath("media")}
            aria-current={activeTab === "media" ? "page" : undefined}
            onClick={(event) => handleTabClick(event, "media")}
            className={tabBtnCls(activeTab === "media")}
          >
            <Film className="h-3.5 w-3.5" />
            Hall of Media
            {mediaReviews.length > 0 && <Badge variant="info">{String(mediaReviews.length)}</Badge>}
          </a>
          <a
            href={studioTabPath("gallery")}
            aria-current={activeTab === "gallery" ? "page" : undefined}
            onClick={(event) => handleTabClick(event, "gallery")}
            className={tabBtnCls(activeTab === "gallery")}
          >
            <Images className="h-3.5 w-3.5" />
            Gallery &amp; Images
          </a>
          <a
            href={studioTabPath("portfolio")}
            aria-current={activeTab === "portfolio" ? "page" : undefined}
            onClick={(event) => handleTabClick(event, "portfolio")}
            className={tabBtnCls(activeTab === "portfolio")}
          >
            <Briefcase className="h-3.5 w-3.5" />
            Portfolio &amp; Artifacts
          </a>
          <a
            href={studioTabPath("resumes")}
            aria-current={activeTab === "resumes" ? "page" : undefined}
            onClick={(event) => handleTabClick(event, "resumes")}
            className={tabBtnCls(activeTab === "resumes")}
          >
            <ScrollText className="h-3.5 w-3.5" />
            US Letter Resume Studio
          </a>
          <a
            href={studioTabPath("references")}
            aria-current={activeTab === "references" ? "page" : undefined}
            onClick={(event) => handleTabClick(event, "references")}
            className={tabBtnCls(activeTab === "references")}
          >
            <Bookmark className="h-3.5 w-3.5" />
            References
          </a>
          <a
            href={studioTabPath("events")}
            aria-current={activeTab === "events" ? "page" : undefined}
            onClick={(event) => handleTabClick(event, "events")}
            className={tabBtnCls(activeTab === "events")}
          >
            <Activity className="h-3.5 w-3.5" />
            Public Stream
            {events.length > 0 && <Badge variant="info">{String(events.length)}</Badge>}
          </a>
          <a
            href={studioTabPath("interest")}
            aria-current={activeTab === "interest" ? "page" : undefined}
            onClick={(event) => handleTabClick(event, "interest")}
            className={tabBtnCls(activeTab === "interest")}
          >
            <Rss className="h-3.5 w-3.5" />
            Interest
            {interestState !== null && interestState.mergedItems.length > 0 && (
              <Badge variant="info">{String(interestState.mergedItems.length)}</Badge>
            )}
          </a>
          <a
            href={studioTabPath("integrations")}
            aria-current={activeTab === "integrations" ? "page" : undefined}
            onClick={(event) => handleTabClick(event, "integrations")}
            className={tabBtnCls(activeTab === "integrations")}
          >
            <Plug className="h-3.5 w-3.5" />
            Integrations
            {integrations.length > 0 && (
              <Badge variant="neutral">{String(integrations.length)}</Badge>
            )}
          </a>
          <a
            href={studioTabPath("vault")}
            aria-current={activeTab === "vault" ? "page" : undefined}
            onClick={(event) => handleTabClick(event, "vault")}
            className={tabBtnCls(activeTab === "vault")}
          >
            <FolderKey className="h-3.5 w-3.5" />
            Vault
            {vaultState !== null && (
              <Badge variant={vaultState.status.enabled ? "ok" : "neutral"}>
                {vaultState.status.enabled ? "on" : "off"}
              </Badge>
            )}
          </a>
        </div>
      </nav>

      <main className="mx-auto max-w-7xl space-y-4 p-4">
        {loadError.length > 0 && (
          <AlertBanner variant="danger">
            <span>Failed to load Studio data: {loadError}</span>
            <button
              type="button"
              onClick={() => {
                void refreshAll().catch((err) => {
                  console.debug("Retry refreshAll failed", err);
                });
              }}
              className="btn btn-sm btn-primary"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              Retry
            </button>
          </AlertBanner>
        )}
        {statusBanner.length > 0 && <AlertBanner variant="ok">{statusBanner}</AlertBanner>}
        {statusError.length > 0 && <AlertBanner variant="danger">{statusError}</AlertBanner>}

        {activeTab === "posts" && (
          <BlogEditorView
            posts={posts}
            artifacts={artifacts}
            curatedEvents={curatedEvents}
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
        {activeTab === "interest" && (
          <InterestStreamView
            state={interestState}
            onStateChange={setInterestState}
            onRefresh={refreshInterestOnly}
            onToast={setStatusBanner}
          />
        )}
        {activeTab === "integrations" && (
          <IntegrationsView
            providers={integrations}
            fleetUrl={fleetUrl}
            onRefresh={refreshIntegrationsOnly}
            onNavigateTab={navigateToTab}
            onToast={setStatusBanner}
          />
        )}
        {activeTab === "vault" && (
          <VaultSettingsView
            state={vaultState}
            onStateChange={setVaultState}
            onRefresh={refreshVaultOnly}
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
