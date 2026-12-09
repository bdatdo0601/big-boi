import * as fs from "node:fs/promises";
import * as os from "node:os";
import * as path from "node:path";

import { applyLoadedEnvToProcess, loadRuntimeEnv } from "../config/env-loader.js";
import { openBigBoiDatabase } from "../db/database.js";
import { BigBoiRepository } from "../db/repositories.js";
import { runLegacyImport } from "../migration/legacy-import.js";
import { exportPublicBundle } from "../publish/publisher.js";
import { tailorResumeForJd } from "../resume/tailor.js";
import { createCliTypstRunner, renderResumeHtml } from "../resume/typst.js";

function readFlag(args: readonly string[], flag: string): string | undefined {
  const idx = args.indexOf(flag);

  if (idx === -1 || idx + 1 >= args.length) {
    return undefined;
  }

  return args[idx + 1];
}

async function fileExists(targetPath: string): Promise<boolean> {
  try {
    await fs.access(targetPath);

    return true;
  } catch (error) {
    const reason = error instanceof Error ? error.message : String(error);

    if (!reason.includes("ENOENT")) {
      console.debug(`Path check failed for ${targetPath}: ${reason}`);
    }

    return false;
  }
}

async function checkHttpOk(
  url: string,
  timeoutMs: number,
): Promise<{ readonly ok: boolean; readonly note: string }> {
  const controller = new AbortController();

  const timer = setTimeout(() => {
    controller.abort();
  }, timeoutMs);

  try {
    const response = await fetch(url, { signal: controller.signal });

    return {
      ok: response.ok,
      note: `HTTP ${String(response.status)}`,
    };
  } catch (error) {
    const reason = error instanceof Error ? error.message : String(error);

    return {
      ok: false,
      note: reason,
    };
  } finally {
    clearTimeout(timer);
  }
}

async function runDoctor(args: readonly string[]): Promise<void> {
  const homeDir = process.env["HOME"] ?? os.homedir();
  const configFlag = readFlag(args, "--config");
  const loaded = await loadRuntimeEnv({ configFilePath: configFlag, homeDir });
  applyLoadedEnvToProcess(loaded);

  const dataDir =
    loaded.values.get("BIGBOI_DATA_DIR") ?? path.join(homeDir, ".local", "share", "big-boi");

  const resolvedDbPath =
    readFlag(args, "--db") ??
    loaded.values.get("BIGBOI_DB_PATH") ??
    path.join(dataDir, "bigboi.db");

  const siteBucket =
    loaded.values.get("BIGBOI_SITE_BUCKET") ??
    loaded.values.get("BIGBOI_PUBLIC_BUCKET") ??
    "UNCONFIGURED";

  const distributionId = loaded.values.get("BIGBOI_DISTRIBUTION_ID") ?? "UNCONFIGURED";
  const queueUrl = loaded.values.get("BIGBOI_INGEST_QUEUE_URL") ?? "UNCONFIGURED";
  const pocketIssuer = loaded.values.get("POCKET_ID_ISSUER") ?? "https://auth.fleet.datbdo.com";
  const port = loaded.values.get("BIGBOI_PORT") ?? "7810";

  const hasAwsCreds =
    (loaded.values.get("AWS_ACCESS_KEY_ID")?.length ?? 0) > 0 ||
    (loaded.values.get("AWS_PROFILE")?.length ?? 0) > 0 ||
    (await fileExists(path.join(homeDir, ".aws", "credentials")));

  const hasDb = await fileExists(resolvedDbPath);

  const oidcCheck = await checkHttpOk(
    `${pocketIssuer.replace(/\/+$/, "")}/.well-known/openid-configuration`,
    3000,
  );

  const daemonCheck = await checkHttpOk(`http://127.0.0.1:${port}/healthz`, 2000);

  const lines: string[] = [
    loaded.configFileLoaded !== null
      ? `[ok] config: ${loaded.configFileLoaded}`
      : "[warn] config: no ~/.config/big-boi/config.env found",
    `[${loaded.opTokenSource === "none" ? "warn" : "ok"}] 1password token source: ${loaded.opTokenSource} (resolved=${String(loaded.resolvedOpRefs.length)}, optional_skipped=${String(loaded.skippedOptionalOpRefs.length)})`,
    `[${siteBucket !== "UNCONFIGURED" && distributionId !== "UNCONFIGURED" ? "ok" : "warn"}] public stack: bucket=${siteBucket}, distribution=${distributionId}`,
    `[${queueUrl !== "UNCONFIGURED" ? "ok" : "warn"}] ingest queue: ${queueUrl}`,
    `[${hasAwsCreds ? "ok" : "warn"}] aws credentials: ${hasAwsCreds ? "present" : "missing (set via 1Password or AWS_PROFILE)"}`,
    `[${hasDb ? "ok" : "warn"}] sqlite db: ${resolvedDbPath} (${hasDb ? "exists" : "not initialized yet"})`,
    `[${oidcCheck.ok ? "ok" : "warn"}] pocket-id oidc (${pocketIssuer}): ${oidcCheck.note}`,
    `[${daemonCheck.ok ? "ok" : "warn"}] local daemon (127.0.0.1:${port}): ${daemonCheck.note}`,
  ];

  console.info(lines.join("\n"));
}

