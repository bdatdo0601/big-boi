import { createServer, type Server } from "node:http";

import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { z } from "zod";

import {
  buildGitHubOAuthStartUrl,
  buildGSuiteOAuthStartUrl,
  cancelSignalDeviceLink,
  deleteIntegrationAccount,
  finishDoorDashCLISignIn,
  getIntegrations,
  getSignalDeviceLinkStatus,
  installGSuiteFlightsRuntime,
  patchIntegrationAccount,
  setGSuiteMapsKey,
  startDoorDashCLISignIn,
  startSignalDeviceLink,
  testGSuiteMaps,
  testIntegrationAccount,
  upsertIntegrationAccount,
} from "../src/api/client.js";

interface StoredAccount {
  id: string;
  provider: string;
  label: string;
  email?: string | undefined;
  username?: string | undefined;
  enabled: boolean;
  default: boolean;
  scopes: string[];
  hasToken: boolean;
  hasRefreshToken: boolean;
  hasWebhookSecret: boolean;
  connected: boolean;
  envManaged: boolean;
}

describe("Studio integrations client", () => {
  let server: Server;
  let baseUrl = "";
  let accounts: StoredAccount[] = [];

  beforeAll(async () => {
    accounts = [
      {
        id: "personal",
        provider: "github",
        label: "Personal GitHub",
        username: "bdatdo0601",
        enabled: true,
        default: true,
        scopes: [],
        hasToken: true,
        hasRefreshToken: false,
        hasWebhookSecret: true,
        connected: true,
        envManaged: false,
      },
    ];

    server = createServer((req, res) => {
      const url = new URL(req.url ?? "/", "http://127.0.0.1");
      let bodyText = "";

      req.on("data", (chunk: Buffer) => {
        bodyText += chunk.toString("utf8");
      });

      req.on("end", () => {
        res.setHeader("content-type", "application/json");

        if (req.method === "GET" && url.pathname === "/api/integrations") {
          res.end(
            JSON.stringify({
              providers: [
                {
                  id: "gsuite",
                  name: "Google Workspace",
                  description: "GSuite + Maps + Flights integration",
                  category: "domain",
                  mcpServer: "big-boi-gsuite",
                  skillName: "big-boi-gsuite",
                  eventSource: "pull:gsuite",
                  eventTransport: "pull",
                  supportsOAuth: true,
                  oauthConfigured: true,
                  readOnly: false,
                  statusSummary: "0/0 enabled",
                  googleExtras: {
                    mapsConfigured: true,
                    mapsMcpUrl: "https://mapstools.googleapis.com/mcp",
                    mapsKeySource: "op",
                    flightsFound: true,
                    flightsBinPath: "/Users/datdo/.local/bin/fli-mcp",
                  },
                  accounts: [],
                },
                {
                  id: "github",
                  name: "GitHub",
                  description: "GitHub integration",
                  category: "domain",
                  mcpServer: "big-boi-github",
                  skillName: "big-boi-github",
                  eventSource: "push:github",
                  eventTransport: "push",
                  supportsOAuth: true,
                  oauthConfigured: true,
                  readOnly: false,
                  statusSummary: `${String(accounts.length)}/${String(accounts.length)} enabled`,
                  accounts,
                },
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
                  description: "Signal CLI integration",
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
              ],
            }),
          );

          return;
        }

        if (req.method === "POST" && url.pathname === "/api/integrations/signal/link/start") {
          res.end(
            JSON.stringify({
              session: {
                id: "sig-sess-1",
                status: "pending",
                deviceName: "big-boi",
                accountId: "personal",
                label: "Signal (personal)",
                linkUri: "sgnl://linkdevice?uuid=test",
                qrDataUrl: "data:image/png;base64,iVBORw0KGgo=",
                updatedAt: "2026-12-12T00:00:00Z",
              },
            }),
          );

          return;
        }

        if (req.method === "GET" && url.pathname === "/api/integrations/signal/link/sig-sess-1") {
          res.end(
            JSON.stringify({
              session: {
                id: "sig-sess-1",
                status: "linked",
                deviceName: "big-boi",
                accountId: "personal",
                label: "Signal (personal)",
                linkedNumber: "+14155550123",
                updatedAt: "2026-12-12T00:00:05Z",
              },
            }),
          );

          return;
        }

        if (
          req.method === "POST" &&
          url.pathname === "/api/integrations/signal/link/sig-sess-1/cancel"
        ) {
          res.end(
            JSON.stringify({
              session: {
                id: "sig-sess-1",
                status: "cancelled",
                deviceName: "big-boi",
                accountId: "personal",
                label: "Signal (personal)",
                updatedAt: "2026-12-12T00:00:06Z",
              },
            }),
          );

          return;
        }

        if (req.method === "POST" && url.pathname === "/api/integrations/doordash/auth/start") {
          res.end(
            JSON.stringify({
              authorizeUrl: "https://identity.doordash.com/auth?state=test",
              accountId: "personal",
              label: "DoorDash (personal)",
            }),
          );

          return;
        }

        if (req.method === "POST" && url.pathname === "/api/integrations/doordash/auth/finish") {
          res.end(
            JSON.stringify({
              account: {
                id: "personal",
                provider: "doordash",
                label: "DoorDash (personal)",
                enabled: true,
                default: true,
                scopes: [],
                hasToken: true,
                hasRefreshToken: false,
                hasWebhookSecret: false,
                connected: true,
                envManaged: false,
              },
            }),
          );

          return;
        }

        if (req.method === "POST" && url.pathname === "/api/integrations/github/accounts") {
          const parsed: {
            id: string;
            label?: string;
            username?: string;
            apiKey?: string;
          } = JSON.parse(bodyText);

          const created: StoredAccount = {
            id: parsed.id,
            provider: "github",
            label: parsed.label ?? parsed.id,
            username: parsed.username,
            enabled: true,
            default: false,
            scopes: [],
            hasToken: Boolean(parsed.apiKey),
            hasRefreshToken: false,
            hasWebhookSecret: false,
            connected: Boolean(parsed.apiKey),
            envManaged: false,
          };

          accounts = [...accounts, created];
          res.end(JSON.stringify({ account: created }));

          return;
        }

        if (req.method === "PATCH" && url.pathname === "/api/integrations/github/accounts/work") {
          const parsed: { enabled?: boolean } = JSON.parse(bodyText);
          let target: StoredAccount | undefined;

          for (const item of accounts) {
            if (item.id === "work") {
              item.enabled = parsed.enabled ?? item.enabled;
              target = item;
            }
          }

          res.end(JSON.stringify({ account: target }));

          return;
        }

        if (
          req.method === "POST" &&
          url.pathname === "/api/integrations/github/accounts/personal/test"
        ) {
          res.end(JSON.stringify({ ok: true, account: "personal", login: "bdatdo0601" }));

          return;
        }

        if (req.method === "DELETE" && url.pathname === "/api/integrations/github/accounts/work") {
          const next: StoredAccount[] = [];

          for (const item of accounts) {
            if (item.id !== "work") {
              next.push(item);
            }
          }

          accounts = next;
          res.end(JSON.stringify({ deleted: true, id: "work" }));

          return;
        }

        if (req.method === "PUT" && url.pathname === "/api/integrations/gsuite/maps-key") {
          const parsed: { apiKey?: string } = JSON.parse(bodyText);
          const hasOverride = Boolean(parsed.apiKey && parsed.apiKey.trim().length > 0);

          res.end(
            JSON.stringify({
              ok: true,
              googleExtras: {
                mapsConfigured: true,
                mapsMcpUrl: "https://mapstools.googleapis.com/mcp",
                mapsKeySource: hasOverride ? "studio" : "env",
                mapsStudioOverride: hasOverride,
                flightsFound: true,
                flightsSource: "managed",
              },
            }),
          );

          return;
        }

        if (req.method === "POST" && url.pathname === "/api/integrations/gsuite/maps/test") {
          res.end(
            JSON.stringify({
              ok: true,
              keySource: "studio",
              toolCount: 6,
              tools: ["search_places"],
            }),
          );

          return;
        }

        if (req.method === "POST" && url.pathname === "/api/integrations/gsuite/flights/install") {
          res.end(
            JSON.stringify({
              ok: true,
              toolCount: 5,
              tools: ["search_flights"],
              googleExtras: {
                mapsConfigured: true,
                mapsKeySource: "studio",
                mapsStudioOverride: true,
                flightsFound: true,
                flightsSource: "managed",
              },
            }),
          );

          return;
        }

        res.statusCode = 404;
        res.end(JSON.stringify({ error: "not found" }));
      });
    });

    await new Promise<void>((resolve) => {
      server.listen(0, "127.0.0.1", () => {
        const info = z.object({ port: z.number().int().positive() }).parse(server.address());
        baseUrl = `http://127.0.0.1:${String(info.port)}`;
        resolve();
      });
    });
  });

  afterAll(async () => {
    await new Promise<void>((resolve, reject) => {
      server.close((err) => {
        if (err !== undefined) {
          reject(err);

          return;
        }

        resolve();
      });
    });
  });

  it("lists grouped providers, adds a second account, tests, toggles, and deletes", async () => {
    const initial = await getIntegrations(baseUrl);

    expect(initial.length).toBe(4);
    expect(initial[0]?.id).toBe("gsuite");
    expect(initial[0]?.googleExtras?.mapsConfigured).toBe(true);
    expect(initial[0]?.googleExtras?.flightsFound).toBe(true);
    expect(initial[1]?.mcpServer).toBe("big-boi-github");
    expect(initial[1]?.skillName).toBe("big-boi-github");
    expect(initial[2]?.id).toBe("imessage");
    expect(initial[2]?.hostSupported).toBe(false);
    expect(initial[2]?.imessageStatus?.os).toBe("linux");
    expect(initial[3]?.id).toBe("signal");
    expect(initial[3]?.signalStatus?.cliFound).toBe(true);

    const added = await upsertIntegrationAccount(
      "github",
      {
        id: "work",
        label: "Work GitHub",
        username: "dat-work",
        apiKey: "ghp_work",
      },
      baseUrl,
    );

    expect(added.id).toBe("work");
    expect(added.hasToken).toBe(true);

    const tested = await testIntegrationAccount("github", "personal", baseUrl);

    expect(tested.ok).toBe(true);
    expect(tested.login).toBe("bdatdo0601");

    const toggled = await patchIntegrationAccount("github", "work", { enabled: false }, baseUrl);

    expect(toggled.enabled).toBe(false);

    await deleteIntegrationAccount("github", "work", baseUrl);

    const after = await getIntegrations(baseUrl);

    expect(after[1]?.accounts.length).toBe(1);
    expect(buildGSuiteOAuthStartUrl("work", "Work Email")).toBe(
      "/api/integrations/gsuite/oauth/start?accountId=work&label=Work+Email",
    );
    expect(buildGitHubOAuthStartUrl("work", "Work GH")).toBe(
      "/api/integrations/github/oauth/start?accountId=work&label=Work+GH",
    );

    const ddStart = await startDoorDashCLISignIn({ accountId: "personal" }, baseUrl);

    expect(ddStart.authorizeUrl).toBe("https://identity.doordash.com/auth?state=test");

    const ddDone = await finishDoorDashCLISignIn(
      { accountId: "personal", callbackUrl: "http://127.0.0.1:9999/cb?code=1" },
      baseUrl,
    );

    expect(ddDone.hasToken).toBe(true);
    expect(ddDone.connected).toBe(true);

    const sigStart = await startSignalDeviceLink({ accountId: "personal" }, baseUrl);

    expect(sigStart.status).toBe("pending");
    expect(sigStart.qrDataUrl?.startsWith("data:image/png;base64,")).toBe(true);

    const sigStatus = await getSignalDeviceLinkStatus(sigStart.id, baseUrl);

    expect(sigStatus.status).toBe("linked");
    expect(sigStatus.linkedNumber).toBe("+14155550123");

    const sigCancelled = await cancelSignalDeviceLink(sigStart.id, baseUrl);

    expect(sigCancelled.status).toBe("cancelled");

    const mapsSaved = await setGSuiteMapsKey("studio-key-123", baseUrl);

    expect(mapsSaved.ok).toBe(true);
    expect(mapsSaved.googleExtras.mapsKeySource).toBe("studio");
    expect(mapsSaved.googleExtras.mapsStudioOverride).toBe(true);

    const mapsTested = await testGSuiteMaps(baseUrl);

    expect(mapsTested.ok).toBe(true);
    expect(mapsTested.toolCount).toBe(6);

    const fliInstalled = await installGSuiteFlightsRuntime(baseUrl);

    expect(fliInstalled.ok).toBe(true);
    expect(fliInstalled.googleExtras?.flightsSource).toBe("managed");
    expect(fliInstalled.toolCount).toBe(5);
  });
});
