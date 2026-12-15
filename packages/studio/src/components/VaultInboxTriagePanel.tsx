import { Check, Inbox, Play, Plus, RefreshCw, RotateCcw, Sparkles, Trash2, X } from "lucide-react";
import { useCallback, useEffect, useState } from "react";

import {
  applyInboxTriage,
  dismissInboxTriage,
  listInboxTriage,
  retryInboxTriage,
  scanVaultInbox,
  undoInboxTriage,
} from "../api/client.js";
import {
  InboxRouteModeSchema,
  type InboxCustomRouteConfig,
  type InboxRouteConfig,
  type InboxRoutesConfig,
  type InboxTriageConfig,
  type InboxTriageRun,
} from "../api/schema.js";
import { AlertBanner, Badge, type SemanticVariant } from "./ui.js";

export type InboxRouteKey = keyof InboxRoutesConfig;

interface RouteSpec {
  readonly key: InboxRouteKey;
  readonly label: string;
  readonly placeholderTarget: string;
  readonly placeholderHint: string;
}

const ROUTE_SPECS: readonly RouteSpec[] = [
  {
    key: "media",
    label: "Media (Movies, TV, Books)",
    placeholderTarget: "Hall of Media/items",
    placeholderHint: "Normalize canonical title and 1-3 genres; preserve snippet notes.",
  },
  {
    key: "budget",
    label: "Budget Item",
    placeholderTarget: "Budgeting/items",
    placeholderHint:
      "Use Essentials for dining/groceries; set Effective Duration Days=1 for one-time spend.",
  },
  {
    key: "todo",
    label: "Todo / Reminder",
    placeholderTarget: "Lists/Todos.md",
    placeholderHint: "Keep tasks action-oriented starting with a verb.",
  },
  {
    key: "grocery",
    label: "Grocery List",
    placeholderTarget: "Lists/Groceries.md",
    placeholderHint: "Split compound items into individual list entries.",
  },
  {
    key: "blogDraft",
    label: "Blog Draft",
    placeholderTarget: "Drafts",
    placeholderHint: "Preserve author voice and turn rough bullets into a clean outline.",
  },
  {
    key: "reference",
    label: "Reference URL",
    placeholderTarget: "(Big Boi References)",
    placeholderHint: "Extract concise takeaway notes for the saved link.",
  },
  {
    key: "note",
    label: "Personal Note / Audio",
    placeholderTarget: "Personal/Notes",
    placeholderHint: "Clean up spoken transcript filler words while keeping audio links.",
  },
];

export function buildDefaultInboxConfig(
  draftsSubpath: string,
  mediaSubpath: string,
): InboxTriageConfig {
  const cleanDrafts = draftsSubpath.trim().replace(/^\/+|\/+$/g, "") || "Drafts";
  const cleanMedia = mediaSubpath.trim().replace(/^\/+|\/+$/g, "") || "Media";

  const mediaTarget = cleanMedia.toLowerCase().endsWith("/items")
    ? cleanMedia
    : `${cleanMedia}/items`;

  return {
    enabled: false,
    inboxSubpath: "Inbox",
    debounceSeconds: 20,
    audioGraceSeconds: 45,
    emptyUntitledDeleteMinutes: 10,
    defaultMode: "suggest",
    jevModel: "",
    extractModel: "",
    confidenceThreshold: 0.75,
    customInstructions: "",
    routes: {
      media: { enabled: true, mode: "", target: mediaTarget, promptHint: "" },
      budget: { enabled: true, mode: "", target: "Budgeting/items", promptHint: "" },
      todo: { enabled: true, mode: "", target: "Lists/Todos.md", promptHint: "" },
      grocery: { enabled: true, mode: "", target: "Lists/Groceries.md", promptHint: "" },
      blogDraft: { enabled: true, mode: "", target: cleanDrafts, promptHint: "" },
      reference: { enabled: true, mode: "", target: "", promptHint: "" },
      note: { enabled: true, mode: "", target: "Personal/Notes", promptHint: "" },
    },
    customRoutes: [],
  };
}

