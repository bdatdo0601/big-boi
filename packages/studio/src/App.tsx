import { Lock, LogOut, Menu, MessageSquare, RefreshCw, Rocket } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent } from "react";
import { z } from "zod";

import {
  getAuthStatus,
  getFleetHooks,
  getIntegrations,
  getInterestState,
  getPortfolio,
  getPublishStatus,
  getSiteConfig,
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
  SiteConfigResponseSchema,
  VaultStatusSchema,
  type Artifact,
  type CuratedEvent,
  type FleetHooksResponse,
  type IntegrationProvider,
  type InterestStateResponse,
  type MasterPortfolio,
  type MediaReview,
  type PostDocument,
  type PublicEvent,
  type PublishStatus,
  type Reference,
  type ResumeVersion,
  type SiteConfigResponse,
  type VaultConfigResponse,
} from "./api/schema.js";
import { AssistantPanel, type StudioEmbedContext } from "./components/AssistantPanel.js";
import { BlogEditorView } from "./components/BlogEditorView.js";
import { AlertBanner, Badge } from "./components/ui.js";
import { EventCuratorView } from "./components/EventCuratorView.js";
import { FleetHooksView } from "./components/FleetHooksView.js";
import { GalleryView } from "./components/GalleryView.js";
import { IntegrationsView } from "./components/IntegrationsView.js";
import { InterestStreamView } from "./components/InterestStreamView.js";
import { MediaView } from "./components/MediaView.js";
import { PortfolioView } from "./components/PortfolioView.js";
import { ReferencesEventsView } from "./components/ReferencesEventsView.js";
import { ResumeStudioView } from "./components/ResumeStudioView.js";
import { SiteSettingsView } from "./components/SiteSettingsView.js";
import { StudioSidebar, getStudioNavItem } from "./components/StudioSidebar.js";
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
    title: z.string().default("Public Site"),
    url: z.string().default(""),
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

