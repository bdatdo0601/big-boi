import { queryAllHtml, queryHtml } from "./dom.js";

export interface MediaFilterCriteria {
  readonly status: string;
  readonly mediaType: string;
  readonly genre: string;
  readonly query: string;
}

export interface MediaCardAttrs {
  readonly status: string;
  readonly mediaType: string;
  readonly genres: readonly string[];
  readonly searchText: string;
}

export function matchesMediaFilter(card: MediaCardAttrs, criteria: MediaFilterCriteria): boolean {
  const statusMatch = criteria.status === "all" || card.status === criteria.status;
  const typeMatch = criteria.mediaType === "all" || card.mediaType === criteria.mediaType;
  const genreMatch = criteria.genre === "all" || card.genres.includes(criteria.genre);
  const q = criteria.query.trim().toLowerCase();
  const queryMatch = q.length === 0 || card.searchText.toLowerCase().includes(q);

  return statusMatch && typeMatch && genreMatch && queryMatch;
}

export function initMediaIsland(): void {
  const root = queryHtml("[data-media-view]");

  if (root === null || root.dataset["wired"] === "true") {
    return;
  }

  root.dataset["wired"] = "true";
  const cards = queryAllHtml("[data-media-card]", root);
  const statusButtons = queryAllHtml("[data-media-status]", root);
  const typeSelect = root.querySelector("select[data-media-type]");
  const genreSelect = root.querySelector("select[data-media-genre]");
  const searchInput = root.querySelector("input[data-media-search]");
  const countEl = queryHtml("[data-media-count]", root);
  const emptyEl = queryHtml("[data-media-empty]", root);

  let activeStatus = "all";
  let activeType = "all";
  let activeGenre = "all";
  let query = "";

  const applyFilter = (): void => {
    let visibleCount = 0;

    for (const card of cards) {
      const cardGenresRaw = card.dataset["genres"] ?? "";

      const matched = matchesMediaFilter(
        {
          status: card.dataset["status"] ?? "",
          mediaType: card.dataset["type"] ?? "",
          genres: cardGenresRaw.length > 0 ? cardGenresRaw.split("|") : [],
          searchText: card.dataset["search"] ?? "",
        },
        {
          status: activeStatus,
          mediaType: activeType,
          genre: activeGenre,
          query,
        },
      );

      if (matched) {
        card.classList.remove("hidden");
        visibleCount += 1;
      } else {
        card.classList.add("hidden");
      }
    }

    if (countEl !== null) {
      countEl.textContent = `Showing ${String(visibleCount)} of ${String(cards.length)} entries`;
    }

    if (emptyEl !== null) {
      emptyEl.classList.toggle("hidden", visibleCount > 0 || cards.length === 0);
    }
  };

  for (const btn of statusButtons) {
    btn.addEventListener("click", () => {
      activeStatus = btn.dataset["mediaStatus"] ?? "all";

      for (const candidate of statusButtons) {
        const selected = candidate === btn;
        candidate.className = `cursor-pointer rounded-full px-3 py-1 text-xs font-bold transition-colors ${
          selected
            ? "bg-primary text-primary-foreground shadow-sm"
            : "bg-secondary text-secondary-foreground hover:bg-primary hover:text-primary-foreground"
        }`;
      }

      applyFilter();
    });
  }

  if (typeSelect instanceof HTMLSelectElement) {
    typeSelect.addEventListener("change", () => {
      activeType = typeSelect.value;
      applyFilter();
    });
  }

  if (genreSelect instanceof HTMLSelectElement) {
    genreSelect.addEventListener("change", () => {
      activeGenre = genreSelect.value;
      applyFilter();
    });
  }

  if (searchInput instanceof HTMLInputElement) {
    searchInput.addEventListener("input", () => {
      query = searchInput.value;
      applyFilter();
    });
  }

  applyFilter();
}
