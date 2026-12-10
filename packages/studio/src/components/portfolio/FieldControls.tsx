import {
  ArrowDown,
  ArrowUp,
  ChevronDown,
  ChevronRight,
  Eye,
  EyeOff,
  FileText,
  Image as ImageIcon,
  Link2,
  Lock,
  Plus,
  Trash2,
  X,
} from "lucide-react";
import { useState, type ReactNode } from "react";

import { artifactFileUrl } from "../../api/client.js";
import type { Artifact } from "../../api/schema.js";
import {
  generateEntryId,
  moveItem,
  removeItem,
  replaceItem,
  toPortfolioArtifact,
  type EvidenceItem,
} from "../../portfolio/model.js";

export const INPUT_CLASS =
  "w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground placeholder:text-muted-foreground/70 focus:border-primary focus:outline-none";

export const TEXTAREA_CLASS =
  "w-full rounded border border-border bg-popover p-2.5 text-xs leading-relaxed text-popover-foreground placeholder:text-muted-foreground/70 focus:border-primary focus:outline-none";

export interface FieldShellProps {
  readonly label: string;
  readonly required?: boolean;
  readonly privatePii?: boolean;
  readonly hint?: string;
  readonly children: ReactNode;
}

export function FieldShell(props: FieldShellProps) {
  return (
    <div className="min-w-0 space-y-1">
      <div className="flex flex-wrap items-center justify-between gap-1.5">
        <label className="text-[11px] font-semibold text-foreground">
          {props.label}
          {props.required === true && <span className="ml-0.5 text-primary">*</span>}
        </label>
        {props.privatePii === true && (
          <span className="inline-flex items-center gap-1 rounded border border-border bg-background/80 px-1.5 py-0.5 text-[10px] font-semibold text-muted-foreground">
            <Lock className="h-2.5 w-2.5" />
            Private · stripped on publish
          </span>
        )}
      </div>
      {props.children}
      {props.hint !== undefined && props.hint.length > 0 && (
        <p className="text-[10px] text-muted-foreground">{props.hint}</p>
      )}
    </div>
  );
}

export interface VisibilityPillProps {
  readonly value: "private" | "public";
  readonly onChange: (next: "private" | "public") => void;
}

export function VisibilityPill(props: VisibilityPillProps) {
  const isPublic = props.value === "public";

  return (
    <button
      type="button"
      onClick={() => props.onChange(isPublic ? "private" : "public")}
      title={isPublic ? "Public — click to make private" : "Private — click to make public"}
      className={`inline-flex shrink-0 items-center gap-1 rounded border px-2 py-0.5 text-[10px] font-semibold transition-colors ${
        isPublic
          ? "border-success bg-success/15 text-foreground hover:bg-success/25"
          : "border-border bg-background text-muted-foreground hover:border-primary"
      }`}
    >
      {isPublic ? <Eye className="h-3 w-3" /> : <EyeOff className="h-3 w-3" />}
      {isPublic ? "public" : "private"}
    </button>
  );
}

export interface TagListInputProps {
  readonly tags: readonly string[];
  readonly onChange: (next: string[]) => void;
  readonly placeholder?: string;
}

export function TagListInput(props: TagListInputProps) {
  const [draft, setDraft] = useState("");

  function commitTokens(raw: string): void {
    const parts = raw.split(",");
    const next = [...props.tags];
    let changed = false;

    for (const part of parts) {
      const trimmed = part.trim();

      if (trimmed.length > 0 && !next.includes(trimmed)) {
        next.push(trimmed);
        changed = true;
      }
    }

    if (changed) {
      props.onChange(next);
    }

    setDraft("");
  }

  return (
    <div className="space-y-1.5 rounded border border-border bg-popover p-2">
      {props.tags.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {props.tags.map((tag, idx) => (
            <span
              key={`${tag}-${String(idx)}`}
              className="inline-flex items-center gap-1 rounded border border-border bg-background px-2 py-0.5 text-[11px] font-medium text-foreground"
            >
              <span>{tag}</span>
              <button
                type="button"
                aria-label={`Remove ${tag}`}
                onClick={() => props.onChange(removeItem(props.tags, idx))}
                className="text-muted-foreground hover:text-destructive"
              >
                <X className="h-3 w-3" />
              </button>
            </span>
          ))}
        </div>
      )}

      <div className="flex items-center gap-1.5">
        <input
          value={draft}
          onChange={(e) => {
            const val = e.target.value;

            if (val.includes(",")) {
              commitTokens(val);
            } else {
              setDraft(val);
            }
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              commitTokens(draft);
            } else if (e.key === "Backspace" && draft.length === 0 && props.tags.length > 0) {
              props.onChange(props.tags.slice(0, -1));
            }
          }}
          onBlur={() => {
            if (draft.trim().length > 0) {
              commitTokens(draft);
            }
          }}
          placeholder={props.placeholder ?? "Type tag and press Enter or comma..."}
          className="min-w-0 flex-1 bg-transparent px-1 py-0.5 text-xs text-popover-foreground placeholder:text-muted-foreground/70 focus:outline-none"
        />
        {draft.trim().length > 0 && (
          <button
            type="button"
            onClick={() => commitTokens(draft)}
            className="shrink-0 rounded bg-secondary px-2 py-0.5 text-[10px] font-semibold text-secondary-foreground"
          >
            Add
          </button>
        )}
      </div>
    </div>
  );
}

