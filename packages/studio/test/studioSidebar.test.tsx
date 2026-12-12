import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { StudioSidebar } from "../src/components/StudioSidebar.js";
import { STUDIO_TABS, studioTabPath } from "../src/lib/studioRoutes.js";

function noop(): void {}

describe("StudioSidebar", () => {
  it("renders all 4 navigation groups, all 11 canonical route links, and aria-current on active route", () => {
    const html = renderToStaticMarkup(
      <StudioSidebar
        activeTab="mcp-skills"
        collapsed={false}
        mobileOpen={false}
        sseConnected
        publishStatus={null}
        badges={{
          mediaCount: 4,
          eventsCount: 9,
          integrationsCount: 6,
          mcpServerCount: 5,
          vaultEnabled: true,
        }}
        onToggleCollapse={noop}
        onCloseMobile={noop}
        onSelectTab={noop}
      />,
    );

    expect(html).toContain("Content");
    expect(html).toContain("Profile &amp; Career");
    expect(html).toContain("Streams");
    expect(html).toContain("Fleet &amp; System");

    for (const tab of STUDIO_TABS) {
      expect(html).toContain(`href="${studioTabPath(tab)}"`);
    }

    expect(html).toContain('href="/mcp-skills" aria-current="page"');
    expect(html).toContain("Live SSE");
  });

  it("renders mobile drawer dialog attributes and close button when mobileOpen is true", () => {
    const html = renderToStaticMarkup(
      <StudioSidebar
        activeTab="posts"
        collapsed
        mobileOpen
        sseConnected={false}
        publishStatus={null}
        badges={{}}
        onToggleCollapse={noop}
        onCloseMobile={noop}
        onSelectTab={noop}
      />,
    );

    expect(html).toContain('role="dialog"');
    expect(html).toContain('aria-modal="true"');
    expect(html).toContain('aria-label="Close navigation menu"');
    expect(html).toContain("Posts &amp; Thoughts");
  });
});
