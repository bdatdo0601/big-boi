import { queryAllHtml, queryHtml, safeHttpUrl } from "./dom.js";
import { flushPendingShares } from "./share.js";
import {
  type JsonRecord,
  isUnknownJsonRecord,
  readOptionalString,
  readRequiredBoolean,
  readRequiredString,
} from "./validate.js";

const MESH_PROBE_TIMEOUT_MS = 4500;
const MESH_PROBE_FAIL_KEY = "bigboi:meshProbeFailedAt";
const MESH_PROBE_FAIL_TTL_MS = 60_000;

interface MeshPing {
  readonly ok: boolean;
  readonly studioUrl?: string | undefined;
  readonly fleetUrl?: string | undefined;
}

interface EmbedContextMeta {
  readonly plugin?: string | undefined;
  readonly view?: string | undefined;
  readonly title?: string | undefined;
  readonly url?: string | undefined;
  readonly entity_id?: string | undefined;
  readonly summary?: string | undefined;
}

export interface EmbedContextPayload {
  plugin: string;
  view: string;
  title: string;
  url: string;
  entity_id?: string | undefined;
  summary?: string | undefined;
}

let cachedProbe: { studioUrl: string; fleetUrl: string } | null = null;
let activeProbeInFlight = false;
let meshListenerWired = false;

export function parseMeshPing(record: JsonRecord): MeshPing | null {
  const ok = readRequiredBoolean(record, "ok");
  const studioUrl = readOptionalString(record, "studioUrl");
  const fleetUrl = readOptionalString(record, "fleetUrl");

  if (ok === null || !studioUrl.ok || !fleetUrl.ok) {
    return null;
  }

  return {
    ok,
    studioUrl: studioUrl.value,
    fleetUrl: fleetUrl.value,
  };
}

function isEmbedReadyMessage(record: JsonRecord): boolean {
  return readRequiredString(record, "type") === "fleet:embed-ready";
}

function parseEmbedContextMeta(record: JsonRecord): EmbedContextMeta | null {
  const plugin = readOptionalString(record, "plugin");
  const view = readOptionalString(record, "view");
  const title = readOptionalString(record, "title");
  const url = readOptionalString(record, "url");
  const entityId = readOptionalString(record, "entity_id");
  const summary = readOptionalString(record, "summary");

  if (!plugin.ok || !view.ok || !title.ok || !url.ok || !entityId.ok || !summary.ok) {
    return null;
  }

  return {
    plugin: plugin.value,
    view: view.value,
    title: title.value,
    url: url.value,
    entity_id: entityId.value,
    summary: summary.value,
  };
}

export function resolveEmbedTargetOrigin(studioUrl: string): string | null {
  const safeStudio = safeHttpUrl(studioUrl);

  if (safeStudio === null) {
    return null;
  }

  try {
    const origin = new URL(safeStudio).origin;

    return origin === "null" ? null : origin;
  } catch {
    return null;
  }
}

export function isFailedProbeCached(now = Date.now()): boolean {
  try {
    const raw = window.sessionStorage.getItem(MESH_PROBE_FAIL_KEY);

    if (raw === null) {
      return false;
    }

    const ts = Number.parseInt(raw, 10);

    if (Number.isNaN(ts)) {
      return false;
    }

    return now - ts >= 0 && now - ts < MESH_PROBE_FAIL_TTL_MS;
  } catch {
    return false;
  }
}

function recordFailedProbe(now = Date.now()): void {
  try {
    window.sessionStorage.setItem(MESH_PROBE_FAIL_KEY, String(now));
  } catch {
    // Ignore storage errors in restricted environments.
  }
}

function clearFailedProbe(): void {
  try {
    window.sessionStorage.removeItem(MESH_PROBE_FAIL_KEY);
  } catch {
    // Ignore storage errors in restricted environments.
  }
}

