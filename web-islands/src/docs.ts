import { initCanvasIslands } from "./canvas.js";
import {
  escapeHtml,
  isEditableTarget,
  isSearchShortcutKey,
  queryAllHtml,
  queryHtml,
  safeHref,
} from "./dom.js";
import {
  type JsonRecord,
  type JsonValue,
  getOwnField,
  isJsonArray,
  isJsonRecord,
  isUnknownJsonRecord,
  readNumberWithDefault,
  readRequiredString,
  readStringArrayWithDefault,
  readStringWithDefault,
} from "./validate.js";

const DOCS_VIEW_MODE_KEY = "bigboi:docsViewMode";

export interface DocLinkItem {
  readonly id: string;
  readonly slug: string;
  readonly title: string;
  readonly category: string;
  readonly excerpt: string;
}

export interface DocPageItem {
  readonly id: string;
  readonly slug: string;
  readonly title: string;
  readonly category: string;
  readonly format: string;
  readonly tags: readonly string[];
  readonly updatedAt: string;
  readonly readingTimeMinutes: number;
  readonly html: string;
  readonly outgoingLinks: readonly DocLinkItem[];
  readonly backlinks: readonly DocLinkItem[];
}

export interface DocsPagesPayload {
  readonly generatedAt: string;
  readonly pages: readonly DocPageItem[];
}

function parseDocLinkRef(value: JsonValue): DocLinkItem | null {
  if (!isJsonRecord(value)) {
    return null;
  }

  const id = readRequiredString(value, "id");
  const slug = readRequiredString(value, "slug");
  const title = readRequiredString(value, "title");
  const category = readStringWithDefault(value, "category", "root");
  const excerpt = readStringWithDefault(value, "excerpt", "");

  if (id === null || slug === null || title === null || !category.ok || !excerpt.ok) {
    return null;
  }

  return {
    id,
    slug,
    title,
    category: category.value,
    excerpt: excerpt.value,
  };
}

function parseDocLinkList(record: JsonRecord, key: string): readonly DocLinkItem[] | null {
  const raw = getOwnField(record, key);

  if (raw === undefined) {
    return [];
  }

  if (!isJsonArray(raw)) {
    return null;
  }

  const out: DocLinkItem[] = [];

  for (const item of raw) {
    const parsed = parseDocLinkRef(item);

    if (parsed === null) {
      return null;
    }

    out.push(parsed);
  }

  return out;
}

export function parseDocPageItem(record: JsonRecord): DocPageItem | null {
  const id = readRequiredString(record, "id");
  const slug = readRequiredString(record, "slug");
  const title = readRequiredString(record, "title");
  const category = readStringWithDefault(record, "category", "root");
  const format = readStringWithDefault(record, "format", "markdown");
  const tags = readStringArrayWithDefault(record, "tags");
  const updatedAt = readStringWithDefault(record, "updatedAt", "");
  const readingTimeMinutes = readNumberWithDefault(record, "readingTimeMinutes", 1);
  const html = readStringWithDefault(record, "html", "");
  const outgoingLinks = parseDocLinkList(record, "outgoingLinks");
  const backlinks = parseDocLinkList(record, "backlinks");

  if (
    id === null ||
    slug === null ||
    title === null ||
    !category.ok ||
    !format.ok ||
    !tags.ok ||
    !updatedAt.ok ||
    !readingTimeMinutes.ok ||
    !html.ok ||
    outgoingLinks === null ||
    backlinks === null
  ) {
    return null;
  }

  return {
    id,
    slug,
    title,
    category: category.value,
    format: format.value,
    tags: tags.value,
    updatedAt: updatedAt.value,
    readingTimeMinutes: readingTimeMinutes.value,
    html: html.value,
    outgoingLinks,
    backlinks,
  };
}

