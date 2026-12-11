import {
  currentViewportWidth,
  escapeHtml,
  isEditableTarget,
  isSearchShortcutKey,
  mediaQueryMatches,
  queryAllHtml,
  queryHtml,
  safeHref,
  safeMediaUrl,
} from "./dom.js";
import { uiIconSvg } from "./icons.js";
import { fuzzyTextMatches } from "./media.js";
import {
  type JsonRecord,
  isJsonRecord,
  isUnknownJsonArray,
  readOptionalString,
  readRequiredString,
  readStringArrayWithDefault,
} from "./validate.js";

const VIEW_PREF_KEY = "bigboi:referenceViewMode";

export interface PublicReferenceItem {
  readonly id: string;
  readonly url?: string | undefined;
  readonly title: string;
  readonly description?: string | undefined;
  readonly note?: string | undefined;
  readonly faviconUrl?: string | undefined;
  readonly siteName?: string | undefined;
  readonly contentKind?: string | undefined;
  readonly tags: readonly string[];
  readonly category?: string | undefined;
  readonly source: string;
  readonly visibility: string;
  readonly createdAt: string;
  readonly updatedAt: string;
}

let activeReferencesController: AbortController | null = null;

export function parsePublicReferenceItem(record: JsonRecord): PublicReferenceItem | null {
  const id = readRequiredString(record, "id");
  const title = readRequiredString(record, "title");
  const source = readRequiredString(record, "source");
  const visibility = readRequiredString(record, "visibility");
  const createdAt = readRequiredString(record, "createdAt");
  const updatedAt = readRequiredString(record, "updatedAt");

  if (
    id === null ||
    title === null ||
    source === null ||
    visibility === null ||
    createdAt === null ||
    updatedAt === null
  ) {
    return null;
  }

  const url = readOptionalString(record, "url");
  const description = readOptionalString(record, "description");
  const note = readOptionalString(record, "note");
  const faviconUrl = readOptionalString(record, "faviconUrl");
  const siteName = readOptionalString(record, "siteName");
  const contentKind = readOptionalString(record, "contentKind");
  const tags = readStringArrayWithDefault(record, "tags");
  const category = readOptionalString(record, "category");

  if (
    !url.ok ||
    !description.ok ||
    !note.ok ||
    !faviconUrl.ok ||
    !siteName.ok ||
    !contentKind.ok ||
    !tags.ok ||
    !category.ok
  ) {
    return null;
  }

  return {
    id,
    url: url.value,
    title,
    description: description.value,
    note: note.value,
    faviconUrl: faviconUrl.value,
    siteName: siteName.value,
    contentKind: contentKind.value,
    tags: tags.value,
    category: category.value,
    source,
    visibility,
    createdAt,
    updatedAt,
  };
}

export const REF_TWO_COL_MIN_WIDTH = 768;
export const REF_THREE_COL_MIN_WIDTH = 1024;
export const REF_FOUR_COL_MIN_WIDTH = 1536;

export function resolveReferencesColumnCount(
  viewportWidth: number,
  matchesMd: boolean | undefined,
  matchesLg: boolean | undefined,
  matches2xl: boolean | undefined,
): number {
  let cols = 4;

  if (viewportWidth < REF_TWO_COL_MIN_WIDTH) {
    cols = 1;
  } else if (viewportWidth < REF_THREE_COL_MIN_WIDTH) {
    cols = 2;
  } else if (viewportWidth < REF_FOUR_COL_MIN_WIDTH) {
    cols = 3;
  }

  if (matchesMd === false) {
    return 1;
  }

  if (matchesLg === false) {
    return Math.min(cols, 2);
  }

  if (matches2xl === false) {
    return Math.min(cols, 3);
  }

  return cols;
}

export interface TreeNode {
  readonly key: string;
  readonly name: string;
  readonly rawTag: string;
  readonly references: PublicReferenceItem[];
  readonly children: TreeNode[];
}

