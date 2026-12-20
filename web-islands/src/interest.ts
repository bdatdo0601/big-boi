import { escapeHtml, queryAllHtml, queryHtml, readAnimationEnabled, safeHref } from "./dom.js";
import { buildAppSyncSubprotocolHeader } from "./events.js";
import {
  type JsonRecord,
  getOwnField,
  isJsonRecord,
  isUnknownJsonRecord,
  isUnknownString,
  readOptionalString,
  readRequiredString,
  readStringArrayWithDefault,
} from "./validate.js";

export interface InterestFeedItem {
  readonly id: string;
  readonly url?: string | undefined;
  readonly title: string;
  readonly summary?: string | undefined;
  readonly datePublished: string;
  readonly source: string;
  readonly kind: string;
  readonly tags: readonly string[];
}

export interface InterestFeedDocument {
  readonly title: string;
  readonly description?: string | undefined;
  readonly generatedAt: string;
  readonly items: readonly InterestFeedItem[];
}

const ACTIVE_PILL_CLASSES =
  "cursor-pointer rounded-md border border-primary bg-primary px-2 py-0.5 text-[11px] font-medium text-primary-foreground transition-colors";

const INACTIVE_PILL_CLASSES =
  "cursor-pointer rounded-md border border-border-subtle bg-transparent px-2 py-0.5 text-[11px] font-medium text-muted-foreground transition-colors hover:border-primary hover:text-foreground";

const interestDateFormatter = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  year: "numeric",
});

function formatInterestDate(iso: string): string {
  const parsed = new Date(iso);

  if (!Number.isNaN(parsed.getTime())) {
    return interestDateFormatter.format(parsed);
  }

  return iso.slice(0, 10);
}

export function interestCardMatches(
  source: string,
  searchText: string,
  activeSource: string,
  query: string,
): boolean {
  if (activeSource !== "all" && activeSource !== "" && source !== activeSource) {
    return false;
  }

  const trimmedQuery = query.trim().toLowerCase();

  if (trimmedQuery.length > 0 && !searchText.toLowerCase().includes(trimmedQuery)) {
    return false;
  }

  return true;
}

function parseInterestFeedItem(record: JsonRecord): InterestFeedItem | null {
  const id = readRequiredString(record, "id");
  const title = readRequiredString(record, "title");
  const datePublished = readRequiredString(record, "date_published");
  const source = readRequiredString(record, "source");
  const kind = readRequiredString(record, "kind");

  if (id === null || title === null || datePublished === null || source === null || kind === null) {
    return null;
  }

  const url = readOptionalString(record, "url");
  const summary = readOptionalString(record, "summary");
  const contentText = readOptionalString(record, "content_text");
  const tags = readStringArrayWithDefault(record, "tags");

  if (!url.ok || !summary.ok || !contentText.ok || !tags.ok) {
    return null;
  }

  return {
    id,
    url: url.value,
    title,
    summary: summary.value ?? contentText.value,
    datePublished,
    source,
    kind,
    tags: tags.value,
  };
}

export function parseInterestJsonFeed(record: JsonRecord): InterestFeedDocument | null {
  const title = readRequiredString(record, "title");
  const generatedAt = readRequiredString(record, "generated_at");
  const description = readOptionalString(record, "description");
  const rawItems = getOwnField(record, "items");

  if (title === null || generatedAt === null || !description.ok || !Array.isArray(rawItems)) {
    return null;
  }

  const items: InterestFeedItem[] = [];

  for (const entry of rawItems) {
    if (!isJsonRecord(entry)) {
      return null;
    }

    const parsed = parseInterestFeedItem(entry);

    if (parsed === null) {
      return null;
    }

    items.push(parsed);
  }

  return {
    title,
    description: description.value,
    generatedAt,
    items,
  };
}

export function uniqueInterestSources(items: readonly InterestFeedItem[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];

  for (const it of items) {
    const src = it.source.trim();

    if (src.length > 0 && !seen.has(src)) {
      seen.add(src);
      out.push(src);
    }
  }

  out.sort((a, b) => a.toLowerCase().localeCompare(b.toLowerCase()));

  return out;
}

