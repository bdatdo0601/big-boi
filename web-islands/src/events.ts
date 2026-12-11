import { escapeHtml, queryAllHtml, queryHtml, readAnimationEnabled, safeHref } from "./dom.js";
import { eventIconSvg, uiIconSvg } from "./icons.js";
import {
  type JsonRecord,
  getOwnField,
  isJsonRecord,
  isString,
  isUnknownJsonRecord,
  isUnknownString,
  readOptionalBoolean,
  readOptionalNumber,
  readOptionalString,
  readOptionalStringArray,
  readRequiredString,
  readStringArrayWithDefault,
} from "./validate.js";

export interface PublicEventItem {
  readonly id: string;
  readonly type: string;
  readonly displayLabel?: string | undefined;
  readonly source: string;
  readonly displaySource?: string | undefined;
  readonly title: string;
  readonly summary?: string | undefined;
  readonly bullets?: readonly string[] | undefined;
  readonly count?: number | undefined;
  readonly url?: string | undefined;
  readonly tags: readonly string[];
  readonly timestamp: string;
}

export interface PublicEventFeed {
  readonly generatedAt: string;
  readonly events: readonly PublicEventItem[];
  readonly totalCount?: number | undefined;
  readonly hasMore?: boolean | undefined;
  readonly nextPageUrl?: string | undefined;
}

interface AppSyncFrame {
  readonly type: string;
  readonly event?: string | undefined;
}

export type AppSyncMessage =
  | { readonly kind: "public.event"; readonly event: PublicEventItem }
  | { readonly kind: "public.event.removed"; readonly id: string };

let activeEventsController: AbortController | null = null;

export function parsePublicEventItem(record: JsonRecord): PublicEventItem | null {
  const id = readRequiredString(record, "id");
  const type = readRequiredString(record, "type");
  const source = readRequiredString(record, "source");
  const title = readRequiredString(record, "title");
  const timestamp = readRequiredString(record, "timestamp");

  if (id === null || type === null || source === null || title === null || timestamp === null) {
    return null;
  }

  const displayLabel = readOptionalString(record, "displayLabel");
  const displaySource = readOptionalString(record, "displaySource");
  const summary = readOptionalString(record, "summary");
  const bullets = readOptionalStringArray(record, "bullets");
  const count = readOptionalNumber(record, "count");
  const url = readOptionalString(record, "url");
  const tags = readStringArrayWithDefault(record, "tags");

  if (
    !displayLabel.ok ||
    !displaySource.ok ||
    !summary.ok ||
    !bullets.ok ||
    !count.ok ||
    !url.ok ||
    !tags.ok
  ) {
    return null;
  }

  return {
    id,
    type,
    displayLabel: displayLabel.value,
    source,
    displaySource: displaySource.value,
    title,
    summary: summary.value,
    bullets: bullets.value,
    count: count.value,
    url: url.value,
    tags: tags.value,
    timestamp,
  };
}

export function parsePublicEventFeed(record: JsonRecord): PublicEventFeed | null {
  const generatedAt = readRequiredString(record, "generatedAt");
  const rawEvents = getOwnField(record, "events");
  const totalCount = readOptionalNumber(record, "totalCount");
  const hasMore = readOptionalBoolean(record, "hasMore");
  const nextPageUrl = readOptionalString(record, "nextPageUrl");

  if (
    generatedAt === null ||
    !Array.isArray(rawEvents) ||
    !totalCount.ok ||
    !hasMore.ok ||
    !nextPageUrl.ok
  ) {
    return null;
  }

  const events: PublicEventItem[] = [];

  for (const item of rawEvents) {
    if (!isJsonRecord(item)) {
      return null;
    }

    const parsed = parsePublicEventItem(item);

    if (parsed === null) {
      return null;
    }

    events.push(parsed);
  }

  return {
    generatedAt,
    events,
    totalCount: totalCount.value,
    hasMore: hasMore.value,
    nextPageUrl: nextPageUrl.value,
  };
}

