import React, { useCallback, useEffect, useMemo, useState } from "react";
import { ExternalLink, Eye, EyeOff, Radio, RefreshCw, Sparkles, Trash2 } from "lucide-react";

import {
  deleteCuratedEvent,
  getBlueskyStatus,
  patchCuratedEvent,
  promoteEventToThought,
  triggerBlueskyPull,
} from "../api/client.js";
import type { BlueskyDiagnostics, CuratedEvent, PublicEvent } from "../api/schema.js";
import { FleetStreamPanel } from "./FleetStreamPanel.js";

export interface EventCuratorViewProps {
  readonly events: readonly CuratedEvent[];
  readonly publicEvents: readonly PublicEvent[];
  readonly onEventsChange: (events: CuratedEvent[]) => void;
  readonly onRefreshEvents: () => Promise<void>;
  readonly onPostPromoted?: (() => Promise<void>) | undefined;
  readonly onLocalEventMutation: () => void;
  readonly onToast: (message: string) => void;
}

type FeedTab = "preview" | "all";

export function EventCuratorView(props: EventCuratorViewProps): React.ReactElement {
  const {
    events,
    publicEvents,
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

  const curatedById = useMemo(() => {
    const byId = new Map<string, CuratedEvent>();

    for (const ev of events) {
      byId.set(ev.id, ev);
    }

    return byId;
  }, [events]);

  const loadBlueskyDiagnostics = useCallback(async () => {
    try {
      const diag = await getBlueskyStatus();
      setBlueskyStatus(diag);
    } catch {
      // Ignore transient diagnostic fetch errors.
    }
  }, []);

  useEffect(() => {
    void loadBlueskyDiagnostics();
  }, [loadBlueskyDiagnostics]);

  async function handleRefresh(): Promise<void> {
    setRefreshing(true);

    try {
      await Promise.all([onRefreshEvents(), loadBlueskyDiagnostics()]);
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
      await Promise.all([loadBlueskyDiagnostics(), onRefreshEvents()]);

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
      onToast(nextPublic ? "Published event to public feed." : "Hid event from the public stream.");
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

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card px-4 py-2.5 text-xs shadow-sm">
        <div className="min-w-0 flex-1 space-y-0.5">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-bold text-primary">Bluesky Pull Diagnostics</span>
            {blueskyStatus !== null && (
              <span className="rounded border border-border bg-popover px-1.5 py-0.5 font-mono text-[10px] text-input">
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
          className="inline-flex shrink-0 items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
        >
          <RefreshCw className={`h-3 w-3 ${pullingBluesky ? "animate-spin" : ""}`} />
          {pullingBluesky ? "Pulling..." : "Test & Pull Bluesky"}
        </button>
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
        <FleetStreamPanel
          className="lg:col-span-7"
          onRefreshEvents={onRefreshEvents}
          onToast={onToast}
        />

        <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Radio className="h-4 w-4 shrink-0 text-primary" />
              <h2 className="text-sm font-bold text-primary">
                {rightTab === "preview" ? "Live Public Feed" : "All Stored Events"}
              </h2>
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              <div className="flex flex-wrap items-center gap-1 rounded border border-border bg-popover/60 p-0.5 text-[11px]">
                <button
                  type="button"
                  onClick={() => setRightTab("preview")}
                  className={`rounded px-2 py-1 font-semibold ${
                    rightTab === "preview"
                      ? "bg-muted text-primary"
                      : "text-muted-foreground hover:text-primary"
                  }`}
                >
                  Public Feed ({String(publicEvents.length)})
                </button>
                <button
                  type="button"
                  onClick={() => setRightTab("all")}
                  className={`rounded px-2 py-1 font-semibold ${
                    rightTab === "all"
                      ? "bg-muted text-primary"
                      : "text-muted-foreground hover:text-primary"
                  }`}
                >
                  All Stored ({String(events.length)})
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
              ? "Live stream as visitors and AppSync subscribers see it on datbdo.com."
              : "All events stored in Big Boi. Promote any item or toggle its public visibility."}
          </p>

          {rightTab === "preview" ? (
            publicEvents.length === 0 ? (
              <p className="rounded border border-dashed border-border p-4 text-xs text-muted-foreground">
                No public events projected yet. Enable a category in What Goes Public or click Save
                &amp; Sync.
              </p>
            ) : (
              <div className="max-h-[42rem] space-y-2 overflow-y-auto overflow-x-hidden pr-0.5">
                {publicEvents.map((evt) => {
                  const pubBusy = busyId === `pub:${evt.id}`;
                  const delBusy = busyId === `delete-ev:${evt.id}`;
                  const thoughtBusy = busyId === `thought:${evt.id}`;
                  const curatedEv = curatedById.get(evt.id);

                  const isPromoted =
                    curatedEv?.promotedPostId !== undefined && curatedEv.promotedPostId.length > 0;

                  return (
                    <article
                      key={evt.id}
                      className="min-w-0 space-y-1.5 overflow-hidden rounded border border-border bg-background/60 p-3 text-xs"
                    >
                      <div className="flex items-center justify-between gap-2 text-[11px] text-muted-foreground">
                        <span className="flex min-w-0 items-center gap-1.5 truncate font-semibold text-primary">
                          <span className="truncate">
                            {evt.displayLabel ?? evt.type} &middot;{" "}
                            {evt.displaySource ?? evt.source}
                          </span>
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
                      <p className="break-words font-semibold text-input [overflow-wrap:anywhere]">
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
                        {curatedEv !== undefined &&
                          (isPromoted ? (
                            <span className="rounded border border-success bg-popover px-2 py-0.5 text-[10px] font-semibold text-success">
                              Thought ✓
                            </span>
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
          ) : events.length === 0 ? (
            <p className="rounded border border-dashed border-border p-4 text-xs text-muted-foreground">
              No events recorded yet.
            </p>
          ) : (
            <div className="max-h-[42rem] space-y-2 overflow-y-auto overflow-x-hidden pr-0.5">
              {events.map((ev) => {
                const pubBusy = busyId === `pub:${ev.id}`;
                const delBusy = busyId === `delete-ev:${ev.id}`;
                const thoughtBusy = busyId === `thought:${ev.id}`;

                const isPromoted = ev.promotedPostId !== undefined && ev.promotedPostId.length > 0;

                return (
                  <article
                    key={ev.id}
                    className="min-w-0 space-y-1.5 overflow-hidden rounded border border-border bg-background/60 p-3 text-xs"
                  >
                    <div className="flex items-center justify-between gap-2 text-[11px] text-muted-foreground">
                      <span className="min-w-0 truncate font-mono text-primary">
                        {ev.rawType || ev.kind} &middot; {ev.source}
                      </span>
                      <span className="shrink-0">
                        {ev.timestamp.slice(0, 16).replace("T", " ")}
                      </span>
                    </div>
                    <p className="break-words font-semibold text-input [overflow-wrap:anywhere]">
                      {ev.title}
                    </p>
                    {ev.summary !== undefined && ev.summary.length > 0 && (
                      <p className="break-words text-[11px] text-muted-foreground [overflow-wrap:anywhere]">
                        {ev.summary}
                      </p>
                    )}
                    <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
                      <span
                        className={`rounded border px-1.5 py-0.5 text-[10px] font-semibold ${
                          ev.public
                            ? "border-success text-success"
                            : "border-border text-muted-foreground"
                        }`}
                      >
                        {ev.public ? "public" : "private"}
                      </span>

                      <div className="flex flex-wrap items-center gap-1.5">
                        {isPromoted ? (
                          <span className="rounded border border-success bg-popover px-2 py-0.5 text-[10px] font-semibold text-success">
                            Thought ✓
                          </span>
                        ) : (
                          <button
                            type="button"
                            disabled={pubBusy || delBusy || thoughtBusy}
                            onClick={() => void handlePromoteThought(ev)}
                            className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                          >
                            <Sparkles className="h-3 w-3 text-primary" />
                            {thoughtBusy ? "Promoting..." : "Thought"}
                          </button>
                        )}
                        <button
                          type="button"
                          disabled={pubBusy || delBusy || thoughtBusy}
                          onClick={() => void handleSetPublic(ev.id, !ev.public)}
                          className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                        >
                          {ev.public ? (
                            <>
                              <EyeOff className="h-3 w-3" />
                              {pubBusy ? "Hiding..." : "Hide"}
                            </>
                          ) : (
                            <>
                              <Eye className="h-3 w-3" />
                              {pubBusy ? "Publishing..." : "Make Public"}
                            </>
                          )}
                        </button>
                        <button
                          type="button"
                          disabled={pubBusy || delBusy || thoughtBusy}
                          onClick={() => void handleDeleteEvent(ev.id)}
                          className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-destructive hover:border-destructive disabled:opacity-50"
                        >
                          <Trash2 className="h-3 w-3" />
                          {delBusy ? "Deleting..." : "Delete"}
                        </button>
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
