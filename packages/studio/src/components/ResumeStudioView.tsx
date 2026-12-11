import {
  ArrowDown,
  ArrowUp,
  ChevronDown,
  ChevronRight,
  Download,
  Eye,
  EyeOff,
  FileText,
  Layers,
  Plus,
  RefreshCw,
  Save,
  Sparkles,
  Trash2,
} from "lucide-react";
import { useEffect, useState } from "react";

import {
  compileResumePreview,
  createResumeVariant,
  deleteResumeVariant,
  fetchResumeSVG,
  updateResumeVariant,
} from "../api/client.js";
import {
  ResumeDensitySchema,
  ResumeLinkKindSchema,
  ResumeSectionKindSchema,
  type MasterPortfolio,
  type ResumeCompactItem,
  type ResumeDensity,
  type ResumeDocument,
  type ResumeEducationItem,
  type ResumeEntryItem,
  type ResumeKeyValueItem,
  type ResumeLink,
  type ResumeLinkKind,
  type ResumeRenderMeta,
  type ResumeSection,
  type ResumeSectionKind,
  type ResumeVersion,
} from "../api/schema.js";

function parseDensity(raw: string): ResumeDensity {
  const parsed = ResumeDensitySchema.safeParse(raw);

  return parsed.success ? parsed.data : "auto";
}

function parseLinkKind(raw: string): ResumeLinkKind {
  const parsed = ResumeLinkKindSchema.safeParse(raw);

  return parsed.success ? parsed.data : "link";
}

function parseSectionKind(raw: string): ResumeSectionKind {
  const parsed = ResumeSectionKindSchema.safeParse(raw);

  return parsed.success ? parsed.data : "entries";
}

export interface ResumeStudioViewProps {
  readonly resumes: readonly ResumeVersion[];
  readonly portfolio: MasterPortfolio | null;
  readonly selectedId: string | null;
  readonly onSelectId: (id: string | null) => void;
  readonly onRefresh: () => Promise<void>;
  readonly onAskAssistant: (input: {
    readonly prompt: string;
    readonly forceNewTopic?: boolean | undefined;
  }) => Promise<void>;
}

function buildResumeSnapshot(input: {
  readonly id: string | null;
  readonly name: string;
  readonly visibility: "private" | "public";
  readonly isPublicDefault: boolean;
  readonly doc: ResumeDocument;
}): string {
  return JSON.stringify(input);
}

function emptyDocument(): ResumeDocument {
  return {
    schemaVersion: "1.0.0",
    header: { name: "", links: [] },
    layout: {
      paper: "us-letter",
      density: "auto",
      fitMode: "auto_density",
      showHeaderIcons: true,
    },
    sections: [],
  };
}

function moveItem<T>(items: readonly T[], index: number, delta: -1 | 1): T[] {
  const nextIdx = index + delta;

  if (nextIdx < 0 || nextIdx >= items.length) {
    return [...items];
  }

  const copy = [...items];
  const current = copy[index];
  const target = copy[nextIdx];

  if (current === undefined || target === undefined) {
    return copy;
  }

  copy[index] = target;
  copy[nextIdx] = current;

  return copy;
}

function splitCommaList(raw: string): string[] {
  return raw
    .split(",")
    .map((s) => s.trim())
    .filter((s) => s.length > 0);
}

function defaultSectionForKind(kind: ResumeSectionKind, idx: number): ResumeSection {
  const id = `sec-${Date.now().toString(36)}-${String(idx)}`;

  switch (kind) {
    case "text":
      return { id, kind, title: "Summary", visible: true, body: "" };
    case "key_value":
      return {
        id,
        kind,
        title: "Competencies",
        visible: true,
        keyValues: [{ id: `kv-${String(Date.now())}`, label: "Skills", values: [] }],
      };
    case "entries":
      return {
        id,
        kind,
        title: "Experience",
        visible: true,
        entries: [{ id: `ent-${String(Date.now())}`, title: "Role", subtitle: "", bullets: [] }],
      };
    case "education":
      return {
        id,
        kind,
        title: "Education",
        visible: true,
        education: [
          { id: `edu-${String(Date.now())}`, institution: "University", minors: [], courses: [] },
        ],
      };
    case "compact_list":
      return {
        id,
        kind,
        title: "Awards & Affiliations",
        visible: true,
        compactItems: [{ id: `cmp-${String(Date.now())}`, title: "Award", entity: "" }],
      };
  }
}

