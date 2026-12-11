export const ANIMATION_STORAGE_KEY = "bigboi:animationEnabled";
export const DARK_MODE_STORAGE_KEY = "darkMode";

export function readAnimationEnabled(): boolean {
  try {
    const raw = window.localStorage.getItem(ANIMATION_STORAGE_KEY);

    return raw === null ? true : raw !== "false";
  } catch {
    return true;
  }
}

export function writeAnimationEnabled(enabled: boolean): void {
  try {
    window.localStorage.setItem(ANIMATION_STORAGE_KEY, JSON.stringify(enabled));
  } catch {
    // Ignore storage errors in restricted environments.
  }

  window.dispatchEvent(new CustomEvent("bigboi:animation-change", { detail: enabled }));
}

export function readDarkMode(): boolean {
  return document.documentElement.classList.contains("dark");
}

export function setDarkMode(enabled: boolean): void {
  document.documentElement.classList.toggle("dark", enabled);

  try {
    window.localStorage.setItem(DARK_MODE_STORAGE_KEY, JSON.stringify(enabled));
  } catch {
    // Ignore storage errors.
  }
}

export function queryAllHtml(selector: string, root: ParentNode = document): HTMLElement[] {
  const result: HTMLElement[] = [];

  for (const node of root.querySelectorAll(selector)) {
    if (node instanceof HTMLElement) {
      result.push(node);
    }
  }

  return result;
}

export function queryHtml(selector: string, root: ParentNode = document): HTMLElement | null {
  const node = root.querySelector(selector);

  return node instanceof HTMLElement ? node : null;
}

export function resolveViewportWidth(
  innerWidth: number,
  clientWidth: number,
  visualWidth?: number,
): number {
  let width = innerWidth > 0 ? innerWidth : clientWidth;

  if (clientWidth > 0 && (width <= 0 || clientWidth < width)) {
    width = clientWidth;
  }

  if (visualWidth !== undefined && visualWidth > 0 && (width <= 0 || visualWidth < width)) {
    width = visualWidth;
  }

  return width;
}

export function scaledVisualViewportWidth(
  visualWidth: number | undefined,
  visualScale: number | undefined,
): number | undefined {
  if (visualWidth === undefined || visualWidth <= 0) {
    return undefined;
  }

  if (visualScale !== undefined && visualScale > 0) {
    return Math.round(visualWidth * visualScale);
  }

  return Math.round(visualWidth);
}

export function currentViewportWidth(): number {
  const vv = window.visualViewport;
  const visualWidth = vv === null ? undefined : scaledVisualViewportWidth(vv.width, vv.scale);

  return resolveViewportWidth(window.innerWidth, document.documentElement.clientWidth, visualWidth);
}

export function mediaQueryMatches(query: string): boolean | undefined {
  return window.matchMedia?.(query)?.matches;
}

export function prefersReducedMotion(): boolean {
  return mediaQueryMatches("(prefers-reduced-motion: reduce)") === true;
}

export function safeHref(raw: string): string | null {
  const trimmed = raw.trim();

  if (trimmed.length === 0) {
    return null;
  }

  for (let i = 0; i < trimmed.length; i += 1) {
    const code = trimmed.charCodeAt(i);

    if (code <= 0x1f || code === 0x7f) {
      return null;
    }
  }

  if (trimmed.startsWith("/")) {
    if (trimmed.startsWith("//") || trimmed.startsWith("/\\")) {
      return null;
    }

    return trimmed;
  }

  try {
    const parsed = new URL(trimmed);

    if (parsed.protocol === "http:" || parsed.protocol === "https:") {
      return parsed.hostname.length > 0 ? trimmed : null;
    }

    if (parsed.protocol === "mailto:") {
      return parsed.pathname.length > 0 ? trimmed : null;
    }

    return null;
  } catch {
    return null;
  }
}

export function safeHttpUrl(raw: string): string | null {
  const candidate = safeHref(raw);

  if (candidate === null || candidate.startsWith("/")) {
    return null;
  }

  try {
    const parsed = new URL(candidate);

    if ((parsed.protocol === "http:" || parsed.protocol === "https:") && parsed.origin !== "null") {
      return candidate;
    }

    return null;
  } catch {
    return null;
  }
}

export function safeMediaUrl(raw: string): string | null {
  const candidate = safeHref(raw);

  if (candidate === null || candidate.toLowerCase().startsWith("mailto:")) {
    return null;
  }

  return candidate;
}

export function escapeHtml(text: string): string {
  return text
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}

export function isEditableTarget(target: EventTarget | null): boolean {
  if (
    target instanceof HTMLInputElement ||
    target instanceof HTMLTextAreaElement ||
    target instanceof HTMLSelectElement
  ) {
    return true;
  }

  return target instanceof HTMLElement && target.isContentEditable;
}

export function isSearchShortcutKey(key: string, hasModifier: boolean, editable: boolean): boolean {
  return key === "/" && !hasModifier && !editable;
}