export interface StringListEditorProps {
  readonly items: readonly string[];
  readonly onChange: (next: string[]) => void;
  readonly addLabel: string;
  readonly placeholder?: string;
  readonly multiline?: boolean;
}

export function StringListEditor(props: StringListEditorProps) {
  return (
    <div className="space-y-2">
      {props.items.map((value, idx) => (
        <div key={`line-${String(idx)}`} className="flex items-start gap-1.5">
          <div className="flex shrink-0 flex-col gap-0.5 pt-1">
            <button
              type="button"
              disabled={idx === 0}
              aria-label={`Move item ${String(idx + 1)} up`}
              onClick={() => props.onChange(moveItem(props.items, idx, -1))}
              className="rounded border border-border bg-popover p-0.5 text-muted-foreground hover:border-primary disabled:opacity-30"
            >
              <ArrowUp className="h-3 w-3" />
            </button>
            <button
              type="button"
              disabled={idx === props.items.length - 1}
              aria-label={`Move item ${String(idx + 1)} down`}
              onClick={() => props.onChange(moveItem(props.items, idx, 1))}
              className="rounded border border-border bg-popover p-0.5 text-muted-foreground hover:border-primary disabled:opacity-30"
            >
              <ArrowDown className="h-3 w-3" />
            </button>
          </div>

          {props.multiline === true ? (
            <textarea
              value={value}
              rows={2}
              placeholder={props.placeholder}
              onChange={(e) => props.onChange(replaceItem(props.items, idx, e.target.value))}
              className={`${TEXTAREA_CLASS} min-w-0 flex-1`}
            />
          ) : (
            <input
              value={value}
              placeholder={props.placeholder}
              onChange={(e) => props.onChange(replaceItem(props.items, idx, e.target.value))}
              className={`${INPUT_CLASS} min-w-0 flex-1`}
            />
          )}

          <button
            type="button"
            aria-label={`Remove item ${String(idx + 1)}`}
            onClick={() => props.onChange(removeItem(props.items, idx))}
            className="mt-1 shrink-0 rounded border border-border bg-popover p-1.5 text-muted-foreground hover:border-destructive hover:text-destructive"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </button>
        </div>
      ))}

      <button
        type="button"
        onClick={() => props.onChange([...props.items, ""])}
        className="inline-flex items-center gap-1 rounded border border-dashed border-border bg-popover/60 px-2.5 py-1 text-[11px] font-semibold text-foreground hover:border-primary hover:text-primary"
      >
        <Plus className="h-3.5 w-3.5" />
        {props.addLabel}
      </button>
    </div>
  );
}

function findRegistryArtifact(
  registry: readonly Artifact[],
  keyOrId: string,
): Artifact | undefined {
  for (const art of registry) {
    if (art.assetKey === keyOrId || art.id === keyOrId) {
      return art;
    }
  }

  return undefined;
}

export interface ArtifactKeyPickerProps {
  readonly value: string;
  readonly onChange: (next: string) => void;
  readonly registryArtifacts: readonly Artifact[];
  readonly placeholder?: string;
}

