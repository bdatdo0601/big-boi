import { z } from "zod";

import { escapeHtml, queryAllHtml, queryHtml } from "./dom.js";
import { uiIconSvg } from "./icons.js";
import { fuzzyTextMatches } from "./media.js";

const TREE_PREF_KEY = "bigboi:referenceTreeView";
const OVERRIDES_KEY = "bigboi:referenceTagOverrides";

const PublicReferenceItemSchema = z.object({
  id: z.string(),
  url: z.string().optional(),
  title: z.string(),
  description: z.string().optional(),
  note: z.string().optional(),
  tags: z.array(z.string()).default([]),
  category: z.string().optional(),
  source: z.string(),
  visibility: z.string(),
  createdAt: z.string(),
  updatedAt: z.string(),
});

export type PublicReferenceItem = z.infer<typeof PublicReferenceItemSchema>;

interface TreeNode {
  readonly key: string;
  readonly name: string;
  readonly rawTag: string;
  readonly references: PublicReferenceItem[];
  readonly children: TreeNode[];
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

    if (cleanTags.length === 0) {
      tagless.push(ref);
      continue;
    }

    for (const tag of cleanTags) {
      const parts: string[] = [];

      for (const rawPart of tag.split(".")) {
        const p = rawPart.trim();

        if (p.length > 0) {
          parts.push(p);
        }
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
      }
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

function readLocalOverrides(): Record<string, string[]> {
  try {
    const raw = window.localStorage.getItem(OVERRIDES_KEY);

    if (raw === null) {
      return {};
    }

    const parsed = z.record(z.string(), z.array(z.string())).safeParse(JSON.parse(raw));

    return parsed.success ? parsed.data : {};
  } catch {
    return {};
  }
}

function parseReferencesJson(raw: string): PublicReferenceItem[] {
  try {
    const decoded: unknown = JSON.parse(raw || "[]");
    const parsed = z.array(PublicReferenceItemSchema).safeParse(decoded);

    return parsed.success ? parsed.data : [];
  } catch {
    return [];
  }
}

function renderPillHtml(
  ref: PublicReferenceItem,
  sourceTag: string,
  draggable: boolean,
  showTags: boolean,
): string {
  const titleText = escapeHtml(ref.title);
  const tooltip = escapeHtml(ref.description ?? ref.note ?? ref.url ?? ref.title);

  const linkHtml =
    ref.url !== undefined && ref.url.length > 0
      ? `<a href="${escapeHtml(ref.url)}" target="_blank" rel="noreferrer" draggable="false" class="block truncate text-sm font-semibold text-secondary-foreground underline hover:opacity-90">${titleText}</a>`
      : `<span class="block truncate text-sm font-semibold">${titleText}</span>`;

  const copyBtn =
    ref.url !== undefined && ref.url.length > 0
      ? `<button type="button" data-copy-url="${escapeHtml(ref.url)}" title="Copy link" aria-label="Copy link for ${titleText}" class="inline-flex shrink-0 cursor-pointer items-center justify-center rounded p-1 text-secondary-foreground/80 transition-colors hover:bg-primary hover:text-primary-foreground">${uiIconSvg("copy", "h-3.5 w-3.5")}</button>`
      : "";

  const grip = draggable
    ? `<span title="Drag to retag" aria-label="Drag to retag" class="inline-flex shrink-0 cursor-move items-center opacity-70">${uiIconSvg("grip", "h-3.5 w-3.5")}</span>`
    : "";

  let tagsHtml = "";

  if (showTags && ref.tags.length > 0) {
    const spans: string[] = [];

    for (const tag of ref.tags) {
      spans.push(
        `<span class="rounded-xl bg-muted px-2 py-0.5 text-[11px] font-medium italic text-muted-foreground">${escapeHtml(tag)}</span>`,
      );
    }

    tagsHtml = `<div class="mt-1 flex flex-wrap gap-1">${spans.join("")}</div>`;
  }

  return `<div draggable="${draggable ? "true" : "false"}" data-ref-pill="${escapeHtml(ref.id)}" data-source-tag="${escapeHtml(sourceTag)}" title="${tooltip}" class="inline-flex min-w-0 max-w-full items-center gap-1.5 overflow-hidden rounded-2xl bg-secondary px-3 py-1.5 text-left text-secondary-foreground shadow-md transition-all">${grip}${copyBtn}<div class="min-w-0 flex-1 overflow-hidden">${linkHtml}${tagsHtml}</div></div>`;
}

function renderTreeNodeHtml(node: TreeNode, depth: number): string {
  const pills: string[] = [];

  for (const ref of node.references) {
    pills.push(renderPillHtml(ref, node.rawTag, true, false));
  }

  const children: string[] = [];

  for (const child of node.children) {
    children.push(renderTreeNodeHtml(child, depth + 1));
  }

  const borderCls = depth > 0 ? "border-l-2 border-border pl-4" : "";

  const refsBlock =
    pills.length > 0
      ? `<div class="mb-4 flex min-w-0 max-w-full flex-wrap gap-2.5">${pills.join("")}</div>`
      : "";

  const kidsBlock =
    children.length > 0
      ? `<div class="mt-2 flex min-w-0 max-w-full flex-wrap items-start gap-6">${children.join("")}</div>`
      : "";

  return `<div data-drop-tag="${escapeHtml(node.rawTag)}" class="min-w-0 max-w-full rounded-lg py-1 transition-colors ${borderCls}"><div class="mb-2 flex items-center gap-2"><span class="rounded-lg bg-popover px-2.5 py-1 text-sm font-bold text-foreground shadow-sm">${escapeHtml(node.name)}</span><span class="text-xs text-muted-foreground">(${String(node.references.length)})</span></div>${refsBlock}${kidsBlock}</div>`;
}

export function initReferencesIsland(): void {
  const root = queryHtml("[data-references-view]");

  if (root === null || root.dataset["wired"] === "true") {
    return;
  }

  root.dataset["wired"] = "true";
  const dataEl = queryHtml("[data-references-json]", root);
  let references: PublicReferenceItem[] = [];

  if (dataEl !== null) {
    const rawRefs = parseReferencesJson(dataEl.textContent ?? "");
    const overrides = readLocalOverrides();

    references = rawRefs.map((r) =>
      overrides[r.id] !== undefined ? { ...r, tags: overrides[r.id] ?? r.tags } : r,
    );
  }

  let activeTab = "tags";
  let treeView = true;

  try {
    treeView = window.localStorage.getItem(TREE_PREF_KEY) !== "false";
  } catch {
    treeView = true;
  }

  let query = "";
  let selectedTag = "all";
  let dragPayload: { refId: string; sourceTag: string } | null = null;

  const container = queryHtml("[data-references-list]", root);
  const dropRemove = queryHtml("[data-drop-remove]", root);
  const statusEl = queryHtml("[data-ref-status]", root);
  const searchInput = root.querySelector("input[data-ref-search]");
  const tagSelect = root.querySelector("select[data-ref-tag]");
  const treeToggle = queryHtml("[data-toggle-tree]", root);

  const render = (): void => {
    if (container === null) {
      return;
    }

    const q = query.trim();
    const filtered: PublicReferenceItem[] = [];

    for (const ref of references) {
      if (selectedTag !== "all" && !ref.tags.includes(selectedTag)) {
        continue;
      }

      if (q.length > 0) {
        const hay = `${ref.title} ${ref.description ?? ""} ${ref.note ?? ""} ${ref.tags.join(" ")}`;

        if (!fuzzyTextMatches(q, hay)) {
          continue;
        }
      }

      filtered.push(ref);
    }

    if (treeToggle !== null) {
      treeToggle.innerHTML = `${uiIconSvg(treeView ? "tree" : "list", "h-3.5 w-3.5 shrink-0")}<span>${treeView ? "Tree View" : "Flat View"}</span>`;
      treeToggle.setAttribute("aria-pressed", treeView ? "true" : "false");
      treeToggle.classList.toggle("hidden", activeTab !== "tags");
    }

    if (filtered.length === 0) {
      container.innerHTML =
        '<p class="py-8 text-center text-sm text-muted-foreground">No references match your current filters.</p>';

      return;
    }

    if (activeTab === "tags" && treeView) {
      const tree = buildReferenceTree(filtered);
      const blocks: string[] = [];

      if (tree.tagless.length > 0) {
        const pills: string[] = [];

        for (const ref of tree.tagless) {
          pills.push(renderPillHtml(ref, "", true, false));
        }

        blocks.push(
          `<div data-drop-tag="" class="min-w-0 max-w-full rounded-lg border-l-2 border-border pl-4"><div class="mb-2 flex items-center gap-2"><span class="rounded-lg bg-popover px-2.5 py-1 text-sm font-bold text-foreground shadow-sm">Tagless</span><span class="text-xs text-muted-foreground">(${String(tree.tagless.length)})</span></div><div class="flex min-w-0 max-w-full flex-wrap gap-2.5">${pills.join("")}</div></div>`,
        );
      }

      const nodesHtml: string[] = [];

      for (const node of tree.nodes) {
        nodesHtml.push(renderTreeNodeHtml(node, 0));
      }

      blocks.push(
        `<div class="flex min-w-0 max-w-full flex-wrap items-start gap-8">${nodesHtml.join("")}</div>`,
      );
      container.innerHTML = `<div class="min-w-0 space-y-8 overflow-hidden">${blocks.join("")}</div>`;
    } else {
      const items =
        activeTab === "recent"
          ? [...filtered].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))
          : filtered;

      const pills: string[] = [];

      for (const ref of items) {
        pills.push(renderPillHtml(ref, "flat", false, true));
      }

      container.innerHTML = `<div class="flex min-w-0 flex-wrap items-start gap-2.5 overflow-hidden">${pills.join("")}</div>`;
    }
  };

