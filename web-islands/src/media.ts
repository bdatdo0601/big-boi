import {
  currentViewportWidth,
  isEditableTarget,
  isSearchShortcutKey,
  queryAllHtml,
  queryHtml,
  safeMediaUrl,
} from "./dom.js";

let activeMediaController: AbortController | null = null;

export function cleanupMediaIsland(): void {
  if (activeMediaController !== null) {
    activeMediaController.abort();
    activeMediaController = null;
  }
}

export interface MediaFilterCriteria {
  readonly status: string;
  readonly mediaType: string;
  readonly genre: string;
  readonly query: string;
  readonly gradeTier?: string;
}

export interface MediaActiveFilterState {
  readonly mediaType: string;
  readonly genre: string;
  readonly gradeTier: string;
  readonly query: string;
  readonly groupMode: string;
}

export function countActiveMediaFilters(state: MediaActiveFilterState): number {
  let count = 0;

  if (state.query.trim().length > 0) {
    count += 1;
  }

  if (state.mediaType !== "all") {
    count += 1;
  }

  if (state.gradeTier !== "all") {
    count += 1;
  }

  if (state.genre !== "all") {
    count += 1;
  }

  if (state.groupMode !== "grade") {
    count += 1;
  }

  return count;
}

export function formatMediaCountText(visibleCount: number, totalCount: number): string {
  if (visibleCount === totalCount) {
    return `${String(totalCount)} entries`;
  }

  return `${String(visibleCount)} / ${String(totalCount)} entries`;
}

export interface MediaCardAttrs {
  readonly status: string;
  readonly mediaType: string;
  readonly genres: readonly string[];
  readonly searchText: string;
  readonly gradeTier?: string;
}

interface GradeTierMeta {
  readonly tier: string;
  readonly badgeText: string;
  readonly label: string;
  readonly range: string;
  readonly cssClass: string;
}

const ORDERED_GRADE_TIERS: readonly GradeTierMeta[] = [
  {
    tier: "S",
    badgeText: "S TIER",
    label: "Masterpiece",
    range: "90–100",
    cssClass: "media-grade-s",
  },
  { tier: "A", badgeText: "A TIER", label: "Great", range: "80–89", cssClass: "media-grade-a" },
  { tier: "B", badgeText: "B TIER", label: "Good", range: "70–79", cssClass: "media-grade-b" },
  { tier: "C", badgeText: "C TIER", label: "Decent", range: "60–69", cssClass: "media-grade-c" },
  {
    tier: "D",
    badgeText: "D TIER",
    label: "Below Average",
    range: "Below 60",
    cssClass: "media-grade-d",
  },
  {
    tier: "unrated",
    badgeText: "UNRATED",
    label: "Unrated",
    range: "No Grade Yet",
    cssClass: "media-grade-unrated",
  },
];

export function mediaMasonryColsForWidth(width: number): number {
  if (width < 480) {
    return 2;
  }

  if (width < 640) {
    return 3;
  }

  if (width < 900) {
    return 4;
  }

  if (width < 1180) {
    return 5;
  }

  if (width < 1400) {
    return 6;
  }

  if (width < 1600) {
    return 7;
  }

  return 8;
}

