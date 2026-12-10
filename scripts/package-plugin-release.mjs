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

async function copyDirFiltered(srcDir, dstDir, excludeFiles) {
  await fs.mkdir(dstDir, { recursive: true });
  const entries = await fs.readdir(srcDir, { withFileTypes: true });

  for (const entry of entries) {
    if (excludeFiles.has(entry.name)) {
      continue;
    }

    const srcPath = path.join(srcDir, entry.name);
    const dstPath = path.join(dstDir, entry.name);

    if (entry.isDirectory()) {
      await copyDirFiltered(srcPath, dstPath, excludeFiles);
    } else if (entry.isFile()) {
      await fs.copyFile(srcPath, dstPath);
    }
  }
}

async function runCmd(cmd, args, cwd, extraEnv) {
  await execFileAsync(cmd, args, {
    cwd,
    env: { ...process.env, ...extraEnv },
    maxBuffer: 32 * 1024 * 1024,
  });
}

async function main() {
  const args = process.argv.slice(2);
  const version = readFlag(args, "--version") ?? "2.0.0";
  const goos = readFlag(args, "--goos") ?? "darwin";
  const goarch = readFlag(args, "--goarch") ?? "arm64";
  const repoRoot = path.resolve(path.dirname(new URL(import.meta.url).pathname), "..");
  const outRoot = path.join(repoRoot, "dist-release");
  const stageDir = path.join(outRoot, "stage");
  const runtimeDir = path.join(stageDir, "runtime");

  await fs.rm(outRoot, { recursive: true, force: true });
  await fs.mkdir(runtimeDir, { recursive: true });

  // 1. Build Studio SPA and copy into internal/server/studiodist/ for //go:embed.
  await runCmd("pnpm", ["--filter", "@big-boi/studio", "build"], repoRoot);
  const studioEmbedDir = path.join(repoRoot, "internal", "server", "studiodist");
  await fs.rm(studioEmbedDir, { recursive: true, force: true });
  await copyDirFiltered(
    path.join(repoRoot, "packages", "studio", "dist"),
    studioEmbedDir,
    new Set(),
  );
  await fs.writeFile(path.join(studioEmbedDir, ".gitkeep"), "", "utf8");

  // 2. Build esbuild web-islands bundle + Tailwind site CSS + templ Go files.
  await fs.mkdir(path.join(repoRoot, "internal", "render", "assets"), { recursive: true });
  await runCmd("pnpm", ["--filter", "@big-boi/islands", "build"], repoRoot);
  await runCmd(
    "pnpm",
    [
      "--filter",
      "@big-boi/islands",
      "exec",
      "tailwindcss",
      "-i",
      "../internal/render/styles/site.css",
      "-o",
      "../internal/render/assets/site.css",
      "--minify",
    ],
    repoRoot,
  );
  await runCmd("go", ["tool", "templ", "generate"], repoRoot);

  // 3. Cross-compile single Go binary (zero Node runtime required on lighthouse).
  const binaryOut = path.join(runtimeDir, "big-boi");
  await runCmd(
    "go",
    ["build", "-trimpath", "-ldflags=-s -w", "-o", binaryOut, "./cmd/big-boi"],
    repoRoot,
    {
      CGO_ENABLED: "0",
      GOOS: goos,
      GOARCH: goarch,
    },
  );
  await fs.chmod(binaryOut, 0o755);

  // 4. Stamp manifest.json and copy schemas + skills into release stage.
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
    path.join(repoRoot, "fleet-plugin", "schemas"),
    path.join(stageDir, "schemas"),
    new Set(["embed.go"]),
  );

  await copyDirFiltered(
    path.join(repoRoot, "fleet-plugin", "skills"),
    path.join(stageDir, "skills"),
    new Set(),
  );

  const tarName = `big-boi-plugin-${version}.tar.gz`;
  const tarPath = path.join(outRoot, tarName);
  await runCmd("tar", ["-czf", tarPath, "-C", stageDir, "."], repoRoot);

  const tarBytes = await fs.readFile(tarPath);
  const sha256 = crypto.createHash("sha256").update(tarBytes).digest("hex");
  await fs.writeFile(path.join(outRoot, "SHA256SUMS"), `${sha256}  ${tarName}\n`, "utf8");

  console.info(
    JSON.stringify({ tarName, tarPath, sha256, bytes: tarBytes.length, goos, goarch }, null, 2),
  );
}

await main();
