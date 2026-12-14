import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Ban,
  ExternalLink,
  Eye,
  EyeOff,
  Radio,
  RefreshCw,
  Send,
  Sparkles,
  Trash2,
  X,
} from "lucide-react";

import {
  deleteCuratedEvent,
  disconnectXOAuth,
  getBlueskyStatus,
  getFleetBusEvents,
  getXStatus,
  patchCuratedEvent,
  promoteEventToThought,
  triggerBlueskyPull,
  triggerXPull,
} from "../api/client.js";
import type {
  BlueskyDiagnostics,
  CuratedEvent,
  FleetBusEvent,
  FleetStreamConfig,
  FleetStreamRule,
  PublicEvent,
  XDiagnostics,
} from "../api/schema.js";
import {
  FleetStreamPanel,
  findMatchingMuteForType,
  type PendingTypeAction,
} from "./FleetStreamPanel.js";

export interface EventCuratorViewProps {
  readonly events: readonly CuratedEvent[];
  readonly publicEvents: readonly PublicEvent[];
  readonly publicSiteLabel?: string | undefined;
  readonly refreshNonce?: number | undefined;
  readonly onEventsChange: (events: CuratedEvent[]) => void;
  readonly onRefreshEvents: () => Promise<void>;
  readonly onPostPromoted?: (() => Promise<void>) | undefined;
  readonly onLocalEventMutation: () => void;
  readonly onToast: (message: string) => void;
}

type FeedTab = "preview" | "all";

export type EventDisposition =
  | "public"
  | "hidden_manual"
  | "muted"
  | "private_excluded"
  | "not_allowed";

interface UnifiedTimelineItem {
  readonly key: string;
  readonly origin: "stored" | "fleet";
  readonly eventType: string;
  readonly isPublic: boolean;
  readonly isPrivate: boolean;
  readonly title: string;
  readonly summary: string | undefined;
  readonly source: string;
  readonly actor: string | undefined;
  readonly timestamp: string;
  readonly url: string | undefined;
  readonly storedEvent: CuratedEvent | undefined;
}

function compareTimestampDesc(a: string, b: string): number {
  const ta = Date.parse(a);
  const tb = Date.parse(b);

  if (Number.isFinite(ta) && Number.isFinite(tb) && ta !== tb) {
    return tb - ta;
  }

  return b.localeCompare(a);
}

function extractFleetEventUrl(fe: FleetBusEvent): string | undefined {
  const rawUrl = fe.payload?.url ?? fe.payload?.html_url;

  return rawUrl !== undefined && rawUrl.length > 0 ? rawUrl : undefined;
}

function isFleetEventPrivate(fe: FleetBusEvent): boolean {
  if (fe.visibility?.trim().toLowerCase() === "private") {
    return true;
  }

  if (fe.payload?.repo_private === true) {
    return true;
  }

  return (fe.payload?.visibility ?? "").trim().toLowerCase() === "private";
}

function formatXAuthModeLabel(authMode: string): string {
  switch (authMode) {
    case "oauth2":
      return "OAuth 2.0";
    case "oauth2_unconnected":
      return "OAuth 2.0 (Not connected)";
    case "bearer":
      return "Bearer";
    default:
      return "Not configured";
  }
}

export function classifyEventDisposition(
  item: {
    readonly isPublic: boolean;
    readonly isPrivate: boolean;
    readonly eventType: string;
    readonly storedEvent: CuratedEvent | undefined;
  },
  streamConfig: FleetStreamConfig | null,
): EventDisposition {
  if (item.isPublic) {
    return "public";
  }

  if (item.storedEvent?.ruleAction === "dismissed") {
    return "hidden_manual";
  }

  if (
    streamConfig !== null &&
    findMatchingMuteForType(streamConfig.mutes, streamConfig.rules, item.eventType)
  ) {
    return "muted";
  }

  if ((streamConfig?.exclude_private ?? true) && item.isPrivate) {
    return "private_excluded";
  }

  return "not_allowed";
}

interface DispositionBadgeMeta {
  readonly label: string;
  readonly className: string;
}

function dispositionBadgeMeta(disposition: EventDisposition): DispositionBadgeMeta {
  switch (disposition) {
    case "public":
      return { label: "Public", className: "badge-ok" };
    case "hidden_manual":
      return { label: "Hidden (Manual)", className: "badge-neutral" };
    case "muted":
      return { label: "Muted", className: "badge-danger" };
    case "private_excluded":
      return { label: "Private (Excluded)", className: "badge-neutral" };
    case "not_allowed":
      return { label: "Not in allowlist", className: "badge-warn" };
  }
}