  for (const tabBtn of queryAllHtml("[data-ref-tab]", root)) {
    tabBtn.addEventListener("click", () => {
      activeTab = tabBtn.dataset["refTab"] ?? "tags";

      for (const btn of queryAllHtml("[data-ref-tab]", root)) {
        const selected = btn === tabBtn;
        btn.className = `cursor-pointer pb-1.5 text-sm font-black transition-colors ${
          selected
            ? "border-b-2 border-primary text-primary"
            : "text-muted-foreground hover:text-primary"
        }`;
      }

      render();
    });
  }

  treeToggle?.addEventListener("click", () => {
    treeView = !treeView;

    try {
      window.localStorage.setItem(TREE_PREF_KEY, JSON.stringify(treeView));
    } catch {
      // Ignore storage error.
    }

    render();
  });

  if (searchInput instanceof HTMLInputElement) {
    searchInput.addEventListener("input", () => {
      query = searchInput.value;
      render();
    });
  }

  if (tagSelect instanceof HTMLSelectElement) {
    tagSelect.addEventListener("change", () => {
      selectedTag = tagSelect.value;
      render();
    });
  }

  const updateTags = (refId: string, targetTag: string, sourceTag: string): void => {
    const idx = references.findIndex((r) => r.id === refId);

    if (idx < 0) {
      return;
    }

    const current = references[idx];

    if (current === undefined || sourceTag === targetTag) {
      return;
    }

    const nextTags = current.tags.filter((t) => t !== sourceTag);

    if (targetTag.length > 0 && !nextTags.includes(targetTag)) {
      nextTags.push(targetTag);
    }

    references[idx] = { ...current, tags: nextTags };

    try {
      const overrides = readLocalOverrides();
      overrides[refId] = nextTags;
      window.localStorage.setItem(OVERRIDES_KEY, JSON.stringify(overrides));
    } catch {
      // Ignore storage error.
    }

    if (statusEl !== null) {
      statusEl.textContent =
        targetTag.length > 0
          ? `Moved "${current.title}" → #${targetTag}`
          : `Removed tag from "${current.title}"`;
      statusEl.classList.remove("hidden");
    }

    fetch(`https://bigboi.fleet.datbdo.com/api/references/${encodeURIComponent(refId)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ tags: nextTags }),
    }).catch((error: Error) => {
      console.debug("Reference mesh tag sync skipped", error.message);
    });

    render();
  };

  root.addEventListener("click", (e) => {
    const target = e.target;

    if (!(target instanceof Element)) {
      return;
    }

    const copyBtn = target.closest("[data-copy-url]");

    if (copyBtn instanceof HTMLElement) {
      const url = copyBtn.dataset["copyUrl"] ?? "";

      if (url.length > 0 && navigator.clipboard !== undefined) {
        void navigator.clipboard.writeText(url).then(() => {
          copyBtn.innerHTML = uiIconSvg("check", "h-3.5 w-3.5 text-success");
          window.setTimeout(() => {
            copyBtn.innerHTML = uiIconSvg("copy", "h-3.5 w-3.5");
          }, 1200);
        });
      }
    }
  });

  root.addEventListener("dragstart", (e) => {
    const target = e.target;

    if (!(target instanceof HTMLElement)) {
      return;
    }

    const pill = target.closest("[data-ref-pill]");

    if (pill instanceof HTMLElement) {
      dragPayload = {
        refId: pill.dataset["refPill"] ?? "",
        sourceTag: pill.dataset["sourceTag"] ?? "",
      };
      dropRemove?.classList.remove("hidden");
    }
  });

  root.addEventListener("dragend", () => {
    dragPayload = null;
    dropRemove?.classList.add("hidden");
  });

  root.addEventListener("dragover", (e) => {
    const target = e.target;

    if (
      target instanceof Element &&
      (target.closest("[data-drop-tag]") !== null || target.closest("[data-drop-remove]") !== null)
    ) {
      e.preventDefault();
    }
  });

  root.addEventListener("drop", (e) => {
    const target = e.target;

    if (!(target instanceof Element) || dragPayload === null) {
      return;
    }

    const payload = dragPayload;
    dragPayload = null;
    dropRemove?.classList.add("hidden");

    if (target.closest("[data-drop-remove]") !== null) {
      e.preventDefault();
      updateTags(payload.refId, "", payload.sourceTag);

      return;
    }

    const dropNode = target.closest("[data-drop-tag]");

    if (dropNode instanceof HTMLElement) {
      e.preventDefault();
      updateTags(payload.refId, dropNode.dataset["dropTag"] ?? "", payload.sourceTag);
    }
  });

  render();
}