export function estimateTreeNodeWeight(node: TreeNode): number {
  let weight = 1.6;

  if (node.references.length > 0) {
    weight += Math.ceil(node.references.length / 2) * 1.1;
  }

  for (const child of node.children) {
    weight += estimateTreeNodeWeight(child);
  }

  return weight;
}

export function packMasonryColumns<T>(
  items: readonly T[],
  columnCount: number,
  weightOf: (item: T) => number,
): T[][] {
  if (items.length === 0) {
    return [];
  }

  const effectiveCols = Math.max(1, Math.min(columnCount, items.length));
  const buckets: T[][] = [];
  const heights: number[] = [];

  for (let i = 0; i < effectiveCols; i += 1) {
    buckets.push([]);
    heights.push(0);
  }

  for (const item of items) {
    let bestIdx = 0;
    let bestHeight = heights[0] ?? 0;

    for (let i = 1; i < effectiveCols; i += 1) {
      const h = heights[i] ?? 0;

      if (h < bestHeight) {
        bestHeight = h;
        bestIdx = i;
      }
    }

    const bucket = buckets[bestIdx];

    if (bucket !== undefined) {
      bucket.push(item);
      heights[bestIdx] = bestHeight + Math.max(1, weightOf(item));
    }
  }

  return buckets;
}

function formatSegmentName(segment: string): string {
  const cleaned = segment.replace(/[-_]+/g, " ").trim();

  if (cleaned.length === 0) {
    return segment;
  }

  const words: string[] = [];

  for (const word of cleaned.split(/\s+/)) {
    words.push(word.charAt(0).toUpperCase() + word.slice(1));
  }

  return words.join(" ");
}

export interface ReferenceTreeResult {
  readonly tagless: PublicReferenceItem[];
  readonly nodes: TreeNode[];
}

export function buildReferenceTree(refs: readonly PublicReferenceItem[]): ReferenceTreeResult {
  interface MutableNode {
    key: string;
    name: string;
    rawTag: string;
    references: PublicReferenceItem[];
    children: Map<string, MutableNode>;
  }

  const rootChildren = new Map<string, MutableNode>();
  const tagless: PublicReferenceItem[] = [];

  for (const ref of refs) {
    const cleanTags: string[] = [];

    for (const raw of ref.tags) {
      const t = raw.trim();

      if (t.length > 0) {
        cleanTags.push(t);
      }
    }

    let placedInTree = false;

    for (const tag of cleanTags) {
      const parts: string[] = [];

      for (const rawPart of tag.split(".")) {
        const p = rawPart.trim();

        if (p.length > 0) {
          parts.push(p);
        }
      }

      if (parts.length === 0) {
        continue;
      }

      let cursorMap = rootChildren;
      let currentNode: MutableNode | undefined;
      const builtParts: string[] = [];

      for (const part of parts) {
        builtParts.push(part);
        const key = part.toLowerCase();
        let node = cursorMap.get(key);

        if (node === undefined) {
          node = {
            key,
            name: formatSegmentName(part),
            rawTag: builtParts.join("."),
            references: [],
            children: new Map(),
          };
          cursorMap.set(key, node);
        }

        currentNode = node;
        cursorMap = node.children;
      }

      if (currentNode !== undefined) {
        currentNode.references.push(ref);
        placedInTree = true;
      }
    }

    if (!placedInTree) {
      tagless.push(ref);
    }
  }

  const freeze = (node: MutableNode): TreeNode => ({
    key: node.key,
    name: node.name,
    rawTag: node.rawTag,
    references: node.references,
    children: Array.from(node.children.values())
      .sort((a, b) => a.name.localeCompare(b.name))
      .map(freeze),
  });

  const nodes = Array.from(rootChildren.values())
    .sort((a, b) => a.name.localeCompare(b.name))
    .map(freeze);

  return { tagless, nodes };
}

export function extractDomain(rawUrl: string | undefined): string {
  if (rawUrl === undefined || rawUrl.length === 0) {
    return "";
  }

  try {
    return new URL(rawUrl).hostname.replace(/^www\./i, "");
  } catch {
    return "";
  }
}

