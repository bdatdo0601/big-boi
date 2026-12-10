import { PublicReferenceSchema, type PublicReference } from "@big-boi/schema";
import { Check, Copy, FolderTree, GripVertical, List, Search, Trash2 } from "lucide-react";
import { useEffect, useState } from "react";
import { z } from "zod";

import { subscribeAppSyncEvents } from "../lib/appsync-events.js";

export interface LiveReferencesViewProps {
  readonly initialReferences: readonly PublicReference[];
  readonly realtimeDns?: string;
  readonly httpDns?: string;
  readonly apiKey?: string;
}

type RefTab = "tags" | "recent" | "all";

interface DragPayload {
  readonly refId: string;
  readonly sourceTag: string;
}

interface TreeNode {
  readonly key: string;
  readonly name: string;
  readonly rawTag: string;
  readonly references: PublicReference[];
  readonly children: TreeNode[];
}

const TREE_PREF_KEY = "bigboi:referenceTreeView";
const OVERRIDES_KEY = "bigboi:referenceTagOverrides";

function formatSegmentName(segment: string): string {
  const cleaned = segment.replace(/[-_]+/g, " ").trim();

  if (cleaned.length === 0) {
    return segment;
  }

  return cleaned
    .split(/\s+/)
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
    .join(" ");
}

interface ReferenceTreeResult {
  readonly tagless: PublicReference[];
  readonly nodes: TreeNode[];
}

