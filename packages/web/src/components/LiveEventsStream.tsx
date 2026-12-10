import { PublicEventFeedSchema, type PublicEvent, type PublicEventFeed } from "@big-boi/schema";
import { Loader2, Radio } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";

import { subscribeAppSyncEvents } from "../lib/appsync-events.js";

export interface LiveEventsStreamProps {
  readonly initialFeed: PublicEventFeed;
  readonly realtimeDns?: string;
  readonly httpDns?: string;
  readonly apiKey?: string;
}

function mergeEvents(
  existing: readonly PublicEvent[],
  incoming: readonly PublicEvent[],
): PublicEvent[] {
  const seen = new Set(existing.map((e) => e.id));
  const merged = [...existing];

  for (const item of incoming) {
    if (!seen.has(item.id)) {
      seen.add(item.id);
      merged.push(item);
    }
  }

  return merged;
}

export function LiveEventsStream(props: LiveEventsStreamProps) {
  const [events, setEvents] = useState<PublicEvent[]>([...props.initialFeed.events]);

  const [totalCount, setTotalCount] = useState(
    props.initialFeed.totalCount ?? props.initialFeed.events.length,
  );

  const [nextPageUrl, setNextPageUrl] = useState<string | undefined>(props.initialFeed.nextPageUrl);
  const [hasMore, setHasMore] = useState(Boolean(props.initialFeed.hasMore));
  const [loadingMore, setLoadingMore] = useState(false);
  const [typeFilter, setTypeFilter] = useState<string>("all");
  const [liveConnected, setLiveConnected] = useState(false);
  const sentinelRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    fetch("/data/events/latest.json")
      .then(async (res) => {
        if (!res.ok) {
          return;
        }

        const parsed = PublicEventFeedSchema.safeParse(await res.json());

        if (parsed.success) {
          setEvents(parsed.data.events);
          setTotalCount(parsed.data.totalCount ?? parsed.data.events.length);
          setNextPageUrl(parsed.data.nextPageUrl);
          setHasMore(Boolean(parsed.data.hasMore));
        }
      })
      .catch((error: Error) => {
        console.debug("Using pre-rendered events snapshot", error.message);
      });

    return subscribeAppSyncEvents(
      {
        realtimeDns: props.realtimeDns ?? "",
        httpDns: props.httpDns ?? "",
        apiKey: props.apiKey ?? "",
        channel: "/public/events",
      },
      (msg) => {
        if (msg.kind === "public.event") {
          setEvents((prev) => [msg.event, ...prev.filter((item) => item.id !== msg.event.id)]);
          setTotalCount((prev) => prev + 1);
        }
      },
      setLiveConnected,
    );
  }, [props.realtimeDns, props.httpDns, props.apiKey]);

  const loadNextPage = useCallback(async (): Promise<void> => {
    if (loadingMore || !hasMore || nextPageUrl === undefined) {
      return;
    }

    setLoadingMore(true);

    try {
      const res = await fetch(nextPageUrl);

      if (!res.ok) {
        setHasMore(false);

        return;
      }

      const parsed = PublicEventFeedSchema.safeParse(await res.json());

      if (!parsed.success) {
        setHasMore(false);

        return;
      }

      setEvents((prev) => mergeEvents(prev, parsed.data.events));
      setNextPageUrl(parsed.data.nextPageUrl);
      setHasMore(Boolean(parsed.data.hasMore));

      if (parsed.data.totalCount !== undefined) {
        setTotalCount(parsed.data.totalCount);
      }
    } catch (error) {
      console.debug("Failed loading next event page", error);
    } finally {
      setLoadingMore(false);
    }
  }, [loadingMore, hasMore, nextPageUrl]);

  useEffect(() => {
    const sentinel = sentinelRef.current;

    if (sentinel === null || !hasMore) {
      return;
    }

    const observer = new IntersectionObserver(
      (entries) => {
        if (entries[0]?.isIntersecting) {
          void loadNextPage();
        }
      },
      { root: null, rootMargin: "200px", threshold: 0 },
    );

    observer.observe(sentinel);

    return () => {
      observer.disconnect();
    };
  }, [hasMore, loadNextPage]);

  const filtered =
    typeFilter === "all" ? events : events.filter((event) => event.type === typeFilter);

  const eventTypes = Array.from(new Set(events.map((e) => e.type)));

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap gap-1.5">
          <button
            type="button"
            onClick={() => setTypeFilter("all")}
            className={`cursor-pointer rounded-full px-3 py-1 text-xs font-semibold shadow-sm transition-colors ${
              typeFilter === "all"
                ? "bg-primary text-primary-foreground"
                : "bg-secondary text-secondary-foreground hover:bg-primary hover:text-primary-foreground"
            }`}
          >
            All ({String(totalCount)})
          </button>
          {eventTypes.map((evtType) => (
            <button
              key={evtType}
              type="button"
              onClick={() => setTypeFilter(evtType)}
              className={`cursor-pointer rounded-full px-3 py-1 text-xs font-semibold shadow-sm transition-colors ${
                typeFilter === evtType
                  ? "bg-primary text-primary-foreground"
                  : "bg-secondary text-secondary-foreground hover:bg-primary hover:text-primary-foreground"
              }`}
            >
              {evtType}
            </button>
          ))}
        </div>

        <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
          <Radio
            className={`h-3.5 w-3.5 ${liveConnected ? "text-success" : "text-muted-foreground"}`}
          />
          {liveConnected ? "AppSync Live" : "Static Snapshot"} · {String(events.length)} /{" "}
          {String(totalCount)} loaded
        </span>
      </div>

      <div className="space-y-2">
        {filtered.map((evt) => (
          <article
            key={evt.id}
            className="min-w-0 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-sm"
          >
            <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
              <span className="min-w-0 truncate font-bold text-primary">{evt.type}</span>
              <time className="shrink-0" dateTime={evt.timestamp}>
                {evt.timestamp.slice(0, 16).replace("T", " ")}
              </time>
            </div>
            <h3 className="mt-1 break-words text-base font-semibold text-input [overflow-wrap:anywhere]">
              {evt.url !== undefined ? (
                <a
                  href={evt.url}
                  target="_blank"
                  rel="noreferrer"
                  className="underline hover:text-primary"
                >
                  {evt.title}
                </a>
              ) : (
                evt.title
              )}
            </h3>
            {evt.summary !== undefined && (
              <p className="mt-1 break-words text-sm text-input [overflow-wrap:anywhere]">
                {evt.summary}
              </p>
            )}
          </article>
        ))}
      </div>

      <div ref={sentinelRef} className="flex justify-center py-4 text-xs text-muted-foreground">
        {loadingMore ? (
          <span className="inline-flex items-center gap-2">
            <Loader2 className="h-4 w-4 animate-spin" />
            Loading older events...
          </span>
        ) : hasMore ? (
          <button
            type="button"
            onClick={() => void loadNextPage()}
            className="cursor-pointer rounded-lg bg-secondary px-4 py-1.5 font-semibold text-secondary-foreground shadow-md transition-colors hover:bg-primary hover:text-primary-foreground"
          >
            Load more ({String(events.length)} / {String(totalCount)})
          </button>
        ) : (
          <span>End of event stream ({String(events.length)} total)</span>
        )}
      </div>
    </div>
  );
}
