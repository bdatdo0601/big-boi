import { queryAllHtml, queryHtml } from "./dom.js";

function masonryColsForWidth(width: number): number {
  if (width < 900) {
    return 1;
  }

  if (width < 1200) {
    return 2;
  }

  return 3;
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
    const cols: HTMLElement[] = [];

    for (let i = 0; i < colCount; i += 1) {
      const col = document.createElement("div");
      col.className = "flex min-w-0 flex-1 flex-col gap-6";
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

  window.addEventListener("resize", applyFilterAndLayout);
  applyFilterAndLayout();
}
