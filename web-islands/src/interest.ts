import { queryAllHtml, queryHtml } from "./dom.js";

const ACTIVE_PILL_CLASSES =
  "cursor-pointer rounded-md border border-primary bg-primary px-2 py-0.5 text-[11px] font-medium text-primary-foreground transition-colors";

const INACTIVE_PILL_CLASSES =
  "cursor-pointer rounded-md border border-border-subtle bg-transparent px-2 py-0.5 text-[11px] font-medium text-muted-foreground transition-colors hover:border-primary hover:text-foreground";

export function interestCardMatches(
  source: string,
  searchText: string,
  activeSource: string,
  query: string,
): boolean {
  if (activeSource !== "all" && activeSource !== "" && source !== activeSource) {
    return false;
  }

  const trimmedQuery = query.trim().toLowerCase();

  if (trimmedQuery.length > 0 && !searchText.toLowerCase().includes(trimmedQuery)) {
    return false;
  }

  return true;
}

let activeInterestController: AbortController | null = null;

export function cleanupInterestIsland(): void {
  if (activeInterestController !== null) {
    activeInterestController.abort();
    activeInterestController = null;
  }
}

export function initInterestIsland(): void {
  cleanupInterestIsland();
  const controller = new AbortController();
  activeInterestController = controller;
  const { signal } = controller;

  const copyBtn = queryHtml("[data-copy-rss-url]");

  if (copyBtn !== null && copyBtn.dataset["wired"] !== "true") {
    copyBtn.dataset["wired"] = "true";
    signal.addEventListener(
      "abort",
      () => {
        delete copyBtn.dataset["wired"];
      },
      { once: true },
    );
    copyBtn.addEventListener(
      "click",
      () => {
        const target = copyBtn.dataset["copyRssUrl"] ?? "/interest/rss.xml";
        const fullUrl = new URL(target, window.location.origin).toString();

        void navigator.clipboard.writeText(fullUrl).then(
          () => {
            if (!copyBtn.isConnected || signal.aborted) {
              return;
            }

            const original = copyBtn.textContent ?? "Copy URL";

            copyBtn.textContent = "Copied!";

            const timerId = window.setTimeout(() => {
              if (copyBtn.isConnected && !signal.aborted) {
                copyBtn.textContent = original;
              }
            }, 1800);

            signal.addEventListener("abort", () => window.clearTimeout(timerId), { once: true });
          },
          (err) => {
            console.warn("Failed to copy RSS URL", err);
          },
        );
      },
      { signal },
    );
  }

  const root = queryHtml("[data-interest-view]");

  if (root === null || root.dataset["wired"] === "true") {
    return;
  }

  root.dataset["wired"] = "true";
  signal.addEventListener(
    "abort",
    () => {
      delete root.dataset["wired"];
    },
    { once: true },
  );

  const buttons = queryAllHtml("[data-interest-filter]", root);
  const searchEl = queryHtml("[data-interest-search]", root);
  const emptyState = queryHtml("[data-interest-empty]", root);
  const cards = queryAllHtml("[data-interest-card]", root);

  if (cards.length === 0) {
    return;
  }

  let activeSource = "all";
  let activeQuery = "";

  const applyFilters = (): void => {
    for (const btn of buttons) {
      const btnSource = btn.dataset["interestFilter"] ?? "";
      const active = btnSource === activeSource;

      btn.className = active ? ACTIVE_PILL_CLASSES : INACTIVE_PILL_CLASSES;
      btn.setAttribute("aria-pressed", active ? "true" : "false");
    }

    let visibleCount = 0;

    for (const card of cards) {
      const cardSource = card.dataset["interestSource"] ?? "";
      const cardSearch = card.dataset["interestSearchText"] ?? "";
      const visible = interestCardMatches(cardSource, cardSearch, activeSource, activeQuery);

      card.classList.toggle("hidden", !visible);

      if (visible) {
        visibleCount += 1;
      }
    }

    if (emptyState !== null) {
      emptyState.classList.toggle("hidden", visibleCount > 0);
    }
  };

  for (const btn of buttons) {
    btn.addEventListener(
      "click",
      () => {
        activeSource = btn.dataset["interestFilter"] ?? "all";
        applyFilters();
      },
      { signal },
    );
  }

  if (searchEl instanceof HTMLInputElement) {
    searchEl.addEventListener(
      "input",
      () => {
        activeQuery = searchEl.value;
        applyFilters();
      },
      { signal },
    );
  }
}
