import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowDownLeft,
  ArrowUpRight,
  Ban,
  ChevronDown,
  ChevronRight,
  Filter,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  Sparkles,
  Trash2,
  VolumeX,
  X,
} from "lucide-react";

import {
  getEventStreamCatalog,
  getFleetEventStream,
  previewFleetEventStream,
  resetFleetEventStream,
  saveFleetEventStream,
  updateOutboundEvents,
  validateStreamExpr,
} from "../api/client.js";
import type {
  CuratedEvent,
  FleetBusEvent,
  FleetStreamConfig,
  FleetStreamItem,
  FleetStreamMute,
  FleetStreamPreview,
  FleetStreamResponse,
  FleetStreamRule,
  KnownStreamEventType,
  OutboundEventSpec,
  PublicEvent,
} from "../api/schema.js";

const PROMOTE_THOUGHT_TAG = "promote:thought";

const GROUP_ORDER: readonly string[] = [
  "Big Boi",
  "Bluesky",
  "X",
  "GitHub",
  "Slack",
  "Agents & Fleet",
  "Infra & RSS",
  "Other",
];

const PUBLIC_KINDS: readonly string[] = [
  "code",
  "release",
  "post",
  "thought",
  "note",
  "portfolio",
  "reference",
  "deploy",
  "activity",
];

export interface PendingTypeAction {
  readonly nonce: number;
  readonly eventType: string;
  readonly intent: "inspect" | "publish" | "mute";
}

export interface FleetStreamPanelProps {
  readonly onRefreshEvents: () => Promise<void>;
  readonly onToast: (message: string) => void;
  readonly className?: string | undefined;
  readonly selectedEventType?: string | null | undefined;
  readonly onSelectEventType?: ((eventType: string | null) => void) | undefined;
  readonly pendingTypeAction?: PendingTypeAction | null | undefined;
  readonly fleetEvents?: readonly FleetBusEvent[] | undefined;
  readonly currentPublicEvents?: readonly PublicEvent[] | undefined;
  readonly curatedEvents?: readonly CuratedEvent[] | undefined;
  readonly onStreamConfigChange?: ((config: FleetStreamConfig | null) => void) | undefined;
  readonly sourcesPanel?: React.ReactNode | undefined;
}

type StageTab = "allowlist" | "muted" | "sources";

interface MutePreset {
  readonly id: string;
  readonly label: string;
  readonly reason: string;
  readonly expr: string;
}

const MUTE_PRESETS: readonly MutePreset[] = [
  {
    id: "bots",
    label: "Bots & Dependabot",
    reason: "Suppress bot and dependency automation",
    expr: "actor matches `(?i)\\[bot\\]|^dependabot|^renovate`",
  },
  {
    id: "agents",
    label: "Agent Lifecycle",
    reason: "Mute internal agent status transitions",
    expr: "type startsWith 'agent.'",
  },
  {
    id: "pushes",
    label: "Git Branch Pushes",
    reason: "Mute raw branch push commits",
    expr: "type == 'bigboi.github.push'",
  },
  {
    id: "infra",
    label: "Fleet & Infra Alerts",
    reason: "Mute Fleet daemon and host ops events",
    expr: "type startsWith 'fleet.' || type startsWith 'infra.'",
  },
  {
    id: "slack",
    label: "Slack Messages",
    reason: "Mute Slack channel mentions and DMs",
    expr: "type startsWith 'slack.'",
  },
];

interface DraftStreamRule {
  readonly name: string;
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
  expr: "",
  label: "",
  source: "",
  publicKind: "activity",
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

type ExprCheckStatus = "idle" | "checking" | "valid" | "invalid";

interface ExprCheckState {
  readonly status: ExprCheckStatus;
  readonly error?: string | undefined;
  readonly hint?: string | undefined;
}

interface MergedTypeRow {
  readonly type: string;
  readonly group: string;
  readonly label: string;
  readonly description: string;
  readonly count: number;
  readonly knownSpec?: KnownStreamEventType | undefined;
}

interface GroupedTypeSection {
  readonly group: string;
  readonly totalCount: number;
  readonly items: readonly MergedTypeRow[];
}

export interface PublicStreamDiff {
  readonly added: readonly FleetStreamItem[];
  readonly removed: readonly PublicEvent[];
}

const EXPR_FIELDS_HELPER =
  "Fields: type, source, repo, repo_private, visibility, actor, title, summary, tags · Use backticks `...` for regexes";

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

function inferGroupFromType(eventType: string, source: string): string {
  const lowerType = eventType.toLowerCase();
  const lowerSource = source.toLowerCase();

  if (
    lowerType.startsWith("bigboi.github.") ||
    lowerType.startsWith("github.") ||
    lowerSource.includes("github")
  ) {
    return "GitHub";
  }

  if (lowerType.startsWith("bigboi.") || lowerSource === "plugin:big-boi") {
    return "Big Boi";
  }

  if (lowerType.startsWith("bluesky.") || lowerSource.includes("bluesky")) {
    return "Bluesky";
  }

  if (
    lowerType.startsWith("x.") ||
    lowerSource === "x" ||
    lowerSource === "pull:x" ||
    lowerSource.includes("twitter")
  ) {
    return "X";
  }

  if (lowerType.startsWith("slack.") || lowerSource.includes("slack")) {
    return "Slack";
  }

  if (lowerType.startsWith("agent.") || lowerType.startsWith("fleet.")) {
    return "Agents & Fleet";
  }

  if (
    lowerType.startsWith("rss.") ||
    lowerType.startsWith("infra.") ||
    lowerType.startsWith("cron.") ||
    lowerType.startsWith("email.") ||
    lowerType.startsWith("external.")
  ) {
    return "Infra & RSS";
  }

  return "Other";
}

function inferLabelFromType(eventType: string): string {
  const parts = eventType.split(".");
  const words: string[] = [];

  for (const part of parts) {
    const clean = part.replaceAll("_", " ").trim();

    if (clean.length > 0) {
      words.push(clean.charAt(0).toUpperCase() + clean.slice(1));
    }
  }

  return words.length > 0 ? words.join(" ") : eventType;
}

function exprMatchesEventType(expr: string, eventType: string): boolean {
  const trimmedType = eventType.trim();

  if (trimmedType.length === 0) {
    return false;
  }

  if (expr.includes(`'${trimmedType}'`) || expr.includes(`"${trimmedType}"`)) {
    return true;
  }

  const prefixIdx = trimmedType.indexOf(".");

  if (prefixIdx > 0) {
    const prefix = `${trimmedType.slice(0, prefixIdx)}.`;

    if (
      expr.includes(`startsWith '${prefix}'`) ||
      expr.includes(`startsWith "${prefix}"`) ||
      expr.includes(`'${prefix}'`)
    ) {
      return true;
    }
  }

  return false;
}

export function findMatchingRuleForType(
  rules: readonly FleetStreamRule[],
  eventType: string,
  action: "allow" | "mute",
): FleetStreamRule | undefined {
  let fallbackDisabled: FleetStreamRule | undefined;

  for (const rule of rules) {
    if (rule.action === action && exprMatchesEventType(rule.expr, eventType)) {
      if (rule.enabled) {
        return rule;
      }

      fallbackDisabled ??= rule;
    }
  }

  return fallbackDisabled;
}

export function findMatchingMuteForType(
  mutes: readonly FleetStreamMute[],
  rules: readonly FleetStreamRule[],
  eventType: string,
): boolean {
  for (const mute of mutes) {
    if (exprMatchesEventType(mute.expr, eventType)) {
      return true;
    }
  }

  for (const rule of rules) {
    if (rule.action === "mute" && rule.enabled && exprMatchesEventType(rule.expr, eventType)) {
      return true;
    }
  }

  return false;
}

export function describeRuleScope(rule: FleetStreamRule, excludePrivate: boolean): string {
  if (rule.allow_private) {
    return "Includes private events";
  }

  if (rule.expr.includes("!repo_private") || excludePrivate) {
    return "Public only";
  }

  return "All matching";
}

export function computePublicStreamDiff(
  currentPublicEvents: readonly PublicEvent[],
  curatedEvents: readonly CuratedEvent[],
  previewItems: readonly FleetStreamItem[],
): PublicStreamDiff {
  const currentIds = new Set<string>();

  for (const evt of currentPublicEvents) {
    currentIds.add(evt.id);
  }

  const curatedById = new Map<string, CuratedEvent>();

  for (const ev of curatedEvents) {
    curatedById.set(ev.id, ev);
  }

  const previewIds = new Set<string>();
  const added: FleetStreamItem[] = [];

  for (const item of previewItems) {
    previewIds.add(item.id);
    const curated = curatedById.get(item.id);

    if (!currentIds.has(item.id) && curated?.ruleAction !== "dismissed") {
      added.push(item);
    }
  }

  const removed: PublicEvent[] = [];

  for (const evt of currentPublicEvents) {
    const curated = curatedById.get(evt.id);

    if (!previewIds.has(evt.id) && curated?.ruleAction !== "manual_public") {
      removed.push(evt);
    }
  }

  return { added, removed };
}

function buildDraftFromKnownType(
  eventType: string,
  knownSpec: KnownStreamEventType | undefined,
): DraftStreamRule {
  if (knownSpec !== undefined) {
    return {
      name: knownSpec.label,
      expr: knownSpec.defaultExpr,
      label: knownSpec.defaultDisplayLabel,
      source: knownSpec.defaultDisplaySource,
      publicKind: knownSpec.defaultPublicKind,
      priority: "90",
      aggregate: false,
      groupBy: "",
      allowPrivate: false,
      promoteToThought: knownSpec.supportsAutoThought ?? false,
      extraTags: undefined,
    };
  }

  const group = inferGroupFromType(eventType, "");
  const label = inferLabelFromType(eventType);

  return {
    name: label,
    expr:
      eventType.startsWith("bigboi.github.") || eventType.startsWith("github.")
        ? `type == '${eventType}' && !repo_private`
        : `type == '${eventType}'`,
    label,
    source: group,
    publicKind: group === "GitHub" ? "code" : "activity",
    priority: "85",
    aggregate: false,
    groupBy: "",
    allowPrivate: false,
    promoteToThought: false,
    extraTags: undefined,
  };
}

function buildRuleFromDraft(id: string, enabled: boolean, draft: DraftStreamRule): FleetStreamRule {
  const parsedPriority = Number.parseInt(draft.priority, 10);

  return {
    id,
    name: draft.name.trim(),
    enabled,
    priority: Number.isFinite(parsedPriority) ? parsedPriority : 50,
    action: "allow",
    expr: draft.expr.trim(),
    allow_private: draft.allowPrivate,
    public_kind: draft.publicKind.trim() || undefined,
    label: draft.label.trim() || undefined,
    source: draft.source.trim() || undefined,
    aggregate: draft.aggregate,
    group_by: draft.groupBy.trim() || undefined,
    tags: mergeRuleTags(draft.extraTags, draft.promoteToThought),
  };
}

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
  const {
    onRefreshEvents,
    onToast,
    className,
    selectedEventType,
    onSelectEventType,
    pendingTypeAction,
    fleetEvents,
    currentPublicEvents,
    curatedEvents,
    onStreamConfigChange,
    sourcesPanel,
  } = props;