export function matchesReferenceQuery(
  ref: PublicReferenceItem,
  rawQuery: string,
  selectedTag: string,
): boolean {
  if (selectedTag.length > 0 && selectedTag !== "all") {
    const target = selectedTag.toLowerCase();

    const hasTag = ref.tags.some((t) => {
      const lower = t.toLowerCase();

      return lower === target || lower.startsWith(`${target}.`);
    });

    if (!hasTag) {
      return false;
    }
  }

  const trimmed = rawQuery.trim();

  if (trimmed.length === 0) {
    return true;
  }

  const domain = extractDomain(ref.url);
  const fullHay = `${ref.title} ${ref.description ?? ""} ${ref.note ?? ""} ${ref.url ?? ""} ${domain} ${ref.siteName ?? ""} ${ref.contentKind ?? ""} ${ref.tags.join(" ")}`;
  const tagsHay = ref.tags.join(" ");

  for (const token of trimmed.split(/\s+/)) {
    if (token.startsWith("#")) {
      const tagNeedle = token.slice(1);

      if (tagNeedle.length > 0 && !fuzzyTextMatches(tagNeedle, tagsHay)) {
        return false;
      }

      continue;
    }

    if (!fuzzyTextMatches(token, fullHay)) {
      return false;
    }
  }

  return true;
}

export function sortReferences(
  refs: readonly PublicReferenceItem[],
  sortMode: "recent" | "alpha",
): PublicReferenceItem[] {
  const copy = [...refs];

  if (sortMode === "alpha") {
    return copy.sort((a, b) => a.title.localeCompare(b.title));
  }

  return copy.sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
}

export function parseReferencesJson(raw: string): PublicReferenceItem[] {
  try {
    const decoded: unknown = JSON.parse(raw || "[]");

    if (!isUnknownJsonArray(decoded)) {
      return [];
    }

    const items: PublicReferenceItem[] = [];

    for (const entry of decoded) {
      if (!isJsonRecord(entry)) {
        return [];
      }

      const parsed = parsePublicReferenceItem(entry);

      if (parsed === null) {
        return [];
      }

      items.push(parsed);
    }

    return items;
  } catch {
    return [];
  }
}

function renderFaviconHtml(ref: PublicReferenceItem): string {
  const safeFavicon = ref.faviconUrl !== undefined ? safeMediaUrl(ref.faviconUrl) : null;

  if (safeFavicon !== null) {
    return `<img src="${escapeHtml(safeFavicon)}" alt="" loading="lazy" referrerpolicy="no-referrer" class="h-3.5 w-3.5 shrink-0 rounded-xs object-contain" />`;
  }

  return `<span class="inline-flex shrink-0 text-muted-foreground">${uiIconSvg("bookmark", "h-3 w-3")}</span>`;
}

function renderBadgeHtml(ref: PublicReferenceItem): string {
  const titleText = escapeHtml(ref.title);
  const safeUrl = ref.url !== undefined ? safeHref(ref.url) : null;
  const domain = extractDomain(safeUrl ?? undefined);
  const tooltip = escapeHtml(ref.description ?? ref.note ?? safeUrl ?? ref.title);

  const linkHtml =
    safeUrl !== null
      ? `<a href="${escapeHtml(safeUrl)}" target="_blank" rel="noreferrer" class="truncate text-xs font-medium text-foreground underline-offset-2 transition-colors hover:text-primary hover:underline">${titleText}</a>`
      : `<span class="truncate text-xs font-medium text-foreground">${titleText}</span>`;

  const domainHtml =
    domain.length > 0
      ? `<span class="hidden shrink-0 font-mono text-[10px] text-muted-foreground/80 sm:inline">${escapeHtml(domain)}</span>`
      : "";

  const copyBtn =
    safeUrl !== null
      ? `<button type="button" data-copy-url="${escapeHtml(safeUrl)}" title="Copy link" aria-label="Copy link for ${titleText}" class="inline-flex shrink-0 cursor-pointer items-center justify-center rounded p-0.5 text-muted-foreground/70 transition-colors hover:text-primary">${uiIconSvg("copy", "h-3 w-3")}</button>`
      : "";

  return `<div title="${tooltip}" class="inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-lg border border-border-subtle bg-surface px-2 py-1 transition-colors hover:border-primary/60">${renderFaviconHtml(ref)}${linkHtml}${domainHtml}${copyBtn}</div>`;
}

