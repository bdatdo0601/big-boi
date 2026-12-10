import {
  queryAllHtml,
  queryHtml,
  readAnimationEnabled,
  readDarkMode,
  setDarkMode,
  writeAnimationEnabled,
} from "./dom.js";

const SCROLL_THRESHOLD_PX = 40;
let headerWired = false;

function getSubdomainLabel(hostname: string): string | null {
  if (hostname === "blogs.datbdo.com") {
    return "Blogs";
  }

  if (hostname === "docs.datbdo.com") {
    return "Docs";
  }

  if (hostname === "reference.datbdo.com") {
    return "Reference";
  }

  return null;
}

function updateToggleBadges(): void {
  const darkOn = readDarkMode();
  const animOn = readAnimationEnabled();

  for (const el of queryAllHtml("[data-dark-badge]")) {
    el.textContent = darkOn ? "ON" : "OFF";
    el.className = darkOn
      ? "rounded-full px-2.5 py-0.5 text-xs font-bold bg-primary text-primary-foreground"
      : "rounded-full px-2.5 py-0.5 text-xs font-bold border border-border bg-card text-foreground";
  }

  for (const el of queryAllHtml("[data-anim-badge]")) {
    el.textContent = animOn ? "ON" : "OFF";
    el.className = animOn
      ? "rounded-full px-2.5 py-0.5 text-xs font-bold bg-primary text-primary-foreground"
      : "rounded-full px-2.5 py-0.5 text-xs font-bold border border-border bg-card text-foreground";
  }
}

export function syncHeaderForPath(): void {
  const currentPath = window.location.pathname;
  const hostname = window.location.hostname.toLowerCase();
  const subdomain = getSubdomainLabel(hostname);
  const isHomePage = (currentPath === "/" || currentPath === "/index.html") && subdomain === null;

  const fullBar = queryHtml("#site-header-bar");
  const floatingBar = queryHtml("#site-header-floating");
  const scrolled = window.scrollY > SCROLL_THRESHOLD_PX;
  const showBar = !isHomePage || scrolled;

  if (fullBar !== null && floatingBar !== null) {
    fullBar.classList.toggle("hidden", !showBar);
    floatingBar.classList.toggle("hidden", showBar);
  }

  for (const link of queryAllHtml("[data-nav-path]")) {
    const target = link.dataset["navPath"] ?? "";

    const active =
      target === "/" ? isHomePage : currentPath === target || currentPath.startsWith(`${target}/`);

    if (link.dataset["navVariant"] === "top") {
      link.className = active
        ? "border-b-2 border-primary pb-0.5 font-bold text-primary"
        : "pb-0.5 text-muted-foreground transition-colors hover:text-primary";
    } else {
      link.className = `block rounded-lg px-3 py-2 text-base font-medium transition-colors ${
        active ? "bg-muted font-bold text-primary" : "text-foreground hover:bg-muted/50"
      }`;
    }
  }
}

export function initHeader(): void {
  syncHeaderForPath();
  updateToggleBadges();

  if (headerWired) {
    return;
  }

  headerWired = true;
  const drawer = queryHtml("#site-nav-drawer");

  const setDrawerOpen = (open: boolean): void => {
    if (drawer !== null) {
      drawer.classList.toggle("hidden", !open);
      drawer.classList.toggle("flex", open);
    }
  };

  document.addEventListener("click", (event) => {
    const target = event.target;

    if (!(target instanceof Element)) {
      return;
    }

    if (target.closest("[data-open-drawer]") !== null) {
      setDrawerOpen(true);

      return;
    }

    if (target.closest("[data-close-drawer]") !== null || target === drawer) {
      setDrawerOpen(false);

      return;
    }

    if (target.closest("[data-toggle-dark]") !== null) {
      setDarkMode(!readDarkMode());
      updateToggleBadges();

      return;
    }

    if (target.closest("[data-toggle-anim]") !== null) {
      writeAnimationEnabled(!readAnimationEnabled());
      updateToggleBadges();

      return;
    }

    if (target.closest("#site-nav-drawer a") !== null) {
      setDrawerOpen(false);
    }
  });

  window.addEventListener("scroll", syncHeaderForPath, { passive: true });
  window.addEventListener("keydown", (event) => {
    if (event.key === "Escape") {
      setDrawerOpen(false);
    }
  });
}
