export interface UrlMetadata {
  readonly title?: string | undefined;
  readonly description?: string | undefined;
  readonly imageUrl?: string | undefined;
}

const TITLE_REGEX = /<title[^>]*>([\s\S]*?)<\/title>/i;
const META_REGEX = /<meta\s+([^>]+?)\s*\/?>/gi;
const ATTR_REGEX = /([a-zA-Z0-9:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')/g;

function decodeHtmlEntities(value: string): string {
  return value
    .replace(/&amp;/g, "&")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/\s+/g, " ")
    .trim();
}

function parseMetaAttributes(attrText: string): {
  readonly key: string;
  readonly content: string;
} | null {
  let key = "";
  let content = "";

  for (const match of attrText.matchAll(ATTR_REGEX)) {
    const attrName = match[1]?.toLowerCase() ?? "";
    const attrVal = match[2] ?? match[3] ?? "";

    if (attrName === "property" || attrName === "name") {
      key = attrVal.toLowerCase();
    } else if (attrName === "content") {
      content = attrVal;
    }
  }

  if (key.length === 0 || content.length === 0) {
    return null;
  }

  return { key, content: decodeHtmlEntities(content) };
}

export function extractMetadataFromHtml(html: string): UrlMetadata {
  let ogTitle: string | undefined;
  let ogDescription: string | undefined;
  let metaDescription: string | undefined;
  let ogImage: string | undefined;

  for (const match of html.matchAll(META_REGEX)) {
    const attrs = parseMetaAttributes(match[1] ?? "");

    if (attrs === null) {
      continue;
    }

    if (attrs.key === "og:title" && ogTitle === undefined) {
      ogTitle = attrs.content;
    } else if (attrs.key === "og:description" && ogDescription === undefined) {
      ogDescription = attrs.content;
    } else if (attrs.key === "description" && metaDescription === undefined) {
      metaDescription = attrs.content;
    } else if (attrs.key === "og:image" && ogImage === undefined) {
      ogImage = attrs.content;
    }
  }

  const titleMatch = TITLE_REGEX.exec(html);
  const rawTitle = titleMatch?.[1] !== undefined ? decodeHtmlEntities(titleMatch[1]) : undefined;

  return {
    title: ogTitle ?? rawTitle,
    description: ogDescription ?? metaDescription,
    imageUrl: ogImage,
  };
}

export async function resolveUrlMetadata(
  targetUrl: string,
  fetchFn: typeof fetch = fetch,
  timeoutMs = 5000,
): Promise<UrlMetadata> {
  const controller = new AbortController();

  const timer = setTimeout(() => {
    controller.abort();
  }, timeoutMs);

  try {
    const response = await fetchFn(targetUrl, {
      method: "GET",
      headers: {
        "user-agent": "BigBoiMetadataBot/2.0 (+https://datbdo.com)",
        accept: "text/html,application/xhtml+xml",
      },
      signal: controller.signal,
    });

    if (!response.ok) {
      return {};
    }

    const contentType = response.headers.get("content-type") ?? "";

    if (!contentType.includes("text/html") && !contentType.includes("application/xhtml")) {
      return {};
    }

    const html = (await response.text()).slice(0, 200_000);

    return extractMetadataFromHtml(html);
  } catch (error) {
    console.warn(`Metadata resolution failed for ${targetUrl}`, error);

    return {};
  } finally {
    clearTimeout(timer);
  }
}
