import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  ChevronDown,
  ChevronUp,
  ExternalLink,
  EyeOff,
  Filter,
  Pencil,
  Play,
  Plus,
  Radio,
  RefreshCw,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  X,
} from "lucide-react";

import {
  createEventRule,
  deleteCuratedEvent,
  deleteEventRule,
  getBlueskyStatus,
  patchCuratedEvent,
  promoteEventToThought,
  reapplyEventRules,
  triggerBlueskyPull,
  updateEventRule,
  type UpsertEventRulePayload,
} from "../api/client.js";
import {
  EventRuleActionSchema,
  EventRuleMatchModeSchema,
  type BlueskyDiagnostics,
  type CuratedEvent,
  type EventRule,
  type EventRuleAction,
  type EventRuleMatchMode,
  type EventRulesReapplySummary,
  type PublicEvent,
} from "../api/schema.js";
import { FleetStreamPanel } from "./FleetStreamPanel.js";
import {
  buildTypeRuleId,
  computeQuickTypeRulePriority,
  escapeRegexLiteral,
  findExactTypeRule,
  groupEventsByType,
  matchesRuleDraft,
  RULE_PRESETS,
  validateRulePatterns,
  type EventRulePreset,
  type EventTypeGroup,
} from "../lib/eventRules.js";

export interface EventCuratorViewProps {
  readonly events: readonly CuratedEvent[];
  readonly publicEvents: readonly PublicEvent[];
  readonly rules: readonly EventRule[];
  readonly onEventsChange: (events: CuratedEvent[]) => void;
  readonly onPublicEventsChange: (events: PublicEvent[]) => void;
  readonly onRulesChange: (rules: EventRule[]) => void;
  readonly onRefreshEvents: () => Promise<void>;
  readonly onPostPromoted?: (() => Promise<void>) | undefined;
  readonly onLocalEventMutation: () => void;
  readonly onToast: (message: string) => void;
}

interface InlineStateFields {
  readonly events?: readonly CuratedEvent[] | undefined;
  readonly rules?: readonly EventRule[] | undefined;
  readonly publicEvents?: readonly PublicEvent[] | undefined;
}

type RightPanelTab = "types" | "events" | "preview";

type TypeFilterMode = "unhandled" | "all";

interface RuleFormState {
  readonly name: string;
  readonly matchMode: EventRuleMatchMode;
  readonly typePattern: string;
  readonly source: string;
  readonly repo: string;
  readonly titlePattern: string;
  readonly action: EventRuleAction;
  readonly allowPrivate: boolean;
  readonly promoteToThought: boolean;
  readonly publicKind: string;
  readonly priority: string;
  readonly tags: string;
  readonly applyOnSave: boolean;
}

const INITIAL_RULE_FORM: RuleFormState = {
  name: "",
  matchMode: "regex",
  typePattern: "^github\\.pr\\.merged$",
  source: "",
  repo: "",
  titlePattern: "",
  action: "auto_public",
  allowPrivate: false,
  promoteToThought: false,
  publicKind: "",
  priority: "50",
  tags: "",
  applyOnSave: true,
};

function actionPillClass(action: EventRuleAction): string {
  switch (action) {
    case "auto_public":
      return "border-success bg-popover text-success";
    case "private_review":
      return "border-border bg-popover text-input";
    case "ignore":
      return "border-destructive/60 bg-popover text-destructive";
  }
}

function actionLabel(action: EventRuleAction): string {
  switch (action) {
    case "auto_public":
      return "auto_public";
    case "private_review":
      return "private_review";
    case "ignore":
      return "ignore";
  }
}

function formatReapplyMessage(prefix: string, summary: EventRulesReapplySummary): string {
  const thoughtPart =
    summary.thoughtsPromoted !== undefined && summary.thoughtsPromoted > 0
      ? `, ${String(summary.thoughtsPromoted)} thoughts`
      : "";

  return `${prefix} (evaluated ${String(summary.evaluated)}: ${String(summary.promoted)} promoted, ${String(summary.demoted)} demoted, ${String(summary.deleted)} removed${thoughtPart}).`;
}

function collectRuleBadges(rule: EventRule): string[] {
  const badges: string[] = [];

  badges.push(`mode=${rule.matchMode ?? "glob"}`);

  if (rule.typePattern) {
    badges.push(`type=${rule.typePattern}`);
  }

  if (rule.source) {
    badges.push(`src=${rule.source}`);
  }

  if (rule.repo) {
    badges.push(`repo=${rule.repo}`);
  }

  if (rule.titlePattern) {
    badges.push(`title=${rule.titlePattern}`);
  }

  if (rule.publicKind) {
    badges.push(`as=${rule.publicKind}`);
  }

  if (rule.allowPrivate) {
    badges.push("allowPrivate");
  }

  if (rule.promoteToThought) {
    badges.push("→ Thought");
  }

  return badges;
}

