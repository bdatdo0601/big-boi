export const STUDIO_TABS = [
  "posts",
  "media",
  "gallery",
  "portfolio",
  "resumes",
  "references",
  "events",
  "interest",
  "integrations",
  "mcp-skills",
  "site",
  "vault",
] as const;

export type StudioTab = (typeof STUDIO_TABS)[number];

export const DEFAULT_STUDIO_TAB: StudioTab = "posts";

export const ASSISTANT_EMBED_PATH = "/assistant-embed";

export interface ResolvedStudioRoute {
  readonly tab: StudioTab;
  readonly canonicalPath: string;
  readonly needsReplace: boolean;
}

export function isAssistantEmbedPath(pathname: string): boolean {
  const trimmed = pathname.replace(/\/+$/, "");
  const normalized = trimmed.length === 0 ? "/" : trimmed;

  return normalized === ASSISTANT_EMBED_PATH;
}

export function studioTabPath(tab: StudioTab): string {
  return `/${tab}`;
}

export function parseStudioTabFromPathname(pathname: string): StudioTab | null {
  const segments = pathname.split("/");
  let firstSegment = "";

  for (const segment of segments) {
    if (segment.length > 0) {
      firstSegment = segment.toLowerCase();
      break;
    }
  }

  if (firstSegment.length === 0) {
    return null;
  }

  for (const tab of STUDIO_TABS) {
    if (tab === firstSegment) {
      return tab;
    }
  }

  return null;
}

export function resolveStudioRoute(pathname: string, search: string): ResolvedStudioRoute {
  const params = new URLSearchParams(search);
  const hasXOAuth = params.has("x_oauth") || params.has("x_oauth_error");
  const hasIntegrationsOAuth = params.has("gsuite") || params.has("github");
  const fallbackTab = hasXOAuth ? "events" : hasIntegrationsOAuth ? "integrations" : undefined;
  const tab = fallbackTab ?? parseStudioTabFromPathname(pathname) ?? DEFAULT_STUDIO_TAB;
  const canonicalPath = studioTabPath(tab);
  const needsReplace = pathname !== canonicalPath;

  return {
    tab,
    canonicalPath,
    needsReplace,
  };
}

export function buildStudioLoginHref(pathname: string, search: string): string {
  const { canonicalPath } = resolveStudioRoute(pathname, search);
  const target = `${canonicalPath}${search}`;

  return `/_fleet/auth/login?return_to=${encodeURIComponent(target)}`;
}
