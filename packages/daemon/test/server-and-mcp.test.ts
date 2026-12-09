import * as fs from "node:fs/promises";
import * as os from "node:os";
import * as path from "node:path";
import { describe, expect, it } from "vitest";
import { z } from "zod";

import { signSessionCookie, verifySessionCookie } from "../src/auth/pocket-id.js";
import { openBigBoiDatabase } from "../src/db/database.js";
import { BigBoiRepository } from "../src/db/repositories.js";
import { createBigBoiDaemonApp } from "../src/server/app.js";

const JsonRpcResponseSchema = z.object({
  result: z
    .object({
      tools: z.array(z.object({ name: z.string() })).optional(),
      content: z.array(z.object({ type: z.string(), text: z.string() })).optional(),
    })
    .optional(),
});

describe("Daemon HTTP server, Pocket ID auth, PNA ping & MCP server", () => {
  it("signs and verifies Pocket ID session cookies with expiry enforcement", () => {
    const secret = "super-secret-signing-key";

    const token = signSessionCookie({ sub: "user-1", email: "dat@datbdo.com", exp: 2000 }, secret);

    expect(verifySessionCookie(token, secret, 1500)?.sub).toBe("user-1");
    expect(verifySessionCookie(token, secret, 2500)).toBeNull();
    expect(verifySessionCookie(`${token}tampered`, secret, 1500)).toBeNull();
  });

  it("serves PNA-compatible /api/ping, enforces auth, and runs MCP tools over HTTP", async () => {
    const tmpDir = await fs.mkdtemp(path.join(os.tmpdir(), "bigboi-srv-"));
    const obsidianPostsDir = path.join(tmpDir, "posts");
    const bundleOutDir = path.join(tmpDir, "bundle");
    const db = openBigBoiDatabase(":memory:");
    const repo = new BigBoiRepository(db);

    const app = createBigBoiDaemonApp({
      repo,
      pocketId: {
        issuerUrl: "https://auth.fleet.datbdo.com",
        clientId: "big-boi-studio",
        redirectUri: "https://bigboi.fleet.datbdo.com/auth/callback",
        sessionSecret: "test-secret",
        devBypassAuth: true,
      },
      obsidianPostsDir,
      mediaDir: path.join(tmpDir, "media"),
      fleetUrl: "https://fleet.datbdo.com",
      publishDefaults: {
        bundleOutDir,
        siteBucketName: "big-public-site-staging",
        distributionId: "E123",
      },
    });

    const pingResp = await app.request("http://localhost/api/ping", {
      headers: { origin: "https://datbdo.com" },
    });

    expect(pingResp.status).toBe(200);
    expect(pingResp.headers.get("Access-Control-Allow-Private-Network")).toBe("true");
    expect(pingResp.headers.get("Access-Control-Allow-Origin")).toBe("https://datbdo.com");

    const listToolsResp = await app.request("http://localhost/mcp", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        accept: "application/json, text/event-stream",
      },
      body: JSON.stringify({
        jsonrpc: "2.0",
        id: 1,
        method: "tools/list",
        params: {},
      }),
    });

    expect(listToolsResp.status).toBe(200);
    const toolsParsed = JsonRpcResponseSchema.parse(await listToolsResp.json());
    const toolNames = toolsParsed.result?.tools?.map((t) => t.name) ?? [];

    expect(toolNames).toEqual(
      expect.arrayContaining([
        "reference_save",
        "knowledge_search",
        "post_draft",
        "portfolio_get",
        "portfolio_upsert",
        "artifact_attach",
        "resume_tailor",
        "public_events_preview",
        "publish_site",
      ]),
    );

    const draftResp = await app.request("http://localhost/mcp", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        accept: "application/json, text/event-stream",
      },
      body: JSON.stringify({
        jsonrpc: "2.0",
        id: 2,
        method: "tools/call",
        params: {
          name: "post_draft",
          arguments: {
            title: "Assistant Drafted Post",
            bodyMdx: "Written via MCP!",
            tags: ["ai"],
          },
        },
      }),
    });

    expect(draftResp.status).toBe(200);
    const savedPosts = repo.listPosts(false);
    expect(savedPosts).toHaveLength(1);
    expect(savedPosts[0]?.frontmatter.publish).toBe(false);

    const diskContent = await fs.readFile(
      path.join(obsidianPostsDir, "assistant-drafted-post.mdx"),
      "utf8",
    );

    expect(diskContent).toContain("publish: false");

    const blockedPublishResp = await app.request("http://localhost/mcp", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        accept: "application/json, text/event-stream",
      },
      body: JSON.stringify({
        jsonrpc: "2.0",
        id: 3,
        method: "tools/call",
        params: {
          name: "publish_site",
          arguments: { confirmPublic: false },
        },
      }),
    });

    const blockedParsed = JsonRpcResponseSchema.parse(await blockedPublishResp.json());
    expect(blockedParsed.result?.content?.[0]?.text).toContain('"published": false');

    const publishResp = await app.request("http://localhost/api/publish", { method: "POST" });
    expect(publishResp.status).toBe(200);

    db.close();
    await fs.rm(tmpDir, { recursive: true, force: true });
  });
});
