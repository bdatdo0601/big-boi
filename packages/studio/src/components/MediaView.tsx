import { Film, ImagePlus, RefreshCw, Save, Search, Sparkles } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";

import {
  artifactFileUrl,
  refreshMediaPoster,
  syncObsidianVault,
  updateMediaReview,
} from "../api/client.js";
import type { MediaReview, MediaStatus } from "../api/schema.js";
import { rankMediaReviews } from "../utils/fuzzySearch.js";
import { PosterPickerModal } from "./PosterPickerModal.js";

export interface MediaViewProps {
  readonly media: readonly MediaReview[];
  readonly onRefresh: () => Promise<void>;
  readonly onToast?: ((message: string) => void) | undefined;
}

type StatusFilter = "all" | MediaStatus;

const STATUS_LABELS: Record<MediaStatus, string> = {
  consumed: "Completed",
  started: "In Progress",
  queued: "Watchlist",
};

const STATUS_BADGE_CLASSES: Record<MediaStatus, string> = {
  consumed: "border-success bg-popover text-success",
  started: "border-primary bg-popover text-primary",
  queued: "border-border bg-popover text-muted-foreground",
};

function resolvePosterSrc(item: MediaReview): string | null {
  if (item.posterAssetKey !== undefined && item.posterAssetKey.startsWith("asset://")) {
    const base = artifactFileUrl(item.posterAssetKey.slice("asset://".length));

    return `${base}?v=${encodeURIComponent(item.updatedAt)}`;
  }

  if (item.posterUrl !== undefined && item.posterUrl.length > 0) {
    return item.posterUrl;
  }

  return null;
}