function isAllowedEmbedParentOrigin(origin: string, siteState: SiteConfigResponse | null): boolean {
  try {
    const parsed = new URL(origin);

    if (origin === window.location.origin) {
      return true;
    }

    if (parsed.protocol === "http:") {
      return parsed.hostname === "localhost" || parsed.hostname === "127.0.0.1";
    }

    if (parsed.protocol !== "https:") {
      return false;
    }

    const candidates = [
      ...(siteState?.effective.allowedOrigins ?? []),
      siteState?.effective.publicOrigin ?? "",
      siteState?.effective.studioUrl ?? "",
      siteState?.effective.fleetUrl ?? "",
    ];

    for (const raw of candidates) {
      const trimmed = raw.trim().replace(/\/+$/, "");

      if (trimmed.length === 0) {
        continue;
      }

      try {
        const candUrl = new URL(trimmed);

        if (origin === `${candUrl.protocol}//${candUrl.host}`) {
          return true;
        }

        const host = parsed.hostname.toLowerCase();
        const candHost = candUrl.hostname.toLowerCase();

        if (host === candHost || host.endsWith(`.${candHost}`)) {
          return true;
        }
      } catch {
        continue;
      }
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

const SIDEBAR_COLLAPSED_STORAGE_KEY = "bigboi.studio.sidebarCollapsed";

function readInitialSidebarCollapsed(): boolean {
  try {
    return window.localStorage.getItem(SIDEBAR_COLLAPSED_STORAGE_KEY) === "1";
  } catch (err) {
    console.debug("Failed to read sidebar collapse state", err);

    return false;
  }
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
  const [vaultTriageNonce, setVaultTriageNonce] = useState(0);
  const [vaultSignalsNonce, setVaultSignalsNonce] = useState(0);
  const [eventStreamRefreshNonce, setEventStreamRefreshNonce] = useState(0);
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
    title: "Public Site",
    url: "",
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
  const [fleetHooks, setFleetHooks] = useState<FleetHooksResponse | null>(null);
  const [siteState, setSiteState] = useState<SiteConfigResponse | null>(null);
  const [vaultState, setVaultState] = useState<VaultConfigResponse | null>(null);
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const [sidebarCollapsed, setSidebarCollapsed] = useState<boolean>(readInitialSidebarCollapsed);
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

  const refreshFleetHooksOnly = useCallback(async () => {
    const nextHooks = await getFleetHooks();

    setFleetHooks(nextHooks);
  }, []);

  const toggleSidebarCollapsed = useCallback(() => {
    setSidebarCollapsed((prev) => {
      const next = !prev;

      try {
        window.localStorage.setItem(SIDEBAR_COLLAPSED_STORAGE_KEY, next ? "1" : "0");
      } catch (err) {
        console.debug("Failed to persist sidebar collapse state", err);
      }

      return next;
    });
  }, []);

  const refreshSiteOnly = useCallback(async () => {
    try {
      const nextSite = await getSiteConfig();

      setSiteState(nextSite);
    } catch (err) {
      console.debug("Site config unavailable", err);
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
        nextFleetHooks,
        nextSite,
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
        getFleetHooks().catch((err) => {
          console.debug("Fleet hooks unavailable", err);

          return null;
        }),
        getSiteConfig().catch((err) => {
          console.debug("Site config unavailable", err);

          return null;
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

      if (nextFleetHooks !== null) {
        setFleetHooks(nextFleetHooks);
      }

      if (nextSite !== null) {
        setSiteState(nextSite);
      }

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

    function handleContentMutationSse(): void {
      scheduleRefreshAll();
      setEventStreamRefreshNonce((prev) => prev + 1);
    }

    function handleEventsSse(): void {
      setEventStreamRefreshNonce((prev) => prev + 1);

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
    source.addEventListener("post.updated", handleContentMutationSse);
    source.addEventListener("post.deleted", scheduleRefreshAll);
    source.addEventListener("doc.updated", handleContentMutationSse);
    source.addEventListener("media.updated", scheduleRefreshAll);
    source.addEventListener("obsidian.synced", scheduleRefreshAll);
    source.addEventListener("artifact.updated", scheduleRefreshAll);
    source.addEventListener("reference.saved", handleContentMutationSse);
    source.addEventListener("portfolio.updated", handleContentMutationSse);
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
    source.addEventListener("vault.triage.updated", () => {
      setVaultTriageNonce((prev) => prev + 1);
    });
    source.addEventListener("vault.signals.updated", () => {
      setVaultSignalsNonce((prev) => prev + 1);
    });
    source.addEventListener("config.site.updated", (event) => {
      try {
        const parsed = SiteConfigResponseSchema.safeParse(JSON.parse(event.data));

        if (parsed.success) {
          setSiteState(parsed.data);
        }
      } catch (err) {
        console.debug("Ignored malformed config.site.updated SSE payload", err);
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

    const isAllowed = (origin: string): boolean => isAllowedEmbedParentOrigin(origin, siteState);

    const onMessage = (event: MessageEvent): void => {
      if (event.source !== window.parent || !isAllowed(event.origin)) {
        return;
      }

      const parsed = EmbedContextEventSchema.safeParse(event.data);

      if (parsed.success) {
        setExternalEmbedContext(parsed.data.context);
      }
    };

    window.addEventListener("message", onMessage);

    if (window.parent !== window) {
      const targetOrigin = resolveAllowedParentOrigin(document.referrer, isAllowed);

      if (targetOrigin !== null) {
        window.parent.postMessage({ type: "fleet:embed-ready" }, targetOrigin);
      }
    }

    return () => {
      window.removeEventListener("message", onMessage);
    };
  }, [isAssistantEmbed, siteState]);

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

    if (activeTab === "mcp-skills") {
      return {
        plugin: "big-boi",
        view: "studio_mcp_skills",
        title: "MCP & Skills",
        url: tabUrl,
        summary:
          fleetHooks !== null
            ? `${String(fleetHooks.mcpServers.length)} MCP servers, ${String(fleetHooks.skills.length)} skills`
            : "MCP servers, skills, and Fleet hooks",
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
    fleetHooks,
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
              href="/_fleet/auth/login"
              target="_blank"
              rel="noreferrer"
              className="btn btn-sm btn-primary"
            >
              Sign in via Fleet SSO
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
          Authenticate with your Passkey via Fleet Core Edge SSO.
        </p>
        <a
          href={buildStudioLoginHref(window.location.pathname, window.location.search)}
          className="btn btn-primary"
        >
          Sign in via Fleet SSO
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

  const activeNavItem = getStudioNavItem(activeTab);
  const ActiveNavIcon = activeNavItem.icon;

  return (
    <div className="min-h-screen overflow-x-clip bg-background text-foreground lg:flex">
      <StudioSidebar
        activeTab={activeTab}
        collapsed={sidebarCollapsed}
        mobileOpen={mobileNavOpen}
        sseConnected={sseConnected}
        publishStatus={publishStatus}
        badges={{
          mediaCount: mediaReviews.length,
          eventsCount: events.length,
          interestCount: interestState?.mergedItems.length,
          integrationsCount: integrations.length,
          mcpServerCount: fleetHooks?.mcpServers.length,
          vaultEnabled: vaultState?.status.enabled,
        }}
        onToggleCollapse={toggleSidebarCollapsed}
        onCloseMobile={() => setMobileNavOpen(false)}
        onSelectTab={handleTabClick}
      />

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-20 border-b border-border bg-muted/95 px-4 py-2.5 shadow-sm backdrop-blur-sm">
          <div className="mx-auto flex max-w-7xl items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-2.5">
              <button
                type="button"
                onClick={() => setMobileNavOpen(true)}
                aria-label="Open navigation menu"
                aria-expanded={mobileNavOpen}
                className="btn btn-sm min-h-[40px] min-w-[40px] px-2 lg:hidden"
              >
                <Menu className="h-4 w-4" />
              </button>

              <div className="flex min-w-0 items-center gap-2">
                <ActiveNavIcon className="h-4 w-4 shrink-0 text-accent-text" />
                <span className="truncate text-sm font-semibold text-foreground">
                  {activeNavItem.label}
                </span>
              </div>

              <span className="lg:hidden">
                <Badge variant={sseConnected ? "ok" : "neutral"}>
                  {sseConnected ? "SSE" : "..."}
                </Badge>
              </span>
            </div>

            <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
              <button
                type="button"
                onClick={() => setAssistantOpen((prev) => !prev)}
                className="btn btn-sm"
              >
                <MessageSquare className="h-3.5 w-3.5 text-accent-text" />
                <span className="hidden sm:inline">Fleet Assistant</span>
                <span className="sm:hidden">Assistant</span>
              </button>
              <button
                type="button"
                disabled={publishing || publishStatus?.state === "publishing"}
                onClick={() => void handlePublish()}
                className="btn btn-sm btn-primary"
              >
                <Rocket className="h-3.5 w-3.5" />
                <span className="hidden sm:inline">
                  {publishing || publishStatus?.state === "publishing"
                    ? "Publishing..."
                    : publishStatus?.state === "scheduled"
                      ? "Publish Now"
                      : "Publish Public Site"}
                </span>
                <span className="sm:hidden">
                  {publishing || publishStatus?.state === "publishing" ? "..." : "Publish"}
                </span>
              </button>
              <button
                type="button"
                disabled={loggingOut}
                onClick={() => void handleLogout()}
                aria-label="Logout"
                className="btn btn-sm"
              >
                <LogOut className="h-3.5 w-3.5" />
                <span className="hidden sm:inline">{loggingOut ? "Signing out..." : "Logout"}</span>
              </button>
            </div>
          </div>
        </header>

        <main className="mx-auto w-full min-w-0 max-w-7xl flex-1 space-y-4 p-4">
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
            <ReferencesEventsView
              references={references}
              publicOrigin={siteState?.effective.publicOrigin}
              studioUrl={siteState?.effective.studioUrl}
              onRefresh={refreshAll}
            />
          )}
          {activeTab === "events" && (
            <EventCuratorView
              events={curatedEvents}
              publicEvents={events}
              publicSiteLabel={siteState?.effective.siteTitle || undefined}
              refreshNonce={eventStreamRefreshNonce}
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
          {activeTab === "mcp-skills" && (
            <FleetHooksView
              data={fleetHooks}
              fleetUrl={fleetUrl}
              onRefresh={refreshFleetHooksOnly}
              onNavigateTab={navigateToTab}
            />
          )}
          {activeTab === "site" && (
            <SiteSettingsView
              state={siteState}
              onStateChange={setSiteState}
              onRefresh={refreshSiteOnly}
              onToast={setStatusBanner}
            />
          )}
          {activeTab === "vault" && (
            <VaultSettingsView
              state={vaultState}
              triageNonce={vaultTriageNonce}
              signalsNonce={vaultSignalsNonce}
              onStateChange={setVaultState}
              onRefresh={refreshVaultOnly}
              onToast={setStatusBanner}
              onOpenAssistant={(channel) => {
                setAssistantChannel(channel.trim() || "inbox");
                setAssistantOpen(true);
              }}
            />
          )}
        </main>
      </div>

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
