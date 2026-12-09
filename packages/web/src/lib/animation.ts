import { useEffect, useState } from "react";

const ANIMATION_STORAGE_KEY = "globalAnimation";
const ANIMATION_EVENT_NAME = "bigboi:animation-change";

export function readGlobalAnimation(): boolean {
  if (typeof window === "undefined") {
    return true;
  }

  try {
    const raw = window.localStorage.getItem(ANIMATION_STORAGE_KEY);

    if (raw === null) {
      return true;
    }

    return raw !== "false";
  } catch (error) {
    console.debug("Failed reading animation preference", error);

    return true;
  }
}

export function setGlobalAnimation(enabled: boolean): void {
  if (typeof window === "undefined") {
    return;
  }

  try {
    window.localStorage.setItem(ANIMATION_STORAGE_KEY, JSON.stringify(enabled));
  } catch (error) {
    console.debug("Failed saving animation preference", error);
  }

  window.dispatchEvent(new CustomEvent<boolean>(ANIMATION_EVENT_NAME, { detail: enabled }));
}

export function useGlobalAnimation(): boolean {
  const [enabled, setEnabled] = useState(true);

  useEffect(() => {
    setEnabled(readGlobalAnimation());

    const handler = (evt: Event): void => {
      if (evt instanceof CustomEvent && evt.detail !== undefined) {
        setEnabled(Boolean(evt.detail));
      } else {
        setEnabled(readGlobalAnimation());
      }
    };

    window.addEventListener(ANIMATION_EVENT_NAME, handler);

    return () => {
      window.removeEventListener(ANIMATION_EVENT_NAME, handler);
    };
  }, []);

  return enabled;
}
