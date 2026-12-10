import { PublicEventFeedSchema, type PublicEvent, type PublicEventFeed } from "@big-boi/schema";
import { animated, useSpring } from "@react-spring/web";
import { ExternalLink, Loader2, Radio, Terminal } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";

import { useGlobalAnimation } from "../lib/animation.js";
import { subscribeAppSyncEvents } from "../lib/appsync-events.js";

export interface ActionLogsCardProps {
  readonly initialFeed: PublicEventFeed;
  readonly realtimeDns?: string;
  readonly httpDns?: string;
  readonly apiKey?: string;
}

interface AnimatedEventRowProps {
  readonly evt: PublicEvent;
  readonly index: number;
  readonly animate: boolean;
}

function AnimatedEventRow(props: AnimatedEventRowProps) {
  const stagger = props.animate && props.index < 10;

  const springStyle = useSpring({
    from: stagger ? { opacity: 0, x: -24 } : { opacity: 1, x: 0 },
    to: { opacity: 1, x: 0 },
    delay: stagger ? 80 + props.index * 45 : 0,
    config: { duration: stagger ? 320 : 0 },
  });

  return (
    <animated.div
      style={springStyle}
      className="flex min-w-0 items-center gap-3 overflow-hidden rounded-lg border border-input/40 bg-muted px-4 py-3 text-left text-input shadow-sm"
    >
      <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full border border-border bg-popover text-primary">
        <Terminal className="h-4 w-4" />
      </div>

      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 flex-wrap items-center gap-2 text-sm font-medium">
          <span className="shrink-0 rounded bg-popover px-1.5 py-0.5 text-xs font-bold text-primary">
            {props.evt.source}
          </span>
          {props.evt.url !== undefined ? (
            <a
              href={props.evt.url}
              target="_blank"
              rel="noreferrer"
              className="inline-flex min-w-0 max-w-full items-center gap-1 font-bold text-input underline hover:text-primary"
            >
              <span className="truncate">{props.evt.title}</span>
              <ExternalLink className="h-3 w-3 shrink-0" />
            </a>
          ) : (
            <span className="block truncate font-semibold">{props.evt.title}</span>
          )}
        </div>
        <p className="mt-0.5 text-xs italic text-muted-foreground">
          {props.evt.timestamp.slice(0, 16).replace("T", " ")} · {props.evt.type}
        </p>
      </div>
    </animated.div>
  );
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

export function ActionLogsCard(props: ActionLogsCardProps) {
  const animate = useGlobalAnimation();
  const [events, setEvents] = useState<PublicEvent[]>([...props.initialFeed.events]);

  const [totalCount, setTotalCount] = useState(
    props.initialFeed.totalCount ?? props.initialFeed.events.length,
  );

  const [nextPageUrl, setNextPageUrl] = useState<string | undefined>(props.initialFeed.nextPageUrl);
  const [hasMore, setHasMore] = useState(Boolean(props.initialFeed.hasMore));
  const [loadingMore, setLoadingMore] = useState(false);
  const [liveConnected, setLiveConnected] = useState(false);
  const scrollContainerRef = useRef<HTMLDivElement | null>(null);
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
    const root = scrollContainerRef.current;

    if (sentinel === null || !hasMore) {
      return;
    }

    const observer = new IntersectionObserver(
      (entries) => {
        if (entries[0]?.isIntersecting) {
          void loadNextPage();
        }
      },
      { root, rootMargin: "120px", threshold: 0 },
    );

    observer.observe(sentinel);

    return () => {
      observer.disconnect();
    };
  }, [hasMore, loadNextPage]);

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
        <span>
          Showing {String(events.length)} / {String(totalCount)} public events
        </span>
        <div className="flex items-center gap-3">
          <span className="inline-flex items-center gap-1.5">
            <Radio
              className={`h-3.5 w-3.5 ${liveConnected ? "text-success" : "text-muted-foreground"}`}
            />
            {liveConnected ? "Live Stream" : "Static Snapshot"}
          </span>
          <a href="/events" className="font-semibold text-primary underline hover:opacity-80">
            Full Stream →
          </a>
        </div>
      </div>

      <div ref={scrollContainerRef} className="h-[360px] space-y-2.5 overflow-y-auto pr-1">
        {events.map((evt, index) => (
          <AnimatedEventRow key={evt.id} evt={evt} index={index} animate={animate} />
        ))}

        <div
          ref={sentinelRef}
          className="flex items-center justify-center py-2 text-xs text-muted-foreground"
        >
          {loadingMore ? (
            <span className="inline-flex items-center gap-1.5">
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              Loading older events...
            </span>
          ) : hasMore ? (
            <button
              type="button"
              onClick={() => void loadNextPage()}
              className="cursor-pointer rounded-lg bg-secondary px-3 py-1 font-semibold text-secondary-foreground shadow-md transition-colors hover:bg-primary hover:text-primary-foreground"
            >
              Load more events
            </button>
          ) : (
            <span>All {String(events.length)} events loaded</span>
          )}
        </div>
      </div>
    </div>
  );
}
