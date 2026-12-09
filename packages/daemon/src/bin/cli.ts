import * as fs from "node:fs/promises";
import * as path from "node:path";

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

async function run(): Promise<void> {
  const args = process.argv.slice(2);
  const command = args[0] ?? "help";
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
      "  migrate --db <path> --media-out <dir> [--resume <json>] [--docs <dir>] [--changelog <md>] [--bundle-out <dir>]",
      "  export-bundle --db <path> --out <dir>",
      "  tailor-resume --db <path> --jd <file> [--company <name>] [--role <title>] [--out-html <file>] [--out-pdf <file>]",
    ].join("\n"),
  );
}

void run();
