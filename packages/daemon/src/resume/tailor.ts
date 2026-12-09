import * as crypto from "node:crypto";
import {
  PublicPortfolioSchema,
  ResumeVersionSchema,
  toPublicPortfolio,
  type MasterPortfolio,
  type PublicPortfolio,
  type ResumeVersion,
} from "@big-boi/schema";

import { computeSha256 } from "../db/repositories.js";
import { compileSinglePageA4Resume, type TypstRunner } from "./typst.js";

export interface TailorLlmRewriter {
  rewrite(input: {
    readonly candidateResume: PublicPortfolio;
    readonly jdText: string;
    readonly prompt?: string | undefined;
    readonly evidenceSummaries: readonly string[];
  }): Promise<PublicPortfolio>;
}

export interface TailorResumeInput {
  readonly master: MasterPortfolio;
  readonly jdText: string;
  readonly company?: string | undefined;
  readonly roleTitle?: string | undefined;
  readonly prompt?: string | undefined;
  readonly isPublicDefault?: boolean | undefined;
  readonly typstRunner?: TypstRunner | undefined;
  readonly llmRewriter?: TailorLlmRewriter | undefined;
  readonly nowIso?: string | undefined;
  readonly id?: string | undefined;
}

const STOP_WORDS = new Set([
  "with",
  "that",
  "this",
  "from",
  "have",
  "will",
  "your",
  "about",
  "into",
  "their",
  "using",
  "work",
  "team",
  "years",
  "experience",
]);

function extractKeywords(text: string): Set<string> {
  const words = text
    .toLowerCase()
    .split(/[^a-z0-9+#.-]+/)
    .filter((word) => word.length >= 3 && !STOP_WORDS.has(word));

  return new Set(words);
}

function scoreOverlap(text: string, jdKeywords: ReadonlySet<string>): number {
  if (jdKeywords.size === 0) {
    return 0;
  }

  let score = 0;
  const candidateTokens = extractKeywords(text);

  for (const token of candidateTokens) {
    if (jdKeywords.has(token)) {
      score += 1;
    }
  }

  return score;
}

function slugify(value: string): string {
  const cleaned = value
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");

  return cleaned.length > 0 ? cleaned : "custom";
}

export async function tailorResumeForJd(input: TailorResumeInput): Promise<{
  readonly version: ResumeVersion;
  readonly pdfBytes?: Uint8Array | undefined;
}> {
  const nowIso = input.nowIso ?? new Date().toISOString();
  const baseHash = computeSha256(JSON.stringify(input.master));
  const jdKeywords = extractKeywords(`${input.jdText} ${input.prompt ?? ""}`);

  const basePublic = toPublicPortfolio(input.master);

  const rankedWork = basePublic.work.map((entry) => {
    const scoredHighlights = entry.highlights
      .map((highlight, idx) => ({
        highlight,
        idx,
        score: scoreOverlap(`${entry.company} ${entry.position} ${highlight}`, jdKeywords),
      }))
      .sort((a, b) => (b.score !== a.score ? b.score - a.score : a.idx - b.idx))
      .slice(0, 4)
      .map((item) => item.highlight);

    return {
      ...entry,
      highlights: scoredHighlights,
    };
  });

  const rankedProjects = basePublic.projects
    .map((project, idx) => ({
      project,
      idx,
      score:
        scoreOverlap(
          `${project.name} ${project.description} ${project.keywords.join(" ")} ${project.highlights.join(" ")}`,
          jdKeywords,
        ) + (project.featured ? 1 : 0),
    }))
    .sort((a, b) => (b.score !== a.score ? b.score - a.score : a.idx - b.idx))
    .slice(0, 4)
    .map((item) => item.project);

  const rankedSkills = basePublic.skills
    .map((skill, idx) => ({
      skill,
      idx,
      score: scoreOverlap(`${skill.name} ${skill.keywords.join(" ")}`, jdKeywords),
    }))
    .sort((a, b) => (b.score !== a.score ? b.score - a.score : a.idx - b.idx))
    .map((item) => item.skill);

  let tailoredResume: PublicPortfolio = PublicPortfolioSchema.parse({
    ...basePublic,
    work: rankedWork,
    projects: rankedProjects,
    skills: rankedSkills,
    updatedAt: nowIso,
  });

  const evidenceSummaries: string[] = [];

  for (const w of input.master.work) {
    for (const ev of w.evidence) {
      evidenceSummaries.push(`${w.company}: ${ev.summary}`);
    }
  }

  for (const p of input.master.projects) {
    for (const ev of p.evidence) {
      evidenceSummaries.push(`${p.name}: ${ev.summary}`);
    }
  }

  if (input.llmRewriter !== undefined) {
    tailoredResume = PublicPortfolioSchema.parse(
      await input.llmRewriter.rewrite({
        candidateResume: tailoredResume,
        jdText: input.jdText,
        prompt: input.prompt,
        evidenceSummaries,
      }),
    );
  }

  let pdfBytes: Uint8Array | undefined;
  let pageCount = 1;

  if (input.typstRunner !== undefined) {
    const compiled = await compileSinglePageA4Resume(tailoredResume, input.typstRunner);
    pdfBytes = compiled.pdfBytes;
    pageCount = compiled.pageCount;
    tailoredResume = compiled.fittedResume;
  }

  const id = input.id ?? `rv-${crypto.randomBytes(6).toString("hex")}`;

  const slugBase = slugify(
    [input.company ?? "", input.roleTitle ?? "", id].filter((s) => s.length > 0).join("-"),
  );

  const version = ResumeVersionSchema.parse({
    id,
    slug: slugBase,
    targetCompany: input.company,
    roleTitle: input.roleTitle,
    jdText: input.jdText,
    prompt: input.prompt,
    isPublicDefault: input.isPublicDefault ?? false,
    basePortfolioHash: baseHash,
    resume: tailoredResume,
    pdfAssetKey: pdfBytes !== undefined ? `asset://resume-${id}.pdf` : undefined,
    pageCount,
    createdAt: nowIso,
    updatedAt: nowIso,
  });

  return { version, pdfBytes };
}
