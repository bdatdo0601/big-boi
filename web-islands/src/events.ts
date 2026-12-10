import { z } from "zod";

import { escapeHtml, queryAllHtml, queryHtml } from "./dom.js";

const PublicEventSchema = z.object({
  id: z.string(),
  type: z.string(),
  displayLabel: z.string().optional(),
  source: z.string(),
  displaySource: z.string().optional(),
  title: z.string(),
  summary: z.string().optional(),
  bullets: z.array(z.string()).optional(),
  count: z.number().optional(),
  url: z.string().optional(),
  tags: z.array(z.string()).default([]),
  timestamp: z.string(),
});

const PublicEventFeedSchema = z.object({
  generatedAt: z.string(),
  events: z.array(PublicEventSchema),
  totalCount: z.number().optional(),
  hasMore: z.boolean().optional(),
  nextPageUrl: z.string().optional(),
});

const AppSyncFrameSchema = z.object({
  type: z.string(),
  event: z.string().optional(),
});

const AppSyncMessageSchema = z.discriminatedUnion("kind", [
  z.object({ kind: z.literal("public.event"), event: PublicEventSchema }),
  z.object({ kind: z.literal("public.event.removed"), id: z.string() }),
]);

export type PublicEventItem = z.infer<typeof PublicEventSchema>;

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

function eventSignature(evt: PublicEventItem): string {
  const bullets = evt.bullets?.join("\n") ?? "";

  return `${evt.title}|${evt.summary ?? ""}|${String(evt.count ?? 1)}|${bullets}|${evt.timestamp}`;
}

function renderEventCardHtml(evt: PublicEventItem): string {
  const titleHtml =
    evt.url !== undefined && evt.url.length > 0
      ? `<a href="${escapeHtml(evt.url)}" target="_blank" rel="noreferrer" class="underline hover:text-primary">${escapeHtml(evt.title)}</a>`
      : escapeHtml(evt.title);

  const rawSummary = evt.summary?.trim() ?? "";

  const showSummary =
    rawSummary.length > 0 && rawSummary.toLowerCase() !== evt.title.trim().toLowerCase();

  const summaryHtml = showSummary
    ? `<p class="mt-1 break-words text-sm text-input [overflow-wrap:anywhere]">${escapeHtml(rawSummary)}</p>`
    : "";

  let bulletsHtml = "";

  if (evt.bullets !== undefined && evt.bullets.length > 0) {
    const items: string[] = [];

    for (const bullet of evt.bullets) {
      items.push(`<li class="break-words [overflow-wrap:anywhere]">${escapeHtml(bullet)}</li>`);
    }

    bulletsHtml = `<ul class="mt-2 list-disc space-y-1 pl-4 text-xs text-muted-foreground">${items.join("")}</ul>`;
  }

  const label = evt.displayLabel ?? evt.type;
  const source = evt.displaySource ?? evt.source;

  const countHtml =
    evt.count !== undefined && evt.count > 1
      ? `<span class="shrink-0 rounded bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-primary">×${String(evt.count)}</span>`
      : "";

  const sig = escapeHtml(eventSignature(evt));

  return `<article data-event-id="${escapeHtml(evt.id)}" data-event-type="${escapeHtml(evt.type)}" data-event-sig="${sig}" class="min-w-0 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-sm"><div class="flex items-center justify-between gap-2 text-xs text-muted-foreground"><span class="flex min-w-0 items-center gap-1.5 truncate font-bold text-primary"><span class="truncate">${escapeHtml(label)} · ${escapeHtml(source)}</span>${countHtml}</span><time class="shrink-0" datetime="${escapeHtml(evt.timestamp)}">${escapeHtml(formatEventTimestamp(evt.timestamp))}</time></div><h3 class="mt-1 break-words text-base font-semibold text-input [overflow-wrap:anywhere]">${titleHtml}</h3>${summaryHtml}${bulletsHtml}</article>`;
}