  const [streamData, setStreamData] = useState<FleetStreamResponse | null>(null);
  const [outboundSpecs, setOutboundSpecs] = useState<OutboundEventSpec[]>([]);
  const [knownTypes, setKnownTypes] = useState<KnownStreamEventType[]>([]);
  const [draftConfig, setDraftConfig] = useState<FleetStreamConfig | null>(null);
  const [preview, setPreview] = useState<FleetStreamPreview | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [outboundBusyType, setOutboundBusyType] = useState<string | null>(null);
  const [dirty, setDirty] = useState(false);

  const [stageTab, setStageTab] = useState<StageTab>("allowlist");
  const [showTypeCatalog, setShowTypeCatalog] = useState(true);
  const [typeSearch, setTypeSearch] = useState("");
  const [showRuleForm, setShowRuleForm] = useState(false);
  const [editingRuleId, setEditingRuleId] = useState<string | null>(null);
  const [selectedPickerType, setSelectedPickerType] = useState("");
  const [draftRule, setDraftRule] = useState<DraftStreamRule>(INITIAL_DRAFT_RULE);
  const [draftMute, setDraftMute] = useState<DraftMute>(INITIAL_DRAFT_MUTE);
  const [ruleExprCheck, setRuleExprCheck] = useState<ExprCheckState>({ status: "idle" });
  const [muteExprCheck, setMuteExprCheck] = useState<ExprCheckState>({ status: "idle" });

  const onToastRef = useRef(onToast);
  const onStreamConfigChangeRef = useRef(onStreamConfigChange);
  const hasLoadedConfigRef = useRef(false);
  const handledActionNonceRef = useRef<number | null>(null);

  useEffect(() => {
    onToastRef.current = onToast;
    onStreamConfigChangeRef.current = onStreamConfigChange;
  }, [onToast, onStreamConfigChange]);

  useEffect(() => {
    onStreamConfigChangeRef.current?.(draftConfig ?? streamData?.config ?? null);
  }, [draftConfig, streamData?.config]);

  const knownTypeByType = useMemo(() => {
    const byType = new Map<string, KnownStreamEventType>();

    for (const item of knownTypes) {
      byType.set(item.type, item);
    }

    return byType;
  }, [knownTypes]);

  const groupedSections = useMemo((): readonly GroupedTypeSection[] => {
    const countByType = new Map<string, { count: number; source: string }>();

    for (const obs of streamData?.observed_categories ?? []) {
      const prev = countByType.get(obs.type);
      countByType.set(obs.type, {
        count: (prev?.count ?? 0) + obs.count,
        source: prev?.source ?? obs.source,
      });
    }

    if (fleetEvents !== undefined) {
      const liveCounts = new Map<string, { count: number; source: string }>();

      for (const fe of fleetEvents) {
        const prev = liveCounts.get(fe.type);
        liveCounts.set(fe.type, {
          count: (prev?.count ?? 0) + 1,
          source: prev?.source ?? fe.source,
        });
      }

      for (const [evType, liveInfo] of liveCounts.entries()) {
        const existing = countByType.get(evType);

        if (existing === undefined || liveInfo.count > existing.count) {
          countByType.set(evType, liveInfo);
        }
      }
    }

    const rowsByType = new Map<string, MergedTypeRow>();

    for (const spec of knownTypes) {
      const observed = countByType.get(spec.type);
      rowsByType.set(spec.type, {
        type: spec.type,
        group: spec.group,
        label: spec.label,
        description: spec.description,
        count: observed?.count ?? 0,
        knownSpec: spec,
      });
    }

    for (const [evType, observed] of countByType.entries()) {
      if (!rowsByType.has(evType)) {
        rowsByType.set(evType, {
          type: evType,
          group: inferGroupFromType(evType, observed.source),
          label: inferLabelFromType(evType),
          description: `Observed from source "${observed.source}" on the Fleet event bus.`,
          count: observed.count,
          knownSpec: undefined,
        });
      }
    }

    const buckets = new Map<string, MergedTypeRow[]>();

    for (const group of GROUP_ORDER) {
      buckets.set(group, []);
    }

    for (const row of rowsByType.values()) {
      const targetGroup = GROUP_ORDER.includes(row.group) ? row.group : "Other";
      const bucket = buckets.get(targetGroup);

      if (bucket !== undefined) {
        bucket.push(row);
      }
    }

    const sections: GroupedTypeSection[] = [];

    for (const group of GROUP_ORDER) {
      const items = buckets.get(group) ?? [];

      if (items.length === 0) {
        continue;
      }

      let totalCount = 0;

      for (const item of items) {
        totalCount += item.count;
      }

      sections.push({ group, totalCount, items });
    }

    return sections;
  }, [knownTypes, streamData?.observed_categories, fleetEvents]);