export function syncEmbedContextMetaFromDocument(nextDoc?: Document): void {
  if (nextDoc === undefined) {
    return;
  }

  const nextMeta = nextDoc.querySelector('meta[name="bigboi-embed-context"]');
  const currentMeta = document.querySelector('meta[name="bigboi-embed-context"]');

  if (nextMeta instanceof HTMLMetaElement && nextMeta.content.length > 0) {
    if (currentMeta instanceof HTMLMetaElement) {
      currentMeta.content = nextMeta.content;
    } else {
      const created = document.createElement("meta");
      created.name = "bigboi-embed-context";
      created.content = nextMeta.content;
      document.head.appendChild(created);
    }

    return;
  }

  if (currentMeta !== null) {
    currentMeta.remove();
  }
}

function readPageEmbedContext(): EmbedContextPayload {
  const meta = document.querySelector('meta[name="bigboi-embed-context"]');

  if (meta instanceof HTMLMetaElement && meta.content.length > 0) {
    try {
      const decoded: unknown = JSON.parse(meta.content);
      const parsed = isUnknownJsonRecord(decoded) ? parseEmbedContextMeta(decoded) : null;

      if (parsed !== null) {
        return {
          plugin: parsed.plugin ?? "big-boi",
          view: parsed.view ?? "public-site",
          title: parsed.title ?? document.title,
          url: parsed.url ?? window.location.href,
          entity_id: parsed.entity_id,
          summary: parsed.summary,
        };
      }
    } catch (err) {
      console.debug("Invalid embed context meta JSON", err);
    }
  }

  return {
    plugin: "big-boi",
    view: "public-site",
    title: document.title,
    url: window.location.href,
  };
}

function isAllowedEmbedOrigin(origin: string, studioUrl: string): boolean {
  try {
    const parsed = new URL(origin);
    const studioOrigin = resolveEmbedTargetOrigin(studioUrl);

    if (studioOrigin !== null && origin === studioOrigin) {
      return true;
    }

    if (parsed.protocol === "https:") {
      return parsed.hostname === "datbdo.com" || parsed.hostname.endsWith(".datbdo.com");
    }

    if (parsed.protocol === "http:") {
      return parsed.hostname === "localhost" || parsed.hostname === "127.0.0.1";
    }
  } catch (err) {
    console.debug("Invalid origin in embed check", err);

    return false;
  }

  return false;
}

export function postCurrentEmbedContext(): void {
  const drawer = queryHtml("#fleet-assistant-drawer");
  const iframe = drawer?.querySelector("iframe");

  if (
    drawer === null ||
    drawer.classList.contains("hidden") ||
    !(iframe instanceof HTMLIFrameElement) ||
    iframe.contentWindow === null
  ) {
    return;
  }

  const studioUrl = drawer.dataset["studioUrl"] ?? "https://bigboi.fleet.datbdo.com";
  const targetOrigin = resolveEmbedTargetOrigin(studioUrl);

  if (targetOrigin === null) {
    console.debug("Aborting embed context postMessage: invalid studioUrl", studioUrl);

    return;
  }

  iframe.contentWindow.postMessage(
    {
      type: "fleet:embed-context",
      context: readPageEmbedContext(),
    },
    targetOrigin,
  );
}