export function parseDocsPagesPayload(record: JsonRecord): DocsPagesPayload | null {
  const generatedAt = readStringWithDefault(record, "generatedAt", "");
  const rawPages = getOwnField(record, "pages");

  if (!generatedAt.ok) {
    return null;
  }

  if (rawPages === undefined) {
    return { generatedAt: generatedAt.value, pages: [] };
  }

  if (!isJsonArray(rawPages)) {
    return null;
  }

  const pages: DocPageItem[] = [];

  for (const item of rawPages) {
    if (!isJsonRecord(item)) {
      return null;
    }

    const parsed = parseDocPageItem(item);

    if (parsed === null) {
      return null;
    }

    pages.push(parsed);
  }

  return { generatedAt: generatedAt.value, pages };
}

let cachedPagesPromise: Promise<DocPageItem[]> | null = null;
let cachedPagesList: DocPageItem[] | null = null;
let activeDocsController: AbortController | null = null;

export function extractDocSlugFromHref(rawHref: string): string | null {
  const trimmed = rawHref.trim();

  if (trimmed === "" || trimmed.startsWith("#")) {
    return null;
  }

  let pathname = trimmed;

  if (trimmed.startsWith("http://") || trimmed.startsWith("https://")) {
    try {
      const parsed = new URL(trimmed);

      if (parsed.origin !== window.location.origin) {
        return null;
      }

      pathname = parsed.pathname;
    } catch {
      return null;
    }
  } else {
    const qIdx = pathname.indexOf("?");

    if (qIdx >= 0) {
      pathname = pathname.slice(0, qIdx);
    }

    const hIdx = pathname.indexOf("#");

    if (hIdx >= 0) {
      pathname = pathname.slice(0, hIdx);
    }
  }

  if (!pathname.startsWith("/docs/")) {
    return null;
  }

  const slug = pathname.slice("/docs/".length).replace(/^\/+|\/+$/g, "");

  return slug === "" ? null : slug;
}

export function parseStackParam(search: string, rootSlug: string): string[] {
  const params = new URLSearchParams(search);
  const raw = params.get("stack") ?? "";
  const out: string[] = [];
  const seen = new Set<string>();

  const pushUnique = (slug: string): void => {
    const clean = slug.trim().replace(/^\/+|\/+$/g, "");

    if (clean !== "" && !seen.has(clean)) {
      seen.add(clean);
      out.push(clean);
    }
  };

  if (rootSlug !== "") {
    pushUnique(rootSlug);
  }

  for (const part of raw.split(",")) {
    pushUnique(part);
  }

  return out;
}

export function serializeStackParam(slugs: readonly string[]): string {
  const clean: string[] = [];
  const seen = new Set<string>();

  for (const s of slugs) {
    const trimmed = s.trim().replace(/^\/+|\/+$/g, "");

    if (trimmed !== "" && !seen.has(trimmed)) {
      seen.add(trimmed);
      clean.push(trimmed);
    }
  }

  return clean.join(",");
}

export function pushStackSlug(
  stack: readonly string[],
  fromIndex: number,
  targetSlug: string,
): string[] {
  const cleanTarget = targetSlug.trim().replace(/^\/+|\/+$/g, "");

  if (cleanTarget === "") {
    return [...stack];
  }

  const clampedIdx = Math.max(-1, Math.min(fromIndex, stack.length - 1));
  const prefix = stack.slice(0, clampedIdx + 1);
  const existingIdx = prefix.indexOf(cleanTarget);

  if (existingIdx >= 0) {
    return prefix;
  }

  return [...prefix, cleanTarget];
}

export function removeStackSlug(stack: readonly string[], index: number): string[] {
  if (index < 0 || index >= stack.length) {
    return [...stack];
  }

  const next: string[] = [];

  for (let i = 0; i < stack.length; i += 1) {
    if (i !== index) {
      const val = stack[i];

      if (val !== undefined) {
        next.push(val);
      }
    }
  }

  return next;
}

