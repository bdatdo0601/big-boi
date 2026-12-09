import * as fs from "node:fs/promises";
import * as http from "node:http";
import * as os from "node:os";
import * as path from "node:path";
import type { PublicEvent } from "@big-boi/schema";
import { describe, expect, it } from "vitest";
import { z } from "zod";

import { exchangeAuthorizationCode } from "../src/auth/pocket-id.js";
import {
  applyLoadedEnvToProcess,
  createCliOpSecretRunner,
  loadRuntimeEnv,
  parseEnvFile,
} from "../src/config/env-loader.js";
import { createAppSyncHttpPublisher } from "../src/publish/aws-adapters.js";

async function startLocalCaptureServer(responseJson: string): Promise<{
  readonly baseUrl: string;
  readonly requests: {
    readonly url: string;
    readonly apiKey: string | null;
    readonly body: string;
  }[];
  readonly close: () => Promise<void>;
}> {
  const requests: {
    readonly url: string;
    readonly apiKey: string | null;
    readonly body: string;
  }[] = [];

  const server = http.createServer((req, res) => {
    const chunks: Buffer[] = [];

    req.on("data", (chunk: Buffer) => {
      chunks.push(chunk);
    });

    req.on("end", () => {
      const apiKeyHeader = z.string().safeParse(req.headers["x-api-key"]);

      requests.push({
        url: req.url ?? "",
        apiKey: apiKeyHeader.success ? apiKeyHeader.data : null,
        body: Buffer.concat(chunks).toString("utf8"),
      });

      res.statusCode = 200;
      res.setHeader("content-type", "application/json");
      res.end(responseJson);
    });
  });

  await new Promise<void>((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      resolve();
    });
  });

  const addr = z.object({ port: z.number() }).safeParse(server.address());
  const port = addr.success ? addr.data.port : 0;

  return {
    baseUrl: `http://127.0.0.1:${String(port)}`,
    requests,
    close: async () => {
      await new Promise<void>((resolve, reject) => {
        server.close((err) => {
          if (err !== undefined && err !== null) {
            reject(err);

            return;
          }

          resolve();
        });
      });
    },
  };
}

