import { describe, expect, it } from "vitest";

import type { CuratedEvent, EventRule } from "../src/api/schema.js";
import {
  buildTypeRuleId,
  computeQuickTypeRulePriority,
  escapeRegexLiteral,
  findExactTypeRule,
  groupEventsByType,
  matchesRuleDraft,
  validateRulePatterns,
} from "../src/lib/eventRules.js";

const SAMPLE_EVENTS: readonly CuratedEvent[] = [
  {
    id: "evt-1",
    kind: "github.pr.merged",
    rawType: "github.pr.merged",
    source: "github",
    repo: "example-user/big-boi",
    title: "feat: mobile responsive rules UI",
    bullets: undefined,
    tags: [],
    public: true,
    timestamp: "2026-12-10T10:00:00Z",
  },
  {
    id: "evt-2",
    kind: "github.pr.merged",
    rawType: "github.pr.merged",
    source: "github",
    repo: "example-user/fleet",
    title: "chore(deps): bump vitest by dependabot[bot]",
    bullets: undefined,
    tags: [],
    public: false,
    timestamp: "2026-12-10T11:00:00Z",
  },
  {
    id: "evt-3",
    kind: "thought.posted",
    rawType: "bluesky.post",
    source: "bluesky",
    title: "Shipping regex event curation",
    bullets: undefined,
    tags: [],
    public: false,
    timestamp: "2026-12-10T09:00:00Z",
  },
];

