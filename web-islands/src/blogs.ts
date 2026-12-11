import {
  currentViewportWidth,
  isEditableTarget,
  isSearchShortcutKey,
  mediaQueryMatches,
  queryAllHtml,
  queryHtml,
} from "./dom.js";
import { fuzzyTextMatches } from "./media.js";

export const BLOGS_TWO_COL_MIN_WIDTH = 768;
export const BLOGS_THREE_COL_MIN_WIDTH = 1280;

let activeCarouselsController: AbortController | null = null;
let activeBlogsController: AbortController | null = null;

export function cleanupCarousels(): void {
  if (activeCarouselsController !== null) {
    activeCarouselsController.abort();
    activeCarouselsController = null;
  }
}

export function cleanupBlogsIsland(): void {
  if (activeBlogsController !== null) {
    activeBlogsController.abort();
    activeBlogsController = null;
  }
}

export function masonryColsForWidth(width: number): number {
  if (width < BLOGS_TWO_COL_MIN_WIDTH) {
    return 1;
  }

  if (width < BLOGS_THREE_COL_MIN_WIDTH) {
    return 2;
  }

  return 3;
}

export function resolveBlogsColumnCount(
  viewportWidth: number,
  matchesMd: boolean | undefined,
  matchesXl: boolean | undefined,
): number {
  const widthCols = masonryColsForWidth(viewportWidth);

  if (matchesMd === false) {
    return 1;
  }

  if (matchesXl === false) {
    return Math.min(widthCols, 2);
  }

  return widthCols;
}

export function clampCarouselIndex(index: number, count: number): number {
  if (count <= 0) {
    return 0;
  }

  if (index < 0) {
    return 0;
  }

  if (index >= count) {
    return count - 1;
  }

  return index;
}

function pauseInactiveSlideVideos(slides: HTMLElement[], activeIndex: number): void {
  for (const [idx, slide] of slides.entries()) {
    if (idx === activeIndex) {
      continue;
    }

    for (const video of slide.querySelectorAll("video")) {
      if (!video.paused) {
        video.pause();
      }
    }
  }
}

function nearestSlideIndex(track: HTMLElement, slides: HTMLElement[]): number {
  const scrollLeft = track.scrollLeft;
  let bestIdx = 0;
  let bestDist = Number.POSITIVE_INFINITY;

  for (const [idx, slide] of slides.entries()) {
    const dist = Math.abs(slide.offsetLeft - scrollLeft);

    if (dist < bestDist) {
      bestDist = dist;
      bestIdx = idx;
    }
  }

  if (bestDist === 0 || slides.length > 0) {
    return bestIdx;
  }

  const width = track.clientWidth;

  return width > 0 ? Math.round(scrollLeft / width) : 0;
}

function wireCarousel(carousel: HTMLElement, signal: AbortSignal): void {
  if (carousel.dataset["carouselWired"] === "true") {
    return;
  }

  const track = queryHtml("[data-carousel-track]", carousel);
  const slides = queryAllHtml("[data-carousel-slide]", carousel);

  if (track === null || slides.length <= 1) {
    return;
  }

  carousel.dataset["carouselWired"] = "true";

  const prevBtn = carousel.querySelector("[data-carousel-prev]");
  const nextBtn = carousel.querySelector("[data-carousel-next]");
  const dots = queryAllHtml("[data-carousel-dot]", carousel);

  let currentIndex = 0;
  let rafId = 0;
  let programmaticTarget: number | null = null;
  let clearTargetTimer = 0;

  signal.addEventListener(
    "abort",
    () => {
      delete carousel.dataset["carouselWired"];

      if (rafId !== 0) {
        window.cancelAnimationFrame(rafId);
        rafId = 0;
      }

      if (clearTargetTimer !== 0) {
        window.clearTimeout(clearTargetTimer);
        clearTargetTimer = 0;
      }
    },
    { once: true },
  );

  const updateUI = (rawIndex: number): void => {
    const clamped = clampCarouselIndex(rawIndex, slides.length);

    if (clamped !== currentIndex) {
      pauseInactiveSlideVideos(slides, clamped);
    }

    currentIndex = clamped;

    if (prevBtn instanceof HTMLButtonElement) {
      prevBtn.disabled = currentIndex === 0;
    }

    if (nextBtn instanceof HTMLButtonElement) {
      nextBtn.disabled = currentIndex >= slides.length - 1;
    }

    for (const [dotIdx, dot] of dots.entries()) {
      if (dotIdx === currentIndex) {
        dot.setAttribute("aria-current", "true");
      } else {
        dot.removeAttribute("aria-current");
      }
    }
  };

  const scrollToSlide = (rawIndex: number): void => {
    const target = clampCarouselIndex(rawIndex, slides.length);
    const targetSlide = slides[target];

    if (targetSlide === undefined) {
      return;
    }

    programmaticTarget = target;

    if (clearTargetTimer !== 0) {
      window.clearTimeout(clearTargetTimer);
    }

    clearTargetTimer = window.setTimeout(() => {
      clearTargetTimer = 0;
      programmaticTarget = null;
    }, 360);

    updateUI(target);
    track.scrollTo({ left: targetSlide.offsetLeft, behavior: "smooth" });
  };

  if (prevBtn instanceof HTMLButtonElement) {
    prevBtn.addEventListener(
      "click",
      (event) => {
        event.preventDefault();
        event.stopPropagation();
        scrollToSlide(currentIndex - 1);
      },
      { signal },
    );
  }

  if (nextBtn instanceof HTMLButtonElement) {
    nextBtn.addEventListener(
      "click",
      (event) => {
        event.preventDefault();
        event.stopPropagation();
        scrollToSlide(currentIndex + 1);
      },
      { signal },
    );
  }

  for (const dot of dots) {
    dot.addEventListener(
      "click",
      (event) => {
        event.preventDefault();
        event.stopPropagation();
        const raw = dot.dataset["carouselDot"] ?? "0";
        const parsed = Number.parseInt(raw, 10);

        if (!Number.isNaN(parsed)) {
          scrollToSlide(parsed);
        }
      },
      { signal },
    );
  }

  track.addEventListener(
    "scroll",
    () => {
      if (rafId !== 0 || signal.aborted) {
        return;
      }

      rafId = window.requestAnimationFrame(() => {
        rafId = 0;

        if (signal.aborted || !carousel.isConnected || programmaticTarget !== null) {
          return;
        }

        updateUI(nearestSlideIndex(track, slides));
      });
    },
    { passive: true, signal },
  );

  track.addEventListener(
    "scrollend",
    () => {
      if (clearTargetTimer !== 0) {
        window.clearTimeout(clearTargetTimer);
        clearTargetTimer = 0;
      }

      programmaticTarget = null;
      updateUI(nearestSlideIndex(track, slides));
    },
    { signal },
  );

  track.addEventListener(
    "keydown",
    (event) => {
      if (event.key === "ArrowLeft") {
        event.preventDefault();
        scrollToSlide(currentIndex - 1);
      } else if (event.key === "ArrowRight") {
        event.preventDefault();
        scrollToSlide(currentIndex + 1);
      }
    },
    { signal },
  );

  updateUI(0);
}

