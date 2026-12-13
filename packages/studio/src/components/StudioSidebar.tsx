import {
  Activity,
  Blocks,
  Bookmark,
  Briefcase,
  FileText,
  Film,
  FolderKey,
  Globe,
  Images,
  PanelLeftClose,
  PanelLeftOpen,
  Plug,
  Rss,
  ScrollText,
  X,
  type LucideIcon,
} from "lucide-react";
import { useEffect, type MouseEvent } from "react";

import type { PublishStatus } from "../api/schema.js";
import { studioTabPath, type StudioTab } from "../lib/studioRoutes.js";
import { Badge, type SemanticVariant } from "./ui.js";

export interface StudioNavItem {
  readonly tab: StudioTab;
  readonly label: string;
  readonly shortLabel: string;
  readonly icon: LucideIcon;
}

export interface StudioNavGroup {
  readonly id: string;
  readonly label: string;
  readonly items: readonly StudioNavItem[];
}

const DEFAULT_NAV_ITEM: StudioNavItem = {
  tab: "posts",
  label: "Posts & Thoughts",
  shortLabel: "Posts",
  icon: FileText,
};

export const STUDIO_NAV_GROUPS: readonly StudioNavGroup[] = [
  {
    id: "content",
    label: "Content",
    items: [
      DEFAULT_NAV_ITEM,
      { tab: "media", label: "Hall of Media", shortLabel: "Media", icon: Film },
      { tab: "gallery", label: "Gallery & Images", shortLabel: "Gallery", icon: Images },
      { tab: "references", label: "References", shortLabel: "References", icon: Bookmark },
    ],
  },
  {
    id: "career",
    label: "Profile & Career",
    items: [
      {
        tab: "portfolio",
        label: "Portfolio & Artifacts",
        shortLabel: "Portfolio",
        icon: Briefcase,
      },
      {
        tab: "resumes",
        label: "US Letter Resume Studio",
        shortLabel: "Resumes",
        icon: ScrollText,
      },
    ],
  },
  {
    id: "streams",
    label: "Streams",
    items: [
      { tab: "events", label: "Public Stream", shortLabel: "Public Stream", icon: Activity },
      { tab: "interest", label: "Interest", shortLabel: "Interest", icon: Rss },
    ],
  },
  {
    id: "fleet",
    label: "Fleet & System",
    items: [
      { tab: "integrations", label: "Integrations", shortLabel: "Integrations", icon: Plug },
      { tab: "mcp-skills", label: "MCP & Skills", shortLabel: "MCP & Skills", icon: Blocks },
      { tab: "site", label: "Site & Domain", shortLabel: "Site", icon: Globe },
      { tab: "vault", label: "Vault", shortLabel: "Vault", icon: FolderKey },
    ],
  },
];

export function getStudioNavItem(tab: StudioTab): StudioNavItem {
  for (const group of STUDIO_NAV_GROUPS) {
    for (const item of group.items) {
      if (item.tab === tab) {
        return item;
      }
    }
  }

  return DEFAULT_NAV_ITEM;
}

export interface StudioSidebarBadges {
  readonly mediaCount?: number | undefined;
  readonly eventsCount?: number | undefined;
  readonly interestCount?: number | undefined;
  readonly integrationsCount?: number | undefined;
  readonly mcpServerCount?: number | undefined;
  readonly vaultEnabled?: boolean | undefined;
}

export interface StudioSidebarProps {
  readonly activeTab: StudioTab;
  readonly collapsed: boolean;
  readonly mobileOpen: boolean;
  readonly sseConnected: boolean;
  readonly publishStatus: PublishStatus | null;
  readonly badges: StudioSidebarBadges;
  readonly onToggleCollapse: () => void;
  readonly onCloseMobile: () => void;
  readonly onSelectTab: (event: MouseEvent<HTMLAnchorElement>, tab: StudioTab) => void;
}

interface SidebarBadgeSpec {
  readonly text: string;
  readonly variant: SemanticVariant;
}

function badgeForTab(tab: StudioTab, badges: StudioSidebarBadges): SidebarBadgeSpec | null {
  if (tab === "media" && (badges.mediaCount ?? 0) > 0) {
    return { text: String(badges.mediaCount), variant: "info" };
  }

  if (tab === "events" && (badges.eventsCount ?? 0) > 0) {
    return { text: String(badges.eventsCount), variant: "info" };
  }

  if (tab === "interest" && (badges.interestCount ?? 0) > 0) {
    return { text: String(badges.interestCount), variant: "info" };
  }

  if (tab === "integrations" && (badges.integrationsCount ?? 0) > 0) {
    return { text: String(badges.integrationsCount), variant: "neutral" };
  }

  if (tab === "mcp-skills" && (badges.mcpServerCount ?? 0) > 0) {
    return { text: String(badges.mcpServerCount), variant: "info" };
  }

  if (tab === "vault" && badges.vaultEnabled !== undefined) {
    return {
      text: badges.vaultEnabled ? "on" : "off",
      variant: badges.vaultEnabled ? "ok" : "neutral",
    };
  }

  return null;
}

function publishBadgeVariant(status: PublishStatus): SemanticVariant {
  if (status.state === "error") {
    return "danger";
  }

  if (status.state === "scheduled" || status.state === "publishing") {
    return "warn";
  }

  return "neutral";
}

function publishBadgeLabel(status: PublishStatus): string {
  if (status.state === "scheduled") {
    return "Auto-publish queued";
  }

  if (status.state === "publishing") {
    return "Auto-publishing...";
  }

  if (status.state === "error") {
    return "Auto-publish failed";
  }

  return "Auto-publish on";
}

