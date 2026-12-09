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
            className={`rounded-full px-3 py-1 text-xs ${
              typeFilter === "all"
                ? "bg-emerald-600 text-white"
                : "border border-slate-700 text-slate-300"
            }`}
          >
            All
          </button>
          {eventTypes.map((evtType) => (
            <button
              key={evtType}
              type="button"
              onClick={() => setTypeFilter(evtType)}
              className={`rounded-full px-3 py-1 text-xs ${
                typeFilter === evtType
                  ? "bg-emerald-600 text-white"
                  : "border border-slate-700 text-slate-300"
              }`}
            >
              {evtType}
            </button>
          ))}
        </div>

        <span className="inline-flex items-center gap-1.5 text-xs text-slate-400">
          <Radio
            className={`h-3.5 w-3.5 ${liveConnected ? "text-emerald-400" : "text-slate-500"}`}
          />
          {liveConnected ? "AppSync Live" : "Static Snapshot"}
        </span>
      </div>

      <div className="space-y-2">
        {filtered.map((evt) => (
          <article key={evt.id} className="rounded-lg border border-slate-800 bg-slate-900/50 p-4">
            <div className="flex items-center justify-between text-xs text-slate-400">
              <span className="font-mono text-emerald-400">{evt.type}</span>
              <time dateTime={evt.timestamp}>{evt.timestamp.slice(0, 16).replace("T", " ")}</time>
            </div>
            <h3 className="mt-1 text-sm font-medium text-slate-100">
              {evt.url !== undefined ? (
                <a href={evt.url} target="_blank" rel="noreferrer" className="hover:underline">
                  {evt.title}
                </a>
              ) : (
                evt.title
              )}
            </h3>
            {evt.summary !== undefined && (
              <p className="mt-1 text-xs text-slate-400">{evt.summary}</p>
            )}
          </article>
        ))}
      </div>
    </div>
  );
}
