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

type RefTab = "tags" | "recent" | "all";

interface TagGroup {
  readonly tag: string;
  readonly items: readonly PublicReference[];
}

function buildTagGroups(refs: readonly PublicReference[]): TagGroup[] {
  const map = new Map<string, PublicReference[]>();

  for (const ref of refs) {
    const refTags = ref.tags.length > 0 ? ref.tags : ["untagged"];

    for (const tag of refTags) {
      const existing = map.get(tag) ?? [];
      existing.push(ref);
      map.set(tag, existing);
    }
  }

  return Array.from(map.entries())
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([tag, items]) => ({ tag, items }));
}

export function LiveReferencesView(props: LiveReferencesViewProps) {
  const [references, setReferences] = useState<PublicReference[]>([...props.initialReferences]);
  const [activeTab, setActiveTab] = useState<RefTab>("tags");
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

  const tags = Array.from(new Set(references.flatMap((r) => r.tags))).sort((a, b) =>
    a.localeCompare(b),
  );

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

  const sortedRecent = [...filtered].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
  const tagGroups = buildTagGroups(filtered);

  const tabs: ReadonlyArray<{ readonly id: RefTab; readonly label: string }> = [
    { id: "tags", label: "Tag Based" },
    { id: "recent", label: "Recently Updated" },
    { id: "all", label: `All (${String(filtered.length)})` },
  ];

  function renderReferenceCard(ref: PublicReference) {
    return (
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
    );
  }

  return (
    <div className="space-y-5">
      <div className="rounded-lg border border-border bg-muted p-4 shadow-md">
        <div className="flex flex-wrap gap-8 border-b border-border pb-3">
          {tabs.map((tab) => (
            <button
              key={tab.id}
              type="button"
              onClick={() => setActiveTab(tab.id)}
              className={`cursor-pointer pb-2 text-sm font-black transition-colors ${
                activeTab === tab.id
                  ? "border-b-2 border-primary text-primary"
                  : "text-muted-foreground hover:text-primary"
              }`}
            >
              {tab.label}
            </button>
          ))}
        </div>

        <div className="mt-3 flex flex-col gap-2 sm:flex-row">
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
      </div>

      {activeTab === "tags" ? (
        <div className="space-y-6">
          {tagGroups.map((group) => (
            <section key={group.tag} className="space-y-3">
              <h2 className="border-b border-border/60 pb-1 text-xl font-bold text-primary">
                #{group.tag} ({String(group.items.length)})
              </h2>
              <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                {group.items.map((ref) => renderReferenceCard(ref))}
              </div>
            </section>
          ))}
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          {(activeTab === "recent" ? sortedRecent : filtered).map((ref) =>
            renderReferenceCard(ref),
          )}
        </div>
      )}
    </div>
  );
}