describe("1Password runtime env loader and integration helpers", () => {
  it("parses env files with comments, export prefixes, quotes, and equals signs", () => {
    const parsed = parseEnvFile(`
      # comment line
      PLAIN=hello
      export QUOTED_DOUBLE="value=with=equals"
      QUOTED_SINGLE='single-value'
      OP_SECRET=op://Fleet-Agent/Big-Boi-Prod/session_secret
    `);

    expect(parsed.get("PLAIN")).toBe("hello");
    expect(parsed.get("QUOTED_DOUBLE")).toBe("value=with=equals");
    expect(parsed.get("QUOTED_SINGLE")).toBe("single-value");
    expect(parsed.get("OP_SECRET")).toBe("op://Fleet-Agent/Big-Boi-Prod/session_secret");
  });

  it("resolves op:// refs using ~/.fleet/op-service-account.token via real CLI invocation, deduplicates reads, and skips missing optional refs", async () => {
    const tmpHome = await fs.mkdtemp(path.join(os.tmpdir(), "bigboi-env-"));
    await fs.mkdir(path.join(tmpHome, ".config", "big-boi"), { recursive: true });
    await fs.mkdir(path.join(tmpHome, ".fleet"), { recursive: true });
    await fs.writeFile(path.join(tmpHome, ".fleet", "op-service-account.token"), "ops_tok_123\n");

    const opCallsLog = path.join(tmpHome, "op-calls.log");
    const opShimPath = path.join(tmpHome, "op-shim.sh");

    await fs.writeFile(
      opShimPath,
      [
        "#!/usr/bin/env bash",
        'printf "%s|%s\\n" "$3" "${OP_SERVICE_ACCOUNT_TOKEN:-}" >> "$BIGBOI_TEST_OP_LOG"',
        'case "$3" in',
        '  "op://Fleet-Agent/Big-Boi-Prod/session_secret") printf "resolved-session-secret" ;;',
        '  "op://Fleet-Agent/Big-Boi-Prod/appsync_api_key") printf "resolved-appsync-key" ;;',
        '  *) echo "field not found" >&2; exit 1 ;;',
        "esac",
      ].join("\n"),
    );

    await fs.chmod(opShimPath, 0o755);

    const configPath = path.join(tmpHome, ".config", "big-boi", "config.env");

    await fs.writeFile(
      configPath,
      [
        "BIGBOI_SESSION_SECRET=op://Fleet-Agent/Big-Boi-Prod/session_secret",
        "DUP_SECRET=op://Fleet-Agent/Big-Boi-Prod/session_secret",
        "BIGBOI_APPSYNC_API_KEY=op-optional://Fleet-Agent/Big-Boi-Prod/appsync_api_key",
        "OPTIONAL_MISSING=op-optional://Fleet-Agent/Big-Boi-Prod/not_set",
        "BIGBOI_SITE_BUCKET=from-file-bucket",
      ].join("\n"),
    );

    process.env["BIGBOI_TEST_OP_LOG"] = opCallsLog;

    const loaded = await loadRuntimeEnv({
      configFilePath: configPath,
      homeDir: tmpHome,
      baseEnv: { BIGBOI_SITE_BUCKET: "override-bucket" },
      opRunner: createCliOpSecretRunner(opShimPath),
    });

    delete process.env["BIGBOI_TEST_OP_LOG"];

    expect(loaded.configFileLoaded).toBe(configPath);
    expect(loaded.opTokenSource).toBe("file");
    expect(loaded.values.get("BIGBOI_SESSION_SECRET")).toBe("resolved-session-secret");
    expect(loaded.values.get("DUP_SECRET")).toBe("resolved-session-secret");
    expect(loaded.values.get("BIGBOI_APPSYNC_API_KEY")).toBe("resolved-appsync-key");
    expect(loaded.values.has("OPTIONAL_MISSING")).toBe(false);
    expect(loaded.values.get("BIGBOI_SITE_BUCKET")).toBe("override-bucket");
    expect(loaded.skippedOptionalOpRefs).toEqual(["op://Fleet-Agent/Big-Boi-Prod/not_set"]);

    const loggedLines = (await fs.readFile(opCallsLog, "utf8")).trim().split("\n");
    expect(loggedLines).toHaveLength(3);
    expect(loggedLines[0]).toBe("op://Fleet-Agent/Big-Boi-Prod/session_secret|ops_tok_123");

    const procEnv: NodeJS.ProcessEnv = {
      BIGBOI_SESSION_SECRET: "op://Fleet-Agent/Big-Boi-Prod/session_secret",
    };

    applyLoadedEnvToProcess(loaded, procEnv);
    expect(procEnv["BIGBOI_SESSION_SECRET"]).toBe("resolved-session-secret");
  });

  it("throws an actionable error without leaking service account token on required op:// failure", async () => {
    const tmpHome = await fs.mkdtemp(path.join(os.tmpdir(), "bigboi-env-err-"));
    const configPath = path.join(tmpHome, "config.env");
    await fs.writeFile(configPath, "BIGBOI_SESSION_SECRET=op://Fleet-Agent/Missing/secret\n");

    const opFailShimPath = path.join(tmpHome, "op-fail.sh");
    await fs.writeFile(
      opFailShimPath,
      '#!/usr/bin/env bash\necho "unauthorized with token $OP_SERVICE_ACCOUNT_TOKEN" >&2\nexit 1\n',
    );
    await fs.chmod(opFailShimPath, 0o755);

    let thrownMessage = "";

    try {
      await loadRuntimeEnv({
        configFilePath: configPath,
        homeDir: tmpHome,
        baseEnv: { OP_SERVICE_ACCOUNT_TOKEN: "super-secret-sa-token" },
        opRunner: createCliOpSecretRunner(opFailShimPath),
      });
    } catch (error) {
      thrownMessage = error instanceof Error ? error.message : String(error);
    }

    expect(thrownMessage).toContain(
      "Failed to resolve 1Password ref op://Fleet-Agent/Missing/secret",
    );
    expect(thrownMessage).not.toContain("super-secret-sa-token");
  });

  it("sends client_secret during Pocket ID token exchange only when configured", async () => {
    const capture = await startLocalCaptureServer(JSON.stringify({ id_token: "id-tok-123" }));

    try {
      await exchangeAuthorizationCode(
        {
          issuerUrl: capture.baseUrl,
          clientId: "big-boi-studio",
          redirectUri: "https://bigboi.fleet.datbdo.com/auth/callback",
          sessionSecret: "sec",
          devBypassAuth: false,
        },
        "code-1",
        "verifier-1",
      );

      await exchangeAuthorizationCode(
        {
          issuerUrl: capture.baseUrl,
          clientId: "big-boi-studio",
          clientSecret: "confidential-secret",
          redirectUri: "https://bigboi.fleet.datbdo.com/auth/callback",
          sessionSecret: "sec",
          devBypassAuth: false,
        },
        "code-2",
        "verifier-2",
      );

      expect(capture.requests[0]?.body).not.toContain("client_secret=");
      expect(capture.requests[1]?.body).toContain("client_secret=confidential-secret");
    } finally {
      await capture.close();
    }
  });

  it("publishes AppSync events via HTTP POST with x-api-key", async () => {
    const capture = await startLocalCaptureServer(
      JSON.stringify({ successful: [{ identifier: "1" }] }),
    );

    try {
      const publisher = createAppSyncHttpPublisher(capture.baseUrl, "da2-key");

      const sampleEvent: PublicEvent = {
        id: "evt-1",
        type: "post.published",
        title: "Published Hello World",
        timestamp: "2026-12-09T12:00:00Z",
      };

      await publisher.publish("/public/events", {
        kind: "public.event",
        event: sampleEvent,
      });

      expect(capture.requests).toHaveLength(1);
      expect(capture.requests[0]?.url).toBe("/event");
      expect(capture.requests[0]?.apiKey).toBe("da2-key");
      expect(capture.requests[0]?.body).toContain("/public/events");
      expect(capture.requests[0]?.body).toContain("Published Hello World");
    } finally {
      await capture.close();
    }
  });
});
