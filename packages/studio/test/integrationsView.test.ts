import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import type { IntegrationProvider } from "../src/api/schema.js";
import { IntegrationsView } from "../src/components/IntegrationsView.js";

function noopRefresh(): Promise<void> {
  return Promise.resolve();
}

function noopNavigate(): void {}

function noopToast(): void {}

describe("IntegrationsView", () => {
  it("renders iMessage capability guard on linux, macOS ready state, and Signal QR link action", () => {
    const linuxProviders: IntegrationProvider[] = [
      {
        id: "imessage",
        name: "iMessage",
        description: "macOS Messages integration",
        category: "domain",
        mcpServer: "big-boi-messages",
        skillName: "big-boi-messages",
        eventSource: "stream:imessage",
        eventTransport: "sse",
        supportsOAuth: false,
        oauthConfigured: false,
        readOnly: false,
        hostSupported: false,
        hostReason: "iMessage requires macOS (current host OS: linux)",
        statusSummary: "Unsupported on linux",
        imessageStatus: {
          supported: false,
          os: "linux",
          dbExists: false,
          dbReadable: false,
          messagesAppFound: false,
          cliFound: false,
          reason: "iMessage requires macOS (current host OS: linux)",
        },
        accounts: [],
      },
      {
        id: "signal",
        name: "Signal",
        description: "Signal integration",
        category: "domain",
        mcpServer: "big-boi-messages",
        skillName: "big-boi-messages",
        eventSource: "stream:signal",
        eventTransport: "sse",
        supportsOAuth: false,
        oauthConfigured: false,
        readOnly: false,
        hostSupported: true,
        statusSummary: "0/0 enabled",
        signalStatus: {
          supported: true,
          os: "linux",
          cliFound: true,
          cliPath: "/usr/local/bin/signal-cli",
          daemonRunning: false,
          daemonMode: "none",
          linkedAccounts: [],
        },
        accounts: [],
      },
    ];

    const linuxHtml = renderToStaticMarkup(
      createElement(IntegrationsView, {
        providers: linuxProviders,
        fleetUrl: "https://fleet.example.com",
        onRefresh: noopRefresh,
        onNavigateTab: noopNavigate,
        onToast: noopToast,
      }),
    );

    expect(linuxHtml).toContain("Unsupported (linux)");
    expect(linuxHtml).toContain("iMessage requires macOS (current host OS: linux)");
    expect(linuxHtml).toContain("signal-cli ready");
    expect(linuxHtml).toContain("Link Signal Device (QR)");

    const darwinProviders: IntegrationProvider[] = [
      {
        id: "imessage",
        name: "iMessage",
        description: "macOS Messages integration",
        category: "domain",
        mcpServer: "big-boi-messages",
        skillName: "big-boi-messages",
        eventSource: "stream:imessage",
        eventTransport: "sse",
        supportsOAuth: false,
        oauthConfigured: false,
        readOnly: false,
        hostSupported: true,
        statusSummary: "macOS Messages ready (add account to customize)",
        imessageStatus: {
          supported: true,
          os: "darwin",
          dbPath: "/Users/alex/Library/Messages/chat.db",
          dbExists: true,
          dbReadable: true,
          messagesAppFound: true,
          cliFound: false,
        },
        accounts: [],
      },
      {
        id: "gmessages",
        name: "Google Messages",
        description: "Personal Android RCS, SMS, and MMS integration",
        category: "domain",
        mcpServer: "big-boi-messages",
        skillName: "big-boi-messages",
        eventSource: "stream:gmessages",
        eventTransport: "sse",
        supportsOAuth: false,
        oauthConfigured: false,
        readOnly: false,
        hostSupported: true,
        statusSummary: "1 connected Google Messages session",
        gmessagesStatus: {
          supported: true,
          os: "darwin",
          pairedAccounts: ["personal"],
          connectedAccounts: ["personal"],
          phoneResponding: true,
        },
        accounts: [],
      },
    ];

    const darwinHtml = renderToStaticMarkup(
      createElement(IntegrationsView, {
        providers: darwinProviders,
        fleetUrl: "https://fleet.example.com",
        onRefresh: noopRefresh,
        onNavigateTab: noopNavigate,
        onToast: noopToast,
      }),
    );

    expect(darwinHtml).toContain("macOS (darwin)");
    expect(darwinHtml).toContain("chat.db readable");
    expect(darwinHtml).toContain("Messages.app ready");
    expect(darwinHtml).toContain("Paired (1)");
    expect(darwinHtml).toContain("Connected (1)");
    expect(darwinHtml).toContain("Pair Google Messages");
    expect(darwinHtml).toContain("MCP: big-boi-messages");
    expect(darwinHtml).toContain("Skill: big-boi-messages");
    expect(darwinHtml).toContain("MCP &amp; Skills");
  });
});