const STATUS_BADGE_VARIANTS = new Map<string, SemanticVariant>([
  ["applied", "ok"],
  ["resolved_externally", "ok"],
  ["pending_review", "info"],
  ["left_in_inbox", "warn"],
  ["escalated", "warn"],
  ["error", "danger"],
]);

function statusBadgeVariant(status: string): SemanticVariant {
  return STATUS_BADGE_VARIANTS.get(status) ?? "neutral";
}

function formatRunStatus(status: string): string {
  if (status === "left_in_inbox") {
    return "Left in Inbox";
  }

  return status;
}

export interface VaultInboxTriagePanelProps {
  readonly vaultEnabled: boolean;
  readonly inbox: InboxTriageConfig;
  readonly saving: boolean;
  readonly triageNonce: number;
  readonly onChange: (next: InboxTriageConfig) => void;
  readonly onSave: () => Promise<void>;
  readonly onToast: (message: string) => void;
}

export function VaultInboxTriagePanel(props: VaultInboxTriagePanelProps) {
  const [runs, setRuns] = useState<InboxTriageRun[]>([]);
  const [queuedCount, setQueuedCount] = useState(0);
  const [statusFilter, setStatusFilter] = useState("all");
  const [loadingRuns, setLoadingRuns] = useState(false);
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [panelError, setPanelError] = useState("");

  const loadRuns = useCallback(async () => {
    setLoadingRuns(true);
    setPanelError("");

    try {
      const resp = await listInboxTriage(statusFilter);

      setRuns(resp.runs);
      setQueuedCount(resp.queuedCount);
    } catch (err) {
      setPanelError(err instanceof Error ? err.message : "Failed to load inbox triage queue");
    } finally {
      setLoadingRuns(false);
    }
  }, [statusFilter]);

  useEffect(() => {
    void loadRuns();
  }, [loadRuns, props.triageNonce]);

  function updateRoute(key: InboxRouteKey, patch: Partial<InboxRouteConfig>): void {
    const cur = props.inbox.routes[key];

    props.onChange({
      ...props.inbox,
      routes: {
        ...props.inbox.routes,
        [key]: { ...cur, ...patch },
      },
    });
  }

  function addCustomRoute(): void {
    const next: InboxCustomRouteConfig = {
      id: "",
      name: "",
      enabled: true,
      mode: "",
      target: "",
      description: "",
      promptHint: "",
    };

    props.onChange({
      ...props.inbox,
      customRoutes: [...props.inbox.customRoutes, next],
    });
  }

  function updateCustomRoute(index: number, patch: Partial<InboxCustomRouteConfig>): void {
    const next = props.inbox.customRoutes.map((item, i) =>
      i === index ? { ...item, ...patch } : item,
    );

    props.onChange({ ...props.inbox, customRoutes: next });
  }

  function removeCustomRoute(index: number): void {
    props.onChange({
      ...props.inbox,
      customRoutes: props.inbox.customRoutes.filter((_, i) => i !== index),
    });
  }

  async function handleScanNow(): Promise<void> {
    setBusyAction("scan");
    setPanelError("");

    try {
      const res = await scanVaultInbox();

      setRuns(res.runs);
      setQueuedCount(res.queuedCount);
      props.onToast(`Scanned Inbox (${String(res.scanned)} item(s) queued).`);
    } catch (err) {
      setPanelError(err instanceof Error ? err.message : "Inbox scan failed");
    } finally {
      setBusyAction(null);
    }
  }

  async function handleRunAction(
    id: string,
    action: "apply" | "undo" | "dismiss" | "retry",
  ): Promise<void> {
    setBusyAction(`${action}:${id}`);
    setPanelError("");

    try {
      if (action === "apply") {
        await applyInboxTriage(id);
        props.onToast("Applied inbox triage proposal.");
      } else if (action === "undo") {
        await undoInboxTriage(id);
        props.onToast("Undid applied inbox item and restored original note.");
      } else if (action === "retry") {
        await retryInboxTriage(id);
        props.onToast("Retried inbox triage.");
      } else {
        await dismissInboxTriage(id);
        props.onToast("Dismissed inbox triage item.");
      }

      await loadRuns();
    } catch (err) {
      setPanelError(err instanceof Error ? err.message : "Triage action failed");
    } finally {
      setBusyAction(null);
    }
  }

  const inbox = props.inbox;

  return (
    <div className="min-w-0 space-y-4">
      <section className="ui-card min-w-0 space-y-4 overflow-hidden p-4">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
          <div className="flex min-w-0 items-center gap-2">
            <Sparkles className="h-4 w-4 shrink-0 text-accent-text" />
            <h2 className="text-sm font-semibold text-foreground">
              Inbox Triage Pipeline &amp; LLM Enrichment
            </h2>
          </div>
          <div className="flex items-center gap-2">
            <Badge variant={inbox.enabled ? "ok" : "neutral"}>
              {inbox.enabled ? "Triage Enabled" : "Triage Off"}
            </Badge>
            <Badge variant="info">Mode: {inbox.defaultMode}</Badge>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-6">
          <label className="flex cursor-pointer items-center gap-2 text-xs font-medium text-foreground">
            <input
              type="checkbox"
              checked={inbox.enabled}
              onChange={(e) => props.onChange({ ...inbox, enabled: e.target.checked })}
            />
            Enable Debounced Inbox Triage (Jev + LLM)
          </label>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <label className="block min-w-0 space-y-1">
            <span className="text-xs font-medium text-muted-foreground">Inbox Subpath</span>
            <input
              type="text"
              className="input w-full font-mono text-xs"
              placeholder="Inbox"
              value={inbox.inboxSubpath}
              onChange={(e) => props.onChange({ ...inbox, inboxSubpath: e.target.value })}
            />
          </label>

          <label className="block min-w-0 space-y-1">
            <span className="text-xs font-medium text-muted-foreground">Default Action Mode</span>
            <select
              className="input w-full text-xs"
              value={inbox.defaultMode}
              onChange={(e) =>
                props.onChange({
                  ...props.inbox,
                  defaultMode: e.target.value === "auto" ? "auto" : "suggest",
                })
              }
            >
              <option value="suggest">Suggest (Queue for Approval)</option>
              <option value="auto">Auto-File (Lossless Archive + Undo)</option>
            </select>
          </label>

          <label className="block min-w-0 space-y-1">
            <span className="text-xs font-medium text-muted-foreground">
              Quiet Debounce (seconds)
            </span>
            <input
              type="number"
              min={2}
              max={600}
              className="input w-full font-mono text-xs"
              value={inbox.debounceSeconds}
              onChange={(e) =>
                props.onChange({
                  ...props.inbox,
                  debounceSeconds: Number(e.target.value) || 20,
                })
              }
            />
          </label>

          <label className="block min-w-0 space-y-1">
            <span className="text-xs font-medium text-muted-foreground">
              Audio Transcription Grace (seconds)
            </span>
            <input
              type="number"
              min={5}
              max={600}
              className="input w-full font-mono text-xs"
              value={inbox.audioGraceSeconds}
              onChange={(e) =>
                props.onChange({
                  ...props.inbox,
                  audioGraceSeconds: Number(e.target.value) || 45,
                })
              }
            />
          </label>

          <label className="block min-w-0 space-y-1">
            <span className="text-xs font-medium text-muted-foreground">
              Auto-Delete Empty Untitled (min, 0=off)
            </span>
            <input
              type="number"
              min={0}
              max={1440}
              className="input w-full font-mono text-xs"
              value={inbox.emptyUntitledDeleteMinutes}
              onChange={(e) => {
                const parsed = Number(e.target.value);

                props.onChange({
                  ...props.inbox,
                  emptyUntitledDeleteMinutes: Number.isFinite(parsed)
                    ? Math.max(0, Math.min(1440, parsed))
                    : 10,
                });
              }}
            />
          </label>
        </div>

        <div className="min-w-0 space-y-3 rounded-lg border border-border bg-surface-alt/30 p-3">
          <div className="text-xs font-semibold text-foreground">
            Jev &amp; LLM Enrichment Controls
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <label className="block min-w-0 space-y-1">
              <span className="text-xs font-medium text-muted-foreground">Jev Router Model</span>
              <input
                type="text"
                className="input w-full font-mono text-xs"
                placeholder="typesafe/jev-1.14"
                value={inbox.jevModel}
                onChange={(e) => props.onChange({ ...inbox, jevModel: e.target.value })}
              />
            </label>

            <label className="block min-w-0 space-y-1">
              <span className="text-xs font-medium text-muted-foreground">Extractor LLM Model</span>
              <input
                type="text"
                className="input w-full font-mono text-xs"
                placeholder="google/gemini-2.5-flash-lite"
                value={inbox.extractModel}
                onChange={(e) => props.onChange({ ...inbox, extractModel: e.target.value })}
              />
            </label>

            <label className="block min-w-0 space-y-1">
              <span className="text-xs font-medium text-muted-foreground">Minimum Confidence</span>
              <input
                type="number"
                step={0.05}
                min={0.1}
                max={0.99}
                className="input w-full font-mono text-xs"
                value={inbox.confidenceThreshold}
                onChange={(e) =>
                  props.onChange({
                    ...props.inbox,
                    confidenceThreshold: Number(e.target.value) || 0.75,
                  })
                }
              />
            </label>
          </div>

          <label className="block space-y-1">
            <span className="text-xs font-medium text-muted-foreground">
              Global LLM Enrichment Instructions (injected into Stage 2 extractor)
            </span>
            <textarea
              rows={2}
              className="input w-full text-xs"
              placeholder="e.g. Keep summaries concise, use Title Case for note names, preserve original quotes verbatim."
              value={inbox.customInstructions}
              onChange={(e) => props.onChange({ ...inbox, customInstructions: e.target.value })}
            />
          </label>
        </div>

        <div className="min-w-0 space-y-2">
          <div className="text-xs font-semibold text-foreground">
            Per-Route Targets, Modes &amp; Enrichment Prompt Hints
          </div>

          <div className="hidden gap-2 px-2.5 text-[11px] font-medium text-muted-foreground lg:grid lg:grid-cols-12">
            <span className="lg:col-span-3">Route</span>
            <span className="lg:col-span-2">Mode</span>
            <span className="lg:col-span-3">Target Path</span>
            <span className="lg:col-span-4">Enrichment Prompt Hint</span>
          </div>

          <div className="space-y-2">
            {ROUTE_SPECS.map((spec) => {
              const routeCfg = inbox.routes[spec.key];

              return (
                <div
                  key={spec.key}
                  className="grid min-w-0 grid-cols-1 gap-2 rounded-lg border border-border bg-surface-alt/20 p-2.5 lg:grid-cols-12 lg:items-center"
                >
                  <label className="flex min-w-0 cursor-pointer items-center gap-2 text-xs font-medium text-foreground lg:col-span-3">
                    <input
                      type="checkbox"
                      className="shrink-0"
                      checked={routeCfg.enabled}
                      onChange={(e) => updateRoute(spec.key, { enabled: e.target.checked })}
                    />
                    <span className="truncate">{spec.label}</span>
                  </label>

                  <select
                    className="input w-full min-w-0 text-xs lg:col-span-2"
                    value={routeCfg.mode}
                    onChange={(e) => {
                      const nextMode = InboxRouteModeSchema.catch("").parse(e.target.value);

                      updateRoute(spec.key, { mode: nextMode });
                    }}
                  >
                    <option value="">Inherit ({inbox.defaultMode})</option>
                    <option value="suggest">Suggest</option>
                    <option value="auto">Auto-File</option>
                  </select>

                  <input
                    type="text"
                    className="input w-full min-w-0 font-mono text-xs lg:col-span-3"
                    placeholder={spec.placeholderTarget}
                    disabled={spec.key === "reference"}
                    value={routeCfg.target}
                    onChange={(e) => updateRoute(spec.key, { target: e.target.value })}
                  />

                  <input
                    type="text"
                    className="input w-full min-w-0 text-xs lg:col-span-4"
                    placeholder={spec.placeholderHint}
                    value={routeCfg.promptHint}
                    onChange={(e) => updateRoute(spec.key, { promptHint: e.target.value })}
                  />
                </div>
              );
            })}
          </div>
        </div>

        <div className="min-w-0 space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <div className="text-xs font-semibold text-foreground">
                Custom Known Folder Mappings
              </div>
              <p className="text-[11px] text-muted-foreground">
                Matched notes go to the configured vault folder (new note) or{" "}
                <span className="font-mono">.md</span> file (append lines). Unmatched or uncertain
                notes stay untouched in Inbox.
              </p>
            </div>
            <button type="button" onClick={addCustomRoute} className="btn btn-sm">
              <Plus className="h-3.5 w-3.5" />
              Add Folder Mapping
            </button>
          </div>

          {inbox.customRoutes.length > 0 && (
            <div className="space-y-2">
              {inbox.customRoutes.map((customCfg, idx) => (
                <div
                  key={`${customCfg.id || "custom"}-${String(idx)}`}
                  className="grid min-w-0 grid-cols-1 gap-2 rounded-lg border border-border bg-surface-alt/20 p-2.5 lg:grid-cols-12 lg:items-center"
                >
                  <div className="flex min-w-0 items-center gap-2 lg:col-span-2">
                    <input
                      type="checkbox"
                      className="shrink-0"
                      checked={customCfg.enabled}
                      onChange={(e) => updateCustomRoute(idx, { enabled: e.target.checked })}
                    />
                    <input
                      type="text"
                      className="input w-full min-w-0 text-xs"
                      placeholder="Name (e.g. Travel)"
                      value={customCfg.name}
                      onChange={(e) => updateCustomRoute(idx, { name: e.target.value })}
                    />
                  </div>

                  <select
                    className="input w-full min-w-0 text-xs lg:col-span-2"
                    value={customCfg.mode}
                    onChange={(e) => {
                      const nextMode = InboxRouteModeSchema.catch("").parse(e.target.value);

                      updateCustomRoute(idx, { mode: nextMode });
                    }}
                  >
                    <option value="">Inherit ({inbox.defaultMode})</option>
                    <option value="suggest">Suggest</option>
                    <option value="auto">Auto-File</option>
                  </select>

                  <input
                    type="text"
                    className="input w-full min-w-0 font-mono text-xs lg:col-span-3"
                    placeholder="Guide/Travel or Lists/Ideas.md"
                    value={customCfg.target}
                    onChange={(e) => updateCustomRoute(idx, { target: e.target.value })}
                  />

                  <input
                    type="text"
                    className="input w-full min-w-0 text-xs lg:col-span-2"
                    placeholder="When should notes go here?"
                    value={customCfg.description}
                    onChange={(e) => updateCustomRoute(idx, { description: e.target.value })}
                  />

                  <div className="flex min-w-0 items-center gap-1.5 lg:col-span-3">
                    <input
                      type="text"
                      className="input w-full min-w-0 text-xs"
                      placeholder="Optional enrichment prompt hint"
                      value={customCfg.promptHint}
                      onChange={(e) => updateCustomRoute(idx, { promptHint: e.target.value })}
                    />
                    <button
                      type="button"
                      title="Remove folder mapping"
                      onClick={() => removeCustomRoute(idx)}
                      className="btn btn-sm shrink-0"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            disabled={props.saving}
            onClick={() => void props.onSave()}
            className="btn btn-primary btn-sm"
          >
            {props.saving ? "Saving..." : "Save Inbox & Enrichment Rules"}
          </button>
        </div>
      </section>

      <section className="ui-card min-w-0 space-y-4 overflow-hidden p-4">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
          <div className="flex min-w-0 items-center gap-2">
            <Inbox className="h-4 w-4 shrink-0 text-accent-text" />
            <h2 className="text-sm font-semibold text-foreground">Inbox Triage Queue &amp; Log</h2>
            {queuedCount > 0 && <Badge variant="info">{String(queuedCount)} settling</Badge>}
          </div>

          <div className="min-w-0 space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <div className="text-xs font-semibold text-foreground">
                  Custom Known Folder Mappings
                </div>
                <p className="text-[11px] text-muted-foreground">
                  Matched notes go to the configured vault folder (new note) or{" "}
                  <span className="font-mono">.md</span> file (append lines). Unmatched or uncertain
                  notes stay untouched in Inbox.
                </p>
              </div>
              <button type="button" onClick={addCustomRoute} className="btn btn-sm">
                <Plus className="h-3.5 w-3.5" />
                Add Folder Mapping
              </button>
            </div>

            {inbox.customRoutes.length > 0 && (
              <div className="space-y-2">
                {inbox.customRoutes.map((customCfg, idx) => (
                  <div
                    key={`${customCfg.id || "custom"}-${String(idx)}`}
                    className="grid min-w-0 grid-cols-1 gap-2 rounded-lg border border-border bg-surface-alt/20 p-2.5 lg:grid-cols-12 lg:items-center"
                  >
                    <div className="flex min-w-0 items-center gap-2 lg:col-span-2">
                      <input
                        type="checkbox"
                        className="shrink-0"
                        checked={customCfg.enabled}
                        onChange={(e) => updateCustomRoute(idx, { enabled: e.target.checked })}
                      />
                      <input
                        type="text"
                        className="input w-full min-w-0 text-xs"
                        placeholder="Name (e.g. Travel)"
                        value={customCfg.name}
                        onChange={(e) => updateCustomRoute(idx, { name: e.target.value })}
                      />
                    </div>

                    <select
                      className="input w-full min-w-0 text-xs lg:col-span-2"
                      value={customCfg.mode}
                      onChange={(e) => {
                        const nextMode = InboxRouteModeSchema.catch("").parse(e.target.value);

                        updateCustomRoute(idx, { mode: nextMode });
                      }}
                    >
                      <option value="">Inherit ({inbox.defaultMode})</option>
                      <option value="suggest">Suggest</option>
                      <option value="auto">Auto-File</option>
                    </select>

                    <input
                      type="text"
                      className="input w-full min-w-0 font-mono text-xs lg:col-span-3"
                      placeholder="Guide/Travel or Lists/Ideas.md"
                      value={customCfg.target}
                      onChange={(e) => updateCustomRoute(idx, { target: e.target.value })}
                    />

                    <input
                      type="text"
                      className="input w-full min-w-0 text-xs lg:col-span-2"
                      placeholder="When should notes go here?"
                      value={customCfg.description}
                      onChange={(e) => updateCustomRoute(idx, { description: e.target.value })}
                    />

                    <div className="flex min-w-0 items-center gap-1.5 lg:col-span-3">
                      <input
                        type="text"
                        className="input w-full min-w-0 text-xs"
                        placeholder="Optional enrichment prompt hint"
                        value={customCfg.promptHint}
                        onChange={(e) => updateCustomRoute(idx, { promptHint: e.target.value })}
                      />
                      <button
                        type="button"
                        title="Remove folder mapping"
                        onClick={() => removeCustomRoute(idx)}
                        className="btn btn-sm shrink-0"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <select
              className="input text-xs"
              value={statusFilter}
              onChange={(e) => setStatusFilter(e.target.value)}
            >
              <option value="all">All Statuses</option>
              <option value="pending_review">Pending Review</option>
              <option value="left_in_inbox">Left in Inbox</option>
              <option value="applied">Applied</option>
              <option value="resolved_externally">Resolved Externally</option>
              <option value="undone">Undone</option>
              <option value="dismissed">Dismissed</option>
            </select>

            <button
              type="button"
              disabled={busyAction !== null || !props.vaultEnabled || !inbox.enabled}
              onClick={() => void handleScanNow()}
              className="btn btn-primary btn-sm"
            >
              <Play className="h-3.5 w-3.5" />
              {busyAction === "scan" ? "Scanning..." : "Scan Inbox Now"}
            </button>

            <button
              type="button"
              disabled={loadingRuns}
              onClick={() => void loadRuns()}
              className="btn btn-sm"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              Refresh
            </button>
          </div>
        </div>

        {panelError.length > 0 && <AlertBanner variant="danger">{panelError}</AlertBanner>}

        {runs.length === 0 ? (
          <p className="text-xs text-muted-foreground">
            No triage runs recorded yet. Drop notes into your Inbox or click Scan Inbox Now.
          </p>
        ) : (
          <div className="space-y-2.5">
            {runs.map((run) => {
              const canApply = run.status === "pending_review" && run.targetPath.length > 0;

              const canDismiss =
                run.status === "pending_review" ||
                run.status === "left_in_inbox" ||
                run.status === "escalated" ||
                run.status === "error";

              const canRetry = canDismiss;
              const canUndo = run.status === "applied";

              return (
                <div
                  key={run.id}
                  className="space-y-2 rounded-lg border border-border bg-surface-alt/20 p-3 text-xs"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                      <Badge variant={statusBadgeVariant(run.status)}>
                        {formatRunStatus(run.status)}
                      </Badge>
                      {run.route.length > 0 && (
                        <Badge variant="neutral">
                          {run.route} ({String(Math.round(run.confidence * 100))}%)
                        </Badge>
                      )}
                      <span className="break-all font-mono text-foreground">{run.sourcePath}</span>
                      {run.targetPath.length > 0 && (
                        <span className="break-all font-mono text-muted-foreground">
                          &rarr; {run.targetPath}
                        </span>
                      )}
                    </div>

                    <div className="flex flex-wrap items-center gap-1.5">
                      {canApply && (
                        <button
                          type="button"
                          disabled={busyAction !== null}
                          onClick={() => void handleRunAction(run.id, "apply")}
                          className="btn btn-primary btn-sm"
                        >
                          <Check className="h-3 w-3" />
                          Apply
                        </button>
                      )}
                      {canRetry && (
                        <button
                          type="button"
                          disabled={busyAction !== null}
                          onClick={() => void handleRunAction(run.id, "retry")}
                          className="btn btn-sm"
                        >
                          <RefreshCw className="h-3 w-3" />
                          Retry
                        </button>
                      )}
                      {canDismiss && (
                        <button
                          type="button"
                          disabled={busyAction !== null}
                          onClick={() => void handleRunAction(run.id, "dismiss")}
                          className="btn btn-sm"
                        >
                          <X className="h-3 w-3" />
                          Dismiss
                        </button>
                      )}
                      {canUndo && (
                        <button
                          type="button"
                          disabled={busyAction !== null}
                          onClick={() => void handleRunAction(run.id, "undo")}
                          className="btn btn-sm"
                        >
                          <RotateCcw className="h-3 w-3" />
                          Undo
                        </button>
                      )}
                    </div>
                  </div>

                  {(run.reason.length > 0 || run.errorText.length > 0) && (
                    <div className="flex flex-wrap items-center gap-3 text-[11px] text-muted-foreground">
                      {run.reason.length > 0 && <span>Reason: {run.reason}</span>}
                      {run.errorText.length > 0 && (
                        <span className="text-danger">Error: {run.errorText}</span>
                      )}
                    </div>
                  )}

                  {run.previewContent.length > 0 && (
                    <details className="min-w-0 rounded border border-border bg-muted/60 p-2">
                      <summary className="cursor-pointer text-[11px] font-medium text-muted-foreground">
                        Preview rendered output
                      </summary>
                      <pre className="mt-2 max-h-48 max-w-full overflow-auto whitespace-pre-wrap break-words font-mono text-[11px] text-foreground">
                        {run.previewContent}
                      </pre>
                    </details>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </section>
    </div>
  );
}
