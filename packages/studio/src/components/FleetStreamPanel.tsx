import React, { useCallback, useEffect, useRef, useState } from "react";
import { Pencil, Play, Plus, RefreshCw, RotateCcw, Save, Trash2, VolumeX, X } from "lucide-react";

import {
  getFleetEventStream,
  previewFleetEventStream,
  resetFleetEventStream,
  saveFleetEventStream,
  validateStreamExpr,
} from "../api/client.js";
import type {
  FleetStreamConfig,
  FleetStreamMute,
  FleetStreamPreview,
  FleetStreamResponse,
  FleetStreamRule,
} from "../api/schema.js";

const PROMOTE_THOUGHT_TAG = "promote:thought";

export interface FleetStreamPanelProps {
  readonly onRefreshEvents: () => Promise<void>;
  readonly onToast: (message: string) => void;
  readonly className?: string | undefined;
}

type SecondaryTab = "mutes" | "rules";

interface BuiltinPublicSource {
  readonly id: string;
  readonly title: string;
  readonly description: string;
  readonly supportsAutoThought: boolean;
  readonly canonicalRule: FleetStreamRule;
}

const BUILTIN_PUBLIC_SOURCES: readonly BuiltinPublicSource[] = [
  {
    id: "public-github-pr-merged",
    title: "GitHub Merged PRs",
    description: "Merged pull requests on public repositories",
    supportsAutoThought: false,
    canonicalRule: {
      id: "public-github-pr-merged",
      name: "Merged Pull Requests",
      enabled: true,
      priority: 100,
      action: "allow",
      expr: "type in ['github.pr.merged', 'github.pull_request.merged'] && !repo_private",
      allow_private: false,
      public_kind: "code",
      label: "Merged PR",
      source: "GitHub",
      aggregate: false,
      group_by: undefined,
      tags: undefined,
    },
  },
  {
    id: "public-github-release",
    title: "GitHub Releases",
    description: "Published releases on public repositories",
    supportsAutoThought: false,
    canonicalRule: {
      id: "public-github-release",
      name: "GitHub Releases",
      enabled: true,
      priority: 95,
      action: "allow",
      expr: "type in ['github.release', 'github.release.published'] && !repo_private",
      allow_private: false,
      public_kind: "release",
      label: "Release",
      source: "GitHub",
      aggregate: false,
      group_by: undefined,
      tags: undefined,
    },
  },
  {
    id: "public-bluesky-post",
    title: "Bluesky Posts",
    description: "Posts pulled from your Bluesky account",
    supportsAutoThought: true,
    canonicalRule: {
      id: "public-bluesky-post",
      name: "Bluesky Posts",
      enabled: true,
      priority: 90,
      action: "allow",
      expr: "type == 'bluesky.post'",
      allow_private: false,
      public_kind: "post",
      label: "Post",
      source: "Bluesky",
      aggregate: false,
      group_by: undefined,
      tags: undefined,
    },
  },
  {
    id: "public-bigboi-post",
    title: "Blog Posts",
    description: "Published blog posts from Big Boi",
    supportsAutoThought: false,
    canonicalRule: {
      id: "public-bigboi-post",
      name: "Published Posts",
      enabled: true,
      priority: 85,
      action: "allow",
      expr: "type == 'bigboi.post.published'",
      allow_private: false,
      public_kind: "post",
      label: "Published",
      source: "Blog",
      aggregate: false,
      group_by: undefined,
      tags: undefined,
    },
  },
  {
    id: "public-bigboi-doc",
    title: "Notes & Docs",
    description: "Published docs and notes",
    supportsAutoThought: false,
    canonicalRule: {
      id: "public-bigboi-doc",
      name: "Published Docs",
      enabled: true,
      priority: 80,
      action: "allow",
      expr: "type == 'bigboi.doc.published'",
      allow_private: false,
      public_kind: "note",
      label: "Updated Note",
      source: "Notes",
      aggregate: false,
      group_by: undefined,
      tags: undefined,
    },
  },
];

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
  readonly promoteToThought: boolean;
  readonly extraTags: readonly string[] | undefined;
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
  promoteToThought: false,
  extraTags: undefined,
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

function hasPromoteThoughtTag(tags: readonly string[] | undefined): boolean {
  if (tags === undefined) {
    return false;
  }

  for (const tag of tags) {
    if (tag.trim().toLowerCase() === PROMOTE_THOUGHT_TAG) {
      return true;
    }
  }

  return false;
}