function renderInterestCardHtml(item: InterestFeedItem): string {
  const searchText = `${item.title} ${item.summary ?? ""} ${item.source} ${item.tags.join(" ")}`
    .trim()
    .toLowerCase();

  const href = item.url !== undefined ? safeHref(item.url) : null;

  const titleHtml =
    href !== null
      ? `<a href="${escapeHtml(href)}" target="_blank" rel="noreferrer" class="hover:text-primary hover:underline">${escapeHtml(item.title)}</a>`
      : `<span>${escapeHtml(item.title)}</span>`;

  const summary =
    item.summary !== undefined &&
    item.summary.trim().length > 0 &&
    item.summary.trim() !== item.title
      ? `<p class="mt-0.5 line-clamp-1 text-xs text-muted-foreground">${escapeHtml(item.summary)}</p>`
      : "";

  return `<article data-interest-card data-interest-source="${escapeHtml(item.source)}" data-interest-search-text="${escapeHtml(searchText)}" class="px-3.5 py-2.5 transition-colors hover:bg-surface-alt/50"><div class="flex flex-col gap-0.5 sm:flex-row sm:items-baseline sm:justify-between sm:gap-3"><h2 class="min-w-0 text-sm font-medium leading-snug text-foreground">${titleHtml}</h2><div class="flex shrink-0 items-center gap-1.5 font-mono text-[11px] text-muted-foreground tabular-nums"><span class="text-primary/90">${escapeHtml(item.source)}</span><span aria-hidden="true">\u00B7</span><time datetime="${escapeHtml(item.datePublished)}">${escapeHtml(formatInterestDate(item.datePublished))}</time></div></div>${summary}</article>`;
}

let activeInterestController: AbortController | null = null;

export function cleanupInterestIsland(): void {
  if (activeInterestController !== null) {
    activeInterestController.abort();
    activeInterestController = null;
  }
}

