import { currentViewportWidth, queryAllHtml, queryHtml } from "./dom.js";

export interface MediaFilterCriteria {
  readonly status: string;
  readonly mediaType: string;
  readonly genre: string;
  readonly query: string;
  readonly gradeTier?: string;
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

export function matchesMediaFilter(card: MediaCardAttrs, criteria: MediaFilterCriteria): boolean {
  const statusMatch = criteria.status === "all" || card.status === criteria.status;
  const typeMatch = criteria.mediaType === "all" || card.mediaType === criteria.mediaType;
  const genreMatch = criteria.genre === "all" || card.genres.includes(criteria.genre);
  const wantTier = criteria.gradeTier ?? "all";
  const tierMatch = wantTier === "all" || (card.gradeTier ?? "") === wantTier;
  const q = criteria.query.trim().toLowerCase();
  const queryMatch = q.length === 0 || card.searchText.toLowerCase().includes(q);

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
  heading.className = "text-lg font-bold text-input sm:text-xl";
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

export function initMediaIsland(): void {
  const root = queryHtml("[data-media-view]");

  if (root === null || root.dataset["wired"] === "true") {
    return;
  }

  root.dataset["wired"] = "true";
  const cards = queryAllHtml("[data-media-card]", root);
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

  let activeStatus = "all";
  let activeType = "all";
  let activeGenre = "all";
  let activeGrade = "all";
  let groupMode = "grade";
  let query = "";
  let lastColCount = 0;

  const applyFilterAndLayout = (): void => {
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
      countEl.textContent = `Showing ${String(visible.length)} of ${String(cards.length)} entries`;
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

  for (const btn of statusButtons) {
    btn.addEventListener("click", () => {
      activeStatus = btn.dataset["mediaStatus"] ?? "all";

      for (const candidate of statusButtons) {
        const selected = candidate === btn;
        candidate.className = `cursor-pointer pb-2 text-sm font-bold transition-colors ${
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

      for (const candidate of typePills) {
        const selected = candidate === pill;
        candidate.className = `cursor-pointer rounded-full px-2.5 py-1 text-xs transition-colors ${
          selected
            ? "bg-primary font-bold text-primary-foreground shadow-sm"
            : "bg-popover font-semibold text-popover-foreground hover:bg-primary hover:text-primary-foreground"
        }`;
      }

      applyFilterAndLayout();
    });
  }

  if (typeSelect instanceof HTMLSelectElement) {
    typeSelect.addEventListener("change", () => {
      activeType = typeSelect.value;
      applyFilterAndLayout();
    });
  }

  for (const pill of gradePills) {
    pill.addEventListener("click", () => {
      activeGrade = pill.dataset["mediaGrade"] ?? "all";

      for (const candidate of gradePills) {
        const selected = candidate === pill;
        const tier = candidate.dataset["mediaGrade"] ?? "all";

        if (tier === "all") {
          candidate.className = selected
            ? "cursor-pointer rounded-full border border-primary bg-primary px-2.5 py-0.5 text-[11px] font-bold text-primary-foreground shadow-sm"
            : "cursor-pointer rounded-full border border-border bg-popover px-2.5 py-0.5 text-[11px] font-bold text-popover-foreground hover:border-primary";
        } else {
          const meta = ORDERED_GRADE_TIERS.find((t) => t.tier === tier);
          const tierClass = meta?.cssClass ?? "media-grade-unrated";
          candidate.className = selected
            ? `cursor-pointer rounded-full border-2 border-input px-2.5 py-0.5 text-[11px] font-extrabold shadow-sm ${tierClass}`
            : `cursor-pointer rounded-full border border-transparent px-2.5 py-0.5 text-[11px] font-bold opacity-80 transition hover:opacity-100 ${tierClass}`;
        }
      }

      applyFilterAndLayout();
    });
  }

  if (genreSelect instanceof HTMLSelectElement) {
    genreSelect.addEventListener("change", () => {
      activeGenre = genreSelect.value;
      applyFilterAndLayout();
    });
  }

  for (const btn of groupButtons) {
    btn.addEventListener("click", () => {
      groupMode = btn.dataset["mediaGroup"] ?? "grade";

      for (const candidate of groupButtons) {
        const selected = candidate === btn;
        candidate.className = selected
          ? "cursor-pointer rounded-md bg-primary px-2.5 py-1 text-primary-foreground"
          : "cursor-pointer rounded-md px-2.5 py-1 text-popover-foreground transition-colors hover:text-primary";
      }

      applyFilterAndLayout();
    });
  }

  if (searchInput instanceof HTMLInputElement) {
    searchInput.addEventListener("input", () => {
      query = searchInput.value;
      applyFilterAndLayout();
    });
  }

  const onViewportChange = (): void => {
    if (!root.isConnected) {
      window.removeEventListener("resize", onViewportChange);
      window.removeEventListener("orientationchange", onViewportChange);

      return;
    }

    if (mediaMasonryColsForWidth(currentViewportWidth()) !== lastColCount) {
      applyFilterAndLayout();
    }
  };

  window.addEventListener("resize", onViewportChange);
  window.addEventListener("orientationchange", onViewportChange);

  applyFilterAndLayout();
}
