import { queryAllHtml, queryHtml } from "./dom.js";

export function masonryColsForWidth(width: number): number {
  if (width < 768) {
    return 1;
  }

  if (width < 1180) {
    return 2;
  }

  return 3;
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

function wireCarousel(carousel: HTMLElement): void {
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
  const counter = queryHtml("[data-carousel-counter]", carousel);
  const dots = queryAllHtml("[data-carousel-dot]", carousel);

  let currentIndex = 0;
  let rafId = 0;

  const updateUI = (rawIndex: number): void => {
    const clamped = clampCarouselIndex(rawIndex, slides.length);

    if (clamped !== currentIndex) {
      pauseInactiveSlideVideos(slides, clamped);
    }

    currentIndex = clamped;

    if (counter !== null) {
      counter.textContent = `${String(currentIndex + 1)} / ${String(slides.length)}`;
    }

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
    const width = track.clientWidth;

    if (width > 0) {
      track.scrollTo({ left: target * width, behavior: "smooth" });
    }

    updateUI(target);
  };

  if (prevBtn instanceof HTMLButtonElement) {
    prevBtn.addEventListener("click", (event) => {
      event.preventDefault();
      event.stopPropagation();
      scrollToSlide(currentIndex - 1);
    });
  }

  if (nextBtn instanceof HTMLButtonElement) {
    nextBtn.addEventListener("click", (event) => {
      event.preventDefault();
      event.stopPropagation();
      scrollToSlide(currentIndex + 1);
    });
  }

  for (const dot of dots) {
    dot.addEventListener("click", (event) => {
      event.preventDefault();
      event.stopPropagation();
      const raw = dot.dataset["carouselDot"] ?? "0";
      const parsed = Number.parseInt(raw, 10);

      if (!Number.isNaN(parsed)) {
        scrollToSlide(parsed);
      }
    });
  }

  track.addEventListener("scroll", () => {
    if (rafId !== 0) {
      return;
    }

    rafId = window.requestAnimationFrame(() => {
      rafId = 0;
      const width = track.clientWidth;

      if (width > 0) {
        const nextIdx = Math.round(track.scrollLeft / width);
        updateUI(nextIdx);
      }
    });
  });

  track.addEventListener("keydown", (event) => {
    if (event.key === "ArrowLeft") {
      event.preventDefault();
      scrollToSlide(currentIndex - 1);
    } else if (event.key === "ArrowRight") {
      event.preventDefault();
      scrollToSlide(currentIndex + 1);
    }
  });

  updateUI(0);
}

export function initCarousels(): void {
  for (const carousel of queryAllHtml("[data-carousel]")) {
    wireCarousel(carousel);
  }
}

export function initBlogsIsland(): void {
  const root = queryHtml("[data-blogs-stream]");

  if (root === null || root.dataset["wired"] === "true") {
    return;
  }

  root.dataset["wired"] = "true";
  const cards = queryAllHtml("[data-blog-card]", root);
  const grid = queryHtml("[data-blogs-masonry]", root);
  const searchInput = root.querySelector("input[data-blogs-search]");
  const tabs = queryAllHtml("[data-blog-tab]", root);
  let activeTab = "all";
  let query = "";
  let lastColCount = 0;

  const applyFilterAndLayout = (): void => {
    if (grid === null) {
      return;
    }

    const q = query.trim().toLowerCase();
    const visible: HTMLElement[] = [];

    for (const card of cards) {
      const kind = card.dataset["postKind"] ?? "article";
      const hay = (card.dataset["postSearch"] ?? "").toLowerCase();

      const tabMatch =
        activeTab === "all" ||
        (activeTab === "articles" && kind === "article") ||
        (activeTab === "thoughts" && kind === "thought");

      const queryMatch = q.length === 0 || hay.includes(q);

      if (tabMatch && queryMatch) {
        card.classList.remove("hidden");
        visible.push(card);
      } else {
        card.classList.add("hidden");
      }
    }

    const colCount = masonryColsForWidth(window.innerWidth);
    lastColCount = colCount;
    const cols: HTMLElement[] = [];

    for (let i = 0; i < colCount; i += 1) {
      const col = document.createElement("div");
      col.className = "flex min-w-0 flex-1 flex-col gap-4 sm:gap-6";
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
    tabBtn.addEventListener("click", () => {
      activeTab = tabBtn.dataset["blogTab"] ?? "all";

      for (const btn of tabs) {
        const selected = btn === tabBtn;
        btn.className = `cursor-pointer pb-2 text-sm font-bold transition-colors ${
          selected
            ? "border-b-2 border-primary text-primary"
            : "text-muted-foreground hover:text-primary"
        }`;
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

  window.addEventListener("resize", () => {
    if (masonryColsForWidth(window.innerWidth) !== lastColCount) {
      applyFilterAndLayout();
    }
  });

  applyFilterAndLayout();
}
