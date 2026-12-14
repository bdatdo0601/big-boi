import type { CuratedEvent, PostDocument } from "../api/schema.js";

export interface PostSourceFilterOption {
  readonly value: string;
  readonly label: string;
  readonly count: number;
}

const CANONICAL_SOURCE_KEYS: readonly string[] = [
  "x",
  "bluesky",
  "instagram",
  "obsidian",
  "studio",
  "github",
  "linkedin",
  "notion",
  "manual",
];

const SOURCE_LABELS = new Map<string, string>([
  ["x", "X"],
  ["bluesky", "Bluesky"],
  ["instagram", "Instagram"],
  ["obsidian", "Obsidian"],
  ["studio", "Studio"],
  ["github", "GitHub"],
  ["linkedin", "LinkedIn"],
  ["notion", "Notion"],
  ["manual", "Manual"],
]);

export function parsePostTimestampMs(iso: string | undefined): number {
  if (iso === undefined) {
    return Number.NEGATIVE_INFINITY;
  }

  const trimmed = iso.trim();

  if (trimmed.length === 0) {
    return Number.NEGATIVE_INFINITY;
  }

  const ms = Date.parse(trimmed);

  return Number.isNaN(ms) ? Number.NEGATIVE_INFINITY : ms;
}

function effectivePostTimestampMs(post: PostDocument): number {
  const pubMs = parsePostTimestampMs(post.frontmatter.publishedAt);

  if (pubMs !== Number.NEGATIVE_INFINITY) {
    return pubMs;
  }

  return parsePostTimestampMs(post.frontmatter.updatedAt);
}

export function sortPostsReverseChronological(posts: readonly PostDocument[]): PostDocument[] {
  const out = [...posts];

  out.sort((a, b) => {
    const da = effectivePostTimestampMs(a);
    const db = effectivePostTimestampMs(b);

    if (da !== db) {
      return db - da;
    }

    const ua = parsePostTimestampMs(a.frontmatter.updatedAt);
    const ub = parsePostTimestampMs(b.frontmatter.updatedAt);

    if (ua !== ub) {
      return ub - ua;
    }

    if (a.frontmatter.slug !== b.frontmatter.slug) {
      return a.frontmatter.slug < b.frontmatter.slug ? -1 : 1;
    }

    if (a.frontmatter.id !== b.frontmatter.id) {
      return a.frontmatter.id < b.frontmatter.id ? -1 : 1;
    }

    return 0;
  });

  return out;
}

export function normalizeSourceFilterKey(raw: string | undefined): string {
  if (raw === undefined) {
    return "";
  }

  let cleaned = raw.trim().toLowerCase();

  if (cleaned.startsWith("pull:")) {
    cleaned = cleaned.slice("pull:".length).trim();
  } else if (cleaned.startsWith("generic:")) {
    cleaned = cleaned.slice("generic:".length).trim();
  }

  if (cleaned === "twitter") {
    return "x";
  }

  if (cleaned === "bsky") {
    return "bluesky";
  }

  return cleaned;
}

export function formatSourceFilterLabel(sourceKey: string, fallbackDisplay?: string): string {
  const normalized = normalizeSourceFilterKey(sourceKey);
  const known = SOURCE_LABELS.get(normalized);

  if (known !== undefined) {
    return known;
  }

  if (fallbackDisplay !== undefined && fallbackDisplay.trim().length > 0) {
    return fallbackDisplay.trim();
  }

  if (normalized.length === 0) {
    return "Unknown";
  }

  return normalized.charAt(0).toUpperCase() + normalized.slice(1);
}

function buildCuratedEventMap(curatedEvents?: readonly CuratedEvent[]): Map<string, CuratedEvent> {
  const out = new Map<string, CuratedEvent>();

  if (curatedEvents === undefined) {
    return out;
  }

  for (const evt of curatedEvents) {
    out.set(evt.id, evt);
  }

  return out;
}

function resolveCuratedEventSource(
  evt: CuratedEvent,
): { readonly key: string; readonly label: string } | null {
  const rawType = (evt.rawType ?? "").trim().toLowerCase();
  const kind = evt.kind.trim().toLowerCase();
  const rawSource = evt.source.trim().toLowerCase();

  if (
    (evt.repo !== undefined && evt.repo.trim().length > 0) ||
    rawType.startsWith("bigboi.github.") ||
    rawType.startsWith("github.") ||
    kind.startsWith("bigboi.github.") ||
    kind.startsWith("github.") ||
    rawSource.includes("github")
  ) {
    return { key: "github", label: "GitHub" };
  }

  const candidate =
    evt.displaySource !== undefined && evt.displaySource.trim().length > 0
      ? evt.displaySource
      : evt.source.trim().length > 0
        ? evt.source
        : (evt.rawType?.split(".")[0] ?? "");

  const key = normalizeSourceFilterKey(candidate);

  if (key.length === 0) {
    return null;
  }

  return {
    key,
    label: formatSourceFilterLabel(key, evt.displaySource),
  };
}