function parseAppSyncFrame(record: JsonRecord): AppSyncFrame | null {
  const type = readRequiredString(record, "type");
  const event = readOptionalString(record, "event");

  if (type === null || !event.ok) {
    return null;
  }

  return { type, event: event.value };
}

export function parseAppSyncMessage(record: JsonRecord): AppSyncMessage | null {
  const kind = getOwnField(record, "kind");

  if (!isString(kind)) {
    return null;
  }

  if (kind === "public.event.removed") {
    const id = readRequiredString(record, "id");

    return id === null ? null : { kind: "public.event.removed", id };
  }

  if (kind === "public.event") {
    const rawEvent = getOwnField(record, "event");

    if (!isJsonRecord(rawEvent)) {
      return null;
    }

    const evt = parsePublicEventItem(rawEvent);

    return evt === null ? null : { kind: "public.event", event: evt };
  }

  return null;
}

export function cleanupEventsIsland(): void {
  if (activeEventsController !== null) {
    activeEventsController.abort();
    activeEventsController = null;
  }
}

type FeedStatusState = "idle" | "live" | "reconnecting" | "paused";

export function buildAppSyncSubprotocolHeader(httpDns: string, apiKey: string): string {
  const raw = JSON.stringify({ host: httpDns, "x-api-key": apiKey });
  const encoded = btoa(raw).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");

  return `header-${encoded}`;
}

const eventDateFormatter = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  year: "numeric",
  hour: "numeric",
  minute: "2-digit",
});

const kaTimeoutMs = 90_000;
const maxReconnectDelayMs = 30_000;
const hiddenDisconnectDelayMs = 120_000;

function formatEventTimestamp(iso: string): string {
  const parsed = new Date(iso);

  if (!Number.isNaN(parsed.getTime())) {
    return eventDateFormatter.format(parsed);
  }

  return iso.slice(0, 16).replace("T", " ");
}

export function parseEventTimestampMs(iso: string): number {
  const ms = Date.parse(iso);

  return Number.isNaN(ms) ? Number.NEGATIVE_INFINITY : ms;
}

export function findEventInsertIndex(
  existingTimestamps: readonly string[],
  targetTimestampMs: number,
): number {
  for (let i = 0; i < existingTimestamps.length; i += 1) {
    const raw = existingTimestamps[i];

    if (raw !== undefined && parseEventTimestampMs(raw) < targetTimestampMs) {
      return i;
    }
  }

  return existingTimestamps.length;
}

export function insertEventCardInOrder(
  listEl: HTMLElement,
  card: HTMLElement,
  timestampMs: number,
  sentinel: HTMLElement | null,
): void {
  const existingCards: HTMLElement[] = [];
  const existingTimestamps: string[] = [];

  for (const child of queryAllHtml("[data-event-id]", listEl)) {
    if (child === card) {
      continue;
    }

    existingCards.push(child);
    existingTimestamps.push(
      child.dataset["eventTs"] ??
        child.querySelector("time[datetime]")?.getAttribute("datetime") ??
        "",
    );
  }

  const idx = findEventInsertIndex(existingTimestamps, timestampMs);
  const target = existingCards[idx];

  if (target !== undefined) {
    target.before(card);

    return;
  }

  if (sentinel !== null && sentinel.parentElement === listEl) {
    sentinel.before(card);

    return;
  }

  listEl.append(card);
}

function eventSignature(evt: PublicEventItem): string {
  const bullets = evt.bullets?.join("\n") ?? "";

  return `${evt.title}|${evt.summary ?? ""}|${String(evt.count ?? 1)}|${bullets}|${evt.timestamp}`;
}

