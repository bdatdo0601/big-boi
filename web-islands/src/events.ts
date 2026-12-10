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

function formatEventTimestamp(iso: string): string {
  const parsed = new Date(iso);

  if (!Number.isNaN(parsed.getTime())) {
    return eventDateFormatter.format(parsed);
  }

  return iso.slice(0, 16).replace("T", " ");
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

  const label = evt.displayLabel ?? evt.type;
  const source = evt.displaySource ?? evt.source;

  return `<article data-event-id="${escapeHtml(evt.id)}" data-event-type="${escapeHtml(evt.type)}" class="min-w-0 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-sm"><div class="flex items-center justify-between gap-2 text-xs text-muted-foreground"><span class="min-w-0 truncate font-bold text-primary">${escapeHtml(label)} · ${escapeHtml(source)}</span><time class="shrink-0" datetime="${escapeHtml(evt.timestamp)}">${escapeHtml(formatEventTimestamp(evt.timestamp))}</time></div><h3 class="mt-1 break-words text-base font-semibold text-input [overflow-wrap:anywhere]">${titleHtml}</h3>${summaryHtml}</article>`;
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
  let nextPageUrl = root.dataset["nextPageUrl"] ?? "";
  let loading = false;
  let activeType = "all";
  const seenIds = new Set<string>();

  for (const el of queryAllHtml("[data-event-id]", root)) {
    const id = el.dataset["eventId"];

    if (id !== undefined) {
      seenIds.add(id);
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

  for (const btn of queryAllHtml("[data-event-filter]", root)) {
    btn.addEventListener("click", () => {
      activeType = btn.dataset["eventFilter"] ?? "all";
      applyFilter();
    });
  }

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
          seenIds.add(evt.id);
          listEl.insertAdjacentHTML("beforeend", renderEventCardHtml(evt));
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

  const realtimeDns = root.dataset["appsyncRealtime"] ?? "";
  const httpDns = root.dataset["appsyncHttp"] ?? "";
  const apiKey = root.dataset["appsyncKey"] ?? "";

  if (realtimeDns.length > 0 && httpDns.length > 0 && apiKey.length > 0 && listEl !== null) {
    const headerProto = buildAppSyncSubprotocolHeader(httpDns, apiKey);

    const ws = new WebSocket(`wss://${realtimeDns}/event/realtime`, [
      "aws-appsync-event-ws",
      headerProto,
    ]);

    ws.onopen = () => {
      ws.send(JSON.stringify({ type: "connection_init" }));
    };

    ws.onmessage = (evt) => {
      const rawText = z.string().safeParse(evt.data);

      if (!rawText.success) {
        return;
      }

      const frame = AppSyncFrameSchema.safeParse(JSON.parse(rawText.data));

      if (!frame.success) {
        return;
      }

      if (frame.data.type === "connection_ack") {
        if (statusEl !== null) {
          statusEl.textContent = "AppSync Live";
        }

        ws.send(
          JSON.stringify({
            type: "subscribe",
            id: `sub-${String(Date.now())}`,
            channel: "/public/events",
            authorization: { host: httpDns, "x-api-key": apiKey },
          }),
        );

        return;
      }

      if (frame.data.type === "data" && frame.data.event !== undefined) {
        const msg = AppSyncMessageSchema.safeParse(JSON.parse(frame.data.event));

        if (msg.success && !seenIds.has(msg.data.event.id)) {
          seenIds.add(msg.data.event.id);
          listEl.insertAdjacentHTML("afterbegin", renderEventCardHtml(msg.data.event));
          applyFilter();
        }
      }
    };
  }
}