function renderRowHtml(ref: PublicReferenceItem): string {
  const titleText = escapeHtml(ref.title);
  const safeUrl = ref.url !== undefined ? safeHref(ref.url) : null;
  const domain = extractDomain(safeUrl ?? undefined);
  const siteLabel = escapeHtml(ref.siteName ?? domain);
  const summaryText = ref.description ?? ref.note ?? "";

  const linkHtml =
    safeUrl !== null
      ? `<a href="${escapeHtml(safeUrl)}" target="_blank" rel="noreferrer" class="min-w-0 truncate text-sm font-medium text-foreground underline-offset-2 transition-colors hover:text-primary hover:underline">${titleText}</a>`
      : `<span class="min-w-0 truncate text-sm font-medium text-foreground">${titleText}</span>`;

  const copyBtn =
    safeUrl !== null
      ? `<button type="button" data-copy-url="${escapeHtml(safeUrl)}" title="Copy link" aria-label="Copy link for ${titleText}" class="inline-flex shrink-0 cursor-pointer items-center justify-center rounded p-1 text-muted-foreground/75 transition-colors hover:text-primary">${uiIconSvg("copy", "h-3.5 w-3.5")}</button>`
      : "";

  const metaChips: string[] = [];

  for (const tag of ref.tags) {
    metaChips.push(
      `<button type="button" data-filter-tag="${escapeHtml(tag)}" class="cursor-pointer rounded-md border border-border-subtle bg-surface px-1.5 py-0.5 font-mono text-[10px] font-medium text-muted-foreground transition-colors hover:border-primary hover:text-primary">#${escapeHtml(tag)}</button>`,
    );
  }

  const sublineParts: string[] = [];

  if (summaryText.length > 0) {
    sublineParts.push(
      `<p class="line-clamp-1 min-w-0 flex-1 text-xs text-muted-foreground">${escapeHtml(summaryText)}</p>`,
    );
  }

  if (metaChips.length > 0) {
    sublineParts.push(`<div class="flex flex-wrap items-center gap-1">${metaChips.join("")}</div>`);
  }

  const sublineHtml =
    sublineParts.length > 0
      ? `<div class="mt-1 flex flex-wrap items-center justify-between gap-2 pl-5">${sublineParts.join("")}</div>`
      : "";

  return `<article class="py-2.5 transition-colors hover:bg-surface/35"><div class="flex items-center justify-between gap-3"><div class="flex min-w-0 flex-1 items-center gap-2">${renderFaviconHtml(ref)}${linkHtml}</div><div class="flex shrink-0 items-center gap-2">${siteLabel.length > 0 ? `<span class="hidden font-mono text-[11px] text-muted-foreground sm:inline">${siteLabel}</span>` : ""}${copyBtn}</div></div>${sublineHtml}</article>`;
}