function renderCompactEventCardHtml(evt: PublicEventItem): string {
  const extIcon = uiIconSvg("external-link", "h-3 w-3 shrink-0 opacity-60");
  const safeUrl = evt.url !== undefined ? safeHref(evt.url) : null;

  const titleHtml =
    safeUrl !== null
      ? `<a href="${escapeHtml(safeUrl)}" target="_blank" rel="noreferrer" class="inline-flex min-w-0 max-w-full items-center gap-1 font-bold text-foreground underline decoration-border/70 underline-offset-2 hover:text-primary hover:decoration-primary"><span class="truncate">${escapeHtml(evt.title)}</span>${extIcon}</a>`
      : `<span class="block truncate font-semibold">${escapeHtml(evt.title)}</span>`;

  const label = evt.displayLabel ?? evt.type;
  const source = evt.displaySource ?? evt.source;
  const iconSvg = eventIconSvg(evt.type, evt.source, "h-4 w-4");

  const countHtml =
    evt.count !== undefined && evt.count > 1
      ? `<span class="shrink-0 rounded bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-primary">×${String(evt.count)}</span>`
      : "";

  const sig = escapeHtml(eventSignature(evt));

  return `<div data-event-id="${escapeHtml(evt.id)}" data-event-type="${escapeHtml(evt.type)}" data-event-ts="${escapeHtml(evt.timestamp)}" data-event-sig="${sig}" class="flex min-w-0 items-center gap-2.5 overflow-hidden rounded-lg border border-border/30 bg-muted/90 px-3 py-2 text-left text-foreground shadow-sm transition-colors hover:border-primary/40"><div class="flex h-8 w-8 shrink-0 items-center justify-center rounded-full border border-border/70 bg-popover text-primary">${iconSvg}</div><div class="min-w-0 flex-1"><div class="flex min-w-0 flex-wrap items-center gap-1.5 text-sm font-medium"><span class="shrink-0 rounded bg-popover px-1.5 py-0.5 text-[11px] font-bold text-primary">${escapeHtml(source)}</span>${countHtml}${titleHtml}</div><p class="mt-0.5 text-[11px] italic text-muted-foreground"><time datetime="${escapeHtml(evt.timestamp)}">${escapeHtml(formatEventTimestamp(evt.timestamp))}</time> · ${escapeHtml(label)}</p></div></div>`;
}

function parseHtmlElement(html: string): HTMLElement | null {
  const tpl = document.createElement("template");
  tpl.innerHTML = html.trim();

  if (tpl.content.firstElementChild instanceof HTMLElement) {
    return tpl.content.firstElementChild;
  }

  return null;
}

function applyIncomingAnimation(el: HTMLElement, className: string): void {
  if (!readAnimationEnabled()) {
    return;
  }

  el.classList.add(className);

  const cleanup = (): void => {
    el.classList.remove(className);
  };

  el.addEventListener("animationend", cleanup, { once: true });
  window.setTimeout(cleanup, 800);
}

