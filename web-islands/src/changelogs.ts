import { queryAllHtml, queryHtml } from "./dom.js";

const ACTIVE_PILL_CLASSES =
  "cursor-pointer rounded-full border border-primary bg-primary px-3 py-1 text-xs font-semibold text-primary-foreground shadow-sm transition-colors";

const INACTIVE_PILL_CLASSES =
  "cursor-pointer rounded-full border border-border bg-surface px-3 py-1 text-xs font-semibold text-foreground transition-colors hover:border-primary hover:text-primary";

export function changelogCardMatchesCategory(
  rawCategories: string,
  activeCategory: string,
): boolean {
  if (activeCategory === "all" || activeCategory === "") {
    return true;
  }

  for (const part of rawCategories.split(",")) {
    if (part.trim() === activeCategory) {
      return true;
    }
  }

  return false;
}

let activeChangelogsController: AbortController | null = null;

export function cleanupChangelogsIsland(): void {
  if (activeChangelogsController !== null) {
    activeChangelogsController.abort();
    activeChangelogsController = null;
  }
}

export function initChangelogsIsland(): void {
  cleanupChangelogsIsland();
  const root = queryHtml("[data-changelogs-view]");

  if (root === null || root.dataset["wired"] === "true") {
    return;
  }

  const controller = new AbortController();
  activeChangelogsController = controller;
  const { signal } = controller;

  root.dataset["wired"] = "true";
  signal.addEventListener(
    "abort",
    () => {
      delete root.dataset["wired"];
    },
    { once: true },
  );
  const buttons = queryAllHtml("[data-changelog-filter]", root);
  const cards = queryAllHtml("[data-changelog-card]", root);

  if (buttons.length === 0 || cards.length === 0) {
    return;
  }

  const applyFilter = (category: string): void => {
    for (const btn of buttons) {
      const btnCategory = btn.dataset["changelogFilter"] ?? "";
      const active = btnCategory === category;
      btn.className = active ? ACTIVE_PILL_CLASSES : INACTIVE_PILL_CLASSES;
      btn.setAttribute("aria-pressed", active ? "true" : "false");
    }

    for (const card of cards) {
      const raw = card.dataset["changelogCategories"] ?? "";
      const visible = changelogCardMatchesCategory(raw, category);
      card.classList.toggle("hidden", !visible);
    }
  };

  for (const btn of buttons) {
    btn.addEventListener(
      "click",
      () => {
        const category = btn.dataset["changelogFilter"] ?? "all";
        applyFilter(category);
      },
      { signal },
    );
  }
}