export function resolvePostEventSource(
  post: PostDocument,
  eventById: ReadonlyMap<string, CuratedEvent>,
): { readonly key: string; readonly label: string } | null {
  const eventId = post.frontmatter.sourceEventId;

  if (eventId === undefined || eventId.trim().length === 0) {
    return null;
  }

  const evt = eventById.get(eventId);

  if (evt === undefined) {
    return null;
  }

  return resolveCuratedEventSource(evt);
}

export function buildPostSourceFilterOptions(
  posts: readonly PostDocument[],
  curatedEvents?: readonly CuratedEvent[],
): PostSourceFilterOption[] {
  const eventById = buildCuratedEventMap(curatedEvents);
  const counts = new Map<string, number>();
  const labels = new Map<string, string>();
  const canonicalSet = new Set<string>(CANONICAL_SOURCE_KEYS);

  for (const key of CANONICAL_SOURCE_KEYS) {
    counts.set(key, 0);
    labels.set(key, formatSourceFilterLabel(key));
  }

  let eventPromotedCount = 0;

  for (const post of posts) {
    const matchedKeys = new Set<string>();
    const postKey = normalizeSourceFilterKey(post.frontmatter.source);

    if (postKey.length > 0) {
      matchedKeys.add(postKey);

      if (!labels.has(postKey)) {
        labels.set(postKey, formatSourceFilterLabel(postKey, post.frontmatter.source));
      }
    }

    const evtSource = resolvePostEventSource(post, eventById);

    if (evtSource !== null) {
      matchedKeys.add(evtSource.key);

      if (!labels.has(evtSource.key)) {
        labels.set(evtSource.key, evtSource.label);
      }
    }

    if (
      post.frontmatter.sourceEventId !== undefined &&
      post.frontmatter.sourceEventId.trim().length > 0
    ) {
      eventPromotedCount += 1;
    }

    for (const key of matchedKeys) {
      counts.set(key, (counts.get(key) ?? 0) + 1);
    }
  }

  if (curatedEvents !== undefined) {
    for (const evt of curatedEvents) {
      const resolved = resolveCuratedEventSource(evt);

      if (resolved !== null && !counts.has(resolved.key)) {
        counts.set(resolved.key, 0);
        labels.set(resolved.key, resolved.label);
      }
    }
  }

  const populated: PostSourceFilterOption[] = [];
  const emptyCanonical: PostSourceFilterOption[] = [];
  const emptyExtra: PostSourceFilterOption[] = [];

  for (const [key, count] of counts.entries()) {
    const opt: PostSourceFilterOption = {
      value: key,
      label: labels.get(key) ?? formatSourceFilterLabel(key),
      count,
    };

    if (count > 0) {
      populated.push(opt);
    } else if (canonicalSet.has(key)) {
      emptyCanonical.push(opt);
    } else {
      emptyExtra.push(opt);
    }
  }

  populated.sort((a, b) => {
    if (a.count !== b.count) {
      return b.count - a.count;
    }

    return a.label.localeCompare(b.label);
  });

  emptyExtra.sort((a, b) => a.label.localeCompare(b.label));

  const result: PostSourceFilterOption[] = [
    { value: "all", label: "All sources", count: posts.length },
  ];

  if (eventPromotedCount > 0 || (curatedEvents !== undefined && curatedEvents.length > 0)) {
    result.push({
      value: "event:any",
      label: "All event sources",
      count: eventPromotedCount,
    });
  }

  for (const opt of populated) {
    result.push(opt);
  }

  for (const opt of emptyCanonical) {
    result.push(opt);
  }

  for (const opt of emptyExtra) {
    result.push(opt);
  }

  return result;
}

export function filterPostsBySource(
  posts: readonly PostDocument[],
  sourceFilter: string,
  curatedEvents?: readonly CuratedEvent[],
): PostDocument[] {
  if (sourceFilter === "all" || sourceFilter.trim().length === 0) {
    return [...posts];
  }

  if (sourceFilter === "event:any") {
    const out: PostDocument[] = [];

    for (const post of posts) {
      if (
        post.frontmatter.sourceEventId !== undefined &&
        post.frontmatter.sourceEventId.trim().length > 0
      ) {
        out.push(post);
      }
    }

    return out;
  }

  const target = normalizeSourceFilterKey(sourceFilter);
  const eventById = buildCuratedEventMap(curatedEvents);
  const out: PostDocument[] = [];

  for (const post of posts) {
    const postKey = normalizeSourceFilterKey(post.frontmatter.source);

    if (postKey === target) {
      out.push(post);
      continue;
    }

    const evtSource = resolvePostEventSource(post, eventById);

    if (evtSource !== null && evtSource.key === target) {
      out.push(post);
    }
  }

  return out;
}

export function formatPostListDate(post: PostDocument): string {
  const raw =
    post.frontmatter.publishedAt !== undefined && post.frontmatter.publishedAt.trim().length > 0
      ? post.frontmatter.publishedAt
      : post.frontmatter.updatedAt;

  const ms = parsePostTimestampMs(raw);

  if (ms === Number.NEGATIVE_INFINITY) {
    return "";
  }

  return new Date(ms).toISOString().slice(0, 10);
}
