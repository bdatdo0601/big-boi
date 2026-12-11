import {
  Check,
  Copy,
  ExternalLink,
  Eye,
  EyeOff,
  KeyRound,
  Pencil,
  Plus,
  RefreshCw,
  Rss,
  Search,
  Trash2,
  Volume2,
  VolumeX,
} from "lucide-react";
import { useEffect, useMemo, useState } from "react";

import {
  createFeedSource,
  deleteFeedSource,
  patchFeedItem,
  patchFeedSource,
  refreshInterestStream,
  rotateInterestToken,
  updateInterestConfig,
} from "../api/client.js";
import type {
  FeedSource,
  InterestConfig,
  InterestStateResponse,
  InterestTokenRotateResponse,
  MergedFeedItem,
} from "../api/schema.js";
import { AlertBanner, Badge } from "./ui.js";

export interface InterestStreamViewProps {
  readonly state: InterestStateResponse | null;
  readonly onStateChange: (next: InterestStateResponse) => void;
  readonly onRefresh: () => Promise<void>;
  readonly onToast: (message: string) => void;
}

function splitSubreddits(raw: string): string[] {
  const out: string[] = [];

  for (const part of raw.split(/[\s,+]+/)) {
    const trimmed = part
      .trim()
      .replace(/^\/?r\//i, "")
      .replace(/\/+$/, "");

    if (trimmed.length > 0) {
      out.push(trimmed);
    }
  }

  return out;
}

type RedditSortMode = "hot" | "top" | "new" | "rising";

type RedditTimeframeMode = "hour" | "day" | "week" | "month" | "year" | "all";

function parseRedditSort(raw: string): RedditSortMode {
  switch (raw) {
    case "hot":
    case "top":
    case "new":
    case "rising":
      return raw;
    default:
      return "top";
  }
}

function parseRedditTimeframe(raw: string): RedditTimeframeMode {
  switch (raw) {
    case "hour":
    case "day":
    case "week":
    case "month":
    case "year":
    case "all":
      return raw;
    default:
      return "day";
  }
}

function splitCsv(raw: string): string[] {
  const out: string[] = [];

  for (const part of raw.split(",")) {
    const trimmed = part.trim();

    if (trimmed.length > 0) {
      out.push(trimmed);
    }
  }

  return out;
}

function formatShortTimestamp(iso: string): string {
  const parsed = Date.parse(iso);

  if (!Number.isFinite(parsed)) {
    return iso;
  }

  return new Date(parsed).toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

function originVariant(origin: string): "info" | "ok" | "warn" | "neutral" {
  switch (origin) {
    case "rss":
      return "info";
    case "event":
      return "ok";
    case "fleet_event":
      return "warn";
    default:
      return "neutral";
  }
}

export function InterestStreamView(props: InterestStreamViewProps) {
  const [searchQuery, setSearchQuery] = useState("");
  const [sourceFilter, setSourceFilter] = useState("all");
  const [unreadOnly, setUnreadOnly] = useState(false);
  const [showMuted, setShowMuted] = useState(false);

  const [newMode, setNewMode] = useState<"rss" | "reddit">("rss");
  const [newName, setNewName] = useState("");
  const [newUrl, setNewUrl] = useState("");
  const [newSubreddits, setNewSubreddits] = useState("");
  const [newRedditSort, setNewRedditSort] = useState<RedditSortMode>("top");
  const [newRedditTimeframe, setNewRedditTimeframe] = useState<RedditTimeframeMode>("day");
  const [newRedditLimit, setNewRedditLimit] = useState(5);
  const [newTags, setNewTags] = useState("");

  const [editingSourceId, setEditingSourceId] = useState<string | null>(null);
  const [editSubreddits, setEditSubreddits] = useState("");
  const [editRedditSort, setEditRedditSort] = useState<RedditSortMode>("top");
  const [editRedditTimeframe, setEditRedditTimeframe] = useState<RedditTimeframeMode>("day");
  const [editRedditLimit, setEditRedditLimit] = useState(5);

  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [localError, setLocalError] = useState("");
  const [rotatedToken, setRotatedToken] = useState<InterestTokenRotateResponse | null>(null);
  const [confirmRotate, setConfirmRotate] = useState(false);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const [draftConfig, setDraftConfig] = useState<InterestConfig | null>(null);
  const [eventTypesText, setEventTypesText] = useState("");
  const [eventSourcesText, setEventSourcesText] = useState("");

  const stateConfig = props.state?.config ?? null;

  useEffect(() => {
    if (stateConfig !== null) {
      setDraftConfig(stateConfig);
      setEventTypesText(stateConfig.eventTypes.join(", "));
      setEventSourcesText(stateConfig.eventSources.join(", "));
    }
  }, [stateConfig]);

  const sourceOptions = useMemo(() => {
    const seen = new Set<string>();
    const options: string[] = [];

    if (props.state === null) {
      return options;
    }

    for (const item of props.state.mergedItems) {
      if (!seen.has(item.sourceName)) {
        seen.add(item.sourceName);
        options.push(item.sourceName);
      }
    }

    for (const src of props.state.sources) {
      if (src.kind !== "reddit" && !seen.has(src.name)) {
        seen.add(src.name);
        options.push(src.name);
      }
    }

    return options;
  }, [props.state]);

  const readerItems = useMemo(() => {
    if (props.state === null) {
      return [];
    }

    const baseItems: MergedFeedItem[] = [];

    for (const item of props.state.mergedItems) {
      baseItems.push(item);
    }

    if (showMuted) {
      for (const fi of props.state.items) {
        if (!fi.muted) {
          continue;
        }

        baseItems.push({
          id: fi.id,
          guid: fi.guid,
          origin: "rss",
          kind: "feed",
          sourceId: fi.sourceId,
          sourceName: fi.sourceName,
          title: fi.title,
          url: fi.url,
          summary: fi.summary,
          author: fi.author,
          tags: fi.tags,
          publishedAt: fi.publishedAt,
          read: fi.read,
          muted: fi.muted,
        });
      }
    }

    const q = searchQuery.trim().toLowerCase();
    const filtered: MergedFeedItem[] = [];

    for (const item of baseItems) {
      if (!showMuted && item.muted) {
        continue;
      }

      if (unreadOnly && item.read) {
        continue;
      }

      if (sourceFilter !== "all" && item.sourceName !== sourceFilter) {
        continue;
      }

      if (q.length > 0) {
        const haystack = [
          item.title,
          item.summary ?? "",
          item.sourceName,
          item.kind,
          item.tags.join(" "),
        ]
          .join(" ")
          .toLowerCase();

        if (!haystack.includes(q)) {
          continue;
        }
      }

      filtered.push(item);
    }

    return filtered;
  }, [props.state, searchQuery, sourceFilter, unreadOnly, showMuted]);

  async function handleRefreshAll(sourceId?: string): Promise<void> {
    setBusyAction(sourceId ?? "refresh");
    setLocalError("");

    try {
      const next = await refreshInterestStream(sourceId);

      props.onStateChange(next);
      props.onToast("Interest stream refreshed and synced.");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to refresh interest stream");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleAddSource(): Promise<void> {
    if (newMode === "reddit") {
      const subs = splitSubreddits(newSubreddits);

      if (subs.length === 0) {
        setLocalError("Enter at least one subreddit name.");

        return;
      }

      setBusyAction("add-source");
      setLocalError("");

      try {
        await createFeedSource({
          name: newName.trim().length > 0 ? newName.trim() : "Reddit",
          kind: "reddit",
          subreddits: subs,
          redditSort: newRedditSort,
          redditTimeframe: newRedditTimeframe,
          redditLimit: newRedditLimit,
          tags: splitCsv(newTags),
        });
        setNewName("");
        setNewSubreddits("");
        setNewTags("");
        await props.onRefresh();
        props.onToast("Reddit OAuth source added.");
      } catch (err) {
        setLocalError(err instanceof Error ? err.message : "Failed to add Reddit source");
      } finally {
        setBusyAction(null);
      }

      return;
    }

    if (newUrl.trim().length === 0) {
      setLocalError("Feed URL is required.");

      return;
    }

    setBusyAction("add-source");
    setLocalError("");

    try {
      await createFeedSource({
        name: newName.trim(),
        kind: "rss",
        url: newUrl.trim(),
        tags: splitCsv(newTags),
      });
      setNewName("");
      setNewUrl("");
      setNewTags("");
      await props.onRefresh();
      props.onToast("Feed source added and polled.");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to add feed source");
    } finally {
      setBusyAction(null);
    }
  }

  function startEditingRedditSource(src: FeedSource): void {
    setEditingSourceId(src.id);
    setEditSubreddits(src.subreddits.join(", "));
    setEditRedditSort(parseRedditSort(src.redditSort ?? "top"));
    setEditRedditTimeframe(parseRedditTimeframe(src.redditTimeframe ?? "day"));
    setEditRedditLimit(src.redditLimit ?? 5);
  }

  async function handleSaveRedditEdit(id: string): Promise<void> {
    const subs = splitSubreddits(editSubreddits);

    if (subs.length === 0) {
      setLocalError("Enter at least one subreddit name.");

      return;
    }

    setBusyAction(`edit-${id}`);
    setLocalError("");

    try {
      await patchFeedSource(id, {
        subreddits: subs,
        redditSort: editRedditSort,
        redditTimeframe: editRedditTimeframe,
        redditLimit: editRedditLimit,
      });

      const next = await refreshInterestStream(id);

      props.onStateChange(next);
      setEditingSourceId(null);
      props.onToast("Updated subreddits and refreshed.");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to update Reddit source");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleToggleSource(id: string, enabled: boolean): Promise<void> {
    setBusyAction(`toggle-${id}`);
    setLocalError("");

    try {
      await patchFeedSource(id, { enabled });
      await props.onRefresh();
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to update feed source");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleDeleteSource(id: string): Promise<void> {
    setBusyAction(`delete-${id}`);
    setLocalError("");

    try {
      await deleteFeedSource(id);
      await props.onRefresh();
      props.onToast("Feed source removed.");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to delete feed source");
    } finally {
      setBusyAction(null);
    }
  }

  async function handlePatchItem(
    id: string,
    patch: { readonly muted?: boolean; readonly read?: boolean },
  ): Promise<void> {
    setBusyAction(`item-${id}`);
    setLocalError("");

    try {
      await patchFeedItem(id, patch);
      await props.onRefresh();
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to update item");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleSaveConfig(override?: InterestConfig): Promise<void> {
    const target = override ?? draftConfig;

    if (target === null) {
      return;
    }

    setBusyAction("save-config");
    setLocalError("");

    try {
      const payload: InterestConfig = {
        ...target,
        includeFleetBusEvents:
          target.visibility === "public" ? false : target.includeFleetBusEvents,
        eventTypes: splitCsv(eventTypesText),
        eventSources: splitCsv(eventSourcesText),
      };

      const next = await updateInterestConfig(payload);

      props.onStateChange(next);
      props.onToast("Stream settings saved.");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to save stream settings");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleRotateToken(): Promise<void> {
    setBusyAction("rotate-token");
    setLocalError("");

    try {
      const rotated = await rotateInterestToken();

      setRotatedToken(rotated);
      setConfirmRotate(false);
      await props.onRefresh();
      props.onToast("Generated new private feed token and synced S3.");
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Failed to rotate interest feed token");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleCopyText(key: string, value: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedKey(key);
      props.onToast("Copied URL to clipboard.");
      setTimeout(() => {
        setCopiedKey((current) => (current === key ? null : current));
      }, 2000);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : "Clipboard write failed");
    }
  }

  if (props.state === null || draftConfig === null) {
    return (
      <div className="rounded-lg border border-border bg-card p-6 text-sm text-muted-foreground">
        Loading Interest Stream...
      </div>
    );
  }

  const isPublic = draftConfig.visibility === "public";

  const displayRssUrl = isPublic
    ? props.state.feedUrls.publicRss
    : (rotatedToken?.rssUrl ?? `${props.state.feedUrls.privateRss}?token=<token>`);

  const displayJsonUrl = isPublic
    ? props.state.feedUrls.publicJson
    : (rotatedToken?.jsonUrl ?? `${props.state.feedUrls.privateJson}?token=<token>&limit=15`);

  const canCopyFeedUrl = isPublic || rotatedToken !== null;

  return (
    <div className="space-y-4">
      {localError.length > 0 && <AlertBanner variant="danger">{localError}</AlertBanner>}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
        <section className="min-w-0 space-y-3 rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-8">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Rss className="h-4 w-4 text-primary" />
              <h2 className="text-sm font-bold text-primary">Interest Visual Reader</h2>
              <Badge variant="info">{String(readerItems.length)}</Badge>
              <Badge variant={isPublic ? "ok" : "warn"}>
                {isPublic ? "Public" : "Private (Token-gated)"}
              </Badge>
            </div>
            <button
              type="button"
              disabled={busyAction !== null}
              onClick={() => void handleRefreshAll()}
              className="btn btn-sm btn-primary"
            >
              <RefreshCw
                className={`h-3.5 w-3.5${busyAction === "refresh" ? " animate-spin" : ""}`}
              />
              <span>{busyAction === "refresh" ? "Refreshing..." : "Refresh & Sync"}</span>
            </button>
          </div>

          <div className="flex flex-wrap items-center gap-2 rounded border border-border bg-popover/50 p-2.5">
            <div className="relative min-w-[12rem] flex-1">
              <Search className="pointer-events-none absolute left-2.5 top-2 h-3.5 w-3.5 text-muted-foreground" />
              <input
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder="Search merged feed items..."
                className="w-full rounded border border-border bg-popover py-1 pl-8 pr-2.5 text-xs text-popover-foreground"
              />
            </div>
            <select
              aria-label="Filter by source"
              value={sourceFilter}
              onChange={(e) => setSourceFilter(e.target.value)}
              className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
            >
              <option value="all">All sources</option>
              {sourceOptions.map((name) => (
                <option key={name} value={name}>
                  {name}
                </option>
              ))}
            </select>
            <label className="inline-flex cursor-pointer items-center gap-1.5 text-xs text-foreground">
              <input
                type="checkbox"
                checked={unreadOnly}
                onChange={(e) => setUnreadOnly(e.target.checked)}
              />
              <span>Unread only</span>
            </label>
            <label className="inline-flex cursor-pointer items-center gap-1.5 text-xs text-foreground">
              <input
                type="checkbox"
                checked={showMuted}
                onChange={(e) => setShowMuted(e.target.checked)}
              />
              <span>Show muted</span>
            </label>
          </div>

          {readerItems.length === 0 ? (
            <div className="rounded border border-dashed border-border p-6 text-center text-xs text-muted-foreground">
              No items match the current filters. Add an RSS feed on the right or enable internal
              events.
            </div>
          ) : (
            <div className="max-h-[46rem] space-y-2.5 overflow-y-auto pr-1">
              {readerItems.map((item) => (
                <article
                  key={`${item.origin}-${item.id}`}
                  className={`space-y-1.5 rounded border border-border p-3 text-xs transition-colors ${
                    item.read ? "bg-background/40 opacity-75" : "bg-background/80"
                  }`}
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Badge variant={originVariant(item.origin)}>{item.sourceName}</Badge>
                      <Badge variant="neutral">{item.kind}</Badge>
                      <span className="text-[11px] text-muted-foreground">
                        {formatShortTimestamp(item.publishedAt)}
                      </span>
                      {item.muted && <Badge variant="danger">Muted</Badge>}
                    </div>

                    {item.origin === "rss" && (
                      <div className="flex items-center gap-1">
                        <button
                          type="button"
                          title={item.read ? "Mark unread" : "Mark read"}
                          disabled={busyAction === `item-${item.id}`}
                          onClick={() => void handlePatchItem(item.id, { read: !item.read })}
                          className="btn btn-sm"
                        >
                          {item.read ? <EyeOff className="h-3 w-3" /> : <Eye className="h-3 w-3" />}
                          <span>{item.read ? "Unread" : "Read"}</span>
                        </button>
                        <button
                          type="button"
                          title={item.muted ? "Unmute item" : "Mute item"}
                          disabled={busyAction === `item-${item.id}`}
                          onClick={() => void handlePatchItem(item.id, { muted: !item.muted })}
                          className="btn btn-sm"
                        >
                          {item.muted ? (
                            <Volume2 className="h-3 w-3" />
                          ) : (
                            <VolumeX className="h-3 w-3" />
                          )}
                          <span>{item.muted ? "Unmute" : "Mute"}</span>
                        </button>
                      </div>
                    )}
                  </div>

                  <div>
                    {item.url !== undefined && item.url.length > 0 ? (
                      <a
                        href={item.url}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center gap-1 text-sm font-semibold text-foreground hover:text-primary hover:underline"
                      >
                        <span>{item.title}</span>
                        <ExternalLink className="h-3 w-3 shrink-0" />
                      </a>
                    ) : (
                      <p className="text-sm font-semibold text-foreground">{item.title}</p>
                    )}
                  </div>

                  {item.summary !== undefined && item.summary.length > 0 && (
                    <p className="leading-relaxed text-muted-foreground">{item.summary}</p>
                  )}

                  {item.tags.length > 0 && (
                    <div className="flex flex-wrap gap-1">
                      {item.tags.map((tag) => (
                        <Badge key={tag} variant="neutral">
                          {tag}
                        </Badge>
                      ))}
                    </div>
                  )}
                </article>
              ))}
            </div>
          )}
        </section>

        <aside className="min-w-0 space-y-4 lg:col-span-4">
          <section className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-md">
            <div className="flex items-center justify-between gap-2">
              <h3 className="text-sm font-bold text-primary">TRMNL &amp; Tool Connect</h3>
              <Badge variant={props.state.tokenConfigured ? "ok" : "warn"}>
                {props.state.tokenConfigured ? "Token active" : "No token"}
              </Badge>
            </div>

            <div className="space-y-1.5 text-xs">
              <label className="block font-semibold text-foreground">Stream Visibility</label>
              <select
                aria-label="Stream visibility"
                value={draftConfig.visibility}
                onChange={(e) => {
                  const vis = e.target.value === "public" ? "public" : "private";

                  const updated: InterestConfig = {
                    ...draftConfig,
                    visibility: vis,
                    includeFleetBusEvents:
                      vis === "public" ? false : draftConfig.includeFleetBusEvents,
                  };

                  setDraftConfig(updated);
                  void handleSaveConfig(updated);
                }}
                className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
              >
                <option value="private">Private — Token-gated (/api/interest/*)</option>
                <option value="public">Public — Open (/interest/rss.xml &amp; /interest/)</option>
              </select>
            </div>

            {!isPublic && (
              <div className="space-y-2">
                {!props.state.tokenConfigured || !confirmRotate ? (
                  <button
                    type="button"
                    disabled={busyAction === "rotate-token"}
                    onClick={() => {
                      if (!props.state?.tokenConfigured) {
                        void handleRotateToken();
                      } else {
                        setConfirmRotate(true);
                      }
                    }}
                    className="btn btn-sm btn-primary w-full justify-center"
                  >
                    <KeyRound className="h-3.5 w-3.5" />
                    <span>
                      {props.state.tokenConfigured ? "Rotate Feed Token" : "Generate Feed Token"}
                    </span>
                  </button>
                ) : (
                  <div className="space-y-2 rounded border border-border bg-popover/60 p-2.5 text-xs">
                    <p className="text-muted-foreground">
                      Rotating invalidates the previous token on TRMNL and other tools.
                    </p>
                    <div className="flex gap-2">
                      <button
                        type="button"
                        disabled={busyAction === "rotate-token"}
                        onClick={() => void handleRotateToken()}
                        className="btn btn-sm btn-primary flex-1 justify-center"
                      >
                        Confirm Rotate
                      </button>
                      <button
                        type="button"
                        onClick={() => setConfirmRotate(false)}
                        className="btn btn-sm"
                      >
                        Cancel
                      </button>
                    </div>
                  </div>
                )}
              </div>
            )}

            <div className="space-y-2 text-xs">
              <div className="space-y-1">
                <div className="flex items-center justify-between">
                  <span className="font-semibold text-foreground">RSS 2.0 URL</span>
                  {canCopyFeedUrl && (
                    <button
                      type="button"
                      onClick={() => void handleCopyText("rss", displayRssUrl)}
                      className="inline-flex items-center gap-1 text-primary hover:underline"
                    >
                      {copiedKey === "rss" ? (
                        <Check className="h-3 w-3" />
                      ) : (
                        <Copy className="h-3 w-3" />
                      )}
                      <span>{copiedKey === "rss" ? "Copied" : "Copy"}</span>
                    </button>
                  )}
                </div>
                <input
                  readOnly
                  value={displayRssUrl}
                  aria-label="RSS feed URL"
                  className="w-full rounded border border-border bg-popover px-2 py-1 font-mono text-[11px] text-popover-foreground"
                />
              </div>

              <div className="space-y-1">
                <div className="flex items-center justify-between">
                  <span className="font-semibold text-foreground">TRMNL JSON Feed URL</span>
                  {canCopyFeedUrl && (
                    <button
                      type="button"
                      onClick={() => void handleCopyText("json", displayJsonUrl)}
                      className="inline-flex items-center gap-1 text-primary hover:underline"
                    >
                      {copiedKey === "json" ? (
                        <Check className="h-3 w-3" />
                      ) : (
                        <Copy className="h-3 w-3" />
                      )}
                      <span>{copiedKey === "json" ? "Copied" : "Copy"}</span>
                    </button>
                  )}
                </div>
                <input
                  readOnly
                  value={displayJsonUrl}
                  aria-label="JSON feed URL"
                  className="w-full rounded border border-border bg-popover px-2 py-1 font-mono text-[11px] text-popover-foreground"
                />
              </div>

              <p className="text-[11px] leading-relaxed text-muted-foreground">
                For TRMNL Polling, use the JSON Feed URL with <code>?limit=15</code> and read{" "}
                <code>items[].title</code>, <code>items[].source</code>, and{" "}
                <code>items[].summary</code>.
                {!isPublic &&
                  rotatedToken === null &&
                  props.state.tokenConfigured &&
                  " Tokens are write-only; rotate to view and copy a fresh URL."}
              </p>
            </div>
          </section>

          <section className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-md">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h3 className="text-sm font-bold text-primary">Sources</h3>
              <Badge variant={props.state.redditConfigured ? "ok" : "neutral"}>
                {props.state.redditConfigured ? "Reddit OAuth Ready" : "Reddit OAuth Off"}
              </Badge>
            </div>

            <div className="flex gap-1.5 text-xs">
              <button
                type="button"
                onClick={() => setNewMode("rss")}
                className={`btn btn-sm flex-1 justify-center${newMode === "rss" ? " btn-primary" : ""}`}
              >
                RSS / Atom URL
              </button>
              <button
                type="button"
                onClick={() => setNewMode("reddit")}
                className={`btn btn-sm flex-1 justify-center${newMode === "reddit" ? " btn-primary" : ""}`}
              >
                Reddit Subreddits
              </button>
            </div>

            {newMode === "reddit" && !props.state.redditConfigured && (
              <AlertBanner variant="warn" className="text-[11px]">
                Set <code>BIGBOI_REDDIT_CLIENT_ID</code>, <code>BIGBOI_REDDIT_CLIENT_SECRET</code>,
                and <code>BIGBOI_REDDIT_USERNAME</code> to poll <code>oauth.reddit.com</code>.
              </AlertBanner>
            )}

            <div className="space-y-2 rounded border border-border bg-popover/40 p-2.5 text-xs">
              <input
                value={newName}
                onChange={(e) => setNewName(e.target.value)}
                placeholder={
                  newMode === "reddit"
                    ? "Group name (e.g. Reddit Tech)"
                    : "Display name (e.g. Hacker News)"
                }
                className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
              />
              {newMode === "rss" ? (
                <input
                  value={newUrl}
                  onChange={(e) => setNewUrl(e.target.value)}
                  placeholder="https://example.com/rss.xml"
                  className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
                />
              ) : (
                <div className="space-y-2">
                  <textarea
                    rows={2}
                    value={newSubreddits}
                    onChange={(e) => setNewSubreddits(e.target.value)}
                    placeholder="Subreddits: trmnl, selfhosted, golang, anime, todayilearned"
                    className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
                  />
                  <div className="grid grid-cols-3 gap-1.5">
                    <select
                      aria-label="Reddit sort"
                      value={newRedditSort}
                      onChange={(e) => setNewRedditSort(parseRedditSort(e.target.value))}
                      className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
                    >
                      <option value="top">Top</option>
                      <option value="hot">Hot</option>
                      <option value="new">New</option>
                      <option value="rising">Rising</option>
                    </select>
                    <select
                      aria-label="Reddit timeframe"
                      disabled={newRedditSort !== "top"}
                      value={newRedditTimeframe}
                      onChange={(e) => setNewRedditTimeframe(parseRedditTimeframe(e.target.value))}
                      className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground disabled:opacity-50"
                    >
                      <option value="day">Day</option>
                      <option value="week">Week</option>
                      <option value="month">Month</option>
                      <option value="hour">Hour</option>
                    </select>
                    <input
                      type="number"
                      min={1}
                      max={25}
                      aria-label="Posts per subreddit"
                      value={newRedditLimit}
                      onChange={(e) =>
                        setNewRedditLimit(
                          Math.min(25, Math.max(1, Number.parseInt(e.target.value, 10) || 5)),
                        )
                      }
                      className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
                    />
                  </div>
                </div>
              )}
              <div className="flex gap-2">
                <input
                  value={newTags}
                  onChange={(e) => setNewTags(e.target.value)}
                  placeholder="Tags (comma-separated)"
                  className="min-w-0 flex-1 rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
                />
                <button
                  type="button"
                  disabled={busyAction === "add-source"}
                  onClick={() => void handleAddSource()}
                  className="btn btn-sm btn-primary shrink-0"
                >
                  <Plus className="h-3.5 w-3.5" />
                  <span>Add</span>
                </button>
              </div>
            </div>

            <div className="max-h-80 space-y-2 overflow-y-auto">
              {props.state.sources.length === 0 ? (
                <p className="text-xs text-muted-foreground">No external sources added yet.</p>
              ) : (
                props.state.sources.map((src) => (
                  <div
                    key={src.id}
                    className="space-y-1.5 rounded border border-border bg-background/60 p-2.5 text-xs"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <label className="inline-flex min-w-0 cursor-pointer items-center gap-2 font-semibold text-foreground">
                        <input
                          type="checkbox"
                          checked={src.enabled}
                          disabled={busyAction === `toggle-${src.id}`}
                          onChange={(e) => void handleToggleSource(src.id, e.target.checked)}
                        />
                        <span className="truncate">{src.name}</span>
                      </label>
                      <div className="flex shrink-0 items-center gap-1">
                        {src.kind === "reddit" && <Badge variant="info">Reddit</Badge>}
                        {src.lastItemCount !== undefined && (
                          <Badge variant="neutral">{String(src.lastItemCount)}</Badge>
                        )}
                        {src.kind === "reddit" && (
                          <button
                            type="button"
                            title="Edit subreddits"
                            disabled={busyAction !== null}
                            onClick={() =>
                              editingSourceId === src.id
                                ? setEditingSourceId(null)
                                : startEditingRedditSource(src)
                            }
                            className="btn btn-sm"
                          >
                            <Pencil className="h-3 w-3" />
                          </button>
                        )}
                        <button
                          type="button"
                          title="Refresh source"
                          disabled={busyAction !== null}
                          onClick={() => void handleRefreshAll(src.id)}
                          className="btn btn-sm"
                        >
                          <RefreshCw className="h-3 w-3" />
                        </button>
                        <button
                          type="button"
                          title="Delete source"
                          disabled={busyAction !== null}
                          onClick={() => void handleDeleteSource(src.id)}
                          className="btn btn-sm text-destructive"
                        >
                          <Trash2 className="h-3 w-3" />
                        </button>
                      </div>
                    </div>

                    {src.kind === "reddit" ? (
                      <div className="space-y-1.5">
                        <div className="flex flex-wrap gap-1">
                          {src.subreddits.map((sub) => (
                            <Badge key={sub} variant="neutral">
                              {`r/${sub}`}
                            </Badge>
                          ))}
                        </div>
                        <p className="text-[11px] text-muted-foreground">
                          {`${src.redditSort ?? "top"}${
                            (src.redditSort ?? "top") === "top"
                              ? ` (${src.redditTimeframe ?? "day"})`
                              : ""
                          } · ${String(src.redditLimit ?? 5)} / subreddit`}
                        </p>
                      </div>
                    ) : (
                      <p className="truncate font-mono text-[11px] text-muted-foreground">
                        {src.url}
                      </p>
                    )}

                    {src.kind === "reddit" && editingSourceId === src.id && (
                      <div className="space-y-1.5 rounded border border-border bg-popover/60 p-2">
                        <textarea
                          rows={2}
                          value={editSubreddits}
                          onChange={(e) => setEditSubreddits(e.target.value)}
                          className="w-full rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
                        />
                        <div className="grid grid-cols-3 gap-1">
                          <select
                            value={editRedditSort}
                            onChange={(e) => setEditRedditSort(parseRedditSort(e.target.value))}
                            className="rounded border border-border bg-popover px-1.5 py-1 text-xs text-popover-foreground"
                          >
                            <option value="top">Top</option>
                            <option value="hot">Hot</option>
                            <option value="new">New</option>
                            <option value="rising">Rising</option>
                          </select>
                          <select
                            disabled={editRedditSort !== "top"}
                            value={editRedditTimeframe}
                            onChange={(e) =>
                              setEditRedditTimeframe(parseRedditTimeframe(e.target.value))
                            }
                            className="rounded border border-border bg-popover px-1.5 py-1 text-xs text-popover-foreground disabled:opacity-50"
                          >
                            <option value="day">Day</option>
                            <option value="week">Week</option>
                            <option value="month">Month</option>
                            <option value="hour">Hour</option>
                          </select>
                          <input
                            type="number"
                            min={1}
                            max={25}
                            value={editRedditLimit}
                            onChange={(e) =>
                              setEditRedditLimit(
                                Math.min(25, Math.max(1, Number.parseInt(e.target.value, 10) || 5)),
                              )
                            }
                            className="rounded border border-border bg-popover px-1.5 py-1 text-xs text-popover-foreground"
                          />
                        </div>
                        <div className="flex justify-end gap-1.5">
                          <button
                            type="button"
                            onClick={() => setEditingSourceId(null)}
                            className="btn btn-sm"
                          >
                            Cancel
                          </button>
                          <button
                            type="button"
                            disabled={busyAction === `edit-${src.id}`}
                            onClick={() => void handleSaveRedditEdit(src.id)}
                            className="btn btn-sm btn-primary"
                          >
                            Save &amp; Poll
                          </button>
                        </div>
                      </div>
                    )}

                    {src.lastError !== undefined && src.lastError.length > 0 && (
                      <AlertBanner variant="danger" className="py-1 text-[11px]">
                        {src.lastError}
                      </AlertBanner>
                    )}
                  </div>
                ))
              )}
            </div>
          </section>

          <section className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-md text-xs">
            <h3 className="text-sm font-bold text-primary">Internal Sources &amp; Limits</h3>

            <div className="space-y-2">
              <label className="flex cursor-pointer items-center gap-2">
                <input
                  type="checkbox"
                  checked={draftConfig.includeStoredEvents}
                  onChange={(e) =>
                    setDraftConfig({ ...draftConfig, includeStoredEvents: e.target.checked })
                  }
                />
                <span>Stored Plugin Events</span>
              </label>

              <label
                className={`flex items-center gap-2 ${
                  isPublic ? "cursor-not-allowed opacity-60" : "cursor-pointer"
                }`}
              >
                <input
                  type="checkbox"
                  disabled={isPublic}
                  checked={isPublic ? false : draftConfig.includeFleetBusEvents}
                  onChange={(e) =>
                    setDraftConfig({ ...draftConfig, includeFleetBusEvents: e.target.checked })
                  }
                />
                <span>All Fleet Bus Events {isPublic ? "(private mode only)" : ""}</span>
              </label>

              <label className="flex cursor-pointer items-center gap-2">
                <input
                  type="checkbox"
                  checked={draftConfig.includePosts}
                  onChange={(e) =>
                    setDraftConfig({ ...draftConfig, includePosts: e.target.checked })
                  }
                />
                <span>Published Blog Posts</span>
              </label>

              <label className="flex cursor-pointer items-center gap-2">
                <input
                  type="checkbox"
                  checked={draftConfig.includeReferences}
                  onChange={(e) =>
                    setDraftConfig({ ...draftConfig, includeReferences: e.target.checked })
                  }
                />
                <span>References &amp; Bookmarks</span>
              </label>
            </div>

            <div className="space-y-1.5">
              <label className="block font-semibold text-foreground">
                Event Types Filter (optional)
              </label>
              <input
                value={eventTypesText}
                onChange={(e) => setEventTypesText(e.target.value)}
                placeholder="e.g. github.pr.merged, x.post"
                className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
              />
            </div>

            <div className="space-y-1.5">
              <label className="block font-semibold text-foreground">
                Event Sources Filter (optional)
              </label>
              <input
                value={eventSourcesText}
                onChange={(e) => setEventSourcesText(e.target.value)}
                placeholder="e.g. GitHub, Fleet"
                className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
              />
            </div>

            <div className="grid grid-cols-2 gap-2">
              <label className="space-y-1">
                <span className="block font-semibold text-foreground">Max Items</span>
                <input
                  type="number"
                  min={10}
                  max={200}
                  value={draftConfig.maxItems}
                  onChange={(e) =>
                    setDraftConfig({
                      ...draftConfig,
                      maxItems: Number.parseInt(e.target.value, 10) || 50,
                    })
                  }
                  className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
                />
              </label>
              <label className="space-y-1">
                <span className="block font-semibold text-foreground">Poll (min)</span>
                <input
                  type="number"
                  min={5}
                  max={1440}
                  value={draftConfig.pollIntervalMinutes}
                  onChange={(e) =>
                    setDraftConfig({
                      ...draftConfig,
                      pollIntervalMinutes: Number.parseInt(e.target.value, 10) || 15,
                    })
                  }
                  className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
                />
              </label>
            </div>

            <button
              type="button"
              disabled={busyAction === "save-config"}
              onClick={() => void handleSaveConfig()}
              className="btn btn-sm btn-primary w-full justify-center"
            >
              {busyAction === "save-config" ? "Saving..." : "Save Stream Settings"}
            </button>
          </section>
        </aside>
      </div>
    </div>
  );
}
