import Swup, { type HookUnregister } from "swup";

import { cleanupBlogsIsland, cleanupCarousels, initBlogsIsland, initCarousels } from "./blogs.js";
import { cleanupCanvasIslands, initCanvasIslands } from "./canvas.js";
import { cleanupChangelogsIsland, initChangelogsIsland } from "./changelogs.js";
import { cleanupDocsIsland, initDocsIsland } from "./docs.js";
import { cleanupEventsIsland, initEventsIsland } from "./events.js";
import { cleanupGraphIsland, initGraphIsland } from "./graph.js";
import { initHeader } from "./header.js";
import { cleanupInterestIsland, initInterestIsland } from "./interest.js";
import { cleanupMediaIsland, initMediaIsland } from "./media.js";
import {
  initMeshBanner,
  postCurrentEmbedContext,
  syncEmbedContextMetaFromDocument,
} from "./mesh.js";
import { cleanupReferencesIsland, initReferencesIsland } from "./references.js";
import { cleanupShareAndComments, initShareAndComments } from "./share.js";
import { cleanupHomePhysics, initHomePhysics } from "./spring.js";

export interface SwupHookVisit {
  readonly to: {
    readonly document?: Document;
  };
}

export interface SwupHookRegistrar {
  on(hook: "visit:start", handler: () => void): HookUnregister;
  on(hook: "page:view", handler: (visit: SwupHookVisit) => void): HookUnregister;
}

export function cleanupPageIslands(): void {
  cleanupHomePhysics();
  cleanupBlogsIsland();
  cleanupCarousels();
  cleanupChangelogsIsland();
  cleanupMediaIsland();
  cleanupReferencesIsland();
  cleanupEventsIsland();
  cleanupInterestIsland();
  cleanupDocsIsland();
  cleanupCanvasIslands();
  cleanupGraphIsland();
  cleanupShareAndComments();
}

export function initPageIslands(): void {
  initHeader();
  initHomePhysics();
  initBlogsIsland();
  initCarousels();
  initChangelogsIsland();
  initMediaIsland();
  initReferencesIsland();
  initEventsIsland();
  initInterestIsland();
  initDocsIsland();
  initCanvasIslands();
  initGraphIsland();
  initShareAndComments();
  initMeshBanner();
  postCurrentEmbedContext();
}

export function wireSwupLifecycle(
  hookRegistrar: SwupHookRegistrar,
  callbacks: {
    readonly onVisitStart?: () => void;
    readonly onPageView?: (nextDoc?: Document) => void;
  } = {},
): void {
  const handleVisitStart = callbacks.onVisitStart ?? cleanupPageIslands;

  const handlePageView =
    callbacks.onPageView ??
    ((nextDoc?: Document) => {
      syncEmbedContextMetaFromDocument(nextDoc);
      initPageIslands();
    });

  hookRegistrar.on("visit:start", () => {
    handleVisitStart();
  });

  hookRegistrar.on("page:view", (visit) => {
    handlePageView(visit.to.document);
  });
}

function boot(): void {
  initPageIslands();

  const swup = new Swup({
    containers: ["#swup"],
  });

  wireSwupLifecycle(swup.hooks);
}

if (typeof document !== "undefined") {
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", boot, { once: true });
  } else {
    boot();
  }
}