function buildReferenceTree(refs: readonly PublicReference[]): ReferenceTreeResult {
  interface MutableTreeNode {
    key: string;
    name: string;
    rawTag: string;
    references: PublicReference[];
    children: Map<string, MutableTreeNode>;
  }

  const rootChildren = new Map<string, MutableTreeNode>();
  const tagless: PublicReference[] = [];

  for (const ref of refs) {
    const cleanTags = ref.tags.map((t) => t.trim()).filter((t) => t.length > 0);

    if (cleanTags.length === 0) {
      tagless.push(ref);
      continue;
    }

    for (const tag of cleanTags) {
      const parts = tag
        .split(".")
        .map((p) => p.trim())
        .filter((p) => p.length > 0);

      let cursorMap = rootChildren;
      let currentNode: MutableTreeNode | undefined;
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

  function freeze(node: MutableTreeNode): TreeNode {
    return {
      key: node.key,
      name: node.name,
      rawTag: node.rawTag,
      references: node.references,
      children: Array.from(node.children.values())
        .sort((a, b) => a.name.localeCompare(b.name))
        .map(freeze),
    };
  }

  const nodes = Array.from(rootChildren.values())
    .sort((a, b) => a.name.localeCompare(b.name))
    .map(freeze);

  return { tagless, nodes };
}

function readLocalTagOverrides(): Record<string, string[]> {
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

function applyOverrides(
  refs: readonly PublicReference[],
  overrides: Record<string, readonly string[]>,
): PublicReference[] {
  return refs.map((ref) => {
    const nextTags = overrides[ref.id];

    return nextTags !== undefined ? { ...ref, tags: [...nextTags] } : ref;
  });
}

async function copyUrlToClipboard(url: string): Promise<void> {
  if (navigator.clipboard !== undefined) {
    await navigator.clipboard.writeText(url);

    return;
  }

  const textarea = document.createElement("textarea");
  textarea.value = url;
  textarea.style.position = "fixed";
  textarea.style.opacity = "0";
  document.body.appendChild(textarea);
  textarea.select();
  document.execCommand("copy");
  document.body.removeChild(textarea);
}

export function LiveReferencesView(props: LiveReferencesViewProps) {
  const [references, setReferences] = useState<PublicReference[]>([...props.initialReferences]);
  const [activeTab, setActiveTab] = useState<RefTab>("tags");
  const [treeView, setTreeView] = useState(true);
  const [query, setQuery] = useState("");
  const [selectedTag, setSelectedTag] = useState("all");
  const [dragging, setDragging] = useState<DragPayload | null>(null);
  const [dragOverTarget, setDragOverTarget] = useState<string | null>(null);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [statusNote, setStatusNote] = useState<string | null>(null);

  useEffect(() => {
    try {
      const savedTree = window.localStorage.getItem(TREE_PREF_KEY);

      if (savedTree !== null) {
        setTreeView(savedTree !== "false");
      }
    } catch {
      // Ignore storage failures
    }

    const overrides = readLocalTagOverrides();
    setReferences((prev) => applyOverrides(prev, overrides));

    fetch("/data/references.json")
      .then(async (res) => {
        if (!res.ok) {
          return;
        }

        const parsed = z.array(PublicReferenceSchema).safeParse(await res.json());

        if (parsed.success) {
          setReferences(applyOverrides(parsed.data, readLocalTagOverrides()));
        }
      })
      .catch((error: Error) => {
        console.debug("Using pre-rendered references snapshot", error.message);
      });

    return subscribeAppSyncEvents(
      {
        realtimeDns: props.realtimeDns ?? "",
        httpDns: props.httpDns ?? "",
        apiKey: props.apiKey ?? "",
        channel: "/public/references",
      },
      (msg) => {
        if (msg.kind === "public.reference") {
          setReferences((prev) => [
            msg.reference,
            ...prev.filter((item) => item.id !== msg.reference.id),
          ]);
        }
      },
    );
  }, [props.realtimeDns, props.httpDns, props.apiKey]);

  function toggleTreeView(): void {
    const next = !treeView;
    setTreeView(next);

    try {
      window.localStorage.setItem(TREE_PREF_KEY, JSON.stringify(next));
    } catch {
      // Ignore storage errors
    }
  }

  function showTransientStatus(text: string): void {
    setStatusNote(text);
    window.setTimeout(() => {
      setStatusNote((prev) => (prev === text ? null : prev));
    }, 2600);
  }

  function updateReferenceTags(refId: string, nextTags: string[], toastLabel: string): void {
    const trimmed = nextTags.flatMap((t) => {
      const value = t.trim();

      return value.length > 0 ? [value] : [];
    });

    const deduped = Array.from(new Set(trimmed));

    setReferences((prev) =>
      prev.map((item) => (item.id === refId ? { ...item, tags: deduped } : item)),
    );

    try {
      const overrides = readLocalTagOverrides();
      overrides[refId] = deduped;
      window.localStorage.setItem(OVERRIDES_KEY, JSON.stringify(overrides));
    } catch {
      // Ignore storage errors
    }

    showTransientStatus(toastLabel);

    fetch(`https://bigboi.fleet.datbdo.com/api/references/${encodeURIComponent(refId)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ tags: deduped }),
    }).catch((error: Error) => {
      console.debug("Saved reference tag update locally (mesh sync skipped):", error.message);
    });
  }

  function handleDropOnTag(targetTag: string, e: React.DragEvent<HTMLDivElement>): void {
    e.preventDefault();
    e.stopPropagation();
    setDragOverTarget(null);

    const payload = dragging;
    setDragging(null);

    if (payload === null || payload.sourceTag === targetTag) {
      return;
    }

    const ref = references.find((item) => item.id === payload.refId);

    if (ref === undefined) {
      return;
    }

    const filteredTags = ref.tags.filter((t) => t !== payload.sourceTag);
    const nextTags = targetTag.length > 0 ? [...filteredTags, targetTag] : filteredTags;

    updateReferenceTags(
      ref.id,
      nextTags,
      targetTag.length > 0
        ? `Moved "${ref.title}" → #${targetTag}`
        : `Removed tag from "${ref.title}"`,
    );
  }

  const tags = Array.from(new Set(references.flatMap((r) => r.tags))).sort((a, b) =>
    a.localeCompare(b),
  );

  const q = query.trim().toLowerCase();

  const filtered = references.filter((ref) => {
    const tagMatch = selectedTag === "all" || ref.tags.includes(selectedTag);

    if (!tagMatch) {
      return false;
    }

    if (q.length === 0) {
      return true;
    }

    const haystack =
      `${ref.title} ${ref.description ?? ""} ${ref.note ?? ""} ${ref.tags.join(" ")}`.toLowerCase();

    return haystack.includes(q);
  });

  const sortedRecent = [...filtered].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
  const treeData = buildReferenceTree(filtered);

  const tabs: ReadonlyArray<{ readonly id: RefTab; readonly label: string }> = [
    { id: "tags", label: "Tag Based" },
    { id: "recent", label: "Recently Updated" },
    { id: "all", label: `All (${String(filtered.length)})` },
  ];

  function renderReferencePill(ref: PublicReference, sourceTag: string, showTagsInPill: boolean) {
    const isDragged = dragging?.refId === ref.id && dragging.sourceTag === sourceTag;
    const isCopied = copiedId === `${ref.id}:${sourceTag}`;

    return (
      <div
        key={`${ref.id}-${sourceTag}`}
        draggable={activeTab === "tags" && treeView}
        onDragStart={(e) => {
          setDragging({ refId: ref.id, sourceTag });
          e.dataTransfer.effectAllowed = "move";
          e.dataTransfer.setData("text/plain", ref.id);
        }}
        onDragEnd={() => {
          setDragging(null);
          setDragOverTarget(null);
        }}
        title={ref.description ?? ref.note ?? ref.url ?? ref.title}
        className={`inline-flex min-w-0 max-w-full items-center gap-2 overflow-hidden rounded-2xl bg-secondary px-3 py-2 text-left text-secondary-foreground shadow-lg transition-all ${
          isDragged ? "opacity-45 ring-2 ring-primary" : "opacity-100"
        }`}
      >
        {activeTab === "tags" && treeView && (
          <GripVertical
            aria-label="Drag to retag"
            className="h-4 w-4 shrink-0 cursor-move opacity-75"
          />
        )}

        {ref.url !== undefined && (
          <button
            type="button"
            onClick={() => {
              if (ref.url !== undefined) {
                void copyUrlToClipboard(ref.url).then(() => {
                  const copyKey = `${ref.id}:${sourceTag}`;
                  setCopiedId(copyKey);
                  window.setTimeout(() => {
                    setCopiedId((prev) => (prev === copyKey ? null : prev));
                  }, 1500);
                });
              }
            }}
            aria-label={`Copy link for ${ref.title}`}
            className="shrink-0 cursor-pointer rounded p-1 transition-colors hover:bg-primary hover:text-primary-foreground"
          >
            {isCopied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
          </button>
        )}

        <div className="min-w-0 flex-1">
          {ref.url !== undefined ? (
            <a
              href={ref.url}
              target="_blank"
              rel="noreferrer"
              draggable={false}
              className="block truncate text-sm font-semibold text-secondary-foreground underline hover:opacity-90"
            >
              {ref.title}
            </a>
          ) : (
            <span className="block truncate text-sm font-semibold">{ref.title}</span>
          )}

          {showTagsInPill && ref.tags.length > 0 && (
            <div className="mt-1 flex flex-wrap gap-1">
              {ref.tags.map((tag) => (
                <span
                  key={tag}
                  className="rounded-xl bg-muted px-2 py-0.5 text-[11px] font-medium italic text-muted-foreground"
                >
                  {tag}
                </span>
              ))}
            </div>
          )}
        </div>
      </div>
    );
  }

  function renderTreeNode(node: TreeNode, depth: number) {
    const isOver = dragOverTarget === `tag:${node.rawTag}`;

    return (
      <div
        key={node.rawTag}
        onDragOver={(e) => {
          e.preventDefault();
          e.stopPropagation();
          setDragOverTarget(`tag:${node.rawTag}`);
        }}
        onDragLeave={(e) => {
          e.stopPropagation();
          setDragOverTarget((prev) => (prev === `tag:${node.rawTag}` ? null : prev));
        }}
        onDrop={(e) => handleDropOnTag(node.rawTag, e)}
        className={`min-w-0 max-w-full rounded-lg py-1 transition-colors ${
          depth > 0 ? "border-l-2 pl-4" : ""
        } ${isOver ? "border-primary bg-popover/40 ring-1 ring-primary" : "border-border"}`}
      >
        <div className="mb-2 flex items-center gap-2">
          <span className="rounded-lg bg-popover px-2.5 py-1 text-sm font-bold text-input shadow-sm">
            {node.name}
          </span>
          <span className="text-xs text-muted-foreground">({String(node.references.length)})</span>
        </div>

        {node.references.length > 0 && (
          <div className="mb-4 flex min-w-0 max-w-full flex-wrap gap-2.5">
            {node.references.map((ref) => renderReferencePill(ref, node.rawTag, false))}
          </div>
        )}

        {node.children.length > 0 && (
          <div className="mt-2 flex min-w-0 max-w-full flex-wrap items-start gap-6">
            {node.children.map((child) => renderTreeNode(child, depth + 1))}
          </div>
        )}
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <div className="rounded-lg bg-muted p-4 shadow-lg">
        <div className="flex flex-wrap items-center justify-between gap-4 border-b border-border pb-3">
          <div className="flex flex-wrap gap-8">
            {tabs.map((tab) => (
              <button
                key={tab.id}
                type="button"
                onClick={() => setActiveTab(tab.id)}
                className={`cursor-pointer pb-2 text-sm font-black transition-colors ${
                  activeTab === tab.id
                    ? "border-b-2 border-primary text-primary"
                    : "text-muted-foreground hover:text-primary"
                }`}
              >
                {tab.label}
              </button>
            ))}
          </div>

          {activeTab === "tags" && (
            <button
              type="button"
              onClick={toggleTreeView}
              className="inline-flex cursor-pointer items-center gap-2 rounded-xl bg-secondary px-3 py-1.5 text-xs font-semibold text-secondary-foreground shadow-md transition-colors hover:bg-primary hover:text-primary-foreground"
            >
              {treeView ? <FolderTree className="h-3.5 w-3.5" /> : <List className="h-3.5 w-3.5" />}
              <span>{treeView ? "Tree View: ON" : "Tree View: OFF"}</span>
            </button>
          )}
        </div>

        <div className="mt-3 flex flex-col gap-2 sm:flex-row">
          <div className="relative flex-1">
            <Search className="absolute top-2.5 left-3 h-4 w-4 text-muted-foreground" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Filter references..."
              className="w-full rounded-lg border border-border bg-popover py-2 pr-3 pl-9 text-sm text-popover-foreground placeholder:text-muted-foreground"
            />
          </div>
          <select
            value={selectedTag}
            onChange={(e) => setSelectedTag(e.target.value)}
            className="rounded-lg border border-border bg-popover px-3 py-2 text-sm text-popover-foreground"
          >
            <option value="all">All tags</option>
            {tags.map((tag) => (
              <option key={tag} value={tag}>
                {tag}
              </option>
            ))}
          </select>
        </div>
      </div>

      {dragging !== null && activeTab === "tags" && treeView && (
        <div
          onDragOver={(e) => {
            e.preventDefault();
            setDragOverTarget("remove");
          }}
          onDragLeave={() => setDragOverTarget((prev) => (prev === "remove" ? null : prev))}
          onDrop={(e) => handleDropOnTag("", e)}
          className={`flex h-12 items-center justify-center gap-2 rounded-lg border-2 border-dashed text-sm font-bold transition-colors ${
            dragOverTarget === "remove"
              ? "border-destructive bg-destructive/20 text-destructive"
              : "border-destructive/60 bg-destructive/5 text-destructive/80"
          }`}
        >
          <Trash2 className="h-4 w-4" />
          Drop here to remove tag ({dragging.sourceTag || "Tagless"})
        </div>
      )}

      {statusNote !== null && (
        <div className="rounded-lg border border-border bg-popover px-4 py-2 text-xs font-semibold text-popover-foreground shadow-sm">
          {statusNote}
        </div>
      )}

      {activeTab === "tags" && treeView ? (
        <div className="min-w-0 space-y-8 overflow-hidden rounded-lg bg-card p-6 shadow-xl">
          {treeData.tagless.length > 0 && (
            <div
              onDragOver={(e) => {
                e.preventDefault();
                setDragOverTarget("tagless");
              }}
              onDragLeave={() => setDragOverTarget((prev) => (prev === "tagless" ? null : prev))}
              onDrop={(e) => handleDropOnTag("", e)}
              className={`min-w-0 max-w-full rounded-lg border-l-2 border-border pl-4 ${
                dragOverTarget === "tagless" ? "bg-popover/40 ring-1 ring-primary" : ""
              }`}
            >
              <div className="mb-2 flex items-center gap-2">
                <span className="rounded-lg bg-popover px-2.5 py-1 text-sm font-bold text-input shadow-sm">
                  Tagless
                </span>
                <span className="text-xs text-muted-foreground">
                  ({String(treeData.tagless.length)})
                </span>
              </div>
              <div className="flex min-w-0 max-w-full flex-wrap gap-2.5">
                {treeData.tagless.map((ref) => renderReferencePill(ref, "", false))}
              </div>
            </div>
          )}

          <div className="flex min-w-0 max-w-full flex-wrap items-start gap-8">
            {treeData.nodes.map((node) => renderTreeNode(node, 0))}
          </div>
        </div>
      ) : (
        <div className="flex min-w-0 flex-wrap items-start gap-3 overflow-hidden rounded-lg bg-card p-6 shadow-xl">
          {(activeTab === "recent" ? sortedRecent : filtered).map((ref) =>
            renderReferencePill(ref, "flat", true),
          )}
        </div>
      )}
    </div>
  );
}