export function initMeshBanner(): void {
  const banners = queryAllHtml("[data-fleet-mesh-banner]");
  const drawer = queryHtml("#fleet-assistant-drawer");
  const firstBanner = banners[0];

  if (firstBanner === undefined || drawer === null) {
    return;
  }

  const rawPingUrl = firstBanner.dataset["pingUrl"] ?? "https://bigboi.fleet.datbdo.com/api/ping";
  const pingUrl = safeHttpUrl(rawPingUrl);

  const defaultStudio =
    safeHttpUrl(firstBanner.dataset["studioUrl"] ?? "") ?? "https://bigboi.fleet.datbdo.com";

  const defaultFleet =
    safeHttpUrl(firstBanner.dataset["fleetUrl"] ?? "") ?? "https://fleet.datbdo.com";

  const showBanners = (rawStudioUrl: string, rawFleetUrl: string): void => {
    const safeStudio = safeHttpUrl(rawStudioUrl);
    const safeFleet = safeHttpUrl(rawFleetUrl);

    if (safeStudio !== null) {
      for (const banner of banners) {
        const studioLink = queryHtml("[data-mesh-studio-link]", banner);

        if (studioLink instanceof HTMLAnchorElement) {
          studioLink.href = safeStudio;
        }

        banner.classList.remove("hidden");
        banner.classList.add("flex");
      }

      drawer.dataset["studioUrl"] = safeStudio;
      void flushPendingShares(safeStudio);
    }

    if (safeFleet !== null) {
      const openTab = queryHtml("[data-mesh-open-tab]", drawer);

      if (openTab instanceof HTMLAnchorElement) {
        openTab.href = safeFleet;
      }

      drawer.dataset["fleetUrl"] = safeFleet;
    }
  };

  if (cachedProbe !== null) {
    showBanners(cachedProbe.studioUrl, cachedProbe.fleetUrl);
  } else if (pingUrl !== null && !activeProbeInFlight && !isFailedProbeCached()) {
    activeProbeInFlight = true;
    const controller = new AbortController();
    const timeoutId = window.setTimeout(() => controller.abort(), MESH_PROBE_TIMEOUT_MS);

    fetch(pingUrl, {
      signal: controller.signal,
      mode: "cors",
      credentials: "omit",
      cache: "no-store",
    })
      .then(async (res) => {
        if (!res.ok) {
          recordFailedProbe();

          return;
        }

        const decoded: unknown = await res.json();
        const ping = isUnknownJsonRecord(decoded) ? parseMeshPing(decoded) : null;

        if (ping !== null && ping.ok) {
          const resolvedStudio = safeHttpUrl(ping.studioUrl ?? "") ?? defaultStudio;
          const resolvedFleet = safeHttpUrl(ping.fleetUrl ?? "") ?? defaultFleet;

          clearFailedProbe();
          cachedProbe = {
            studioUrl: resolvedStudio,
            fleetUrl: resolvedFleet,
          };
          showBanners(cachedProbe.studioUrl, cachedProbe.fleetUrl);
        } else {
          recordFailedProbe();
        }
      })
      .catch((error: Error) => {
        recordFailedProbe();
        console.debug("Nebula mesh probe inactive", error.message);
      })
      .finally(() => {
        window.clearTimeout(timeoutId);
        activeProbeInFlight = false;
      });
  }

  if (meshListenerWired) {
    postCurrentEmbedContext();

    return;
  }

  meshListenerWired = true;

  const closeAssistantDrawer = (): void => {
    drawer.classList.add("hidden");
    drawer.classList.remove("flex");
  };

  document.addEventListener("click", (e) => {
    const target = e.target;

    if (!(target instanceof Element)) {
      return;
    }

    if (target.closest("[data-open-fleet-assistant]") !== null) {
      const safeStudio = safeHttpUrl(drawer.dataset["studioUrl"] ?? defaultStudio);

      if (safeStudio === null) {
        return;
      }

      const embedUrl = safeHttpUrl(`${safeStudio.replace(/\/+$/, "")}/assistant-embed`);

      if (embedUrl === null) {
        return;
      }

      const iframe = drawer.querySelector("iframe");

      if (iframe instanceof HTMLIFrameElement && iframe.src !== embedUrl) {
        iframe.src = embedUrl;
        iframe.addEventListener("load", postCurrentEmbedContext, { once: true });
      }

      drawer.classList.remove("hidden");
      drawer.classList.add("flex");
      postCurrentEmbedContext();

      return;
    }

    if (target.closest("[data-close-fleet-assistant]") !== null || target === drawer) {
      closeAssistantDrawer();
    }
  });

  window.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && !drawer.classList.contains("hidden")) {
      closeAssistantDrawer();
    }
  });

  window.addEventListener("message", (event) => {
    const studioUrl = drawer.dataset["studioUrl"] ?? defaultStudio;

    if (!isAllowedEmbedOrigin(event.origin, studioUrl)) {
      return;
    }

    const rawData: unknown = event.data;

    if (isUnknownJsonRecord(rawData) && isEmbedReadyMessage(rawData)) {
      postCurrentEmbedContext();
    }
  });
}
