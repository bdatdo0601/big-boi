import { describe, expect, it } from "vitest";

import {
  STUDIO_TABS,
  buildStudioLoginHref,
  isAssistantEmbedPath,
  parseStudioTabFromPathname,
  resolveStudioRoute,
  studioTabPath,
} from "../src/lib/studioRoutes.js";

describe("studioRoutes", () => {
  it("builds canonical slash paths for all Studio tabs", () => {
    const paths = STUDIO_TABS.map((tab) => studioTabPath(tab));

    expect(paths).toEqual([
      "/posts",
      "/media",
      "/gallery",
      "/portfolio",
      "/resumes",
      "/references",
      "/events",
      "/interest",
      "/integrations",
      "/mcp-skills",
      "/site",
      "/vault",
    ]);
  });

  it("parses valid tab pathnames including trailing slashes, uppercase, and nested paths", () => {
    for (const tab of STUDIO_TABS) {
      expect(parseStudioTabFromPathname(`/${tab}`)).toBe(tab);
    }

    expect(parseStudioTabFromPathname("/vault/")).toBe("vault");
    expect(parseStudioTabFromPathname("/EVENTS")).toBe("events");
    expect(parseStudioTabFromPathname("/resumes/draft-1")).toBe("resumes");
    expect(parseStudioTabFromPathname("/")).toBeNull();
    expect(parseStudioTabFromPathname("/does-not-exist")).toBeNull();
    expect(parseStudioTabFromPathname("/assistant-embed")).toBeNull();
  });

  it("resolves canonical tab routes without replacing history", () => {
    for (const tab of STUDIO_TABS) {
      expect(resolveStudioRoute(`/${tab}`, "")).toEqual({
        tab,
        canonicalPath: `/${tab}`,
        needsReplace: false,
      });
    }
  });

  it("normalizes trailing slashes, uppercase, root, and unknown paths to canonical tab paths", () => {
    expect(resolveStudioRoute("/vault/", "")).toEqual({
      tab: "vault",
      canonicalPath: "/vault",
      needsReplace: true,
    });
    expect(resolveStudioRoute("/EVENTS", "")).toEqual({
      tab: "events",
      canonicalPath: "/events",
      needsReplace: true,
    });
    expect(resolveStudioRoute("/", "")).toEqual({
      tab: "posts",
      canonicalPath: "/posts",
      needsReplace: true,
    });
    expect(resolveStudioRoute("/nope", "")).toEqual({
      tab: "posts",
      canonicalPath: "/posts",
      needsReplace: true,
    });
  });

  it("routes X OAuth query parameters to the events tab", () => {
    expect(resolveStudioRoute("/", "?x_oauth=connected")).toEqual({
      tab: "events",
      canonicalPath: "/events",
      needsReplace: true,
    });
    expect(resolveStudioRoute("/events", "?x_oauth=connected")).toEqual({
      tab: "events",
      canonicalPath: "/events",
      needsReplace: false,
    });
    expect(resolveStudioRoute("/posts", "?x_oauth_error=denied")).toEqual({
      tab: "events",
      canonicalPath: "/events",
      needsReplace: true,
    });
    expect(resolveStudioRoute("/", "?gsuite=connected")).toEqual({
      tab: "integrations",
      canonicalPath: "/integrations",
      needsReplace: true,
    });
    expect(resolveStudioRoute("/", "?github=connected")).toEqual({
      tab: "integrations",
      canonicalPath: "/integrations",
      needsReplace: true,
    });
  });

  it("identifies the assistant embed path with or without trailing slash", () => {
    expect(isAssistantEmbedPath("/assistant-embed")).toBe(true);
    expect(isAssistantEmbedPath("/assistant-embed/")).toBe(true);
    expect(isAssistantEmbedPath("/posts")).toBe(false);
    expect(isAssistantEmbedPath("/")).toBe(false);
  });

  it("builds Pocket ID login URLs preserving the canonical tab path and query string", () => {
    expect(buildStudioLoginHref("/vault", "")).toBe("/auth/login?next=%2Fvault");
    expect(buildStudioLoginHref("/events", "?x_oauth=connected")).toBe(
      "/auth/login?next=%2Fevents%3Fx_oauth%3Dconnected",
    );
    expect(buildStudioLoginHref("/", "")).toBe("/auth/login?next=%2Fposts");
    expect(buildStudioLoginHref("/unknown", "")).toBe("/auth/login?next=%2Fposts");
  });
});