export function EventCuratorView(props: EventCuratorViewProps): React.ReactElement {
  const {
    events,
    publicEvents,
    rules,
    onEventsChange,
    onPublicEventsChange,
    onRulesChange,
    onRefreshEvents,
    onPostPromoted,
    onLocalEventMutation,
    onToast,
  } = props;

  const [busyId, setBusyId] = useState<string | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [reapplying, setReapplying] = useState(false);
  const [savingRule, setSavingRule] = useState(false);
  const [editingRuleId, setEditingRuleId] = useState<string | null>(null);
  const [ruleForm, setRuleForm] = useState<RuleFormState>(INITIAL_RULE_FORM);
  const [blueskyStatus, setBlueskyStatus] = useState<BlueskyDiagnostics | null>(null);
  const [pullingBluesky, setPullingBluesky] = useState(false);

  const loadBlueskyDiagnostics = useCallback(async () => {
    try {
      const diag = await getBlueskyStatus();
      setBlueskyStatus(diag);
    } catch {
      // Ignore transient diagnostic fetch errors.
    }
  }, []);

  useEffect(() => {
    void loadBlueskyDiagnostics();
  }, [loadBlueskyDiagnostics]);
  const [expandedTypes, setExpandedTypes] = useState<Record<string, boolean>>({});
  const [rightTab, setRightTab] = useState<RightPanelTab>("preview");
  const [typeFilter, setTypeFilter] = useState<TypeFilterMode>("unhandled");
  const [fleetAvailable, setFleetAvailable] = useState<boolean | null>(null);
  const [showLegacyFallback, setShowLegacyFallback] = useState(false);

  const curatedById = useMemo(() => {
    const byId = new Map<string, CuratedEvent>();

    for (const ev of events) {
      byId.set(ev.id, ev);
    }

    return byId;
  }, [events]);

  const effectiveRightTab: RightPanelTab =
    fleetAvailable !== false && rightTab === "types" ? "preview" : rightTab;

  const patternError = useMemo(() => {
    return validateRulePatterns({
      matchMode: ruleForm.matchMode,
      typePattern: ruleForm.typePattern,
      source: ruleForm.source,
      repo: ruleForm.repo,
      titlePattern: ruleForm.titlePattern,
    });
  }, [
    ruleForm.matchMode,
    ruleForm.typePattern,
    ruleForm.source,
    ruleForm.repo,
    ruleForm.titlePattern,
  ]);

  const previewMatches = useMemo(() => {
    if (patternError !== null) {
      return [];
    }

    const matched: CuratedEvent[] = [];

    for (const ev of events) {
      if (
        matchesRuleDraft(ev, {
          matchMode: ruleForm.matchMode,
          typePattern: ruleForm.typePattern,
          source: ruleForm.source,
          repo: ruleForm.repo,
          titlePattern: ruleForm.titlePattern,
        })
      ) {
        matched.push(ev);
      }
    }

    return matched;
  }, [
    events,
    patternError,
    ruleForm.matchMode,
    ruleForm.typePattern,
    ruleForm.source,
    ruleForm.repo,
    ruleForm.titlePattern,
  ]);

  const eventTypeGroups = useMemo(() => {
    return groupEventsByType(events, rules);
  }, [events, rules]);

  const unhandledTypeGroups = useMemo(() => {
    const out: EventTypeGroup[] = [];

    for (const group of eventTypeGroups) {
      if (!group.handled) {
        out.push(group);
      }
    }

    return out;
  }, [eventTypeGroups]);

  const visibleTypeGroups = typeFilter === "unhandled" ? unhandledTypeGroups : eventTypeGroups;

  function startEditRule(rule: EventRule): void {
    setEditingRuleId(rule.id);
    setRuleForm({
      name: rule.name,
      matchMode: rule.matchMode ?? "glob",
      typePattern: rule.typePattern ?? "",
      source: rule.source ?? "",
      repo: rule.repo ?? "",
      titlePattern: rule.titlePattern ?? "",
      action: rule.action,
      allowPrivate: Boolean(rule.allowPrivate),
      promoteToThought: Boolean(rule.promoteToThought),
      publicKind: rule.publicKind ?? "",
      priority: String(rule.priority ?? 50),
      tags: rule.tags ? rule.tags.join(", ") : "",
      applyOnSave: true,
    });
  }

  function loadPreset(preset: EventRulePreset): void {
    setEditingRuleId(null);
    setRuleForm({
      name: preset.name,
      matchMode: preset.matchMode,
      typePattern: preset.typePattern,
      source: preset.source,
      repo: preset.repo,
      titlePattern: preset.titlePattern,
      action: preset.action,
      allowPrivate: false,
      promoteToThought: Boolean(preset.promoteToThought),
      publicKind: "",
      priority: String(preset.priority),
      tags: "",
      applyOnSave: true,
    });
  }

  function prefillRuleForType(eventType: string): void {
    setEditingRuleId(null);
    setRuleForm({
      ...INITIAL_RULE_FORM,
      name: `Filter ${eventType}`,
      matchMode: "regex",
      typePattern: `^${escapeRegexLiteral(eventType)}$`,
    });
  }

  async function applyInlineOrRefresh(res: InlineStateFields): Promise<void> {
    if (res.events !== undefined && res.rules !== undefined) {
      onEventsChange([...res.events]);
      onRulesChange([...res.rules]);

      if (res.publicEvents !== undefined) {
        onPublicEventsChange([...res.publicEvents]);
      }

      return;
    }

    await onRefreshEvents();
  }

  async function handleRefresh(): Promise<void> {
    setRefreshing(true);

    try {
      await onRefreshEvents();
    } finally {
      setRefreshing(false);
    }
  }

  async function handleReapplyAll(): Promise<void> {
    setReapplying(true);
    onLocalEventMutation();

    try {
      const summary = await reapplyEventRules();

      onLocalEventMutation();
      await applyInlineOrRefresh(summary);
      onToast(formatReapplyMessage("Re-applied filter rules", summary));
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to re-apply filter rules.");
    } finally {
      setReapplying(false);
    }
  }

  async function handleSaveRule(e: React.FormEvent): Promise<void> {
    e.preventDefault();
    const trimmedName = ruleForm.name.trim();

    if (!trimmedName) {
      onToast("Rule name is required.");

      return;
    }

    if (patternError !== null) {
      onToast(patternError);

      return;
    }

    setSavingRule(true);

    try {
      const parsedPriority = Number.parseInt(ruleForm.priority, 10);
      const parsedTags: string[] = [];

      for (const part of ruleForm.tags.split(",")) {
        const cleaned = part.trim();

        if (cleaned) {
          parsedTags.push(cleaned);
        }
      }

      const payload: UpsertEventRulePayload = {
        name: trimmedName,
        enabled: true,
        priority: Number.isFinite(parsedPriority) ? parsedPriority : 50,
        matchMode: ruleForm.matchMode,
        typePattern: ruleForm.typePattern.trim() || undefined,
        source: ruleForm.source.trim() || undefined,
        repo: ruleForm.repo.trim() || undefined,
        titlePattern: ruleForm.titlePattern.trim() || undefined,
        allowPrivate: ruleForm.allowPrivate,
        action: ruleForm.action,
        publicKind: ruleForm.publicKind.trim() || undefined,
        promoteToThought: ruleForm.promoteToThought,
        tags: parsedTags.length > 0 ? parsedTags : undefined,
      };

      if (editingRuleId !== null) {
        onLocalEventMutation();
        const res = await updateEventRule(editingRuleId, payload, ruleForm.applyOnSave);

        onLocalEventMutation();

        if (res.reapply !== undefined) {
          await applyInlineOrRefresh(res);
          onToast(formatReapplyMessage(`Updated "${res.rule.name}"`, res.reapply));
        } else {
          const next: EventRule[] = [];

          for (const r of rules) {
            next.push(r.id === editingRuleId ? res.rule : r);
          }

          onRulesChange(next);
          onToast(`Updated "${res.rule.name}".`);
        }

        setEditingRuleId(null);
      } else {
        onLocalEventMutation();
        const res = await createEventRule(payload, ruleForm.applyOnSave);

        onLocalEventMutation();

        if (res.reapply !== undefined) {
          await applyInlineOrRefresh(res);
          onToast(formatReapplyMessage(`Saved "${res.rule.name}"`, res.reapply));
        } else {
          onRulesChange([res.rule, ...rules]);
          onToast(`Saved "${res.rule.name}".`);
        }
      }

      setRuleForm(INITIAL_RULE_FORM);
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to save event rule.");
    } finally {
      setSavingRule(false);
    }
  }

  async function handleQuickTypeRule(eventType: string, action: EventRuleAction): Promise<void> {
    setBusyId(`type:${eventType}`);
    onLocalEventMutation();

    try {
      const verb = action === "auto_public" ? "Auto-publish" : "Ignore";
      const existing = findExactTypeRule(rules, eventType);
      const priority = computeQuickTypeRulePriority(rules, eventType, action);
      const typePattern = `^${escapeRegexLiteral(eventType)}$`;
      const deterministicId = buildTypeRuleId(eventType);
      const hasDeterministicId = rules.some((rule) => rule.id === deterministicId);

      const baseCreatePayload: UpsertEventRulePayload = {
        name: `${verb} ${eventType}`,
        enabled: true,
        priority,
        matchMode: "regex",
        typePattern,
        action,
      };

      const createPayload: UpsertEventRulePayload = hasDeterministicId
        ? baseCreatePayload
        : { ...baseCreatePayload, id: deterministicId };

      const res =
        existing !== null
          ? await updateEventRule(
              existing.id,
              {
                name: `${verb} ${eventType}`,
                enabled: true,
                priority,
                matchMode: "regex",
                typePattern,
                action,
              },
              true,
            )
          : await createEventRule(createPayload, true);

      onLocalEventMutation();
      await applyInlineOrRefresh(res);

      if (res.reapply !== undefined) {
        onToast(formatReapplyMessage(`Saved rule for ${eventType}`, res.reapply));
      } else {
        onToast(`Saved rule for ${eventType}.`);
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to save type rule.");
    } finally {
      setBusyId(null);
    }
  }

  async function handleToggleRuleEnabled(rule: EventRule): Promise<void> {
    setBusyId(rule.id);
    onLocalEventMutation();

    try {
      const res = await updateEventRule(rule.id, { enabled: !rule.enabled }, true);

      onLocalEventMutation();
      await applyInlineOrRefresh(res);

      if (res.reapply !== undefined) {
        onToast(
          formatReapplyMessage(
            `${res.rule.enabled ? "Enabled" : "Paused"} "${res.rule.name}"`,
            res.reapply,
          ),
        );
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to update rule.");
    } finally {
      setBusyId(null);
    }
  }

  async function handleDeleteRule(rule: EventRule): Promise<void> {
    setBusyId(rule.id);
    onLocalEventMutation();

    try {
      const res = await deleteEventRule(rule.id, true);

      onLocalEventMutation();

      if (editingRuleId === rule.id) {
        setEditingRuleId(null);
        setRuleForm(INITIAL_RULE_FORM);
      }

      await applyInlineOrRefresh(res);

      if (res.reapply !== undefined) {
        onToast(formatReapplyMessage(`Deleted "${rule.name}"`, res.reapply));
      } else {
        onToast(`Deleted "${rule.name}".`);
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to delete rule.");
    } finally {
      setBusyId(null);
    }
  }

  function toggleTypeExpanded(eventType: string): void {
    setExpandedTypes((prev) => ({
      ...prev,
      [eventType]: !prev[eventType],
    }));
  }

  async function handlePromoteThought(ev: CuratedEvent): Promise<void> {
    setBusyId(`thought:${ev.id}`);
    onLocalEventMutation();

    try {
      const res = await promoteEventToThought(ev.id);
      const nextEvents: CuratedEvent[] = [];

      for (const item of events) {
        nextEvents.push(item.id === res.event.id ? res.event : item);
      }

      onEventsChange(nextEvents);

      if (onPostPromoted !== undefined) {
        await onPostPromoted();
      }

      onToast(`Promoted "${res.post.frontmatter.title}" to a published Thought.`);
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to promote event to thought.");
    } finally {
      setBusyId(null);
    }
  }

  async function handleTestPullBluesky(): Promise<void> {
    setPullingBluesky(true);
    onLocalEventMutation();

    try {
      const res = await triggerBlueskyPull();
      await Promise.all([loadBlueskyDiagnostics(), onRefreshEvents()]);

      if (res.directError) {
        onToast(`Bluesky test pull error: ${res.directError}`);
      } else if (res.fleetError) {
        onToast(
          `Bluesky feed OK (${String(res.directCount ?? 0)} posts), Fleet trigger failed: ${res.fleetError}`,
        );
      } else if (res.fleetTriggered) {
        onToast(
          `Bluesky pull OK: fetched ${String(res.directCount ?? 0)} posts and triggered Fleet pull.`,
        );
      } else {
        onToast(
          `Bluesky feed OK: fetched ${String(res.directCount ?? 0)} posts for @${res.handle}.`,
        );
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to test Bluesky pull.");
    } finally {
      setPullingBluesky(false);
    }
  }

  async function handleHidePublicEvent(id: string): Promise<void> {
    setBusyId(`hide:${id}`);
    onLocalEventMutation();

    try {
      const res = await patchCuratedEvent(id, { public: false });
      const nextEvents: CuratedEvent[] = [];

      for (const item of events) {
        nextEvents.push(item.id === res.event.id ? res.event : item);
      }

      onEventsChange(nextEvents);
      onToast("Hid event from the public stream.");
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to hide public event.");
    } finally {
      setBusyId(null);
    }
  }

  async function handleDeletePublicEvent(id: string): Promise<void> {
    setBusyId(`delete-ev:${id}`);
    onLocalEventMutation();

    try {
      await deleteCuratedEvent(id);
      const nextEvents: CuratedEvent[] = [];

      for (const item of events) {
        if (item.id !== id) {
          nextEvents.push(item);
        }
      }

      onEventsChange(nextEvents);
      onToast("Deleted event permanently.");
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to delete event.");
    } finally {
      setBusyId(null);
    }
  }

  const legacyRulesSection = (
    <section
      className={`min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md ${
        fleetAvailable === false ? "lg:col-span-7" : ""
      }`}
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <SlidersHorizontal className="h-4 w-4 shrink-0 text-primary" />
            <h2 className="text-sm font-bold text-primary">
              {fleetAvailable === false
                ? "Event Filter Rules (Local)"
                : "Legacy Local Filter Rules"}
            </h2>
          </div>
          <p className="mt-0.5 text-xs text-muted-foreground">
            {fleetAvailable === false
              ? "Route incoming Fleet events locally using regex or glob filters while Fleet stream is offline."
              : "Legacy local rules (unused for Fleet Stream items unless a rule enables auto-Thought without tags)."}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            disabled={reapplying}
            onClick={() => void handleReapplyAll()}
            className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
          >
            <Play className={`h-3 w-3 ${reapplying ? "animate-pulse" : ""}`} />
            {reapplying ? "Applying..." : "Re-apply Rules"}
          </button>
          <button
            type="button"
            disabled={refreshing}
            onClick={() => void handleRefresh()}
            className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
          >
            <RefreshCw className={`h-3 w-3 ${refreshing ? "animate-spin" : ""}`} />
            Refresh
          </button>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-[11px] font-semibold text-muted-foreground">Presets:</span>
        {RULE_PRESETS.map((preset) => (
          <button
            key={preset.id}
            type="button"
            onClick={() => loadPreset(preset)}
            className="rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-medium text-popover-foreground hover:border-primary hover:text-primary"
          >
            + {preset.label}
          </button>
        ))}
      </div>

      <form
        onSubmit={(e) => void handleSaveRule(e)}
        className="space-y-3 rounded border border-border bg-popover/50 p-3 text-xs"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="font-semibold text-input">
            {editingRuleId !== null ? "Edit Filter Rule" : "New Filter Rule"}
          </span>
          {editingRuleId !== null && (
            <button
              type="button"
              onClick={() => {
                setEditingRuleId(null);
                setRuleForm(INITIAL_RULE_FORM);
              }}
              className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] text-popover-foreground hover:border-primary"
            >
              <X className="h-3 w-3" />
              Cancel Edit
            </button>
          )}
        </div>

        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
          <input
            type="text"
            placeholder="Rule name (e.g. Auto Merged PRs)"
            value={ruleForm.name}
            onChange={(e) => setRuleForm({ ...ruleForm, name: e.target.value })}
            className="min-w-0 rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
          />
          <div className="grid grid-cols-2 gap-2">
            <select
              aria-label="Rule action"
              value={ruleForm.action}
              onChange={(e) =>
                setRuleForm({
                  ...ruleForm,
                  action: EventRuleActionSchema.parse(e.target.value),
                })
              }
              className="min-w-0 rounded border border-border bg-popover px-2 py-1.5 text-xs text-popover-foreground"
            >
              <option value="auto_public">auto_public</option>
              <option value="private_review">private_review</option>
              <option value="ignore">ignore</option>
            </select>
            <select
              aria-label="Match mode"
              value={ruleForm.matchMode}
              onChange={(e) =>
                setRuleForm({
                  ...ruleForm,
                  matchMode: EventRuleMatchModeSchema.parse(e.target.value),
                })
              }
              className="min-w-0 rounded border border-border bg-popover px-2 py-1.5 text-xs text-popover-foreground"
            >
              <option value="regex">regex</option>
              <option value="glob">glob (*)</option>
            </select>
          </div>

          <input
            type="text"
            placeholder={
              ruleForm.matchMode === "regex"
                ? "Event type regex (e.g. ^github\\.pr\\.merged$)"
                : "Event type glob (e.g. github.*)"
            }
            value={ruleForm.typePattern}
            onChange={(e) => setRuleForm({ ...ruleForm, typePattern: e.target.value })}
            className="min-w-0 rounded border border-border bg-popover px-2.5 py-1.5 font-mono text-xs text-popover-foreground"
          />
          <input
            type="text"
            placeholder={
              ruleForm.matchMode === "regex"
                ? "Repo regex (e.g. ^example-user/(repo-a|repo-b)$)"
                : "Repo filter (optional, owner/name)"
            }
            value={ruleForm.repo}
            onChange={(e) => setRuleForm({ ...ruleForm, repo: e.target.value })}
            className="min-w-0 rounded border border-border bg-popover px-2.5 py-1.5 font-mono text-xs text-popover-foreground"
          />

          <input
            type="text"
            placeholder="Source filter (optional, e.g. github|bluesky)"
            value={ruleForm.source}
            onChange={(e) => setRuleForm({ ...ruleForm, source: e.target.value })}
            className="min-w-0 rounded border border-border bg-popover px-2.5 py-1.5 font-mono text-xs text-popover-foreground"
          />
          <input
            type="text"
            placeholder="Title/summary filter (e.g. dependabot|\\[bot\\])"
            value={ruleForm.titlePattern}
            onChange={(e) => setRuleForm({ ...ruleForm, titlePattern: e.target.value })}
            className="min-w-0 rounded border border-border bg-popover px-2.5 py-1.5 font-mono text-xs text-popover-foreground"
          />

          <input
            type="text"
            placeholder="Public kind override (optional)"
            value={ruleForm.publicKind}
            onChange={(e) => setRuleForm({ ...ruleForm, publicKind: e.target.value })}
            className="min-w-0 rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
          />
          <div className="grid grid-cols-2 gap-2">
            <input
              type="number"
              placeholder="Priority (50)"
              value={ruleForm.priority}
              onChange={(e) => setRuleForm({ ...ruleForm, priority: e.target.value })}
              className="min-w-0 rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
            />
            <input
              type="text"
              placeholder="Tags (comma-sep)"
              value={ruleForm.tags}
              onChange={(e) => setRuleForm({ ...ruleForm, tags: e.target.value })}
              className="min-w-0 rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
            />
          </div>
        </div>

        {patternError !== null && (
          <p className="break-words rounded border border-destructive bg-card px-2.5 py-1.5 text-[11px] text-destructive [overflow-wrap:anywhere]">
            {patternError}
          </p>
        )}

        {patternError === null && (
          <div className="rounded border border-border bg-background/60 px-2.5 py-2 text-[11px]">
            <span className="font-semibold text-input">
              Preview: matches {String(previewMatches.length)} of {String(events.length)} stored
              events
            </span>
            {previewMatches.length > 0 && (
              <ul className="mt-1 space-y-0.5 text-muted-foreground">
                {previewMatches.slice(0, 3).map((ev) => (
                  <li key={ev.id} className="truncate">
                    &bull; [{ev.rawType || ev.kind}] {ev.title}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}

        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-3 text-[11px] text-muted-foreground">
            <label className="inline-flex items-center gap-1.5">
              <input
                type="checkbox"
                checked={ruleForm.allowPrivate}
                onChange={(e) => setRuleForm({ ...ruleForm, allowPrivate: e.target.checked })}
              />
              Allow private repo
            </label>
            <label className="inline-flex items-center gap-1.5">
              <input
                type="checkbox"
                checked={ruleForm.promoteToThought}
                onChange={(e) => setRuleForm({ ...ruleForm, promoteToThought: e.target.checked })}
              />
              Auto-promote to published Thought
            </label>
            <label className="inline-flex items-center gap-1.5">
              <input
                type="checkbox"
                checked={ruleForm.applyOnSave}
                onChange={(e) => setRuleForm({ ...ruleForm, applyOnSave: e.target.checked })}
              />
              Apply to stored events
            </label>
          </div>

          <button
            type="submit"
            disabled={savingRule || patternError !== null}
            className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            <Plus className="h-3.5 w-3.5" />
            {editingRuleId !== null ? "Save Rule" : "Add Rule"}
          </button>
        </div>
      </form>

      {rules.length === 0 ? (
        <p className="rounded border border-dashed border-border p-4 text-xs text-muted-foreground">
          No custom rules yet. Built-in allowlist defaults apply until you add a filter rule.
        </p>
      ) : (
        <div className="space-y-2">
          {rules.map((rule) => {
            const badges = collectRuleBadges(rule);

            return (
              <div
                key={rule.id}
                className="min-w-0 space-y-2 overflow-hidden rounded border border-border bg-background/60 p-3 text-xs"
              >
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="break-words font-semibold text-input [overflow-wrap:anywhere]">
                        {rule.name}
                      </span>
                      <span
                        className={`rounded-full border px-2 py-0.5 text-[10px] font-semibold ${actionPillClass(rule.action)}`}
                      >
                        {actionLabel(rule.action)}
                      </span>
                      <span className="text-[11px] text-muted-foreground">
                        p{String(rule.priority ?? 0)}
                      </span>
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5">
                    <button
                      type="button"
                      disabled={busyId === rule.id}
                      onClick={() => void handleToggleRuleEnabled(rule)}
                      className={`rounded border px-2 py-1 text-[11px] font-semibold disabled:opacity-50 ${
                        rule.enabled
                          ? "border-success bg-popover text-success"
                          : "border-border bg-popover text-muted-foreground"
                      }`}
                    >
                      {rule.enabled ? "Enabled" : "Paused"}
                    </button>
                    <button
                      type="button"
                      disabled={busyId === rule.id}
                      onClick={() => startEditRule(rule)}
                      className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground hover:border-primary disabled:opacity-50"
                    >
                      <Pencil className="h-3 w-3" />
                      Edit
                    </button>
                    <button
                      type="button"
                      disabled={busyId === rule.id}
                      onClick={() => void handleDeleteRule(rule)}
                      className="inline-flex items-center gap-1 rounded border border-destructive/60 bg-popover px-2 py-1 text-[11px] text-destructive hover:border-destructive disabled:opacity-50"
                    >
                      <Trash2 className="h-3 w-3" />
                      Delete
                    </button>
                  </div>
                </div>

                <div className="flex flex-wrap gap-1.5">
                  {badges.map((badge) => (
                    <span
                      key={badge}
                      className="break-all rounded border border-border bg-popover px-1.5 py-0.5 font-mono text-[11px] text-popover-foreground"
                    >
                      {badge}
                    </span>
                  ))}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </section>
  );

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card px-4 py-2.5 text-xs shadow-sm">
        <div className="min-w-0 flex-1 space-y-0.5">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-bold text-primary">Bluesky Pull Diagnostics</span>
            {blueskyStatus !== null && (
              <span className="rounded border border-border bg-popover px-1.5 py-0.5 font-mono text-[10px] text-input">
                {blueskyStatus.handle ? `@${blueskyStatus.handle}` : "No handle configured"}
              </span>
            )}
            {blueskyStatus?.pullStatus?.last_sync_at && (
              <span className="text-[11px] text-muted-foreground">
                Last sync {blueskyStatus.pullStatus.last_sync_at.slice(0, 16).replace("T", " ")} (
                {String(blueskyStatus.pullStatus.last_item_count ?? 0)} items)
              </span>
            )}
          </div>
          {blueskyStatus?.pullStatus?.last_error && (
            <p className="break-words text-[11px] text-destructive">
              Last error: {blueskyStatus.pullStatus.last_error}
            </p>
          )}
          {blueskyStatus?.fleetError && (
            <p className="break-words text-[11px] text-destructive">
              Fleet status error: {blueskyStatus.fleetError}
            </p>
          )}
        </div>

        <button
          type="button"
          disabled={pullingBluesky}
          onClick={() => void handleTestPullBluesky()}
          className="inline-flex shrink-0 items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
        >
          <RefreshCw className={`h-3 w-3 ${pullingBluesky ? "animate-spin" : ""}`} />
          {pullingBluesky ? "Pulling..." : "Test & Pull Bluesky"}
        </button>
      </div>

      {fleetAvailable === false && (
        <FleetStreamPanel
          onRefreshEvents={onRefreshEvents}
          onToast={onToast}
          onAvailabilityChange={setFleetAvailable}
        />
      )}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
        {fleetAvailable !== false ? (
          <FleetStreamPanel
            className="lg:col-span-7"
            onRefreshEvents={onRefreshEvents}
            onToast={onToast}
            onAvailabilityChange={setFleetAvailable}
          />
        ) : (
          legacyRulesSection
        )}

        <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              {effectiveRightTab === "types" ? (
                <Filter className="h-4 w-4 shrink-0 text-primary" />
              ) : (
                <Radio className="h-4 w-4 shrink-0 text-primary" />
              )}
              <h2 className="text-sm font-bold text-primary">
                {effectiveRightTab === "types"
                  ? "Observed Event Types"
                  : effectiveRightTab === "events"
                    ? "All Stored Events"
                    : "Public Stream Preview"}
              </h2>
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              <div className="flex flex-wrap items-center gap-1 rounded border border-border bg-popover/60 p-0.5 text-[11px]">
                <button
                  type="button"
                  onClick={() => setRightTab("preview")}
                  className={`rounded px-2 py-1 font-semibold ${
                    effectiveRightTab === "preview"
                      ? "bg-muted text-primary"
                      : "text-muted-foreground hover:text-primary"
                  }`}
                >
                  Public ({String(publicEvents.length)})
                </button>
                <button
                  type="button"
                  onClick={() => setRightTab("events")}
                  className={`rounded px-2 py-1 font-semibold ${
                    effectiveRightTab === "events"
                      ? "bg-muted text-primary"
                      : "text-muted-foreground hover:text-primary"
                  }`}
                >
                  Events ({String(events.length)})
                </button>
                {fleetAvailable === false && (
                  <button
                    type="button"
                    onClick={() => setRightTab("types")}
                    className={`rounded px-2 py-1 font-semibold ${
                      effectiveRightTab === "types"
                        ? "bg-muted text-primary"
                        : "text-muted-foreground hover:text-primary"
                    }`}
                  >
                    Types ({String(unhandledTypeGroups.length)})
                  </button>
                )}
              </div>

              <button
                type="button"
                aria-label="Refresh events"
                disabled={refreshing}
                onClick={() => void handleRefresh()}
                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
              >
                <RefreshCw className={`h-3 w-3 ${refreshing ? "animate-spin" : ""}`} />
              </button>
            </div>
          </div>

          <p className="text-xs text-muted-foreground">
            {effectiveRightTab === "preview"
              ? "Live public feed preview as visitors and AppSync subscribers see it. Hide, delete, or promote items to Thoughts."
              : effectiveRightTab === "events"
                ? "All stored events ingested into Big Boi. Promote any item directly to a published Thought."
                : typeFilter === "unhandled"
                  ? "Observed event types without a matching local rule."
                  : "All stored event types, including types covered by a local filter rule."}
          </p>

          {effectiveRightTab === "types" && (
            <div className="flex flex-wrap items-center gap-1 rounded border border-border bg-popover/50 p-0.5 text-[11px]">
              <button
                type="button"
                onClick={() => setTypeFilter("unhandled")}
                className={`rounded px-2 py-1 font-semibold ${
                  typeFilter === "unhandled"
                    ? "bg-muted text-primary"
                    : "text-muted-foreground hover:text-primary"
                }`}
              >
                Needs Rule ({String(unhandledTypeGroups.length)})
              </button>
              <button
                type="button"
                onClick={() => setTypeFilter("all")}
                className={`rounded px-2 py-1 font-semibold ${
                  typeFilter === "all"
                    ? "bg-muted text-primary"
                    : "text-muted-foreground hover:text-primary"
                }`}
              >
                All Observed ({String(eventTypeGroups.length)})
              </button>
            </div>
          )}

          {effectiveRightTab === "types" ? (
            eventTypeGroups.length === 0 ? (
              <p className="rounded border border-dashed border-border p-4 text-xs text-muted-foreground">
                No events recorded yet. Observed types will appear here when Fleet or Bluesky
                dispatches events.
              </p>
            ) : visibleTypeGroups.length === 0 ? (
              <p className="rounded border border-dashed border-border p-4 text-xs text-muted-foreground">
                All observed event types are covered by your filter rules. Switch to All Observed to
                review configured types or Public to preview the live feed.
              </p>
            ) : (
              <div className="max-h-[42rem] space-y-2 overflow-y-auto overflow-x-hidden pr-0.5">
                {visibleTypeGroups.map((group: EventTypeGroup) => {
                  const isExpanded = Boolean(expandedTypes[group.eventType]);
                  const typeBusy = busyId === `type:${group.eventType}`;
                  const topRule = group.matchingRules[0];

                  return (
                    <div
                      key={group.eventType}
                      className="min-w-0 space-y-2 overflow-hidden rounded border border-border bg-background/60 p-3 text-xs"
                    >
                      <div className="flex flex-wrap items-start justify-between gap-2">
                        <div className="min-w-0 flex-1">
                          <p className="break-all font-mono font-semibold text-input">
                            {group.eventType}
                          </p>
                          <p className="mt-0.5 text-[11px] text-muted-foreground">
                            {String(group.publicCount)} public &middot; {String(group.privateCount)}{" "}
                            private
                          </p>
                        </div>
                        {topRule !== undefined ? (
                          <span
                            className={`shrink-0 rounded-full border px-2 py-0.5 text-[10px] font-semibold ${actionPillClass(topRule.action)}`}
                          >
                            {topRule.name}
                          </span>
                        ) : (
                          <span className="shrink-0 rounded-full border border-border bg-popover px-2 py-0.5 text-[10px] text-muted-foreground">
                            default policy
                          </span>
                        )}
                      </div>

                      <div className="flex flex-wrap items-center gap-1.5">
                        {group.handled ? (
                          <>
                            {topRule !== undefined && (
                              <button
                                type="button"
                                onClick={() => startEditRule(topRule)}
                                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary"
                              >
                                <Pencil className="h-3 w-3" />
                                Edit Rule
                              </button>
                            )}
                            {topRule?.action === "auto_public" ? (
                              <button
                                type="button"
                                disabled={typeBusy}
                                onClick={() => void handleQuickTypeRule(group.eventType, "ignore")}
                                className="rounded border border-destructive/60 bg-popover px-2 py-1 text-[11px] font-semibold text-destructive hover:border-destructive disabled:opacity-50"
                              >
                                Ignore Type
                              </button>
                            ) : (
                              <button
                                type="button"
                                disabled={typeBusy}
                                onClick={() =>
                                  void handleQuickTypeRule(group.eventType, "auto_public")
                                }
                                className="rounded border border-success bg-popover px-2 py-1 text-[11px] font-semibold text-success hover:opacity-90 disabled:opacity-50"
                              >
                                Auto-Publish Type
                              </button>
                            )}
                          </>
                        ) : (
                          <>
                            <button
                              type="button"
                              disabled={typeBusy}
                              onClick={() =>
                                void handleQuickTypeRule(group.eventType, "auto_public")
                              }
                              className="rounded border border-success bg-popover px-2 py-1 text-[11px] font-semibold text-success hover:opacity-90 disabled:opacity-50"
                            >
                              Auto-Publish Type
                            </button>
                            <button
                              type="button"
                              disabled={typeBusy}
                              onClick={() => void handleQuickTypeRule(group.eventType, "ignore")}
                              className="rounded border border-destructive/60 bg-popover px-2 py-1 text-[11px] font-semibold text-destructive hover:border-destructive disabled:opacity-50"
                            >
                              Ignore Type
                            </button>
                          </>
                        )}
                        <button
                          type="button"
                          onClick={() => prefillRuleForType(group.eventType)}
                          className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground hover:border-primary"
                        >
                          Custom Filter
                        </button>
                      </div>

                      <div>
                        <button
                          type="button"
                          onClick={() => toggleTypeExpanded(group.eventType)}
                          className="inline-flex items-center gap-1 text-[11px] font-semibold text-muted-foreground hover:text-primary"
                        >
                          {isExpanded ? (
                            <ChevronUp className="h-3.5 w-3.5" />
                          ) : (
                            <ChevronDown className="h-3.5 w-3.5" />
                          )}
                          Recent samples ({String(group.recentEvents.length)})
                        </button>

                        {isExpanded && (
                          <ul className="mt-1.5 space-y-1.5 border-t border-border pt-1.5 text-[11px]">
                            {group.recentEvents.map((ev) => {
                              const thoughtBusy = busyId === `thought:${ev.id}`;

                              const isPromoted =
                                ev.promotedPostId !== undefined && ev.promotedPostId.length > 0;

                              return (
                                <li key={ev.id} className="min-w-0 space-y-1">
                                  <div className="flex items-start justify-between gap-2">
                                    <div className="min-w-0 flex-1">
                                      <p className="break-words font-medium text-input [overflow-wrap:anywhere]">
                                        {ev.title}
                                      </p>
                                      <p className="text-[10px] text-muted-foreground">
                                        {ev.public ? "public" : "private"} &middot;{" "}
                                        {ev.repo || ev.source} &middot; {ev.timestamp.slice(0, 16)}
                                      </p>
                                    </div>
                                    {isPromoted ? (
                                      <span className="shrink-0 rounded border border-success bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-success">
                                        Thought ✓
                                      </span>
                                    ) : (
                                      <button
                                        type="button"
                                        disabled={thoughtBusy}
                                        onClick={() => void handlePromoteThought(ev)}
                                        className="inline-flex shrink-0 items-center gap-1 rounded border border-border bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                                      >
                                        <Sparkles className="h-2.5 w-2.5 text-primary" />
                                        Promote Thought
                                      </button>
                                    )}
                                  </div>
                                </li>
                              );
                            })}
                          </ul>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            )
          ) : effectiveRightTab === "events" ? (
            events.length === 0 ? (
              <p className="rounded border border-dashed border-border p-4 text-xs text-muted-foreground">
                No events recorded yet.
              </p>
            ) : (
              <div className="max-h-[42rem] space-y-2 overflow-y-auto overflow-x-hidden pr-0.5">
                {events.map((ev) => {
                  const thoughtBusy = busyId === `thought:${ev.id}`;

                  const isPromoted =
                    ev.promotedPostId !== undefined && ev.promotedPostId.length > 0;

                  return (
                    <article
                      key={ev.id}
                      className="min-w-0 space-y-1.5 overflow-hidden rounded border border-border bg-background/60 p-3 text-xs"
                    >
                      <div className="flex items-center justify-between gap-2 text-[11px] text-muted-foreground">
                        <span className="min-w-0 truncate font-mono text-primary">
                          {ev.rawType || ev.kind} &middot; {ev.source}
                        </span>
                        <span className="shrink-0">
                          {ev.timestamp.slice(0, 16).replace("T", " ")}
                        </span>
                      </div>
                      <p className="break-words font-semibold text-input [overflow-wrap:anywhere]">
                        {ev.title}
                      </p>
                      {ev.summary !== undefined && ev.summary.length > 0 && (
                        <p className="break-words text-[11px] text-muted-foreground [overflow-wrap:anywhere]">
                          {ev.summary}
                        </p>
                      )}
                      <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
                        <span className="text-[10px] text-muted-foreground">
                          {ev.public ? "public" : "private"}
                        </span>
                        {isPromoted ? (
                          <span className="rounded border border-success bg-popover px-2 py-0.5 text-[10px] font-semibold text-success">
                            Promoted to Thought ✓
                          </span>
                        ) : (
                          <button
                            type="button"
                            disabled={thoughtBusy}
                            onClick={() => void handlePromoteThought(ev)}
                            className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                          >
                            <Sparkles className="h-3 w-3 text-primary" />
                            {thoughtBusy ? "Promoting..." : "Promote to Thought"}
                          </button>
                        )}
                      </div>
                    </article>
                  );
                })}
              </div>
            )
          ) : publicEvents.length === 0 ? (
            <p className="rounded border border-dashed border-border p-4 text-xs text-muted-foreground">
              No public events projected yet. Auto-publish a type or rule to populate the public
              stream.
            </p>
          ) : (
            <div className="max-h-[42rem] space-y-2 overflow-y-auto overflow-x-hidden pr-0.5">
              {publicEvents.map((evt) => {
                const hideBusy = busyId === `hide:${evt.id}`;
                const delBusy = busyId === `delete-ev:${evt.id}`;
                const thoughtBusy = busyId === `thought:${evt.id}`;
                const curatedEv = curatedById.get(evt.id);

                const isPromoted =
                  curatedEv?.promotedPostId !== undefined && curatedEv.promotedPostId.length > 0;

                return (
                  <article
                    key={evt.id}
                    className="min-w-0 space-y-1.5 overflow-hidden rounded border border-border bg-background/60 p-3 text-xs"
                  >
                    <div className="flex items-center justify-between gap-2 text-[11px] text-muted-foreground">
                      <span className="flex min-w-0 items-center gap-1.5 truncate font-semibold text-primary">
                        <span className="truncate">
                          {evt.displayLabel ?? evt.type} &middot; {evt.displaySource ?? evt.source}
                        </span>
                        {evt.count !== undefined && evt.count > 1 && (
                          <span className="shrink-0 rounded bg-popover px-1 py-0.5 text-[10px] font-semibold text-primary">
                            ×{String(evt.count)}
                          </span>
                        )}
                      </span>
                      <span className="shrink-0">
                        {evt.timestamp.slice(0, 16).replace("T", " ")}
                      </span>
                    </div>
                    <p className="break-words font-semibold text-input [overflow-wrap:anywhere]">
                      {evt.url !== undefined && evt.url.length > 0 ? (
                        <a
                          href={evt.url}
                          target="_blank"
                          rel="noreferrer"
                          className="inline-flex items-baseline gap-1 underline hover:text-primary"
                        >
                          <span>{evt.title}</span>
                          <ExternalLink className="inline h-3 w-3 shrink-0" />
                        </a>
                      ) : (
                        evt.title
                      )}
                    </p>
                    {evt.summary !== undefined && evt.summary.length > 0 && (
                      <p className="break-words text-[11px] text-muted-foreground [overflow-wrap:anywhere]">
                        {evt.summary}
                      </p>
                    )}
                    {evt.bullets !== undefined && evt.bullets.length > 0 && (
                      <ul className="list-disc space-y-0.5 pl-4 text-[11px] text-muted-foreground">
                        {evt.bullets.map((bullet, idx) => (
                          <li key={`${evt.id}-b-${String(idx)}`} className="break-words">
                            {bullet}
                          </li>
                        ))}
                      </ul>
                    )}
                    <div className="flex flex-wrap items-center justify-end gap-1.5 pt-1">
                      {curatedEv !== undefined &&
                        (isPromoted ? (
                          <span className="rounded border border-success bg-popover px-2 py-0.5 text-[10px] font-semibold text-success">
                            Thought ✓
                          </span>
                        ) : (
                          <button
                            type="button"
                            disabled={hideBusy || delBusy || thoughtBusy}
                            onClick={() => void handlePromoteThought(curatedEv)}
                            className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                          >
                            <Sparkles className="h-3 w-3 text-primary" />
                            {thoughtBusy ? "Promoting..." : "Thought"}
                          </button>
                        ))}
                      <button
                        type="button"
                        disabled={hideBusy || delBusy || thoughtBusy}
                        onClick={() => void handleHidePublicEvent(evt.id)}
                        className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                      >
                        <EyeOff className="h-3 w-3" />
                        {hideBusy ? "Hiding..." : "Hide"}
                      </button>
                      <button
                        type="button"
                        disabled={hideBusy || delBusy || thoughtBusy}
                        onClick={() => void handleDeletePublicEvent(evt.id)}
                        className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[11px] font-semibold text-destructive hover:border-destructive disabled:opacity-50"
                      >
                        <Trash2 className="h-3 w-3" />
                        {delBusy ? "Deleting..." : "Delete"}
                      </button>
                    </div>
                  </article>
                );
              })}
            </div>
          )}
        </section>
      </div>

      {fleetAvailable !== false && (rules.length > 0 || showLegacyFallback) && (
        <div className="space-y-3">
          <button
            type="button"
            onClick={() => setShowLegacyFallback((prev) => !prev)}
            className="inline-flex items-center gap-1.5 rounded border border-border bg-card px-3 py-1.5 text-xs font-semibold text-muted-foreground hover:border-primary hover:text-primary"
          >
            {showLegacyFallback ? (
              <ChevronUp className="h-3.5 w-3.5" />
            ) : (
              <ChevronDown className="h-3.5 w-3.5" />
            )}
            <span>
              Legacy Local Rules ({String(rules.length)}) — unused while Fleet stream is active
            </span>
          </button>
          {showLegacyFallback && legacyRulesSection}
        </div>
      )}
    </div>
  );
}
