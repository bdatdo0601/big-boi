import React, { useCallback, useEffect, useState } from "react";
import { Play, Plus, RefreshCw, RotateCcw, Save, Trash2, VolumeX } from "lucide-react";

import {
  getFleetEventStream,
  previewFleetEventStream,
  resetFleetEventStream,
  saveFleetEventStream,
} from "../api/client.js";
import type {
  FleetStreamConfig,
  FleetStreamMute,
  FleetStreamPreview,
  FleetStreamResponse,
  FleetStreamRule,
} from "../api/schema.js";

export interface FleetStreamPanelProps {
  readonly onRefreshEvents: () => Promise<void>;
  readonly onToast: (message: string) => void;
}

interface DraftStreamRule {
  readonly name: string;
  readonly action: "allow" | "mute";
  readonly expr: string;
  readonly label: string;
  readonly source: string;
  readonly publicKind: string;
  readonly priority: string;
  readonly aggregate: boolean;
  readonly groupBy: string;
  readonly allowPrivate: boolean;
}

const INITIAL_DRAFT_RULE: DraftStreamRule = {
  name: "",
  action: "allow",
  expr: "type == 'github.pr.merged' && !repo_private",
  label: "",
  source: "",
  publicKind: "",
  priority: "90",
  aggregate: false,
  groupBy: "",
  allowPrivate: false,
};

interface DraftMute {
  readonly name: string;
  readonly expr: string;
  readonly until: string;
  readonly reason: string;
}

const INITIAL_DRAFT_MUTE: DraftMute = {
  name: "",
  expr: "",
  until: "",
  reason: "",
};

function makeId(prefix: string): string {
  return `${prefix}-${Date.now().toString(36)}`;
}

