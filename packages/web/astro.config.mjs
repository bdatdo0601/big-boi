import * as fs from "node:fs";
import { createRequire } from "node:module";
import * as path from "node:path";
import { fileURLToPath } from "node:url";
import mdx from "@astrojs/mdx";
import react from "@astrojs/react";
import { defineConfig } from "astro/config";
import { compile } from "tailwindcss";

const WEB_ROOT_DIR = path.dirname(fileURLToPath(import.meta.url));
const SRC_ROOT_DIR = path.join(WEB_ROOT_DIR, "src");
const requireFromConfig = createRequire(import.meta.url);
const TAILWIND_INDEX_CSS = requireFromConfig.resolve("tailwindcss/index.css");
const SOURCE_FILE_PATTERN = /\.(astro|tsx|ts|jsx|js|mdx|html)$/;

function collectSourceFiles(dir, out) {
  const entries = fs.readdirSync(dir, { withFileTypes: true });

  for (const entry of entries) {
    if (entry.name === "node_modules" || entry.name === "dist" || entry.name === ".astro") {
      continue;
    }

    const fullPath = path.join(dir, entry.name);

    if (entry.isDirectory()) {
      collectSourceFiles(fullPath, out);
    } else if (entry.isFile() && SOURCE_FILE_PATTERN.test(entry.name)) {
      out.push(fullPath);
    }
  }
}

function scanCandidateTokens(filePaths) {
  const candidates = new Set();

  for (const filePath of filePaths) {
    const content = fs.readFileSync(filePath, "utf8");

    for (const match of content.matchAll(/[^\s"'`<>={}]+/g)) {
      candidates.add(match[0]);
    }

    for (const match of content.matchAll(/[a-zA-Z0-9_!@:\-/[\].#%]+/g)) {
      candidates.add(match[0]);
    }
  }

  return Array.from(candidates);
}

function pureNodeTailwindPlugin() {
  let tailwindIndexContent = "";

  return {
    name: "big-boi-tailwindcss",
    enforce: "pre",
    async transform(code, id) {
      const cleanId = id.split("?")[0] ?? id;

      if (cleanId.includes("/.vite/") || !cleanId.endsWith(".css")) {
        return null;
      }

      if (!code.includes('@import "tailwindcss"') && !code.includes("@import 'tailwindcss'")) {
        return null;
      }

      if (!tailwindIndexContent) {
        tailwindIndexContent = await fs.promises.readFile(TAILWIND_INDEX_CSS, "utf8");
      }

      const sourceFiles = [];
      collectSourceFiles(SRC_ROOT_DIR, sourceFiles);

      if ("addWatchFile" in this) {
        for (const filePath of sourceFiles) {
          this.addWatchFile(filePath);
        }
      }

      const compiler = await compile(code, {
        from: cleanId,
        base: path.dirname(cleanId),
        loadStylesheet: async (stylesheetId, base) => {
          if (stylesheetId === "tailwindcss" || stylesheetId === "tailwindcss/index.css") {
            return {
              path: TAILWIND_INDEX_CSS,
              base: path.dirname(TAILWIND_INDEX_CSS),
              content: tailwindIndexContent,
            };
          }

          const resolved = path.resolve(base, stylesheetId);
          const content = await fs.promises.readFile(resolved, "utf8");

          return {
            path: resolved,
            base: path.dirname(resolved),
            content,
          };
        },
      });

      const candidates = scanCandidateTokens(sourceFiles);

      return {
        code: compiler.build(candidates),
        map: null,
      };
    },
  };
}

export default defineConfig({
  site: "https://datbdo.com",
  output: "static",
  integrations: [react(), mdx()],
  vite: {
    plugins: [pureNodeTailwindPlugin()],
  },
});