  const filteredSections = useMemo((): readonly GroupedTypeSection[] => {
    const q = typeSearch.trim().toLowerCase();

    if (q.length === 0) {
      return groupedSections;
    }

    const out: GroupedTypeSection[] = [];

    for (const section of groupedSections) {
      const groupMatched = section.group.toLowerCase().includes(q);
      const matchingItems: MergedTypeRow[] = [];

      for (const item of section.items) {
        if (
          groupMatched ||
          item.type.toLowerCase().includes(q) ||
          item.label.toLowerCase().includes(q)
        ) {
          matchingItems.push(item);
        }
      }

      if (matchingItems.length > 0) {
        let totalCount = 0;

        for (const item of matchingItems) {
          totalCount += item.count;
        }

        out.push({
          group: section.group,
          totalCount,
          items: matchingItems,
        });
      }
    }

    return out;
  }, [groupedSections, typeSearch]);

  const allowRules = useMemo((): readonly FleetStreamRule[] => {
    const out: FleetStreamRule[] = [];

    for (const rule of draftConfig?.rules ?? []) {
      if (rule.action === "allow") {
        out.push(rule);
      }
    }

    return out;
  }, [draftConfig?.rules]);

  const muteRules = useMemo((): readonly FleetStreamRule[] => {
    const out: FleetStreamRule[] = [];

    for (const rule of draftConfig?.rules ?? []) {
      if (rule.action === "mute") {
        out.push(rule);
      }
    }

    return out;
  }, [draftConfig?.rules]);

  const totalTypeCount = useMemo(() => {
    let count = 0;

    for (const section of groupedSections) {
      count += section.items.length;
    }

    return count;
  }, [groupedSections]);

  const streamDiff = useMemo((): PublicStreamDiff | null => {
    if (preview === null) {
      return null;
    }

    return computePublicStreamDiff(currentPublicEvents ?? [], curatedEvents ?? [], preview.items);
  }, [preview, currentPublicEvents, curatedEvents]);

