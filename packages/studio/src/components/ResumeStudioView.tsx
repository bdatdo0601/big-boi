import { Download, FileCode2, FileText, RefreshCw, Save, Sparkles } from "lucide-react";
import { useState } from "react";

import { tailorResume, updateResumeVariant } from "../api/client.js";
import type { ResumeVersion } from "../api/schema.js";

export interface ResumeStudioViewProps {
  readonly resumes: readonly ResumeVersion[];
  readonly selectedId: string | null;
  readonly onSelectId: (id: string | null) => void;
  readonly onRefresh: () => Promise<void>;
}

function parseHiddenIdsInput(raw: string): string[] {
  const hiddenIds: string[] = [];

  for (const part of raw.split(",")) {
    const trimmed = part.trim();

    if (trimmed.length > 0) {
      hiddenIds.push(trimmed);
    }
  }

  return hiddenIds;
}

export function ResumeStudioView(props: ResumeStudioViewProps) {
  const [name, setName] = useState("");
  const [company, setCompany] = useState("");
  const [roleTitle, setRoleTitle] = useState("");
  const [prompt, setPrompt] = useState("");
  const [jdText, setJdText] = useState("");
  const [densityHint, setDensityHint] = useState("auto");
  const [summaryOverride, setSummaryOverride] = useState("");
  const [hiddenIdsText, setHiddenIdsText] = useState("");
  const [isPublicDefault, setIsPublicDefault] = useState(false);
  const [useAgent, setUseAgent] = useState(true);
  const [generating, setGenerating] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const [infoMsg, setInfoMsg] = useState("");
  const [previewMode, setPreviewMode] = useState<"pdf" | "html">("pdf");

  const selectedVersion =
    props.resumes.find((r) => r.id === props.selectedId) ?? props.resumes[0] ?? null;

  function loadVariantIntoEditor(rv: ResumeVersion) {
    props.onSelectId(rv.id);
    setName(rv.name || rv.slug);
    setCompany(rv.targetCompany ?? "");
    setRoleTitle(rv.roleTitle ?? "");
    setPrompt(rv.prompt ?? "");
    setJdText(rv.jdText ?? "");
    setDensityHint(rv.densityHint ?? "auto");
    setSummaryOverride(rv.overrides?.summary ?? "");
    setHiddenIdsText((rv.hiddenIds ?? []).join(", "));
    setIsPublicDefault(rv.isPublicDefault);
  }

  async function handleGenerate() {
    if (
      jdText.trim().length === 0 &&
      prompt.trim().length === 0 &&
      roleTitle.trim().length === 0 &&
      company.trim().length === 0
    ) {
      setErrorMsg("Enter a job description, prompt, company, or role title.");

      return;
    }

    setGenerating(true);
    setErrorMsg("");
    setInfoMsg("");

    try {
      const hiddenIds = parseHiddenIdsInput(hiddenIdsText);

      const outcome = await tailorResume({
        name: name.trim().length > 0 ? name.trim() : undefined,
        jdText,
        company: company.trim().length > 0 ? company.trim() : undefined,
        roleTitle: roleTitle.trim().length > 0 ? roleTitle.trim() : undefined,
        prompt: prompt.trim().length > 0 ? prompt.trim() : undefined,
        densityHint,
        hiddenIds: hiddenIds.length > 0 ? hiddenIds : undefined,
        overrides:
          summaryOverride.trim().length > 0 ? { summary: summaryOverride.trim() } : undefined,
        useAgent,
        isPublicDefault,
      });

      await props.onRefresh();
      loadVariantIntoEditor(outcome.version);

      if (outcome.agentWarning !== undefined && outcome.agentWarning.length > 0) {
        setInfoMsg(
          `Packed 1-page US Letter PDF with deterministic fallback (agent unavailable: ${outcome.agentWarning}).`,
        );
      } else if (outcome.usedAgent === true) {
        setInfoMsg("Fleet Assistant tailored and packed a 1-page US Letter resume.");
      }
    } catch (error) {
      setErrorMsg(error instanceof Error ? error.message : String(error));
    } finally {
      setGenerating(false);
    }
  }

  async function handleUpdateSelected(reTailorWithAgent: boolean) {
    if (selectedVersion === null) {
      return;
    }

    setGenerating(true);
    setErrorMsg("");
    setInfoMsg("");

    try {
      const hiddenIds = parseHiddenIdsInput(hiddenIdsText);

      const outcome = await updateResumeVariant(selectedVersion.id, {
        name: name.trim().length > 0 ? name.trim() : selectedVersion.name,
        targetCompany: company.trim(),
        roleTitle: roleTitle.trim(),
        jdText,
        prompt,
        densityHint,
        isPublicDefault,
        hiddenIds,
        overrides:
          summaryOverride.trim().length > 0
            ? { ...selectedVersion.overrides, summary: summaryOverride.trim() }
            : selectedVersion.overrides,
        useAgent: reTailorWithAgent,
      });

      await props.onRefresh();
      loadVariantIntoEditor(outcome.version);

      if (outcome.agentWarning !== undefined && outcome.agentWarning.length > 0) {
        setInfoMsg(
          `Re-packed 1-page US Letter PDF with deterministic fallback (agent unavailable: ${outcome.agentWarning}).`,
        );
      } else if (outcome.usedAgent === true) {
        setInfoMsg("Fleet Assistant re-tailored and packed this 1-page US Letter resume.");
      }
    } catch (error) {
      setErrorMsg(error instanceof Error ? error.message : String(error));
    } finally {
      setGenerating(false);
    }
  }

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-5">
        <h2 className="text-sm font-bold text-primary">
          Tailor Single-Page US Letter Resume (8.5&quot; × 11&quot;)
        </h2>

        {errorMsg.length > 0 && (
          <div className="break-words rounded border border-destructive bg-destructive/10 px-2.5 py-2 text-xs text-destructive [overflow-wrap:anywhere]">
            {errorMsg}
          </div>
        )}
        {infoMsg.length > 0 && (
          <div className="break-words rounded border border-border bg-popover px-2.5 py-2 text-xs text-popover-foreground [overflow-wrap:anywhere]">
            {infoMsg}
          </div>
        )}

        <input
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="Variant name (e.g. Anthropic Staff Systems)"
          className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
        />

        <div className="grid grid-cols-2 gap-2">
          <input
            value={company}
            onChange={(e) => setCompany(e.target.value)}
            placeholder="Target company"
            className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
          />
          <input
            value={roleTitle}
            onChange={(e) => setRoleTitle(e.target.value)}
            placeholder="Role title"
            className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
          />
        </div>

        <div className="grid grid-cols-2 gap-2">
          <select
            value={densityHint}
            onChange={(e) => setDensityHint(e.target.value)}
            className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
          >
            <option value="auto">Density: Auto-fit 1 Page</option>
            <option value="comfortable">Density: Comfortable (10.2pt)</option>
            <option value="balanced">Density: Balanced (9.8pt)</option>
            <option value="compact">Density: Compact (9.1pt)</option>
          </select>
          <input
            value={hiddenIdsText}
            onChange={(e) => setHiddenIdsText(e.target.value)}
            placeholder="Hidden IDs (comma-separated)"
            className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
          />
        </div>

        <input
          value={summaryOverride}
          onChange={(e) => setSummaryOverride(e.target.value)}
          placeholder="Optional summary override"
          className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
        />

        <input
          value={prompt}
          onChange={(e) => setPrompt(e.target.value)}
          placeholder="Optional tailoring prompt (e.g. emphasize distributed systems)"
          className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
        />

        <textarea
          value={jdText}
          onChange={(e) => setJdText(e.target.value)}
          rows={5}
          placeholder="Paste Job Description here..."
          className="w-full rounded border border-border bg-popover p-2.5 text-xs text-popover-foreground"
        />

        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-4">
            <label className="flex items-center gap-1.5 text-xs text-input">
              <input
                type="checkbox"
                checked={useAgent}
                onChange={(e) => setUseAgent(e.target.checked)}
              />
              Tailor with Fleet Assistant
            </label>
            <label className="flex items-center gap-1.5 text-xs text-input">
              <input
                type="checkbox"
                checked={isPublicDefault}
                onChange={(e) => setIsPublicDefault(e.target.checked)}
              />
              Pin as public `/resume` default
            </label>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {selectedVersion !== null && (
              <>
                <button
                  type="button"
                  disabled={generating}
                  onClick={() => void handleUpdateSelected(false)}
                  className="inline-flex shrink-0 items-center gap-1.5 rounded bg-secondary px-3 py-1.5 text-xs font-semibold text-secondary-foreground hover:opacity-90 disabled:opacity-50"
                >
                  <Save className="h-3.5 w-3.5" />
                  Save &amp; Re-pack
                </button>
                <button
                  type="button"
                  disabled={generating}
                  onClick={() => void handleUpdateSelected(true)}
                  className="inline-flex shrink-0 items-center gap-1.5 rounded border border-border bg-popover px-3 py-1.5 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                  Re-tailor with Agent
                </button>
              </>
            )}
            <button
              type="button"
              disabled={generating}
              onClick={() => void handleGenerate()}
              className="inline-flex shrink-0 items-center gap-1.5 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
            >
              <Sparkles className="h-3.5 w-3.5" />
              {generating ? "Tailoring & Packing..." : "Generate US Letter"}
            </button>
          </div>
        </div>

        <div className="space-y-1.5 border-t border-border pt-3">
          <h3 className="text-xs font-bold text-muted-foreground">Saved Variants</h3>
          {props.resumes.map((rv) => (
            <button
              key={rv.id}
              type="button"
              onClick={() => loadVariantIntoEditor(rv)}
              className={`flex w-full min-w-0 items-center justify-between gap-2 overflow-hidden rounded border px-3 py-2 text-left text-xs ${
                selectedVersion?.id === rv.id
                  ? "border-primary bg-popover"
                  : "border-border bg-background/60"
              }`}
            >
              <div className="min-w-0 flex-1">
                <p title={rv.name || rv.slug} className="truncate font-semibold text-input">
                  {rv.name || rv.slug}
                </p>
                <p className="text-[11px] text-muted-foreground">
                  {String(rv.pageCount)} page · {rv.densityHint ?? "auto"} ·{" "}
                  {rv.updatedAt.slice(0, 10)}
                </p>
              </div>
              {rv.isPublicDefault && (
                <span className="shrink-0 rounded border border-success bg-success/20 px-1.5 py-0.5 text-[10px] font-semibold text-input">
                  Public Default
                </span>
              )}
            </button>
          ))}
        </div>
      </section>

      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-7">
        {selectedVersion === null ? (
          <p className="text-sm text-muted-foreground">
            No tailored resume versions generated yet.
          </p>
        ) : (
          <>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="min-w-0 flex-1">
                <h3
                  title={selectedVersion.name || selectedVersion.slug}
                  className="truncate text-sm font-bold text-input"
                >
                  {selectedVersion.name || selectedVersion.slug}
                </h3>
                <p
                  className={`text-xs ${
                    selectedVersion.pageCount > 1
                      ? "font-semibold text-destructive"
                      : "text-muted-foreground"
                  }`}
                >
                  US Letter 8.5&quot; × 11&quot; ({String(selectedVersion.pageCount)}{" "}
                  {selectedVersion.pageCount === 1 ? "page" : "pages"})
                </p>
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  onClick={() => setPreviewMode("pdf")}
                  className={`inline-flex items-center gap-1 rounded border px-2.5 py-1 text-xs font-medium ${
                    previewMode === "pdf"
                      ? "border-primary bg-primary text-primary-foreground"
                      : "border-border bg-popover text-popover-foreground"
                  }`}
                >
                  <FileText className="h-3.5 w-3.5" />
                  Typst PDF
                </button>
                <button
                  type="button"
                  onClick={() => setPreviewMode("html")}
                  className={`inline-flex items-center gap-1 rounded border px-2.5 py-1 text-xs font-medium ${
                    previewMode === "html"
                      ? "border-primary bg-primary text-primary-foreground"
                      : "border-border bg-popover text-popover-foreground"
                  }`}
                >
                  <FileCode2 className="h-3.5 w-3.5" />
                  HTML
                </button>
                <a
                  href={`/api/resumes/${encodeURIComponent(selectedVersion.id)}/pdf`}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex shrink-0 items-center gap-1 rounded bg-secondary px-3 py-1.5 text-xs font-semibold text-secondary-foreground hover:opacity-90"
                >
                  <Download className="h-3.5 w-3.5" />
                  Download PDF
                </a>
              </div>
            </div>

            {selectedVersion.tailoringNotes !== undefined &&
              selectedVersion.tailoringNotes.length > 0 && (
                <div className="rounded border border-border bg-popover/80 px-3 py-2 text-xs text-popover-foreground">
                  <span className="font-semibold text-primary">Agent Notes: </span>
                  {selectedVersion.tailoringNotes}
                </div>
              )}

            <iframe
              key={`${selectedVersion.id}-${previewMode}-${selectedVersion.updatedAt}`}
              title={`Resume Preview ${selectedVersion.slug}`}
              src={`/api/resumes/${encodeURIComponent(selectedVersion.id)}/${previewMode}`}
              className="h-[38rem] w-full rounded border border-border bg-white"
            />
          </>
        )}
      </section>
    </div>
  );
}
