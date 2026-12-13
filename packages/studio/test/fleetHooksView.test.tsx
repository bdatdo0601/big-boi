import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import type { FleetHooksResponse } from "../src/api/schema.js";
import { FleetHooksView } from "../src/components/FleetHooksView.js";

function noopRefresh(): Promise<void> {
  return Promise.resolve();
}

function noopNavigate(): void {}

describe("FleetHooksView", () => {
  it("renders live MCP servers, unified messages tools, skills, and event hooks", () => {
    const data: FleetHooksResponse = {
      plugin: {
        name: "big-boi",
        version: "2.0.0",
        os: "darwin",
        capabilities: ["conversation"],
      },
      fleet: {
        reachable: true,
        fleetUrl: "https://fleet.example.com",
      },
      mcpServers: [
        {
          name: "big-boi",
          endpointPath: "/mcp",
          manifestUrl: "http://127.0.0.1:7810/mcp",
          transport: "streamable-http",
          exposure: "personal_devices",
          loadMode: "default",
          requireApprovalTools: [],
          tags: ["personal"],
          os: [],
          hostSupported: true,
          linkedProviders: ["vault"],
          linkedSkills: ["big-boi"],
          localReady: true,
          tools: [
            {
              name: "bigboi_search",
              description: "Search notes and references",
              readOnly: true,
              requiresApproval: false,
            },
          ],
          fleetHooked: true,
          fleetState: "connected",
          fleetToolCount: 1,
        },
        {
          name: "big-boi-messages",
          endpointPath: "/mcp/messages",
          manifestUrl: "http://127.0.0.1:7810/mcp/messages",
          transport: "streamable-http",
          exposure: "personal_devices",
          loadMode: "on_demand",
          approvalPolicy: "writes_only",
          requireApprovalTools: ["messages_send_message", "messages_send_reaction"],
          tags: ["personal"],
          os: [],
          hostSupported: true,
          linkedProviders: ["imessage", "signal", "gmessages"],
          linkedSkills: ["big-boi-messages"],
          localReady: true,
          tools: [
            {
              name: "messages_read_messages",
              description: "Read messages across providers",
              readOnly: true,
              requiresApproval: false,
            },
            {
              name: "messages_send_message",
              description: "Send message via iMessage, Signal, or Google Messages",
              readOnly: false,
              requiresApproval: true,
            },
          ],
          fleetHooked: true,
          fleetState: "dormant",
          fleetToolCount: 2,
        },
      ],
      skills: [
        {
          name: "big-boi-messages",
          description: "Unified personal messaging skill",
          exposure: "personal_devices",
          mcpServers: ["big-boi-messages"],
          markdown: "# Big Boi Unified Messaging Integration",
          fleetHooked: true,
          fleetSource: "plugin:big-boi",
        },
      ],
      eventHooks: {
        emitsPrefix: "bigboi.",
        subscribes: ["*"],
        streamSources: [
          {
            name: "imessage",
            url: "http://127.0.0.1:7810/internal/stream/imessage",
            os: ["darwin"],
            hostSupported: true,
            defaultChannel: "general",
          },
        ],
        pullSources: [
          {
            name: "gsuite",
            kind: "plugin_pull",
            intervalMinutes: 5,
            url: "http://127.0.0.1:7810/internal/pull/gsuite",
            defaultChannel: "general",
          },
        ],
        pushSources: [
          {
            name: "github",
            kind: "plugin_webhook",
            forwardOnly: true,
            forwardUrl: "http://127.0.0.1:7810/internal/webhooks/github",
            defaultChannel: "fleet-ops",
          },
        ],
      },
      prerequisites: [
        {
          id: "signal-cli",
          kind: "binary",
          name: "signal-cli",
          description: "Signal CLI daemon",
          os: ["darwin", "linux"],
          optional: true,
          hostApplicable: true,
        },
      ],
    };

    const html = renderToStaticMarkup(
      <FleetHooksView
        data={data}
        fleetUrl="https://fleet.example.com"
        onRefresh={noopRefresh}
        onNavigateTab={noopNavigate}
      />,
    );

    expect(html).toContain("MCP &amp; Skills");
    expect(html).toContain("Fleet Live");
    expect(html).toContain("big-boi-messages");
    expect(html).toContain("/mcp/messages");
    expect(html).toContain("On-Demand Ready");
    expect(html).toContain("iMessage");
    expect(html).toContain("Signal");
    expect(html).toContain("Google Messages");
    expect(html).toContain("Synced in Fleet");
    expect(html).toContain("signal-cli");
    expect(html).toContain("http://127.0.0.1:7810/internal/stream/imessage");
  });

  it("renders local manifest fallback notice when Fleet is unreachable", () => {
    const offlineData: FleetHooksResponse = {
      plugin: { name: "big-boi", version: "2.0.0", os: "linux", capabilities: [] },
      fleet: {
        reachable: false,
        fleetUrl: "https://fleet.example.com",
        error: "dial tcp: connection refused",
      },
      mcpServers: [],
      skills: [],
      eventHooks: {
        emitsPrefix: "bigboi.",
        subscribes: [],
        streamSources: [],
        pullSources: [],
        pushSources: [],
      },
      prerequisites: [],
    };

    const html = renderToStaticMarkup(
      <FleetHooksView
        data={offlineData}
        fleetUrl="https://fleet.example.com"
        onRefresh={noopRefresh}
        onNavigateTab={noopNavigate}
      />,
    );

    expect(html).toContain("Local Manifest");
    expect(html).toContain("dial tcp: connection refused");
  });
});
