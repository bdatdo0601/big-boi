import type { ResumeVersion } from "@big-boi/schema";
import { Download, Sparkles } from "lucide-react";
import { useState } from "react";

import { tailorResume } from "../api/client.js";

export interface ResumeStudioViewProps {
  readonly resumes: readonly ResumeVersion[];
  readonly onRefresh: () => Promise<void>;
}

export function ResumeStudioView(props: ResumeStudioViewProps) {
  const [company, setCompany] = useState("");
  const [roleTitle, setRoleTitle] = useState("");
  const [prompt, setPrompt] = useState("");
  const [jdText, setJdText] = useState("");
  const [isPublicDefault, setIsPublicDefault] = useState(false);
  const [generating, setGenerating] = useState(false);
  const [selectedId, setSelectedId] = useState<string | null>(props.resumes[0]?.id ?? null);

  const selectedVersion =
    props.resumes.find((r) => r.id === selectedId) ?? props.resumes[0] ?? null;

  async function handleGenerate() {
    if (jdText.trim().length === 0) {
      return;
    }

    setGenerating(true);

    try {
      const created = await tailorResume({
        jdText,
        company: company.trim().length > 0 ? company.trim() : undefined,
        roleTitle: roleTitle.trim().length > 0 ? roleTitle.trim() : undefined,
        prompt: prompt.trim().length > 0 ? prompt.trim() : undefined,
        isPublicDefault,
      });

      await props.onRefresh();
      setSelectedId(created.id);
    } finally {
      setGenerating(false);
    }
  }

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-slate-800 bg-slate-900/50 p-4 lg:col-span-5">
        <h2 className="text-sm font-semibold text-slate-100">Tailor Single-Page A4 Resume</h2>
        <div className="grid grid-cols-2 gap-2">
          <input
            value={company}
            onChange={(e) => setCompany(e.target.value)}
            placeholder="Target company"
            className="rounded border border-slate-700 bg-slate-950 px-2.5 py-1.5 text-xs text-slate-100"
          />
          <input
            value={roleTitle}
            onChange={(e) => setRoleTitle(e.target.value)}
            placeholder="Role title"
            className="rounded border border-slate-700 bg-slate-950 px-2.5 py-1.5 text-xs text-slate-100"
          />
        </div>
        <input
          value={prompt}
          onChange={(e) => setPrompt(e.target.value)}
          placeholder="Optional tailoring prompt (e.g. emphasize distributed systems)"
          className="w-full rounded border border-slate-700 bg-slate-950 px-2.5 py-1.5 text-xs text-slate-100"
        />
        <textarea
          value={jdText}
          onChange={(e) => setJdText(e.target.value)}
          rows={7}
          placeholder="Paste Job Description here..."
          className="w-full rounded border border-slate-700 bg-slate-950 p-2.5 text-xs text-slate-100"
        />
        <div className="flex flex-wrap items-center justify-between gap-2">
          <label className="flex items-center gap-1.5 text-xs text-slate-300">
            <input
              type="checkbox"
              checked={isPublicDefault}
              onChange={(e) => setIsPublicDefault(e.target.checked)}
            />
            Pin as public `/resume` default
          </label>
          <button
            type="button"
            disabled={generating}
            onClick={() => void handleGenerate()}
            className="inline-flex shrink-0 items-center gap-1.5 rounded bg-emerald-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-emerald-500 disabled:opacity-50"
          >
            <Sparkles className="h-3.5 w-3.5" />
            {generating ? "Generating..." : "Generate A4"}
          </button>
        </div>

        <div className="space-y-1.5 border-t border-slate-800 pt-3">
          <h3 className="text-xs font-medium text-slate-400">Saved Versions</h3>
          {props.resumes.map((rv) => (
            <button
              key={rv.id}
              type="button"
              onClick={() => setSelectedId(rv.id)}
              className={`flex w-full min-w-0 items-center justify-between gap-2 overflow-hidden rounded border px-3 py-2 text-left text-xs ${
                selectedVersion?.id === rv.id
                  ? "border-emerald-500 bg-slate-800"
                  : "border-slate-800 bg-slate-950/60"
              }`}
            >
              <div className="min-w-0 flex-1">
                <p title={rv.slug} className="truncate font-medium text-slate-100">
                  {rv.slug}
                </p>
                <p className="text-[11px] text-slate-400">
                  {rv.pageCount} page(s) · {rv.updatedAt.slice(0, 10)}
                </p>
              </div>
              {rv.isPublicDefault && (
                <span className="shrink-0 rounded border border-emerald-700 bg-emerald-950 px-1.5 py-0.5 text-[10px] text-emerald-300">
                  Public Default
                </span>
              )}
            </button>
          ))}
        </div>
      </section>

      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-slate-800 bg-slate-900/50 p-4 lg:col-span-7">
        {selectedVersion === null ? (
          <p className="text-sm text-slate-400">No tailored resume versions generated yet.</p>
        ) : (
          <>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="min-w-0 flex-1">
                <h3
                  title={selectedVersion.slug}
                  className="truncate text-sm font-semibold text-slate-100"
                >
                  {selectedVersion.slug}
                </h3>
                <p className="text-xs text-slate-400">
                  A4 Preview ({String(selectedVersion.pageCount)} page)
                </p>
              </div>
              {selectedVersion.pdfAssetKey !== undefined && (
                <a
                  href={`/api/resumes/${encodeURIComponent(selectedVersion.id)}/pdf`}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex shrink-0 items-center gap-1 rounded border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs text-slate-100 hover:bg-slate-700"
                >
                  <Download className="h-3.5 w-3.5" />
                  Download PDF
                </a>
              )}
            </div>
            <iframe
              title={`Resume Preview ${selectedVersion.slug}`}
              src={`/api/resumes/${encodeURIComponent(selectedVersion.id)}/html`}
              className="h-[38rem] w-full rounded border border-slate-700 bg-white"
            />
          </>
        )}
      </section>
    </div>
  );
}
