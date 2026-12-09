import { Menu, Moon, Rss, Sparkles, Sun, X } from "lucide-react";
import { useEffect, useState } from "react";

import { readGlobalAnimation, setGlobalAnimation } from "../lib/animation.js";
import { FleetMeshBanner } from "./FleetMeshBanner.js";

export interface SiteHeaderProps {
  readonly currentPath: string;
}

interface NavItem {
  readonly label: string;
  readonly path: string;
  readonly section: "primary" | "nerds";
}

const NAV_ITEMS: readonly NavItem[] = [
  { label: "Home", path: "/", section: "primary" },
  { label: "Reference", path: "/reference", section: "primary" },
  { label: "Blogs & Thoughts", path: "/blogs", section: "primary" },
  { label: "Resume", path: "/resume", section: "primary" },
  { label: "FAQ", path: "/faq", section: "primary" },
  { label: "Documentations", path: "/docs", section: "nerds" },
  { label: "Change Logs", path: "/changelogs", section: "nerds" },
  { label: "Events", path: "/events", section: "nerds" },
  { label: "Portfolio", path: "/portfolio", section: "nerds" },
];

const SCROLL_THRESHOLD_PX = 40;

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

function resolveNavHref(path: string, hostname: string): string {
  const isSubdomain =
    hostname === "blogs.datbdo.com" ||
    hostname === "docs.datbdo.com" ||
    hostname === "reference.datbdo.com";

  if (!isSubdomain) {
    return path;
  }

  if (hostname === "blogs.datbdo.com" && (path === "/blogs" || path.startsWith("/blogs/"))) {
    return "/";
  }

  if (hostname === "docs.datbdo.com" && (path === "/docs" || path.startsWith("/docs/"))) {
    return "/";
  }

  if (
    hostname === "reference.datbdo.com" &&
    (path === "/reference" || path.startsWith("/reference/") || path.startsWith("/share-target"))
  ) {
    return path.startsWith("/share-target") ? path : "/";
  }

  return `https://datbdo.com${path}`;
}

