import { execFile } from "node:child_process";
import * as crypto from "node:crypto";
import * as fs from "node:fs/promises";
import * as path from "node:path";
import { promisify } from "node:util";

const execFileAsync = promisify(execFile);

const MAX_RUNTIME_BYTES = 128 * 1024 * 1024;
const TYPST_VERSION = "0.15.1";

const TYPST_TARGETS = {
  "darwin/arm64": {
    triple: "aarch64-apple-darwin",
    sha256: "48f62ed034aa3a7978309579ac6ca00045e2ef0da73114e8af27cfd8e74dc05a",
  },
  "darwin/amd64": {
    triple: "x86_64-apple-darwin",
    sha256: "7f9fdd9584866245de9a79e0add8f9236fae6f40a8a45e2c4771ccc14db4e0fa",
  },
  "linux/arm64": {
    triple: "aarch64-unknown-linux-musl",
    sha256: "5aa8d74a3d906e60ea12a66ac2f37f8eef1b14cbad7182a745e393a10c23dcee",
  },
  "linux/amd64": {
    triple: "x86_64-unknown-linux-musl",
    sha256: "a6d077d0a95eed5a2eba715b2dae06be954f624ccbf85758a03f389ded33118c",
  },
};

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

async function loadTypstArchive(archiveName, url, expectedSha256) {
  const cacheDir = process.env.TYPST_CACHE_DIR?.trim();
  const cachedFileName = `v${TYPST_VERSION}-${archiveName}`;

  if (cacheDir) {
    await fs.mkdir(cacheDir, { recursive: true });
    const entries = await fs.readdir(cacheDir);

    if (entries.includes(cachedFileName)) {
      const cachedPath = path.join(cacheDir, cachedFileName);
      const cachedBytes = await fs.readFile(cachedPath);
      const cachedSha = crypto.createHash("sha256").update(cachedBytes).digest("hex");

      if (cachedSha === expectedSha256) {
        return cachedBytes;
      }
    }
  }

  const res = await fetch(url);

  if (!res.ok) {
    throw new Error(`Failed to fetch ${url}: HTTP ${res.status}`);
  }

  const archiveBytes = Buffer.from(await res.arrayBuffer());
  const actualSha = crypto.createHash("sha256").update(archiveBytes).digest("hex");

  if (actualSha !== expectedSha256) {
    throw new Error(
      `SHA-256 mismatch for ${archiveName}: got ${actualSha}, expected ${expectedSha256}`,
    );
  }

  if (cacheDir) {
    await fs.writeFile(path.join(cacheDir, cachedFileName), archiveBytes);
  }

  return archiveBytes;
}

async function bundleTypstBinary(goos, goarch, outRoot, runtimeDir, repoRoot) {
  const key = `${goos}/${goarch}`;
  const spec = TYPST_TARGETS[key];

  if (!spec) {
    throw new Error(`Unsupported Typst release target: ${key}`);
  }

  const archiveName = `typst-${spec.triple}.tar.xz`;
  const url = `https://github.com/typst/typst/releases/download/v${TYPST_VERSION}/${archiveName}`;
  const archiveBytes = await loadTypstArchive(archiveName, url, spec.sha256);

  const workDir = path.join(outRoot, "typst-tmp");
  await fs.rm(workDir, { recursive: true, force: true });
  await fs.mkdir(workDir, { recursive: true });

  const archivePath = path.join(workDir, archiveName);
  await fs.writeFile(archivePath, archiveBytes);

  const memberPath = `typst-${spec.triple}/typst`;
  await runCmd("tar", ["-xJf", archivePath, "-C", workDir, memberPath], repoRoot);

  const typstOut = path.join(runtimeDir, "typst");
  await fs.copyFile(path.join(workDir, memberPath), typstOut);
  await fs.chmod(typstOut, 0o755);
  await fs.rm(workDir, { recursive: true, force: true });
}

async function sumDirBytes(dir) {
  const entries = await fs.readdir(dir, { withFileTypes: true });
  let total = 0;

  for (const entry of entries) {
    const fullPath = path.join(dir, entry.name);

    if (entry.isDirectory()) {
      total += await sumDirBytes(fullPath);
    } else if (entry.isFile()) {
      const stat = await fs.stat(fullPath);
      total += stat.size;
    }
  }

  return total;
}

async function generateEmbeddedAssets(repoRoot) {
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
  await runCmd(
    "go",
    ["run", "./cmd/gen-changelog", "--out", "internal/render/data/changelogs.json"],
    repoRoot,
  );
  await runCmd("go", ["tool", "templ", "generate"], repoRoot);
}

