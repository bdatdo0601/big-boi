import { execFile } from "node:child_process";
import * as crypto from "node:crypto";
import * as fs from "node:fs/promises";
import * as os from "node:os";
import * as path from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import type { PublicPortfolio } from "@big-boi/schema";

const execFileAsync = promisify(execFile);
const CURRENT_DIR = path.dirname(fileURLToPath(import.meta.url));
const DEFAULT_TEMPLATE_PATH = path.join(CURRENT_DIR, "templates/resume.typ");

export interface TypstRunner {
  compile(inputJsonPath: string, outputPdfPath: string, templatePath: string): Promise<Uint8Array>;
}

export interface CompiledResumeResult {
  readonly pdfBytes: Uint8Array;
  readonly pageCount: number;
  readonly fittedResume: PublicPortfolio;
}

export function createCliTypstRunner(typstBin = "typst"): TypstRunner {
  return {
    async compile(
      inputJsonPath: string,
      outputPdfPath: string,
      templatePath: string,
    ): Promise<Uint8Array> {
      await execFileAsync(typstBin, [
        "compile",
        "--input",
        `data=${inputJsonPath}`,
        templatePath,
        outputPdfPath,
      ]);

      return fs.readFile(outputPdfPath);
    },
  };
}

/**
 * Counts PDF page leaf objects (`/Type /Page` excluding `/Type /Pages`).
 */
export function countPdfPages(pdfBytes: Uint8Array): number {
  const raw = Buffer.from(pdfBytes).toString("latin1");
  const matches = raw.match(/\/Type\s*\/Page\b(?!s)/g);

  if (matches === null) {
    return 1;
  }

  return Math.max(1, matches.length);
}

interface TrimStepResult {
  readonly next: PublicPortfolio;
  readonly changed: boolean;
}

function trimResumeOneStep(resume: PublicPortfolio): TrimStepResult {
  let maxHighlightsIdx = -1;
  let maxHighlightsLen = 1;

  for (let i = 0; i < resume.work.length; i += 1) {
    const entry = resume.work[i];

    if (entry !== undefined && entry.highlights.length > maxHighlightsLen) {
      maxHighlightsLen = entry.highlights.length;
      maxHighlightsIdx = i;
    }
  }

  if (maxHighlightsIdx >= 0) {
    const nextWork = resume.work.map((entry, idx) =>
      idx === maxHighlightsIdx ? { ...entry, highlights: entry.highlights.slice(0, -1) } : entry,
    );

    return { next: { ...resume, work: nextWork }, changed: true };
  }

  if (resume.projects.length > 1) {
    return {
      next: { ...resume, projects: resume.projects.slice(0, -1) },
      changed: true,
    };
  }

  if (resume.work.length > 1) {
    return {
      next: { ...resume, work: resume.work.slice(0, -1) },
      changed: true,
    };
  }

  return { next: resume, changed: false };
}

export async function compileSinglePageA4Resume(
  resume: PublicPortfolio,
  runner: TypstRunner,
  templatePath: string = DEFAULT_TEMPLATE_PATH,
): Promise<CompiledResumeResult> {
  const tmpDir = await fs.mkdtemp(path.join(os.tmpdir(), "bigboi-typst-"));

  try {
    let current = resume;

    for (let attempt = 0; attempt < 8; attempt += 1) {
      const nonce = crypto.randomBytes(4).toString("hex");
      const jsonPath = path.join(tmpDir, `resume-${nonce}.json`);
      const pdfPath = path.join(tmpDir, `resume-${nonce}.pdf`);
      await fs.writeFile(jsonPath, JSON.stringify(current), "utf8");

      const pdfBytes = await runner.compile(jsonPath, pdfPath, templatePath);
      const pageCount = countPdfPages(pdfBytes);

      if (pageCount <= 1) {
        return { pdfBytes, pageCount: 1, fittedResume: current };
      }

      const trimmed = trimResumeOneStep(current);

      if (!trimmed.changed) {
        return { pdfBytes, pageCount, fittedResume: current };
      }

      current = trimmed.next;
    }

    const finalJson = path.join(tmpDir, "resume-final.json");
    const finalPdf = path.join(tmpDir, "resume-final.pdf");
    await fs.writeFile(finalJson, JSON.stringify(current), "utf8");
    const pdfBytes = await runner.compile(finalJson, finalPdf, templatePath);

    return {
      pdfBytes,
      pageCount: countPdfPages(pdfBytes),
      fittedResume: current,
    };
  } finally {
    await fs.rm(tmpDir, { recursive: true, force: true });
  }
}

