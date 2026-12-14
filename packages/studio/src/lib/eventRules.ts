import type {
  CuratedEvent,
  EventRule,
  EventRuleAction,
  EventRuleMatchMode,
} from "../api/schema.js";

export interface RuleDraftPatterns {
  readonly matchMode: EventRuleMatchMode;
  readonly typePattern: string;
  readonly source: string;
  readonly repo: string;
  readonly titlePattern: string;
}

export interface EventRulePreset {
  readonly id: string;
  readonly label: string;
  readonly name: string;
  readonly matchMode: EventRuleMatchMode;
  readonly typePattern: string;
  readonly source: string;
  readonly repo: string;
  readonly titlePattern: string;
  readonly action: EventRuleAction;
  readonly promoteToThought?: boolean | undefined;
  readonly priority: number;
}

export interface EventTypeGroup {
  readonly eventType: string;
  readonly totalCount: number;
  readonly publicCount: number;
  readonly privateCount: number;
  readonly latestTimestamp: string;
  readonly handled: boolean;
  readonly unmatchedCount: number;
  readonly matchingRules: readonly EventRule[];
  readonly recentEvents: readonly CuratedEvent[];
}

interface FieldMatcherResult {
  readonly error: string | null;
  readonly test: (value: string) => boolean;
}

export const RULE_PRESETS: readonly EventRulePreset[] = [
  {
    id: "preset-merged-prs",
    label: "All Merged PRs",
    name: "Auto-publish merged PRs",
    matchMode: "regex",
    typePattern: "^bigboi\\.github\\.pr\\.merged$",
    source: "",
    repo: "",
    titlePattern: "",
    action: "auto_public",
    priority: 60,
  },
  {
    id: "preset-releases",
    label: "All Releases",
    name: "Auto-publish releases",
    matchMode: "regex",
    typePattern: "^bigboi\\.github\\.release$",
    source: "",
    repo: "",
    titlePattern: "",
    action: "auto_public",
    priority: 60,
  },
  {
    id: "preset-bluesky",
    label: "Bluesky → Thought",
    name: "Auto-promote Bluesky posts to Thoughts",
    matchMode: "regex",
    typePattern: "^bluesky\\.",
    source: "",
    repo: "",
    titlePattern: "",
    action: "auto_public",
    promoteToThought: true,
    priority: 55,
  },
  {
    id: "preset-x",
    label: "X → Thought",
    name: "Auto-promote X posts to Thoughts",
    matchMode: "regex",
    typePattern: "^x\\.",
    source: "",
    repo: "",
    titlePattern: "",
    action: "auto_public",
    promoteToThought: true,
    priority: 55,
  },
  {
    id: "preset-ignore-bots",
    label: "Ignore Bots",
    name: "Ignore bot PRs and bumps",
    matchMode: "regex",
    typePattern: ".*",
    source: "",
    repo: "",
    titlePattern: "dependabot|renovate|\\[bot\\]",
    action: "ignore",
    priority: 90,
  },
];