export function ArtifactKeyPicker(props: ArtifactKeyPickerProps) {
  const [pickerOpen, setPickerOpen] = useState(false);

  const matched =
    props.value.trim().length > 0
      ? findRegistryArtifact(props.registryArtifacts, props.value.trim())
      : undefined;

  const imageChoices: Artifact[] = [];

  for (const art of props.registryArtifacts) {
    if (art.kind === "image") {
      imageChoices.push(art);
    }
  }

  return (
    <div className="space-y-2">
      <div className="flex items-center gap-2">
        {matched !== undefined && matched.kind === "image" && (
          <img
            src={artifactFileUrl(matched.id)}
            alt={matched.alt ?? matched.title}
            className="h-8 w-8 shrink-0 rounded border border-border object-cover"
          />
        )}
        <input
          value={props.value}
          onChange={(e) => props.onChange(e.target.value)}
          placeholder={props.placeholder ?? "asset://..."}
          className={`${INPUT_CLASS} min-w-0 flex-1 font-mono`}
        />
        {props.value.length > 0 && (
          <button
            type="button"
            aria-label="Clear asset key"
            onClick={() => props.onChange("")}
            className="shrink-0 rounded border border-border bg-popover p-1.5 text-muted-foreground hover:border-destructive hover:text-destructive"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        )}
        <button
          type="button"
          onClick={() => setPickerOpen((prev) => !prev)}
          className="inline-flex shrink-0 items-center gap-1 rounded border border-border bg-popover px-2.5 py-1.5 text-[11px] font-semibold text-popover-foreground hover:border-primary"
        >
          <ImageIcon className="h-3.5 w-3.5 text-primary" />
          {pickerOpen ? "Close" : "Pick"}
        </button>
      </div>

      {pickerOpen && (
        <div className="rounded border border-border bg-background/70 p-2.5">
          {imageChoices.length === 0 ? (
            <p className="text-[11px] text-muted-foreground">
              No image artifacts uploaded yet. Upload images in Gallery or Artifacts Registry.
            </p>
          ) : (
            <div className="grid max-h-48 grid-cols-3 gap-2 overflow-y-auto sm:grid-cols-5">
              {imageChoices.map((art) => {
                const selected = props.value === art.assetKey;

                return (
                  <button
                    key={art.id}
                    type="button"
                    onClick={() => {
                      props.onChange(art.assetKey);
                      setPickerOpen(false);
                    }}
                    className={`overflow-hidden rounded border text-left transition ${
                      selected
                        ? "border-primary bg-popover"
                        : "border-border bg-card hover:border-primary"
                    }`}
                  >
                    <img
                      src={artifactFileUrl(art.id)}
                      alt={art.alt ?? art.title}
                      loading="lazy"
                      className="h-14 w-full object-cover"
                    />
                    <p className="truncate px-1.5 py-1 text-[10px] text-foreground">{art.title}</p>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

export interface EmbeddedArtifactsEditorProps {
  readonly artifacts: readonly Artifact[];
  readonly registryArtifacts: readonly Artifact[];
  readonly onChange: (next: Artifact[]) => void;
  readonly label?: string;
}

export function EmbeddedArtifactsEditor(props: EmbeddedArtifactsEditorProps) {
  const [pickerOpen, setPickerOpen] = useState(false);
  const [linkOpen, setLinkOpen] = useState(false);
  const [linkTitle, setLinkTitle] = useState("");
  const [linkUrl, setLinkUrl] = useState("");
  const [linkVisibility, setLinkVisibility] = useState<"private" | "public">("public");

  function attachFromRegistry(art: Artifact): void {
    const alreadyAttached = props.artifacts.some(
      (existing) => existing.id === art.id || existing.assetKey === art.assetKey,
    );

    if (!alreadyAttached) {
      props.onChange([...props.artifacts, toPortfolioArtifact(art)]);
    }

    setPickerOpen(false);
  }

  function addExternalLink(): void {
    const title = linkTitle.trim();
    const url = linkUrl.trim();

    if (title.length === 0 || url.length === 0) {
      return;
    }

    const existingIds: string[] = [];

    for (const art of props.artifacts) {
      existingIds.push(art.id);
    }

    const id = generateEntryId("link", existingIds);

    const created: Artifact = {
      id,
      assetKey: `link://${id}`,
      kind: "link",
      title,
      url,
      visibility: linkVisibility,
      createdAt: new Date().toISOString(),
    };

    props.onChange([...props.artifacts, created]);
    setLinkTitle("");
    setLinkUrl("");
    setLinkOpen(false);
  }

  return (
    <div className="space-y-2 rounded border border-border bg-background/50 p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-[11px] font-bold text-foreground">
          {props.label ?? "Attached Artifacts"} ({String(props.artifacts.length)})
        </span>
        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            onClick={() => {
              setPickerOpen((prev) => !prev);
              setLinkOpen(false);
            }}
            className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary"
          >
            <ImageIcon className="h-3 w-3 text-primary" />
            Attach from Registry
          </button>
          <button
            type="button"
            onClick={() => {
              setLinkOpen((prev) => !prev);
              setPickerOpen(false);
            }}
            className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary"
          >
            <Link2 className="h-3 w-3 text-primary" />
            Add Link
          </button>
        </div>
      </div>

      {pickerOpen && (
        <div className="rounded border border-border bg-card p-2.5">
          {props.registryArtifacts.length === 0 ? (
            <p className="text-[11px] text-muted-foreground">
              No artifacts in registry yet. Upload one in the Artifacts Registry section.
            </p>
          ) : (
            <div className="grid max-h-52 grid-cols-2 gap-2 overflow-y-auto sm:grid-cols-4">
              {props.registryArtifacts.map((art) => {
                const attached = props.artifacts.some(
                  (existing) => existing.id === art.id || existing.assetKey === art.assetKey,
                );

                return (
                  <button
                    key={art.id}
                    type="button"
                    disabled={attached}
                    onClick={() => attachFromRegistry(art)}
                    className={`overflow-hidden rounded border text-left transition ${
                      attached
                        ? "border-success/60 bg-popover/50 opacity-60"
                        : "border-border bg-popover hover:border-primary"
                    }`}
                  >
                    {art.kind === "image" ? (
                      <img
                        src={artifactFileUrl(art.id)}
                        alt={art.alt ?? art.title}
                        loading="lazy"
                        className="h-14 w-full object-cover"
                      />
                    ) : (
                      <div className="flex h-14 items-center justify-center bg-background text-muted-foreground">
                        <FileText className="h-5 w-5" />
                      </div>
                    )}
                    <div className="p-1.5">
                      <p className="truncate text-[10px] font-semibold text-foreground">
                        {art.title}
                      </p>
                      <p className="truncate font-mono text-[9px] text-muted-foreground">
                        {attached ? "Attached" : art.visibility}
                      </p>
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      )}

      {linkOpen && (
        <div className="grid grid-cols-1 gap-2 rounded border border-border bg-card p-2.5 sm:grid-cols-12">
          <input
            value={linkTitle}
            onChange={(e) => setLinkTitle(e.target.value)}
            placeholder="Link title"
            className={`${INPUT_CLASS} sm:col-span-4`}
          />
          <input
            value={linkUrl}
            onChange={(e) => setLinkUrl(e.target.value)}
            placeholder="https://..."
            className={`${INPUT_CLASS} sm:col-span-5`}
          />
          <select
            value={linkVisibility}
            onChange={(e) => setLinkVisibility(e.target.value === "private" ? "private" : "public")}
            className={`${INPUT_CLASS} sm:col-span-2`}
          >
            <option value="public">public</option>
            <option value="private">private</option>
          </select>
          <button
            type="button"
            disabled={linkTitle.trim().length === 0 || linkUrl.trim().length === 0}
            onClick={addExternalLink}
            className="rounded bg-primary px-2.5 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50 sm:col-span-1"
          >
            Add
          </button>
        </div>
      )}

      {props.artifacts.length === 0 ? (
        <p className="text-[11px] text-muted-foreground">No attached artifacts.</p>
      ) : (
        <div className="space-y-2">
          {props.artifacts.map((art, idx) => {
            const registryMatch = findRegistryArtifact(props.registryArtifacts, art.id);

            return (
              <div
                key={`${art.id}-${String(idx)}`}
                className="flex flex-col gap-2 rounded border border-border bg-card p-2.5 text-xs sm:flex-row sm:items-start"
              >
                {art.kind === "image" && registryMatch !== undefined ? (
                  <img
                    src={artifactFileUrl(registryMatch.id)}
                    alt={art.alt ?? art.title}
                    className="h-12 w-12 shrink-0 rounded border border-border object-cover"
                  />
                ) : (
                  <div className="flex h-12 w-12 shrink-0 items-center justify-center rounded border border-border bg-popover text-muted-foreground">
                    {art.kind === "link" ? (
                      <Link2 className="h-4 w-4 text-primary" />
                    ) : (
                      <FileText className="h-4 w-4" />
                    )}
                  </div>
                )}

                <div className="min-w-0 flex-1 space-y-1.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <input
                      value={art.title}
                      onChange={(e) =>
                        props.onChange(
                          replaceItem(props.artifacts, idx, { ...art, title: e.target.value }),
                        )
                      }
                      placeholder="Artifact title"
                      className={`${INPUT_CLASS} min-w-0 flex-1 font-semibold`}
                    />
                    <VisibilityPill
                      value={art.visibility}
                      onChange={(vis) =>
                        props.onChange(
                          replaceItem(props.artifacts, idx, { ...art, visibility: vis }),
                        )
                      }
                    />
                    <button
                      type="button"
                      aria-label={`Detach ${art.title}`}
                      onClick={() => props.onChange(removeItem(props.artifacts, idx))}
                      className="rounded border border-border bg-popover p-1 text-muted-foreground hover:border-destructive hover:text-destructive"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>

                  <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
                    <input
                      value={art.caption ?? ""}
                      onChange={(e) =>
                        props.onChange(
                          replaceItem(props.artifacts, idx, { ...art, caption: e.target.value }),
                        )
                      }
                      placeholder="Caption (optional)"
                      className={INPUT_CLASS}
                    />
                    <input
                      value={art.kind === "link" ? (art.url ?? "") : (art.alt ?? "")}
                      onChange={(e) =>
                        props.onChange(
                          replaceItem(
                            props.artifacts,
                            idx,
                            art.kind === "link"
                              ? { ...art, url: e.target.value }
                              : { ...art, alt: e.target.value },
                          ),
                        )
                      }
                      placeholder={art.kind === "link" ? "URL" : "Alt text (optional)"}
                      className={INPUT_CLASS}
                    />
                  </div>
                  <p className="truncate font-mono text-[10px] text-muted-foreground">
                    {art.kind} · {art.assetKey}
                  </p>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

export interface EvidenceListEditorProps {
  readonly evidence: readonly EvidenceItem[];
  readonly onChange: (next: EvidenceItem[]) => void;
}

export function EvidenceListEditor(props: EvidenceListEditorProps) {
  function handleAdd(): void {
    const existingIds: string[] = [];

    for (const item of props.evidence) {
      existingIds.push(item.id);
    }

    const nextItem: EvidenceItem = {
      id: generateEntryId("ev", existingIds),
      summary: "",
      tags: [],
    };

    props.onChange([...props.evidence, nextItem]);
  }

  return (
    <div className="space-y-2.5 rounded border border-dashed border-border bg-background/70 p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="inline-flex items-center gap-1.5 text-[11px] font-bold text-foreground">
          <Lock className="h-3 w-3 text-primary" />
          Private Brag Evidence — never published ({String(props.evidence.length)})
        </span>
        <button
          type="button"
          onClick={handleAdd}
          className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary"
        >
          <Plus className="h-3 w-3" />
          Add Evidence
        </button>
      </div>

      {props.evidence.length === 0 ? (
        <p className="text-[11px] text-muted-foreground">
          Store private metrics, Obsidian brag note paths, and impact notes for Resume Studio.
        </p>
      ) : (
        <div className="space-y-2.5">
          {props.evidence.map((ev, idx) => (
            <div
              key={`${ev.id}-${String(idx)}`}
              className="space-y-2 rounded border border-border bg-card p-2.5"
            >
              <div className="flex items-center justify-between gap-2">
                <span className="font-mono text-[10px] text-muted-foreground">{ev.id}</span>
                <div className="flex items-center gap-1">
                  <button
                    type="button"
                    disabled={idx === 0}
                    aria-label="Move evidence up"
                    onClick={() => props.onChange(moveItem(props.evidence, idx, -1))}
                    className="rounded border border-border bg-popover p-1 text-muted-foreground hover:border-primary disabled:opacity-30"
                  >
                    <ArrowUp className="h-3 w-3" />
                  </button>
                  <button
                    type="button"
                    disabled={idx === props.evidence.length - 1}
                    aria-label="Move evidence down"
                    onClick={() => props.onChange(moveItem(props.evidence, idx, 1))}
                    className="rounded border border-border bg-popover p-1 text-muted-foreground hover:border-primary disabled:opacity-30"
                  >
                    <ArrowDown className="h-3 w-3" />
                  </button>
                  <button
                    type="button"
                    aria-label="Remove evidence"
                    onClick={() => props.onChange(removeItem(props.evidence, idx))}
                    className="rounded border border-border bg-popover p-1 text-muted-foreground hover:border-destructive hover:text-destructive"
                  >
                    <Trash2 className="h-3 w-3" />
                  </button>
                </div>
              </div>

              <FieldShell label="Summary" required>
                <textarea
                  value={ev.summary}
                  rows={2}
                  placeholder="Quantified achievement or brag summary..."
                  onChange={(e) =>
                    props.onChange(
                      replaceItem(props.evidence, idx, { ...ev, summary: e.target.value }),
                    )
                  }
                  className={TEXTAREA_CLASS}
                />
              </FieldShell>

              <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                <FieldShell label="Metrics">
                  <input
                    value={ev.metrics ?? ""}
                    placeholder="e.g. -45% p99 latency"
                    onChange={(e) =>
                      props.onChange(
                        replaceItem(props.evidence, idx, { ...ev, metrics: e.target.value }),
                      )
                    }
                    className={INPUT_CLASS}
                  />
                </FieldShell>
                <FieldShell label="Date">
                  <input
                    value={ev.date ?? ""}
                    placeholder="YYYY-MM"
                    onChange={(e) =>
                      props.onChange(
                        replaceItem(props.evidence, idx, { ...ev, date: e.target.value }),
                      )
                    }
                    className={INPUT_CLASS}
                  />
                </FieldShell>
                <FieldShell label="Obsidian Note Path">
                  <input
                    value={ev.sourceNotePath ?? ""}
                    placeholder="brag/2026-q4.md"
                    onChange={(e) =>
                      props.onChange(
                        replaceItem(props.evidence, idx, {
                          ...ev,
                          sourceNotePath: e.target.value,
                        }),
                      )
                    }
                    className={`${INPUT_CLASS} font-mono`}
                  />
                </FieldShell>
              </div>

              <FieldShell label="Tags">
                <TagListInput
                  tags={ev.tags}
                  onChange={(tags) =>
                    props.onChange(replaceItem(props.evidence, idx, { ...ev, tags }))
                  }
                />
              </FieldShell>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

export interface EntryCardProps {
  readonly title: string;
  readonly subtitle?: string | undefined;
  readonly dateRange?: string | undefined;
  readonly expanded: boolean;
  readonly onToggleExpand: () => void;
  readonly onMoveUp?: (() => void) | undefined;
  readonly onMoveDown?: (() => void) | undefined;
  readonly onDelete: () => void;
  readonly badges?: ReactNode;
  readonly children: ReactNode;
}

export function EntryCard(props: EntryCardProps) {
  return (
    <article className="overflow-hidden rounded-lg border border-border bg-background/60 shadow-sm">
      <div className="flex flex-wrap items-center justify-between gap-2 bg-popover/60 px-3 py-2">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <div className="flex shrink-0 items-center gap-0.5">
            {props.onMoveUp !== undefined && (
              <button
                type="button"
                aria-label={`Move ${props.title} up`}
                onClick={props.onMoveUp}
                className="rounded border border-border bg-card p-1 text-muted-foreground hover:border-primary"
              >
                <ArrowUp className="h-3 w-3" />
              </button>
            )}
            {props.onMoveDown !== undefined && (
              <button
                type="button"
                aria-label={`Move ${props.title} down`}
                onClick={props.onMoveDown}
                className="rounded border border-border bg-card p-1 text-muted-foreground hover:border-primary"
              >
                <ArrowDown className="h-3 w-3" />
              </button>
            )}
          </div>

          <button
            type="button"
            onClick={props.onToggleExpand}
            className="flex min-w-0 flex-1 items-center gap-2 text-left"
          >
            {props.expanded ? (
              <ChevronDown className="h-4 w-4 shrink-0 text-primary" />
            ) : (
              <ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground" />
            )}
            <div className="min-w-0 flex-1">
              <p className="truncate text-xs font-bold text-foreground">{props.title}</p>
              {(props.subtitle !== undefined || props.dateRange !== undefined) && (
                <p className="truncate text-[11px] text-muted-foreground">
                  {props.subtitle ?? ""}
                  {props.subtitle !== undefined &&
                  props.subtitle.length > 0 &&
                  props.dateRange !== undefined &&
                  props.dateRange.length > 0
                    ? " · "
                    : ""}
                  {props.dateRange ?? ""}
                </p>
              )}
            </div>
          </button>
        </div>

        <div className="flex shrink-0 flex-wrap items-center gap-1.5">
          {props.badges}
          <button
            type="button"
            aria-label={`Delete ${props.title}`}
            onClick={props.onDelete}
            className="rounded border border-border bg-card p-1 text-muted-foreground hover:border-destructive hover:text-destructive"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      {props.expanded && (
        <div className="space-y-3 border-t border-border p-3">{props.children}</div>
      )}
    </article>
  );
}