export function EventCuratorView(props: EventCuratorViewProps): React.ReactElement {
  const {
    events,
    publicEvents,
    refreshNonce,
    onEventsChange,
    onRefreshEvents,
    onPostPromoted,
    onLocalEventMutation,
    onToast,
  } = props;

  const [busyId, setBusyId] = useState<string | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [rightTab, setRightTab] = useState<FeedTab>("preview");
  const [blueskyStatus, setBlueskyStatus] = useState<BlueskyDiagnostics | null>(null);
  const [pullingBluesky, setPullingBluesky] = useState(false);
  const [xStatus, setXStatus] = useState<XDiagnostics | null>(null);
  const [pullingX, setPullingX] = useState(false);
  const [disconnectingX, setDisconnectingX] = useState(false);

  const [selectedEventType, setSelectedEventType] = useState<string | null>(null);
  const [pendingTypeAction, setPendingTypeAction] = useState<PendingTypeAction | null>(null);
  const actionNonceRef = useRef(0);

  const [streamConfig, setStreamConfig] = useState<FleetStreamConfig | null>(null);
  const [fleetEvents, setFleetEvents] = useState<FleetBusEvent[]>([]);
  const [typedFleetEvents, setTypedFleetEvents] = useState<FleetBusEvent[]>([]);
  const [fleetBusAvailable, setFleetBusAvailable] = useState(false);
  const [fleetBusReason, setFleetBusReason] = useState<string | null>(null);

  const curatedById = useMemo(() => {
    const byId = new Map<string, CuratedEvent>();

    for (const ev of events) {
      byId.set(ev.id, ev);
    }

    return byId;
  }, [events]);

  const ruleById = useMemo(() => {
    const byId = new Map<string, FleetStreamRule>();

    for (const rule of streamConfig?.rules ?? []) {
      byId.set(rule.id, rule);
    }

    return byId;
  }, [streamConfig?.rules]);

  const mergedFleetEvents = useMemo((): readonly FleetBusEvent[] => {
    if (typedFleetEvents.length === 0) {
      return fleetEvents;
    }

    const byId = new Map<number, FleetBusEvent>();

    for (const fe of fleetEvents) {
      byId.set(fe.id, fe);
    }

    for (const fe of typedFleetEvents) {
      byId.set(fe.id, fe);
    }

    return Array.from(byId.values());
  }, [fleetEvents, typedFleetEvents]);

  const allTimelineItems = useMemo((): readonly UnifiedTimelineItem[] => {
    const seenFleetIds = new Set<number>();
    const combined: UnifiedTimelineItem[] = [];

    for (const ev of events) {
      if (ev.fleetEventId !== undefined && ev.fleetEventId > 0) {
        seenFleetIds.add(ev.fleetEventId);
      }

      combined.push({
        key: `stored:${ev.id}`,
        origin: "stored",
        eventType: ev.rawType || ev.kind,
        isPublic: ev.public,
        isPrivate: ev.repoPrivate === true,
        title: ev.title,
        summary: ev.summary,
        source: ev.displaySource ?? ev.source,
        actor: undefined,
        timestamp: ev.timestamp,
        url: ev.url,
        storedEvent: ev,
      });
    }

    for (const fe of mergedFleetEvents) {
      if (seenFleetIds.has(fe.id)) {
        continue;
      }

      combined.push({
        key: `fleet:${String(fe.id)}`,
        origin: "fleet",
        eventType: fe.type,
        isPublic: false,
        isPrivate: isFleetEventPrivate(fe),
        title: fe.title && fe.title.length > 0 ? fe.title : fe.type,
        summary: fe.summary,
        source: fe.source,
        actor: fe.actor,
        timestamp: fe.created_at,
        url: extractFleetEventUrl(fe),
        storedEvent: undefined,
      });
    }

    combined.sort((a, b) => compareTimestampDesc(a.timestamp, b.timestamp));

    return combined;
  }, [events, mergedFleetEvents]);

  const filteredPublicEvents = useMemo((): readonly PublicEvent[] => {
    if (selectedEventType === null) {
      return publicEvents;
    }

    const out: PublicEvent[] = [];

    for (const evt of publicEvents) {
      const rawType = curatedById.get(evt.id)?.rawType ?? evt.type;

      if (rawType === selectedEventType) {
        out.push(evt);
      }
    }

    return out;
  }, [publicEvents, curatedById, selectedEventType]);

  const filteredAllTimelineItems = useMemo((): readonly UnifiedTimelineItem[] => {
    if (selectedEventType === null) {
      return allTimelineItems;
    }

    const out: UnifiedTimelineItem[] = [];

    for (const item of allTimelineItems) {
      if (item.eventType === selectedEventType) {
        out.push(item);
      }
    }

    return out;
  }, [allTimelineItems, selectedEventType]);

  const loadBlueskyDiagnostics = useCallback(async () => {
    try {
      const diag = await getBlueskyStatus();
      setBlueskyStatus(diag);
    } catch (err: unknown) {
      console.debug("Ignored Bluesky status fetch error", err);
    }
  }, []);

  const loadXDiagnostics = useCallback(async () => {
    try {
      const diag = await getXStatus();
      setXStatus(diag);
    } catch (err: unknown) {
      console.debug("Ignored X status fetch error", err);
    }
  }, []);

  const loadFleetBus = useCallback(async () => {
    try {
      const res = await getFleetBusEvents({ limit: 200 });
      setFleetBusAvailable(res.available);
      setFleetBusReason(res.reason ?? null);
      setFleetEvents(res.events);
    } catch (err: unknown) {
      console.debug("Failed loading Fleet bus events", err);
      setFleetBusAvailable(false);
    }
  }, []);

  useEffect(() => {
    void loadBlueskyDiagnostics();
    void loadXDiagnostics();
    void loadFleetBus();
  }, [loadBlueskyDiagnostics, loadXDiagnostics, loadFleetBus]);

  useEffect(() => {
    if (refreshNonce === undefined || refreshNonce <= 0) {
      return;
    }

    void loadFleetBus();
  }, [refreshNonce, loadFleetBus]);

  useEffect(() => {
    if (selectedEventType === null) {
      setTypedFleetEvents([]);

      return;
    }

    let cancelled = false;

    void getFleetBusEvents({ type: selectedEventType, limit: 100 })
      .then((res) => {
        if (!cancelled && res.available) {
          setTypedFleetEvents(res.events);
        }
      })
      .catch((err) => {
        console.debug("Failed loading typed Fleet bus events", err);
      });

    return () => {
      cancelled = true;
    };
  }, [selectedEventType, refreshNonce]);

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const oauthState = params.get("x_oauth");
    const oauthErr = params.get("x_oauth_error");

    if (oauthState === null && oauthErr === null) {
      return;
    }

    if (oauthState === "connected") {
      onToast("Connected X via OAuth 2.0 PKCE.");
      void loadXDiagnostics();
    } else if (oauthErr !== null && oauthErr.length > 0) {
      onToast(`X OAuth error: ${oauthErr}`);
    }

    params.delete("x_oauth");
    params.delete("x_oauth_error");
    const nextSearch = params.toString();
    const nextUrl = `${window.location.pathname}${nextSearch.length > 0 ? `?${nextSearch}` : ""}${window.location.hash}`;

    window.history.replaceState(null, "", nextUrl);
  }, [loadXDiagnostics, onToast]);

  function triggerTypeAction(eventType: string, intent: PendingTypeAction["intent"]): void {
    actionNonceRef.current += 1;
    setPendingTypeAction({
      nonce: actionNonceRef.current,
      eventType,
      intent,
    });
  }

  async function handleRefresh(): Promise<void> {
    setRefreshing(true);

    try {
      await Promise.all([
        onRefreshEvents(),
        loadBlueskyDiagnostics(),
        loadXDiagnostics(),
        loadFleetBus(),
      ]);
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to refresh events.");
    } finally {
      setRefreshing(false);
    }
  }

  async function handleTestPullBluesky(): Promise<void> {
    setPullingBluesky(true);
    onLocalEventMutation();

    try {
      const res = await triggerBlueskyPull();
      await Promise.all([loadBlueskyDiagnostics(), onRefreshEvents(), loadFleetBus()]);

      if (res.directError) {
        onToast(`Bluesky test pull error: ${res.directError}`);
      } else if (res.fleetError) {
        onToast(
          `Bluesky feed OK (${String(res.directCount ?? 0)} posts), Fleet trigger failed: ${res.fleetError}`,
        );
      } else if (res.fleetTriggered) {
        onToast(
          `Bluesky pull OK: fetched ${String(res.directCount ?? 0)} posts and triggered Fleet pull.`,
        );
      } else {
        onToast(
          `Bluesky feed OK: fetched ${String(res.directCount ?? 0)} posts for @${res.handle}.`,
        );
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to test Bluesky pull.");
    } finally {
      setPullingBluesky(false);
    }
  }

  async function handleTestPullX(): Promise<void> {
    setPullingX(true);
    onLocalEventMutation();

    try {
      const res = await triggerXPull();
      await Promise.all([loadXDiagnostics(), onRefreshEvents(), loadFleetBus()]);

      if (res.directError) {
        onToast(`X test pull error: ${res.directError}`);
      } else if (res.fleetError) {
        onToast(
          `X timeline OK (${String(res.directCount ?? 0)} posts), Fleet trigger failed: ${res.fleetError}`,
        );
      } else if (res.fleetTriggered) {
        onToast(
          `X pull OK: fetched ${String(res.directCount ?? 0)} posts and triggered Fleet pull.`,
        );
      } else {
        const identity = res.handle ? `@${res.handle}` : res.userId || "X";
        onToast(`X timeline OK: fetched ${String(res.directCount ?? 0)} posts for ${identity}.`);
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to test X pull.");
    } finally {
      setPullingX(false);
    }
  }

  async function handleDisconnectX(): Promise<void> {
    setDisconnectingX(true);

    try {
      await disconnectXOAuth();
      await loadXDiagnostics();
      onToast("Disconnected X OAuth 2.0 session.");
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to disconnect X.");
    } finally {
      setDisconnectingX(false);
    }
  }

  async function handlePromoteThought(ev: CuratedEvent): Promise<void> {
    setBusyId(`thought:${ev.id}`);
    onLocalEventMutation();

    try {
      const res = await promoteEventToThought(ev.id);
      const nextEvents: CuratedEvent[] = [];

      for (const item of events) {
        nextEvents.push(item.id === res.event.id ? res.event : item);
      }

      onEventsChange(nextEvents);

      if (onPostPromoted !== undefined) {
        await onPostPromoted();
      }

      onToast(`Promoted "${res.post.frontmatter.title}" to a published Thought.`);
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to promote event to thought.");
    } finally {
      setBusyId(null);
    }
  }

  async function handleSetPublic(id: string, nextPublic: boolean): Promise<void> {
    setBusyId(`pub:${id}`);
    onLocalEventMutation();

    try {
      const res = await patchCuratedEvent(id, { public: nextPublic });
      const nextEvents: CuratedEvent[] = [];

      for (const item of events) {
        nextEvents.push(item.id === res.event.id ? res.event : item);
      }

      onEventsChange(nextEvents);
      onToast(
        nextPublic
          ? "Restored event to Public Stream."
          : "Hidden from Public Stream (stays hidden across syncs until restored).",
      );
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to update event visibility.");
    } finally {
      setBusyId(null);
    }
  }

  async function handleDeleteEvent(id: string): Promise<void> {
    setBusyId(`delete-ev:${id}`);
    onLocalEventMutation();

    try {
      await deleteCuratedEvent(id);
      const nextEvents: CuratedEvent[] = [];

      for (const item of events) {
        if (item.id !== id) {
          nextEvents.push(item);
        }
      }

      onEventsChange(nextEvents);
      onToast("Deleted event permanently.");
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to delete event.");
    } finally {
      setBusyId(null);
    }
  }

  const unprojectedFleetCount = useMemo(() => {
    let count = 0;

    for (const item of allTimelineItems) {
      if (item.origin === "fleet") {
        count += 1;
      }
    }

    return count;
  }, [allTimelineItems]);

  const sourcesDiagnosticsPanel = (
    <div className="space-y-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-background/50 px-3 py-2.5 text-xs">
        <div className="min-w-0 flex-1 space-y-0.5">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-bold text-primary">Bluesky Pull</span>
            {blueskyStatus !== null && (
              <span className="rounded border border-border bg-popover px-1.5 py-0.5 font-mono text-[10px] text-foreground">
                {blueskyStatus.handle ? `@${blueskyStatus.handle}` : "No handle configured"}
              </span>
            )}
            {blueskyStatus?.pullStatus?.last_sync_at && (
              <span className="text-[11px] text-muted-foreground">
                Last sync {blueskyStatus.pullStatus.last_sync_at.slice(0, 16).replace("T", " ")} (
                {String(blueskyStatus.pullStatus.last_item_count ?? 0)} items)
              </span>
            )}
          </div>
          {blueskyStatus?.pullStatus?.last_error && (
            <p className="break-words text-[11px] text-destructive">
              Last error: {blueskyStatus.pullStatus.last_error}
            </p>
          )}
          {blueskyStatus?.fleetError && (
            <p className="break-words text-[11px] text-destructive">
              Fleet status error: {blueskyStatus.fleetError}
            </p>
          )}
        </div>

        <button
          type="button"
          disabled={pullingBluesky}
          onClick={() => void handleTestPullBluesky()}
          className="inline-flex shrink-0 items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
        >
          <RefreshCw className={`h-3 w-3 ${pullingBluesky ? "animate-spin" : ""}`} />
          {pullingBluesky ? "Pulling..." : "Test & Pull Bluesky"}
        </button>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-background/50 px-3 py-2.5 text-xs">
        <div className="min-w-0 flex-1 space-y-0.5">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-bold text-primary">X Pull</span>
            {xStatus !== null && (
              <span className="rounded border border-border bg-popover px-1.5 py-0.5 font-mono text-[10px] text-foreground">
                {xStatus.handle
                  ? `@${xStatus.handle}`
                  : xStatus.userId
                    ? `id:${xStatus.userId}`
                    : "No handle configured"}
              </span>
            )}
            {xStatus !== null && (
              <span className="rounded border border-border bg-popover px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
                {formatXAuthModeLabel(xStatus.authMode)}
              </span>
            )}
            {xStatus?.pullStatus?.last_sync_at && (
              <span className="text-[11px] text-muted-foreground">
                Last sync {xStatus.pullStatus.last_sync_at.slice(0, 16).replace("T", " ")} (
                {String(xStatus.pullStatus.last_item_count ?? 0)} items)
              </span>
            )}
          </div>
          {xStatus?.oauthConfigured && !xStatus.oauthConnected && xStatus.redirectUri && (
            <p className="break-all font-mono text-[10px] text-muted-foreground">
              Callback URI: {xStatus.redirectUri}
            </p>
          )}
          {xStatus?.pullStatus?.last_error && (
            <p className="break-words text-[11px] text-destructive">
              Last error: {xStatus.pullStatus.last_error}
            </p>
          )}
          {xStatus?.fleetError && (
            <p className="break-words text-[11px] text-destructive">
              Fleet status error: {xStatus.fleetError}
            </p>
          )}
        </div>

        <div className="flex shrink-0 flex-wrap items-center gap-1.5">
          {xStatus?.oauthConfigured && !xStatus.oauthConnected && (
            <a
              href="/api/events/x/oauth/start"
              className="inline-flex items-center gap-1 rounded bg-primary px-2.5 py-1 text-[11px] font-semibold text-primary-foreground hover:opacity-90"
            >
              Connect X
            </a>
          )}
          {xStatus?.oauthConnected && (
            <>
              <a
                href="/api/events/x/oauth/start"
                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary"
              >
                Reconnect X
              </a>
              <button
                type="button"
                disabled={disconnectingX}
                onClick={() => void handleDisconnectX()}
                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-[11px] font-semibold text-destructive hover:border-destructive disabled:opacity-50"
              >
                {disconnectingX ? "Disconnecting..." : "Disconnect"}
              </button>
            </>
          )}
          <button
            type="button"
            disabled={pullingX}
            onClick={() => void handleTestPullX()}
            className="inline-flex shrink-0 items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
          >
            <RefreshCw className={`h-3 w-3 ${pullingX ? "animate-spin" : ""}`} />
            {pullingX ? "Pulling..." : "Test & Pull X"}
          </button>
        </div>
      </div>
    </div>
  );

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
        <FleetStreamPanel
          className="lg:col-span-7"
          onRefreshEvents={async () => {
            await Promise.all([onRefreshEvents(), loadFleetBus()]);
          }}
          onToast={onToast}
          selectedEventType={selectedEventType}
          onSelectEventType={setSelectedEventType}
          pendingTypeAction={pendingTypeAction}
          fleetEvents={mergedFleetEvents}
          currentPublicEvents={publicEvents}
          curatedEvents={events}
          onStreamConfigChange={setStreamConfig}
          sourcesPanel={sourcesDiagnosticsPanel}
        />

        <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Radio className="h-4 w-4 shrink-0 text-primary" />
              <h2 className="text-sm font-bold text-primary">
                {rightTab === "preview" ? "Public Stream" : "Event Stream"}
              </h2>
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              <div className="flex flex-wrap items-center gap-1 rounded border border-border bg-popover/60 p-0.5 text-[11px]">
                <button
                  type="button"
                  onClick={() => setRightTab("preview")}
                  className={`rounded-[6px] px-2 py-1 font-semibold ${
                    rightTab === "preview"
                      ? "bg-accent-soft text-accent-text"
                      : "text-muted-foreground hover:text-accent-text"
                  }`}
                >
                  Public Stream ({String(filteredPublicEvents.length)})
                </button>
                <button
                  type="button"
                  onClick={() => setRightTab("all")}
                  className={`rounded-[6px] px-2 py-1 font-semibold ${
                    rightTab === "all"
                      ? "bg-accent-soft text-accent-text"
                      : "text-muted-foreground hover:text-accent-text"
                  }`}
                >
                  Event Stream ({String(filteredAllTimelineItems.length)})
                </button>
              </div>

              <button
                type="button"
                aria-label="Refresh events"
                disabled={refreshing}
                onClick={() => void handleRefresh()}
                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
              >
                <RefreshCw className={`h-3 w-3 ${refreshing ? "animate-spin" : ""}`} />
              </button>
            </div>
          </div>

          <p className="text-xs text-muted-foreground">
            {rightTab === "preview"
              ? `Filtered public output on ${props.publicSiteLabel ?? "your public site"} (matched by your Public Allowlist or manually restored).`
              : fleetBusAvailable
                ? `All Fleet & Big Boi events: ${String(publicEvents.length)} public · ${String(events.length)} stored · ${String(unprojectedFleetCount)} Fleet bus events.`
                : `Showing ${String(events.length)} stored events${fleetBusReason ? ` (${fleetBusReason})` : ""}.`}
          </p>

          {selectedEventType !== null && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded border border-primary/40 bg-primary/10 px-2.5 py-1.5 text-[11px]">
              <span className="truncate font-semibold text-primary">
                Filtered: <code className="font-mono">{selectedEventType}</code>
              </span>
              <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                <button
                  type="button"
                  onClick={() => triggerTypeAction(selectedEventType, "publish")}
                  className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[10px] font-semibold text-popover-foreground hover:border-primary"
                >
                  <Send className="h-2.5 w-2.5 text-primary" />+ Allow Type
                </button>
                <button
                  type="button"
                  onClick={() => triggerTypeAction(selectedEventType, "mute")}
                  className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[10px] font-semibold text-destructive hover:border-destructive"
                >
                  <Ban className="h-2.5 w-2.5" />
                  Mute Type
                </button>
                <button
                  type="button"
                  onClick={() => setSelectedEventType(null)}
                  className="inline-flex items-center gap-0.5 text-[10px] font-semibold text-muted-foreground hover:text-primary"
                >
                  <X className="h-3 w-3" />
                  Clear
                </button>
              </div>
            </div>
          )}

          {rightTab === "preview" ? (
            filteredPublicEvents.length === 0 ? (
              <p className="rounded border border-dashed border-border p-4 text-xs text-muted-foreground">
                {selectedEventType !== null
                  ? `No public events found for ${selectedEventType}.`
                  : "No public events projected yet. Click + Allow on an event type and Save & Sync Public Stream."}
              </p>
            ) : (
              <div className="max-h-[42rem] space-y-2 overflow-y-auto overflow-x-hidden pr-0.5">
                {filteredPublicEvents.map((evt) => {
                  const pubBusy = busyId === `pub:${evt.id}`;
                  const delBusy = busyId === `delete-ev:${evt.id}`;
                  const thoughtBusy = busyId === `thought:${evt.id}`;
                  const curatedEv = curatedById.get(evt.id);
                  const rawType = curatedEv?.rawType ?? evt.type;
                  const typeSelected = selectedEventType === rawType;

                  const matchedRule =
                    curatedEv?.ruleId !== undefined ? ruleById.get(curatedEv.ruleId) : undefined;

                  const ruleBadge =
                    curatedEv?.ruleAction === "manual_public"
                      ? "Manual"
                      : (matchedRule?.name ?? curatedEv?.ruleId);

                  const isPromoted =
                    curatedEv?.promotedPostId !== undefined && curatedEv.promotedPostId.length > 0;

                  return (
                    <article
                      key={evt.id}
                      className="min-w-0 space-y-1.5 overflow-hidden rounded border border-border bg-background/60 p-3 text-xs"
                    >
                      <div className="flex items-center justify-between gap-2 text-[11px] text-muted-foreground">
                        <span className="flex min-w-0 flex-wrap items-center gap-1.5 font-semibold text-primary">
                          <span className="truncate">
                            {evt.displayLabel ?? evt.type} &middot;{" "}
                            {evt.displaySource ?? evt.source}
                          </span>
                          <button
                            type="button"
                            onClick={() => setSelectedEventType(typeSelected ? null : rawType)}
                            className={`rounded border px-1 py-0.5 font-mono text-[10px] transition ${
                              typeSelected
                                ? "border-primary bg-primary text-primary-foreground"
                                : "border-border bg-popover text-muted-foreground hover:border-primary hover:text-primary"
                            }`}
                          >
                            {rawType}
                          </button>
                          {ruleBadge !== undefined && ruleBadge.length > 0 && (
                            <span className="rounded border border-border bg-popover px-1.5 py-0.5 text-[10px] font-normal text-muted-foreground">
                              Rule: {ruleBadge}
                            </span>
                          )}
                          {evt.count !== undefined && evt.count > 1 && (
                            <span className="shrink-0 rounded bg-popover px-1 py-0.5 text-[10px] font-semibold text-primary">
                              ×{String(evt.count)}
                            </span>
                          )}
                        </span>
                        <span className="shrink-0">
                          {evt.timestamp.slice(0, 16).replace("T", " ")}
                        </span>
                      </div>
                      <p className="break-words font-semibold text-foreground [overflow-wrap:anywhere]">
                        {evt.url !== undefined && evt.url.length > 0 ? (
                          <a
                            href={evt.url}
                            target="_blank"
                            rel="noreferrer"
                            className="inline-flex items-baseline gap-1 underline hover:text-primary"
                          >
                            <span>{evt.title}</span>
                            <ExternalLink className="inline h-3 w-3 shrink-0" />
                          </a>
                        ) : (
                          evt.title
                        )}
                      </p>
                      {evt.summary !== undefined && evt.summary.length > 0 && (
                        <p className="break-words text-[11px] text-muted-foreground [overflow-wrap:anywhere]">
                          {evt.summary}
                        </p>
                      )}
                      {evt.bullets !== undefined && evt.bullets.length > 0 && (
                        <ul className="list-disc space-y-0.5 pl-4 text-[11px] text-muted-foreground">
                          {evt.bullets.map((bullet, idx) => (
                            <li key={`${evt.id}-b-${String(idx)}`} className="break-words">
                              {bullet}
                            </li>
                          ))}
                        </ul>
                      )}
                      <div className="flex flex-wrap items-center justify-end gap-1.5 pt-1">
                        <button
                          type="button"
                          onClick={() => triggerTypeAction(rawType, "mute")}
                          className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-muted-foreground hover:border-destructive hover:text-destructive"
                        >
                          <Ban className="h-3 w-3" />
                          Mute Type
                        </button>
                        {curatedEv !== undefined &&
                          (isPromoted ? (
                            <span className="badge badge-ok">Thought ✓</span>
                          ) : (
                            <button
                              type="button"
                              disabled={pubBusy || delBusy || thoughtBusy}
                              onClick={() => void handlePromoteThought(curatedEv)}
                              className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                            >
                              <Sparkles className="h-3 w-3 text-primary" />
                              {thoughtBusy ? "Promoting..." : "Thought"}
                            </button>
                          ))}
                        <button
                          type="button"
                          title="Hide from public stream permanently until restored"
                          disabled={pubBusy || delBusy || thoughtBusy}
                          onClick={() => void handleSetPublic(evt.id, false)}
                          className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                        >
                          <EyeOff className="h-3 w-3" />
                          {pubBusy ? "Hiding..." : "Hide"}
                        </button>
                        <button
                          type="button"
                          disabled={pubBusy || delBusy || thoughtBusy}
                          onClick={() => void handleDeleteEvent(evt.id)}
                          className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-destructive hover:border-destructive disabled:opacity-50"
                        >
                          <Trash2 className="h-3 w-3" />
                          {delBusy ? "Deleting..." : "Delete"}
                        </button>
                      </div>
                    </article>
                  );
                })}
              </div>
            )
          ) : filteredAllTimelineItems.length === 0 ? (
            <p className="rounded border border-dashed border-border p-4 text-xs text-muted-foreground">
              {selectedEventType !== null
                ? `No stored or Fleet events matched ${selectedEventType}.`
                : "No events recorded yet."}
            </p>
          ) : (
            <div className="max-h-[42rem] space-y-2 overflow-y-auto overflow-x-hidden pr-0.5">
              {filteredAllTimelineItems.map((item) => {
                const storedEv = item.storedEvent;
                const typeSelected = selectedEventType === item.eventType;
                const pubBusy = storedEv !== undefined && busyId === `pub:${storedEv.id}`;
                const delBusy = storedEv !== undefined && busyId === `delete-ev:${storedEv.id}`;
                const thoughtBusy = storedEv !== undefined && busyId === `thought:${storedEv.id}`;

                const disposition = classifyEventDisposition(item, streamConfig);
                const badgeMeta = dispositionBadgeMeta(disposition);

                const isPromoted =
                  storedEv?.promotedPostId !== undefined && storedEv.promotedPostId.length > 0;

                return (
                  <article
                    key={item.key}
                    className="min-w-0 space-y-1.5 overflow-hidden rounded border border-border bg-background/60 p-3 text-xs"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted-foreground">
                      <span className="flex min-w-0 flex-wrap items-center gap-1.5">
                        <button
                          type="button"
                          onClick={() => setSelectedEventType(typeSelected ? null : item.eventType)}
                          className={`rounded border px-1.5 py-0.5 font-mono text-[10px] transition ${
                            typeSelected
                              ? "border-primary bg-primary text-primary-foreground"
                              : "border-border bg-popover text-primary hover:border-primary"
                          }`}
                        >
                          {item.eventType}
                        </button>
                        <span className="truncate">
                          {item.source}
                          {item.actor ? ` · ${item.actor}` : ""}
                        </span>
                      </span>
                      <span className="shrink-0">
                        {item.timestamp.slice(0, 16).replace("T", " ")}
                      </span>
                    </div>

                    <p className="break-words font-semibold text-foreground [overflow-wrap:anywhere]">
                      {item.url !== undefined && item.url.length > 0 ? (
                        <a
                          href={item.url}
                          target="_blank"
                          rel="noreferrer"
                          className="inline-flex items-baseline gap-1 underline hover:text-primary"
                        >
                          <span>{item.title}</span>
                          <ExternalLink className="inline h-3 w-3 shrink-0" />
                        </a>
                      ) : (
                        item.title
                      )}
                    </p>

                    {item.summary !== undefined && item.summary.length > 0 && (
                      <p className="break-words text-[11px] text-muted-foreground [overflow-wrap:anywhere]">
                        {item.summary}
                      </p>
                    )}

                    <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
                      <span className={`badge ${badgeMeta.className}`}>{badgeMeta.label}</span>

                      <div className="flex flex-wrap items-center gap-1.5">
                        {disposition === "not_allowed" && (
                          <button
                            type="button"
                            onClick={() => triggerTypeAction(item.eventType, "publish")}
                            className="inline-flex items-center gap-1 rounded border border-primary/50 bg-primary/10 px-2 py-0.5 text-[11px] font-semibold text-primary hover:bg-primary/20"
                          >
                            <Send className="h-3 w-3" />+ Allow Type
                          </button>
                        )}
                        <button
                          type="button"
                          onClick={() => triggerTypeAction(item.eventType, "mute")}
                          className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-muted-foreground hover:border-destructive hover:text-destructive"
                        >
                          <Ban className="h-3 w-3" />
                          Mute Type
                        </button>

                        {storedEv !== undefined && (
                          <>
                            {isPromoted ? (
                              <span className="badge badge-ok">Thought ✓</span>
                            ) : (
                              <button
                                type="button"
                                disabled={pubBusy || delBusy || thoughtBusy}
                                onClick={() => void handlePromoteThought(storedEv)}
                                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                              >
                                <Sparkles className="h-3 w-3 text-primary" />
                                {thoughtBusy ? "Promoting..." : "Thought"}
                              </button>
                            )}
                            <button
                              type="button"
                              disabled={pubBusy || delBusy || thoughtBusy}
                              onClick={() => void handleSetPublic(storedEv.id, !storedEv.public)}
                              className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                            >
                              {storedEv.public ? (
                                <>
                                  <EyeOff className="h-3 w-3" />
                                  {pubBusy ? "Hiding..." : "Hide"}
                                </>
                              ) : (
                                <>
                                  <Eye className="h-3 w-3" />
                                  {pubBusy ? "Restoring..." : "Restore"}
                                </>
                              )}
                            </button>
                            <button
                              type="button"
                              disabled={pubBusy || delBusy || thoughtBusy}
                              onClick={() => void handleDeleteEvent(storedEv.id)}
                              className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-destructive hover:border-destructive disabled:opacity-50"
                            >
                              <Trash2 className="h-3 w-3" />
                              {delBusy ? "Deleting..." : "Delete"}
                            </button>
                          </>
                        )}
                      </div>
                    </div>
                  </article>
                );
              })}
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