function renderCompactEventCardHtml(evt: PublicEventItem): string {
  const titleHtml =
    evt.url !== undefined && evt.url.length > 0
      ? `<a href="${escapeHtml(evt.url)}" target="_blank" rel="noreferrer" class="inline-flex min-w-0 max-w-full items-center gap-1 font-bold text-input underline hover:text-primary"><span class="truncate">${escapeHtml(evt.title)}</span></a>`
      : `<span class="block truncate font-semibold">${escapeHtml(evt.title)}</span>`;

  const label = evt.displayLabel ?? evt.type;
  const source = evt.displaySource ?? evt.source;

  const countHtml =
    evt.count !== undefined && evt.count > 1
      ? `<span class="shrink-0 rounded bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-primary">×${String(evt.count)}</span>`
      : "";

  const sig = escapeHtml(eventSignature(evt));

  return `<div data-event-id="${escapeHtml(evt.id)}" data-event-type="${escapeHtml(evt.type)}" data-event-sig="${sig}" class="flex min-w-0 items-center gap-3 overflow-hidden rounded-lg border border-input/40 bg-muted px-4 py-3 text-left text-input shadow-sm"><div class="flex h-9 w-9 shrink-0 items-center justify-center rounded-full border border-border bg-popover text-xs font-bold text-primary">$</div><div class="min-w-0 flex-1"><div class="flex min-w-0 flex-wrap items-center gap-2 text-sm font-medium"><span class="shrink-0 rounded bg-popover px-1.5 py-0.5 text-xs font-bold text-primary">${escapeHtml(source)}</span>${countHtml}${titleHtml}</div><p class="mt-0.5 text-xs italic text-muted-foreground"><time datetime="${escapeHtml(evt.timestamp)}">${escapeHtml(formatEventTimestamp(evt.timestamp))}</time> · ${escapeHtml(label)}</p></div></div>`;
}

function parseHtmlElement(html: string): HTMLElement | null {
  const tpl = document.createElement("template");
  tpl.innerHTML = html.trim();

  if (tpl.content.firstElementChild instanceof HTMLElement) {
    return tpl.content.firstElementChild;
  }

  return null;
}