function escapeHtml(text: string): string {
  return text
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

export function renderResumeHtml(resume: PublicPortfolio): string {
  const profilesHtml = resume.basic.profiles
    .map(
      (p) =>
        `<a href="${escapeHtml(p.url)}">${escapeHtml(p.network)}: ${escapeHtml(p.username)}</a>`,
    )
    .join(" · ");

  const workHtml = resume.work
    .map((w) => {
      const bullets = w.highlights.map((h) => `<li>${escapeHtml(h)}</li>`).join("");

      return `<article class="entry"><div class="row"><strong>${escapeHtml(w.position)}</strong> — ${escapeHtml(w.company)}<span>${escapeHtml(w.startDate)} – ${escapeHtml(w.endDate)}</span></div><p class="summary">${escapeHtml(w.summary)}</p><ul>${bullets}</ul></article>`;
    })
    .join("");

  const projectsHtml = resume.projects
    .map((p) => {
      const bullets = p.highlights.map((h) => `<li>${escapeHtml(h)}</li>`).join("");

      return `<article class="entry"><div class="row"><strong>${escapeHtml(p.name)}</strong><span>${escapeHtml(p.startDate)} – ${escapeHtml(p.endDate)}</span></div><p>${escapeHtml(p.description)}</p><ul>${bullets}</ul></article>`;
    })
    .join("");

  const skillsHtml = resume.skills
    .map(
      (s) =>
        `<div><strong>${escapeHtml(s.name)}:</strong> ${escapeHtml(s.keywords.join(", "))}</div>`,
    )
    .join("");

  return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<title>${escapeHtml(resume.basic.name)} — Resume</title>
<style>
  @page { size: A4; margin: 12mm; }
  body { font-family: system-ui, -apple-system, sans-serif; font-size: 10.5pt; color: #0f172a; max-width: 210mm; margin: 0 auto; padding: 12mm; }
  header { text-align: center; margin-bottom: 10px; }
  h1 { margin: 0; font-size: 18pt; }
  h2 { font-size: 10.5pt; text-transform: uppercase; letter-spacing: 0.05em; border-bottom: 1px solid #cbd5e1; margin: 12px 0 6px; padding-bottom: 2px; }
  .row { display: flex; justify-content: space-between; gap: 8px; }
  .summary { margin: 2px 0; color: #475569; font-style: italic; font-size: 9.5pt; }
  ul { margin: 3px 0 6px 18px; padding: 0; }
  li { margin: 2px 0; }
</style>
</head>
<body>
  <header>
    <h1>${escapeHtml(resume.basic.name)}</h1>
    <div>${escapeHtml(resume.basic.label)}</div>
    <div>${escapeHtml(resume.basic.location.city)}, ${escapeHtml(resume.basic.location.region)} · ${escapeHtml(resume.basic.email)} · ${profilesHtml}</div>
  </header>
  <section><h2>Summary</h2><p>${escapeHtml(resume.basic.summary)}</p></section>
  <section><h2>Experience</h2>${workHtml}</section>
  <section><h2>Projects</h2>${projectsHtml}</section>
  <section><h2>Skills</h2>${skillsHtml}</section>
</body>
</html>`;
}
