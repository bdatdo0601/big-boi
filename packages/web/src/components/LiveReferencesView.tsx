import { PublicReferenceSchema, type PublicReference } from "@big-boi/schema";
import { ExternalLink, Search } from "lucide-react";
import { useEffect, useState } from "react";
import { z } from "zod";

import { subscribeAppSyncEvents } from "../lib/appsync-events.js";

export interface LiveReferencesViewProps {
  readonly initialReferences: readonly PublicReference[];
  readonly realtimeDns?: string;
  readonly httpDns?: string;
  readonly apiKey?: string;
}

export function LiveReferencesView(props: LiveReferencesViewProps) {
  const [references, setReferences] = useState<PublicReference[]>([...props.initialReferences]);
  const [query, setQuery] = useState("");
  const [selectedTag, setSelectedTag] = useState("all");

  useEffect(() => {
    fetch("/data/references.json")
      .then(async (res) => {
        if (!res.ok) {
          return;
        }

        const parsed = z.array(PublicReferenceSchema).safeParse(await res.json());

        if (parsed.success) {
          setReferences(parsed.data);
        }
      })
      .catch((error: Error) => {
        console.debug("Using pre-rendered references snapshot", error.message);
      });

    return subscribeAppSyncEvents(
      {
        realtimeDns: props.realtimeDns ?? "",
        httpDns: props.httpDns ?? "",
        apiKey: props.apiKey ?? "",
        channel: "/public/references",
      },
      (msg) => {
        if (msg.kind === "public.reference") {
          setReferences((prev) => [
            msg.reference,
            ...prev.filter((item) => item.id !== msg.reference.id),
          ]);
        }
      },
    );
  }, [props.realtimeDns, props.httpDns, props.apiKey]);

  const tags = Array.from(new Set(references.flatMap((r) => r.tags)));
  const q = query.trim().toLowerCase();

  const filtered = references.filter((ref) => {
    const tagMatch = selectedTag === "all" || ref.tags.includes(selectedTag);

    if (!tagMatch) {
      return false;
    }

    if (q.length === 0) {
      return true;
    }

    const haystack =
      `${ref.title} ${ref.description ?? ""} ${ref.note ?? ""} ${ref.tags.join(" ")}`.toLowerCase();

    return haystack.includes(q);
  });

  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-2 sm:flex-row">
        <div className="relative flex-1">
          <Search className="absolute top-2.5 left-3 h-4 w-4 text-muted-foreground" />
          <input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Filter references..."
            className="w-full rounded-lg border border-border bg-popover py-2 pr-3 pl-9 text-sm text-popover-foreground placeholder:text-muted-foreground"
          />
        </div>
        <select
          value={selectedTag}
          onChange={(e) => setSelectedTag(e.target.value)}
          className="rounded-lg border border-border bg-popover px-3 py-2 text-sm text-popover-foreground"
        >
          <option value="all">All tags</option>
          {tags.map((tag) => (
            <option key={tag} value={tag}>
              {tag}
            </option>
          ))}
        </select>
      </div>

      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        {filtered.map((ref) => (
          <article
            key={ref.id}
            className="flex flex-col justify-between rounded-lg border border-border bg-card p-4 shadow-md"
          >
            <div>
              <h3 className="text-lg font-semibold text-card-foreground">{ref.title}</h3>
              {ref.description !== undefined && (
                <p className="mt-1 text-sm text-input">{ref.description}</p>
              )}
              {ref.note !== undefined && (
                <p className="mt-2 rounded border border-border bg-popover p-2 text-xs text-popover-foreground">
                  {ref.note}
                </p>
              )}
            </div>
            <div className="mt-3 flex items-center justify-between gap-2 text-xs">
              <div className="flex flex-wrap gap-1">
                {ref.tags.map((tag) => (
                  <span
                    key={tag}
                    className="rounded border border-border bg-popover px-1.5 py-0.5 text-xs text-popover-foreground"
                  >
                    #{tag}
                  </span>
                ))}
              </div>
              {ref.url !== undefined && (
                <a
                  href={ref.url}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex shrink-0 items-center gap-1 font-semibold text-primary underline hover:opacity-80"
                >
                  Open
                  <ExternalLink className="h-3 w-3" />
                </a>
              )}
            </div>
          </article>
        ))}
      </div>
    </div>
  );
}
