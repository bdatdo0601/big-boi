import Swup from "swup";

import { initBlogsIsland, initCarousels } from "./blogs.js";
import { initChangelogsIsland } from "./changelogs.js";
import { cleanupDocsIsland, initDocsIsland } from "./docs.js";
import { initEventsIsland } from "./events.js";
import { cleanupGraphIsland, initGraphIsland } from "./graph.js";
import { initHeader } from "./header.js";
import { initInterestIsland } from "./interest.js";
import { initMediaIsland } from "./media.js";
import { initMeshBanner, postCurrentEmbedContext } from "./mesh.js";
import { initReferencesIsland } from "./references.js";
import { initShareAndComments } from "./share.js";
import { initHomePhysics } from "./spring.js";

function initPageIslands(): void {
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
  initGraphIsland();
  initShareAndComments();
  initMeshBanner();
  postCurrentEmbedContext();
}

function boot(): void {
  initPageIslands();

  const swup = new Swup({
    containers: ["#swup"],
  });

  swup.hooks.on("visit:start", () => {
    cleanupDocsIsland();
    cleanupGraphIsland();
  });

  swup.hooks.on("page:view", () => {
    initPageIslands();
  });
}

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", boot, { once: true });
} else {
  boot();
}