function stripPromoteThoughtTag(tags: readonly string[] | undefined): string[] {
  const out: string[] = [];

  if (tags === undefined) {
    return out;
  }

  for (const tag of tags) {
    const trimmed = tag.trim();

    if (trimmed.length > 0 && trimmed.toLowerCase() !== PROMOTE_THOUGHT_TAG) {
      out.push(trimmed);
    }
  }

  return out;
}

function mergeRuleTags(
  baseTags: readonly string[] | undefined,
  promoteToThought: boolean,
): string[] | undefined {
  const nextTags = stripPromoteThoughtTag(baseTags);

  if (promoteToThought) {
    nextTags.push(PROMOTE_THOUGHT_TAG);
  }

  return nextTags.length > 0 ? nextTags : undefined;
}

function findRuleById(rules: readonly FleetStreamRule[], id: string): FleetStreamRule | undefined {
  for (const r of rules) {
    if (r.id === id) {
      return r;
    }
  }

  return undefined;
}

type ExprCheckStatus = "idle" | "checking" | "valid" | "invalid";

interface ExprCheckState {
  readonly status: ExprCheckStatus;
  readonly error?: string | undefined;
  readonly hint?: string | undefined;
}

const EXPR_FIELDS_HELPER =
  "Fields: type, source, repo, repo_private, actor, title, summary, tags · Use backticks `...` for regexes";

function renderExprFeedback(check: ExprCheckState): React.ReactElement {
  return (
    <div className="space-y-0.5 text-[11px]">
      {check.status === "checking" && <p className="text-muted-foreground">Validating expr...</p>}
      {check.status === "valid" && <p className="text-success">Valid expr</p>}
      {check.status === "invalid" && (
        <div className="space-y-0.5 text-destructive">
          <p className="break-words font-mono text-[10px]">{check.error}</p>
          {check.hint !== undefined && check.hint.length > 0 && (
            <p className="text-[11px]">{check.hint}</p>
          )}
        </div>
      )}
      <p className="text-[10px] text-muted-foreground">{EXPR_FIELDS_HELPER}</p>
    </div>
  );
}

