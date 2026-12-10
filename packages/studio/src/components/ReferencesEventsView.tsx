import { BookmarkPlus, Eye } from "lucide-react";
import { useState } from "react";

import { createReference, patchReference } from "../api/client.js";
import type { Reference } from "../api/schema.js";

export interface ReferencesEventsViewProps {
  readonly references: readonly Reference[];
  readonly onRefresh: () => Promise<void>;
}

export function ReferencesEventsView(props: ReferencesEventsViewProps) {
  const [url, setUrl] = useState("");
  const [note, setNote] = useState("");
  const [visibility, setVisibility] = useState<"private" | "public">("private");
  const [filterVis, setFilterVis] = useState<"all" | "private" | "public">("all");

  async function handleSaveReference() {
    if (url.trim().length === 0 && note.trim().length === 0) {
      return;
    }

    await createReference({
      url: url.trim().length > 0 ? url.trim() : undefined,
      note: note.trim().length > 0 ? note.trim() : undefined,
      tags: [],
      visibility,
    });
    setUrl("");
    setNote("");
    await props.onRefresh();
  }

  const filteredRefs =
    filterVis === "all"
      ? props.references
      : props.references.filter((r) => r.visibility === filterVis);

  return (
    <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md">
      <div className="flex items-center justify-between gap-2">
        <h2 className="text-sm font-bold text-primary">References &amp; Read Later</h2>
        <select
          value={filterVis}
          onChange={(e) => {
            const val = e.target.value;

            if (val === "private" || val === "public" || val === "all") {
              setFilterVis(val);
            }
          }}
          className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
        >
          <option value="all">All</option>
          <option value="private">Private only</option>
          <option value="public">Public only</option>
        </select>
      </div>

      <div className="grid grid-cols-1 gap-2 rounded border border-border bg-popover/50 p-3 sm:grid-cols-12">
        <input
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          placeholder="https://..."
          className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground sm:col-span-5"
        />
        <input
          value={note}
          onChange={(e) => setNote(e.target.value)}
          placeholder="Optional note"
          className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground sm:col-span-4"
        />
        <select
          value={visibility}
          onChange={(e) => setVisibility(e.target.value === "public" ? "public" : "private")}
          className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground sm:col-span-2"
        >
          <option value="private">Private</option>
          <option value="public">Public</option>
        </select>
        <button
          type="button"
          onClick={() => void handleSaveReference()}
          className="inline-flex items-center justify-center rounded bg-primary px-2 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 sm:col-span-1"
          aria-label="Save reference"
        >
          <BookmarkPlus className="h-4 w-4" />
        </button>
      </div>

      <div className="max-h-[34rem] space-y-2 overflow-y-auto overflow-x-hidden">
        {filteredRefs.map((ref) => (
          <div
            key={ref.id}
            className="flex min-w-0 flex-wrap items-start justify-between gap-3 overflow-hidden rounded border border-border bg-background/60 p-3 text-xs"
          >
            <div className="min-w-0 flex-1 space-y-1">
              <p className="break-words font-semibold text-foreground [overflow-wrap:anywhere]">
                {ref.title}
              </p>
              {ref.url !== undefined && (
                <a
                  href={ref.url}
                  target="_blank"
                  rel="noreferrer"
                  title={ref.url}
                  className="block max-w-full truncate text-primary hover:underline"
                >
                  {ref.url}
                </a>
              )}
              {ref.note !== undefined && (
                <p className="break-words text-muted-foreground [overflow-wrap:anywhere]">
                  {ref.note}
                </p>
              )}
            </div>
            <div className="flex shrink-0 items-center gap-1.5">
              <button
                type="button"
                onClick={() =>
                  void patchReference(ref.id, {
                    visibility: ref.visibility === "public" ? "private" : "public",
                  }).then(props.onRefresh)
                }
                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground hover:border-primary"
              >
                <Eye className="h-3 w-3" />
                {ref.visibility}
              </button>
              <button
                type="button"
                onClick={() =>
                  void patchReference(ref.id, {
                    readState: ref.readState === "archived" ? "unread" : "archived",
                  }).then(props.onRefresh)
                }
                className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground hover:border-primary"
              >
                {ref.readState}
              </button>
            </div>
          </div>
        ))}
      </div>
    </section>
  );
}