export function initInterestIsland(): void {
  cleanupInterestIsland();
  const controller = new AbortController();
  activeInterestController = controller;
  const { signal } = controller;

  const copyBtn = queryHtml("[data-copy-rss-url]");

  if (copyBtn !== null && copyBtn.dataset["wired"] !== "true") {
    copyBtn.dataset["wired"] = "true";
    signal.addEventListener(
      "abort",
      () => {
        delete copyBtn.dataset["wired"];
      },
      { once: true },
    );
    copyBtn.addEventListener(
      "click",
      () => {
        const target = copyBtn.dataset["copyRssUrl"] ?? "/interest/rss.xml";
        const fullUrl = new URL(target, window.location.origin).toString();

        void navigator.clipboard.writeText(fullUrl).then(
          () => {
            if (!copyBtn.isConnected || signal.aborted) {
              return;
            }

            const original = copyBtn.textContent ?? "Copy URL";

            copyBtn.textContent = "Copied!";

            const timerId = window.setTimeout(() => {
              if (copyBtn.isConnected && !signal.aborted) {
                copyBtn.textContent = original;
              }
            }, 1800);

            signal.addEventListener("abort", () => window.clearTimeout(timerId), { once: true });
          },
          (err) => {
            console.warn("Failed to copy RSS URL", err);
          },
        );
      },
      { signal },
    );
  }

  const root = queryHtml("[data-interest-view]");

  if (root === null || root.dataset["wired"] === "true") {
    return;
  }

  root.dataset["wired"] = "true";
  signal.addEventListener(
    "abort",
    () => {
      delete root.dataset["wired"];
    },
    { once: true },
  );

  const feedUrl = root.dataset["interestFeedUrl"] ?? "/interest/feed.json";
  const countsEl = queryHtml("[data-interest-counts]");
  const statusEl = queryHtml("[data-interest-status]");
  const statusPing = statusEl !== null ? queryHtml("[data-interest-status-ping]", statusEl) : null;
  const statusCore = statusEl !== null ? queryHtml("[data-interest-status-core]", statusEl) : null;

  const statusLabel =
    statusEl !== null ? queryHtml("[data-interest-status-label]", statusEl) : null;

  const filtersEl = queryHtml("[data-interest-filters]", root);
  const searchEl = queryHtml("[data-interest-search]", root);
  const loadingEl = queryHtml("[data-interest-loading]", root);
  const emptyEl = queryHtml("[data-interest-empty]", root);
  const listEl = queryHtml("[data-interest-list]", root);

  let activeSource = "all";
  let activeQuery = "";
  let totalItems = 0;

  const setStatusState = (state: "idle" | "live" | "reconnecting" | "paused"): void => {
    if (statusEl === null) {
      return;
    }

    statusEl.classList.remove("hidden");
    statusEl.classList.add("inline-flex");
    statusEl.dataset["statusState"] = state;
    let label = "Recent";
    let title = "Stream synced";
    let coreClass = "relative inline-flex h-2 w-2 rounded-full bg-muted-foreground/45";
    let ping = false;

    if (state === "live") {
      label = "Live";
      title = "Connected to live interest stream updates";
      coreClass = "relative inline-flex h-2 w-2 rounded-full bg-success";
      ping = readAnimationEnabled();
    } else if (state === "reconnecting") {
      label = "Syncing\u2026";
      title = "Reconnecting live updates";
      coreClass = "relative inline-flex h-2 w-2 rounded-full bg-warning";
    } else if (state === "paused") {
      label = "Paused";
      title = "Live updates paused while tab is hidden";
    }

    statusEl.title = title;

    if (statusPing !== null) {
      statusPing.classList.toggle("hidden", !ping);
    }

    if (statusCore !== null) {
      statusCore.className = coreClass;
    }

    if (statusLabel !== null) {
      statusLabel.textContent = label;
    }
  };

  const applyFilters = (): void => {
    if (filtersEl !== null) {
      for (const btn of queryAllHtml("[data-interest-filter]", filtersEl)) {
        const btnSource = btn.dataset["interestFilter"] ?? "";
        const active = btnSource === activeSource;

        btn.className = active ? ACTIVE_PILL_CLASSES : INACTIVE_PILL_CLASSES;
        btn.setAttribute("aria-pressed", active ? "true" : "false");
      }
    }

    const cards = listEl !== null ? queryAllHtml("[data-interest-card]", listEl) : [];
    let visibleCount = 0;

    for (const card of cards) {
      const cardSource = card.dataset["interestSource"] ?? "";
      const cardSearch = card.dataset["interestSearchText"] ?? "";
      const visible = interestCardMatches(cardSource, cardSearch, activeSource, activeQuery);

      card.classList.toggle("hidden", !visible);

      if (visible) {
        visibleCount += 1;
      }
    }

    if (emptyEl !== null) {
      if (totalItems === 0) {
        emptyEl.textContent = "No public items in this stream yet.";
        emptyEl.classList.remove("hidden");
      } else {
        emptyEl.textContent = "No items match your current filter.";
        emptyEl.classList.toggle("hidden", visibleCount > 0);
      }
    }
  };

  const renderFeed = (doc: InterestFeedDocument): void => {
    totalItems = doc.items.length;
    const sources = uniqueInterestSources(doc.items);

    if (activeSource !== "all" && !sources.includes(activeSource)) {
      activeSource = "all";
    }

    if (countsEl !== null) {
      countsEl.textContent = `${String(doc.items.length)} items \u00B7 ${String(sources.length)} sources`;
    }

    if (filtersEl !== null) {
      if (sources.length > 1) {
        const pills: string[] = [
          `<button type="button" data-interest-filter="all" aria-pressed="${activeSource === "all" ? "true" : "false"}" class="${activeSource === "all" ? ACTIVE_PILL_CLASSES : INACTIVE_PILL_CLASSES}">All (${String(doc.items.length)})</button>`,
        ];

        for (const src of sources) {
          const active = src === activeSource;

          pills.push(
            `<button type="button" data-interest-filter="${escapeHtml(src)}" aria-pressed="${active ? "true" : "false"}" class="${active ? ACTIVE_PILL_CLASSES : INACTIVE_PILL_CLASSES}">${escapeHtml(src)}</button>`,
          );
        }

        filtersEl.innerHTML = pills.join("");
        filtersEl.classList.remove("hidden");
        filtersEl.classList.add("flex");

        for (const btn of queryAllHtml("[data-interest-filter]", filtersEl)) {
          btn.addEventListener(
            "click",
            () => {
              activeSource = btn.dataset["interestFilter"] ?? "all";
              applyFilters();
            },
            { signal },
          );
        }
      } else {
        filtersEl.innerHTML = "";
        filtersEl.classList.add("hidden");
        filtersEl.classList.remove("flex");
      }
    }

    if (listEl !== null) {
      listEl.innerHTML = doc.items.map(renderInterestCardHtml).join("");
    }

    if (loadingEl !== null) {
      loadingEl.classList.add("hidden");
    }

    applyFilters();
  };

  let fetching = false;

  const fetchAndRender = async (): Promise<void> => {
    if (fetching || signal.aborted) {
      return;
    }

    fetching = true;

    try {
      const res = await fetch(feedUrl, { cache: "no-store", signal });

      if (!res.ok || signal.aborted) {
        if (loadingEl !== null && totalItems === 0) {
          loadingEl.textContent = "Unable to load stream feed right now.";
        }

        return;
      }

      const decoded: unknown = await res.json();

      if (signal.aborted) {
        return;
      }

      const doc = isUnknownJsonRecord(decoded) ? parseInterestJsonFeed(decoded) : null;

      if (doc === null) {
        return;
      }

      renderFeed(doc);
    } catch (err) {
      if (!signal.aborted) {
        console.warn("Failed to load interest feed", err);

        if (loadingEl !== null && totalItems === 0) {
          loadingEl.textContent = "Unable to load stream feed right now.";
        }
      }
    } finally {
      fetching = false;
    }
  };

  if (searchEl instanceof HTMLInputElement) {
    searchEl.addEventListener(
      "input",
      () => {
        activeQuery = searchEl.value;
        applyFilters();
      },
      { signal },
    );
  }

  void fetchAndRender();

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
      if (document.hidden || reconnectTimer !== null || signal.aborted) {
        return;
      }

      const delayMs = Math.min(30_000, 1000 * 2 ** reconnectAttempt);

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
      }, 90_000);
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

        let frameType: string | null = null;

        try {
          const decoded: unknown = JSON.parse(rawEvtData);

          if (isUnknownJsonRecord(decoded)) {
            frameType = readRequiredString(decoded, "type");
          }
        } catch {
          return;
        }

        if (frameType === "connection_ack") {
          reconnectAttempt = 0;
          setStatusState("live");
          ws.send(
            JSON.stringify({
              type: "subscribe",
              id: `interest-sub-${String(Date.now())}`,
              channel: "/public/interest",
              authorization: { host: httpDns, "x-api-key": apiKey },
            }),
          );

          return;
        }

        if (frameType === "data") {
          void fetchAndRender();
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

        if (!signal.aborted && !intentionalClose && !document.hidden) {
          scheduleReconnect();
        }
      };
    };

    document.addEventListener(
      "visibilitychange",
      () => {
        if (signal.aborted) {
          return;
        }

        if (document.hidden) {
          clearReconnectTimer();

          if (hiddenTimer === null && socket !== null) {
            hiddenTimer = window.setTimeout(() => {
              hiddenTimer = null;

              if (document.hidden && socket !== null) {
                intentionalClose = true;
                socket.close();
                setStatusState("paused");
              }
            }, 120_000);
          }

          return;
        }

        if (hiddenTimer !== null) {
          window.clearTimeout(hiddenTimer);
          hiddenTimer = null;
        }

        void fetchAndRender();
        connect();
      },
      { signal },
    );

    signal.addEventListener(
      "abort",
      () => {
        intentionalClose = true;
        clearKaTimer();
        clearReconnectTimer();

        if (hiddenTimer !== null) {
          window.clearTimeout(hiddenTimer);
          hiddenTimer = null;
        }

        if (socket !== null) {
          socket.close();
          socket = null;
        }
      },
      { once: true },
    );

    connect();
  }
}
