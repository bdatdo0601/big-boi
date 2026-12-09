import { PublicEventFeedSchema, type PublicEvent } from "@big-boi/schema";
import { ExternalLink, Radio, Terminal } from "lucide-react";
import { useEffect, useState } from "react";

import { subscribeAppSyncEvents } from "../lib/appsync-events.js";

export interface ActionLogsCardProps {
  readonly initialEvents: readonly PublicEvent[];
  readonly realtimeDns?: string;
  readonly httpDns?: string;
  readonly apiKey?: string;
}

export function ActionLogsCard(props: ActionLogsCardProps) {
  const [events, setEvents] = useState<PublicEvent[]>([...props.initialEvents]);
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

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between text-xs text-muted-foreground">
        <span>Showing {String(events.length)} public activity events</span>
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

      <div className="h-[360px] space-y-2.5 overflow-y-auto pr-1">
        {events.slice(0, 40).map((evt) => (
          <div
            key={evt.id}
            className="flex items-center gap-3 rounded-lg border border-input/40 bg-muted px-4 py-3 text-left text-input shadow-sm"
          >
            <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full border border-border bg-popover text-primary">
              <Terminal className="h-4 w-4" />
            </div>

            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2 text-sm font-medium">
                <span className="rounded bg-popover px-1.5 py-0.5 text-xs font-bold text-primary">
                  {evt.source}
                </span>
                {evt.url !== undefined ? (
                  <a
                    href={evt.url}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 font-bold text-input underline hover:text-primary"
                  >
                    <span className="truncate">{evt.title}</span>
                    <ExternalLink className="h-3 w-3 shrink-0" />
                  </a>
                ) : (
                  <span className="truncate font-semibold">{evt.title}</span>
                )}
              </div>
              <p className="mt-0.5 text-xs italic text-muted-foreground">
                {evt.timestamp.slice(0, 16).replace("T", " ")} · {evt.type}
              </p>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
