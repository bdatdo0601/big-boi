import { z } from "zod";

import { queryAllHtml, queryHtml } from "./dom.js";
import { flushPendingShares } from "./share.js";

const MeshPingSchema = z.object({
  ok: z.boolean(),
  studioUrl: z.string().optional(),
  fleetUrl: z.string().optional(),
});

const EmbedReadySchema = z.object({
  type: z.literal("fleet:embed-ready"),
});

export interface EmbedContextPayload {
  plugin: string;
  view: string;
  title: string;
  url: string;
  entity_id?: string | undefined;
  summary?: string | undefined;
}

const EmbedContextMetaSchema = z.object({
  plugin: z.string().optional(),
  view: z.string().optional(),
  title: z.string().optional(),
  url: z.string().optional(),
  entity_id: z.string().optional(),
  summary: z.string().optional(),
});

let cachedProbe: { studioUrl: string; fleetUrl: string } | null = null;
let meshListenerWired = false;

function readPageEmbedContext(): EmbedContextPayload {
  const meta = document.querySelector('meta[name="bigboi-embed-context"]');

  if (meta instanceof HTMLMetaElement && meta.content.length > 0) {
    try {
      const parsed = EmbedContextMetaSchema.safeParse(JSON.parse(meta.content));

      if (parsed.success) {
        return {
          plugin: parsed.data.plugin ?? "big-boi",
          view: parsed.data.view ?? "public-site",
          title: parsed.data.title ?? document.title,
          url: parsed.data.url ?? window.location.href,
          entity_id: parsed.data.entity_id,
          summary: parsed.data.summary,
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
    const studioOrigin = new URL(studioUrl).origin;

    if (origin === studioOrigin) {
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
  let targetOrigin = "*";

  try {
    targetOrigin = new URL(studioUrl).origin;
  } catch (err) {
    console.debug("Invalid studioUrl", err);
    targetOrigin = "*";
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

  const pingUrl = firstBanner.dataset["pingUrl"] ?? "https://bigboi.fleet.datbdo.com/api/ping";
  const defaultStudio = firstBanner.dataset["studioUrl"] ?? "https://bigboi.fleet.datbdo.com";
  const defaultFleet = firstBanner.dataset["fleetUrl"] ?? "https://fleet.datbdo.com";

  const showBanners = (studioUrl: string, fleetUrl: string): void => {
    for (const banner of banners) {
      const studioLink = queryHtml("[data-mesh-studio-link]", banner);

      if (studioLink instanceof HTMLAnchorElement) {
        studioLink.href = studioUrl;
      }

      banner.classList.remove("hidden");
      banner.classList.add("flex");
    }

    const openTab = queryHtml("[data-mesh-open-tab]", drawer);

    if (openTab instanceof HTMLAnchorElement) {
      openTab.href = fleetUrl;
    }

    drawer.dataset["studioUrl"] = studioUrl;
    drawer.dataset["fleetUrl"] = fleetUrl;
    void flushPendingShares(studioUrl);
  };

  if (cachedProbe !== null) {
    showBanners(cachedProbe.studioUrl, cachedProbe.fleetUrl);
  } else {
    const controller = new AbortController();
    window.setTimeout(() => controller.abort(), 4500);
    fetch(pingUrl, {
      signal: controller.signal,
      mode: "cors",
      credentials: "omit",
      cache: "no-store",
    })
      .then(async (res) => {
        if (!res.ok) {
          return;
        }

        const parsed = MeshPingSchema.safeParse(await res.json());

        if (parsed.success && parsed.data.ok) {
          cachedProbe = {
            studioUrl: parsed.data.studioUrl ?? defaultStudio,
            fleetUrl: parsed.data.fleetUrl ?? defaultFleet,
          };
          showBanners(cachedProbe.studioUrl, cachedProbe.fleetUrl);
        }
      })
      .catch((error: Error) => {
        console.debug("Nebula mesh probe inactive", error.message);
      });
  }

  if (meshListenerWired) {
    postCurrentEmbedContext();

    return;
  }

  meshListenerWired = true;

  document.addEventListener("click", (e) => {
    const target = e.target;

    if (!(target instanceof Element)) {
      return;
    }

    if (target.closest("[data-open-fleet-assistant]") !== null) {
      const studioUrl = drawer.dataset["studioUrl"] ?? defaultStudio;
      const embedUrl = `${studioUrl.replace(/\/+$/, "")}/assistant-embed`;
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
      drawer.classList.add("hidden");
      drawer.classList.remove("flex");
    }
  });

  window.addEventListener("message", (event) => {
    const studioUrl = drawer.dataset["studioUrl"] ?? defaultStudio;

    if (!isAllowedEmbedOrigin(event.origin, studioUrl)) {
      return;
    }

    const parsed = EmbedReadySchema.safeParse(event.data);

    if (parsed.success) {
      postCurrentEmbedContext();
    }
  });
}
