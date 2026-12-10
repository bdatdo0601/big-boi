#!/usr/bin/env node

import {
  copyFileSync,
  existsSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  writeFileSync,
} from "node:fs";
import path from "node:path";
import process from "node:process";

function decodeMetaText(raw) {
  if (!raw) {
    return "";
  }

  try {
    return Buffer.from(String(raw), "latin1").toString("utf8");
  } catch {
    return String(raw);
  }
}

function findJsonFiles(rootDir) {
  const candidates = [
    path.join(rootDir, "your_instagram_activity", "media"),
    path.join(rootDir, "your_instagram_activity", "content"),
    path.join(rootDir, "content"),
    rootDir,
  ];

  const matched = [];
  const seen = new Set();

  for (const dir of candidates) {
    if (!existsSync(dir)) {
      continue;
    }

    for (const entry of readdirSync(dir)) {
      if (/^(posts(_\d+)?|reels)\.json$/.test(entry)) {
        const full = path.join(dir, entry);

        if (!seen.has(full)) {
          seen.add(full);
          matched.push(full);
        }
      }
    }
  }

  return matched;
}

function parseArgs(argv) {
  let inputDir = "";
  let outputDir = "./ig-export-bundle";
  let handle = "datbdo";
  let published = true;

  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    const next = argv[i + 1];

    if ((arg === "--input" || arg === "-i") && next) {
      inputDir = next;
      i += 1;
    } else if ((arg === "--output" || arg === "-o") && next) {
      outputDir = next;
      i += 1;
    } else if (arg === "--handle" && next) {
      handle = next;
      i += 1;
    } else if (arg === "--draft") {
      published = false;
    } else if (!arg.startsWith("-") && !inputDir) {
      inputDir = arg;
    }
  }

  return { inputDir, outputDir, handle, published };
}

function detectMediaType(filePath) {
  const ext = path.extname(filePath).toLowerCase();

  if (ext === ".mp4" || ext === ".mov" || ext === ".webm") {
    return "video";
  }

  return "image";
}

function extractEntries(parsedJson) {
  if (Array.isArray(parsedJson)) {
    return parsedJson;
  }

  if (parsedJson && Array.isArray(parsedJson.ig_reels_media)) {
    return parsedJson.ig_reels_media;
  }

  return [];
}

function main() {
  const args = parseArgs(process.argv.slice(2));

  if (!args.inputDir) {
    console.error(
      "Usage: node scripts/export-instagram.mjs --input <instagram-download-dir> [--output ./ig-export-bundle] [--handle <username>] [--draft]",
    );
    process.exit(1);
  }

  const inputRoot = path.resolve(args.inputDir);
  const outputRoot = path.resolve(args.outputDir);
  const outMediaDir = path.join(outputRoot, "media");

  mkdirSync(outMediaDir, { recursive: true });

  const jsonFiles = findJsonFiles(inputRoot);
  const exportedPosts = [];
  let copiedFiles = 0;

  for (const jsonPath of jsonFiles) {
    const rawText = readFileSync(jsonPath, "utf8");
    const entries = extractEntries(JSON.parse(rawText));

    for (const entry of entries) {
      if (!entry) {
        continue;
      }

      const mediaList = Array.isArray(entry.media) ? entry.media : [];
      const firstMedia = mediaList[0] ?? {};
      const rawTitle = decodeMetaText(entry.title || firstMedia.title || "");
      const unixTs = Number(entry.creation_timestamp || firstMedia.creation_timestamp || 0);
      const isoDate = unixTs > 0 ? new Date(unixTs * 1000).toISOString() : new Date().toISOString();
      const postId = `ig-${String(unixTs || exportedPosts.length + 1)}-${String(exportedPosts.length + 1)}`;
      const mediaFiles = [];

      for (const media of mediaList) {
        if (!media?.uri) {
          continue;
        }

        const relUri = String(media.uri).replace(/^\/+/, "");
        const srcMediaPath = path.join(inputRoot, relUri);

        if (!existsSync(srcMediaPath)) {
          continue;
        }

        const destName = `${postId}-${path.basename(srcMediaPath)}`;
        const destMediaPath = path.join(outMediaDir, destName);

        copyFileSync(srcMediaPath, destMediaPath);
        copiedFiles += 1;

        mediaFiles.push({
          relativePath: path.posix.join("media", destName),
          kind: detectMediaType(srcMediaPath),
          title: decodeMetaText(media.title || rawTitle),
        });
      }

      if (mediaFiles.length === 0 && rawTitle.length === 0) {
        continue;
      }

      const titleLine =
        rawTitle.split("\n")[0]?.trim() || `Instagram Post (${isoDate.slice(0, 10)})`;

      exportedPosts.push({
        id: postId,
        handle: args.handle,
        title: titleLine.slice(0, 100),
        caption: rawTitle,
        timestamp: isoDate,
        published: args.published,
        embedStatus: "deactivated",
        externalUrl: "",
        mediaFiles,
      });
    }
  }

  const manifest = {
    generatedAt: new Date().toISOString(),
    handle: args.handle,
    posts: exportedPosts,
  };

  writeFileSync(
    path.join(outputRoot, "manifest.json"),
    `${JSON.stringify(manifest, null, 2)}\n`,
    "utf8",
  );
  console.log(
    `Exported ${String(exportedPosts.length)} Instagram posts and ${String(copiedFiles)} media files to ${outputRoot}`,
  );
}

main();