export function initEventsIsland(): void {
  cleanupEventsIsland();
  const root = queryHtml("[data-events-stream]");

  if (root === null || root.dataset["wired"] === "true") {
    return;
  }

  const controller = new AbortController();
  activeEventsController = controller;
  const { signal } = controller;

  root.dataset["wired"] = "true";
  signal.addEventListener(
    "abort",
    () => {
      delete root.dataset["wired"];
    },
    { once: true },
  );
  const listEl = queryHtml("[data-events-list]", root);
  const sentinel = queryHtml("[data-events-sentinel]", root);
  const statusEl = queryHtml("[data-events-status]", root);
  const statusPing = statusEl !== null ? queryHtml("[data-events-status-ping]", statusEl) : null;
  const statusCore = statusEl !== null ? queryHtml("[data-events-status-core]", statusEl) : null;
  const statusLabel = statusEl !== null ? queryHtml("[data-events-status-label]", statusEl) : null;
  const loadBtn = queryHtml("[data-events-load-more]", root);
  let nextPageUrl = root.dataset["nextPageUrl"] ?? "";
  let loading = false;
  let reconciling = false;
  let initialReconcileDone = false;
  const seenIds = new Set<string>();
  const page0Ids = new Set<string>();

  const setStatusState = (state: FeedStatusState): void => {
    if (statusEl === null) {
      return;
    }

    statusEl.dataset["statusState"] = state;

    let label = "Recent";
    let title = "Recent activity";
    let coreClass = "relative inline-flex h-2 w-2 rounded-full bg-muted-foreground/45";
    let showPing = false;

    if (state === "live") {
      label = "Live";
      title = "Connected to live updates";
      coreClass = "relative inline-flex h-2 w-2 rounded-full bg-success";
      showPing = readAnimationEnabled();
    } else if (state === "reconnecting") {
      label = "Syncing…";
      title = "Reconnecting live updates";
      coreClass = "relative inline-flex h-2 w-2 rounded-full bg-warning";
    } else if (state === "paused") {
      label = "Paused";
      title = "Live updates paused while tab is hidden";
    }

    statusEl.title = title;

    if (statusPing !== null) {
      statusPing.classList.toggle("hidden", !showPing);
    }

    if (statusCore !== null) {
      statusCore.className = coreClass;
    }

    if (statusLabel !== null) {
      statusLabel.textContent = label;
    }
  };

  const findCardById = (id: string): HTMLElement | null => {
    if (listEl === null) {
      return null;
    }

    for (const el of queryAllHtml("[data-event-id]", listEl)) {
      if (el.dataset["eventId"] === id) {
        return el;
      }
    }

    return null;
  };

  for (const el of queryAllHtml("[data-event-id]", root)) {
    const id = el.dataset["eventId"];

    if (id !== undefined) {
      seenIds.add(id);
      page0Ids.add(id);
    }

    const timeEl = el.querySelector("time[datetime]");

    if (timeEl !== null) {
      const iso = timeEl.getAttribute("datetime");

      if (iso !== null && iso.length > 0) {
        timeEl.textContent = formatEventTimestamp(iso);
      }
    }
  }

  const upsertCard = (evt: PublicEventItem, animate: boolean): void => {
    if (listEl === null) {
      return;
    }

    const tsMs = parseEventTimestampMs(evt.timestamp);
    const existing = findCardById(evt.id);

    if (existing !== null) {
      const nextSig = eventSignature(evt);

      if (existing.dataset["eventSig"] !== nextSig) {
        const replacement = parseHtmlElement(renderCompactEventCardHtml(evt));

        if (replacement !== null) {
          existing.replaceWith(replacement);
          insertEventCardInOrder(listEl, replacement, tsMs, sentinel);

          if (animate) {
            applyIncomingAnimation(replacement, "event-card-updated");
          }
        }
      }

      seenIds.add(evt.id);

      return;
    }

    seenIds.add(evt.id);
    const el = parseHtmlElement(renderCompactEventCardHtml(evt));

    if (el === null) {
      return;
    }

    insertEventCardInOrder(listEl, el, tsMs, sentinel);

    if (animate) {
      applyIncomingAnimation(el, "event-card-enter");
    }
  };

  const removeCardById = (id: string): void => {
    const existing = findCardById(id);

    if (existing !== null) {
      existing.remove();
    }

    seenIds.delete(id);
    page0Ids.delete(id);
  };

  const reconcileLatestPage = async (): Promise<void> => {
    if (reconciling || listEl === null) {
      return;
    }

    reconciling = true;
    const shouldAnimateNew = initialReconcileDone;

    try {
      const res = await fetch("/data/events/page-0.json", { cache: "no-store", signal });

      if (!res.ok || signal.aborted) {
        return;
      }

      const rawFeed: unknown = await res.json();
      const feed = isUnknownJsonRecord(rawFeed) ? parsePublicEventFeed(rawFeed) : null;

      if (feed === null || signal.aborted) {
        return;
      }

      const latestIds = new Set<string>();

      for (const evt of feed.events) {
        latestIds.add(evt.id);
      }

      const staleIds: string[] = [];

      for (const id of page0Ids) {
        if (!latestIds.has(id)) {
          staleIds.push(id);
        }
      }

      for (const id of staleIds) {
        removeCardById(id);
      }

      for (let i = feed.events.length - 1; i >= 0; i -= 1) {
        const evt = feed.events[i];

        if (evt !== undefined) {
          const isNew = !seenIds.has(evt.id);
          page0Ids.add(evt.id);
          upsertCard(evt, shouldAnimateNew && isNew);
        }
      }

      initialReconcileDone = true;
    } catch {
      // Keep static snapshot when live JSON fetch fails or offline.
    } finally {
      reconciling = false;
    }
  };

  const loadNext = async (): Promise<void> => {
    if (loading || nextPageUrl.length === 0 || listEl === null || signal.aborted) {
      return;
    }

    loading = true;

    try {
      const res = await fetch(nextPageUrl, { signal });

      if (!res.ok || signal.aborted) {
        if (!signal.aborted) {
          nextPageUrl = "";
        }

        return;
      }

      const rawFeed: unknown = await res.json();
      const feed = isUnknownJsonRecord(rawFeed) ? parsePublicEventFeed(rawFeed) : null;

      if (feed === null || signal.aborted) {
        if (!signal.aborted) {
          nextPageUrl = "";
        }

        return;
      }

      for (const evt of feed.events) {
        if (!seenIds.has(evt.id)) {
          upsertCard(evt, false);
        }
      }

      nextPageUrl = feed.hasMore ? (feed.nextPageUrl ?? "") : "";

      if (nextPageUrl.length === 0 && loadBtn !== null) {
        loadBtn.classList.add("hidden");
      }
    } catch {
      // Keep already-loaded cards when pagination fetch or parse fails.
    } finally {
      loading = false;
    }
  };

  loadBtn?.addEventListener(
    "click",
    () => {
      void loadNext();
    },
    { signal },
  );

  if (sentinel !== null && nextPageUrl.length > 0) {
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries[0]?.isIntersecting) {
          void loadNext();
        }
      },
      { root: null, rootMargin: "200px", threshold: 0 },
    );

    observer.observe(sentinel);
    signal.addEventListener("abort", () => {
      observer.disconnect();
    });
  }

  void reconcileLatestPage();

  const realtimeDns = root.dataset["appsyncRealtime"] ?? "";
  const httpDns = root.dataset["appsyncHttp"] ?? "";
  const apiKey = root.dataset["appsyncKey"] ?? "";

  if (realtimeDns.length > 0 && httpDns.length > 0 && apiKey.length > 0 && listEl !== null) {
    const headerProto = buildAppSyncSubprotocolHeader(httpDns, apiKey);
    let socket: WebSocket | null = null;
    let reconnectAttempt = 0;
    let reconnectTimer: number | null = null;
    let kaTimer: number | null = null;
    let hiddenTimer: number | null = null;
    let intentionalClose = false;

    const clearKaTimer = (): void => {
      if (kaTimer !== null) {
        window.clearTimeout(kaTimer);
        kaTimer = null;
      }
    };

    const clearReconnectTimer = (): void => {
      if (reconnectTimer !== null) {
        window.clearTimeout(reconnectTimer);
        reconnectTimer = null;
      }
    };

    const scheduleReconnect = (): void => {
      if (document.hidden || reconnectTimer !== null) {
        return;
      }

      const delayMs = Math.min(maxReconnectDelayMs, 1000 * 2 ** reconnectAttempt);
      reconnectAttempt += 1;
      setStatusState("reconnecting");
      reconnectTimer = window.setTimeout(() => {
        reconnectTimer = null;
        connect();
      }, delayMs);
    };

    const resetKaWatchdog = (): void => {
      clearKaTimer();
      kaTimer = window.setTimeout(() => {
        if (socket !== null) {
          socket.close();
        }
      }, kaTimeoutMs);
    };

    const connect = (): void => {
      if (socket !== null || document.hidden || signal.aborted) {
        return;
      }

      clearReconnectTimer();
      intentionalClose = false;

      const ws = new WebSocket(`wss://${realtimeDns}/event/realtime`, [
        "aws-appsync-event-ws",
        headerProto,
      ]);

      socket = ws;

      ws.onopen = () => {
        if (signal.aborted) {
          intentionalClose = true;
          ws.close();

          return;
        }

        resetKaWatchdog();
        ws.send(JSON.stringify({ type: "connection_init" }));
      };

      ws.onmessage = (evt) => {
        if (signal.aborted) {
          return;
        }

        resetKaWatchdog();
        const rawEvtData: unknown = evt.data;

        if (!isUnknownString(rawEvtData)) {
          return;
        }

        let frame: AppSyncFrame | null = null;

        try {
          const decodedFrame: unknown = JSON.parse(rawEvtData);

          if (isUnknownJsonRecord(decodedFrame)) {
            frame = parseAppSyncFrame(decodedFrame);
          }
        } catch {
          return;
        }

        if (frame === null) {
          return;
        }

        if (frame.type === "connection_ack") {
          reconnectAttempt = 0;
          setStatusState("live");
          ws.send(
            JSON.stringify({
              type: "subscribe",
              id: `sub-${String(Date.now())}`,
              channel: "/public/events",
              authorization: { host: httpDns, "x-api-key": apiKey },
            }),
          );
          void reconcileLatestPage();

          return;
        }

        if (frame.type === "data" && frame.event !== undefined) {
          let msg: AppSyncMessage | null = null;

          try {
            const decodedMsg: unknown = JSON.parse(frame.event);

            if (isUnknownJsonRecord(decodedMsg)) {
              msg = parseAppSyncMessage(decodedMsg);
            }
          } catch {
            return;
          }

          if (msg === null) {
            return;
          }

          if (msg.kind === "public.event.removed") {
            removeCardById(msg.id);

            return;
          }

          page0Ids.add(msg.event.id);
          upsertCard(msg.event, true);
        }
      };

      ws.onerror = () => {
        if (socket === ws) {
          ws.close();
        }
      };

      ws.onclose = () => {
        clearKaTimer();

        if (socket === ws) {
          socket = null;
        }

        if (!intentionalClose && !signal.aborted) {
          scheduleReconnect();
        }
      };
    };

    document.addEventListener(
      "visibilitychange",
      () => {
        if (document.hidden) {
          clearReconnectTimer();

          if (hiddenTimer === null) {
            hiddenTimer = window.setTimeout(() => {
              hiddenTimer = null;

              if (socket !== null) {
                intentionalClose = true;
                socket.close();
                socket = null;
                setStatusState("paused");
              }
            }, hiddenDisconnectDelayMs);
          }

          return;
        }

        if (hiddenTimer !== null) {
          window.clearTimeout(hiddenTimer);
          hiddenTimer = null;
        }

        if (socket === null) {
          reconnectAttempt = 0;
          connect();
        } else {
          void reconcileLatestPage();
        }
      },
      { signal },
    );

    window.addEventListener(
      "bigboi:animation-change",
      () => {
        const current = statusEl?.dataset["statusState"];

        if (current === "live") {
          setStatusState("live");
        }
      },
      { signal },
    );

    signal.addEventListener("abort", () => {
      intentionalClose = true;
      clearReconnectTimer();
      clearKaTimer();

      if (hiddenTimer !== null) {
        window.clearTimeout(hiddenTimer);
        hiddenTimer = null;
      }

      if (socket !== null) {
        socket.close();
        socket = null;
      }
    });

    connect();
  } else {
    setStatusState("idle");
  }
}