export function FleetStreamPanel(props: FleetStreamPanelProps): React.ReactElement {
  const { onRefreshEvents, onToast, className } = props;

  const [streamData, setStreamData] = useState<FleetStreamResponse | null>(null);
  const [draftConfig, setDraftConfig] = useState<FleetStreamConfig | null>(null);
  const [preview, setPreview] = useState<FleetStreamPreview | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [subTab, setSubTab] = useState<SecondaryTab>("mutes");
  const [editingRuleId, setEditingRuleId] = useState<string | null>(null);
  const [draftRule, setDraftRule] = useState<DraftStreamRule>(INITIAL_DRAFT_RULE);
  const [draftMute, setDraftMute] = useState<DraftMute>(INITIAL_DRAFT_MUTE);
  const [ruleExprCheck, setRuleExprCheck] = useState<ExprCheckState>({ status: "idle" });
  const [muteExprCheck, setMuteExprCheck] = useState<ExprCheckState>({ status: "idle" });
  const onToastRef = useRef(onToast);
  onToastRef.current = onToast;
  const hasLoadedConfigRef = useRef(false);

  useEffect(() => {
    const trimmed = draftRule.expr.trim();

    if (trimmed.length === 0) {
      setRuleExprCheck({ status: "idle" });

      return;
    }

    let cancelled = false;
    setRuleExprCheck({ status: "checking" });

    const timer = window.setTimeout(() => {
      void validateStreamExpr(trimmed)
        .then((res) => {
          if (cancelled) {
            return;
          }

          if (res.valid) {
            setRuleExprCheck({ status: "valid" });
          } else {
            setRuleExprCheck({ status: "invalid", error: res.error, hint: res.hint });
          }
        })
        .catch(() => {
          if (!cancelled) {
            setRuleExprCheck({ status: "idle" });
          }
        });
    }, 250);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [draftRule.expr]);

  useEffect(() => {
    const trimmedExpr = draftMute.expr.trim();
    const trimmedUntil = draftMute.until.trim();

    if (trimmedExpr.length === 0) {
      setMuteExprCheck({ status: "idle" });

      return;
    }

    let cancelled = false;
    setMuteExprCheck({ status: "checking" });

    const timer = window.setTimeout(() => {
      void validateStreamExpr(trimmedExpr, trimmedUntil)
        .then((res) => {
          if (cancelled) {
            return;
          }

          if (res.valid) {
            setMuteExprCheck({ status: "valid" });
          } else {
            setMuteExprCheck({ status: "invalid", error: res.error, hint: res.hint });
          }
        })
        .catch(() => {
          if (!cancelled) {
            setMuteExprCheck({ status: "idle" });
          }
        });
    }, 250);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [draftMute.expr, draftMute.until]);

  const loadStream = useCallback(async (forceReset = false) => {
    setLoading(true);

    try {
      const res = await getFleetEventStream();
      setStreamData(res);

      if (res.available && res.config !== undefined) {
        const loadedConfig = res.config;

        if (forceReset || !hasLoadedConfigRef.current) {
          setDraftConfig(loadedConfig);
          setDirty(false);
          hasLoadedConfigRef.current = true;
        }
      }
    } catch (err) {
      onToastRef.current(
        err instanceof Error ? err.message : "Failed to load Fleet stream settings.",
      );
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadStream(false);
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
      onToast(err instanceof Error ? err.message : "Failed to preview public stream.");
    } finally {
      setBusy(false);
    }
  }

  async function handleSaveAndSync(): Promise<void> {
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

      setDirty(false);
      setPreview(null);
      await onRefreshEvents();

      const replay = res.replay;

      if (replay !== undefined) {
        onToast(
          `Saved and synced ${String(replay.upserted)} public items (${String(replay.deleted)} removed from ${String(replay.evaluated)} events).`,
        );
      } else {
        onToast("Saved public stream settings.");
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to save public stream settings.");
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

      setDirty(false);
      setEditingRuleId(null);
      setDraftRule(INITIAL_DRAFT_RULE);
      setPreview(null);
      await onRefreshEvents();
      onToast("Reset public stream settings to manifest defaults.");
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to reset public stream settings.");
    } finally {
      setBusy(false);
    }
  }

  function toggleBuiltinSource(src: BuiltinPublicSource): void {
    if (draftConfig === null) {
      return;
    }

    const existing = findRuleById(draftConfig.rules, src.id);

    if (existing === undefined) {
      setDraftConfig({
        ...draftConfig,
        rules: [...draftConfig.rules, { ...src.canonicalRule, enabled: true }],
      });
      setDirty(true);

      return;
    }

    const nextRules: FleetStreamRule[] = [];

    for (const r of draftConfig.rules) {
      if (r.id === src.id) {
        nextRules.push({ ...r, enabled: !r.enabled });
      } else {
        nextRules.push(r);
      }
    }

    setDraftConfig({ ...draftConfig, rules: nextRules });
    setDirty(true);
  }

  function toggleSourceAutoThought(src: BuiltinPublicSource): void {
    if (draftConfig === null) {
      return;
    }

    const existing = findRuleById(draftConfig.rules, src.id);

    if (existing === undefined) {
      setDraftConfig({
        ...draftConfig,
        rules: [
          ...draftConfig.rules,
          {
            ...src.canonicalRule,
            enabled: true,
            tags: [PROMOTE_THOUGHT_TAG],
          },
        ],
      });
      setDirty(true);

      return;
    }

    const nextPromote = !hasPromoteThoughtTag(existing.tags);
    const nextTags = mergeRuleTags(existing.tags, nextPromote);
    const nextRules: FleetStreamRule[] = [];

    for (const r of draftConfig.rules) {
      if (r.id === src.id) {
        nextRules.push({ ...r, tags: nextTags });
      } else {
        nextRules.push(r);
      }
    }

    setDraftConfig({ ...draftConfig, rules: nextRules });
    setDirty(true);
  }

  function toggleExcludePrivate(): void {
    if (draftConfig === null) {
      return;
    }

    setDraftConfig({
      ...draftConfig,
      exclude_private: !draftConfig.exclude_private,
    });
    setDirty(true);
  }

  function startEditRule(rule: FleetStreamRule): void {
    setSubTab("rules");
    setEditingRuleId(rule.id);
    setDraftRule({
      name: rule.name,
      action: rule.action,
      expr: rule.expr,
      label: rule.label ?? "",
      source: rule.source ?? "",
      publicKind: rule.public_kind ?? "",
      priority: String(rule.priority),
      aggregate: rule.aggregate,
      groupBy: rule.group_by ?? "",
      allowPrivate: rule.allow_private,
      promoteToThought: hasPromoteThoughtTag(rule.tags),
      extraTags: stripPromoteThoughtTag(rule.tags),
    });
  }

  function cancelEditRule(): void {
    setEditingRuleId(null);
    setDraftRule(INITIAL_DRAFT_RULE);
  }

  async function saveDraftRule(e: React.FormEvent): Promise<void> {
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

    try {
      const check = await validateStreamExpr(cleanExpr);

      if (!check.valid) {
        setRuleExprCheck({ status: "invalid", error: check.error, hint: check.hint });
        onToast(check.error ?? "Invalid expr expression.");

        return;
      }

      setRuleExprCheck({ status: "valid" });
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to validate expr expression.");

      return;
    }

    const parsedPriority = Number.parseInt(draftRule.priority, 10);
    const ruleTags = mergeRuleTags(draftRule.extraTags, draftRule.promoteToThought);

    if (editingRuleId !== null) {
      const nextRules: FleetStreamRule[] = [];

      for (const existing of draftConfig.rules) {
        if (existing.id === editingRuleId) {
          nextRules.push({
            id: existing.id,
            name: cleanName,
            enabled: existing.enabled,
            priority: Number.isFinite(parsedPriority) ? parsedPriority : 50,
            action: draftRule.action,
            expr: cleanExpr,
            allow_private: draftRule.allowPrivate,
            public_kind: draftRule.publicKind.trim() || undefined,
            label: draftRule.label.trim() || undefined,
            source: draftRule.source.trim() || undefined,
            aggregate: draftRule.aggregate,
            group_by: draftRule.groupBy.trim() || undefined,
            tags: ruleTags,
          });
        } else {
          nextRules.push(existing);
        }
      }

      setDraftConfig({ ...draftConfig, rules: nextRules });
      setEditingRuleId(null);
      setDraftRule(INITIAL_DRAFT_RULE);
      setDirty(true);

      return;
    }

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
      tags: ruleTags,
    };

    setDraftConfig({
      ...draftConfig,
      rules: [nextRule, ...draftConfig.rules],
    });
    setDraftRule(INITIAL_DRAFT_RULE);
    setDirty(true);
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
    setDirty(true);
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

    if (editingRuleId === id) {
      setEditingRuleId(null);
      setDraftRule(INITIAL_DRAFT_RULE);
    }

    setDraftConfig({ ...draftConfig, rules: nextRules });
    setDirty(true);
  }

  async function addDraftMute(e: React.FormEvent): Promise<void> {
    e.preventDefault();

    if (draftConfig === null) {
      return;
    }

    const cleanExpr = draftMute.expr.trim();
    const cleanUntil = draftMute.until.trim();

    if (cleanExpr.length === 0) {
      onToast("Mute expr expression is required.");

      return;
    }

    try {
      const check = await validateStreamExpr(cleanExpr, cleanUntil);

      if (!check.valid) {
        setMuteExprCheck({ status: "invalid", error: check.error, hint: check.hint });
        onToast(check.error ?? "Invalid mute expr expression.");

        return;
      }

      setMuteExprCheck({ status: "valid" });
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to validate mute expr expression.");

      return;
    }

    const nextMute: FleetStreamMute = {
      id: makeId("mute"),
      name: draftMute.name.trim() || undefined,
      expr: cleanExpr,
      until: cleanUntil || undefined,
      reason: draftMute.reason.trim() || undefined,
    };

    const currentMutes = draftConfig.mutes ?? [];

    setDraftConfig({
      ...draftConfig,
      mutes: [nextMute, ...currentMutes],
    });
    setDraftMute(INITIAL_DRAFT_MUTE);
    setDirty(true);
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
    setDirty(true);
  }

  if (loading) {
    return (
      <section
        className={`rounded-lg border border-border bg-card p-4 text-xs text-muted-foreground shadow-md ${className ?? ""}`}
      >
        Loading public stream settings from Fleet...
      </section>
    );
  }

  if (streamData === null || !streamData.available || draftConfig === null) {
    return (
      <section
        className={`min-w-0 space-y-3 rounded-lg border border-border bg-card p-4 shadow-md ${className ?? ""}`}
      >
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-sm font-bold text-primary">What Goes Public</h2>
              <span className="rounded border border-destructive/50 bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-destructive">
                Fleet Not Connected
              </span>
            </div>
            <p className="mt-1 text-xs text-muted-foreground">
              {streamData?.reason ?? "Could not reach Fleet plugin stream API."}
            </p>
          </div>
          <button
            type="button"
            onClick={() => void loadStream(true)}
            className="inline-flex shrink-0 items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-popover-foreground hover:border-primary"
          >
            <RefreshCw className="h-3 w-3" />
            Retry
          </button>
        </div>
        <p className="rounded border border-dashed border-border bg-background/50 p-3 text-xs text-muted-foreground">
          Upgrade Fleet and Big Boi on your lighthouse host to configure public stream rules here.
          You can still publish, hide, delete, or promote stored events individually on the right.
        </p>
      </section>
    );
  }

  const categories = streamData.observed_categories ?? [];
  const mutes = draftConfig.mutes ?? [];

  return (
    <section
      className={`min-w-0 space-y-4 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md ${className ?? ""}`}
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-sm font-bold text-primary">What Goes Public</h2>
            <span className="rounded border border-border bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-input">
              {streamData.has_override ? "Custom Override" : "Manifest Defaults"}
            </span>
            {dirty && (
              <span className="rounded border border-primary/60 bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-primary">
                Unsaved changes
              </span>
            )}
          </div>
          <p className="mt-0.5 text-xs text-muted-foreground">
            Choose which Fleet activity publishes to datbdo.com and how noisy sources are muted.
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
            onClick={() => void handleSaveAndSync()}
            className="inline-flex items-center gap-1 rounded bg-primary px-2.5 py-1 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            <Save className="h-3 w-3" />
            Save &amp; Sync
          </button>
          {streamData.has_override && (
            <button
              type="button"
              disabled={busy}
              onClick={() => void handleReset()}
              className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-popover-foreground hover:border-destructive disabled:opacity-50"
            >
              <RotateCcw className="h-3 w-3" />
              Reset
            </button>
          )}
        </div>
      </div>

      <div className="space-y-2">
        <div className="space-y-1.5">
          {BUILTIN_PUBLIC_SOURCES.map((src) => {
            const rule = findRuleById(draftConfig.rules, src.id);
            const isEnabled = rule !== undefined && rule.enabled;
            const autoThought = rule !== undefined && hasPromoteThoughtTag(rule.tags);

            return (
              <div
                key={src.id}
                className="flex flex-wrap items-center justify-between gap-2 rounded border border-border bg-background/60 px-3 py-2 text-xs"
              >
                <label className="flex min-w-0 flex-1 cursor-pointer items-start gap-2.5">
                  <input
                    type="checkbox"
                    checked={isEnabled}
                    onChange={() => toggleBuiltinSource(src)}
                    className="mt-0.5 h-3.5 w-3.5 shrink-0 accent-primary"
                  />
                  <span className="min-w-0">
                    <span className="block font-semibold text-input">{src.title}</span>
                    <span className="block text-[11px] text-muted-foreground">
                      {src.description}
                    </span>
                  </span>
                </label>

                <div className="flex shrink-0 items-center gap-2">
                  {src.supportsAutoThought && (
                    <label className="inline-flex cursor-pointer items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] text-popover-foreground">
                      <input
                        type="checkbox"
                        checked={autoThought}
                        onChange={() => toggleSourceAutoThought(src)}
                        className="accent-primary"
                      />
                      Auto-post as Thought
                    </label>
                  )}
                  <span
                    className={`rounded border px-1.5 py-0.5 text-[10px] font-semibold ${
                      isEnabled
                        ? "border-success text-success"
                        : "border-border text-muted-foreground"
                    }`}
                  >
                    {isEnabled ? "Public" : "Off"}
                  </span>
                </div>
              </div>
            );
          })}
        </div>

        <label className="flex cursor-pointer items-center justify-between gap-2 rounded border border-border bg-popover/40 px-3 py-2 text-xs">
          <span>
            <span className="font-semibold text-input">Exclude private repositories</span>
            <span className="block text-[11px] text-muted-foreground">
              Never publish events from private GitHub repositories unless explicitly allowed.
            </span>
          </span>
          <input
            type="checkbox"
            checked={draftConfig.exclude_private}
            onChange={toggleExcludePrivate}
            className="h-3.5 w-3.5 shrink-0 accent-primary"
          />
        </label>
      </div>

      <div className="border-t border-border pt-3">
        <div className="mb-3 inline-flex items-center gap-1 rounded border border-border bg-popover/60 p-0.5 text-[11px]">
          <button
            type="button"
            onClick={() => setSubTab("mutes")}
            className={`inline-flex items-center gap-1 rounded px-2.5 py-1 font-semibold ${
              subTab === "mutes"
                ? "bg-muted text-primary"
                : "text-muted-foreground hover:text-primary"
            }`}
          >
            <VolumeX className="h-3 w-3" />
            Muted ({String(mutes.length)})
          </button>
          <button
            type="button"
            onClick={() => setSubTab("rules")}
            className={`rounded px-2.5 py-1 font-semibold ${
              subTab === "rules"
                ? "bg-muted text-primary"
                : "text-muted-foreground hover:text-primary"
            }`}
          >
            Advanced expr Rules ({String(draftConfig.rules.length)})
          </button>
        </div>

        {subTab === "mutes" ? (
          <div className="space-y-3 text-xs">
            <form
              onSubmit={(e) => void addDraftMute(e)}
              className="space-y-2 rounded border border-border p-3"
            >
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                <input
                  type="text"
                  placeholder="Mute label (e.g. Dependabot)"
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
              {renderExprFeedback(muteExprCheck)}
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
                  disabled={
                    busy ||
                    muteExprCheck.status === "invalid" ||
                    muteExprCheck.status === "checking"
                  }
                  className="inline-flex shrink-0 items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                >
                  <Plus className="h-3 w-3" />
                  Add Mute
                </button>
              </div>
            </form>

            <div className="max-h-56 space-y-1.5 overflow-y-auto">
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
                      {m.reason && <p className="text-[10px] text-muted-foreground">{m.reason}</p>}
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
          </div>
        ) : (
          <div className="space-y-3 text-xs">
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

            <form
              onSubmit={(e) => void saveDraftRule(e)}
              className="space-y-2 rounded border border-border p-3"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-semibold text-input">
                  {editingRuleId !== null ? "Edit expr Rule" : "New Custom expr Rule"}
                </span>
                {editingRuleId !== null && (
                  <button
                    type="button"
                    onClick={cancelEditRule}
                    className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] text-popover-foreground hover:border-primary"
                  >
                    <X className="h-3 w-3" />
                    Cancel Edit
                  </button>
                )}
              </div>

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
              {renderExprFeedback(ruleExprCheck)}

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
                <div className="flex flex-wrap items-center gap-3 text-[11px] text-muted-foreground">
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
                      onChange={(e) =>
                        setDraftRule({ ...draftRule, allowPrivate: e.target.checked })
                      }
                    />
                    Allow private
                  </label>
                  <label className="inline-flex items-center gap-1">
                    <input
                      type="checkbox"
                      checked={draftRule.promoteToThought}
                      onChange={(e) =>
                        setDraftRule({ ...draftRule, promoteToThought: e.target.checked })
                      }
                    />
                    Auto-promote to Thought
                  </label>
                </div>
                <button
                  type="submit"
                  disabled={
                    busy ||
                    ruleExprCheck.status === "invalid" ||
                    ruleExprCheck.status === "checking"
                  }
                  className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                >
                  <Plus className="h-3 w-3" />
                  {editingRuleId !== null ? "Update Rule" : "Add Rule"}
                </button>
              </div>
            </form>

            <div className="max-h-64 space-y-1.5 overflow-y-auto">
              {draftConfig.rules.map((r) => {
                const promotesThought = hasPromoteThoughtTag(r.tags);

                return (
                  <div
                    key={r.id}
                    className="flex items-start justify-between gap-2 rounded border border-border bg-background/60 p-2.5"
                  >
                    <div className="min-w-0 flex-1 space-y-1">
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
                        {r.label && (
                          <span className="rounded bg-popover px-1 py-0.5 text-[10px] text-muted-foreground">
                            {r.label}
                          </span>
                        )}
                        {r.aggregate && (
                          <span className="rounded bg-popover px-1 py-0.5 text-[10px] text-primary">
                            digest
                          </span>
                        )}
                        {promotesThought && (
                          <span className="rounded border border-primary/50 bg-popover px-1 py-0.5 text-[10px] text-primary">
                            → Thought
                          </span>
                        )}
                      </div>
                      <p className="break-all font-mono text-[10px] text-muted-foreground">
                        {r.expr}
                      </p>
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      <button
                        type="button"
                        aria-label={`Edit ${r.name}`}
                        onClick={() => startEditRule(r)}
                        className="rounded border border-border bg-popover p-1 text-popover-foreground hover:border-primary"
                      >
                        <Pencil className="h-3 w-3" />
                      </button>
                      <button
                        type="button"
                        aria-label={`Remove ${r.name}`}
                        onClick={() => removeRule(r.id)}
                        className="rounded border border-border bg-popover p-1 text-destructive hover:border-destructive"
                      >
                        <Trash2 className="h-3 w-3" />
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        )}
      </div>

      {preview !== null && (
        <div className="space-y-1.5 rounded border border-primary/40 bg-background/80 p-2.5 text-xs">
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
    </section>
  );
}
