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

const SUBDOMAIN_PREFIX_MAP: ReadonlyArray<readonly [string, string]> = [
  ["blogs.", "/blogs"],
  ["docs.", "/docs"],
  ["reference.", "/reference"],
];

export interface SiteRoutingConfig {
  rootHost: string;
  subdomainRouting: boolean;
}

export function readSiteRoutingConfig(): SiteRoutingConfig {
  if (typeof document === "undefined") {
    return { rootHost: "", subdomainRouting: false };
  }

  const hostMeta = document.querySelector<HTMLMetaElement>('meta[name="bigboi-site-host"]');

  const routingMeta = document.querySelector<HTMLMetaElement>(
    'meta[name="bigboi-subdomain-routing"]',
  );

  const rootHost = (hostMeta?.content ?? "").trim().toLowerCase();
  const rawRouting = (routingMeta?.content ?? "").trim().toLowerCase();
  const subdomainRouting = rawRouting === "true";

  return { rootHost, subdomainRouting };
}

function getSubdomainRootPath(
  hostname: string,
  rootHost?: string,
  subdomainRouting?: boolean,
): string | null {
  const effectiveHost = (rootHost ?? readSiteRoutingConfig().rootHost).trim().toLowerCase();
  const enabled = subdomainRouting ?? readSiteRoutingConfig().subdomainRouting;

  if (!enabled || effectiveHost.length === 0) {
    return null;
  }

  for (const [prefix, path] of SUBDOMAIN_PREFIX_MAP) {
    if (hostname === `${prefix}${effectiveHost}`) {
      return path;
    }
  }

  return null;
}

export function resolveEffectiveNavPath(
  hostname: string,
  pathname: string,
  rootHost?: string,
  subdomainRouting?: boolean,
): string {
  const normalizedHost = hostname.toLowerCase();
  const effectiveHost = (rootHost ?? readSiteRoutingConfig().rootHost).trim().toLowerCase();
  const enabled = subdomainRouting ?? (effectiveHost.length > 0 ? true : false);
  const subPrefix = getSubdomainRootPath(normalizedHost, effectiveHost, enabled);
  const cleanPath = pathname.length === 0 ? "/" : pathname;

  if (subPrefix === null) {
    return cleanPath;
  }

  if (cleanPath === "/" || cleanPath === "/index.html") {
    return subPrefix;
  }

  if (
    effectiveHost.length > 0 &&
    normalizedHost === `reference.${effectiveHost}` &&
    (cleanPath === "/share-target" || cleanPath.startsWith("/share-target/"))
  ) {
    return cleanPath;
  }

  if (cleanPath === subPrefix || cleanPath.startsWith(`${subPrefix}/`)) {
    return cleanPath;
  }

  return `${subPrefix}${cleanPath.startsWith("/") ? "" : "/"}${cleanPath}`;
}

export function isNavTargetActive(
  hostname: string,
  pathname: string,
  target: string,
  rootHost?: string,
  subdomainRouting?: boolean,
): boolean {
  const normalizedHost = hostname.toLowerCase();
  const effectiveHost = (rootHost ?? readSiteRoutingConfig().rootHost).trim().toLowerCase();
  const enabled = subdomainRouting ?? (effectiveHost.length > 0 ? true : false);
  const subPrefix = getSubdomainRootPath(normalizedHost, effectiveHost, enabled);
  const isHomePage = (pathname === "/" || pathname === "/index.html") && subPrefix === null;

  if (target === "/") {
    return isHomePage;
  }

  if (target.length === 0) {
    return false;
  }

  const effective = resolveEffectiveNavPath(normalizedHost, pathname, effectiveHost, enabled);

  return effective === target || effective.startsWith(`${target}/`);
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
  const routing = readSiteRoutingConfig();
  const subPrefix = getSubdomainRootPath(hostname, routing.rootHost, routing.subdomainRouting);
  const isHomePage = (currentPath === "/" || currentPath === "/index.html") && subPrefix === null;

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

    const active = isNavTargetActive(
      hostname,
      currentPath,
      target,
      routing.rootHost,
      routing.subdomainRouting,
    );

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