export function MediaView(props: MediaViewProps) {
  const [statusFilter, setStatusFilter] = useState<StatusFilter>("all");
  const [typeFilter, setTypeFilter] = useState<string>("all");
  const [genreFilter, setGenreFilter] = useState<string>("all");
  const [missingOnly, setMissingOnly] = useState(false);
  const [searchQuery, setSearchQuery] = useState<string>("");
  const [selectedId, setSelectedId] = useState<string | null>(props.media[0]?.id ?? null);

  const [syncing, setSyncing] = useState(false);
  const [retryingPosters, setRetryingPosters] = useState(false);
  const [saving, setSaving] = useState(false);
  const [refreshingPoster, setRefreshingPoster] = useState(false);
  const [posterPickerOpen, setPosterPickerOpen] = useState(false);

  const missingPosterCount = useMemo(() => {
    let count = 0;

    for (const item of props.media) {
      if (resolvePosterSrc(item) === null) {
        count += 1;
      }
    }

    return count;
  }, [props.media]);

  const selectedItem = props.media.find((item) => item.id === selectedId) ?? props.media[0] ?? null;

  const [rating, setRating] = useState<string>(selectedItem?.rating ?? "");

  const [priorityText, setPriorityText] = useState<string>(
    selectedItem?.priority !== undefined ? String(selectedItem.priority) : "",
  );

  const [consumed, setConsumed] = useState<boolean>(selectedItem?.consumed ?? false);
  const [started, setStarted] = useState<boolean>(selectedItem?.started ?? false);
  const [ended, setEnded] = useState<boolean>(selectedItem?.ended ?? false);
  const [body, setBody] = useState<string>(selectedItem?.body ?? "");

  const syncedRef = useRef<{ id: string; updatedAt: string } | null>(
    selectedItem !== null ? { id: selectedItem.id, updatedAt: selectedItem.updatedAt } : null,
  );

  function selectItem(item: MediaReview): void {
    setSelectedId(item.id);
    setRating(item.rating ?? "");
    setPriorityText(item.priority !== undefined ? String(item.priority) : "");
    setConsumed(item.consumed);
    setStarted(item.started);
    setEnded(item.ended);
    setBody(item.body ?? "");
    syncedRef.current = { id: item.id, updatedAt: item.updatedAt };
  }

  useEffect(() => {
    if (selectedItem === null) {
      return;
    }

    const prev = syncedRef.current;

    if (prev === null || prev.id !== selectedItem.id || prev.updatedAt !== selectedItem.updatedAt) {
      setSelectedId(selectedItem.id);
      setRating(selectedItem.rating ?? "");
      setPriorityText(selectedItem.priority !== undefined ? String(selectedItem.priority) : "");
      setConsumed(selectedItem.consumed);
      setStarted(selectedItem.started);
      setEnded(selectedItem.ended);
      setBody(selectedItem.body ?? "");
      syncedRef.current = { id: selectedItem.id, updatedAt: selectedItem.updatedAt };
    }
  }, [selectedItem]);

  const mediaTypes = useMemo(() => {
    const seen = new Set<string>();

    for (const item of props.media) {
      if (item.mediaType.length > 0) {
        seen.add(item.mediaType);
      }
    }

    return [...seen].sort((a, b) => a.localeCompare(b));
  }, [props.media]);

  const genres = useMemo(() => {
    const seen = new Set<string>();

    for (const item of props.media) {
      for (const g of item.genres) {
        if (g.length > 0) {
          seen.add(g);
        }
      }
    }

    return [...seen].sort((a, b) => a.localeCompare(b));
  }, [props.media]);

  const filteredMedia = useMemo(() => {
    const out: MediaReview[] = [];

    for (const item of props.media) {
      if (statusFilter !== "all" && item.status !== statusFilter) {
        continue;
      }

      if (typeFilter !== "all" && item.mediaType !== typeFilter) {
        continue;
      }

      if (genreFilter !== "all" && !item.genres.includes(genreFilter)) {
        continue;
      }

      if (missingOnly && resolvePosterSrc(item) !== null) {
        continue;
      }

      out.push(item);
    }

    return rankMediaReviews(out, searchQuery);
  }, [props.media, statusFilter, typeFilter, genreFilter, missingOnly, searchQuery]);

  async function handleSyncVault(): Promise<void> {
    setSyncing(true);

    try {
      const res = await syncObsidianVault();
      await props.onRefresh();
      props.onToast?.(
        `Vault synced (${String(res.media.synced)} media updated, ${String(res.media.postersLoaded)} posters cached, ${String(res.media.deleted)} pruned).`,
      );
    } finally {
      setSyncing(false);
    }
  }

  async function handleRetryMissingPosters(): Promise<void> {
    setRetryingPosters(true);

    try {
      const res = await syncObsidianVault({ retryMissingPosters: true });
      await props.onRefresh();
      props.onToast?.(
        `Retried missing posters: ${String(res.media.postersLoaded)} poster(s) loaded.`,
      );
    } finally {
      setRetryingPosters(false);
    }
  }

  async function handleSaveSelected(): Promise<void> {
    if (selectedItem === null) {
      return;
    }

    setSaving(true);

    try {
      const parsedPriority = Number.parseInt(priorityText, 10);

      const updated = await updateMediaReview(selectedItem.id, {
        body,
        rating,
        consumed,
        started,
        ended,
        priority: Number.isFinite(parsedPriority) ? parsedPriority : undefined,
      });

      await props.onRefresh();
      selectItem(updated);
      props.onToast?.(`Saved "${updated.title}".`);
    } finally {
      setSaving(false);
    }
  }

  async function handleRefreshPoster(): Promise<void> {
    if (selectedItem === null) {
      return;
    }

    setRefreshingPoster(true);

    try {
      const updated = await refreshMediaPoster(selectedItem.id);
      await props.onRefresh();
      selectItem(updated);
      props.onToast?.(
        updated.posterStatus === "found"
          ? `Fetched poster for "${updated.title}".`
          : `No poster match found for "${updated.title}".`,
      );
    } finally {
      setRefreshingPoster(false);
    }
  }

  async function handlePosterApplied(updated: MediaReview): Promise<void> {
    setPosterPickerOpen(false);
    await props.onRefresh();
    selectItem(updated);
    props.onToast?.(`Updated poster for "${updated.title}".`);
  }

  const selectedPosterSrc = selectedItem !== null ? resolvePosterSrc(selectedItem) : null;

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-8">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Film className="h-4 w-4 text-primary" />
            <h2 className="text-sm font-bold text-primary">
              Hall of Media ({String(props.media.length)})
            </h2>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {missingPosterCount > 0 ? (
              <button
                type="button"
                disabled={retryingPosters || syncing}
                onClick={() => void handleRetryMissingPosters()}
                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
              >
                <Sparkles className={`h-3.5 w-3.5 ${retryingPosters ? "animate-pulse" : ""}`} />
                {retryingPosters
                  ? "Retrying Posters..."
                  : `Retry Missing Posters (${String(missingPosterCount)})`}
              </button>
            ) : null}

            <button
              type="button"
              disabled={syncing || retryingPosters}
              onClick={() => void handleSyncVault()}
              className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${syncing ? "animate-spin" : ""}`} />
              {syncing ? "Syncing..." : "Sync Vault"}
            </button>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-2 sm:grid-cols-12">
          <div
            className={`relative ${
              missingPosterCount > 0 || missingOnly ? "sm:col-span-4" : "sm:col-span-5"
            }`}
          >
            <Search className="pointer-events-none absolute left-2.5 top-2 h-3.5 w-3.5 text-muted-foreground" />
            <input
              type="search"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              placeholder="Fuzzy search titles, genres, notes..."
              className="w-full rounded border border-border bg-popover py-1.5 pl-8 pr-2.5 text-xs text-popover-foreground"
            />
          </div>

          <select
            aria-label="Filter by status"
            value={statusFilter}
            onChange={(e) => {
              const val = e.target.value;

              if (val === "all" || val === "consumed" || val === "started" || val === "queued") {
                setStatusFilter(val);
              }
            }}
            className="rounded border border-border bg-popover px-2 py-1.5 text-xs text-popover-foreground sm:col-span-2"
          >
            <option value="all">All status</option>
            <option value="consumed">Completed</option>
            <option value="started">In Progress</option>
            <option value="queued">Watchlist</option>
          </select>

          <select
            aria-label="Filter by media type"
            value={typeFilter}
            onChange={(e) => setTypeFilter(e.target.value)}
            className="rounded border border-border bg-popover px-2 py-1.5 text-xs text-popover-foreground sm:col-span-2"
          >
            <option value="all">All types</option>
            {mediaTypes.map((t) => (
              <option key={t} value={t}>
                {t}
              </option>
            ))}
          </select>

          <select
            aria-label="Filter by genre"
            value={genreFilter}
            onChange={(e) => setGenreFilter(e.target.value)}
            className={`rounded border border-border bg-popover px-2 py-1.5 text-xs text-popover-foreground ${
              missingPosterCount > 0 || missingOnly ? "sm:col-span-2" : "sm:col-span-3"
            }`}
          >
            <option value="all">All genres</option>
            {genres.map((g) => (
              <option key={g} value={g}>
                {g}
              </option>
            ))}
          </select>

          {(missingPosterCount > 0 || missingOnly) && (
            <button
              type="button"
              onClick={() => setMissingOnly((prev) => !prev)}
              className={`rounded border px-2 py-1.5 text-xs font-semibold transition sm:col-span-2 ${
                missingOnly
                  ? "border-primary bg-primary text-primary-foreground"
                  : "border-border bg-popover text-popover-foreground hover:border-primary"
              }`}
            >
              Missing ({String(missingPosterCount)})
            </button>
          )}
        </div>

        {filteredMedia.length === 0 ? (
          <p className="rounded border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
            No media items match the current filters. Point BIGBOI_OBSIDIAN_MEDIA_DIR at your Hall
            of Media vault folder and click Sync Vault.
          </p>
        ) : (
          <div className="grid max-h-[38rem] grid-cols-2 gap-3 overflow-y-auto pr-1 sm:grid-cols-3 md:grid-cols-4">
            {filteredMedia.map((item) => {
              const posterSrc = resolvePosterSrc(item);
              const active = selectedItem?.id === item.id;

              return (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => selectItem(item)}
                  className={`group flex flex-col overflow-hidden rounded-lg border text-left transition ${
                    active
                      ? "border-primary bg-popover"
                      : "border-border bg-background/60 hover:border-primary/60"
                  }`}
                >
                  <div className="relative aspect-[2/3] w-full overflow-hidden bg-muted">
                    {posterSrc !== null ? (
                      <img
                        src={posterSrc}
                        alt={item.title}
                        loading="lazy"
                        className="h-full w-full object-cover transition-transform duration-300 group-hover:scale-105"
                      />
                    ) : (
                      <div className="flex h-full w-full flex-col items-center justify-center bg-gradient-to-br from-primary/20 via-popover to-secondary/20 p-3 text-center">
                        <Film className="mb-2 h-6 w-6 text-primary/70" />
                        <span className="line-clamp-3 text-xs font-semibold text-input">
                          {item.title}
                        </span>
                      </div>
                    )}
                    <span
                      className={`absolute left-1.5 top-1.5 rounded border px-1.5 py-0.5 text-[10px] font-semibold ${STATUS_BADGE_CLASSES[item.status]}`}
                    >
                      {STATUS_LABELS[item.status]}
                    </span>
                    {item.rating !== undefined && item.rating.length > 0 && (
                      <span className="absolute right-1.5 top-1.5 rounded border border-border bg-background/90 px-1.5 py-0.5 text-[10px] font-bold text-primary">
                        {item.rating}
                      </span>
                    )}
                  </div>
                  <div className="space-y-1 p-2">
                    <p className="line-clamp-2 text-xs font-semibold text-input">{item.title}</p>
                    <p className="truncate text-[10px] text-muted-foreground">
                      {item.mediaType}
                      {item.genres.length > 0 ? ` · ${item.genres.slice(0, 2).join(", ")}` : ""}
                    </p>
                  </div>
                </button>
              );
            })}
          </div>
        )}
      </section>

      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-4">
        {selectedItem === null ? (
          <p className="text-xs text-muted-foreground">
            Select a media item to view details, change its poster, or write notes.
          </p>
        ) : (
          <>
            <div className="flex items-start gap-3 border-b border-border pb-3">
              <button
                type="button"
                onClick={() => setPosterPickerOpen(true)}
                title="Change poster"
                className="group relative aspect-[2/3] w-16 shrink-0 overflow-hidden rounded border border-border bg-muted hover:border-primary"
              >
                {selectedPosterSrc !== null ? (
                  <img
                    src={selectedPosterSrc}
                    alt={selectedItem.title}
                    className="h-full w-full object-cover"
                  />
                ) : (
                  <div className="flex h-full w-full items-center justify-center">
                    <Film className="h-5 w-5 text-primary/60" />
                  </div>
                )}
              </button>

              <div className="min-w-0 flex-1 space-y-2">
                <div>
                  <h3 className="break-words text-sm font-bold text-primary [overflow-wrap:anywhere]">
                    {selectedItem.title}
                  </h3>
                  <p className="mt-0.5 text-[11px] text-muted-foreground">
                    {selectedItem.mediaType}
                    {selectedItem.addedDate ? ` · Added ${selectedItem.addedDate}` : ""}
                    {selectedItem.ended ? " · Ended" : ""}
                  </p>
                </div>

                <div className="flex flex-wrap items-center gap-1.5">
                  <button
                    type="button"
                    onClick={() => setPosterPickerOpen(true)}
                    className="inline-flex items-center gap-1 rounded bg-primary px-2.5 py-1 text-xs font-semibold text-primary-foreground hover:opacity-90"
                  >
                    <ImagePlus className="h-3 w-3" />
                    Change Poster
                  </button>
                  <button
                    type="button"
                    disabled={refreshingPoster}
                    onClick={() => void handleRefreshPoster()}
                    title="Auto-fetch best poster match"
                    className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                  >
                    <Sparkles
                      className={`h-3 w-3 text-primary ${refreshingPoster ? "animate-spin" : ""}`}
                    />
                    {refreshingPoster ? "Fetching..." : "Auto"}
                  </button>
                  <span className="rounded border border-border bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-muted-foreground">
                    {selectedItem.posterStatus || "pending"}
                  </span>
                </div>
              </div>
            </div>

            {selectedItem.genres.length > 0 && (
              <div className="flex flex-wrap gap-1.5">
                {selectedItem.genres.map((g) => (
                  <span
                    key={g}
                    className="rounded border border-border bg-popover px-2 py-0.5 text-[10px] font-semibold text-popover-foreground"
                  >
                    {g}
                  </span>
                ))}
              </div>
            )}

            <div className="grid grid-cols-2 gap-2 text-xs">
              <label className="space-y-1">
                <span className="text-[11px] text-muted-foreground">Rating</span>
                <input
                  value={rating}
                  onChange={(e) => setRating(e.target.value)}
                  placeholder="e.g. 9/10"
                  className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
                />
              </label>
              <label className="space-y-1">
                <span className="text-[11px] text-muted-foreground">Priority</span>
                <input
                  type="number"
                  value={priorityText}
                  onChange={(e) => setPriorityText(e.target.value)}
                  placeholder="75"
                  className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
                />
              </label>
            </div>

            <div className="flex flex-wrap items-center gap-3 text-xs text-input">
              <label className="inline-flex items-center gap-1.5">
                <input
                  type="checkbox"
                  checked={consumed}
                  onChange={(e) => setConsumed(e.target.checked)}
                />
                Consumed
              </label>
              <label className="inline-flex items-center gap-1.5">
                <input
                  type="checkbox"
                  checked={started}
                  onChange={(e) => setStarted(e.target.checked)}
                />
                Started
              </label>
              <label className="inline-flex items-center gap-1.5">
                <input
                  type="checkbox"
                  checked={ended}
                  onChange={(e) => setEnded(e.target.checked)}
                />
                Ended
              </label>
            </div>

            <label className="block space-y-1">
              <span className="text-[11px] text-muted-foreground">
                Notes &amp; Review (Markdown)
              </span>
              <textarea
                value={body}
                onChange={(e) => setBody(e.target.value)}
                rows={8}
                placeholder="Write optional review notes..."
                className="w-full rounded border border-border bg-popover p-2.5 font-mono text-xs text-popover-foreground"
              />
            </label>

            <div className="flex items-center justify-between gap-2">
              <span className="truncate text-[10px] text-muted-foreground">
                Poster: {selectedItem.posterStatus || "pending"}
              </span>
              <button
                type="button"
                disabled={saving}
                onClick={() => void handleSaveSelected()}
                className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
              >
                <Save className="h-3.5 w-3.5" />
                {saving ? "Saving..." : "Save Media"}
              </button>
            </div>
          </>
        )}
      </section>

      {posterPickerOpen && selectedItem !== null && (
        <PosterPickerModal
          item={selectedItem}
          currentPosterSrc={selectedPosterSrc}
          onClose={() => setPosterPickerOpen(false)}
          onApplied={handlePosterApplied}
        />
      )}
    </div>
  );
}