export function ResumeStudioView(props: ResumeStudioViewProps) {
  const [syncedVersionId, setSyncedVersionId] = useState<string | null>(
    () => props.resumes[0]?.id ?? null,
  );

  const [syncedUpdatedAt, setSyncedUpdatedAt] = useState<string | null>(
    () => props.resumes[0]?.updatedAt ?? null,
  );

  const resolvedSelectedId = props.selectedId ?? syncedVersionId;

  const selectedVersion =
    props.resumes.find((r) => r.id === resolvedSelectedId) ?? props.resumes[0] ?? null;

  const [name, setName] = useState(() =>
    selectedVersion !== null ? selectedVersion.name || selectedVersion.slug : "",
  );

  const [tailorInput, setTailorInput] = useState("");

  const [visibility, setVisibility] = useState<"private" | "public">(
    () => selectedVersion?.visibility ?? "private",
  );

  const [isPublicDefault, setIsPublicDefault] = useState(
    () => selectedVersion?.isPublicDefault ?? false,
  );

  const [doc, setDoc] = useState<ResumeDocument>(
    () => selectedVersion?.document ?? emptyDocument(),
  );

  const [baselineSnapshot, setBaselineSnapshot] = useState<string>(() =>
    buildResumeSnapshot({
      id: selectedVersion?.id ?? null,
      name: selectedVersion !== null ? selectedVersion.name || selectedVersion.slug : "",
      visibility: selectedVersion?.visibility ?? "private",
      isPublicDefault: selectedVersion?.isPublicDefault ?? false,
      doc: selectedVersion?.document ?? emptyDocument(),
    }),
  );

  const [remoteUpdateAvailable, setRemoteUpdateAvailable] = useState(false);

  const [renderMeta, setRenderMeta] = useState<ResumeRenderMeta | null>(
    () => selectedVersion?.render ?? null,
  );

  const [svgPages, setSvgPages] = useState<string[]>([]);
  const [previewMode, setPreviewMode] = useState<"svg" | "pdf">("svg");
  const [showTailorPanel, setShowTailorPanel] = useState(false);
  const [showHeaderEditor, setShowHeaderEditor] = useState(false);
  const [expandedSectionId, setExpandedSectionId] = useState<string | null>(null);
  const [newSectionKind, setNewSectionKind] = useState<ResumeSectionKind>("entries");
  const [portfolioPick, setPortfolioPick] = useState("");
  const [busy, setBusy] = useState(false);
  const [errorMsg, setErrorMsg] = useState("");
  const [infoMsg, setInfoMsg] = useState("");

  const currentSnapshot = buildResumeSnapshot({
    id: syncedVersionId,
    name,
    visibility,
    isPublicDefault,
    doc,
  });

  const isDirty = currentSnapshot !== baselineSnapshot;

  function loadVariantIntoEditor(rv: ResumeVersion) {
    const nextName = rv.name || rv.slug;

    setSyncedVersionId(rv.id);
    setSyncedUpdatedAt(rv.updatedAt);
    setBaselineSnapshot(
      buildResumeSnapshot({
        id: rv.id,
        name: nextName,
        visibility: rv.visibility,
        isPublicDefault: rv.isPublicDefault,
        doc: rv.document,
      }),
    );
    props.onSelectId(rv.id);
    setName(nextName);
    setVisibility(rv.visibility);
    setIsPublicDefault(rv.isPublicDefault);
    setDoc(rv.document);
    setRenderMeta(rv.render ?? null);
    setExpandedSectionId(rv.document.sections[0]?.id ?? null);
    setRemoteUpdateAvailable(false);
    setErrorMsg("");
  }

  useEffect(() => {
    if (selectedVersion === null) {
      if (syncedVersionId !== null && !isDirty) {
        const blankDoc = emptyDocument();
        setSyncedVersionId(null);
        setSyncedUpdatedAt(null);
        setName("");
        setVisibility("private");
        setIsPublicDefault(false);
        setDoc(blankDoc);
        setRenderMeta(null);
        setSvgPages([]);
        setRemoteUpdateAvailable(false);
        setBaselineSnapshot(
          buildResumeSnapshot({
            id: null,
            name: "",
            visibility: "private",
            isPublicDefault: false,
            doc: blankDoc,
          }),
        );
      }

      return;
    }

    const nextName = selectedVersion.name || selectedVersion.slug;

    const nextServerSnapshot = buildResumeSnapshot({
      id: selectedVersion.id,
      name: nextName,
      visibility: selectedVersion.visibility,
      isPublicDefault: selectedVersion.isPublicDefault,
      doc: selectedVersion.document,
    });

    if (
      selectedVersion.id === syncedVersionId &&
      selectedVersion.updatedAt === syncedUpdatedAt &&
      nextServerSnapshot === baselineSnapshot
    ) {
      return;
    }

    if (selectedVersion.id === syncedVersionId && isDirty) {
      setRemoteUpdateAvailable(true);

      return;
    }

    if (selectedVersion.id !== syncedVersionId && isDirty) {
      const syncedStillExists = props.resumes.some((r) => r.id === syncedVersionId);

      if ((syncedVersionId === null || syncedStillExists) && props.selectedId === null) {
        setRemoteUpdateAvailable(true);

        return;
      }
    }

    setSyncedVersionId(selectedVersion.id);
    setSyncedUpdatedAt(selectedVersion.updatedAt);
    setBaselineSnapshot(nextServerSnapshot);
    setName(nextName);
    setVisibility(selectedVersion.visibility);
    setIsPublicDefault(selectedVersion.isPublicDefault);
    setDoc(selectedVersion.document);
    setRenderMeta(selectedVersion.render ?? null);
    setRemoteUpdateAvailable(false);
  }, [
    selectedVersion,
    syncedVersionId,
    syncedUpdatedAt,
    baselineSnapshot,
    isDirty,
    props.resumes,
    props.selectedId,
  ]);

  const previewVersionId = selectedVersion?.id ?? null;
  const previewVersionUpdatedAt = selectedVersion?.updatedAt ?? null;

  useEffect(() => {
    if (previewVersionId === null) {
      return;
    }

    let active = true;
    const targetId = previewVersionId;

    async function loadPreview() {
      try {
        const res = await fetchResumeSVG(targetId);

        if (active) {
          setSvgPages(res.pages);
          setRenderMeta(res.render);
        }
      } catch (error) {
        if (active) {
          setErrorMsg(error instanceof Error ? error.message : String(error));
        }
      }
    }

    void loadPreview();

    return () => {
      active = false;
    };
  }, [previewVersionId, previewVersionUpdatedAt]);

  async function handleCreateFromPortfolio() {
    if (busy) {
      return;
    }

    setBusy(true);
    setErrorMsg("");
    setInfoMsg("");

    try {
      const created = await createResumeVariant({
        name: name.trim().length > 0 ? name.trim() : "New Resume",
        visibility: "private",
        isPublicDefault: false,
        includePhone: true,
        includePrivate: true,
        includeSummary: false,
        density: "auto",
        fitMode: "auto_density",
      });

      await props.onRefresh();
      loadVariantIntoEditor(created);
      setInfoMsg("Created new baseline resume from MasterPortfolio.");
    } catch (error) {
      setErrorMsg(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  }

  async function handlePreviewSVG(targetDoc: ResumeDocument) {
    if (busy) {
      return;
    }

    setBusy(true);
    setErrorMsg("");

    try {
      const preview = await compileResumePreview(targetDoc);
      setSvgPages(preview.svgPages);
      setRenderMeta(preview.render);
    } catch (error) {
      setErrorMsg(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  }

  async function handleSaveAndCompile() {
    if (selectedVersion === null || busy) {
      return;
    }

    setBusy(true);
    setErrorMsg("");
    setInfoMsg("");

    try {
      const outcome = await updateResumeVariant(selectedVersion.id, {
        name: name.trim().length > 0 ? name.trim() : selectedVersion.name,
        visibility: isPublicDefault ? "public" : visibility,
        isPublicDefault,
        document: doc,
        useAgent: false,
      });

      await props.onRefresh();
      loadVariantIntoEditor(outcome.version);

      const svgRes = await fetchResumeSVG(outcome.version.id);
      setSvgPages(svgRes.pages);
      setRenderMeta(svgRes.render);
      setInfoMsg("Saved ResumeDocument and compiled PDF.");
    } catch (error) {
      setErrorMsg(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  }

  async function handleAskTailor() {
    const trimmed = tailorInput.trim();

    if (trimmed.length === 0 || busy) {
      if (trimmed.length === 0) {
        setErrorMsg("Enter a job description, target role, or tailoring instructions.");
      }

      return;
    }

    setBusy(true);
    setErrorMsg("");
    setInfoMsg("");

    try {
      const promptText = [
        "Tailor a 1-page compact US Letter resume variant using Big Boi MCP tools:",
        "1. Call `bigboi_get_portfolio` and `bigboi_seed_resume_document` (plus `bigboi_search` if relevant) to inspect my background and private `evidence[]`.",
        "2. Build a clean, tailored `ResumeDocument` (reorder `sections[]`, select relevant roles/projects, tighten bullets, keep header compact without subtitle/summary unless requested).",
        '3. Save it as a new resume variant via `bigboi_upsert_resume_variant` (visibility: "private") and compile via `bigboi_compile_resume_pdf`.',
        "4. If `fitsOnePage` is false, trim using `overflowPt` and `sectionHeights`, update, and recompile until `fitsOnePage: true`.",
        "",
        "Target role / instructions:",
        trimmed,
      ].join("\n");

      await props.onAskAssistant({ prompt: promptText, forceNewTopic: true });
      setTailorInput("");
      setShowTailorPanel(false);
      setInfoMsg(
        "Sent to Fleet Assistant (#big-boi-resume). Preview will refresh when compilation finishes.",
      );
    } catch (error) {
      setErrorMsg(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  }

  async function handleAskTighten() {
    if (selectedVersion === null || busy) {
      return;
    }

    setBusy(true);
    setErrorMsg("");
    setInfoMsg("");

    try {
      const outcome = await updateResumeVariant(selectedVersion.id, {
        name: name.trim().length > 0 ? name.trim() : selectedVersion.name,
        visibility: isPublicDefault ? "public" : visibility,
        isPublicDefault,
        document: doc,
        useAgent: false,
      });

      const meta = outcome.version.render;

      const statusSummary =
        meta !== undefined
          ? `Current compile telemetry: pageCount=${String(meta.pageCount)}, fitsOnePage=${String(meta.fitsOnePage)}, fillPercent=${String(meta.fillPercent)}%, overflowPt=${String(meta.overflowPt)}, resolvedDensity=${meta.resolvedDensity ?? "auto"}.`
          : `Current pageCount=${String(outcome.version.pageCount)}.`;

      const extraNote =
        tailorInput.trim().length > 0 ? `\nAdditional instructions: ${tailorInput.trim()}` : "";

      const promptText = [
        `Refine and tighten resume variant "${outcome.version.name}" (variantId: ${outcome.version.id}) so it fits cleanly on 1 US Letter page.`,
        statusSummary,
        "Inspect the variant via `bigboi_list_resume_variants` (and `bigboi_get_portfolio` for context), tighten verbose bullets or drop low-signal items, save via `bigboi_upsert_resume_variant`, and recompile with `bigboi_compile_resume_pdf` until `fitsOnePage: true`.",
        extraNote,
      ]
        .filter((line) => line.length > 0)
        .join("\n");

      await props.onAskAssistant({ prompt: promptText, forceNewTopic: true });
      setInfoMsg(
        "Sent active variant to Fleet Assistant (#big-boi-resume). Preview will refresh when compiled.",
      );
    } catch (error) {
      setErrorMsg(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  }

  async function handleSyncPortfolio() {
    if (selectedVersion === null || busy) {
      return;
    }

    setBusy(true);
    setErrorMsg("");
    setInfoMsg("");

    try {
      const outcome = await updateResumeVariant(selectedVersion.id, {
        document: doc,
        syncFromPortfolio: true,
        includePhone: visibility === "private" && !isPublicDefault,
      });

      await props.onRefresh();
      loadVariantIntoEditor(outcome.version);
      setInfoMsg("Synced portfolio-linked entries while keeping section order and custom items.");
    } catch (error) {
      setErrorMsg(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  }

  async function handleDeleteSelected() {
    if (selectedVersion === null || busy) {
      return;
    }

    setBusy(true);
    setErrorMsg("");
    setInfoMsg("");

    try {
      await deleteResumeVariant(selectedVersion.id);
      props.onSelectId(null);
      await props.onRefresh();
      setInfoMsg("Deleted resume variant.");
    } catch (error) {
      setErrorMsg(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  }

  function updateSectionAt(idx: number, updater: (s: ResumeSection) => ResumeSection) {
    setDoc((prev) => ({
      ...prev,
      sections: prev.sections.map((s, i) => (i === idx ? updater(s) : s)),
    }));
  }

  function insertPortfolioItem(choice: string) {
    if (props.portfolio === null || choice.length === 0) {
      return;
    }

    const [kind, id] = choice.split(":");

    if (kind === undefined || id === undefined) {
      return;
    }

    const portfolio = props.portfolio;

    if (kind === "work") {
      const w = portfolio.work.find((item) => item.id === id);

      if (w === undefined) {
        return;
      }

      const item: ResumeEntryItem = {
        id: w.id,
        sourceRef: `portfolio:work:${w.id}`,
        title: w.position,
        subtitle: w.company,
        dateRange: `${w.startDate} - ${w.endDate}`,
        bullets: [...w.highlights],
      };

      setDoc((prev) => {
        const targetIdx = prev.sections.findIndex(
          (s) => s.id === "sec-work" || s.kind === "entries",
        );

        if (targetIdx >= 0) {
          return {
            ...prev,
            sections: prev.sections.map((s, i) =>
              i === targetIdx ? { ...s, entries: [...(s.entries ?? []), item] } : s,
            ),
          };
        }

        return {
          ...prev,
          sections: [
            ...prev.sections,
            {
              id: "sec-work",
              kind: "entries",
              title: "Experience",
              visible: true,
              entries: [item],
            },
          ],
        };
      });
    } else if (kind === "project") {
      const p = portfolio.projects.find((item) => item.id === id);

      if (p === undefined) {
        return;
      }

      const item: ResumeEntryItem = {
        id: p.id,
        sourceRef: `portfolio:project:${p.id}`,
        title: p.name,
        subtitle: p.entity,
        dateRange: `${p.startDate} - ${p.endDate}`,
        summary: p.description,
        bullets: [...(p.highlights ?? [])],
      };

      setDoc((prev) => {
        const targetIdx = prev.sections.findIndex(
          (s) => s.id === "sec-projects" || s.kind === "entries",
        );

        if (targetIdx >= 0) {
          return {
            ...prev,
            sections: prev.sections.map((s, i) =>
              i === targetIdx ? { ...s, entries: [...(s.entries ?? []), item] } : s,
            ),
          };
        }

        return {
          ...prev,
          sections: [
            ...prev.sections,
            {
              id: "sec-projects",
              kind: "entries",
              title: "Research & Side Projects",
              visible: true,
              entries: [item],
            },
          ],
        };
      });
    } else if (kind === "skill") {
      const sk = portfolio.skills.find((item) => item.id === id);

      if (sk === undefined) {
        return;
      }

      const item: ResumeKeyValueItem = {
        id: sk.id,
        sourceRef: `portfolio:skill:${sk.id}`,
        label: sk.name,
        values: [...sk.keywords],
      };

      setDoc((prev) => {
        const targetIdx = prev.sections.findIndex((s) => s.kind === "key_value");

        if (targetIdx >= 0) {
          return {
            ...prev,
            sections: prev.sections.map((s, i) =>
              i === targetIdx ? { ...s, keyValues: [...(s.keyValues ?? []), item] } : s,
            ),
          };
        }

        return {
          ...prev,
          sections: [
            ...prev.sections,
            {
              id: "sec-skills",
              kind: "key_value",
              title: "Competencies",
              visible: true,
              keyValues: [item],
            },
          ],
        };
      });
    } else if (kind === "education") {
      const ed = portfolio.education.find((item) => item.id === id);

      if (ed === undefined) {
        return;
      }

      const item: ResumeEducationItem = {
        id: ed.id,
        sourceRef: `portfolio:education:${ed.id}`,
        institution: ed.institution,
        studyType: ed.studyType,
        area: ed.area,
        dateRange: `${ed.startDate} - ${ed.endDate}`,
        gpa: ed.gpa,
        minors: [...(ed.minors ?? [])],
        courses: [...ed.courses],
      };

      setDoc((prev) => {
        const targetIdx = prev.sections.findIndex((s) => s.kind === "education");

        if (targetIdx >= 0) {
          return {
            ...prev,
            sections: prev.sections.map((s, i) =>
              i === targetIdx ? { ...s, education: [...(s.education ?? []), item] } : s,
            ),
          };
        }

        return {
          ...prev,
          sections: [
            ...prev.sections,
            {
              id: "sec-education",
              kind: "education",
              title: "Education",
              visible: true,
              education: [item],
            },
          ],
        };
      });
    } else if (kind === "award") {
      const aw = portfolio.awards.find((item) => item.id === id);

      if (aw === undefined) {
        return;
      }

      const item: ResumeCompactItem = {
        id: aw.id,
        sourceRef: `portfolio:award:${aw.id}`,
        title: aw.title,
        entity: aw.entity,
        detail: aw.snippet,
        date: aw.year,
      };

      setDoc((prev) => {
        const targetIdx = prev.sections.findIndex((s) => s.kind === "compact_list");

        if (targetIdx >= 0) {
          return {
            ...prev,
            sections: prev.sections.map((s, i) =>
              i === targetIdx ? { ...s, compactItems: [...(s.compactItems ?? []), item] } : s,
            ),
          };
        }

        return {
          ...prev,
          sections: [
            ...prev.sections,
            {
              id: "sec-awards",
              kind: "compact_list",
              title: "Awards & Affiliations",
              visible: true,
              compactItems: [item],
            },
          ],
        };
      });
    }

    setPortfolioPick("");
  }

  const fitsOnePage = renderMeta?.fitsOnePage ?? (selectedVersion?.pageCount ?? 1) <= 1;
  const pageCount = renderMeta?.pageCount ?? selectedVersion?.pageCount ?? 1;
  const fillPercent = renderMeta?.fillPercent ?? 0;
  const overflowPt = renderMeta?.overflowPt ?? 0;
  const resolvedDensity = renderMeta?.resolvedDensity ?? doc.layout.density;

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-6">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-sm font-bold text-primary">
            Two-Layer US Letter Resume Studio (8.5&quot; × 11&quot;)
          </h2>
          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              disabled={busy}
              onClick={() => void handleCreateFromPortfolio()}
              className="inline-flex items-center gap-1 rounded bg-primary px-2.5 py-1 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
            >
              <Plus className="h-3.5 w-3.5" />
              New from Portfolio
            </button>
            <button
              type="button"
              onClick={() => setShowTailorPanel((prev) => !prev)}
              className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1 text-xs font-semibold text-popover-foreground hover:border-primary"
            >
              <Sparkles className="h-3.5 w-3.5" />
              Tailor with AI
            </button>
          </div>
        </div>

        <div className="space-y-1.5">
          <div className="flex items-center justify-between">
            <span className="text-[11px] font-bold uppercase tracking-wide text-muted-foreground">
              Saved Variants
            </span>
            {selectedVersion !== null && (
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void handleSyncPortfolio()}
                  className="inline-flex items-center gap-1 text-[11px] text-primary hover:underline disabled:opacity-50"
                >
                  <RefreshCw className="h-3 w-3" />
                  Sync Portfolio
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void handleDeleteSelected()}
                  className="inline-flex items-center gap-1 text-[11px] text-destructive hover:underline disabled:opacity-50"
                >
                  <Trash2 className="h-3 w-3" />
                  Delete
                </button>
              </div>
            )}
          </div>
          <div className="flex flex-wrap gap-1.5">
            {props.resumes.map((rv) => (
              <button
                key={rv.id}
                type="button"
                onClick={() => loadVariantIntoEditor(rv)}
                className={`inline-flex max-w-full items-center gap-1.5 rounded border px-2.5 py-1 text-xs ${
                  selectedVersion?.id === rv.id
                    ? "border-primary bg-popover font-semibold text-primary"
                    : "border-border bg-background/60 text-foreground"
                }`}
              >
                <span className="max-w-[12rem] truncate">{rv.name || rv.slug}</span>
                <span className="text-[10px] text-muted-foreground">
                  {String(rv.render?.pageCount ?? rv.pageCount)}p
                </span>
                {rv.isPublicDefault && <span className="badge badge-ok">Public</span>}
              </button>
            ))}
          </div>
        </div>

        {showTailorPanel && (
          <div className="space-y-2 rounded border border-border bg-background/50 p-3">
            <div className="flex items-center justify-between">
              <span className="text-xs font-bold text-foreground">
                Tailor with Fleet Assistant (#big-boi-resume)
              </span>
            </div>
            <textarea
              value={tailorInput}
              onChange={(e) => setTailorInput(e.target.value)}
              rows={4}
              placeholder="Paste a job description, target role, or tailoring instructions..."
              className="w-full rounded border border-border bg-popover p-2 text-xs text-popover-foreground"
            />
            <button
              type="button"
              disabled={busy || tailorInput.trim().length === 0}
              onClick={() => void handleAskTailor()}
              className="inline-flex items-center gap-1.5 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
            >
              <Sparkles className="h-3.5 w-3.5" />
              {busy ? "Sending..." : "Send to Fleet Assistant"}
            </button>
          </div>
        )}

        {remoteUpdateAvailable && selectedVersion !== null && (
          <div className="alert alert-info">
            <span>
              Resume variant changed on the server while you had unsaved edits. Reload remote
              version or keep editing.
            </span>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={() => loadVariantIntoEditor(selectedVersion)}
                className="btn btn-sm btn-primary"
              >
                Reload Remote
              </button>
              <button
                type="button"
                onClick={() => setRemoteUpdateAvailable(false)}
                className="btn btn-sm"
              >
                Dismiss
              </button>
            </div>
          </div>
        )}
        {errorMsg.length > 0 && <div className="alert alert-danger">{errorMsg}</div>}
        {infoMsg.length > 0 && <div className="alert alert-ok">{infoMsg}</div>}

        <div className="space-y-2 border-t border-border pt-3">
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
            <input
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Variant name"
              className="rounded border border-border bg-popover px-2.5 py-1 text-xs text-popover-foreground sm:col-span-2"
            />
            <select
              value={isPublicDefault ? "public" : visibility}
              disabled={isPublicDefault}
              onChange={(e) => setVisibility(e.target.value === "public" ? "public" : "private")}
              className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground disabled:opacity-60"
            >
              <option value="private">Visibility: Private</option>
              <option value="public">Visibility: Public</option>
            </select>
          </div>

          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            <select
              value={doc.layout.density}
              onChange={(e) => {
                const val = parseDensity(e.target.value);
                setDoc((prev) => ({ ...prev, layout: { ...prev.layout, density: val } }));
              }}
              className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
            >
              <option value="auto">Density: Auto</option>
              <option value="comfortable">Comfortable (9.8pt)</option>
              <option value="balanced">Balanced (9.4pt)</option>
              <option value="compact">Compact (9.0pt)</option>
              <option value="tight">Tight (8.5pt)</option>
            </select>
            <select
              value={doc.layout.fitMode}
              onChange={(e) => {
                const val = e.target.value === "strict" ? "strict" : "auto_density";
                setDoc((prev) => ({ ...prev, layout: { ...prev.layout, fitMode: val } }));
              }}
              className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
            >
              <option value="auto_density">Fit: Auto Density</option>
              <option value="strict">Fit: Strict</option>
            </select>
            <label className="flex items-center gap-1.5 text-xs text-foreground">
              <input
                type="checkbox"
                checked={doc.layout.showHeaderIcons}
                onChange={(e) =>
                  setDoc((prev) => ({
                    ...prev,
                    layout: { ...prev.layout, showHeaderIcons: e.target.checked },
                  }))
                }
              />
              Header icons
            </label>
            <label className="flex items-center gap-1.5 text-xs text-foreground">
              <input
                type="checkbox"
                checked={isPublicDefault}
                onChange={(e) => {
                  setIsPublicDefault(e.target.checked);

                  if (e.target.checked) {
                    setVisibility("public");
                  }
                }}
              />
              /resume default
            </label>
          </div>
        </div>

        <div className="rounded border border-border bg-background/40 p-2.5">
          <button
            type="button"
            onClick={() => setShowHeaderEditor((prev) => !prev)}
            className="flex w-full items-center justify-between text-xs font-bold text-foreground"
          >
            <span>Header ({doc.header.name || "Unnamed"})</span>
            {showHeaderEditor ? (
              <ChevronDown className="h-3.5 w-3.5" />
            ) : (
              <ChevronRight className="h-3.5 w-3.5" />
            )}
          </button>
          {showHeaderEditor && (
            <div className="mt-2 space-y-2">
              <div className="grid grid-cols-2 gap-2">
                <input
                  value={doc.header.name}
                  onChange={(e) =>
                    setDoc((prev) => ({
                      ...prev,
                      header: { ...prev.header, name: e.target.value },
                    }))
                  }
                  placeholder="Full Name"
                  className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
                />
                <input
                  value={doc.header.label ?? ""}
                  onChange={(e) =>
                    setDoc((prev) => ({
                      ...prev,
                      header: { ...prev.header, label: e.target.value },
                    }))
                  }
                  placeholder="Optional subtitle (blank for compact v1)"
                  className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
                />
                <input
                  value={doc.header.email ?? ""}
                  onChange={(e) =>
                    setDoc((prev) => ({
                      ...prev,
                      header: { ...prev.header, email: e.target.value },
                    }))
                  }
                  placeholder="Email"
                  className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
                />
                <input
                  value={doc.header.phone ?? ""}
                  disabled={visibility === "public" || isPublicDefault}
                  onChange={(e) =>
                    setDoc((prev) => ({
                      ...prev,
                      header: { ...prev.header, phone: e.target.value },
                    }))
                  }
                  placeholder={
                    visibility === "public" || isPublicDefault
                      ? "Phone omitted on public variants"
                      : "Phone (private variants only)"
                  }
                  className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground disabled:opacity-50"
                />
              </div>
              <input
                value={doc.header.location ?? ""}
                onChange={(e) =>
                  setDoc((prev) => ({
                    ...prev,
                    header: { ...prev.header, location: e.target.value },
                  }))
                }
                placeholder="Location (e.g. City, ST)"
                className="w-full rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
              />
              <div className="space-y-1">
                <div className="flex items-center justify-between text-[11px] font-semibold text-muted-foreground">
                  <span>Links</span>
                  <button
                    type="button"
                    onClick={() =>
                      setDoc((prev) => ({
                        ...prev,
                        header: {
                          ...prev.header,
                          links: [...prev.header.links, { kind: "link", label: "", url: "" }],
                        },
                      }))
                    }
                    className="text-primary hover:underline"
                  >
                    + Add link
                  </button>
                </div>
                {doc.header.links.map((lnk: ResumeLink, lIdx: number) => (
                  <div key={`${lnk.kind}-${String(lIdx)}`} className="grid grid-cols-12 gap-1">
                    <select
                      value={lnk.kind}
                      onChange={(e) => {
                        const kind = parseLinkKind(e.target.value);
                        setDoc((prev) => ({
                          ...prev,
                          header: {
                            ...prev.header,
                            links: prev.header.links.map((item, idx) =>
                              idx === lIdx ? { ...item, kind } : item,
                            ),
                          },
                        }));
                      }}
                      className="col-span-3 rounded border border-border bg-popover px-1.5 py-1 text-[11px] text-popover-foreground"
                    >
                      <option value="github">github</option>
                      <option value="linkedin">linkedin</option>
                      <option value="website">website</option>
                      <option value="email">email</option>
                      <option value="location">location</option>
                      <option value="link">link</option>
                    </select>
                    <input
                      value={lnk.label}
                      onChange={(e) =>
                        setDoc((prev) => ({
                          ...prev,
                          header: {
                            ...prev.header,
                            links: prev.header.links.map((item, idx) =>
                              idx === lIdx ? { ...item, label: e.target.value } : item,
                            ),
                          },
                        }))
                      }
                      placeholder="Label"
                      className="col-span-4 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                    />
                    <input
                      value={lnk.url ?? ""}
                      onChange={(e) =>
                        setDoc((prev) => ({
                          ...prev,
                          header: {
                            ...prev.header,
                            links: prev.header.links.map((item, idx) =>
                              idx === lIdx ? { ...item, url: e.target.value } : item,
                            ),
                          },
                        }))
                      }
                      placeholder="URL"
                      className="col-span-4 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                    />
                    <button
                      type="button"
                      onClick={() =>
                        setDoc((prev) => ({
                          ...prev,
                          header: {
                            ...prev.header,
                            links: prev.header.links.filter((_, idx) => idx !== lIdx),
                          },
                        }))
                      }
                      className="col-span-1 text-center text-xs text-destructive"
                      aria-label="Remove link"
                    >
                      ×
                    </button>
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>

        <div className="space-y-2 border-t border-border pt-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="inline-flex items-center gap-1 text-xs font-bold text-foreground">
              <Layers className="h-3.5 w-3.5" />
              Ordered Sections ({String(doc.sections.length)})
            </span>
            <div className="flex flex-wrap items-center gap-1.5">
              {props.portfolio !== null && (
                <select
                  value={portfolioPick}
                  onChange={(e) => insertPortfolioItem(e.target.value)}
                  className="max-w-[12rem] rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                >
                  <option value="">+ Pull from Portfolio...</option>
                  {props.portfolio.work.map((w) => (
                    <option key={w.id} value={`work:${w.id}`}>
                      Work: {w.position} @ {w.company}
                    </option>
                  ))}
                  {props.portfolio.projects.map((p) => (
                    <option key={p.id} value={`project:${p.id}`}>
                      Project: {p.name}
                    </option>
                  ))}
                  {props.portfolio.skills.map((s) => (
                    <option key={s.id} value={`skill:${s.id}`}>
                      Skill: {s.name}
                    </option>
                  ))}
                  {props.portfolio.education.map((ed) => (
                    <option key={ed.id} value={`education:${ed.id}`}>
                      Edu: {ed.institution}
                    </option>
                  ))}
                  {props.portfolio.awards.map((aw) => (
                    <option key={aw.id} value={`award:${aw.id}`}>
                      Award: {aw.title}
                    </option>
                  ))}
                </select>
              )}
              <select
                value={newSectionKind}
                onChange={(e) => setNewSectionKind(parseSectionKind(e.target.value))}
                className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
              >
                <option value="entries">entries</option>
                <option value="key_value">key_value</option>
                <option value="education">education</option>
                <option value="compact_list">compact_list</option>
                <option value="text">text</option>
              </select>
              <button
                type="button"
                onClick={() => {
                  const sec = defaultSectionForKind(newSectionKind, doc.sections.length + 1);
                  setDoc((prev) => ({ ...prev, sections: [...prev.sections, sec] }));
                  setExpandedSectionId(sec.id);
                }}
                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] font-semibold text-popover-foreground hover:border-primary"
              >
                <Plus className="h-3 w-3" />
                Section
              </button>
            </div>
          </div>

          <div className="max-h-[26rem] space-y-2 overflow-y-auto pr-1">
            {doc.sections.map((sec, secIdx) => {
              const isOpen = expandedSectionId === sec.id;

              return (
                <div key={sec.id} className="rounded border border-border bg-background/50 p-2">
                  <div className="flex items-center gap-1.5">
                    <button
                      type="button"
                      onClick={() => setExpandedSectionId(isOpen ? null : sec.id)}
                      className="text-muted-foreground hover:text-primary"
                      aria-label="Toggle section"
                    >
                      {isOpen ? (
                        <ChevronDown className="h-3.5 w-3.5" />
                      ) : (
                        <ChevronRight className="h-3.5 w-3.5" />
                      )}
                    </button>
                    <input
                      value={sec.title}
                      onChange={(e) =>
                        updateSectionAt(secIdx, (s) => ({ ...s, title: e.target.value }))
                      }
                      className="min-w-0 flex-1 rounded border border-border bg-popover px-2 py-0.5 text-xs font-semibold text-popover-foreground"
                    />
                    <span className="rounded bg-muted px-1.5 py-0.5 text-[10px] text-muted-foreground">
                      {sec.kind}
                    </span>
                    <button
                      type="button"
                      onClick={() =>
                        updateSectionAt(secIdx, (s) => ({ ...s, visible: !s.visible }))
                      }
                      className="p-0.5 text-muted-foreground hover:text-primary"
                      title={sec.visible ? "Hide section" : "Show section"}
                    >
                      {sec.visible ? (
                        <Eye className="h-3.5 w-3.5" />
                      ) : (
                        <EyeOff className="h-3.5 w-3.5" />
                      )}
                    </button>
                    <button
                      type="button"
                      disabled={secIdx === 0}
                      onClick={() =>
                        setDoc((prev) => ({
                          ...prev,
                          sections: moveItem(prev.sections, secIdx, -1),
                        }))
                      }
                      className="p-0.5 text-muted-foreground hover:text-primary disabled:opacity-30"
                      aria-label="Move section up"
                    >
                      <ArrowUp className="h-3.5 w-3.5" />
                    </button>
                    <button
                      type="button"
                      disabled={secIdx === doc.sections.length - 1}
                      onClick={() =>
                        setDoc((prev) => ({
                          ...prev,
                          sections: moveItem(prev.sections, secIdx, 1),
                        }))
                      }
                      className="p-0.5 text-muted-foreground hover:text-primary disabled:opacity-30"
                      aria-label="Move section down"
                    >
                      <ArrowDown className="h-3.5 w-3.5" />
                    </button>
                    <button
                      type="button"
                      onClick={() =>
                        setDoc((prev) => ({
                          ...prev,
                          sections: prev.sections.filter((_, i) => i !== secIdx),
                        }))
                      }
                      className="p-0.5 text-destructive hover:opacity-80"
                      aria-label="Delete section"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>

                  {isOpen && (
                    <div className="mt-2 space-y-2 border-t border-border/60 pt-2">
                      {sec.kind === "text" && (
                        <textarea
                          value={sec.body ?? ""}
                          onChange={(e) =>
                            updateSectionAt(secIdx, (s) => ({ ...s, body: e.target.value }))
                          }
                          rows={3}
                          className="w-full rounded border border-border bg-popover p-2 text-xs text-popover-foreground"
                        />
                      )}

                      {sec.kind === "key_value" && (
                        <div className="space-y-1.5">
                          {(sec.keyValues ?? []).map((kv, kvIdx) => (
                            <div
                              key={kv.id ?? `kv-${String(kvIdx)}`}
                              className="grid grid-cols-12 gap-1"
                            >
                              <input
                                value={kv.label}
                                onChange={(e) =>
                                  updateSectionAt(secIdx, (s) => ({
                                    ...s,
                                    keyValues: (s.keyValues ?? []).map((row, idx) =>
                                      idx === kvIdx ? { ...row, label: e.target.value } : row,
                                    ),
                                  }))
                                }
                                placeholder="Category"
                                className="col-span-4 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                              />
                              <input
                                value={kv.values.join(", ")}
                                onChange={(e) => {
                                  const values = splitCommaList(e.target.value);
                                  updateSectionAt(secIdx, (s) => ({
                                    ...s,
                                    keyValues: (s.keyValues ?? []).map((row, idx) =>
                                      idx === kvIdx ? { ...row, values } : row,
                                    ),
                                  }));
                                }}
                                placeholder="Comma-separated skills"
                                className="col-span-7 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                              />
                              <button
                                type="button"
                                onClick={() =>
                                  updateSectionAt(secIdx, (s) => ({
                                    ...s,
                                    keyValues: (s.keyValues ?? []).filter(
                                      (_, idx) => idx !== kvIdx,
                                    ),
                                  }))
                                }
                                className="col-span-1 text-xs text-destructive"
                              >
                                ×
                              </button>
                            </div>
                          ))}
                          <button
                            type="button"
                            onClick={() =>
                              updateSectionAt(secIdx, (s) => ({
                                ...s,
                                keyValues: [
                                  ...(s.keyValues ?? []),
                                  { id: `kv-${String(Date.now())}`, label: "Category", values: [] },
                                ],
                              }))
                            }
                            className="text-[11px] font-semibold text-primary hover:underline"
                          >
                            + Add row
                          </button>
                        </div>
                      )}

                      {sec.kind === "entries" && (
                        <div className="space-y-2">
                          {(sec.entries ?? []).map((ent, eIdx) => (
                            <div
                              key={ent.id ?? `ent-${String(eIdx)}`}
                              className="space-y-1.5 rounded border border-border/80 bg-card p-2"
                            >
                              <div className="flex items-center justify-between gap-1">
                                <span className="text-[11px] font-bold text-muted-foreground">
                                  #{String(eIdx + 1)}{" "}
                                  {ent.sourceRef !== undefined && ent.sourceRef.length > 0
                                    ? "(Portfolio)"
                                    : "(Custom)"}
                                </span>
                                <div className="flex items-center gap-1">
                                  <button
                                    type="button"
                                    disabled={eIdx === 0}
                                    onClick={() =>
                                      updateSectionAt(secIdx, (s) => ({
                                        ...s,
                                        entries: moveItem(s.entries ?? [], eIdx, -1),
                                      }))
                                    }
                                    className="text-[11px] text-muted-foreground disabled:opacity-30"
                                  >
                                    ↑
                                  </button>
                                  <button
                                    type="button"
                                    disabled={eIdx === (sec.entries?.length ?? 1) - 1}
                                    onClick={() =>
                                      updateSectionAt(secIdx, (s) => ({
                                        ...s,
                                        entries: moveItem(s.entries ?? [], eIdx, 1),
                                      }))
                                    }
                                    className="text-[11px] text-muted-foreground disabled:opacity-30"
                                  >
                                    ↓
                                  </button>
                                  <button
                                    type="button"
                                    onClick={() =>
                                      updateSectionAt(secIdx, (s) => ({
                                        ...s,
                                        entries: (s.entries ?? []).filter((_, idx) => idx !== eIdx),
                                      }))
                                    }
                                    className="text-[11px] text-destructive"
                                  >
                                    Remove
                                  </button>
                                </div>
                              </div>
                              <div className="grid grid-cols-3 gap-1">
                                <input
                                  value={ent.title}
                                  onChange={(e) =>
                                    updateSectionAt(secIdx, (s) => ({
                                      ...s,
                                      entries: (s.entries ?? []).map((row, idx) =>
                                        idx === eIdx ? { ...row, title: e.target.value } : row,
                                      ),
                                    }))
                                  }
                                  placeholder="Title / Role"
                                  className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                                />
                                <input
                                  value={ent.subtitle ?? ""}
                                  onChange={(e) =>
                                    updateSectionAt(secIdx, (s) => ({
                                      ...s,
                                      entries: (s.entries ?? []).map((row, idx) =>
                                        idx === eIdx ? { ...row, subtitle: e.target.value } : row,
                                      ),
                                    }))
                                  }
                                  placeholder="Company / Entity"
                                  className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                                />
                                <input
                                  value={ent.dateRange ?? ""}
                                  onChange={(e) =>
                                    updateSectionAt(secIdx, (s) => ({
                                      ...s,
                                      entries: (s.entries ?? []).map((row, idx) =>
                                        idx === eIdx ? { ...row, dateRange: e.target.value } : row,
                                      ),
                                    }))
                                  }
                                  placeholder="Dates"
                                  className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                                />
                              </div>
                              <input
                                value={ent.summary ?? ""}
                                onChange={(e) =>
                                  updateSectionAt(secIdx, (s) => ({
                                    ...s,
                                    entries: (s.entries ?? []).map((row, idx) =>
                                      idx === eIdx ? { ...row, summary: e.target.value } : row,
                                    ),
                                  }))
                                }
                                placeholder="Optional 1-line summary"
                                className="w-full rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                              />
                              <textarea
                                value={ent.bullets.join("\n")}
                                onChange={(e) => {
                                  const bullets = e.target.value
                                    .split("\n")
                                    .map((line) => line.trim())
                                    .filter((line) => line.length > 0);

                                  updateSectionAt(secIdx, (s) => ({
                                    ...s,
                                    entries: (s.entries ?? []).map((row, idx) =>
                                      idx === eIdx ? { ...row, bullets } : row,
                                    ),
                                  }));
                                }}
                                rows={3}
                                placeholder="One bullet per line..."
                                className="w-full rounded border border-border bg-popover p-1.5 text-[11px] text-popover-foreground"
                              />
                            </div>
                          ))}
                          <button
                            type="button"
                            onClick={() =>
                              updateSectionAt(secIdx, (s) => ({
                                ...s,
                                entries: [
                                  ...(s.entries ?? []),
                                  {
                                    id: `ent-${String(Date.now())}`,
                                    title: "Custom Entry",
                                    subtitle: "",
                                    dateRange: "",
                                    bullets: [],
                                  },
                                ],
                              }))
                            }
                            className="text-[11px] font-semibold text-primary hover:underline"
                          >
                            + Add custom entry
                          </button>
                        </div>
                      )}

                      {sec.kind === "education" && (
                        <div className="space-y-2">
                          {(sec.education ?? []).map((ed, edIdx) => (
                            <div
                              key={ed.id ?? `ed-${String(edIdx)}`}
                              className="space-y-1 rounded border border-border/80 bg-card p-2"
                            >
                              <div className="grid grid-cols-2 gap-1">
                                <input
                                  value={ed.institution}
                                  onChange={(e) =>
                                    updateSectionAt(secIdx, (s) => ({
                                      ...s,
                                      education: (s.education ?? []).map((row, idx) =>
                                        idx === edIdx
                                          ? { ...row, institution: e.target.value }
                                          : row,
                                      ),
                                    }))
                                  }
                                  placeholder="Institution"
                                  className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                                />
                                <input
                                  value={ed.dateRange ?? ""}
                                  onChange={(e) =>
                                    updateSectionAt(secIdx, (s) => ({
                                      ...s,
                                      education: (s.education ?? []).map((row, idx) =>
                                        idx === edIdx ? { ...row, dateRange: e.target.value } : row,
                                      ),
                                    }))
                                  }
                                  placeholder="Dates"
                                  className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                                />
                                <input
                                  value={ed.studyType ?? ""}
                                  onChange={(e) =>
                                    updateSectionAt(secIdx, (s) => ({
                                      ...s,
                                      education: (s.education ?? []).map((row, idx) =>
                                        idx === edIdx ? { ...row, studyType: e.target.value } : row,
                                      ),
                                    }))
                                  }
                                  placeholder="Degree (e.g. B.S.)"
                                  className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                                />
                                <input
                                  value={ed.area ?? ""}
                                  onChange={(e) =>
                                    updateSectionAt(secIdx, (s) => ({
                                      ...s,
                                      education: (s.education ?? []).map((row, idx) =>
                                        idx === edIdx ? { ...row, area: e.target.value } : row,
                                      ),
                                    }))
                                  }
                                  placeholder="Area / Major"
                                  className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                                />
                                <input
                                  value={ed.minors.join(", ")}
                                  onChange={(e) => {
                                    const minors = splitCommaList(e.target.value);
                                    updateSectionAt(secIdx, (s) => ({
                                      ...s,
                                      education: (s.education ?? []).map((row, idx) =>
                                        idx === edIdx ? { ...row, minors } : row,
                                      ),
                                    }));
                                  }}
                                  placeholder="Minors (comma-separated)"
                                  className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                                />
                                <div className="flex gap-1">
                                  <input
                                    value={ed.gpa ?? ""}
                                    onChange={(e) =>
                                      updateSectionAt(secIdx, (s) => ({
                                        ...s,
                                        education: (s.education ?? []).map((row, idx) =>
                                          idx === edIdx ? { ...row, gpa: e.target.value } : row,
                                        ),
                                      }))
                                    }
                                    placeholder="GPA"
                                    className="flex-1 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                                  />
                                  <button
                                    type="button"
                                    onClick={() =>
                                      updateSectionAt(secIdx, (s) => ({
                                        ...s,
                                        education: (s.education ?? []).filter(
                                          (_, idx) => idx !== edIdx,
                                        ),
                                      }))
                                    }
                                    className="px-1.5 text-xs text-destructive"
                                  >
                                    ×
                                  </button>
                                </div>
                              </div>
                            </div>
                          ))}
                          <button
                            type="button"
                            onClick={() =>
                              updateSectionAt(secIdx, (s) => ({
                                ...s,
                                education: [
                                  ...(s.education ?? []),
                                  {
                                    id: `edu-${String(Date.now())}`,
                                    institution: "University",
                                    minors: [],
                                    courses: [],
                                  },
                                ],
                              }))
                            }
                            className="text-[11px] font-semibold text-primary hover:underline"
                          >
                            + Add degree
                          </button>
                        </div>
                      )}

                      {sec.kind === "compact_list" && (
                        <div className="space-y-1.5">
                          {(sec.compactItems ?? []).map((ci, ciIdx) => (
                            <div
                              key={ci.id ?? `ci-${String(ciIdx)}`}
                              className="grid grid-cols-12 gap-1"
                            >
                              <input
                                value={ci.title}
                                onChange={(e) =>
                                  updateSectionAt(secIdx, (s) => ({
                                    ...s,
                                    compactItems: (s.compactItems ?? []).map((row, idx) =>
                                      idx === ciIdx ? { ...row, title: e.target.value } : row,
                                    ),
                                  }))
                                }
                                placeholder="Title"
                                className="col-span-4 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                              />
                              <input
                                value={ci.entity ?? ""}
                                onChange={(e) =>
                                  updateSectionAt(secIdx, (s) => ({
                                    ...s,
                                    compactItems: (s.compactItems ?? []).map((row, idx) =>
                                      idx === ciIdx ? { ...row, entity: e.target.value } : row,
                                    ),
                                  }))
                                }
                                placeholder="Entity"
                                className="col-span-3 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                              />
                              <input
                                value={ci.detail ?? ""}
                                onChange={(e) =>
                                  updateSectionAt(secIdx, (s) => ({
                                    ...s,
                                    compactItems: (s.compactItems ?? []).map((row, idx) =>
                                      idx === ciIdx ? { ...row, detail: e.target.value } : row,
                                    ),
                                  }))
                                }
                                placeholder="Detail"
                                className="col-span-2 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                              />
                              <input
                                value={ci.date ?? ""}
                                onChange={(e) =>
                                  updateSectionAt(secIdx, (s) => ({
                                    ...s,
                                    compactItems: (s.compactItems ?? []).map((row, idx) =>
                                      idx === ciIdx ? { ...row, date: e.target.value } : row,
                                    ),
                                  }))
                                }
                                placeholder="Year"
                                className="col-span-2 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                              />
                              <button
                                type="button"
                                onClick={() =>
                                  updateSectionAt(secIdx, (s) => ({
                                    ...s,
                                    compactItems: (s.compactItems ?? []).filter(
                                      (_, idx) => idx !== ciIdx,
                                    ),
                                  }))
                                }
                                className="col-span-1 text-xs text-destructive"
                              >
                                ×
                              </button>
                            </div>
                          ))}
                          <button
                            type="button"
                            onClick={() =>
                              updateSectionAt(secIdx, (s) => ({
                                ...s,
                                compactItems: [
                                  ...(s.compactItems ?? []),
                                  { id: `ci-${String(Date.now())}`, title: "Item", entity: "" },
                                ],
                              }))
                            }
                            className="text-[11px] font-semibold text-primary hover:underline"
                          >
                            + Add item
                          </button>
                        </div>
                      )}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-end gap-2 border-t border-border pt-3">
          <button
            type="button"
            disabled={busy}
            onClick={() => void handlePreviewSVG(doc)}
            className="inline-flex items-center gap-1.5 rounded border border-border bg-popover px-3 py-1.5 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
          >
            <Eye className="h-3.5 w-3.5" />
            Preview SVG
          </button>
          {selectedVersion !== null && (
            <>
              <button
                type="button"
                disabled={busy}
                onClick={() => void handleAskTighten()}
                className="inline-flex items-center gap-1.5 rounded border border-border bg-popover px-3 py-1.5 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
              >
                <Sparkles className="h-3.5 w-3.5" />
                Tighten with AI
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() => void handleSaveAndCompile()}
                className="inline-flex items-center gap-1.5 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
              >
                <Save className="h-3.5 w-3.5" />
                {busy ? "Compiling..." : "Save & Compile"}
              </button>
            </>
          )}
        </div>
      </section>

      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-6">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className={`badge ${fitsOnePage ? "badge-ok" : "badge-danger"}`}>
              {fitsOnePage
                ? `1 page · ${fillPercent > 0 ? `${String(Math.round(fillPercent))}% full` : "fits"} · ${resolvedDensity}`
                : `${String(pageCount)} pages · Over by ${String(Math.round(overflowPt))}pt (~${String(Math.max(1, Math.ceil(overflowPt / 11.5)))} lines)`}
            </span>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              onClick={() => setPreviewMode("svg")}
              className={`inline-flex items-center gap-1 rounded border px-2.5 py-1 text-xs font-medium ${
                previewMode === "svg"
                  ? "border-primary bg-primary text-primary-foreground"
                  : "border-border bg-popover text-popover-foreground"
              }`}
            >
              <Layers className="h-3.5 w-3.5" />
              Typst SVG
            </button>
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
              PDF
            </button>
            {selectedVersion !== null && (
              <a
                href={`/api/resumes/${encodeURIComponent(selectedVersion.id)}/pdf`}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1 rounded bg-secondary px-2.5 py-1 text-xs font-semibold text-secondary-foreground hover:opacity-90"
              >
                <Download className="h-3.5 w-3.5" />
                PDF
              </a>
            )}
          </div>
        </div>

        {renderMeta !== null && renderMeta.sectionHeights.length > 0 && (
          <div className="flex flex-wrap gap-1.5 text-[11px] text-muted-foreground">
            {renderMeta.sectionHeights.map((m) => (
              <span
                key={m.id}
                className="rounded border border-border bg-background/50 px-2 py-0.5"
              >
                {m.title}: {String(Math.round(m.heightPt))}pt
              </span>
            ))}
          </div>
        )}

        {selectedVersion?.tailoringNotes !== undefined &&
          selectedVersion.tailoringNotes.length > 0 && (
            <p className="rounded border border-border bg-background/40 px-2.5 py-1.5 text-xs text-muted-foreground">
              <strong className="text-foreground">Tailoring Notes:</strong>{" "}
              {selectedVersion.tailoringNotes}
            </p>
          )}

        {previewMode === "svg" ? (
          <div className="max-h-[42rem] space-y-3 overflow-y-auto rounded border border-border bg-muted/40 p-3">
            {svgPages.length === 0 ? (
              <p className="text-xs text-muted-foreground">
                Click &quot;Preview SVG&quot; or &quot;New from Portfolio&quot; to render Typst
                pages.
              </p>
            ) : (
              svgPages.map((svg, idx) => (
                <img
                  key={`svg-page-${String(idx + 1)}`}
                  alt={`US Letter resume page ${String(idx + 1)}`}
                  src={`data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`}
                  className="mx-auto w-full max-w-[8.5in] rounded border border-border bg-white shadow-lg"
                />
              ))
            )}
          </div>
        ) : selectedVersion === null ? (
          <p className="text-xs text-muted-foreground">Select or create a variant to view PDF.</p>
        ) : (
          <iframe
            key={`${selectedVersion.id}-${selectedVersion.updatedAt}`}
            title={`Resume PDF ${selectedVersion.slug}`}
            src={`/api/resumes/${encodeURIComponent(selectedVersion.id)}/pdf`}
            className="h-[42rem] w-full rounded border border-border bg-white"
          />
        )}
      </section>
    </div>
  );
}
