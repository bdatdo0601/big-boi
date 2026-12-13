import {
  BookmarkPlus,
  Check,
  Eye,
  Lock,
  RefreshCw,
  Search,
  Sparkles,
  Tag,
  Trash2,
} from "lucide-react";
import { useState } from "react";

import {
  createReference,
  deleteReference,
  enrichReference,
  enrichUntaggedReferences,
  patchReference,
} from "../api/client.js";
import type { Reference } from "../api/schema.js";
import { safeHttpUrl } from "../lib/safeUrl.js";
import { AlertBanner } from "./ui.js";

export interface ReferencesEventsViewProps {
  readonly references: readonly Reference[];
  readonly publicOrigin?: string | undefined;
  readonly studioUrl?: string | undefined;
  readonly onRefresh: () => Promise<void>;
}

function parseTagInput(raw: string): string[] {
  const out: string[] = [];

  for (const part of raw.split(",")) {
    const trimmed = part.trim().toLowerCase().replace(/^#/, "");

    if (trimmed.length > 0 && !out.includes(trimmed)) {
      out.push(trimmed);
    }
  }

  return out;
}

function formatHost(rawUrl: string | undefined): string {
  if (rawUrl === undefined || rawUrl.length === 0) {
    return "";
  }

  try {
    return new URL(rawUrl).hostname.replace(/^www\./i, "");
  } catch {
    return "";
  }
}

export function ReferencesEventsView(props: ReferencesEventsViewProps) {
  const [url, setUrl] = useState("");
  const [note, setNote] = useState("");
  const [tagsText, setTagsText] = useState("");
  const [visibility, setVisibility] = useState<"private" | "public">("private");
  const [filterMode, setFilterMode] = useState<"all" | "private" | "public" | "untagged">("all");
  const [searchQuery, setSearchQuery] = useState("");
  const [statusMessage, setStatusMessage] = useState<string | null>(null);
  const [errorMessage, setErrorMessage] = useState<string>("");
  const [saving, setSaving] = useState(false);
  const [busyBatch, setBusyBatch] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [editingTagsId, setEditingTagsId] = useState<string | null>(null);
  const [editingTagsDraft, setEditingTagsDraft] = useState("");

  async function handleSaveReference() {
    if (saving || (url.trim().length === 0 && note.trim().length === 0)) {
      return;
    }

    setSaving(true);
    setErrorMessage("");
    setStatusMessage(null);

    try {
      const saved = await createReference({
        url: url.trim().length > 0 ? url.trim() : undefined,
        note: note.trim().length > 0 ? note.trim() : undefined,
        tags: parseTagInput(tagsText),
        visibility,
      });

      setUrl("");
      setNote("");
      setTagsText("");
      setVisibility("private");
      setStatusMessage(
        saved.tags.length > 0
          ? `Saved "${saved.title}" (${saved.tags.map((t) => `#${t}`).join(" ")})`
          : `Saved "${saved.title}"`,
      );
      await props.onRefresh();
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setSaving(false);
    }
  }

  async function handleEnrichUntagged() {
    if (busyBatch) {
      return;
    }

    setBusyBatch(true);
    setErrorMessage("");

    try {
      const res = await enrichUntaggedReferences();
      setStatusMessage(
        `Auto-tag backfill: ${String(res.updated)} updated, ${String(res.skipped)} skipped, ${String(res.failed)} failed`,
      );
      await props.onRefresh();
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusyBatch(false);
    }
  }

  async function handleEnrichOne(id: string) {
    if (busyId !== null) {
      return;
    }

    setBusyId(id);
    setErrorMessage("");

    try {
      const res = await enrichReference(id);
      setStatusMessage(
        res.updated
          ? `Enriched "${res.reference.title}"`
          : `No new metadata found for "${res.reference.title}"`,
      );
      await props.onRefresh();
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusyId(null);
    }
  }

  async function handleSaveEditedTags(id: string) {
    if (busyId !== null) {
      return;
    }

    setBusyId(id);
    setErrorMessage("");

    try {
      await patchReference(id, { tags: parseTagInput(editingTagsDraft) });
      setEditingTagsId(null);
      setEditingTagsDraft("");
      await props.onRefresh();
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusyId(null);
    }
  }

  async function handleToggleVisibility(ref: Reference) {
    if (busyId !== null) {
      return;
    }

    setBusyId(ref.id);
    setErrorMessage("");

    try {
      await patchReference(ref.id, {
        visibility: ref.visibility === "public" ? "private" : "public",
      });
      await props.onRefresh();
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusyId(null);
    }
  }

  async function handleToggleReadState(ref: Reference) {
    if (busyId !== null) {
      return;
    }

    setBusyId(ref.id);
    setErrorMessage("");

    try {
      await patchReference(ref.id, {
        readState: ref.readState === "archived" ? "unread" : "archived",
      });
      await props.onRefresh();
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusyId(null);
    }
  }

  async function handleDelete(ref: Reference) {
    if (busyId !== null) {
      return;
    }

    setBusyId(ref.id);
    setErrorMessage("");

    try {
      await deleteReference(ref.id);
      setStatusMessage(`Deleted "${ref.title}"`);
      await props.onRefresh();
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusyId(null);
    }
  }

  const untaggedCount = props.references.filter((r) => r.tags.length === 0).length;
  const q = searchQuery.trim().toLowerCase();

  const filteredRefs = props.references.filter((r) => {
    if (filterMode === "private" && r.visibility !== "private") {
      return false;
    }

    if (filterMode === "public" && r.visibility !== "public") {
      return false;
    }

    if (filterMode === "untagged" && r.tags.length > 0) {
      return false;
    }

    if (q.length > 0) {
      const hay =
        `${r.title} ${r.url ?? ""} ${r.description ?? ""} ${r.note ?? ""} ${r.siteName ?? ""} ${r.tags.join(" ")}`.toLowerCase();

      return q.split(/\s+/).every((tok) => hay.includes(tok));
    }

    return true;
  });

  return (
    <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <h2 className="text-sm font-bold text-primary">References &amp; Read Later</h2>
          <span className="font-mono text-[11px] text-muted-foreground">
            {String(props.references.length)} total · {String(untaggedCount)} untagged
          </span>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            disabled={busyBatch}
            onClick={() => void handleEnrichUntagged()}
            className="inline-flex cursor-pointer items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-medium text-popover-foreground hover:border-primary disabled:opacity-50"
          >
            <Sparkles className="h-3.5 w-3.5 text-primary" />
            <span>{busyBatch ? "Auto-tagging..." : "Auto-tag Untagged"}</span>
          </button>
          <select
            value={filterMode}
            onChange={(e) => {
              const val = e.target.value;

              if (val === "private" || val === "public" || val === "all" || val === "untagged") {
                setFilterMode(val);
              }
            }}
            className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
          >
            <option value="all">All</option>
            <option value="private">Private only</option>
            <option value="public">Public only</option>
            <option value="untagged">Untagged ({String(untaggedCount)})</option>
          </select>
        </div>
      </div>

      <div className="grid grid-cols-1 gap-2 rounded border border-border bg-popover/50 p-3 sm:grid-cols-12">
        <input
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          placeholder="https://..."
          className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground sm:col-span-4"
        />
        <input
          value={note}
          onChange={(e) => setNote(e.target.value)}
          placeholder="Optional note"
          className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground sm:col-span-3"
        />
        <input
          value={tagsText}
          onChange={(e) => setTagsText(e.target.value)}
          placeholder="Tags (auto-tagged if blank)"
          className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground sm:col-span-3"
        />
        <button
          type="button"
          onClick={() => setVisibility((v) => (v === "public" ? "private" : "public"))}
          aria-pressed={visibility === "public"}
          className={`inline-flex cursor-pointer items-center justify-center gap-1 rounded border px-2 py-1.5 text-xs font-semibold sm:col-span-1 ${
            visibility === "public"
              ? "border-primary bg-primary text-primary-foreground"
              : "border-border bg-popover text-popover-foreground hover:border-primary"
          }`}
          title="One-tap visibility toggle"
        >
          {visibility === "public" ? (
            <Eye className="h-3.5 w-3.5" />
          ) : (
            <Lock className="h-3.5 w-3.5" />
          )}
          <span>{visibility === "public" ? "Public" : "Private"}</span>
        </button>
        <button
          type="button"
          disabled={saving}
          onClick={() => void handleSaveReference()}
          className="inline-flex cursor-pointer items-center justify-center rounded bg-primary px-2 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50 sm:col-span-1"
          aria-label="Save reference"
        >
          <BookmarkPlus className="h-4 w-4" />
        </button>
      </div>

      <div className="relative">
        <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
        <input
          type="search"
          value={searchQuery}
          onChange={(e) => setSearchQuery(e.target.value)}
          placeholder="Search titles, URLs, descriptions, notes, or tags..."
          className="w-full rounded border border-border bg-background/60 py-1.5 pr-3 pl-8 text-xs text-foreground placeholder:text-muted-foreground focus:border-primary focus:outline-none"
        />
      </div>

      {errorMessage.length > 0 && <AlertBanner variant="danger">{errorMessage}</AlertBanner>}

      {statusMessage !== null && (
        <p className="rounded border border-border bg-popover px-3 py-1.5 text-xs text-popover-foreground">
          {statusMessage}
        </p>
      )}

      <div className="max-h-[34rem] divide-y divide-border overflow-y-auto overflow-x-hidden">
        {filteredRefs.map((ref) => {
          const host = ref.siteName ?? formatHost(ref.url);
          const isBusy = busyId === ref.id;
          const isEditingTags = editingTagsId === ref.id;

          return (
            <div
              key={ref.id}
              className="flex min-w-0 flex-wrap items-start justify-between gap-3 py-3 text-xs"
            >
              <div className="min-w-0 flex-1 space-y-1">
                <div className="flex min-w-0 items-center gap-2">
                  <p className="min-w-0 truncate font-semibold text-foreground">{ref.title}</p>
                  {host.length > 0 && (
                    <span className="shrink-0 font-mono text-[10px] text-muted-foreground">
                      {host}
                    </span>
                  )}
                  {ref.contentKind !== undefined && ref.contentKind.length > 0 && (
                    <span className="shrink-0 rounded border border-border px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
                      {ref.contentKind}
                    </span>
                  )}
                </div>
                {ref.url !== undefined &&
                  (() => {
                    const safeUrl = safeHttpUrl(ref.url);

                    return safeUrl !== null ? (
                      <a
                        href={safeUrl}
                        target="_blank"
                        rel="noreferrer"
                        title={safeUrl}
                        className="block max-w-full truncate text-primary hover:underline"
                      >
                        {ref.url}
                      </a>
                    ) : (
                      <span className="block max-w-full truncate text-muted-foreground">
                        {ref.url}
                      </span>
                    );
                  })()}
                {ref.description !== undefined && ref.description.length > 0 && (
                  <p className="line-clamp-2 break-words text-muted-foreground [overflow-wrap:anywhere]">
                    {ref.description}
                  </p>
                )}
                {ref.note !== undefined && ref.note.length > 0 && (
                  <p className="break-words text-foreground/80 italic [overflow-wrap:anywhere]">
                    Note: {ref.note}
                  </p>
                )}
                {isEditingTags ? (
                  <div className="mt-1.5 flex items-center gap-1.5">
                    <input
                      value={editingTagsDraft}
                      onChange={(e) => setEditingTagsDraft(e.target.value)}
                      placeholder="comma-separated dot tags (e.g. dev.go, ai.agents)"
                      className="min-w-0 flex-1 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                    />
                    <button
                      type="button"
                      disabled={isBusy}
                      onClick={() => void handleSaveEditedTags(ref.id)}
                      className="inline-flex cursor-pointer items-center gap-1 rounded bg-primary px-2 py-1 text-[11px] font-semibold text-primary-foreground"
                    >
                      <Check className="h-3 w-3" />
                      Save
                    </button>
                    <button
                      type="button"
                      onClick={() => setEditingTagsId(null)}
                      className="cursor-pointer rounded border border-border px-2 py-1 text-[11px] text-muted-foreground"
                    >
                      Cancel
                    </button>
                  </div>
                ) : (
                  <div className="flex flex-wrap items-center gap-1 pt-0.5">
                    {ref.tags.map((tag) => (
                      <button
                        key={tag}
                        type="button"
                        onClick={() => setSearchQuery(tag)}
                        className="cursor-pointer rounded border border-border bg-popover px-1.5 py-0.5 font-mono text-[10px] text-popover-foreground hover:border-primary"
                      >
                        #{tag}
                      </button>
                    ))}
                    <button
                      type="button"
                      onClick={() => {
                        setEditingTagsId(ref.id);
                        setEditingTagsDraft(ref.tags.join(", "));
                      }}
                      className="inline-flex cursor-pointer items-center gap-1 rounded border border-dashed border-border px-1.5 py-0.5 text-[10px] text-muted-foreground hover:border-primary hover:text-foreground"
                    >
                      <Tag className="h-2.5 w-2.5" />
                      {ref.tags.length === 0 ? "Add tags" : "Edit"}
                    </button>
                  </div>
                )}
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                {ref.url !== undefined && ref.url.length > 0 && (
                  <button
                    type="button"
                    disabled={isBusy}
                    onClick={() => void handleEnrichOne(ref.id)}
                    title="Re-scrape metadata and auto-tag"
                    className="inline-flex cursor-pointer items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground hover:border-primary disabled:opacity-50"
                  >
                    <RefreshCw className={`h-3 w-3 ${isBusy ? "animate-spin" : ""}`} />
                  </button>
                )}
                <button
                  type="button"
                  disabled={isBusy}
                  onClick={() => void handleToggleVisibility(ref)}
                  className="inline-flex cursor-pointer items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground hover:border-primary disabled:opacity-50"
                >
                  <Eye className="h-3 w-3" />
                  {ref.visibility}
                </button>
                <button
                  type="button"
                  disabled={isBusy}
                  onClick={() => void handleToggleReadState(ref)}
                  className="cursor-pointer rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground hover:border-primary disabled:opacity-50"
                >
                  {ref.readState}
                </button>
                <button
                  type="button"
                  disabled={isBusy}
                  onClick={() => void handleDelete(ref)}
                  title="Delete reference"
                  aria-label={`Delete ${ref.title}`}
                  className="inline-flex cursor-pointer items-center rounded border border-border bg-popover p-1 text-muted-foreground hover:border-destructive hover:text-destructive disabled:opacity-50"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>
          );
        })}
        {filteredRefs.length === 0 && (
          <p className="py-6 text-center text-xs text-muted-foreground">
            No references match this filter.
          </p>
        )}
      </div>

      <details className="border-t border-border pt-3 text-xs text-muted-foreground">
        <summary className="cursor-pointer font-semibold text-foreground hover:text-primary">
          Capture Everywhere (Android PWA · iOS Shortcuts · Discord #references)
        </summary>
        <div className="mt-2 space-y-1.5 leading-relaxed">
          <p>
            <strong className="text-foreground">Android / Desktop PWA:</strong> Install{" "}
            <code>{props.publicOrigin ?? "your public site"}</code> and share directly to{" "}
            <code>/share-target</code> (posts straight here on Nebula, or queues in local outbox
            off-VPN).
          </p>
          <p>
            <strong className="text-foreground">iOS &amp; Off-VPN:</strong> Share links into Fleet
            Discord <code>#references</code> (include <code>#public</code> to publish), or build an
            Apple Share-Sheet Shortcut posting to your Discord webhook or{" "}
            <code>
              {props.studioUrl
                ? `${props.studioUrl.replace(/\/+$/, "")}/api/references`
                : "<your-studio-url>/api/references"}
            </code>
            .
          </p>
        </div>
      </details>
    </section>
  );
}
