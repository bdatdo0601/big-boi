import type { MediaReview } from "../api/schema.js";

const DIACRITICS_RE = /[\u0300-\u036f]/g;
const PUNCTUATION_RE = /[-;:.'/_,"'!?()[\]{}&+~@#%^*=\\|<>]+/g;
const MULTI_SPACE_RE = /\s+/g;

export function normalizeFuzzyText(input: string): string {
  return input
    .normalize("NFD")
    .replace(DIACRITICS_RE, "")
    .toLowerCase()
    .replace(PUNCTUATION_RE, " ")
    .replace(MULTI_SPACE_RE, " ")
    .trim();
}

export function levenshteinDistance(a: string, b: string): number {
  const m = a.length;
  const n = b.length;

  if (m === 0) {
    return n;
  }

  if (n === 0) {
    return m;
  }

  let prev: number[] = Array.from({ length: n + 1 }, (_v, idx) => idx);
  let curr: number[] = Array.from({ length: n + 1 }, () => 0);

  for (let i = 1; i <= m; i += 1) {
    curr[0] = i;
    const chA = a.charCodeAt(i - 1);

    for (let j = 1; j <= n; j += 1) {
      const cost = chA === b.charCodeAt(j - 1) ? 0 : 1;
      const delCost = (prev[j] ?? 0) + 1;
      const insCost = (curr[j - 1] ?? 0) + 1;
      const subCost = (prev[j - 1] ?? 0) + cost;
      curr[j] = Math.min(delCost, insCost, subCost);
    }

    const tmp = prev;
    prev = curr;
    curr = tmp;
  }

  return prev[n] ?? 0;
}

function scoreSubsequenceMatch(compactQuery: string, normalizedCandidate: string): number {
  if (compactQuery.length < 2 || normalizedCandidate.length === 0) {
    return 0;
  }

  const words = normalizedCandidate.split(" ");
  let acronymIdx = 0;

  for (const word of words) {
    if (word.length > 0 && word[0] === compactQuery[acronymIdx]) {
      acronymIdx += 1;

      if (acronymIdx === compactQuery.length) {
        return 420;
      }
    }
  }

  if (compactQuery.length < 3) {
    return 0;
  }

  let qi = 0;
  let firstIdx = -1;
  let lastIdx = -1;
  let strongSteps = 0;

  for (let ci = 0; ci < normalizedCandidate.length && qi < compactQuery.length; ci += 1) {
    if (normalizedCandidate[ci] !== compactQuery[qi]) {
      continue;
    }

    if (firstIdx === -1) {
      firstIdx = ci;
    }

    const isBoundary = ci === 0 || normalizedCandidate[ci - 1] === " ";
    const isContiguous = lastIdx !== -1 && ci === lastIdx + 1;

    if (isBoundary || isContiguous) {
      strongSteps += 1;
    }

    lastIdx = ci;
    qi += 1;
  }

  if (qi < compactQuery.length || firstIdx === -1 || lastIdx === -1) {
    return 0;
  }

  const span = lastIdx - firstIdx + 1;
  const maxAllowedSpan = Math.max(compactQuery.length * 3, 18);

  if (span > maxAllowedSpan) {
    return 0;
  }

  const strengthRatio = strongSteps / compactQuery.length;

  if (strengthRatio < 0.6) {
    return 0;
  }

  return Math.round(180 + strengthRatio * 180);
}

function scoreTokenPair(qt: string, ct: string): number {
  if (qt === ct) {
    return 100;
  }

  if (ct.startsWith(qt) || qt.startsWith(ct)) {
    return 85;
  }

  if (ct.includes(qt) || qt.includes(ct)) {
    return 70;
  }

  const minLen = Math.min(qt.length, ct.length);
  const maxEdits = minLen >= 7 ? 2 : minLen >= 4 ? 1 : 0;

  if (maxEdits > 0 && Math.abs(qt.length - ct.length) <= maxEdits) {
    if (levenshteinDistance(qt, ct) <= maxEdits) {
      return 60;
    }
  }

  return 0;
}

export function fuzzyTextScore(query: string, candidate: string): number {
  const nq = normalizeFuzzyText(query);

  if (nq.length === 0) {
    return 1;
  }

  const nc = normalizeFuzzyText(candidate);

  if (nc.length === 0) {
    return 0;
  }

  if (nq === nc) {
    return 1000;
  }

  if (nc.startsWith(nq)) {
    return 850;
  }

  if (nc.includes(nq)) {
    return 700;
  }

  const compactQuery = nq.replace(MULTI_SPACE_RE, "");
  const compactCandidate = nc.replace(MULTI_SPACE_RE, "");

  if (compactQuery.length >= 3 && compactCandidate.includes(compactQuery)) {
    return 680;
  }

  const qTokens = nq.split(" ");
  const cTokens = nc.split(" ");
  let matchedCount = 0;
  let totalTokenScore = 0;

  for (const qt of qTokens) {
    let best = 0;

    for (const ct of cTokens) {
      const pairScore = scoreTokenPair(qt, ct);

      if (pairScore > best) {
        best = pairScore;
      }

      if (best === 100) {
        break;
      }
    }

    if (best > 0) {
      matchedCount += 1;
      totalTokenScore += best;
    }
  }

  if (matchedCount === qTokens.length) {
    return 350 + Math.round((totalTokenScore * 300) / (qTokens.length * 100));
  }

  if (qTokens.length >= 2 && matchedCount * 4 >= qTokens.length * 3) {
    return 180 + Math.round((totalTokenScore * 200) / (qTokens.length * 100));
  }

  return scoreSubsequenceMatch(compactQuery, nc);
}

function scoreMediaItem(item: MediaReview, query: string): number {
  const titleScore = fuzzyTextScore(query, item.title) * 1.0;
  const genreScore = fuzzyTextScore(query, item.genres.join(" ")) * 0.65;
  const typeScore = fuzzyTextScore(query, item.mediaType) * 0.55;
  const tagScore = fuzzyTextScore(query, item.tags.join(" ")) * 0.5;
  const bodyScore = fuzzyTextScore(query, item.body ?? "") * 0.35;

  return Math.max(titleScore, genreScore, typeScore, tagScore, bodyScore);
}

export function rankMediaReviews(items: readonly MediaReview[], query: string): MediaReview[] {
  const trimmed = query.trim();

  if (trimmed.length === 0) {
    return [...items];
  }

  const scored: Array<{
    readonly item: MediaReview;
    readonly score: number;
    readonly idx: number;
  }> = [];

  for (let i = 0; i < items.length; i += 1) {
    const item = items[i];

    if (item === undefined) {
      continue;
    }

    const score = scoreMediaItem(item, trimmed);

    if (score > 0) {
      scored.push({ item, score, idx: i });
    }
  }

  scored.sort((a, b) => {
    if (b.score !== a.score) {
      return b.score - a.score;
    }

    return a.idx - b.idx;
  });

  const out: MediaReview[] = [];

  for (const entry of scored) {
    out.push(entry.item);
  }

  return out;
}
