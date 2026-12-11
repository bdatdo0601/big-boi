/** Return the normalized URL if it uses http: or https:, otherwise null. */
export function safeHttpUrl(raw: string | undefined): string | null {
  if (raw === undefined) {
    return null;
  }

  const trimmed = raw.trim();

  if (trimmed.length === 0) {
    return null;
  }

  try {
    const parsed = new URL(trimmed);

    if (parsed.protocol === "http:" || parsed.protocol === "https:") {
      return parsed.toString();
    }
  } catch (err) {
    console.debug("Rejected malformed URL", err);

    return null;
  }

  return null;
}

/** Resolve the exact parent origin from document.referrer if allowed, otherwise null. */
export function resolveAllowedParentOrigin(
  referrer: string,
  isAllowedOrigin: (origin: string) => boolean,
): string | null {
  const trimmed = referrer.trim();

  if (trimmed.length === 0) {
    return null;
  }

  try {
    const parsed = new URL(trimmed);

    if (isAllowedOrigin(parsed.origin)) {
      return parsed.origin;
    }
  } catch (err) {
    console.debug("Rejected invalid embed referrer", err);

    return null;
  }

  return null;
}