export function FleetStreamPanel(props: FleetStreamPanelProps): React.ReactElement | null {
  const { onRefreshEvents, onToast } = props;

  const [streamData, setStreamData] = useState<FleetStreamResponse | null>(null);
  const [draftConfig, setDraftConfig] = useState<FleetStreamConfig | null>(null);
  const [preview, setPreview] = useState<FleetStreamPreview | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [draftRule, setDraftRule] = useState<DraftStreamRule>(INITIAL_DRAFT_RULE);
  const [draftMute, setDraftMute] = useState<DraftMute>(INITIAL_DRAFT_MUTE);

  const loadStream = useCallback(async () => {
    setLoading(true);

    try {
      const res = await getFleetEventStream();
      setStreamData(res);

      if (res.available && res.config !== undefined) {
        setDraftConfig(res.config);
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to load Fleet expr stream.");
    } finally {
      setLoading(false);
    }
  }, [onToast]);

  useEffect(() => {
    void loadStream();
  }, [loadStream]);

  async function handlePreview(): Promise<void> {
    if (draftConfig === null) {
      return;
    }

    setBusy(true);

    try {
      const res = await previewFleetEventStream(draftConfig);
      setPreview(res);
      onToast(
        `Preview evaluated ${String(res.evaluated)} Fleet events (${String(res.projected)} projected).`,
      );
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to preview Fleet stream.");
    } finally {
      setBusy(false);
    }
  }

  async function handleSaveAndReplay(): Promise<void> {
    if (draftConfig === null) {
      return;
    }

    setBusy(true);

    try {
      const res = await saveFleetEventStream(draftConfig, true);
      setStreamData(res);

      if (res.config !== undefined) {
        setDraftConfig(res.config);
      }

      setPreview(null);
      await onRefreshEvents();

      const replay = res.replay;

      if (replay !== undefined) {
        onToast(
          `Saved Fleet expr stream and replayed ${String(replay.evaluated)} events (${String(replay.upserted)} upserted, ${String(replay.deleted)} removed).`,
        );
      } else {
        onToast("Saved Fleet expr stream configuration.");
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to save Fleet stream.");
    } finally {
      setBusy(false);
    }
  }

  async function handleReset(): Promise<void> {
    setBusy(true);

    try {
      const res = await resetFleetEventStream(true);
      setStreamData(res);

      if (res.config !== undefined) {
        setDraftConfig(res.config);
      }

      setPreview(null);
      await onRefreshEvents();
      onToast("Reset Fleet stream override back to manifest defaults.");
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to reset Fleet stream.");
    } finally {
      setBusy(false);
    }
  }

  function addDraftRule(e: React.FormEvent): void {
    e.preventDefault();

    if (draftConfig === null) {
      return;
    }

    const cleanName = draftRule.name.trim();
    const cleanExpr = draftRule.expr.trim();

    if (cleanName.length === 0 || cleanExpr.length === 0) {
      onToast("Rule name and expr filter are required.");

      return;
    }

    const parsedPriority = Number.parseInt(draftRule.priority, 10);

    const nextRule: FleetStreamRule = {
      id: makeId("rule"),
      name: cleanName,
      enabled: true,
      priority: Number.isFinite(parsedPriority) ? parsedPriority : 50,
      action: draftRule.action,
      expr: cleanExpr,
      allow_private: draftRule.allowPrivate,
      public_kind: draftRule.publicKind.trim() || undefined,
      label: draftRule.label.trim() || undefined,
      source: draftRule.source.trim() || undefined,
      aggregate: draftRule.aggregate,
      group_by: draftRule.groupBy.trim() || undefined,
      tags: undefined,
    };

    setDraftConfig({
      ...draftConfig,
      rules: [nextRule, ...draftConfig.rules],
    });
    setDraftRule(INITIAL_DRAFT_RULE);
  }

  function toggleRuleEnabled(id: string): void {
    if (draftConfig === null) {
      return;
    }

    const nextRules: FleetStreamRule[] = [];

    for (const r of draftConfig.rules) {
      if (r.id === id) {
        nextRules.push({ ...r, enabled: !r.enabled });
      } else {
        nextRules.push(r);
      }
    }

    setDraftConfig({ ...draftConfig, rules: nextRules });
  }

  function removeRule(id: string): void {
    if (draftConfig === null) {
      return;
    }

    const nextRules: FleetStreamRule[] = [];

    for (const r of draftConfig.rules) {
      if (r.id !== id) {
        nextRules.push(r);
      }
    }

    setDraftConfig({ ...draftConfig, rules: nextRules });
  }

  function addDraftMute(e: React.FormEvent): void {
    e.preventDefault();

    if (draftConfig === null) {
      return;
    }

    const cleanExpr = draftMute.expr.trim();

    if (cleanExpr.length === 0) {
      onToast("Mute expr expression is required.");

      return;
    }

    const nextMute: FleetStreamMute = {
      id: makeId("mute"),
      name: draftMute.name.trim() || undefined,
      expr: cleanExpr,
      until: draftMute.until.trim() || undefined,
      reason: draftMute.reason.trim() || undefined,
    };

    const currentMutes = draftConfig.mutes ?? [];

    setDraftConfig({
      ...draftConfig,
      mutes: [nextMute, ...currentMutes],
    });
    setDraftMute(INITIAL_DRAFT_MUTE);
  }

  function removeMute(id: string): void {
    if (draftConfig === null) {
      return;
    }

    const nextMutes: FleetStreamMute[] = [];

    for (const m of draftConfig.mutes ?? []) {
      if (m.id !== id) {
        nextMutes.push(m);
      }
    }

    setDraftConfig({ ...draftConfig, mutes: nextMutes });
  }

  if (loading) {
    return (
      <div className="rounded-lg border border-border bg-card p-3 text-xs text-muted-foreground">
        Loading Fleet `expr` stream configuration...
      </div>
    );
  }

  if (streamData === null || !streamData.available || draftConfig === null) {
    return (
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card/70 px-3 py-2 text-xs text-muted-foreground">
        <span>
          Fleet <code>expr</code> stream unavailable ({streamData?.reason ?? "offline"}). Local
          fallback rules remain active.
        </span>
        <button
          type="button"
          onClick={() => void loadStream()}
          className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary"
        >
          <RefreshCw className="h-3 w-3" />
          Retry
        </button>
      </div>
    );
  }

  const categories = streamData.observed_categories ?? [];
  const mutes = draftConfig.mutes ?? [];

  return (
    <section className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-md">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-sm font-bold text-primary">Fleet Stream (expr-lang)</h2>
            <span className="rounded border border-border bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-input">
              {streamData.has_override ? "Override Active" : "Manifest Defaults"}
            </span>
          </div>
          <p className="mt-0.5 text-xs text-muted-foreground">
            Filter, mute, coalesce bursts, and format public fields on Fleet before delivery.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            disabled={busy}
            onClick={() => void handlePreview()}
            className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
          >
            <Play className="h-3 w-3" />
            Preview
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => void handleSaveAndReplay()}
            className="inline-flex items-center gap-1 rounded bg-primary px-2.5 py-1 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            <Save className="h-3 w-3" />
            Save &amp; Replay
          </button>
          {streamData.has_override && (
            <button
              type="button"
              disabled={busy}
              onClick={() => void handleReset()}
              className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-popover-foreground hover:border-destructive disabled:opacity-50"
            >
              <RotateCcw className="h-3 w-3" />
              Reset Defaults
            </button>
          )}
        </div>
      </div>

      {categories.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
          <span className="font-semibold text-muted-foreground">Observed Fleet Bus:</span>
          {categories.slice(0, 12).map((cat) => (
            <button
              key={`${cat.source}:${cat.type}`}
              type="button"
              onClick={() =>
                setDraftRule({
                  ...draftRule,
                  name: draftRule.name || `${cat.source} ${cat.type}`,
                  expr: `type == '${cat.type}' && !repo_private`,
                })
              }
              className="rounded border border-border bg-popover px-2 py-0.5 font-mono text-[10px] text-popover-foreground hover:border-primary hover:text-primary"
            >
              {cat.type} ({String(cat.count)})
            </button>
          ))}
        </div>
      )}

      <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
        <div className="space-y-2 rounded border border-border bg-popover/40 p-3 text-xs">
          <p className="font-semibold text-input">
            Stream Rules ({String(draftConfig.rules.length)})
          </p>

          <form onSubmit={addDraftRule} className="space-y-2 rounded border border-border p-2">
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
              <input
                type="text"
                placeholder="Rule name"
                value={draftRule.name}
                onChange={(e) => setDraftRule({ ...draftRule, name: e.target.value })}
                className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
              />
              <select
                aria-label="Stream rule action"
                value={draftRule.action}
                onChange={(e) =>
                  setDraftRule({
                    ...draftRule,
                    action: e.target.value === "mute" ? "mute" : "allow",
                  })
                }
                className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
              >
                <option value="allow">allow (publish)</option>
                <option value="mute">mute (drop)</option>
              </select>
              <input
                type="number"
                placeholder="Priority"
                value={draftRule.priority}
                onChange={(e) => setDraftRule({ ...draftRule, priority: e.target.value })}
                className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
              />
            </div>
            <input
              type="text"
              placeholder="expr filter (e.g. type == 'github.pr.merged' && !repo_private)"
              value={draftRule.expr}
              onChange={(e) => setDraftRule({ ...draftRule, expr: e.target.value })}
              className="w-full rounded border border-border bg-popover px-2 py-1 font-mono text-[11px] text-popover-foreground"
            />
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              <input
                type="text"
                placeholder="Label"
                value={draftRule.label}
                onChange={(e) => setDraftRule({ ...draftRule, label: e.target.value })}
                className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
              />
              <input
                type="text"
                placeholder="Source label"
                value={draftRule.source}
                onChange={(e) => setDraftRule({ ...draftRule, source: e.target.value })}
                className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
              />
              <input
                type="text"
                placeholder="Kind (code/post)"
                value={draftRule.publicKind}
                onChange={(e) => setDraftRule({ ...draftRule, publicKind: e.target.value })}
                className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
              />
              <input
                type="text"
                placeholder="group_by (repo)"
                value={draftRule.groupBy}
                onChange={(e) => setDraftRule({ ...draftRule, groupBy: e.target.value })}
                className="rounded border border-border bg-popover px-2 py-1 font-mono text-[11px] text-popover-foreground"
              />
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-3 text-[11px] text-muted-foreground">
                <label className="inline-flex items-center gap-1">
                  <input
                    type="checkbox"
                    checked={draftRule.aggregate}
                    onChange={(e) => setDraftRule({ ...draftRule, aggregate: e.target.checked })}
                  />
                  Aggregate bursts
                </label>
                <label className="inline-flex items-center gap-1">
                  <input
                    type="checkbox"
                    checked={draftRule.allowPrivate}
                    onChange={(e) => setDraftRule({ ...draftRule, allowPrivate: e.target.checked })}
                  />
                  Allow private
                </label>
              </div>
              <button
                type="submit"
                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary"
              >
                <Plus className="h-3 w-3" />
                Add Rule
              </button>
            </div>
          </form>

          <div className="max-h-56 space-y-1.5 overflow-y-auto">
            {draftConfig.rules.map((r) => (
              <div
                key={r.id}
                className="flex items-start justify-between gap-2 rounded border border-border bg-background/60 p-2"
              >
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <button
                      type="button"
                      onClick={() => toggleRuleEnabled(r.id)}
                      className={`rounded border px-1.5 py-0.5 text-[10px] font-semibold ${
                        r.enabled
                          ? "border-success text-success"
                          : "border-border text-muted-foreground"
                      }`}
                    >
                      {r.enabled ? r.action : "paused"}
                    </button>
                    <span className="truncate font-semibold text-input">{r.name}</span>
                    {r.aggregate && (
                      <span className="rounded bg-popover px-1 py-0.5 text-[10px] text-primary">
                        digest
                      </span>
                    )}
                  </div>
                  <p className="break-all font-mono text-[10px] text-muted-foreground">{r.expr}</p>
                </div>
                <button
                  type="button"
                  aria-label={`Remove ${r.name}`}
                  onClick={() => removeRule(r.id)}
                  className="shrink-0 rounded border border-border bg-popover p-1 text-destructive hover:border-destructive"
                >
                  <Trash2 className="h-3 w-3" />
                </button>
              </div>
            ))}
          </div>
        </div>

        <div className="space-y-2 rounded border border-border bg-popover/40 p-3 text-xs">
          <div className="flex items-center gap-1.5">
            <VolumeX className="h-3.5 w-3.5 text-primary" />
            <p className="font-semibold text-input">Mutes ({String(mutes.length)})</p>
          </div>

          <form onSubmit={addDraftMute} className="space-y-2 rounded border border-border p-2">
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <input
                type="text"
                placeholder="Mute label"
                value={draftMute.name}
                onChange={(e) => setDraftMute({ ...draftMute, name: e.target.value })}
                className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
              />
              <input
                type="text"
                placeholder="Until RFC3339 (optional)"
                value={draftMute.until}
                onChange={(e) => setDraftMute({ ...draftMute, until: e.target.value })}
                className="rounded border border-border bg-popover px-2 py-1 font-mono text-[11px] text-popover-foreground"
              />
            </div>
            <input
              type="text"
              placeholder="Mute expr (e.g. repo == 'owner/noisy-repo')"
              value={draftMute.expr}
              onChange={(e) => setDraftMute({ ...draftMute, expr: e.target.value })}
              className="w-full rounded border border-border bg-popover px-2 py-1 font-mono text-[11px] text-popover-foreground"
            />
            <div className="flex items-center gap-2">
              <input
                type="text"
                placeholder="Reason (optional)"
                value={draftMute.reason}
                onChange={(e) => setDraftMute({ ...draftMute, reason: e.target.value })}
                className="min-w-0 flex-1 rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
              />
              <button
                type="submit"
                className="inline-flex shrink-0 items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary"
              >
                <Plus className="h-3 w-3" />
                Add Mute
              </button>
            </div>
          </form>

          <div className="max-h-36 space-y-1.5 overflow-y-auto">
            {mutes.length === 0 ? (
              <p className="text-[11px] text-muted-foreground">No stream mutes configured.</p>
            ) : (
              mutes.map((m) => (
                <div
                  key={m.id}
                  className="flex items-start justify-between gap-2 rounded border border-border bg-background/60 p-2"
                >
                  <div className="min-w-0 flex-1 space-y-0.5">
                    <span className="font-semibold text-input">{m.name || m.id}</span>
                    <p className="break-all font-mono text-[10px] text-muted-foreground">
                      {m.expr}
                    </p>
                    {m.until && (
                      <p className="text-[10px] text-muted-foreground">Until {m.until}</p>
                    )}
                  </div>
                  <button
                    type="button"
                    aria-label={`Remove mute ${m.name || m.id}`}
                    onClick={() => removeMute(m.id)}
                    className="shrink-0 rounded border border-border bg-popover p-1 text-destructive hover:border-destructive"
                  >
                    <Trash2 className="h-3 w-3" />
                  </button>
                </div>
              ))
            )}
          </div>

          {preview !== null && (
            <div className="space-y-1.5 rounded border border-primary/40 bg-background/80 p-2">
              <p className="text-[11px] font-semibold text-primary">
                Preview: {String(preview.projected)} projected from {String(preview.evaluated)} bus
                events
              </p>
              <div className="max-h-32 space-y-1 overflow-y-auto">
                {preview.items.slice(0, 5).map((item) => (
                  <div key={item.id} className="truncate text-[11px] text-input">
                    <span className="font-semibold text-primary">
                      {item.displayLabel ?? item.kind}:
                    </span>{" "}
                    {item.title}
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>
      </div>
    </section>
  );
}
