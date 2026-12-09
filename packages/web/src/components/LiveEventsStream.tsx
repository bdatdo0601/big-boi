import { PublicEventFeedSchema, type PublicEvent } from "@big-boi/schema";
import { Radio } from "lucide-react";
import { useEffect, useState } from "react";

import { subscribeAppSyncEvents } from "../lib/appsync-events.js";

export interface LiveEventsStreamProps {
  readonly initialEvents: readonly PublicEvent[];
  readonly realtimeDns?: string;
  readonly httpDns?: string;
  readonly apiKey?: string;
}

export function LiveEventsStream(props: LiveEventsStreamProps) {
  const [events, setEvents] = useState<PublicEvent[]>([...props.initialEvents]);
  const [typeFilter, setTypeFilter] = useState<string>("all");
  const [liveConnected, setLiveConnected] = useState(false);

  useEffect(() => {
    fetch("/data/events/latest.json")
      .then(async (res) => {
        if (!res.ok) {
          return;
        }

        const parsed = PublicEventFeedSchema.safeParse(await res.json());

        if (parsed.success) {
          setEvents(parsed.data.events);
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
        }
      },
      setLiveConnected,
    );
  }, [props.realtimeDns, props.httpDns, props.apiKey]);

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
            className={`cursor-pointer rounded-full px-3 py-1 text-xs font-medium ${
              typeFilter === "all"
                ? "bg-primary text-primary-foreground"
                : "border border-border bg-popover text-popover-foreground"
            }`}
          >
            All
          </button>
          {eventTypes.map((evtType) => (
            <button
              key={evtType}
              type="button"
              onClick={() => setTypeFilter(evtType)}
              className={`cursor-pointer rounded-full px-3 py-1 text-xs font-medium ${
                typeFilter === evtType
                  ? "bg-primary text-primary-foreground"
                  : "border border-border bg-popover text-popover-foreground"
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
          {liveConnected ? "AppSync Live" : "Static Snapshot"}
        </span>
      </div>

      <div className="space-y-2">
        {filtered.map((evt) => (
          <article key={evt.id} className="rounded-lg border border-border bg-card p-4 shadow-sm">
            <div className="flex items-center justify-between text-xs text-muted-foreground">
              <span className="font-bold text-primary">{evt.type}</span>
              <time dateTime={evt.timestamp}>{evt.timestamp.slice(0, 16).replace("T", " ")}</time>
            </div>
            <h3 className="mt-1 text-base font-medium text-card-foreground">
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
            {evt.summary !== undefined && <p className="mt-1 text-sm text-input">{evt.summary}</p>}
          </article>
        ))}
      </div>
    </div>
  );
}