export function initCarousels(): void {
  cleanupCarousels();
  const controller = new AbortController();
  activeCarouselsController = controller;

  for (const carousel of queryAllHtml("[data-carousel]")) {
    wireCarousel(carousel, controller.signal);
  }
}

export function initBlogsIsland(): void {
  cleanupBlogsIsland();
  const root = queryHtml("[data-blogs-stream]");

  if (root === null || root.dataset["wired"] === "true") {
    return;
  }

  const controller = new AbortController();
  activeBlogsController = controller;
  const { signal } = controller;

  root.dataset["wired"] = "true";
  signal.addEventListener(
    "abort",
    () => {
      delete root.dataset["wired"];
    },
    { once: true },
  );
  const cards = queryAllHtml("[data-blog-card]", root);
  const grid = queryHtml("[data-blogs-masonry]", root);
  const emptyEl = queryHtml("[data-blogs-empty]", root);
  const searchInput = root.querySelector("input[data-blogs-search]");
  const searchToggle = queryHtml("[data-blogs-search-toggle]", root);
  const searchPanel = queryHtml("[data-blogs-search-panel]", root);
  const searchClear = queryHtml("[data-blogs-search-clear]", root);
  const searchClose = queryHtml("[data-blogs-search-close]", root);
  const searchDot = queryHtml("[data-blogs-search-dot]", root);
  const tabs = queryAllHtml("[data-blog-tab]", root);
  let activeTab = "all";
  let query = "";
  let searchOpen = false;
  let lastColCount = 0;

  const syncSearchIndicators = (): void => {
    const hasQuery = query.trim().length > 0;
    const rawHasText = query.length > 0;

    if (searchDot !== null) {
      searchDot.classList.toggle("hidden", searchOpen || !hasQuery);
    }

    if (searchClear !== null) {
      searchClear.classList.toggle("hidden", !rawHasText);
      searchClear.classList.toggle("flex", rawHasText);
    }

    if (searchToggle !== null) {
      const highlighted = searchOpen || hasQuery;
      searchToggle.className = highlighted
        ? "btn btn-sm border-primary text-primary"
        : "btn btn-sm";
    }
  };

  const openSearch = (): void => {
    searchOpen = true;

    if (searchPanel !== null) {
      searchPanel.classList.remove("hidden");
    }

    if (searchToggle !== null) {
      searchToggle.setAttribute("aria-expanded", "true");
    }

    syncSearchIndicators();

    if (searchInput instanceof HTMLInputElement) {
      searchInput.focus();
    }
  };

  const closeSearch = (): void => {
    searchOpen = false;

    if (searchPanel !== null) {
      searchPanel.classList.add("hidden");
    }

    if (searchToggle !== null) {
      searchToggle.setAttribute("aria-expanded", "false");
    }

    syncSearchIndicators();
  };

  const applyFilterAndLayout = (): void => {
    if (grid === null) {
      return;
    }

    const q = query.trim();
    const visible: HTMLElement[] = [];

    for (const card of cards) {
      const kind = card.dataset["postKind"] ?? "article";
      const hay = card.dataset["postSearch"] ?? "";

      const tabMatch =
        activeTab === "all" ||
        (activeTab === "articles" && kind === "article") ||
        (activeTab === "thoughts" && kind === "thought");

      const queryMatch = q.length === 0 || fuzzyTextMatches(q, hay);

      if (tabMatch && queryMatch) {
        card.classList.remove("hidden");
        visible.push(card);
      } else {
        card.classList.add("hidden");
      }
    }

    if (emptyEl !== null) {
      emptyEl.classList.toggle("hidden", visible.length > 0);
    }

    const colCount = resolveBlogsColumnCount(
      currentViewportWidth(),
      mediaQueryMatches("(min-width: 768px)"),
      mediaQueryMatches("(min-width: 1280px)"),
    );

    lastColCount = colCount;

    if (colCount === 1) {
      grid.className = "flex w-full flex-col gap-4";

      const alreadyFlat =
        grid.children.length === visible.length &&
        visible.every((card, index) => grid.children[index] === card);

      if (!alreadyFlat) {
        grid.replaceChildren(...visible);
      }

      return;
    }

    grid.className = "flex w-full flex-col items-stretch gap-4 md:flex-row md:items-start sm:gap-6";
    const cols: HTMLElement[] = [];

    for (let i = 0; i < colCount; i += 1) {
      const col = document.createElement("div");
      col.className = "flex min-w-0 w-full flex-1 flex-col gap-4 sm:gap-6";
      cols.push(col);
    }

    for (const [idx, card] of visible.entries()) {
      const bucket = cols[idx % colCount];

      if (bucket !== undefined) {
        bucket.appendChild(card);
      }
    }

    grid.replaceChildren(...cols);
  };

  for (const tabBtn of tabs) {
    tabBtn.addEventListener(
      "click",
      () => {
        activeTab = tabBtn.dataset["blogTab"] ?? "all";

        for (const btn of tabs) {
          const selected = btn === tabBtn;
          btn.className = `cursor-pointer pb-1.5 text-sm font-bold transition-colors ${
            selected
              ? "border-b-2 border-primary text-primary"
              : "text-muted-foreground hover:text-primary"
          }`;
        }

        applyFilterAndLayout();
      },
      { signal },
    );
  }

  if (searchToggle !== null) {
    searchToggle.addEventListener(
      "click",
      () => {
        if (searchOpen) {
          closeSearch();
        } else {
          openSearch();
        }
      },
      { signal },
    );
  }

  if (searchClose !== null) {
    searchClose.addEventListener(
      "click",
      () => {
        closeSearch();
      },
      { signal },
    );
  }

  if (searchClear !== null) {
    searchClear.addEventListener(
      "click",
      () => {
        query = "";

        if (searchInput instanceof HTMLInputElement) {
          searchInput.value = "";
          searchInput.focus();
        }

        syncSearchIndicators();
        applyFilterAndLayout();
      },
      { signal },
    );
  }

  if (searchInput instanceof HTMLInputElement) {
    searchInput.addEventListener(
      "input",
      () => {
        query = searchInput.value;
        syncSearchIndicators();
        applyFilterAndLayout();
      },
      { signal },
    );
  }

  const mdQuery = window.matchMedia?.("(min-width: 768px)");
  const xlQuery = window.matchMedia?.("(min-width: 1280px)");

  const onViewportChange = (): void => {
    if (!root.isConnected || signal.aborted) {
      return;
    }

    const nextCols = resolveBlogsColumnCount(
      currentViewportWidth(),
      mediaQueryMatches("(min-width: 768px)"),
      mediaQueryMatches("(min-width: 1280px)"),
    );

    if (nextCols !== lastColCount) {
      applyFilterAndLayout();
    }
  };

  const onKeyDown = (event: KeyboardEvent): void => {
    if (!root.isConnected || signal.aborted) {
      return;
    }

    if (
      isSearchShortcutKey(
        event.key,
        event.ctrlKey || event.metaKey || event.altKey,
        isEditableTarget(event.target),
      )
    ) {
      event.preventDefault();
      openSearch();

      return;
    }

    if (event.key === "Escape" && searchOpen) {
      if (document.activeElement === searchInput && query.length > 0) {
        query = "";

        if (searchInput instanceof HTMLInputElement) {
          searchInput.value = "";
        }

        syncSearchIndicators();
        applyFilterAndLayout();

        return;
      }

      closeSearch();
    }
  };

  window.addEventListener("resize", onViewportChange, { signal });
  window.addEventListener("orientationchange", onViewportChange, { signal });
  window.visualViewport?.addEventListener("resize", onViewportChange, { signal });
  window.addEventListener("keydown", onKeyDown, { signal });
  mdQuery?.addEventListener("change", onViewportChange, { signal });
  xlQuery?.addEventListener("change", onViewportChange, { signal });

  syncSearchIndicators();
  applyFilterAndLayout();
}
