import { execFile } from "node:child_process";
import * as crypto from "node:crypto";
import * as fs from "node:fs/promises";
import * as path from "node:path";
import { promisify } from "node:util";

const execFileAsync = promisify(execFile);

function readFlag(args, name) {
  const idx = args.indexOf(name);

  if (idx === -1 || idx + 1 >= args.length) {
    return undefined;
  }

  return args[idx + 1];
}

async function copyDirFiltered(srcDir, dstDir, excludeDirs) {
  await fs.mkdir(dstDir, { recursive: true });
  const entries = await fs.readdir(srcDir, { withFileTypes: true });

  for (const entry of entries) {
    if (excludeDirs.has(entry.name)) {
      continue;
    }

    const srcPath = path.join(srcDir, entry.name);
    const dstPath = path.join(dstDir, entry.name);

    if (entry.isDirectory()) {
      await copyDirFiltered(srcPath, dstPath, excludeDirs);
    } else if (entry.isFile()) {
      await fs.copyFile(srcPath, dstPath);
    }
  }
}

async function bundleWithEsbuild(repoRoot, entryFile, outFile) {
  const banner =
    'import { createRequire } from "node:module"; const require = createRequire(import.meta.url);';

  await execFileAsync("pnpm", [
    "--dir",
    path.join(repoRoot, "packages", "infra"),
    "exec",
    "esbuild",
    entryFile,
    "--bundle",
    "--platform=node",
    "--format=esm",
    "--target=node22",
    "--external:node:*",
    `--banner:js=${banner}`,
    `--outfile=${outFile}`,
  ]);
}

async function main() {
  const args = process.argv.slice(2);
  const version = readFlag(args, "--version") ?? "2.0.0";
  const repoRoot = path.resolve(path.dirname(new URL(import.meta.url).pathname), "..");
  const outRoot = path.join(repoRoot, "dist-release");
  const stageDir = path.join(outRoot, "stage");
  const runtimeDir = path.join(stageDir, "runtime");

  await fs.rm(outRoot, { recursive: true, force: true });
  await fs.mkdir(runtimeDir, { recursive: true });

  const manifestRaw = await fs.readFile(
    path.join(repoRoot, "fleet-plugin", "manifest.json"),
    "utf8",
  );

  const manifestObj = JSON.parse(manifestRaw);
  manifestObj.version = version;

  await fs.writeFile(
    path.join(stageDir, "manifest.json"),
    `${JSON.stringify(manifestObj, null, 2)}\n`,
    "utf8",
  );

  await copyDirFiltered(
    path.join(repoRoot, "fleet-plugin", "skills"),
    path.join(stageDir, "skills"),
    new Set(),
  );

  await fs.copyFile(
    path.join(repoRoot, "fleet-plugin", "litestream.yml.template"),
    path.join(runtimeDir, "litestream.yml.template"),
  );

  await bundleWithEsbuild(
    repoRoot,
    path.join(repoRoot, "packages", "daemon", "dist", "bin", "daemon.js"),
    path.join(runtimeDir, "daemon.mjs"),
  );

  await bundleWithEsbuild(
    repoRoot,
    path.join(repoRoot, "packages", "daemon", "dist", "bin", "cli.js"),
    path.join(runtimeDir, "cli.mjs"),
  );

  await copyDirFiltered(
    path.join(repoRoot, "packages", "studio", "dist"),
    path.join(runtimeDir, "studio-dist"),
    new Set(),
  );

  const webWs = path.join(runtimeDir, "web-workspace");
  await fs.mkdir(path.join(webWs, "packages"), { recursive: true });

  for (const rootFile of [
    "package.json",
    "pnpm-workspace.yaml",
    "pnpm-lock.yaml",
    "tsconfig.base.json",
  ]) {
    await fs.copyFile(path.join(repoRoot, rootFile), path.join(webWs, rootFile));
  }

  for (const stubPkg of ["daemon", "infra", "studio"]) {
    const dst = path.join(webWs, "packages", stubPkg);
    await fs.mkdir(dst, { recursive: true });

    await fs.writeFile(
      path.join(dst, "package.json"),
      JSON.stringify({ name: `@big-boi/${stubPkg}`, private: true, version: "2.0.0" }, null, 2),
      "utf8",
    );
  }

  const schemaDst = path.join(webWs, "packages", "schema");
  await fs.mkdir(schemaDst, { recursive: true });

  await fs.copyFile(
    path.join(repoRoot, "packages", "schema", "package.json"),
    path.join(schemaDst, "package.json"),
  );

  await copyDirFiltered(
    path.join(repoRoot, "packages", "schema", "dist"),
    path.join(schemaDst, "dist"),
    new Set(),
  );

  await copyDirFiltered(
    path.join(repoRoot, "packages", "web"),
    path.join(webWs, "packages", "web"),
    new Set(["node_modules", "dist", ".astro", "test"]),
  );

  const tarName = `big-boi-plugin-${version}.tar.gz`;
  const tarPath = path.join(outRoot, tarName);

  await execFileAsync("tar", ["-czf", tarPath, "-C", stageDir, "."]);

  const tarBytes = await fs.readFile(tarPath);
  const sha256 = crypto.createHash("sha256").update(tarBytes).digest("hex");

  await fs.writeFile(path.join(outRoot, "SHA256SUMS"), `${sha256}  ${tarName}\n`, "utf8");

  console.info(JSON.stringify({ tarName, tarPath, sha256, bytes: tarBytes.length }, null, 2));
}

await main();
