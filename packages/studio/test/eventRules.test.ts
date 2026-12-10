import { describe, expect, it } from "vitest";

import type { CuratedEvent, EventRule } from "../src/api/schema.js";
import {
  buildTypeRuleId,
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
    repo: "bdatdo0601/big-boi",
    title: "feat: mobile responsive rules UI",
    tags: [],
    public: true,
    timestamp: "2026-12-10T10:00:00Z",
  },
  {
    id: "evt-2",
    kind: "github.pr.merged",
    rawType: "github.pr.merged",
    source: "github",
    repo: "bdatdo0601/fleet",
    title: "chore(deps): bump vitest by dependabot[bot]",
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
        repo: "^bdatdo0601/(big-boi|fleet)$",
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
          repo: "^bdatdo0601/(big-boi|fleet)$",
          titlePattern: "",
        }),
      );
    }

    expect(mergedMatches).toEqual([true, true, false]);

    expect(
      matchesRuleDraft(SAMPLE_EVENTS[1], {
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
        repo: "bdatdo0601/fleet",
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
});