export function StudioSidebar(props: StudioSidebarProps) {
  const { mobileOpen, onCloseMobile } = props;

  useEffect(() => {
    if (!mobileOpen) {
      return;
    }

    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";

    const onKeyDown = (event: KeyboardEvent): void => {
      if (event.key === "Escape") {
        onCloseMobile();
      }
    };

    window.addEventListener("keydown", onKeyDown);

    return () => {
      document.body.style.overflow = prevOverflow;
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [mobileOpen, onCloseMobile]);

  const railCollapsed = props.collapsed && !mobileOpen;

  const asideVisibilityCls = mobileOpen
    ? "fixed inset-y-0 left-0 z-40 flex w-72 max-w-[85vw] flex-col shadow-xl lg:sticky lg:top-0 lg:z-auto lg:h-screen lg:shrink-0 lg:shadow-none"
    : "hidden lg:sticky lg:top-0 lg:flex lg:h-screen lg:shrink-0 lg:flex-col";

  const desktopWidthCls = railCollapsed ? "lg:w-16" : "lg:w-64";

  return (
    <>
      {mobileOpen && (
        <div
          aria-hidden="true"
          onClick={onCloseMobile}
          className="fixed inset-0 z-30 bg-black/45 backdrop-blur-[1px] lg:hidden"
        />
      )}

      <aside
        role={mobileOpen ? "dialog" : undefined}
        aria-modal={mobileOpen ? true : undefined}
        aria-label="Studio navigation"
        className={`${asideVisibilityCls} ${desktopWidthCls} border-r border-border bg-muted/95`}
      >
        <div
          className={`flex h-14 shrink-0 items-center border-b border-border px-3 ${
            railCollapsed ? "lg:justify-center" : "justify-between"
          }`}
        >
          {!railCollapsed && (
            <span className="fn-brand truncate text-base font-bold text-foreground">
              Big Boi Studio
            </span>
          )}

          <div className="flex items-center gap-1">
            {mobileOpen && (
              <button
                type="button"
                onClick={onCloseMobile}
                aria-label="Close navigation menu"
                className="btn btn-sm btn-ghost min-h-[36px] min-w-[36px] px-2 lg:hidden"
              >
                <X className="h-4 w-4" />
              </button>
            )}

            <button
              type="button"
              onClick={props.onToggleCollapse}
              aria-label={props.collapsed ? "Expand sidebar" : "Collapse sidebar"}
              title={props.collapsed ? "Expand sidebar" : "Collapse sidebar"}
              className="btn btn-sm btn-ghost hidden min-h-[32px] min-w-[32px] px-1.5 lg:inline-flex"
            >
              {props.collapsed ? (
                <PanelLeftOpen className="h-4 w-4" />
              ) : (
                <PanelLeftClose className="h-4 w-4" />
              )}
            </button>
          </div>
        </div>

        <nav aria-label="Studio sections" className="flex-1 space-y-4 overflow-y-auto px-2.5 py-3">
          {STUDIO_NAV_GROUPS.map((group) => (
            <div key={group.id} className="space-y-1">
              {!railCollapsed && (
                <div className="px-2.5 pb-0.5 text-[10px] font-semibold tracking-wider text-text-soft uppercase">
                  {group.label}
                </div>
              )}

              <div className="space-y-0.5">
                {group.items.map((item) => {
                  const Icon = item.icon;
                  const active = props.activeTab === item.tab;
                  const badge = badgeForTab(item.tab, props.badges);

                  return (
                    <a
                      key={item.tab}
                      href={studioTabPath(item.tab)}
                      aria-current={active ? "page" : undefined}
                      aria-label={railCollapsed ? item.label : undefined}
                      title={railCollapsed ? item.label : undefined}
                      onClick={(event) => {
                        props.onSelectTab(event, item.tab);

                        if (mobileOpen) {
                          onCloseMobile();
                        }
                      }}
                      className={`flex min-h-[40px] items-center rounded-[8px] border px-2.5 py-2 text-xs no-underline transition-colors duration-150 ${
                        railCollapsed ? "lg:justify-center lg:px-2" : "justify-between gap-2"
                      } ${
                        active
                          ? "border-accent/28 bg-accent-soft font-semibold text-accent-text"
                          : "border-transparent bg-transparent font-medium text-muted-foreground hover:bg-surface-alt hover:text-foreground"
                      }`}
                    >
                      <span className="flex min-w-0 items-center gap-2.5">
                        <Icon className="h-4 w-4 shrink-0" />
                        {!railCollapsed && <span className="truncate">{item.label}</span>}
                      </span>

                      {!railCollapsed && badge !== null && (
                        <Badge variant={badge.variant}>{badge.text}</Badge>
                      )}
                    </a>
                  );
                })}
              </div>
            </div>
          ))}
        </nav>

        <div className="shrink-0 border-t border-border p-3">
          {railCollapsed ? (
            <div
              className="flex flex-col items-center gap-1.5"
              title={props.sseConnected ? "Live SSE" : "Connecting"}
            >
              <Badge variant={props.sseConnected ? "ok" : "neutral"}>
                {props.sseConnected ? "SSE" : "..."}
              </Badge>
            </div>
          ) : (
            <div className="flex flex-wrap items-center gap-1.5">
              <Badge variant={props.sseConnected ? "ok" : "neutral"}>
                {props.sseConnected ? "Live SSE" : "Connecting"}
              </Badge>
              {props.publishStatus !== null && props.publishStatus.enabled && (
                <Badge variant={publishBadgeVariant(props.publishStatus)}>
                  {publishBadgeLabel(props.publishStatus)}
                </Badge>
              )}
            </div>
          )}
        </div>
      </aside>
    </>
  );
}