describe("Studio eventRules helpers", () => {
  it("validates regex patterns cleanly and flags invalid syntax", () => {
    expect(
      validateRulePatterns({
        matchMode: "regex",
        typePattern: "^github\\.(pr\\.merged|release\\.published)$",
        source: "",
        repo: "^example-user/(big-boi|fleet)$",
        titlePattern: "",
      }),
    ).toBeNull();

    expect(
      validateRulePatterns({
        matchMode: "regex",
        typePattern: "^github\\.([unclosed",
        source: "",
        repo: "",
        titlePattern: "",
      }),
    ).toContain("Event Type pattern");
  });

  it("matches events by regex and glob patterns across type, repo, and title", () => {
    const mergedMatches: boolean[] = [];

    for (const ev of SAMPLE_EVENTS) {
      mergedMatches.push(
        matchesRuleDraft(ev, {
          matchMode: "regex",
          typePattern: "^github\\.pr\\.merged$",
          source: "",
          repo: "^example-user/(big-boi|fleet)$",
          titlePattern: "",
        }),
      );
    }

    expect(mergedMatches).toEqual([true, true, false]);

    const secondEvent = SAMPLE_EVENTS[1];

    if (secondEvent === undefined) {
      throw new Error("Expected second sample event");
    }

    expect(
      matchesRuleDraft(secondEvent, {
        matchMode: "regex",
        typePattern: ".*",
        source: "",
        repo: "",
        titlePattern: "dependabot|\\[bot\\]",
      }),
    ).toBe(true);
  });

  it("groups events by rawType and attaches matching rules", () => {
    const rules: readonly EventRule[] = [
      {
        id: "r1",
        name: "Auto Merged PRs",
        enabled: true,
        priority: 60,
        matchMode: "regex",
        typePattern: "^github\\.pr\\.merged$",
        action: "auto_public",
        tags: [],
      },
    ];

    const groups = groupEventsByType(SAMPLE_EVENTS, rules);

    expect(groups).toHaveLength(2);
    expect(groups[0]?.eventType).toBe("github.pr.merged");
    expect(groups[0]?.totalCount).toBe(2);
    expect(groups[0]?.publicCount).toBe(1);
    expect(groups[0]?.privateCount).toBe(1);
    expect(groups[0]?.matchingRules[0]?.name).toBe("Auto Merged PRs");
    expect(groups[1]?.eventType).toBe("bluesky.post");
    expect(escapeRegexLiteral("github.pr.merged")).toBe("github\\.pr\\.merged");
  });

  it("resolves deterministic quick-type rule IDs and finds existing exact-type rules", () => {
    const id = buildTypeRuleId("github.pr.merged");

    expect(id).toBe("rule-type-github.pr.merged");

    const rules: readonly EventRule[] = [
      {
        id: "rule-repo-specific",
        name: "Repo PRs",
        enabled: true,
        matchMode: "regex",
        typePattern: "^github\\.pr\\.merged$",
        repo: "example-user/fleet",
        action: "auto_public",
        tags: [],
      },
      {
        id: "rule-exact-pr",
        name: "Auto PRs",
        enabled: true,
        matchMode: "regex",
        typePattern: "^github\\.pr\\.merged$",
        action: "auto_public",
        tags: [],
      },
    ];

    expect(findExactTypeRule(rules, "github.pr.merged")?.id).toBe("rule-exact-pr");
    expect(findExactTypeRule(rules, "github.push")).toBeNull();
  });

  it("excludes non-matching scoped rules from group matchingRules and tracks handled state accurately", () => {
    const events: readonly CuratedEvent[] = [
      {
        id: "evt-human-pr",
        kind: "github.pr.merged",
        rawType: "github.pr.merged",
        source: "github",
        repo: "example-user/big-boi",
        title: "feat: clean event curator",
        bullets: undefined,
        tags: [],
        public: true,
        timestamp: "2026-12-10T12:00:00Z",
      },
      {
        id: "evt-push-fleet",
        kind: "github.push",
        rawType: "github.push",
        source: "github",
        repo: "example-user/fleet",
        title: "Push 3 commits to main",
        bullets: undefined,
        tags: [],
        public: false,
        timestamp: "2026-12-10T11:00:00Z",
      },
      {
        id: "evt-push-other",
        kind: "github.push",
        rawType: "github.push",
        source: "github",
        repo: "example-user/other",
        title: "Push 1 commit to dev",
        bullets: undefined,
        tags: [],
        public: false,
        timestamp: "2026-12-10T10:00:00Z",
      },
    ];

    const rules: readonly EventRule[] = [
      {
        id: "preset-ignore-bots",
        name: "Ignore bot PRs and bumps",
        enabled: true,
        priority: 90,
        matchMode: "regex",
        typePattern: ".*",
        titlePattern: "dependabot|renovate|\\[bot\\]",
        action: "ignore",
        tags: [],
      },
      {
        id: "rule-type-github.pr.merged",
        name: "Auto-publish github.pr.merged",
        enabled: true,
        priority: 80,
        matchMode: "regex",
        typePattern: "^github\\.pr\\.merged$",
        action: "auto_public",
        tags: [],
      },
      {
        id: "rule-push-fleet-only",
        name: "Auto-publish fleet pushes",
        enabled: true,
        priority: 80,
        matchMode: "regex",
        typePattern: "^github\\.push$",
        repo: "^example-user/fleet$",
        action: "auto_public",
        tags: [],
      },
    ];

    const groups = groupEventsByType(events, rules);
    const prGroup = groups.find((g) => g.eventType === "github.pr.merged");
    const pushGroup = groups.find((g) => g.eventType === "github.push");

    expect(prGroup?.matchingRules.map((r) => r.id)).toEqual(["rule-type-github.pr.merged"]);
    expect(prGroup?.handled).toBe(true);
    expect(prGroup?.unmatchedCount).toBe(0);

    expect(pushGroup?.matchingRules.map((r) => r.id)).toEqual(["rule-push-fleet-only"]);
    expect(pushGroup?.handled).toBe(false);
    expect(pushGroup?.unmatchedCount).toBe(1);
  });

  it("computes symmetric quick-type priorities and avoids shadowing by broad opposing rules", () => {
    expect(computeQuickTypeRulePriority([], "github.push", "auto_public")).toBe(80);
    expect(computeQuickTypeRulePriority([], "github.push", "ignore")).toBe(80);

    const rulesWithBotAndBroadIgnore: readonly EventRule[] = [
      {
        id: "ignore-bots",
        name: "Ignore bots",
        enabled: true,
        priority: 90,
        matchMode: "regex",
        typePattern: ".*",
        titlePattern: "\\[bot\\]",
        action: "ignore",
        tags: [],
      },
      {
        id: "broad-github-ignore",
        name: "Ignore all github events",
        enabled: true,
        priority: 85,
        matchMode: "glob",
        typePattern: "github.*",
        action: "ignore",
        tags: [],
      },
    ];

    expect(
      computeQuickTypeRulePriority(rulesWithBotAndBroadIgnore, "github.push", "auto_public"),
    ).toBe(90);

    const firstRule = rulesWithBotAndBroadIgnore[0];

    if (firstRule === undefined) {
      throw new Error("Expected first rule");
    }

    expect(computeQuickTypeRulePriority([firstRule], "bluesky.post", "auto_public")).toBe(80);
  });

  it("skips deterministic quick-type rule ID when the saved rule has extra filters", () => {
    const customizedRule: EventRule = {
      id: "rule-type-github.push",
      name: "Auto fleet pushes only",
      enabled: true,
      priority: 80,
      matchMode: "regex",
      typePattern: "^github\\.push$",
      repo: "example-user/fleet",
      action: "auto_public",
      tags: [],
    };

    expect(findExactTypeRule([customizedRule], "github.push")).toBeNull();
  });
});