async function verifyGeneratedAssets(repoRoot) {
  const requiredPaths = [
    path.join(repoRoot, "internal", "server", "studiodist", "index.html"),
    path.join(repoRoot, "internal", "render", "assets", "app.js"),
    path.join(repoRoot, "internal", "render", "assets", "site.css"),
    path.join(repoRoot, "internal", "render", "data", "changelogs.json"),
  ];

  for (const requiredPath of requiredPaths) {
    await fs.access(requiredPath);
  }
}

async function buildTargetPackage({
  goos,
  goarch,
  version,
  repoRoot,
  outRoot,
  includeTargetSuffix,
}) {
  const stageDir = path.join(outRoot, `stage-${goos}-${goarch}`);
  const runtimeDir = path.join(stageDir, "runtime");

  await fs.rm(stageDir, { recursive: true, force: true });
  await fs.mkdir(runtimeDir, { recursive: true });

  // 3. Cross-compile single Go binary (zero Node runtime required on lighthouse).
  const sanitizedVersion = version.trim().replace(/\s+/g, "-");
  const ldflags = `-s -w -X github.com/bdatdo0601/big-boi/internal/render.BuildVersion=${sanitizedVersion}`;
  const binaryOut = path.join(runtimeDir, "big-boi");
  await runCmd(
    "go",
    ["build", "-trimpath", `-ldflags=${ldflags}`, "-o", binaryOut, "./cmd/big-boi"],
    repoRoot,
    {
      CGO_ENABLED: "0",
      GOOS: goos,
      GOARCH: goarch,
    },
  );
  await fs.chmod(binaryOut, 0o755);

  await bundleTypstBinary(goos, goarch, outRoot, runtimeDir, repoRoot);
  const runtimeBytes = await sumDirBytes(runtimeDir);

  if (runtimeBytes > MAX_RUNTIME_BYTES) {
    throw new Error(
      `Bundled runtime/ size ${runtimeBytes} exceeds ${MAX_RUNTIME_BYTES} byte limit for ${goos}/${goarch}`,
    );
  }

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

  const tarName = includeTargetSuffix
    ? `big-boi-plugin-${version}-${goos}-${goarch}.tar.gz`
    : `big-boi-plugin-${version}.tar.gz`;

  const tarPath = path.join(outRoot, tarName);
  await runCmd("tar", ["-czf", tarPath, "-C", stageDir, "."], repoRoot);

  const tarBytes = await fs.readFile(tarPath);
  const sha256 = crypto.createHash("sha256").update(tarBytes).digest("hex");
  await fs.rm(stageDir, { recursive: true, force: true });

  return { tarName, tarPath, sha256, bytes: tarBytes.length, runtimeBytes, goos, goarch };
}

async function main() {
  const args = process.argv.slice(2);
  const version = readFlag(args, "--version") ?? "2.0.0";
  const allTargets = args.includes("--all-targets");
  const goosFlag = readFlag(args, "--goos") ?? "darwin";
  const goarchFlag = readFlag(args, "--goarch") ?? "arm64";
  const skipGenerate = args.includes("--skip-generate");
  const repoRoot = path.resolve(path.dirname(new URL(import.meta.url).pathname), "..");
  const outRoot = path.join(repoRoot, "dist-release");

  await fs.rm(outRoot, { recursive: true, force: true });
  await fs.mkdir(outRoot, { recursive: true });

  if (skipGenerate) {
    await verifyGeneratedAssets(repoRoot);
  } else {
    await generateEmbeddedAssets(repoRoot);
  }

  const targets = allTargets
    ? Object.keys(TYPST_TARGETS).map((key) => {
        const [goos, goarch] = key.split("/");

        return { goos, goarch };
      })
    : [{ goos: goosFlag, goarch: goarchFlag }];

  const results = [];

  for (const target of targets) {
    const res = await buildTargetPackage({
      goos: target.goos,
      goarch: target.goarch,
      version,
      repoRoot,
      outRoot,
      includeTargetSuffix: allTargets,
    });

    results.push(res);
  }

  const checksumLines = results.map((res) => `${res.sha256}  ${res.tarName}`).join("\n");
  await fs.writeFile(path.join(outRoot, "SHA256SUMS"), `${checksumLines}\n`, "utf8");

  console.info(JSON.stringify(allTargets ? { targets: results } : results[0], null, 2));
}

await main();