function stripHtmlTags(rawHtml: string): string {
  return rawHtml
    .replace(/<script\b[^>]*>[\s\S]*?<\/script>/gi, " ")
    .replace(/<[^>]+>/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

export function filterDocSearch(pages: readonly DocPageItem[], query: string): DocPageItem[] {
  const q = query.trim().toLowerCase();

  if (q === "") {
    return [];
  }

  const scored: { page: DocPageItem; score: number }[] = [];

  for (const page of pages) {
    const titleLower = page.title.toLowerCase();
    const catLower = page.category.toLowerCase();
    const slugLower = page.slug.toLowerCase();
    const tagsLower = page.tags.join(" ").toLowerCase();
    let score = 0;

    if (titleLower === q) {
      score += 100;
    } else if (titleLower.startsWith(q)) {
      score += 65;
    } else if (titleLower.includes(q)) {
      score += 40;
    }

    if (slugLower.includes(q) || catLower.includes(q)) {
      score += 20;
    }

    if (tagsLower.includes(q)) {
      score += 15;
    }

    if (score === 0) {
      const bodyText = stripHtmlTags(page.html).toLowerCase();

      if (bodyText.includes(q)) {
        score += 8;
      }
    }

    if (score > 0) {
      scored.push({ page, score });
    }
  }

  scored.sort((a, b) => b.score - a.score || a.page.title.localeCompare(b.page.title));

  const limit = Math.min(scored.length, 8);
  const results: DocPageItem[] = [];

  for (let i = 0; i < limit; i += 1) {
    const entry = scored[i];

    if (entry !== undefined) {
      results.push(entry.page);
    }
  }

  return results;
}

async function fetchDocsPages(): Promise<DocPageItem[]> {
  try {
    const res = await fetch("/data/docs-pages.json");

    if (!res.ok) {
      throw new Error(`HTTP ${String(res.status)}`);
    }

    const rawJson: unknown = await res.json();
    const parsed = isUnknownJsonRecord(rawJson) ? parseDocsPagesPayload(rawJson) : null;

    if (parsed === null) {
      return [];
    }

    const pagesList = [...parsed.pages];
    cachedPagesList = pagesList;

    return pagesList;
  } catch {
    cachedPagesPromise = null;

    return [];
  }
}

async function loadDocsPages(): Promise<DocPageItem[]> {
  if (cachedPagesList !== null) {
    return cachedPagesList;
  }

  if (cachedPagesPromise === null) {
    cachedPagesPromise = fetchDocsPages();
  }

  return cachedPagesPromise;
}

export function resolveInitialDocsViewMode(
  search: string,
  storedValue: string | null,
): "single" | "stack" {
  if (new URLSearchParams(search).has("stack")) {
    return "stack";
  }

  return storedValue === "single" ? "single" : "stack";
}

function readStoredDocsViewModeRaw(): string | null {
  try {
    return window.localStorage.getItem(DOCS_VIEW_MODE_KEY);
  } catch {
    return null;
  }
}

function writeStoredDocsViewMode(mode: "single" | "stack"): void {
  try {
    window.localStorage.setItem(DOCS_VIEW_MODE_KEY, mode);
  } catch {
    // Ignore storage failures in restricted contexts.
  }
}

function navigateToDoc(slug: string): void {
  const target = safeHref(`/docs/${slug}`);

  if (target === null) {
    return;
  }

  const link = document.createElement("a");
  link.href = target;
  link.style.display = "none";
  document.body.appendChild(link);
  link.click();
  link.remove();
}

function renderStackPaneHtml(page: DocPageItem, index: number, total: number): string {
  const isV1 = page.slug.toLowerCase().startsWith("v1/");

  const v1Banner = isV1
    ? `<div class="alert alert-info mb-4"><span><strong>Legacy v1 Archive:</strong> preserved from Big Boi v1 for reference.</span></div>`
    : "";

  let backlinksHtml = `<p class="text-xs text-muted-foreground">No other notes link here yet.</p>`;

  if (page.backlinks.length > 0) {
    const items: string[] = [];

    for (const b of page.backlinks) {
      const excerpt =
        b.excerpt !== ""
          ? `<p class="mt-1 text-xs text-muted-foreground">${escapeHtml(b.excerpt)}</p>`
          : "";

      items.push(
        `<li><a href="/docs/${escapeHtml(b.slug)}" data-doc-link-slug="${escapeHtml(b.slug)}" class="block rounded-lg border border-border-subtle bg-surface-alt/60 p-2.5 transition-colors hover:border-primary"><div class="flex items-center justify-between gap-2"><span class="text-xs font-semibold text-primary">${escapeHtml(b.title)}</span><span class="font-mono text-[10px] text-muted-foreground">${escapeHtml(b.category)}</span></div>${excerpt}</a></li>`,
      );
    }

    backlinksHtml = `<ul class="space-y-2">${items.join("")}</ul>`;
  }

  let outgoingHtml = "";

  if (page.outgoingLinks.length > 0) {
    const chips: string[] = [];

    for (const o of page.outgoingLinks) {
      chips.push(
        `<a href="/docs/${escapeHtml(o.slug)}" data-doc-link-slug="${escapeHtml(o.slug)}" class="inline-flex items-center gap-1 rounded-lg border border-border bg-surface-alt/60 px-2 py-1 text-xs font-medium text-foreground transition-colors hover:border-primary hover:text-primary">→ ${escapeHtml(o.title)}</a>`,
      );
    }

    outgoingHtml = `<section class="mt-4 space-y-2 rounded-lg border border-border-subtle bg-surface-alt/40 p-3"><div class="flex items-center justify-between"><h3 class="text-xs font-bold uppercase tracking-wider text-muted-foreground">Outgoing Links</h3><span class="badge badge-neutral">${String(page.outgoingLinks.length)}</span></div><div class="flex flex-wrap gap-1.5">${chips.join("")}</div></section>`;
  }

  const closeBtn =
    total > 1
      ? `<button type="button" data-stack-close="${String(index)}" aria-label="Close pane" class="btn btn-ghost btn-sm px-2 py-0.5 text-xs">×</button>`
      : "";

  const isCanvas = page.format === "canvas";
  const singlePaneClass = total === 1 ? " docs-stack-pane-single" : "";
  const canvasPaneClass = isCanvas && total > 1 ? " docs-stack-pane-canvas" : "";
  const canvasBadge = isCanvas ? `<span class="badge badge-info ml-2">canvas</span>` : "";

  const bodyHtml = isCanvas
    ? `<div>${page.html}</div>`
    : `<div class="prose-content">${page.html}</div>`;

  return `
    <article class="docs-stack-pane${singlePaneClass}${canvasPaneClass}" data-stack-pane-index="${String(index)}" data-stack-slug="${escapeHtml(page.slug)}" style="--pane-index: ${String(index)};">
      <button type="button" data-stack-focus="${String(index)}" class="docs-stack-spine" title="${escapeHtml(page.title)}">${escapeHtml(page.title)}</button>
      <div class="docs-stack-body">
        <div class="mb-3 flex flex-wrap items-center justify-between gap-2 border-b border-border-subtle pb-2">
          <div class="min-w-0">
            <span class="font-mono text-[11px] text-primary">${escapeHtml(page.category)}</span>
            ${canvasBadge}
            <span class="ml-2 text-[11px] text-muted-foreground">${String(page.readingTimeMinutes)} min read</span>
          </div>
          <div class="flex items-center gap-1.5">
            <a href="/docs/${escapeHtml(page.slug)}" data-stack-solo class="btn btn-sm px-2 py-0.5 text-[11px]">Solo</a>
            ${closeBtn}
          </div>
        </div>
        ${v1Banner}
        <h2 class="fn-heading mb-4 text-xl font-bold text-foreground">${escapeHtml(page.title)}</h2>
        ${bodyHtml}
        ${outgoingHtml}
        <section class="mt-4 space-y-2 rounded-lg border border-border-subtle bg-surface-alt/40 p-3">
          <div class="flex items-center justify-between">
            <h3 class="text-xs font-bold uppercase tracking-wider text-muted-foreground">Backlinks</h3>
            <span class="badge badge-neutral">${String(page.backlinks.length)}</span>
          </div>
          ${backlinksHtml}
        </section>
      </div>
    </article>
  `;
}

export function cleanupDocsIsland(): void {
  if (activeDocsController !== null) {
    activeDocsController.abort();
    activeDocsController = null;
  }
}

export function initDocsIsland(): void {
  cleanupDocsIsland();
  const workspace = queryHtml("[data-docs-workspace]");

  if (workspace === null) {
    return;
  }

  const controller = new AbortController();
  activeDocsController = controller;
  const { signal } = controller;

  const currentSlug = workspace.dataset["currentSlug"] ?? "";
  const isDetailPage = currentSlug !== "";

  const singlePane = queryHtml("[data-docs-single-pane]", workspace);
  const stackViewport = queryHtml("[data-docs-stack-viewport]", workspace);
  const viewButtons = queryAllHtml("[data-docs-view-toggle]", workspace);
  const treeSidebar = queryHtml("[data-docs-tree]", workspace);
  const treeToggleButtons = queryAllHtml("[data-docs-tree-toggle]", workspace);
  const graphModal = queryHtml("[data-docs-graph-modal]", workspace);
  const openGraphButtons = queryAllHtml("[data-docs-graph-open]", workspace);
  const closeGraphButtons = queryAllHtml("[data-docs-graph-close]", workspace);
  const searchInputEl = workspace.querySelector("[data-docs-search]");
  const searchResultsEl = queryHtml("[data-docs-search-results]", workspace);
  const openStackBtn = queryHtml("[data-docs-open-stack]", workspace);

  let mode: "single" | "stack" = "stack";
  let stackSlugs: string[] = [];

  if (isDetailPage) {
    mode = resolveInitialDocsViewMode(window.location.search, readStoredDocsViewModeRaw());
    stackSlugs = parseStackParam(window.location.search, currentSlug);
  }

  const updateTreeHighlights = (activeSlugs: readonly string[]): void => {
    if (treeSidebar === null) {
      return;
    }

    const activeSet = new Set(activeSlugs);

    for (const link of queryAllHtml("[data-doc-nav-slug]", treeSidebar)) {
      const slug = link.dataset["docNavSlug"] ?? "";
      const active = activeSet.has(slug);
      link.classList.toggle("docs-tree-active", active);
      link.classList.toggle("font-semibold", active);
      link.classList.toggle("text-primary", active);
      link.classList.toggle("bg-accent-soft", active);
    }
  };

  const syncModeButtons = (): void => {
    for (const btn of viewButtons) {
      const btnMode = btn.dataset["docsViewToggle"] ?? "single";
      const active = btnMode === mode;
      btn.setAttribute("aria-pressed", active ? "true" : "false");
      btn.className = active
        ? "cursor-pointer rounded-md bg-card px-2.5 py-1 text-xs font-semibold text-foreground shadow-sm"
        : "cursor-pointer rounded-md px-2.5 py-1 text-xs font-semibold text-muted-foreground hover:text-foreground";
    }
  };

  const syncStackUrl = (): void => {
    const url = new URL(window.location.href);

    if (mode === "stack" && stackSlugs.length > 1) {
      url.searchParams.set("stack", serializeStackParam(stackSlugs));
    } else {
      url.searchParams.delete("stack");
    }

    window.history.replaceState(null, "", url.pathname + url.search + url.hash);
  };

  const setVisiblePane = (activeMode: "single" | "stack"): void => {
    if (singlePane !== null) {
      const hideSingle = activeMode === "stack";
      singlePane.hidden = hideSingle;
      singlePane.classList.toggle("hidden", hideSingle);
    }

    if (stackViewport !== null) {
      const hideStack = activeMode === "single";
      stackViewport.hidden = hideStack;
      stackViewport.classList.toggle("hidden", hideStack);

      if (hideStack) {
        stackViewport.innerHTML = "";
      }
    }
  };

  const renderStack = async (focusIndex?: number): Promise<void> => {
    if (!isDetailPage || stackViewport === null || singlePane === null) {
      return;
    }

    if (mode === "single") {
      setVisiblePane("single");
      updateTreeHighlights([currentSlug]);
      syncModeButtons();
      syncStackUrl();

      return;
    }

    syncModeButtons();
    const pages = await loadDocsPages();

    if (signal.aborted) {
      return;
    }

    const bySlug = new Map<string, DocPageItem>();

    for (const p of pages) {
      bySlug.set(p.slug, p);
    }

    const activePages: DocPageItem[] = [];

    for (const slug of stackSlugs) {
      const match = bySlug.get(slug);

      if (match !== undefined) {
        activePages.push(match);
      }
    }

    if (activePages.length === 0) {
      setVisiblePane("single");

      return;
    }

    const paneHtml: string[] = [];

    for (let i = 0; i < activePages.length; i += 1) {
      const page = activePages[i];

      if (page !== undefined) {
        paneHtml.push(renderStackPaneHtml(page, i, activePages.length));
      }
    }

    setVisiblePane("stack");
    stackViewport.innerHTML = paneHtml.join("");
    initCanvasIslands(stackViewport);
    const activeSlugList: string[] = [];

    for (const ap of activePages) {
      activeSlugList.push(ap.slug);
    }

    updateTreeHighlights(activeSlugList);
    syncStackUrl();

    const targetScrollIdx =
      focusIndex !== undefined
        ? Math.max(0, Math.min(focusIndex, activePages.length - 1))
        : activePages.length - 1;

    const paneEl = stackViewport.querySelector(
      `[data-stack-pane-index="${String(targetScrollIdx)}"]`,
    );

    if (paneEl instanceof HTMLElement) {
      paneEl.scrollIntoView({ behavior: "smooth", inline: "end", block: "nearest" });
    }
  };

  const openOrFocusInStack = (fromIndex: number, targetSlug: string): void => {
    const nextStack = pushStackSlug(stackSlugs, fromIndex, targetSlug);
    stackSlugs = nextStack;
    const targetIdx = nextStack.indexOf(targetSlug);
    void renderStack(targetIdx >= 0 ? targetIdx : nextStack.length - 1);
  };

  if (isDetailPage) {
    void renderStack();
  }

  for (const btn of viewButtons) {
    btn.addEventListener(
      "click",
      () => {
        const nextMode = btn.dataset["docsViewToggle"] === "stack" ? "stack" : "single";

        if (nextMode === mode) {
          return;
        }

        mode = nextMode;
        writeStoredDocsViewMode(mode);

        if (mode === "stack" && stackSlugs.length === 0 && currentSlug !== "") {
          stackSlugs = [currentSlug];
        }

        void renderStack();
      },
      { signal },
    );
  }

  if (openStackBtn !== null) {
    openStackBtn.addEventListener(
      "click",
      () => {
        mode = "stack";
        writeStoredDocsViewMode("stack");

        if (stackSlugs.length === 0 && currentSlug !== "") {
          stackSlugs = [currentSlug];
        }

        void renderStack();
      },
      { signal },
    );
  }

  if (stackViewport !== null) {
    stackViewport.addEventListener(
      "click",
      (ev) => {
        const target = ev.target;

        if (!(target instanceof Element)) {
          return;
        }

        const closeBtn = target.closest("[data-stack-close]");

        if (closeBtn instanceof HTMLElement) {
          const idx = Number.parseInt(closeBtn.dataset["stackClose"] ?? "-1", 10);
          stackSlugs = removeStackSlug(stackSlugs, idx);
          void renderStack(Math.max(0, idx - 1));

          return;
        }

        const focusBtn = target.closest("[data-stack-focus]");

        if (focusBtn instanceof HTMLElement) {
          const pane = focusBtn.closest("[data-stack-pane-index]");

          if (pane instanceof HTMLElement) {
            pane.scrollIntoView({ behavior: "smooth", inline: "center", block: "nearest" });
          }

          return;
        }

        const anchor = target.closest("a");

        if (!(anchor instanceof HTMLAnchorElement)) {
          return;
        }

        if (anchor.hasAttribute("data-stack-solo")) {
          mode = "single";
          writeStoredDocsViewMode("single");

          return;
        }

        if (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) {
          return;
        }

        const href = anchor.getAttribute("href") ?? "";
        const targetSlug = anchor.dataset["docLinkSlug"] ?? extractDocSlugFromHref(href);

        if (targetSlug === null) {
          return;
        }

        ev.preventDefault();

        const pane = anchor.closest("[data-stack-pane-index]");

        const paneIdx =
          pane instanceof HTMLElement
            ? Number.parseInt(pane.dataset["stackPaneIndex"] ?? "0", 10)
            : stackSlugs.length - 1;

        openOrFocusInStack(paneIdx, targetSlug);
      },
      { signal },
    );
  }

  if (treeSidebar !== null) {
    treeSidebar.addEventListener(
      "click",
      (ev) => {
        if (!isDetailPage || mode !== "stack") {
          return;
        }

        const target = ev.target;

        if (!(target instanceof Element)) {
          return;
        }

        const anchor = target.closest("[data-doc-nav-slug]");

        if (!(anchor instanceof HTMLAnchorElement) || ev.metaKey || ev.ctrlKey || ev.shiftKey) {
          return;
        }

        const slug = anchor.dataset["docNavSlug"] ?? "";

        if (slug === "") {
          return;
        }

        ev.preventDefault();
        openOrFocusInStack(stackSlugs.length - 1, slug);
      },
      { signal },
    );
  }

  for (const toggleBtn of treeToggleButtons) {
    toggleBtn.addEventListener(
      "click",
      () => {
        if (treeSidebar === null) {
          return;
        }

        const nowHidden = treeSidebar.classList.toggle("hidden");

        for (const btn of treeToggleButtons) {
          btn.setAttribute("aria-expanded", nowHidden ? "false" : "true");
        }
      },
      { signal },
    );
  }

  const openGraphModal = (): void => {
    if (graphModal === null) {
      return;
    }

    graphModal.classList.remove("hidden");
    graphModal.classList.add("flex");
    const modalCard = queryHtml("[data-doc-graph-card]", graphModal);

    if (modalCard !== null) {
      modalCard.dispatchEvent(new CustomEvent("bigboi:graph-refit"));
    }
  };

  const closeGraphModal = (): void => {
    if (graphModal === null) {
      return;
    }

    graphModal.classList.add("hidden");
    graphModal.classList.remove("flex");
  };

  for (const btn of openGraphButtons) {
    btn.addEventListener("click", openGraphModal, { signal });
  }

  for (const btn of closeGraphButtons) {
    btn.addEventListener("click", closeGraphModal, { signal });
  }

  if (graphModal !== null) {
    graphModal.addEventListener(
      "click",
      (ev) => {
        if (ev.target === graphModal) {
          closeGraphModal();
        }
      },
      { signal },
    );
  }

  document.addEventListener(
    "bigboi:doc-open",
    (ev) => {
      if (!(ev instanceof CustomEvent)) {
        return;
      }

      const detail: unknown = ev.detail;
      const slug = isUnknownJsonRecord(detail) ? readRequiredString(detail, "slug") : null;

      if (slug === null || slug === "") {
        return;
      }

      closeGraphModal();

      if (isDetailPage && mode === "stack") {
        ev.preventDefault();
        openOrFocusInStack(stackSlugs.length - 1, slug);
      }
    },
    { signal },
  );

  // Instant search with keyboard navigation and `/` shortcut.
  if (searchInputEl instanceof HTMLInputElement && searchResultsEl !== null) {
    let activeSearchIdx = -1;
    let currentMatches: DocPageItem[] = [];

    const hideResults = (): void => {
      searchResultsEl.classList.add("hidden");
      activeSearchIdx = -1;
    };

    const renderSearchMatches = (matches: readonly DocPageItem[]): void => {
      currentMatches = [...matches];
      activeSearchIdx = -1;

      if (matches.length === 0) {
        if (searchInputEl.value.trim() === "") {
          hideResults();

          return;
        }

        searchResultsEl.innerHTML = `<div class="px-3 py-2 text-xs text-muted-foreground">No matching notes found.</div>`;
        searchResultsEl.classList.remove("hidden");

        return;
      }

      const items: string[] = [];

      for (let i = 0; i < matches.length; i += 1) {
        const m = matches[i];

        if (m === undefined) {
          continue;
        }

        items.push(
          `<a href="/docs/${escapeHtml(m.slug)}" data-search-result-idx="${String(i)}" data-doc-search-slug="${escapeHtml(m.slug)}" class="flex items-center justify-between gap-2 rounded-md px-2.5 py-2 text-xs transition-colors hover:bg-surface-alt"><span class="truncate font-semibold text-foreground">${escapeHtml(m.title)}</span><span class="shrink-0 font-mono text-[10px] text-muted-foreground">${escapeHtml(m.category)}</span></a>`,
        );
      }

      searchResultsEl.innerHTML = items.join("");
      searchResultsEl.classList.remove("hidden");
    };

    const selectSearchSlug = (slug: string): void => {
      hideResults();
      searchInputEl.value = "";

      if (isDetailPage && mode === "stack") {
        openOrFocusInStack(stackSlugs.length - 1, slug);
      } else {
        navigateToDoc(slug);
      }
    };

    searchInputEl.addEventListener(
      "input",
      () => {
        const q = searchInputEl.value;

        if (q.trim() === "") {
          hideResults();

          return;
        }

        void loadDocsPages().then((pages) => {
          if (signal.aborted) {
            return;
          }

          renderSearchMatches(filterDocSearch(pages, searchInputEl.value));
        });
      },
      { signal },
    );

    searchInputEl.addEventListener(
      "keydown",
      (ev) => {
        if (ev.key === "Escape") {
          hideResults();
          searchInputEl.blur();

          return;
        }

        if (currentMatches.length === 0) {
          return;
        }

        if (ev.key === "ArrowDown") {
          ev.preventDefault();
          activeSearchIdx = Math.min(currentMatches.length - 1, activeSearchIdx + 1);
        } else if (ev.key === "ArrowUp") {
          ev.preventDefault();
          activeSearchIdx = Math.max(0, activeSearchIdx - 1);
        } else if (ev.key === "Enter") {
          const picked = currentMatches[Math.max(0, activeSearchIdx)];

          if (picked !== undefined) {
            ev.preventDefault();
            selectSearchSlug(picked.slug);
          }

          return;
        } else {
          return;
        }

        for (const el of queryAllHtml("[data-search-result-idx]", searchResultsEl)) {
          const idx = Number.parseInt(el.dataset["searchResultIdx"] ?? "-1", 10);
          el.classList.toggle("bg-surface-alt", idx === activeSearchIdx);
        }
      },
      { signal },
    );

    searchResultsEl.addEventListener(
      "click",
      (ev) => {
        const target = ev.target;

        if (!(target instanceof Element)) {
          return;
        }

        const anchor = target.closest("[data-doc-search-slug]");

        if (!(anchor instanceof HTMLAnchorElement) || ev.metaKey || ev.ctrlKey || ev.shiftKey) {
          return;
        }

        const slug = anchor.dataset["docSearchSlug"] ?? "";

        if (slug === "") {
          return;
        }

        ev.preventDefault();
        selectSearchSlug(slug);
      },
      { signal },
    );

    document.addEventListener(
      "click",
      (ev) => {
        const target = ev.target;

        if (
          target instanceof Node &&
          !searchResultsEl.contains(target) &&
          target !== searchInputEl
        ) {
          hideResults();
        }
      },
      { signal },
    );

    document.addEventListener(
      "keydown",
      (ev) => {
        if (
          ev.key === "Escape" &&
          graphModal !== null &&
          !graphModal.classList.contains("hidden")
        ) {
          closeGraphModal();

          return;
        }

        if (
          isSearchShortcutKey(
            ev.key,
            ev.metaKey || ev.ctrlKey || ev.altKey,
            isEditableTarget(ev.target),
          )
        ) {
          ev.preventDefault();
          searchInputEl.focus();
          searchInputEl.select();
        }
      },
      { signal },
    );
  }
}
