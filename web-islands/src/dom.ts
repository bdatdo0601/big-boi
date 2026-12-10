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

export function escapeHtml(text: string): string {
  return text
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}