export function escapeRegexLiteral(raw: string): string {
  return raw.replaceAll(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

export function buildTypeRuleId(eventType: string): string {
  const slug = eventType
    .trim()
    .toLowerCase()
    .replaceAll(/[^a-z0-9._-]+/g, "-")
    .replaceAll(/^-+|-+$/g, "");

  return `rule-type-${slug || "default"}`;
}

function ruleHasExtraFilters(rule: EventRule): boolean {
  return (
    Boolean(rule.source?.trim()) || Boolean(rule.repo?.trim()) || Boolean(rule.titlePattern?.trim())
  );
}

function ruleToDraftPatterns(rule: EventRule): RuleDraftPatterns {
  return {
    matchMode: rule.matchMode ?? "glob",
    typePattern: rule.typePattern ?? "",
    source: rule.source ?? "",
    repo: rule.repo ?? "",
    titlePattern: rule.titlePattern ?? "",
  };
}

export function findExactTypeRule(
  rules: readonly EventRule[],
  eventType: string,
): EventRule | null {
  const targetId = buildTypeRuleId(eventType);
  const exactRegex = `^${escapeRegexLiteral(eventType)}$`.toLowerCase();
  const exactLiteral = eventType.trim().toLowerCase();

  for (const rule of rules) {
    if (ruleHasExtraFilters(rule)) {
      continue;
    }

    if (rule.id === targetId) {
      return rule;
    }

    const pat = (rule.typePattern ?? "").trim().toLowerCase();

    if (pat === exactRegex || pat === exactLiteral) {
      return rule;
    }
  }

  return null;
}

export function computeQuickTypeRulePriority(
  rules: readonly EventRule[],
  eventType: string,
  action: EventRuleAction,
): number {
  let priority = 80;
  const existing = findExactTypeRule(rules, eventType);

  for (const rule of rules) {
    if (!rule.enabled) {
      continue;
    }

    if (existing !== null && rule.id === existing.id) {
      continue;
    }

    if (ruleHasExtraFilters(rule) || rule.action === action) {
      continue;
    }

    const mode: EventRuleMatchMode = rule.matchMode ?? "glob";
    const typeMatcher = parseFieldMatcher(rule.typePattern ?? "", mode === "regex", false);

    if (typeMatcher.test(eventType)) {
      const rulePriority = rule.priority ?? 0;

      if (rulePriority >= priority) {
        priority = rulePriority + 5;
      }
    }
  }

  return priority;
}

function parseFieldMatcher(
  pattern: string,
  forceRegex: boolean,
  substringDefault: boolean,
): FieldMatcherResult {
  const trimmed = pattern.trim();

  if (trimmed.length === 0 || trimmed === "*") {
    return { error: null, test: () => true };
  }

  let expr = trimmed;
  let isRegex = forceRegex;

  if (trimmed.startsWith("/") && trimmed.length >= 2) {
    if (trimmed.endsWith("/i") && trimmed.length > 2) {
      expr = trimmed.slice(1, -2);
      isRegex = true;
    } else if (trimmed.endsWith("/")) {
      expr = trimmed.slice(1, -1);
      isRegex = true;
    }
  }

  if (isRegex) {
    try {
      const normalizedExpr = expr.startsWith("(?i)") ? expr.slice(4) : expr;
      const re = new RegExp(normalizedExpr, "i");

      return { error: null, test: (val) => re.test(val) };
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Invalid regex";

      return { error: msg, test: () => false };
    }
  }

  if (trimmed.includes("*")) {
    const globParts: string[] = [];

    for (const part of trimmed.split("*")) {
      globParts.push(escapeRegexLiteral(part));
    }

    const globRe = new RegExp(`^${globParts.join(".*")}$`, "i");

    return { error: null, test: (val) => globRe.test(val) };
  }

  const lowerPattern = trimmed.toLowerCase();

  if (substringDefault) {
    return { error: null, test: (val) => val.toLowerCase().includes(lowerPattern) };
  }

  return { error: null, test: (val) => val.trim().toLowerCase() === lowerPattern };
}

export function validateRulePatterns(draft: RuleDraftPatterns): string | null {
  const forceRegex = draft.matchMode === "regex";

  const fields: readonly (readonly [string, string, boolean])[] = [
    ["Event Type pattern", draft.typePattern, false],
    ["Source filter", draft.source, false],
    ["Repo filter", draft.repo, false],
    ["Title/Summary filter", draft.titlePattern, true],
  ];

  for (const [label, pattern, sub] of fields) {
    const parsed = parseFieldMatcher(pattern, forceRegex, sub);

    if (parsed.error !== null) {
      return `${label}: ${parsed.error}`;
    }
  }

  return null;
}

export function matchesRuleDraft(ev: CuratedEvent, draft: RuleDraftPatterns): boolean {
  const forceRegex = draft.matchMode === "regex";
  const typeMatcher = parseFieldMatcher(draft.typePattern, forceRegex, false);
  const evType = ev.rawType || ev.kind;

  if (!typeMatcher.test(evType)) {
    return false;
  }

  if (draft.source.trim().length > 0) {
    const sourceMatcher = parseFieldMatcher(draft.source, forceRegex, false);

    if (!sourceMatcher.test(ev.source)) {
      return false;
    }
  }

  if (draft.repo.trim().length > 0) {
    const repoMatcher = parseFieldMatcher(draft.repo, forceRegex, false);

    if (!repoMatcher.test(ev.repo ?? "")) {
      return false;
    }
  }

  if (draft.titlePattern.trim().length > 0) {
    const titleMatcher = parseFieldMatcher(draft.titlePattern, forceRegex, true);
    const haystack = `${ev.title}\n${ev.summary ?? ""}`.trim();

    if (!titleMatcher.test(haystack)) {
      return false;
    }
  }

  return true;
}

export function groupEventsByType(
  events: readonly CuratedEvent[],
  rules: readonly EventRule[],
): EventTypeGroup[] {
  const byType = new Map<string, CuratedEvent[]>();

  for (const ev of events) {
    const key = ev.rawType || ev.kind;
    const list = byType.get(key);

    if (list !== undefined) {
      list.push(ev);
    } else {
      byType.set(key, [ev]);
    }
  }

  const sortedRules = [...rules].sort((a, b) => {
    const pa = a.priority ?? 0;
    const pb = b.priority ?? 0;

    if (pa !== pb) {
      return pb - pa;
    }

    return a.id.localeCompare(b.id);
  });

  const groups: EventTypeGroup[] = [];

  for (const [eventType, bucket] of byType.entries()) {
    const sortedBucket = [...bucket].sort((a, b) => b.timestamp.localeCompare(a.timestamp));
    let publicCount = 0;
    let privateCount = 0;

    for (const ev of sortedBucket) {
      if (ev.public) {
        publicCount += 1;
      } else {
        privateCount += 1;
      }
    }

    const matchingRules: EventRule[] = [];

    for (const rule of sortedRules) {
      if (!rule.enabled) {
        continue;
      }

      if (!ruleHasExtraFilters(rule)) {
        const mode: EventRuleMatchMode = rule.matchMode ?? "glob";
        const typeMatcher = parseFieldMatcher(rule.typePattern ?? "", mode === "regex", false);

        if (typeMatcher.test(eventType)) {
          matchingRules.push(rule);
        }

        continue;
      }

      const draft = ruleToDraftPatterns(rule);

      for (const ev of sortedBucket) {
        if (matchesRuleDraft(ev, draft)) {
          matchingRules.push(rule);
          break;
        }
      }
    }

    let unmatchedCount = 0;

    for (const ev of sortedBucket) {
      let evMatched = false;

      for (const rule of matchingRules) {
        if (matchesRuleDraft(ev, ruleToDraftPatterns(rule))) {
          evMatched = true;
          break;
        }
      }

      if (!evMatched) {
        unmatchedCount += 1;
      }
    }

    groups.push({
      eventType,
      totalCount: sortedBucket.length,
      publicCount,
      privateCount,
      latestTimestamp: sortedBucket[0]?.timestamp ?? "",
      handled: matchingRules.length > 0 && unmatchedCount === 0,
      unmatchedCount,
      matchingRules,
      recentEvents: sortedBucket.slice(0, 5),
    });
  }

  groups.sort((a, b) => {
    if (b.latestTimestamp !== a.latestTimestamp) {
      return b.latestTimestamp.localeCompare(a.latestTimestamp);
    }

    return a.eventType.localeCompare(b.eventType);
  });

  return groups;
}