export function SiteHeader(props: SiteHeaderProps) {
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [isDark, setIsDark] = useState(false);
  const [animationEnabled, setAnimationEnabled] = useState(true);
  const [hostname, setHostname] = useState("");
  const [scrolled, setScrolled] = useState(false);

  useEffect(() => {
    setHostname(window.location.hostname.toLowerCase());
    setIsDark(document.documentElement.classList.contains("dark"));
    setAnimationEnabled(readGlobalAnimation());

    const handleScroll = (): void => {
      setScrolled(window.scrollY > SCROLL_THRESHOLD_PX);
    };

    handleScroll();
    window.addEventListener("scroll", handleScroll, { passive: true });

    return () => {
      window.removeEventListener("scroll", handleScroll);
    };
  }, []);

  function toggleDarkMode(): void {
    const next = !isDark;
    setIsDark(next);
    document.documentElement.classList.toggle("dark", next);

    try {
      window.localStorage.setItem("darkMode", JSON.stringify(next));
    } catch (error) {
      console.debug("Failed persisting darkMode preference", error);
    }
  }

  function toggleAnimation(): void {
    const next = !animationEnabled;
    setAnimationEnabled(next);
    setGlobalAnimation(next);
  }

  const subdomainLabel = getSubdomainLabel(hostname);
  const brandHref = subdomainLabel !== null ? "https://datbdo.com/" : "/";
  const primaryItems = NAV_ITEMS.filter((item) => item.section === "primary");
  const nerdItems = NAV_ITEMS.filter((item) => item.section === "nerds");
  const isHomePage = props.currentPath === "/" && subdomainLabel === null;
  const showBar = !isHomePage || scrolled;

  function isPathActive(itemPath: string): boolean {
    if (itemPath === "/") {
      return props.currentPath === "/" && subdomainLabel === null;
    }

    return props.currentPath === itemPath || props.currentPath.startsWith(`${itemPath}/`);
  }

  return (
    <>
      {showBar ? (
        <header className="no-print fixed inset-x-0 top-0 z-30 border-b border-border/40 bg-muted/95 px-5 py-2.5 shadow-md backdrop-blur-md transition-all">
          <div className="mx-auto flex max-w-[1600px] items-center justify-between gap-4">
            <div className="flex items-center gap-4">
              <button
                type="button"
                onClick={() => setDrawerOpen(true)}
                aria-label="Open navigation menu"
                className="cursor-pointer rounded-lg p-1.5 text-muted-foreground transition-colors hover:bg-popover/40 hover:text-primary"
              >
                <Menu className="h-5 w-5" />
              </button>

              <a
                href={brandHref}
                className="flex items-baseline gap-1 text-lg font-bold tracking-tight text-primary hover:opacity-90"
              >
                <span>Dat Do</span>
                {subdomainLabel !== null && (
                  <span className="text-base font-bold text-input">: {subdomainLabel}</span>
                )}
              </a>
            </div>

            <div className="ml-auto flex items-center gap-6">
              <nav className="hidden items-center gap-6 text-sm font-semibold lg:flex">
                {primaryItems.map((item) => {
                  const active = isPathActive(item.path);

                  return (
                    <a
                      key={item.path}
                      href={resolveNavHref(item.path, hostname)}
                      className={
                        active
                          ? "border-b-2 border-primary pb-0.5 font-bold text-primary"
                          : "pb-0.5 text-muted-foreground transition-colors hover:text-primary"
                      }
                    >
                      {item.label}
                    </a>
                  );
                })}
              </nav>

              <FleetMeshBanner />
            </div>
          </div>
        </header>
      ) : (
        <header className="no-print pointer-events-none fixed inset-x-0 top-0 z-30 px-4 py-3">
          <div className="mx-auto flex max-w-[1600px] items-center justify-between">
            <button
              type="button"
              onClick={() => setDrawerOpen(true)}
              aria-label="Open navigation menu"
              className="pointer-events-auto cursor-pointer rounded-full border border-border/40 bg-muted/75 p-2 text-muted-foreground shadow-md backdrop-blur-sm transition-colors hover:text-primary"
            >
              <Menu className="h-5 w-5" />
            </button>

            <div className="pointer-events-auto flex items-center gap-2">
              <FleetMeshBanner />
            </div>
          </div>
        </header>
      )}

      {drawerOpen && (
        <div
          className="no-print fixed inset-0 z-50 flex bg-black/50"
          onClick={() => setDrawerOpen(false)}
        >
          <aside
            className="flex h-full w-[300px] flex-col justify-between overflow-y-auto border-r border-border bg-popover px-4 pb-5 pt-4 text-input shadow-2xl"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="space-y-4">
              <div className="flex items-center justify-between border-b border-border/60 pb-3">
                <a
                  href={brandHref}
                  className="text-2xl font-bold text-primary"
                  onClick={() => setDrawerOpen(false)}
                >
                  Dat Do
                </a>
                <button
                  type="button"
                  onClick={() => setDrawerOpen(false)}
                  aria-label="Close navigation menu"
                  className="cursor-pointer rounded-lg p-1.5 text-input hover:bg-muted/40"
                >
                  <X className="h-5 w-5" />
                </button>
              </div>

              <div className="space-y-1 border-b border-popover-foreground/30 pb-4">
                {primaryItems.map((item) => (
                  <a
                    key={item.path}
                    href={resolveNavHref(item.path, hostname)}
                    className={`block rounded-lg px-3 py-2 text-base font-medium transition-colors ${
                      isPathActive(item.path)
                        ? "bg-muted font-bold text-primary"
                        : "text-input hover:bg-muted/50"
                    }`}
                  >
                    {item.label}
                  </a>
                ))}
              </div>

              <div className="space-y-1 border-b border-popover-foreground/30 pb-4">
                <p className="px-3 pb-1 text-lg font-black text-popover-foreground">For Nerds</p>
                {nerdItems.map((item) => (
                  <a
                    key={item.path}
                    href={resolveNavHref(item.path, hostname)}
                    className={`block rounded-lg px-3 py-2 text-base font-medium transition-colors ${
                      isPathActive(item.path)
                        ? "bg-muted font-bold text-primary"
                        : "text-input hover:bg-muted/50"
                    }`}
                  >
                    {item.label}
                  </a>
                ))}
              </div>
            </div>

            <div className="space-y-4 pt-4">
              <div className="space-y-3 border-y border-popover-foreground/30 px-2 py-4">
                <button
                  type="button"
                  onClick={toggleDarkMode}
                  className="flex w-full cursor-pointer items-center justify-between text-sm font-medium text-input"
                >
                  <span className="inline-flex items-center gap-2">
                    {isDark ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
                    Dark Mode
                  </span>
                  <span
                    className={`rounded-full px-2.5 py-0.5 text-xs font-bold ${
                      isDark
                        ? "bg-primary text-primary-foreground"
                        : "border border-border bg-card text-input"
                    }`}
                  >
                    {isDark ? "ON" : "OFF"}
                  </span>
                </button>

                <button
                  type="button"
                  onClick={toggleAnimation}
                  className="flex w-full cursor-pointer items-center justify-between text-sm font-medium text-input"
                >
                  <span className="inline-flex items-center gap-2">
                    <Sparkles className="h-4 w-4" />
                    Animation
                  </span>
                  <span
                    className={`rounded-full px-2.5 py-0.5 text-xs font-bold ${
                      animationEnabled
                        ? "bg-primary text-primary-foreground"
                        : "border border-border bg-card text-input"
                    }`}
                  >
                    {animationEnabled ? "ON" : "OFF"}
                  </span>
                </button>
              </div>

              <div className="flex items-center justify-between gap-2 px-2 text-sm text-input">
                <a href={resolveNavHref("/changelogs", hostname)} className="hover:text-primary">
                  <span className="font-bold italic">v2.0.0</span> - Big Boi
                </a>
                <a
                  href="/rss.xml"
                  className="inline-flex items-center gap-1 rounded-lg bg-secondary px-2.5 py-1 text-xs font-semibold text-secondary-foreground shadow-sm transition-colors hover:bg-primary hover:text-primary-foreground"
                >
                  <Rss className="h-3 w-3" />
                  RSS
                </a>
              </div>
            </div>
          </aside>
        </div>
      )}
    </>
  );
}