  useEffect(() => {
    if (!dirty || streamData?.available !== true || draftConfig === null) {
      return;
    }

    let cancelled = false;

    const timer = window.setTimeout(() => {
      setPreviewLoading(true);
      void previewFleetEventStream(draftConfig)
        .then((res) => {
          if (!cancelled) {
            setPreview(res);
          }
        })
        .catch((err) => {
          console.debug("Auto preview failed", err);
        })
        .finally(() => {
          if (!cancelled) {
            setPreviewLoading(false);
          }
        });
    }, 350);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [dirty, draftConfig, streamData?.available]);

  useEffect(() => {
    const trimmed = draftRule.expr.trim();

    if (!showRuleForm || trimmed.length === 0) {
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
        .catch((err) => {
          console.debug("Rule expr validation request failed", err);

          if (!cancelled) {
            setRuleExprCheck({ status: "idle" });
          }
        });
    }, 250);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [draftRule.expr, showRuleForm]);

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
        .catch((err) => {
          console.debug("Mute expr validation request failed", err);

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

  const loadAll = useCallback(async (forceReset = false) => {
    setLoading(true);

    try {
      const [catalogResult, streamResult] = await Promise.allSettled([
        getEventStreamCatalog(),
        getFleetEventStream(),
      ]);

      if (catalogResult.status === "fulfilled") {
        setOutboundSpecs(catalogResult.value.outbound);
        setKnownTypes(catalogResult.value.knownTypes);
      }

      if (streamResult.status === "fulfilled") {
        const res = streamResult.value;
        setStreamData(res);

        if (res.available && res.config !== undefined) {
          const loadedConfig = res.config;

          if (forceReset || !hasLoadedConfigRef.current) {
            setDraftConfig(loadedConfig);
            setDirty(false);
            hasLoadedConfigRef.current = true;
          }
        }
      } else {
        onToastRef.current(
          streamResult.reason instanceof Error
            ? streamResult.reason.message
            : "Failed to load Fleet stream settings.",
        );
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadAll(false);
  }, [loadAll]);

  const quickAllowEventType = useCallback(
    (eventType: string) => {
      setStageTab("allowlist");

      if (draftConfig === null) {
        return;
      }

      const existing = findMatchingRuleForType(draftConfig.rules, eventType, "allow");

      if (existing !== undefined) {
        if (!existing.enabled) {
          const nextRules: FleetStreamRule[] = [];

          for (const r of draftConfig.rules) {
            nextRules.push(r.id === existing.id ? { ...r, enabled: true } : r);
          }

          setDraftConfig({ ...draftConfig, rules: nextRules });
          setDirty(true);
          onToastRef.current(`Enabled "${existing.name}" in draft — click Save & Sync to apply.`);

          return;
        }

        setEditingRuleId(existing.id);
        setSelectedPickerType(eventType);
        setDraftRule({
          name: existing.name,
          expr: existing.expr,
          label: existing.label ?? "",
          source: existing.source ?? "",
          publicKind: existing.public_kind ?? "activity",
          priority: String(existing.priority),
          aggregate: existing.aggregate,
          groupBy: existing.group_by ?? "",
          allowPrivate: existing.allow_private,
          promoteToThought: hasPromoteThoughtTag(existing.tags),
          extraTags: stripPromoteThoughtTag(existing.tags),
        });
        setShowRuleForm(true);

        return;
      }

      const knownSpec = knownTypeByType.get(eventType);
      const draft = buildDraftFromKnownType(eventType, knownSpec);
      const nextRule = buildRuleFromDraft(makeId("rule"), true, draft);

      setDraftConfig({
        ...draftConfig,
        rules: [nextRule, ...draftConfig.rules],
      });
      setDirty(true);
      onToastRef.current(`Added "${nextRule.name}" to allowlist draft — Save & Sync to publish.`);
    },
    [draftConfig, knownTypeByType],
  );

  const openRuleEditorForType = useCallback(
    (eventType: string) => {
      setStageTab("allowlist");

      if (draftConfig !== null) {
        const existing = findMatchingRuleForType(draftConfig.rules, eventType, "allow");

        if (existing !== undefined) {
          setEditingRuleId(existing.id);
          setSelectedPickerType(eventType);
          setDraftRule({
            name: existing.name,
            expr: existing.expr,
            label: existing.label ?? "",
            source: existing.source ?? "",
            publicKind: existing.public_kind ?? "activity",
            priority: String(existing.priority),
            aggregate: existing.aggregate,
            groupBy: existing.group_by ?? "",
            allowPrivate: existing.allow_private,
            promoteToThought: hasPromoteThoughtTag(existing.tags),
            extraTags: stripPromoteThoughtTag(existing.tags),
          });
          setShowRuleForm(true);

          return;
        }
      }

      const knownSpec = knownTypeByType.get(eventType);
      setEditingRuleId(null);
      setSelectedPickerType(eventType);
      setDraftRule(buildDraftFromKnownType(eventType, knownSpec));
      setShowRuleForm(true);
    },
    [draftConfig, knownTypeByType],
  );

  const openMuteForType = useCallback(
    (eventType: string) => {
      setStageTab("muted");
      const knownSpec = knownTypeByType.get(eventType);
      const label = knownSpec?.label ?? inferLabelFromType(eventType);
      setDraftMute({
        name: `Mute ${label}`,
        expr: `type == '${eventType}'`,
        until: "",
        reason: `Muted from ${eventType}`,
      });
    },
    [knownTypeByType],
  );

  useEffect(() => {
    if (pendingTypeAction === undefined || pendingTypeAction === null) {
      return;
    }

    if (handledActionNonceRef.current === pendingTypeAction.nonce) {
      return;
    }

    handledActionNonceRef.current = pendingTypeAction.nonce;

    if (pendingTypeAction.intent === "publish") {
      quickAllowEventType(pendingTypeAction.eventType);
    } else if (pendingTypeAction.intent === "mute") {
      openMuteForType(pendingTypeAction.eventType);
    } else {
      setStageTab("allowlist");
      setShowTypeCatalog(true);
      setTypeSearch(pendingTypeAction.eventType);
    }
  }, [pendingTypeAction, quickAllowEventType, openMuteForType]);

  async function handleToggleOutbound(spec: OutboundEventSpec): Promise<void> {
    if (spec.transport !== "push") {
      return;
    }

    const nextEnabled = !spec.enabled;
    setOutboundBusyType(spec.type);

    try {
      const updated = await updateOutboundEvents({ [spec.type]: nextEnabled });
      setOutboundSpecs(updated);
      onToast(
        nextEnabled
          ? `Enabled ${spec.type} publishing to Fleet.`
          : `Paused ${spec.type} publishing to Fleet.`,
      );
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to update outbound event toggle.");
    } finally {
      setOutboundBusyType(null);
    }
  }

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

  function handleDiscardDraft(): void {
    if (streamData?.config === undefined) {
      return;
    }

    setDraftConfig(streamData.config);
    setDirty(false);
    setPreview(null);
    setShowRuleForm(false);
    setEditingRuleId(null);
    setSelectedPickerType("");
    setDraftRule(INITIAL_DRAFT_RULE);
    onToast("Discarded unsaved allowlist changes.");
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
          `Saved and synced ${String(replay.projected)} public items (${String(replay.upserted)} updated, ${String(replay.deleted)} removed from ${String(replay.evaluated)} events).`,
        );
      } else {
        onToast("Saved public stream allowlist.");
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
      setShowRuleForm(false);
      setEditingRuleId(null);
      setSelectedPickerType("");
      setDraftRule(INITIAL_DRAFT_RULE);
      setPreview(null);
      await onRefreshEvents();
      onToast("Reset public stream allowlist to manifest defaults.");
    } catch (err) {
      onToast(err instanceof Error ? err.message : "Failed to reset public stream settings.");
    } finally {
      setBusy(false);
    }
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

  function startNewRule(): void {
    setStageTab("allowlist");
    setEditingRuleId(null);
    setSelectedPickerType("");
    setDraftRule(INITIAL_DRAFT_RULE);
    setShowRuleForm(true);
  }

  function startEditRule(rule: FleetStreamRule): void {
    setStageTab("allowlist");
    setEditingRuleId(rule.id);
    setSelectedPickerType("");
    setDraftRule({
      name: rule.name,
      expr: rule.expr,
      label: rule.label ?? "",
      source: rule.source ?? "",
      publicKind: rule.public_kind ?? "activity",
      priority: String(rule.priority),
      aggregate: rule.aggregate,
      groupBy: rule.group_by ?? "",
      allowPrivate: rule.allow_private,
      promoteToThought: hasPromoteThoughtTag(rule.tags),
      extraTags: stripPromoteThoughtTag(rule.tags),
    });
    setShowRuleForm(true);
  }

  function cancelEditRule(): void {
    setShowRuleForm(false);
    setEditingRuleId(null);
    setSelectedPickerType("");
    setDraftRule(INITIAL_DRAFT_RULE);
  }

  function handleSelectTypePreset(eventType: string): void {
    setSelectedPickerType(eventType);

    if (eventType.length === 0) {
      return;
    }

    const knownSpec = knownTypeByType.get(eventType);
    setDraftRule(buildDraftFromKnownType(eventType, knownSpec));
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

    if (editingRuleId !== null) {
      const nextRules: FleetStreamRule[] = [];

      for (const existing of draftConfig.rules) {
        if (existing.id === editingRuleId) {
          nextRules.push(buildRuleFromDraft(existing.id, existing.enabled, draftRule));
        } else {
          nextRules.push(existing);
        }
      }

      setDraftConfig({ ...draftConfig, rules: nextRules });
      setShowRuleForm(false);
      setEditingRuleId(null);
      setSelectedPickerType("");
      setDraftRule(INITIAL_DRAFT_RULE);
      setDirty(true);

      return;
    }

    const nextRule = buildRuleFromDraft(makeId("rule"), true, draftRule);

    setDraftConfig({
      ...draftConfig,
      rules: [nextRule, ...draftConfig.rules],
    });
    setShowRuleForm(false);
    setSelectedPickerType("");
    setDraftRule(INITIAL_DRAFT_RULE);
    setDirty(true);
  }

  function toggleRuleEnabled(id: string): void {
    if (draftConfig === null) {
      return;
    }

    const nextRules: FleetStreamRule[] = [];

    for (const r of draftConfig.rules) {
      nextRules.push(r.id === id ? { ...r, enabled: !r.enabled } : r);
    }

    setDraftConfig({ ...draftConfig, rules: nextRules });
    setDirty(true);
  }

  function toggleRuleAutoThought(id: string): void {
    if (draftConfig === null) {
      return;
    }

    const nextRules: FleetStreamRule[] = [];

    for (const r of draftConfig.rules) {
      if (r.id === id) {
        const nextPromote = !hasPromoteThoughtTag(r.tags);
        nextRules.push({ ...r, tags: mergeRuleTags(r.tags, nextPromote) });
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
      setShowRuleForm(false);
      setEditingRuleId(null);
      setSelectedPickerType("");
      setDraftRule(INITIAL_DRAFT_RULE);
    }

    setDraftConfig({ ...draftConfig, rules: nextRules });
    setDirty(true);
  }

  function hasMutePreset(presetExpr: string): boolean {
    for (const mute of draftConfig?.mutes ?? []) {
      if (mute.expr.trim() === presetExpr.trim()) {
        return true;
      }
    }

    return false;
  }

  function toggleMutePreset(preset: MutePreset): void {
    if (draftConfig === null) {
      return;
    }

    const currentMutes = draftConfig.mutes ?? [];

    if (hasMutePreset(preset.expr)) {
      const nextMutes: FleetStreamMute[] = [];

      for (const m of currentMutes) {
        if (m.expr.trim() !== preset.expr.trim()) {
          nextMutes.push(m);
        }
      }

      setDraftConfig({ ...draftConfig, mutes: nextMutes });
      setDirty(true);

      return;
    }

    const nextMute: FleetStreamMute = {
      id: makeId(`mute-${preset.id}`),
      name: preset.label,
      expr: preset.expr,
      reason: preset.reason,
    };

    setDraftConfig({
      ...draftConfig,
      mutes: [nextMute, ...currentMutes],
    });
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
        Loading event pipeline configuration...
      </section>
    );
  }

  const fleetAvailable = streamData?.available === true && draftConfig !== null;
  let enabledOutboundCount = 0;

  for (const spec of outboundSpecs) {
    if (spec.enabled) {
      enabledOutboundCount += 1;
    }
  }

  let enabledAllowCount = 0;

  for (const rule of allowRules) {
    if (rule.enabled) {
      enabledAllowCount += 1;
    }
  }

  const muteTotalCount = (draftConfig?.mutes?.length ?? 0) + muteRules.length;

  return (
    <section
      className={`min-w-0 space-y-4 rounded-lg border border-border bg-card p-4 shadow-md ${className ?? ""}`}
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="space-y-1">
          <h2 className="text-sm font-bold text-primary">Event Stream &rarr; Public Stream</h2>
          <p className="text-[11px] text-muted-foreground">
            <span className="font-semibold text-foreground">Sources</span> &rarr;{" "}
            <span className="font-semibold text-foreground">Event Stream</span> (all Fleet events)
            &rarr;{" "}
            <span className="font-semibold text-foreground">Public Allowlist &amp; Mutes</span>{" "}
            &rarr; <span className="font-semibold text-primary">Public Stream</span>
          </p>
        </div>

        <button
          type="button"
          disabled={loading}
          onClick={() => void loadAll(false)}
          className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
        >
          <RefreshCw className={`h-3 w-3 ${loading ? "animate-spin" : ""}`} />
          Reload
        </button>
      </div>

      {/* 3-Tab Pipeline Navigation */}
      <div className="grid grid-cols-3 gap-1.5">
        <button
          type="button"
          onClick={() => setStageTab("allowlist")}
          className={`flex flex-col items-start gap-0.5 rounded-md border px-2.5 py-2 text-left text-xs transition ${
            stageTab === "allowlist"
              ? "border-primary bg-muted/80 text-primary"
              : "border-border bg-background/50 text-muted-foreground hover:border-primary/60 hover:text-foreground"
          }`}
        >
          <span className="flex items-center gap-1 font-bold">
            <Filter className="h-3.5 w-3.5" />
            1. Public Allowlist
          </span>
          <span className="text-[10px] opacity-80">
            {fleetAvailable
              ? `${String(enabledAllowCount)} active · ${String(totalTypeCount)} types`
              : `${String(totalTypeCount)} types`}
          </span>
        </button>

        <button
          type="button"
          onClick={() => setStageTab("muted")}
          className={`flex flex-col items-start gap-0.5 rounded-md border px-2.5 py-2 text-left text-xs transition ${
            stageTab === "muted"
              ? "border-primary bg-muted/80 text-primary"
              : "border-border bg-background/50 text-muted-foreground hover:border-primary/60 hover:text-foreground"
          }`}
        >
          <span className="flex items-center gap-1 font-bold">
            <VolumeX className="h-3.5 w-3.5" />
            2. Muted
          </span>
          <span className="text-[10px] opacity-80">
            {fleetAvailable ? `${String(muteTotalCount)} mutes` : "Fleet offline"}
          </span>
        </button>

        <button
          type="button"
          onClick={() => setStageTab("sources")}
          className={`flex flex-col items-start gap-0.5 rounded-md border px-2.5 py-2 text-left text-xs transition ${
            stageTab === "sources"
              ? "border-primary bg-muted/80 text-primary"
              : "border-border bg-background/50 text-muted-foreground hover:border-primary/60 hover:text-foreground"
          }`}
        >
          <span className="flex items-center gap-1 font-bold">
            <ArrowUpRight className="h-3.5 w-3.5" />
            3. Sources
          </span>
          <span className="text-[10px] opacity-80">
            {String(enabledOutboundCount)}/{String(outboundSpecs.length)} active
          </span>
        </button>
      </div>

      {/* Tab 1: Public Allowlist + Quick-Add Event Type Catalog */}
      {stageTab === "allowlist" && (
        <div className="space-y-3">
          {!fleetAvailable ? (
            <div className="space-y-1.5 rounded-md border border-dashed border-border bg-background/40 p-3 text-xs">
              <p className="font-semibold text-foreground">
                Fleet API unavailable (local/offline mode)
              </p>
              <p className="text-muted-foreground">
                {streamData?.reason ??
                  "Configure Fleet Assistant connection to edit public allowlist rules."}
              </p>
            </div>
          ) : (
            <>
              <div className="flex flex-wrap items-center justify-between gap-2 rounded border border-border bg-background/60 px-3 py-2 text-xs">
                <label className="flex cursor-pointer items-center gap-2 font-semibold text-foreground">
                  <input
                    type="checkbox"
                    checked={draftConfig.exclude_private}
                    onChange={toggleExcludePrivate}
                  />
                  <span>Exclude private repo and private visibility events by default</span>
                </label>

                <button
                  type="button"
                  onClick={showRuleForm ? cancelEditRule : startNewRule}
                  className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary"
                >
                  {showRuleForm ? (
                    <>
                      <X className="h-3 w-3" />
                      Close Editor
                    </>
                  ) : (
                    <>
                      <Plus className="h-3 w-3" />
                      Custom Rule
                    </>
                  )}
                </button>
              </div>

              {showRuleForm && (
                <form
                  onSubmit={(e) => void saveDraftRule(e)}
                  className="space-y-2.5 rounded border border-primary/50 bg-background/70 p-3 text-xs"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-bold text-primary">
                      {editingRuleId !== null ? "Edit Allowlist Rule" : "Add Custom Allowlist Rule"}
                    </span>
                    <button
                      type="button"
                      onClick={cancelEditRule}
                      className="inline-flex items-center gap-1 text-[11px] text-muted-foreground hover:text-primary"
                    >
                      <X className="h-3 w-3" />
                      Cancel
                    </button>
                  </div>

                  <div>
                    <label className="mb-1 block text-[11px] font-semibold text-muted-foreground">
                      Choose Event Type Preset
                    </label>
                    <select
                      value={selectedPickerType}
                      onChange={(e) => handleSelectTypePreset(e.target.value)}
                      className="w-full rounded border border-border bg-background px-2 py-1 text-xs text-foreground"
                    >
                      <option value="">
                        -- Choose an event type preset (required for quick fill) --
                      </option>
                      {groupedSections.map((section) => (
                        <optgroup key={section.group} label={section.group}>
                          {section.items.map((item) => (
                            <option key={item.type} value={item.type}>
                              {item.label} ({item.type})
                            </option>
                          ))}
                        </optgroup>
                      ))}
                    </select>
                  </div>

                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <input
                      type="text"
                      required
                      value={draftRule.name}
                      onChange={(e) => setDraftRule({ ...draftRule, name: e.target.value })}
                      placeholder="Rule Name (e.g. Portfolio Updated)"
                      className="rounded border border-border bg-background px-2 py-1 text-xs text-foreground"
                    />
                    <input
                      type="number"
                      value={draftRule.priority}
                      onChange={(e) => setDraftRule({ ...draftRule, priority: e.target.value })}
                      placeholder="Priority (default 90)"
                      className="rounded border border-border bg-background px-2 py-1 text-xs text-foreground"
                    />
                  </div>

                  <div className="space-y-1">
                    <input
                      type="text"
                      required
                      value={draftRule.expr}
                      onChange={(e) => setDraftRule({ ...draftRule, expr: e.target.value })}
                      placeholder="expr filter (e.g. type == 'bigboi.portfolio.updated')"
                      className="w-full rounded border border-border bg-background px-2 py-1 font-mono text-xs text-foreground"
                    />
                    {renderExprFeedback(ruleExprCheck)}
                  </div>

                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                    <input
                      type="text"
                      value={draftRule.label}
                      onChange={(e) => setDraftRule({ ...draftRule, label: e.target.value })}
                      placeholder="Display Label (e.g. Updated)"
                      className="rounded border border-border bg-background px-2 py-1 text-xs text-foreground"
                    />
                    <input
                      type="text"
                      value={draftRule.source}
                      onChange={(e) => setDraftRule({ ...draftRule, source: e.target.value })}
                      placeholder="Display Source (e.g. Resume)"
                      className="rounded border border-border bg-background px-2 py-1 text-xs text-foreground"
                    />
                    <select
                      value={draftRule.publicKind}
                      onChange={(e) => setDraftRule({ ...draftRule, publicKind: e.target.value })}
                      className="rounded border border-border bg-background px-2 py-1 text-xs text-foreground"
                    >
                      {PUBLIC_KINDS.map((kind) => (
                        <option key={kind} value={kind}>
                          Kind: {kind}
                        </option>
                      ))}
                    </select>
                  </div>

                  <div className="flex flex-wrap items-center gap-4 text-[11px] text-foreground">
                    <label className="flex items-center gap-1.5">
                      <input
                        type="checkbox"
                        checked={draftRule.aggregate}
                        onChange={(e) =>
                          setDraftRule({ ...draftRule, aggregate: e.target.checked })
                        }
                      />
                      Aggregate window
                    </label>

                    {draftRule.aggregate && (
                      <input
                        type="text"
                        value={draftRule.groupBy}
                        onChange={(e) => setDraftRule({ ...draftRule, groupBy: e.target.value })}
                        placeholder="group_by (e.g. repo)"
                        className="rounded border border-border bg-background px-2 py-0.5 font-mono text-[11px] text-foreground"
                      />
                    )}

                    <label className="flex items-center gap-1.5">
                      <input
                        type="checkbox"
                        checked={draftRule.allowPrivate}
                        onChange={(e) =>
                          setDraftRule({ ...draftRule, allowPrivate: e.target.checked })
                        }
                      />
                      Allow private events
                    </label>

                    <label className="flex items-center gap-1.5 font-semibold text-primary">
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
                    disabled={ruleExprCheck.status === "invalid"}
                    className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1 text-xs font-bold text-primary-foreground disabled:opacity-50"
                  >
                    <Plus className="h-3.5 w-3.5" />
                    {editingRuleId !== null ? "Update Rule Draft" : "Add Rule to Draft"}
                  </button>
                </form>
              )}

              {/* Active Allowlist Rules */}
              <div className="space-y-2">
                <div className="flex items-center justify-between gap-2 text-[11px]">
                  <span className="font-bold uppercase tracking-wide text-muted-foreground">
                    Active Public Allowlist ({String(enabledAllowCount)} enabled of{" "}
                    {String(allowRules.length)})
                  </span>
                </div>

                {allowRules.length === 0 ? (
                  <p className="rounded border border-dashed border-border p-3 text-xs text-muted-foreground">
                    No public allow rules configured. Click <strong>+ Allow</strong> on any event
                    type below to publish it to your Public Stream.
                  </p>
                ) : (
                  allowRules.map((rule) => {
                    const autoThought = hasPromoteThoughtTag(rule.tags);
                    const scopeLabel = describeRuleScope(rule, draftConfig.exclude_private);

                    return (
                      <div
                        key={rule.id}
                        className={`space-y-1.5 rounded border p-2.5 text-xs ${
                          rule.enabled
                            ? "border-border bg-background/60"
                            : "border-border/60 bg-background/30 opacity-75"
                        }`}
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <label className="flex min-w-0 flex-1 cursor-pointer items-center gap-2">
                            <input
                              type="checkbox"
                              checked={rule.enabled}
                              onChange={() => toggleRuleEnabled(rule.id)}
                            />
                            <span className="truncate font-semibold text-foreground">
                              {rule.name}
                            </span>
                            {(rule.label || rule.source) && (
                              <span className="rounded bg-popover px-1.5 py-0.5 text-[10px] font-semibold text-primary">
                                {rule.label ?? rule.public_kind ?? "Item"} &middot;{" "}
                                {rule.source ?? "Fleet"}
                              </span>
                            )}
                            <span className="rounded border border-border px-1.5 py-0.5 text-[10px] text-muted-foreground">
                              {scopeLabel}
                            </span>
                            {rule.aggregate && (
                              <span className="rounded border border-border px-1.5 py-0.5 text-[10px] text-muted-foreground">
                                aggregate{rule.group_by ? `:${rule.group_by}` : ""}
                              </span>
                            )}
                          </label>

                          <div className="flex shrink-0 items-center gap-1.5">
                            <button
                              type="button"
                              onClick={() => toggleRuleAutoThought(rule.id)}
                              title="Automatically promote matched events as published Thoughts"
                              className={`inline-flex items-center gap-1 rounded-[8px] border px-2 py-0.5 text-[10px] font-semibold ${
                                autoThought
                                  ? "border-accent/28 bg-accent-soft text-accent-text"
                                  : "border-border bg-popover text-muted-foreground hover:border-primary"
                              }`}
                            >
                              <Sparkles className="h-2.5 w-2.5" />
                              {autoThought ? "Thought ✓" : "→ Thought"}
                            </button>

                            <button
                              type="button"
                              aria-label={`Edit ${rule.name}`}
                              onClick={() => startEditRule(rule)}
                              className="rounded border border-border bg-popover p-1 text-muted-foreground hover:border-primary hover:text-primary"
                            >
                              <Pencil className="h-3 w-3" />
                            </button>
                            <button
                              type="button"
                              aria-label={`Delete ${rule.name}`}
                              onClick={() => removeRule(rule.id)}
                              className="rounded border border-border bg-popover p-1 text-destructive hover:border-destructive"
                            >
                              <Trash2 className="h-3 w-3" />
                            </button>
                          </div>
                        </div>

                        <div className="flex flex-wrap items-center justify-between gap-2 pl-6">
                          <code className="break-all font-mono text-[10px] text-muted-foreground">
                            {rule.expr}
                          </code>
                          <span className="text-[10px] text-muted-foreground">
                            p={String(rule.priority)}
                          </span>
                        </div>
                      </div>
                    );
                  })
                )}
              </div>
            </>
          )}

          {/* Inline Quick-Add Event Type Catalog */}
          <div className="space-y-2.5 rounded-md border border-border bg-background/50 p-3 text-xs">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <button
                type="button"
                onClick={() => setShowTypeCatalog((prev) => !prev)}
                className="inline-flex items-center gap-1.5 font-bold text-foreground hover:text-primary"
              >
                {showTypeCatalog ? (
                  <ChevronDown className="h-3.5 w-3.5" />
                ) : (
                  <ChevronRight className="h-3.5 w-3.5" />
                )}
                <ArrowDownLeft className="h-3.5 w-3.5 text-primary" />
                <span>Quick-Add Event Types ({String(totalTypeCount)})</span>
              </button>

              {selectedEventType !== undefined && selectedEventType !== null && (
                <button
                  type="button"
                  onClick={() => onSelectEventType?.(null)}
                  className="inline-flex items-center gap-1 rounded border border-primary/50 bg-primary/10 px-2 py-0.5 text-[11px] font-semibold text-primary"
                >
                  Filter: <span className="font-mono">{selectedEventType}</span>
                  <X className="h-3 w-3" />
                </button>
              )}
            </div>

            {showTypeCatalog && (
              <>
                <p className="text-[11px] text-muted-foreground">
                  Click <strong>+ Allow</strong> to add a type directly to your Public Allowlist, or
                  click a <code className="font-mono">type</code> pill to filter the right-hand
                  stream.
                </p>

                <div className="relative">
                  <Search className="pointer-events-none absolute left-2.5 top-2 h-3.5 w-3.5 text-muted-foreground" />
                  <input
                    type="text"
                    value={typeSearch}
                    onChange={(e) => setTypeSearch(e.target.value)}
                    placeholder="Search event types (e.g. portfolio, bigboi.github.pr, bluesky, x)..."
                    className="w-full rounded border border-border bg-background py-1.5 pl-8 pr-7 text-xs text-foreground"
                  />
                  {typeSearch.length > 0 && (
                    <button
                      type="button"
                      aria-label="Clear type filter"
                      onClick={() => setTypeSearch("")}
                      className="absolute right-2 top-2 text-muted-foreground hover:text-primary"
                    >
                      <X className="h-3.5 w-3.5" />
                    </button>
                  )}
                </div>

                {filteredSections.length === 0 ? (
                  <p className="rounded border border-dashed border-border p-3 text-xs text-muted-foreground">
                    No event types match &ldquo;{typeSearch}&rdquo;.
                  </p>
                ) : (
                  <div className="max-h-[26rem] space-y-2.5 overflow-y-auto pr-0.5">
                    {filteredSections.map((section) => (
                      <div
                        key={section.group}
                        className="space-y-1.5 rounded border border-border bg-card/70 p-2.5"
                      >
                        <div className="flex items-center justify-between gap-2 border-b border-border/70 pb-1">
                          <span className="font-bold text-primary">{section.group}</span>
                          <span className="text-[10px] text-muted-foreground">
                            {String(section.items.length)} types &middot;{" "}
                            {String(section.totalCount)} seen
                          </span>
                        </div>

                        <div className="space-y-1.5">
                          {section.items.map((item) => {
                            const isSelected = selectedEventType === item.type;

                            const matchedAllow =
                              draftConfig !== null
                                ? findMatchingRuleForType(draftConfig.rules, item.type, "allow")
                                : undefined;

                            const isMuted =
                              draftConfig !== null
                                ? findMatchingMuteForType(
                                    draftConfig.mutes ?? [],
                                    draftConfig.rules,
                                    item.type,
                                  )
                                : false;

                            const isPublic =
                              matchedAllow !== undefined && matchedAllow.enabled && !isMuted;

                            return (
                              <div
                                key={item.type}
                                className={`flex flex-wrap items-center justify-between gap-2 rounded border px-2.5 py-1.5 transition ${
                                  isSelected
                                    ? "border-primary bg-primary/10"
                                    : "border-border/80 bg-background/60"
                                }`}
                              >
                                <div className="min-w-0 flex-1 space-y-0.5">
                                  <div className="flex flex-wrap items-center gap-1.5">
                                    <span className="font-semibold text-foreground">
                                      {item.label}
                                    </span>
                                    <button
                                      type="button"
                                      title="Filter right-hand stream to this event type"
                                      onClick={() =>
                                        onSelectEventType?.(isSelected ? null : item.type)
                                      }
                                      className={`rounded border px-1.5 py-0.5 font-mono text-[10px] transition ${
                                        isSelected
                                          ? "border-primary bg-primary text-primary-foreground"
                                          : "border-border bg-popover text-primary hover:border-primary"
                                      }`}
                                    >
                                      {item.type}
                                    </button>
                                    <span className="text-[10px] text-muted-foreground">
                                      {item.count > 0 ? `${String(item.count)} seen` : "0 seen"}
                                    </span>
                                  </div>
                                  <p className="text-[11px] text-muted-foreground">
                                    {item.description}
                                  </p>
                                </div>

                                <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                                  {fleetAvailable && (
                                    <span
                                      className={`badge ${
                                        isMuted
                                          ? "badge-danger"
                                          : isPublic
                                            ? "badge-ok"
                                            : "badge-neutral"
                                      }`}
                                    >
                                      {isMuted ? "Muted" : isPublic ? "Allowed" : "Not allowed"}
                                    </span>
                                  )}

                                  {fleetAvailable && (
                                    <>
                                      {matchedAllow === undefined ? (
                                        <button
                                          type="button"
                                          onClick={() => quickAllowEventType(item.type)}
                                          className="rounded border border-primary/50 bg-primary/10 px-2 py-0.5 text-[10px] font-semibold text-primary hover:bg-primary/20"
                                        >
                                          + Allow
                                        </button>
                                      ) : (
                                        <>
                                          <button
                                            type="button"
                                            onClick={() => toggleRuleEnabled(matchedAllow.id)}
                                            className={`rounded border px-2 py-0.5 text-[10px] font-semibold ${
                                              matchedAllow.enabled
                                                ? "border-success/50 bg-success/10 text-success hover:bg-success/20"
                                                : "border-border bg-popover text-muted-foreground hover:border-primary"
                                            }`}
                                          >
                                            {matchedAllow.enabled ? "Enabled" : "Paused"}
                                          </button>
                                          <button
                                            type="button"
                                            onClick={() => openRuleEditorForType(item.type)}
                                            className="rounded border border-border bg-popover px-2 py-0.5 text-[10px] font-semibold text-popover-foreground hover:border-primary"
                                          >
                                            Edit
                                          </button>
                                        </>
                                      )}
                                      <button
                                        type="button"
                                        onClick={() => openMuteForType(item.type)}
                                        className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-0.5 text-[10px] font-semibold text-muted-foreground hover:border-destructive hover:text-destructive"
                                      >
                                        <Ban className="h-2.5 w-2.5" />
                                        Mute
                                      </button>
                                    </>
                                  )}
                                </div>
                              </div>
                            );
                          })}
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </>
            )}
          </div>
        </div>
      )}

      {/* Tab 2: Muted */}
      {stageTab === "muted" &&
        (!fleetAvailable ? (
          <div className="space-y-2 rounded-md border border-dashed border-border bg-background/40 p-4 text-xs">
            <p className="font-semibold text-foreground">
              Fleet API unavailable (local/offline mode)
            </p>
            <p className="text-muted-foreground">
              {streamData?.reason ?? "Configure Fleet Assistant connection to manage stream mutes."}
            </p>
          </div>
        ) : (
          <div className="space-y-3 rounded-md border border-border bg-background/50 p-3 text-xs">
            <div>
              <h3 className="font-bold text-foreground">Muted Senders &amp; Noisy Patterns</h3>
              <p className="text-[11px] text-muted-foreground">
                Mutes override all allowlist rules so matching events never appear on your Public
                Stream.
              </p>
            </div>

            <div className="space-y-1">
              <span className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">
                Quick Mute Presets
              </span>
              <div className="flex flex-wrap gap-1.5">
                {MUTE_PRESETS.map((preset) => {
                  const active = hasMutePreset(preset.expr);

                  return (
                    <button
                      key={preset.id}
                      type="button"
                      onClick={() => toggleMutePreset(preset)}
                      className={`rounded border px-2 py-1 text-[11px] font-semibold transition ${
                        active
                          ? "border-destructive/70 bg-destructive/10 text-destructive"
                          : "border-border bg-popover text-popover-foreground hover:border-primary"
                      }`}
                    >
                      {active ? `✓ ${preset.label}` : `+ ${preset.label}`}
                    </button>
                  );
                })}
              </div>
            </div>

            <form
              onSubmit={(e) => void addDraftMute(e)}
              className="space-y-2 rounded border border-border bg-card/70 p-2.5"
            >
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                <input
                  type="text"
                  value={draftMute.name}
                  onChange={(e) => setDraftMute({ ...draftMute, name: e.target.value })}
                  placeholder="Label / reason (e.g. Mute bots & dependabot)"
                  className="rounded border border-border bg-background px-2 py-1 text-xs text-foreground"
                />
                <input
                  type="text"
                  value={draftMute.until}
                  onChange={(e) => setDraftMute({ ...draftMute, until: e.target.value })}
                  placeholder="Optional until (RFC3339, e.g. 2026-12-31T23:59:59Z)"
                  className="rounded border border-border bg-background px-2 py-1 text-xs text-foreground"
                />
              </div>

              <div className="space-y-1">
                <input
                  type="text"
                  required
                  value={draftMute.expr}
                  onChange={(e) => setDraftMute({ ...draftMute, expr: e.target.value })}
                  placeholder="expr (e.g. actor matches `(?i)\\[bot\\]` || type == 'bigboi.github.push')"
                  className="w-full rounded border border-border bg-background px-2 py-1 font-mono text-xs text-foreground"
                />
                {renderExprFeedback(muteExprCheck)}
              </div>

              <button
                type="submit"
                disabled={muteExprCheck.status === "invalid"}
                className="inline-flex items-center gap-1 rounded bg-primary px-2.5 py-1 text-xs font-bold text-primary-foreground disabled:opacity-50"
              >
                <Plus className="h-3.5 w-3.5" />
                Add Mute
              </button>
            </form>

            {(draftConfig.mutes ?? []).length === 0 && muteRules.length === 0 ? (
              <p className="text-[11px] text-muted-foreground">No active mutes configured.</p>
            ) : (
              <div className="space-y-1.5">
                {(draftConfig.mutes ?? []).map((mute) => (
                  <div
                    key={mute.id}
                    className="flex flex-wrap items-center justify-between gap-2 rounded border border-border bg-card/70 px-2.5 py-1.5"
                  >
                    <div className="min-w-0 flex-1 space-y-0.5">
                      <span className="font-semibold text-foreground">
                        {mute.name ?? mute.reason ?? mute.id}
                      </span>
                      <p className="break-all font-mono text-[10px] text-primary">{mute.expr}</p>
                      {mute.until !== undefined && mute.until.length > 0 && (
                        <p className="text-[10px] text-muted-foreground">Until {mute.until}</p>
                      )}
                    </div>
                    <button
                      type="button"
                      aria-label={`Remove mute ${mute.id}`}
                      onClick={() => removeMute(mute.id)}
                      className="rounded border border-border bg-popover p-1 text-destructive hover:border-destructive"
                    >
                      <Trash2 className="h-3 w-3" />
                    </button>
                  </div>
                ))}

                {muteRules.map((rule) => (
                  <div
                    key={rule.id}
                    className="flex flex-wrap items-center justify-between gap-2 rounded border border-border bg-card/70 px-2.5 py-1.5"
                  >
                    <div className="min-w-0 flex-1 space-y-0.5">
                      <span className="font-semibold text-foreground">{rule.name} (rule)</span>
                      <p className="break-all font-mono text-[10px] text-primary">{rule.expr}</p>
                    </div>
                    <button
                      type="button"
                      aria-label={`Remove mute rule ${rule.id}`}
                      onClick={() => removeRule(rule.id)}
                      className="rounded border border-border bg-popover p-1 text-destructive hover:border-destructive"
                    >
                      <Trash2 className="h-3 w-3" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>
        ))}

      {/* Tab 3: Sources (Inbound Pull Diagnostics + Big Boi -> Fleet Outbound Toggles) */}
      {stageTab === "sources" && (
        <div className="space-y-3">
          {sourcesPanel}

          <div className="space-y-3 rounded-md border border-border bg-background/50 p-3 text-xs">
            <div>
              <h3 className="font-bold text-foreground">Big Boi &rarr; Fleet Outbound Events</h3>
              <p className="text-[11px] text-muted-foreground">
                Control which <code className="font-mono">bigboi.*</code> mutations emit to the
                Fleet Event Stream. Applies immediately and persists across restarts.
              </p>
            </div>

            {outboundSpecs.length === 0 ? (
              <p className="rounded border border-dashed border-border p-3 text-xs text-muted-foreground">
                Outbound catalog unavailable.
              </p>
            ) : (
              <div className="space-y-2">
                {outboundSpecs.map((spec) => {
                  const isPush = spec.transport === "push";
                  const isUpdating = outboundBusyType === spec.type;

                  return (
                    <div
                      key={spec.type}
                      className="flex flex-wrap items-center justify-between gap-2 rounded border border-border bg-card/70 px-3 py-2"
                    >
                      <div className="min-w-0 flex-1 space-y-0.5">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-semibold text-foreground">{spec.label}</span>
                          <code className="rounded bg-popover px-1.5 py-0.5 font-mono text-[10px] text-primary">
                            {spec.type}
                          </code>
                          <span className="rounded border border-border px-1.5 py-0.5 text-[10px] text-muted-foreground">
                            {isPush
                              ? "push"
                              : spec.transport === "sse"
                                ? "fleet sse"
                                : "fleet pull"}
                          </span>
                        </div>
                        <p className="text-[11px] text-muted-foreground">{spec.description}</p>
                      </div>

                      {isPush ? (
                        <button
                          type="button"
                          disabled={isUpdating}
                          onClick={() => void handleToggleOutbound(spec)}
                          className={`shrink-0 rounded border px-2.5 py-1 text-[11px] font-semibold disabled:opacity-50 ${
                            spec.enabled
                              ? "border-success/60 bg-success/10 text-success hover:bg-success/20"
                              : "border-border bg-popover text-muted-foreground hover:border-primary"
                          }`}
                        >
                          {isUpdating ? "Saving..." : spec.enabled ? "Emitting" : "Paused"}
                        </button>
                      ) : (
                        <span className="shrink-0 rounded border border-border bg-popover px-2 py-1 text-[10px] text-muted-foreground">
                          {spec.transport === "sse"
                            ? "Managed by Fleet SSE"
                            : "Managed by Fleet pull"}
                        </span>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        </div>
      )}

      {/* Action Footer & Live Diff Preview */}
      {fleetAvailable && (
        <div className="space-y-3 border-t border-border pt-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-[11px] font-semibold">
              {dirty ? (
                <span className="text-amber-500">
                  Unsaved allowlist changes &mdash; review diff below and Save &amp; Sync.
                </span>
              ) : streamData?.has_override ? (
                <span className="text-success">Synced with Studio override on Fleet.</span>
              ) : (
                <span className="text-muted-foreground">Using plugin manifest defaults.</span>
              )}
            </span>

            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                disabled={busy}
                onClick={() => void handlePreview()}
                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
              >
                <Play className="h-3 w-3" />
                {previewLoading ? "Previewing..." : "Preview"}
              </button>

              {dirty && streamData?.config !== undefined && (
                <button
                  type="button"
                  disabled={busy}
                  onClick={handleDiscardDraft}
                  className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-muted-foreground hover:border-primary hover:text-foreground disabled:opacity-50"
                >
                  Discard
                </button>
              )}

              <button
                type="button"
                disabled={busy}
                onClick={() => void handleSaveAndSync()}
                className={`inline-flex items-center gap-1 rounded px-3 py-1 text-xs font-bold text-primary-foreground hover:opacity-90 disabled:opacity-50 ${
                  dirty ? "bg-primary ring-2 ring-primary/30" : "bg-primary"
                }`}
              >
                <Save className="h-3.5 w-3.5" />
                {busy ? "Syncing..." : "Save & Sync Public Stream"}
              </button>

              <button
                type="button"
                disabled={busy}
                onClick={() => void handleReset()}
                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-muted-foreground hover:border-destructive hover:text-destructive disabled:opacity-50"
              >
                <RotateCcw className="h-3 w-3" />
                Reset
              </button>
            </div>
          </div>

          {preview !== null && streamDiff !== null && (
            <div className="space-y-2 rounded border border-border bg-background/60 p-3 text-xs">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-bold text-primary">Changes to Public Stream</span>
                  <span className="rounded bg-success/15 px-1.5 py-0.5 text-[10px] font-semibold text-success">
                    +{String(streamDiff.added.length)} added
                  </span>
                  <span className="rounded bg-destructive/15 px-1.5 py-0.5 text-[10px] font-semibold text-destructive">
                    -{String(streamDiff.removed.length)} removed
                  </span>
                  <span className="text-[11px] text-muted-foreground">
                    ({String(preview.projected)} projected of {String(preview.evaluated)} Fleet
                    events)
                  </span>
                </div>
                <button
                  type="button"
                  onClick={() => setPreview(null)}
                  className="text-[11px] text-muted-foreground hover:text-primary"
                >
                  Dismiss
                </button>
              </div>

              {streamDiff.added.length === 0 && streamDiff.removed.length === 0 ? (
                <p className="text-[11px] text-muted-foreground">
                  No net additions or removals compared to your current Public Stream.
                </p>
              ) : (
                <div className="max-h-48 space-y-1.5 overflow-y-auto pr-0.5">
                  {streamDiff.added.slice(0, 10).map((item) => (
                    <div
                      key={`add-${item.id}`}
                      className="flex flex-wrap items-center justify-between gap-2 rounded border border-success/40 bg-success/5 px-2.5 py-1.5 text-[11px]"
                    >
                      <span className="min-w-0 truncate font-semibold text-foreground">
                        <span className="mr-1.5 font-mono text-success">+</span>
                        {item.title}
                      </span>
                      <span className="shrink-0 font-mono text-[10px] text-primary">
                        {item.displayLabel ?? item.kind} &middot; {item.rawType ?? item.source}
                      </span>
                    </div>
                  ))}
                  {streamDiff.removed.slice(0, 10).map((item) => (
                    <div
                      key={`rem-${item.id}`}
                      className="flex flex-wrap items-center justify-between gap-2 rounded border border-destructive/40 bg-destructive/5 px-2.5 py-1.5 text-[11px]"
                    >
                      <span className="min-w-0 truncate font-semibold text-foreground line-through">
                        <span className="mr-1.5 font-mono text-destructive">-</span>
                        {item.title}
                      </span>
                      <span className="shrink-0 font-mono text-[10px] text-muted-foreground">
                        {item.displayLabel ?? item.type} &middot;{" "}
                        {item.displaySource ?? item.source}
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </section>
  );
}