async function run(): Promise<void> {
  const args = process.argv.slice(2);
  const command = args[0] ?? "help";

  if (command === "doctor") {
    await runDoctor(args);

    return;
  }

  const dbPath = readFlag(args, "--db") ?? "./bigboi.db";

  if (command === "migrate") {
    const mediaOutDir = readFlag(args, "--media-out") ?? "./migrated-media";
    const bundleOutDir = readFlag(args, "--bundle-out");
    await fs.mkdir(path.dirname(path.resolve(dbPath)), { recursive: true });
    const db = openBigBoiDatabase(dbPath);
    const repo = new BigBoiRepository(db);

    const summary = await runLegacyImport({
      repo,
      mediaOutDir,
      resumeJsonPath: readFlag(args, "--resume"),
      docsDir: readFlag(args, "--docs"),
      postsCsvPath: readFlag(args, "--posts-csv"),
      publicRefsCsvPath: readFlag(args, "--public-refs-csv"),
      privateRefsCsvPath: readFlag(args, "--private-refs-csv"),
      publicEventsCsvPath: readFlag(args, "--public-events-csv"),
      changelogPath: readFlag(args, "--changelog"),
    });

    if (bundleOutDir !== undefined) {
      await exportPublicBundle(repo, bundleOutDir, summary.changelogs);
    }

    db.close();
    console.info(
      JSON.stringify({ ...summary, changelogsCount: summary.changelogs.length }, null, 2),
    );

    return;
  }

  if (command === "export-bundle") {
    const outDir = readFlag(args, "--out") ?? "./public-bundle";
    const db = openBigBoiDatabase(dbPath);
    const repo = new BigBoiRepository(db);
    const result = await exportPublicBundle(repo, outDir);
    db.close();
    console.info(JSON.stringify(result, null, 2));

    return;
  }

  if (command === "tailor-resume") {
    const jdPath = readFlag(args, "--jd");
    const outHtml = readFlag(args, "--out-html") ?? "./tailored-resume.html";
    const outPdf = readFlag(args, "--out-pdf");

    if (jdPath === undefined) {
      throw new Error("--jd <path> is required");
    }

    const db = openBigBoiDatabase(dbPath);
    const repo = new BigBoiRepository(db);
    const entry = repo.getPortfolio();

    if (entry === null) {
      throw new Error(`No master portfolio found in ${dbPath}`);
    }

    const jdText = await fs.readFile(jdPath, "utf8");

    const tailored = await tailorResumeForJd({
      master: entry.portfolio,
      jdText,
      company: readFlag(args, "--company"),
      roleTitle: readFlag(args, "--role"),
      typstRunner: outPdf !== undefined ? createCliTypstRunner() : undefined,
    });

    await fs.mkdir(path.dirname(path.resolve(outHtml)), { recursive: true });
    await fs.writeFile(outHtml, renderResumeHtml(tailored.version.resume), "utf8");

    if (outPdf !== undefined && tailored.pdfBytes !== undefined) {
      await fs.writeFile(outPdf, tailored.pdfBytes);
    }

    db.close();
    console.info(JSON.stringify({ id: tailored.version.id, slug: tailored.version.slug }, null, 2));

    return;
  }

  console.info(
    [
      "big-boi CLI",
      "Commands:",
      "  doctor [--config <file>] [--db <path>]",
      "  migrate --db <path> --media-out <dir> [--resume <json>] [--docs <dir>] [--changelog <md>] [--bundle-out <dir>]",
      "  export-bundle --db <path> --out <dir>",
      "  tailor-resume --db <path> --jd <file> [--company <name>] [--role <title>] [--out-html <file>] [--out-pdf <file>]",
    ].join("\n"),
  );
}

async function mainEntry(): Promise<void> {
  try {
    await run();
  } catch (error) {
    console.error(error instanceof Error ? error.message : String(error));
    process.exitCode = 1;
  }
}

void mainEntry();