function renderTreeNodeHtml(node: TreeNode, depth: number): string {
  const pills: string[] = [];

  for (const ref of node.references) {
    pills.push(renderBadgeHtml(ref));
  }

  const children: string[] = [];

  for (const child of node.children) {
    children.push(renderTreeNodeHtml(child, depth + 1));
  }

  const borderCls = depth > 0 ? "border-l border-border/60 pl-3" : "";
  const totalInBranch = countBranchItems(node);

  const refsBlock =
    pills.length > 0
      ? `<div class="mt-1.5 flex min-w-0 max-w-full flex-wrap gap-1.5">${pills.join("")}</div>`
      : "";

  const kidsBlock =
    children.length > 0 ? `<div class="mt-2 space-y-2.5">${children.join("")}</div>` : "";

  return `<details open class="min-w-0 max-w-full ${borderCls}"><summary class="flex cursor-pointer list-none items-center gap-2 py-0.5 text-sm font-bold text-foreground hover:text-primary"><span>${escapeHtml(node.name)}</span><span class="font-mono text-xs font-normal text-muted-foreground">(${String(totalInBranch)})</span><button type="button" data-filter-tag="${escapeHtml(node.rawTag)}" title="Filter by #${escapeHtml(node.rawTag)}" class="ml-1 cursor-pointer rounded px-1.5 py-0.5 font-mono text-[10px] font-normal text-muted-foreground hover:bg-surface hover:text-primary">#${escapeHtml(node.rawTag)}</button></summary>${refsBlock}${kidsBlock}</details>`;
}

function countBranchItems(node: TreeNode): number {
  let count = node.references.length;

  for (const child of node.children) {
    count += countBranchItems(child);
  }

  return count;
}

export function cleanupReferencesIsland(): void {
  if (activeReferencesController !== null) {
    activeReferencesController.abort();
    activeReferencesController = null;
  }
}