const FUZZY_DIACRITICS_RE = /[\u0300-\u036f]/g;
const FUZZY_PUNCTUATION_RE = /[-;:.'/_,"'!?()[\]{}&+~@#%^*=\\|<>]+/g;
const FUZZY_MULTI_SPACE_RE = /\s+/g;

function normalizeMediaFuzzyText(input: string): string {
  return input
    .normalize("NFD")
    .replace(FUZZY_DIACRITICS_RE, "")
    .toLowerCase()
    .replace(FUZZY_PUNCTUATION_RE, " ")
    .replace(FUZZY_MULTI_SPACE_RE, " ")
    .trim();
}

function mediaLevenshteinDistance(a: string, b: string): number {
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

function mediaTokenMatches(qt: string, cTokens: readonly string[]): boolean {
  for (const ct of cTokens) {
    if (qt === ct || ct.startsWith(qt) || qt.startsWith(ct) || ct.includes(qt) || qt.includes(ct)) {
      return true;
    }

    const minLen = Math.min(qt.length, ct.length);
    const maxEdits = minLen >= 7 ? 2 : minLen >= 4 ? 1 : 0;

    if (
      maxEdits > 0 &&
      Math.abs(qt.length - ct.length) <= maxEdits &&
      mediaLevenshteinDistance(qt, ct) <= maxEdits
    ) {
      return true;
    }
  }

  return false;
}

function mediaSubsequenceMatches(compactQuery: string, normalizedText: string): boolean {
  if (compactQuery.length < 2 || normalizedText.length === 0) {
    return false;
  }

  const words = normalizedText.split(" ");
  let acronymIdx = 0;

  for (const word of words) {
    if (word.length > 0 && word[0] === compactQuery[acronymIdx]) {
      acronymIdx += 1;

      if (acronymIdx === compactQuery.length) {
        return true;
      }
    }
  }

  if (compactQuery.length < 3) {
    return false;
  }

  let qi = 0;
  let firstIdx = -1;
  let lastIdx = -1;
  let strongSteps = 0;

  for (let ci = 0; ci < normalizedText.length && qi < compactQuery.length; ci += 1) {
    if (normalizedText[ci] !== compactQuery[qi]) {
      continue;
    }

    if (firstIdx === -1) {
      firstIdx = ci;
    }

    const isBoundary = ci === 0 || normalizedText[ci - 1] === " ";
    const isContiguous = lastIdx !== -1 && ci === lastIdx + 1;

    if (isBoundary || isContiguous) {
      strongSteps += 1;
    }

    lastIdx = ci;
    qi += 1;
  }

  if (qi < compactQuery.length || firstIdx === -1 || lastIdx === -1) {
    return false;
  }

  const span = lastIdx - firstIdx + 1;

  if (span > Math.max(compactQuery.length * 3, 18)) {
    return false;
  }

  return strongSteps / compactQuery.length >= 0.6;
}

export function fuzzyTextMatches(query: string, text: string): boolean {
  const nq = normalizeMediaFuzzyText(query);

  if (nq.length === 0) {
    return true;
  }

  const nt = normalizeMediaFuzzyText(text);

  if (nt.length === 0) {
    return false;
  }

  if (nt.includes(nq)) {
    return true;
  }

  const compactQuery = nq.replace(FUZZY_MULTI_SPACE_RE, "");
  const compactText = nt.replace(FUZZY_MULTI_SPACE_RE, "");

  if (compactQuery.length >= 3 && compactText.includes(compactQuery)) {
    return true;
  }

  const qTokens = nq.split(" ");
  const cTokens = nt.split(" ");
  let matchedCount = 0;

  for (const qt of qTokens) {
    if (mediaTokenMatches(qt, cTokens)) {
      matchedCount += 1;
    }
  }

  if (matchedCount === qTokens.length) {
    return true;
  }

  if (qTokens.length >= 2 && matchedCount * 4 >= qTokens.length * 3) {
    return true;
  }

  return mediaSubsequenceMatches(compactQuery, nt);
}

export function matchesMediaFilter(card: MediaCardAttrs, criteria: MediaFilterCriteria): boolean {
  const statusMatch = criteria.status === "all" || card.status === criteria.status;
  const typeMatch = criteria.mediaType === "all" || card.mediaType === criteria.mediaType;
  const genreMatch = criteria.genre === "all" || card.genres.includes(criteria.genre);
  const wantTier = criteria.gradeTier ?? "all";
  const tierMatch = wantTier === "all" || (card.gradeTier ?? "") === wantTier;
  const queryMatch = fuzzyTextMatches(criteria.query, card.searchText);

  return statusMatch && typeMatch && genreMatch && tierMatch && queryMatch;
}

function cardScore(card: HTMLElement): number {
  const parsed = Number.parseInt(card.dataset["gradeScore"] ?? "-1", 10);

  return Number.isNaN(parsed) ? -1 : parsed;
}

function compareMediaCards(a: HTMLElement, b: HTMLElement): number {
  const scoreDiff = cardScore(b) - cardScore(a);

  if (scoreDiff !== 0) {
    return scoreDiff;
  }

  const titleA = (a.dataset["title"] ?? "").toLowerCase();
  const titleB = (b.dataset["title"] ?? "").toLowerCase();

  return titleA.localeCompare(titleB);
}

function buildMasonryGrid(cards: HTMLElement[], colCount: number): HTMLElement {
  const grid = document.createElement("div");
  grid.dataset["mediaMasonry"] = "";
  grid.className = "flex w-full items-start gap-2.5 sm:gap-3";

  const cols: HTMLElement[] = [];

  for (let i = 0; i < colCount; i += 1) {
    const col = document.createElement("div");
    col.className = "flex min-w-0 flex-1 flex-col gap-2.5 sm:gap-3";
    cols.push(col);
  }

  for (const [idx, card] of cards.entries()) {
    const bucket = cols[idx % colCount];

    if (bucket !== undefined) {
      bucket.appendChild(card);
    }
  }

  grid.replaceChildren(...cols);

  return grid;
}

function buildSectionElement(
  badgeText: string,
  badgeClass: string,
  title: string,
  subtitle: string,
  cards: HTMLElement[],
  colCount: number,
): HTMLElement {
  const section = document.createElement("section");
  section.dataset["mediaSection"] = "";
  section.className = "space-y-3";

  const header = document.createElement("div");
  header.className = "flex items-center gap-3";

  const badge = document.createElement("span");
  badge.className = `inline-flex items-center justify-center rounded-lg px-2.5 py-1 text-xs font-extrabold shadow-sm ${badgeClass}`;
  badge.textContent = badgeText;

  const titleWrap = document.createElement("div");
  titleWrap.className = "flex flex-wrap items-baseline gap-2";

  const heading = document.createElement("h2");
  heading.className = "text-lg font-bold text-foreground sm:text-xl";
  heading.textContent = title;
  titleWrap.appendChild(heading);

  if (subtitle.length > 0) {
    const sub = document.createElement("span");
    sub.className = "text-xs font-semibold text-muted-foreground";
    sub.textContent = subtitle;
    titleWrap.appendChild(sub);
  }

  const rule = document.createElement("div");
  rule.className = "h-px flex-1 bg-border/70";

  const countBadge = document.createElement("span");
  countBadge.dataset["sectionCount"] = "";
  countBadge.className =
    "rounded-full border border-border/70 bg-popover px-2.5 py-0.5 text-xs font-bold text-popover-foreground";
  countBadge.textContent = String(cards.length);

  header.append(badge, titleWrap, rule, countBadge);
  section.append(header, buildMasonryGrid(cards, colCount));

  return section;
}

export interface BubbleAnchorRect {
  readonly left: number;
  readonly top: number;
  readonly width: number;
  readonly height: number;
}

export interface BubblePlacement {
  readonly left: number;
  readonly top: number;
  readonly placement: "top" | "bottom";
  readonly arrowX: number;
}

export function computeBubblePosition(
  anchor: BubbleAnchorRect,
  bubbleWidth: number,
  bubbleHeight: number,
  viewportWidth: number,
  viewportHeight: number,
): BubblePlacement {
  const margin = 12;
  const gap = 12;
  const anchorCenterX = anchor.left + anchor.width / 2;
  const maxLeft = Math.max(margin, viewportWidth - bubbleWidth - margin);
  const left = Math.min(Math.max(margin, anchorCenterX - bubbleWidth / 2), maxLeft);
  const rawArrowX = anchorCenterX - left;
  const arrowX = Math.min(Math.max(20, rawArrowX), Math.max(20, bubbleWidth - 20));

  const spaceAbove = anchor.top - margin;
  const spaceBelow = viewportHeight - (anchor.top + anchor.height) - margin;
  const fitsTop = spaceAbove >= bubbleHeight + gap;
  const preferBottom = !fitsTop && spaceBelow > spaceAbove;

  if (preferBottom) {
    const rawTop = anchor.top + anchor.height + gap;
    const maxTop = Math.max(margin, viewportHeight - bubbleHeight - margin);

    return {
      left: Math.round(left),
      top: Math.round(Math.min(rawTop, maxTop)),
      placement: "bottom",
      arrowX: Math.round(arrowX),
    };
  }

  const rawTop = anchor.top - bubbleHeight - gap;

  return {
    left: Math.round(left),
    top: Math.round(Math.max(margin, rawTop)),
    placement: "top",
    arrowX: Math.round(arrowX),
  };
}

function buildMetaBadge(text: string, className: string): HTMLSpanElement {
  const span = document.createElement("span");
  span.className = className;
  span.textContent = text;

  return span;
}

function cloneThoughtNodes(card: HTMLElement): Node[] {
  const source = queryHtml("[data-media-thought-html]", card);

  if (source === null) {
    return [];
  }

  return Array.from(source.childNodes, (node) => node.cloneNode(true));
}

export function initMediaIsland(): void {
  cleanupMediaIsland();
  const root = queryHtml("[data-media-view]");

  if (root === null || root.dataset["wired"] === "true") {
    return;
  }

  const controller = new AbortController();
  activeMediaController = controller;
  const { signal } = controller;

  root.dataset["wired"] = "true";
  signal.addEventListener(
    "abort",
    () => {
      delete root.dataset["wired"];
    },
    { once: true },
  );
  const cards = queryAllHtml("[data-media-card]", root);
  const toolbar = queryHtml("[data-media-toolbar]", root);
  const filtersToggle = queryHtml("[data-media-filters-toggle]", root);
  const filtersPanel = queryHtml("[data-media-filters-panel]", root);
  const filtersClose = queryHtml("[data-media-filters-close]", root);
  const activeCountEl = queryHtml("[data-media-active-count]", root);
  const searchClearBtn = queryHtml("[data-media-search-clear]", root);
  const resetBtn = queryHtml("[data-media-reset]", root);
  const resetQuickBtn = queryHtml("[data-media-reset-quick]", root);
  const floatingTrigger = queryHtml("[data-media-floating-trigger]", root);
  const floatingCountEl = queryHtml("[data-media-floating-count]", root);
  const sectionsContainer = queryHtml("[data-media-sections]", root);
  const statusButtons = queryAllHtml("[data-media-status]", root);
  const typePills = queryAllHtml("[data-media-type-pill]", root);
  const typeSelect = root.querySelector("select[data-media-type]");
  const gradePills = queryAllHtml("[data-media-grade]", root);
  const genreSelect = root.querySelector("select[data-media-genre]");
  const groupButtons = queryAllHtml("[data-media-group]", root);
  const searchInput = root.querySelector("input[data-media-search]");
  const countEl = queryHtml("[data-media-count]", root);
  const emptyEl = queryHtml("[data-media-empty]", root);
  const bubbleEl = queryHtml("[data-media-thought-bubble]", root);
  const bubbleTitleEl = queryHtml("[data-media-bubble-title]", root);
  const bubbleMetaEl = queryHtml("[data-media-bubble-meta]", root);
  const bubbleBodyEl = queryHtml("[data-media-bubble-body]", root);
  const bubbleFooterEl = queryHtml("[data-media-bubble-footer]", root);
  const bubbleExpandBtn = queryHtml("[data-media-bubble-expand]", root);
  const modalEl = queryHtml("[data-media-thought-modal]", root);
  const modalPosterEl = root.querySelector("[data-media-modal-poster]");
  const modalMetaEl = queryHtml("[data-media-modal-meta]", root);
  const modalTitleEl = queryHtml("[data-media-modal-title]", root);
  const modalGenresEl = queryHtml("[data-media-modal-genres]", root);
  const modalBodyEl = queryHtml("[data-media-modal-body]", root);
  const modalCloseBtn = queryHtml("[data-media-modal-close]", root);

  let activeBubbleCard: HTMLElement | null = null;
  let lastTriggerEl: HTMLElement | null = null;
  let showTimer = 0;
  let hideTimer = 0;

  const clearTimers = (): void => {
    window.clearTimeout(showTimer);
    window.clearTimeout(hideTimer);
    showTimer = 0;
    hideTimer = 0;
  };

  signal.addEventListener("abort", clearTimers, { once: true });

  const hideBubble = (): void => {
    clearTimers();
    activeBubbleCard = null;

    if (bubbleEl !== null) {
      bubbleEl.classList.add("hidden");
    }
  };

  const positionBubble = (anchorEl: HTMLElement): void => {
    if (bubbleEl === null) {
      return;
    }

    const anchorRect = anchorEl.getBoundingClientRect();
    const bubbleRect = bubbleEl.getBoundingClientRect();

    const placed = computeBubblePosition(
      {
        left: anchorRect.left,
        top: anchorRect.top,
        width: anchorRect.width,
        height: anchorRect.height,
      },
      bubbleRect.width > 0 ? bubbleRect.width : 320,
      bubbleRect.height > 0 ? bubbleRect.height : 140,
      currentViewportWidth(),
      window.innerHeight,
    );

    bubbleEl.style.left = `${String(placed.left)}px`;
    bubbleEl.style.top = `${String(placed.top)}px`;
    bubbleEl.style.setProperty("--bubble-arrow-x", `${String(placed.arrowX)}px`);
    bubbleEl.dataset["placement"] = placed.placement;
  };

  const showBubbleForCard = (card: HTMLElement, anchorEl: HTMLElement): void => {
    if (bubbleEl === null || card.dataset["hasThoughts"] !== "true") {
      return;
    }

    clearTimers();
    activeBubbleCard = card;

    if (bubbleTitleEl !== null) {
      bubbleTitleEl.textContent = card.dataset["title"] ?? "";
    }

    if (bubbleMetaEl !== null) {
      const parts: string[] = [];
      const mediaType = card.dataset["type"] ?? "";
      const ratingDisplay = card.dataset["ratingDisplay"] ?? "";
      const statusLabel = card.dataset["statusLabel"] ?? "";

      if (mediaType.length > 0) {
        parts.push(mediaType);
      }

      if (ratingDisplay.length > 0) {
        parts.push(ratingDisplay);
      } else if (statusLabel.length > 0) {
        parts.push(statusLabel);
      }

      bubbleMetaEl.textContent = parts.join(" · ");
    }

    const isLong = card.dataset["thoughtLong"] === "true";

    if (bubbleBodyEl !== null) {
      if (isLong) {
        const excerptP = document.createElement("p");
        excerptP.textContent = card.dataset["thoughtExcerpt"] ?? "";
        bubbleBodyEl.replaceChildren(excerptP);
      } else {
        bubbleBodyEl.replaceChildren(...cloneThoughtNodes(card));
      }
    }

    if (bubbleFooterEl !== null) {
      bubbleFooterEl.classList.toggle("hidden", !isLong);
    }

    bubbleEl.classList.remove("hidden");
    positionBubble(anchorEl);
  };

  const scheduleShowBubble = (card: HTMLElement, anchorEl: HTMLElement): void => {
    clearTimers();
    showTimer = window.setTimeout(() => {
      showBubbleForCard(card, anchorEl);
    }, 110);
  };

  const scheduleHideBubble = (): void => {
    window.clearTimeout(showTimer);
    window.clearTimeout(hideTimer);
    hideTimer = window.setTimeout(() => {
      hideBubble();
    }, 180);
  };

  const closeModal = (): void => {
    if (modalEl === null || modalEl.classList.contains("hidden")) {
      return;
    }

    modalEl.classList.add("hidden");
    modalEl.classList.remove("flex");

    if (lastTriggerEl !== null && lastTriggerEl.isConnected) {
      lastTriggerEl.focus();
    }

    lastTriggerEl = null;
  };

  const openModalForCard = (card: HTMLElement, triggerEl?: HTMLElement): void => {
    if (modalEl === null || card.dataset["hasThoughts"] !== "true") {
      return;
    }

    hideBubble();
    lastTriggerEl = triggerEl ?? null;

    if (modalTitleEl !== null) {
      modalTitleEl.textContent = card.dataset["title"] ?? "";
    }

    if (modalPosterEl instanceof HTMLImageElement) {
      const posterUrl = card.dataset["posterUrl"] ?? "";
      const safePoster = safeMediaUrl(posterUrl);

      if (safePoster !== null) {
        modalPosterEl.src = safePoster;
        modalPosterEl.alt = `${card.dataset["title"] ?? "Media"} poster`;
        modalPosterEl.classList.remove("hidden");
      } else {
        modalPosterEl.src = "";
        modalPosterEl.alt = "";
        modalPosterEl.classList.add("hidden");
      }
    }

    if (modalMetaEl !== null) {
      const badges: HTMLSpanElement[] = [];
      const mediaType = card.dataset["type"] ?? "";
      const statusLabel = card.dataset["statusLabel"] ?? "";
      const gradeTier = card.dataset["gradeTier"] ?? "unrated";
      const ratingDisplay = card.dataset["ratingDisplay"] ?? "";
      const gradeClass = card.dataset["gradeClass"] ?? "media-grade-unrated";
      const addedDate = card.dataset["addedDate"] ?? "";

      if (mediaType.length > 0) {
        badges.push(
          buildMetaBadge(
            mediaType,
            "rounded-md bg-primary/15 px-2 py-0.5 text-[10px] uppercase tracking-wide text-primary",
          ),
        );
      }

      if (statusLabel.length > 0) {
        badges.push(
          buildMetaBadge(
            statusLabel,
            "rounded-full border border-border bg-background px-2 py-0.5 text-[10px] text-foreground",
          ),
        );
      }

      if (gradeTier !== "unrated" && ratingDisplay.length > 0) {
        badges.push(
          buildMetaBadge(
            `${gradeTier} · ${ratingDisplay}`,
            `rounded-full px-2 py-0.5 text-[10px] font-extrabold ${gradeClass}`,
          ),
        );
      }

      if (addedDate.length > 0) {
        badges.push(buildMetaBadge(addedDate, "text-[10px] font-medium text-muted-foreground"));
      }

      modalMetaEl.replaceChildren(...badges);
    }

    if (modalGenresEl !== null) {
      const rawGenres = card.dataset["genres"] ?? "";
      const genreBadges: HTMLSpanElement[] = [];

      if (rawGenres.length > 0) {
        for (const genre of rawGenres.split("|")) {
          if (genre.length > 0) {
            genreBadges.push(
              buildMetaBadge(
                genre,
                "rounded-md border border-border/60 bg-background/70 px-1.5 py-0.5 text-[10px] font-semibold text-foreground",
              ),
            );
          }
        }
      }

      modalGenresEl.replaceChildren(...genreBadges);
    }

    if (modalBodyEl !== null) {
      modalBodyEl.replaceChildren(...cloneThoughtNodes(card));
    }

    modalEl.classList.remove("hidden");
    modalEl.classList.add("flex");

    if (modalCloseBtn !== null) {
      modalCloseBtn.focus();
    }
  };

  for (const card of cards) {
    if (card.dataset["hasThoughts"] !== "true") {
      continue;
    }

    const triggerBtn = queryHtml("[data-media-thought-trigger]", card);
    const posterBadgeBtn = queryHtml("[data-media-thought-badge]", card);

    const anchorForCard = (): HTMLElement => triggerBtn ?? card;

    card.addEventListener("pointerenter", (e: PointerEvent) => {
      if (e.pointerType === "touch") {
        return;
      }

      scheduleShowBubble(card, anchorForCard());
    });

    card.addEventListener("pointerleave", (e: PointerEvent) => {
      if (e.pointerType === "touch") {
        return;
      }

      scheduleHideBubble();
    });

    if (triggerBtn !== null) {
      triggerBtn.addEventListener("focus", () => {
        showBubbleForCard(card, triggerBtn);
      });

      triggerBtn.addEventListener("blur", () => {
        scheduleHideBubble();
      });

      triggerBtn.addEventListener("click", (e: MouseEvent) => {
        e.stopPropagation();
        openModalForCard(card, triggerBtn);
      });
    }

    if (posterBadgeBtn !== null) {
      posterBadgeBtn.addEventListener("click", (e: MouseEvent) => {
        e.stopPropagation();
        openModalForCard(card, posterBadgeBtn);
      });
    }
  }

  if (bubbleEl !== null) {
    bubbleEl.addEventListener("pointerenter", () => {
      window.clearTimeout(hideTimer);
      hideTimer = 0;
    });

    bubbleEl.addEventListener("pointerleave", () => {
      scheduleHideBubble();
    });
  }

  if (bubbleExpandBtn !== null) {
    bubbleExpandBtn.addEventListener("click", () => {
      if (activeBubbleCard !== null) {
        openModalForCard(activeBubbleCard, bubbleExpandBtn);
      }
    });
  }

  if (modalCloseBtn !== null) {
    modalCloseBtn.addEventListener("click", closeModal);
  }

  if (modalEl !== null) {
    modalEl.addEventListener("click", (e: MouseEvent) => {
      if (e.target === modalEl) {
        closeModal();
      }
    });
  }

  let activeStatus = "all";
  let activeType = "all";
  let activeGenre = "all";
  let activeGrade = "all";
  let groupMode = "grade";
  let query = "";
  let filtersOpen = false;
  let lastColCount = 0;

  const syncFloatingTrigger = (): void => {
    if (floatingTrigger === null || toolbar === null) {
      return;
    }

    const scrolledPast = toolbar.getBoundingClientRect().bottom < 64;
    const showFloating = scrolledPast && !filtersOpen;
    floatingTrigger.classList.toggle("hidden", !showFloating);
    floatingTrigger.classList.toggle("inline-flex", showFloating);
  };

  const syncFilterIndicators = (): void => {
    const activeCount = countActiveMediaFilters({
      mediaType: activeType,
      genre: activeGenre,
      gradeTier: activeGrade,
      query,
      groupMode,
    });

    const hasActive = activeCount > 0;
    const rawHasText = query.length > 0;

    if (activeCountEl !== null) {
      activeCountEl.textContent = String(activeCount);
      activeCountEl.classList.toggle("hidden", !hasActive);
    }

    if (floatingCountEl !== null) {
      floatingCountEl.textContent = String(activeCount);
      floatingCountEl.classList.toggle("hidden", !hasActive);
    }

    if (resetBtn !== null) {
      resetBtn.classList.toggle("hidden", !hasActive);
    }

    if (resetQuickBtn !== null) {
      resetQuickBtn.classList.toggle("hidden", !hasActive);
    }

    if (searchClearBtn !== null) {
      searchClearBtn.classList.toggle("hidden", !rawHasText);
      searchClearBtn.classList.toggle("flex", rawHasText);
    }

    if (filtersToggle !== null) {
      const highlighted = filtersOpen || hasActive;
      filtersToggle.className = highlighted
        ? "btn btn-sm border-primary text-primary"
        : "btn btn-sm";
    }
  };

  const syncTypePillStyles = (): void => {
    for (const candidate of typePills) {
      const selected = (candidate.dataset["mediaTypePill"] ?? "all") === activeType;
      candidate.className = `cursor-pointer rounded-full px-2.5 py-0.5 text-[11px] transition-colors ${
        selected
          ? "bg-primary font-bold text-primary-foreground shadow-sm"
          : "bg-background/80 font-semibold text-foreground hover:bg-primary hover:text-primary-foreground"
      }`;
    }
  };

  const syncGradePillStyles = (): void => {
    for (const candidate of gradePills) {
      const tier = candidate.dataset["mediaGrade"] ?? "all";
      const selected = tier === activeGrade;

      if (tier === "all") {
        candidate.className = selected
          ? "cursor-pointer rounded-full border border-primary bg-primary px-2.5 py-0.5 text-[11px] font-bold text-primary-foreground shadow-sm"
          : "cursor-pointer rounded-full border border-border bg-background/80 px-2.5 py-0.5 text-[11px] font-bold text-foreground hover:border-primary";
      } else {
        const meta = ORDERED_GRADE_TIERS.find((t) => t.tier === tier);
        const tierClass = meta?.cssClass ?? "media-grade-unrated";
        candidate.className = selected
          ? `cursor-pointer rounded-full border-2 border-foreground px-2.5 py-0.5 text-[11px] font-extrabold shadow-sm ${tierClass}`
          : `cursor-pointer rounded-full border border-transparent px-2.5 py-0.5 text-[11px] font-bold opacity-85 transition hover:opacity-100 ${tierClass}`;
      }
    }
  };

  const syncGroupButtonStyles = (): void => {
    for (const candidate of groupButtons) {
      const selected = (candidate.dataset["mediaGroup"] ?? "grade") === groupMode;
      candidate.className = selected
        ? "cursor-pointer rounded-md bg-primary px-2 py-1 text-primary-foreground"
        : "cursor-pointer rounded-md px-2 py-1 text-foreground transition-colors hover:text-primary";
    }
  };

  const openFiltersPanel = (): void => {
    filtersOpen = true;

    if (filtersPanel !== null) {
      filtersPanel.classList.remove("hidden");
    }

    if (filtersToggle !== null) {
      filtersToggle.setAttribute("aria-expanded", "true");
    }

    syncFilterIndicators();
    syncFloatingTrigger();

    if (searchInput instanceof HTMLInputElement) {
      searchInput.focus();
    }
  };

  const closeFiltersPanel = (): void => {
    filtersOpen = false;

    if (filtersPanel !== null) {
      filtersPanel.classList.add("hidden");
    }

    if (filtersToggle !== null) {
      filtersToggle.setAttribute("aria-expanded", "false");
    }

    syncFilterIndicators();
    syncFloatingTrigger();
  };

  const applyFilterAndLayout = (): void => {
    hideBubble();
    const visible: HTMLElement[] = [];

    for (const card of cards) {
      const cardGenresRaw = card.dataset["genres"] ?? "";

      const matched = matchesMediaFilter(
        {
          status: card.dataset["status"] ?? "",
          mediaType: card.dataset["type"] ?? "",
          genres: cardGenresRaw.length > 0 ? cardGenresRaw.split("|") : [],
          searchText: card.dataset["search"] ?? "",
          gradeTier: card.dataset["gradeTier"] ?? "",
        },
        {
          status: activeStatus,
          mediaType: activeType,
          genre: activeGenre,
          gradeTier: activeGrade,
          query,
        },
      );

      if (matched) {
        card.classList.remove("hidden");
        visible.push(card);
      } else {
        card.classList.add("hidden");
      }
    }

    if (countEl !== null) {
      countEl.textContent = formatMediaCountText(visible.length, cards.length);
    }

    if (emptyEl !== null) {
      emptyEl.classList.toggle("hidden", visible.length > 0 || cards.length === 0);
    }

    if (sectionsContainer === null) {
      return;
    }

    const colCount = mediaMasonryColsForWidth(currentViewportWidth());
    lastColCount = colCount;

    if (visible.length === 0) {
      sectionsContainer.replaceChildren();

      return;
    }

    if (groupMode === "none") {
      const sorted = [...visible].sort(compareMediaCards);
      sectionsContainer.replaceChildren(buildMasonryGrid(sorted, colCount));

      return;
    }

    if (groupMode === "type") {
      const byType = new Map<string, HTMLElement[]>();

      for (const card of visible) {
        const mediaType = card.dataset["type"] ?? "Media";
        const key = mediaType.length > 0 ? mediaType : "Media";
        const bucket = byType.get(key) ?? [];
        bucket.push(card);
        byType.set(key, bucket);
      }

      const typeNames = [...byType.keys()].sort((a, b) => a.localeCompare(b));
      const builtSections: HTMLElement[] = [];

      for (const typeName of typeNames) {
        const bucket = byType.get(typeName) ?? [];
        const sorted = [...bucket].sort(compareMediaCards);
        builtSections.push(
          buildSectionElement(
            typeName.toUpperCase(),
            "bg-primary text-primary-foreground",
            typeName,
            "",
            sorted,
            colCount,
          ),
        );
      }

      sectionsContainer.replaceChildren(...builtSections);

      return;
    }

    const byGrade = new Map<string, HTMLElement[]>();

    for (const card of visible) {
      const tier = card.dataset["gradeTier"] ?? "unrated";
      const bucket = byGrade.get(tier) ?? [];
      bucket.push(card);
      byGrade.set(tier, bucket);
    }

    const builtSections: HTMLElement[] = [];

    for (const meta of ORDERED_GRADE_TIERS) {
      const bucket = byGrade.get(meta.tier);

      if (bucket === undefined || bucket.length === 0) {
        continue;
      }

      const sorted = [...bucket].sort(compareMediaCards);
      builtSections.push(
        buildSectionElement(
          meta.badgeText,
          meta.cssClass,
          meta.label,
          meta.range,
          sorted,
          colCount,
        ),
      );
    }

    sectionsContainer.replaceChildren(...builtSections);
  };

  const resetFilters = (): void => {
    activeType = "all";
    activeGrade = "all";
    activeGenre = "all";
    groupMode = "grade";
    query = "";

    if (searchInput instanceof HTMLInputElement) {
      searchInput.value = "";
    }

    if (genreSelect instanceof HTMLSelectElement) {
      genreSelect.value = "all";
    }

    if (typeSelect instanceof HTMLSelectElement) {
      typeSelect.value = "all";
    }

    syncTypePillStyles();
    syncGradePillStyles();
    syncGroupButtonStyles();
    syncFilterIndicators();
    applyFilterAndLayout();
  };

  if (filtersToggle !== null) {
    filtersToggle.addEventListener("click", () => {
      if (filtersOpen) {
        closeFiltersPanel();
      } else {
        openFiltersPanel();
      }
    });
  }

  if (filtersClose !== null) {
    filtersClose.addEventListener("click", () => {
      closeFiltersPanel();
    });
  }

  if (floatingTrigger !== null) {
    floatingTrigger.addEventListener("click", () => {
      openFiltersPanel();

      if (toolbar !== null) {
        const targetTop = Math.max(0, window.scrollY + toolbar.getBoundingClientRect().top - 76);
        window.scrollTo({ top: targetTop, behavior: "smooth" });
      }
    });
  }

  if (resetBtn !== null) {
    resetBtn.addEventListener("click", resetFilters);
  }

  if (resetQuickBtn !== null) {
    resetQuickBtn.addEventListener("click", resetFilters);
  }

  if (searchClearBtn !== null) {
    searchClearBtn.addEventListener("click", () => {
      query = "";

      if (searchInput instanceof HTMLInputElement) {
        searchInput.value = "";
        searchInput.focus();
      }

      syncFilterIndicators();
      applyFilterAndLayout();
    });
  }

  for (const btn of statusButtons) {
    btn.addEventListener("click", () => {
      activeStatus = btn.dataset["mediaStatus"] ?? "all";

      for (const candidate of statusButtons) {
        const selected = candidate === btn;
        candidate.className = `cursor-pointer pb-1.5 text-sm font-bold transition-colors ${
          selected
            ? "border-b-2 border-primary text-primary"
            : "text-muted-foreground hover:text-primary"
        }`;
      }

      applyFilterAndLayout();
    });
  }

  for (const pill of typePills) {
    pill.addEventListener("click", () => {
      activeType = pill.dataset["mediaTypePill"] ?? "all";
      syncTypePillStyles();
      syncFilterIndicators();
      applyFilterAndLayout();
    });
  }

  if (typeSelect instanceof HTMLSelectElement) {
    typeSelect.addEventListener("change", () => {
      activeType = typeSelect.value;
      syncFilterIndicators();
      applyFilterAndLayout();
    });
  }

  for (const pill of gradePills) {
    pill.addEventListener("click", () => {
      activeGrade = pill.dataset["mediaGrade"] ?? "all";
      syncGradePillStyles();
      syncFilterIndicators();
      applyFilterAndLayout();
    });
  }

  if (genreSelect instanceof HTMLSelectElement) {
    genreSelect.addEventListener("change", () => {
      activeGenre = genreSelect.value;
      syncFilterIndicators();
      applyFilterAndLayout();
    });
  }

  for (const btn of groupButtons) {
    btn.addEventListener("click", () => {
      groupMode = btn.dataset["mediaGroup"] ?? "grade";
      syncGroupButtonStyles();
      syncFilterIndicators();
      applyFilterAndLayout();
    });
  }

  if (searchInput instanceof HTMLInputElement) {
    searchInput.addEventListener("input", () => {
      query = searchInput.value;
      syncFilterIndicators();
      applyFilterAndLayout();
    });
  }

  const onViewportChange = (): void => {
    if (!root.isConnected || signal.aborted) {
      return;
    }

    hideBubble();
    syncFloatingTrigger();

    if (mediaMasonryColsForWidth(currentViewportWidth()) !== lastColCount) {
      applyFilterAndLayout();
    }
  };

  const onScrollDismiss = (): void => {
    if (!root.isConnected || signal.aborted) {
      return;
    }

    hideBubble();
    syncFloatingTrigger();
  };

  const onKeyDown = (e: KeyboardEvent): void => {
    if (!root.isConnected || signal.aborted) {
      return;
    }

    if (
      isSearchShortcutKey(e.key, e.ctrlKey || e.metaKey || e.altKey, isEditableTarget(e.target))
    ) {
      e.preventDefault();
      openFiltersPanel();

      if (toolbar !== null && toolbar.getBoundingClientRect().top < 0) {
        const targetTop = Math.max(0, window.scrollY + toolbar.getBoundingClientRect().top - 76);
        window.scrollTo({ top: targetTop, behavior: "smooth" });
      }

      return;
    }

    if (e.key === "Escape") {
      if (modalEl !== null && !modalEl.classList.contains("hidden")) {
        hideBubble();
        closeModal();

        return;
      }

      if (bubbleEl !== null && !bubbleEl.classList.contains("hidden")) {
        hideBubble();

        return;
      }

      if (filtersOpen) {
        if (document.activeElement === searchInput && query.length > 0) {
          query = "";

          if (searchInput instanceof HTMLInputElement) {
            searchInput.value = "";
          }

          syncFilterIndicators();
          applyFilterAndLayout();

          return;
        }

        closeFiltersPanel();
      }
    }
  };

  window.addEventListener("resize", onViewportChange, { signal });
  window.addEventListener("orientationchange", onViewportChange, { signal });
  window.addEventListener("scroll", onScrollDismiss, { capture: true, signal });
  window.addEventListener("keydown", onKeyDown, { signal });

  syncFilterIndicators();
  syncFloatingTrigger();
  applyFilterAndLayout();
}