export function initEventsIsland(): void {
  const root = queryHtml("[data-events-stream]");

  if (root === null || root.dataset["wired"] === "true") {
    return;
  }

  root.dataset["wired"] = "true";
  const listEl = queryHtml("[data-events-list]", root);
  const sentinel = queryHtml("[data-events-sentinel]", root);
  const statusEl = queryHtml("[data-events-status]", root);
  const loadBtn = queryHtml("[data-events-load-more]", root);
  const isCompact = root.dataset["eventsLayout"] === "compact";
  let nextPageUrl = root.dataset["nextPageUrl"] ?? "";
  let loading = false;
  let reconciling = false;
  let activeType = "all";
  const seenIds = new Set<string>();
  const page0Ids = new Set<string>();

  const renderCard = (evt: PublicEventItem): string =>
    isCompact ? renderCompactEventCardHtml(evt) : renderEventCardHtml(evt);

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

  const applyFilter = (): void => {
    for (const card of queryAllHtml("[data-event-id]", root)) {
      const t = card.dataset["eventType"] ?? "";
      card.classList.toggle("hidden", activeType !== "all" && t !== activeType);
    }
  };

  const upsertCard = (evt: PublicEventItem, position: "afterbegin" | "beforeend"): void => {
    if (listEl === null) {
      return;
    }

    const existing = findCardById(evt.id);

    if (existing !== null) {
      const nextSig = eventSignature(evt);

      if (existing.dataset["eventSig"] !== nextSig) {
        const replacement = parseHtmlElement(renderCard(evt));

        if (replacement !== null) {
          existing.replaceWith(replacement);
        }
      }

      seenIds.add(evt.id);

      return;
    }

    seenIds.add(evt.id);

    if (position === "beforeend" && sentinel !== null && sentinel.parentElement === listEl) {
      const el = parseHtmlElement(renderCard(evt));

      if (el !== null) {
        sentinel.before(el);
      }

      return;
    }

    listEl.insertAdjacentHTML(position, renderCard(evt));
  };

  const removeCardById = (id: string): void => {
    const existing = findCardById(id);

    if (existing !== null) {
      existing.remove();
    }

    seenIds.delete(id);
    page0Ids.delete(id);
  };

  for (const btn of queryAllHtml("[data-event-filter]", root)) {
    btn.addEventListener("click", () => {
      activeType = btn.dataset["eventFilter"] ?? "all";
      applyFilter();
    });
  }

  const reconcileLatestPage = async (): Promise<void> => {
    if (reconciling || listEl === null) {
      return;
    }

    reconciling = true;

    try {
      const res = await fetch("/data/events/page-0.json", { cache: "no-store" });

      if (!res.ok) {
        return;
      }

      const parsed = PublicEventFeedSchema.safeParse(await res.json());

      if (!parsed.success) {
        return;
      }

      const latestIds = new Set<string>();

      for (const evt of parsed.data.events) {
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

      for (let i = parsed.data.events.length - 1; i >= 0; i -= 1) {
        const evt = parsed.data.events[i];

        if (evt !== undefined) {
          page0Ids.add(evt.id);
          upsertCard(evt, "afterbegin");
        }
      }

      applyFilter();
    } catch {
      // Keep static snapshot when live JSON fetch fails or offline.
    } finally {
      reconciling = false;
    }
  };

  const loadNext = async (): Promise<void> => {
    if (loading || nextPageUrl.length === 0 || listEl === null) {
      return;
    }

    loading = true;

    try {
      const res = await fetch(nextPageUrl);

      if (!res.ok) {
        nextPageUrl = "";

        return;
      }

      const parsed = PublicEventFeedSchema.safeParse(await res.json());

      if (!parsed.success) {
        nextPageUrl = "";

        return;
      }

      for (const evt of parsed.data.events) {
        if (!seenIds.has(evt.id)) {
          upsertCard(evt, "beforeend");
        }
      }

      nextPageUrl = parsed.data.hasMore ? (parsed.data.nextPageUrl ?? "") : "";

      if (nextPageUrl.length === 0 && loadBtn !== null) {
        loadBtn.classList.add("hidden");
      }

      applyFilter();
    } finally {
      loading = false;
    }
  };

  loadBtn?.addEventListener("click", () => {
    void loadNext();
  });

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

    const setStatus = (text: string): void => {
      if (statusEl !== null) {
        statusEl.textContent = text;
      }
    };

    const scheduleReconnect = (): void => {
      if (document.hidden || reconnectTimer !== null) {
        return;
      }

      const delayMs = Math.min(maxReconnectDelayMs, 1000 * 2 ** reconnectAttempt);
      reconnectAttempt += 1;
      setStatus("Reconnecting…");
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
      if (socket !== null || document.hidden) {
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
        resetKaWatchdog();
        ws.send(JSON.stringify({ type: "connection_init" }));
      };

      ws.onmessage = (evt) => {
        resetKaWatchdog();
        const rawText = z.string().safeParse(evt.data);

        if (!rawText.success) {
          return;
        }

        const frame = AppSyncFrameSchema.safeParse(JSON.parse(rawText.data));

        if (!frame.success) {
          return;
        }

        if (frame.data.type === "connection_ack") {
          reconnectAttempt = 0;
          setStatus("AppSync Live");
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

        if (frame.data.type === "data" && frame.data.event !== undefined) {
          const msg = AppSyncMessageSchema.safeParse(JSON.parse(frame.data.event));

          if (!msg.success) {
            return;
          }

          if (msg.data.kind === "public.event.removed") {
            removeCardById(msg.data.id);

            return;
          }

          page0Ids.add(msg.data.event.id);
          upsertCard(msg.data.event, "afterbegin");
          applyFilter();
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

        if (!intentionalClose) {
          scheduleReconnect();
        }
      };
    };

    document.addEventListener("visibilitychange", () => {
      if (document.hidden) {
        clearReconnectTimer();

        if (hiddenTimer === null) {
          hiddenTimer = window.setTimeout(() => {
            hiddenTimer = null;

            if (socket !== null) {
              intentionalClose = true;
              socket.close();
              socket = null;
              setStatus("Paused (tab hidden)");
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
    });

    connect();
  }
}