export function initReferencesIsland(): void {
  cleanupReferencesIsland();
  const root = queryHtml("[data-references-view]");

  if (root === null || root.dataset["wired"] === "true") {
    return;
  }

  const controller = new AbortController();
  activeReferencesController = controller;
  const { signal } = controller;

  root.dataset["wired"] = "true";
  signal.addEventListener(
    "abort",
    () => {
      delete root.dataset["wired"];
    },
    { once: true },
  );
  const dataEl = queryHtml("[data-references-json]", root);
  const references = dataEl !== null ? parseReferencesJson(dataEl.textContent ?? "") : [];

  let viewMode: "tree" | "rows" = "tree";

  try {
    if (window.localStorage.getItem(VIEW_PREF_KEY) === "rows") {
      viewMode = "rows";
    }
  } catch {
    viewMode = "tree";
  }

  let sortMode: "recent" | "alpha" = "recent";
  let query = "";
  let selectedTag = "all";
  let searchOpen = false;
  let lastColCount = 0;

  const container = queryHtml("[data-references-list]", root);
  const searchInput = root.querySelector("input[data-ref-search]");
  const searchToggle = queryHtml("[data-ref-search-toggle]", root);
  const searchPanel = queryHtml("[data-ref-search-panel]", root);
  const searchClear = queryHtml("[data-ref-search-clear]", root);
  const searchClose = queryHtml("[data-ref-search-close]", root);
  const searchDot = queryHtml("[data-ref-search-dot]", root);
  const sortBtn = queryHtml("[data-ref-sort]", root);
  const activeTagChip = queryHtml("[data-ref-active-tag]", root);
  const activeTagLabel = queryHtml("[data-ref-active-tag-label]", root);
  const viewBtns = queryAllHtml("[data-ref-view]", root);

  const syncSearchIndicators = (): void => {
    const hasQuery = query.trim().length > 0;
    const rawHasText = query.length > 0;

    if (searchDot !== null) {
      searchDot.classList.toggle("hidden", searchOpen || !hasQuery);
    }

    if (searchClear !== null) {
      searchClear.classList.toggle("hidden", !rawHasText);
      searchClear.classList.toggle("flex", rawHasText);
    }

    if (searchToggle !== null) {
      const highlighted = searchOpen || hasQuery;
      searchToggle.className = highlighted
        ? "btn btn-sm border-primary text-primary"
        : "btn btn-sm";
    }
  };

  const openSearch = (): void => {
    searchOpen = true;
    searchPanel?.classList.remove("hidden");
    searchToggle?.setAttribute("aria-expanded", "true");
    syncSearchIndicators();

    if (searchInput instanceof HTMLInputElement) {
      searchInput.focus();
    }
  };

  const closeSearch = (): void => {
    searchOpen = false;
    searchPanel?.classList.add("hidden");
    searchToggle?.setAttribute("aria-expanded", "false");
    syncSearchIndicators();
  };

  const syncToolbar = (): void => {
    for (const btn of viewBtns) {
      const selected = (btn.dataset["refView"] ?? "tree") === viewMode;
      btn.setAttribute("aria-pressed", selected ? "true" : "false");
      btn.className = selected
        ? "inline-flex cursor-pointer items-center gap-1.5 border-b-2 border-primary pb-1.5 text-sm font-bold text-primary transition-colors"
        : "inline-flex cursor-pointer items-center gap-1.5 pb-1.5 text-sm font-bold text-muted-foreground transition-colors hover:text-primary";
    }

    if (sortBtn !== null) {
      sortBtn.classList.toggle("hidden", viewMode !== "rows");
      sortBtn.textContent = sortMode === "recent" ? "Sort: Recent" : "Sort: A–Z";
    }

    if (activeTagChip !== null && activeTagLabel !== null) {
      const hasTag = selectedTag !== "all" && selectedTag.length > 0;
      activeTagChip.classList.toggle("hidden", !hasTag);
      activeTagChip.classList.toggle("inline-flex", hasTag);
      activeTagLabel.textContent = hasTag ? `#${selectedTag}` : "";
    }
  };

  const render = (): void => {
    syncToolbar();

    if (container === null) {
      return;
    }

    const filtered: PublicReferenceItem[] = [];

    for (const ref of references) {
      if (matchesReferenceQuery(ref, query, selectedTag)) {
        filtered.push(ref);
      }
    }

    if (filtered.length === 0) {
      container.innerHTML =
        '<p class="py-10 text-center text-sm text-muted-foreground">No references match your current filter.</p>';

      return;
    }

    if (viewMode === "tree") {
      const tree = buildReferenceTree(filtered);
      const blocks: string[] = [];

      const colCount = resolveReferencesColumnCount(
        currentViewportWidth(),
        mediaQueryMatches("(min-width: 768px)"),
        mediaQueryMatches("(min-width: 1024px)"),
        mediaQueryMatches("(min-width: 1536px)"),
      );

      lastColCount = colCount;

      if (tree.nodes.length > 0) {
        const columns = packMasonryColumns(tree.nodes, colCount, estimateTreeNodeWeight);

        if (columns.length <= 1) {
          const singleColNodes = columns[0] ?? [];
          const colHtml = singleColNodes.map((node) => renderTreeNodeHtml(node, 0)).join("");

          blocks.push(
            `<div data-references-masonry class="flex w-full flex-col gap-4">${colHtml}</div>`,
          );
        } else {
          const colDivs: string[] = [];

          for (const colNodes of columns) {
            const colNodesHtml = colNodes.map((node) => renderTreeNodeHtml(node, 0)).join("");
            colDivs.push(`<div class="flex min-w-0 flex-1 flex-col gap-4">${colNodesHtml}</div>`);
          }

          blocks.push(
            `<div data-references-masonry class="flex w-full items-start gap-5">${colDivs.join("")}</div>`,
          );
        }
      }

      if (tree.tagless.length > 0) {
        const pills: string[] = [];

        for (const ref of tree.tagless) {
          pills.push(renderBadgeHtml(ref));
        }

        const dividerCls = tree.nodes.length > 0 ? "border-t border-border/50 pt-3" : "";

        blocks.push(
          `<details open class="${dividerCls}"><summary class="flex cursor-pointer list-none items-center gap-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground hover:text-foreground"><span>Uncategorized</span><span class="font-mono font-normal">(${String(tree.tagless.length)})</span></summary><div class="mt-2 flex min-w-0 max-w-full flex-wrap gap-1.5">${pills.join("")}</div></details>`,
        );
      }

      container.innerHTML = `<div class="min-w-0 space-y-5">${blocks.join("")}</div>`;

      return;
    }

    const items = sortReferences(filtered, sortMode);
    const rows: string[] = [];

    for (const ref of items) {
      rows.push(renderRowHtml(ref));
    }

    container.innerHTML = `<div class="divide-y divide-border-subtle/70">${rows.join("")}</div>`;
  };

  for (const btn of viewBtns) {
    btn.addEventListener("click", () => {
      const mode = btn.dataset["refView"] === "rows" ? "rows" : "tree";
      viewMode = mode;

      try {
        window.localStorage.setItem(VIEW_PREF_KEY, viewMode);
      } catch {
        // Ignore storage error.
      }

      render();
    });
  }

  sortBtn?.addEventListener("click", () => {
    sortMode = sortMode === "recent" ? "alpha" : "recent";
    render();
  });

  activeTagChip?.addEventListener("click", () => {
    selectedTag = "all";
    render();
  });

  searchToggle?.addEventListener("click", () => {
    if (searchOpen) {
      closeSearch();
    } else {
      openSearch();
    }
  });

  searchClose?.addEventListener("click", () => {
    closeSearch();
  });

  searchClear?.addEventListener("click", () => {
    query = "";

    if (searchInput instanceof HTMLInputElement) {
      searchInput.value = "";
      searchInput.focus();
    }

    syncSearchIndicators();
    render();
  });

  if (searchInput instanceof HTMLInputElement) {
    searchInput.addEventListener("input", () => {
      query = searchInput.value;
      syncSearchIndicators();
      render();
    });
  }

  const onKeyDown = (event: KeyboardEvent): void => {
    if (!root.isConnected || signal.aborted) {
      return;
    }

    const hasModifier = event.metaKey || event.ctrlKey || event.altKey;

    if (isSearchShortcutKey(event.key, hasModifier, isEditableTarget(event.target))) {
      event.preventDefault();
      openSearch();

      return;
    }

    if (event.key === "Escape") {
      if (searchOpen) {
        closeSearch();
      } else if (selectedTag !== "all") {
        selectedTag = "all";
        render();
      }
    }
  };

  window.addEventListener("keydown", onKeyDown, { signal });

  const onResize = (): void => {
    if (!root.isConnected || signal.aborted) {
      return;
    }

    if (viewMode !== "tree") {
      return;
    }

    const nextCols = resolveReferencesColumnCount(
      currentViewportWidth(),
      mediaQueryMatches("(min-width: 768px)"),
      mediaQueryMatches("(min-width: 1024px)"),
      mediaQueryMatches("(min-width: 1536px)"),
    );

    if (nextCols !== lastColCount) {
      render();
    }
  };

  window.addEventListener("resize", onResize, { signal });
  window.addEventListener("orientationchange", onResize, { signal });

  root.addEventListener(
    "click",
    (e) => {
      const target = e.target;

      if (!(target instanceof Element)) {
        return;
      }

      const tagBtn = target.closest("[data-filter-tag]");

      if (tagBtn instanceof HTMLElement) {
        e.preventDefault();
        e.stopPropagation();
        const clickedTag = tagBtn.dataset["filterTag"] ?? "";
        selectedTag = selectedTag === clickedTag ? "all" : clickedTag;
        render();

        return;
      }

      const copyBtn = target.closest("[data-copy-url]");

      if (copyBtn instanceof HTMLElement) {
        const url = copyBtn.dataset["copyUrl"] ?? "";

        if (url.length > 0 && navigator.clipboard !== undefined) {
          void navigator.clipboard.writeText(url).then(() => {
            if (!copyBtn.isConnected || signal.aborted) {
              return;
            }

            copyBtn.innerHTML = uiIconSvg("check", "h-3 w-3 text-success");

            const timerId = window.setTimeout(() => {
              if (copyBtn.isConnected && !signal.aborted) {
                copyBtn.innerHTML = uiIconSvg("copy", "h-3 w-3");
              }
            }, 1200);

            signal.addEventListener("abort", () => window.clearTimeout(timerId), { once: true });
          });
        }
      }
    },
    { signal },
  );

  syncSearchIndicators();
  render();
}
