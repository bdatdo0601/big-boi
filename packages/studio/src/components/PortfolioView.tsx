import {
  AlertCircle,
  Award,
  Briefcase,
  Code2,
  Eye,
  FileCode2,
  FolderGit2,
  GraduationCap,
  HeartHandshake,
  HelpCircle,
  Images,
  Lock,
  RotateCcw,
  Save,
  Sparkles,
  User,
  Wrench,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { savePortfolio } from "../api/client.js";
import { MasterPortfolioSchema, type Artifact, type MasterPortfolio } from "../api/schema.js";
import {
  buildPublicPreview,
  createEmptyPortfolio,
  sanitizePortfolioForSave,
  validatePortfolio,
  type PortfolioSectionId,
  type PortfolioValidationIssue,
} from "../portfolio/model.js";
import {
  ArtifactsSection,
  AwardsPublicationsSection,
  BasicSection,
  CustomSection,
  EducationSection,
  FaqSection,
  InterestsReferencesSection,
  ProjectsSection,
  SkillsLanguagesSection,
  VolunteerSection,
  WorkSection,
} from "./portfolio/PortfolioSections.js";
import { PublicPreviewPanel } from "./portfolio/PublicPreviewPanel.js";

export interface PortfolioViewProps {
  readonly portfolio: MasterPortfolio | null;
  readonly artifacts: readonly Artifact[];
  readonly onRefresh: () => Promise<void>;
}

type ViewMode = "visual" | "preview" | "json";

interface SectionMeta {
  readonly id: PortfolioSectionId;
  readonly label: string;
}

const SECTION_META: readonly SectionMeta[] = [
  { id: "basic", label: "Identity & Contact" },
  { id: "custom", label: "Site Hero & Bio" },
  { id: "work", label: "Work Experience" },
  { id: "projects", label: "Projects" },
  { id: "education", label: "Education" },
  { id: "skills", label: "Skills & Languages" },
  { id: "volunteer", label: "Volunteering" },
  { id: "awards", label: "Awards & Papers" },
  { id: "interests", label: "Interests & Praise" },
  { id: "faq", label: "FAQ" },
  { id: "artifacts", label: "Artifacts & Media" },
];

function SectionIcon(props: { readonly id: PortfolioSectionId }) {
  const iconClass = "h-3.5 w-3.5 shrink-0";

  switch (props.id) {
    case "basic":
      return <User className={iconClass} />;
    case "custom":
      return <Sparkles className={iconClass} />;
    case "work":
      return <Briefcase className={iconClass} />;
    case "projects":
      return <FolderGit2 className={iconClass} />;
    case "education":
      return <GraduationCap className={iconClass} />;
    case "skills":
      return <Wrench className={iconClass} />;
    case "volunteer":
      return <HeartHandshake className={iconClass} />;
    case "awards":
      return <Award className={iconClass} />;
    case "interests":
      return <Sparkles className={iconClass} />;
    case "faq":
      return <HelpCircle className={iconClass} />;
    case "artifacts":
      return <Images className={iconClass} />;
  }
}

function sectionCount(
  portfolio: MasterPortfolio,
  id: PortfolioSectionId,
  registryCount: number,
): number | null {
  switch (id) {
    case "basic":
      return portfolio.basic.profiles.length;
    case "custom":
      return portfolio.custom.contacts.length + portfolio.custom.affiliations.length;
    case "work":
      return portfolio.work.length;
    case "projects":
      return portfolio.projects.length;
    case "education":
      return portfolio.education.length;
    case "skills":
      return portfolio.skills.length + portfolio.languages.length;
    case "volunteer":
      return portfolio.volunteer.length;
    case "awards":
      return portfolio.awards.length + portfolio.publications.length;
    case "interests":
      return portfolio.interests.length + portfolio.references.length;
    case "faq":
      return portfolio.faq.length;
    case "artifacts":
      return portfolio.artifacts.length + registryCount;
  }
}

interface RawParseResult {
  readonly portfolio: MasterPortfolio | null;
  readonly error: string | null;
}

function parseRawPortfolioJson(text: string): RawParseResult {
  try {
    const parsed = MasterPortfolioSchema.safeParse(JSON.parse(text));

    if (!parsed.success) {
      const first = parsed.error.issues[0];

      const msg =
        first !== undefined ? `${first.path.join(".")}: ${first.message}` : "Invalid schema";

      return { portfolio: null, error: msg };
    }

    return { portfolio: parsed.data, error: null };
  } catch (error) {
    return {
      portfolio: null,
      error: error instanceof Error ? error.message : "Invalid JSON syntax",
    };
  }
}

export function PortfolioView(props: PortfolioViewProps) {
  const [draft, setDraft] = useState<MasterPortfolio | null>(props.portfolio);

  const [baselineJson, setBaselineJson] = useState<string | null>(
    props.portfolio !== null ? JSON.stringify(props.portfolio) : null,
  );

  const [baselineFormattedJson, setBaselineFormattedJson] = useState<string>(
    props.portfolio !== null
      ? JSON.stringify(sanitizePortfolioForSave(props.portfolio), null, 2)
      : "",
  );

  const [rawJsonText, setRawJsonText] = useState<string>(
    props.portfolio !== null
      ? JSON.stringify(sanitizePortfolioForSave(props.portfolio), null, 2)
      : "",
  );

  const [activeSection, setActiveSection] = useState<PortfolioSectionId>("basic");
  const [viewMode, setViewMode] = useState<ViewMode>("visual");
  const [saving, setSaving] = useState(false);
  const [issuesOpen, setIssuesOpen] = useState(false);
  const [remoteUpdateAvailable, setRemoteUpdateAvailable] = useState(false);
  const [statusMessage, setStatusMessage] = useState("");
  const [errorMessage, setErrorMessage] = useState("");

  const isDirty = useMemo(() => {
    if (draft === null && baselineJson === null) {
      return false;
    }

    if (draft === null || baselineJson === null) {
      return true;
    }

    if (viewMode === "json") {
      return rawJsonText !== baselineFormattedJson;
    }

    return JSON.stringify(draft) !== baselineJson;
  }, [draft, baselineJson, baselineFormattedJson, viewMode, rawJsonText]);

  const isDirtyRef = useRef(isDirty);
  isDirtyRef.current = isDirty;

  useEffect(() => {
    const nextServerJson = props.portfolio !== null ? JSON.stringify(props.portfolio) : null;

    if (nextServerJson === baselineJson) {
      return;
    }

    const nextFormatted =
      props.portfolio !== null
        ? JSON.stringify(sanitizePortfolioForSave(props.portfolio), null, 2)
        : "";

    if (!isDirtyRef.current || draft === null) {
      setDraft(props.portfolio);
      setBaselineJson(nextServerJson);
      setBaselineFormattedJson(nextFormatted);
      setRawJsonText(nextFormatted);
      setRemoteUpdateAvailable(false);
    } else {
      setRemoteUpdateAvailable(true);
    }
  }, [props.portfolio, baselineJson, draft]);

  const rawParseStatus = useMemo(() => {
    if (viewMode !== "json") {
      return { portfolio: null, error: null };
    }

    return parseRawPortfolioJson(rawJsonText);
  }, [viewMode, rawJsonText]);

  const validationIssues = useMemo<readonly PortfolioValidationIssue[]>(() => {
    const target = viewMode === "json" ? rawParseStatus.portfolio : draft;

    if (target === null) {
      return [];
    }

    return validatePortfolio(sanitizePortfolioForSave(target));
  }, [draft, viewMode, rawParseStatus.portfolio]);

  const issueSections = useMemo(() => {
    const map: Record<string, number> = {};

    for (const issue of validationIssues) {
      map[issue.section] = (map[issue.section] ?? 0) + 1;
    }

    return map;
  }, [validationIssues]);

  const privacySummary = useMemo(() => {
    if (draft === null) {
      return null;
    }

    return buildPublicPreview(draft).redaction;
  }, [draft]);

  function handleDraftChange(next: MasterPortfolio): void {
    setDraft(next);
    setErrorMessage("");
  }

  function switchViewMode(nextMode: ViewMode): void {
    if (nextMode === viewMode) {
      return;
    }

    if (viewMode === "json" && rawParseStatus.portfolio !== null) {
      setDraft(rawParseStatus.portfolio);
    }

    if (nextMode === "json" && draft !== null) {
      setRawJsonText(JSON.stringify(sanitizePortfolioForSave(draft), null, 2));
    }

    setViewMode(nextMode);
  }

  function applyRawJsonToVisual(): void {
    const parsed = parseRawPortfolioJson(rawJsonText);

    if (parsed.portfolio === null) {
      setErrorMessage(parsed.error ?? "Invalid JSON");

      return;
    }

    setDraft(parsed.portfolio);
    setErrorMessage("");
    setStatusMessage("Applied JSON to Visual Editor");
    setViewMode("visual");
  }

  function handleDiscard(): void {
    const formatted =
      props.portfolio !== null
        ? JSON.stringify(sanitizePortfolioForSave(props.portfolio), null, 2)
        : "";

    setDraft(props.portfolio);
    setBaselineJson(props.portfolio !== null ? JSON.stringify(props.portfolio) : null);
    setBaselineFormattedJson(formatted);
    setRawJsonText(formatted);
    setRemoteUpdateAvailable(false);
    setErrorMessage("");
    setStatusMessage("Discarded unsaved edits");
  }

  function handleReloadRemote(): void {
    const nextServerJson = props.portfolio !== null ? JSON.stringify(props.portfolio) : null;

    const formatted =
      props.portfolio !== null
        ? JSON.stringify(sanitizePortfolioForSave(props.portfolio), null, 2)
        : "";

    setDraft(props.portfolio);
    setBaselineJson(nextServerJson);
    setBaselineFormattedJson(formatted);
    setRawJsonText(formatted);
    setRemoteUpdateAvailable(false);
    setErrorMessage("");
    setStatusMessage("Loaded latest portfolio from server");
  }

  const handleSave = useCallback(async () => {
    if (saving) {
      return;
    }

    let sourcePortfolio = draft;

    if (viewMode === "json") {
      const parsed = parseRawPortfolioJson(rawJsonText);

      if (parsed.portfolio === null) {
        setErrorMessage(parsed.error ?? "Cannot save invalid JSON");

        return;
      }

      sourcePortfolio = parsed.portfolio;
    }

    if (sourcePortfolio === null) {
      return;
    }

    const sanitized = sanitizePortfolioForSave(sourcePortfolio);
    const issues = validatePortfolio(sanitized);

    if (issues.length > 0) {
      setIssuesOpen(true);
      const firstIssue = issues[0];

      if (firstIssue !== undefined) {
        setActiveSection(firstIssue.section);
        setErrorMessage(
          `Fix ${String(issues.length)} schema issue${issues.length === 1 ? "" : "s"} before saving (${firstIssue.path}: ${firstIssue.message}).`,
        );
      }

      return;
    }

    setSaving(true);
    setStatusMessage("");
    setErrorMessage("");

    try {
      const payload = MasterPortfolioSchema.parse({
        ...sanitized,
        updatedAt: new Date().toISOString(),
      });

      await savePortfolio(payload);
      const savedJson = JSON.stringify(payload);
      const savedFormatted = JSON.stringify(payload, null, 2);
      setDraft(payload);
      setBaselineJson(savedJson);
      setBaselineFormattedJson(savedFormatted);
      setRawJsonText(savedFormatted);
      setRemoteUpdateAvailable(false);
      await props.onRefresh();
      setStatusMessage("Saved master portfolio");
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : "Failed saving portfolio");
    } finally {
      setSaving(false);
    }
  }, [draft, props, rawJsonText, saving, viewMode]);

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent): void {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "s") {
        event.preventDefault();
        void handleSave();
      }
    }

    window.addEventListener("keydown", onKeyDown);

    return () => {
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [handleSave]);

  if (draft === null) {
    return (
      <section className="space-y-4 rounded-lg border border-border bg-card p-6 text-center shadow-md">
        <h2 className="text-base font-bold text-primary">No Master Portfolio Yet</h2>
        <p className="mx-auto max-w-lg text-xs text-muted-foreground">
          Initialize a blank Master Portfolio schema to edit your profile, work history, projects,
          private brag evidence, and FAQ in Studio.
        </p>
        <button
          type="button"
          onClick={() => {
            const empty = createEmptyPortfolio();
            setDraft(empty);
            setRawJsonText(JSON.stringify(empty, null, 2));
          }}
          className="inline-flex items-center gap-1.5 rounded bg-primary px-4 py-2 text-xs font-semibold text-primary-foreground hover:opacity-90"
        >
          <Sparkles className="h-3.5 w-3.5" />
          Create Blank Master Portfolio
        </button>
      </section>
    );
  }

  return (
    <div className="space-y-4">
      <header className="sticky top-2 z-10 space-y-2 rounded-lg border border-border bg-card/95 p-3 shadow-md backdrop-blur">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <h2 className="text-sm font-bold text-primary">Master Portfolio</h2>
            <span className="rounded border border-border bg-popover px-1.5 py-0.5 font-mono text-[10px] text-popover-foreground">
              v{draft.schemaVersion}
            </span>
            <span className="text-[11px] text-muted-foreground">
              Updated {draft.updatedAt.slice(0, 10)}
            </span>
            {isDirty ? (
              <span className="rounded border border-primary bg-primary/15 px-2 py-0.5 text-[10px] font-semibold text-primary">
                Unsaved edits
              </span>
            ) : (
              <span className="rounded border border-success bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-input">
                Synced
              </span>
            )}
            {validationIssues.length > 0 && (
              <button
                type="button"
                onClick={() => setIssuesOpen((prev) => !prev)}
                className="inline-flex items-center gap-1 rounded border border-destructive bg-destructive/15 px-2 py-0.5 text-[10px] font-semibold text-destructive"
              >
                <AlertCircle className="h-3 w-3" />
                {String(validationIssues.length)} issue
                {validationIssues.length === 1 ? "" : "s"}
              </button>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <div className="inline-flex rounded border border-border bg-popover p-0.5">
              <button
                type="button"
                onClick={() => switchViewMode("visual")}
                className={`inline-flex items-center gap-1 rounded px-2.5 py-1 text-xs font-semibold ${
                  viewMode === "visual"
                    ? "bg-primary text-primary-foreground"
                    : "text-popover-foreground hover:text-primary"
                }`}
              >
                <Code2 className="h-3.5 w-3.5" />
                Visual
              </button>
              <button
                type="button"
                onClick={() => switchViewMode("preview")}
                className={`inline-flex items-center gap-1 rounded px-2.5 py-1 text-xs font-semibold ${
                  viewMode === "preview"
                    ? "bg-primary text-primary-foreground"
                    : "text-popover-foreground hover:text-primary"
                }`}
              >
                <Eye className="h-3.5 w-3.5" />
                Public Preview
              </button>
              <button
                type="button"
                onClick={() => switchViewMode("json")}
                className={`inline-flex items-center gap-1 rounded px-2.5 py-1 text-xs font-semibold ${
                  viewMode === "json"
                    ? "bg-primary text-primary-foreground"
                    : "text-popover-foreground hover:text-primary"
                }`}
              >
                <FileCode2 className="h-3.5 w-3.5" />
                Raw JSON
              </button>
            </div>

            {isDirty && (
              <button
                type="button"
                disabled={saving}
                onClick={handleDiscard}
                className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2.5 py-1.5 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
              >
                <RotateCcw className="h-3.5 w-3.5" />
                Discard
              </button>
            )}

            <button
              type="button"
              disabled={saving}
              onClick={() => {
                void handleSave();
              }}
              className="inline-flex items-center gap-1.5 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
            >
              <Save className="h-3.5 w-3.5" />
              {saving ? "Saving..." : "Save Portfolio"}
            </button>
          </div>
        </div>

        {remoteUpdateAvailable && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded border border-primary bg-popover px-3 py-2 text-xs text-input">
            <span>
              Portfolio changed on the server while you had unsaved edits. Reload remote version or
              keep editing.
            </span>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={handleReloadRemote}
                className="rounded bg-primary px-2.5 py-1 text-[11px] font-semibold text-primary-foreground"
              >
                Reload Remote Version
              </button>
              <button
                type="button"
                onClick={() => setRemoteUpdateAvailable(false)}
                className="rounded border border-border bg-card px-2.5 py-1 text-[11px] font-semibold text-input"
              >
                Dismiss
              </button>
            </div>
          </div>
        )}

        {statusMessage.length > 0 && (
          <p className="break-words rounded border border-success bg-popover px-3 py-1.5 text-xs text-input [overflow-wrap:anywhere]">
            {statusMessage}
          </p>
        )}

        {errorMessage.length > 0 && (
          <p className="break-words rounded border border-destructive bg-popover px-3 py-1.5 text-xs text-destructive [overflow-wrap:anywhere]">
            {errorMessage}
          </p>
        )}

        {issuesOpen && validationIssues.length > 0 && (
          <div className="max-h-40 space-y-1 overflow-y-auto rounded border border-destructive/60 bg-background p-2.5 text-xs">
            {validationIssues.map((issue, idx) => (
              <button
                key={`${issue.path}-${String(idx)}`}
                type="button"
                onClick={() => {
                  setActiveSection(issue.section);
                  setViewMode("visual");
                }}
                className="flex w-full items-center justify-between gap-2 rounded px-2 py-1 text-left hover:bg-popover"
              >
                <span className="font-mono text-[11px] text-destructive">{issue.path}</span>
                <span className="truncate text-[11px] text-input">{issue.message}</span>
              </button>
            ))}
          </div>
        )}
      </header>

      {viewMode === "visual" && (
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
          <aside className="min-w-0 space-y-3 lg:col-span-3">
            <nav className="space-y-1 rounded-lg border border-border bg-card p-2 shadow-sm">
              {SECTION_META.map((sec) => {
                const count = sectionCount(draft, sec.id, props.artifacts.length);
                const errCount = issueSections[sec.id] ?? 0;
                const active = activeSection === sec.id;

                return (
                  <button
                    key={sec.id}
                    type="button"
                    onClick={() => setActiveSection(sec.id)}
                    className={`flex w-full items-center justify-between gap-2 rounded px-2.5 py-2 text-left text-xs font-semibold transition-colors ${
                      active
                        ? "bg-muted text-primary"
                        : "text-input hover:bg-popover/80 hover:text-primary"
                    }`}
                  >
                    <span className="flex min-w-0 items-center gap-2">
                      <SectionIcon id={sec.id} />
                      <span className="truncate">{sec.label}</span>
                    </span>
                    <span className="flex shrink-0 items-center gap-1.5">
                      {errCount > 0 && (
                        <span
                          title={`${String(errCount)} validation issue(s)`}
                          className="h-2 w-2 rounded-full bg-destructive"
                        />
                      )}
                      {count !== null && (
                        <span className="rounded bg-popover px-1.5 py-0.5 font-mono text-[10px] text-popover-foreground">
                          {String(count)}
                        </span>
                      )}
                    </span>
                  </button>
                );
              })}
            </nav>

            {privacySummary !== null && (
              <div className="space-y-1.5 rounded-lg border border-border bg-card p-3 text-xs shadow-sm">
                <div className="flex items-center gap-1.5 font-bold text-primary">
                  <Lock className="h-3.5 w-3.5" />
                  Privacy Boundary
                </div>
                <p className="text-[11px] text-muted-foreground">
                  {String(privacySummary.hiddenEntriesCount)} private entries,{" "}
                  {String(privacySummary.strippedEvidenceCount)} brag evidence items, and{" "}
                  {String(privacySummary.strippedPiiFields.length)} PII fields stay off the public
                  site.
                </p>
              </div>
            )}
          </aside>

          <section className="min-w-0 lg:col-span-9">
            {activeSection === "basic" && (
              <BasicSection
                portfolio={draft}
                registryArtifacts={props.artifacts}
                onChange={handleDraftChange}
                onRefresh={props.onRefresh}
              />
            )}
            {activeSection === "custom" && (
              <CustomSection
                portfolio={draft}
                registryArtifacts={props.artifacts}
                onChange={handleDraftChange}
                onRefresh={props.onRefresh}
              />
            )}
            {activeSection === "work" && (
              <WorkSection
                portfolio={draft}
                registryArtifacts={props.artifacts}
                onChange={handleDraftChange}
                onRefresh={props.onRefresh}
              />
            )}
            {activeSection === "projects" && (
              <ProjectsSection
                portfolio={draft}
                registryArtifacts={props.artifacts}
                onChange={handleDraftChange}
                onRefresh={props.onRefresh}
              />
            )}
            {activeSection === "education" && (
              <EducationSection
                portfolio={draft}
                registryArtifacts={props.artifacts}
                onChange={handleDraftChange}
                onRefresh={props.onRefresh}
              />
            )}
            {activeSection === "skills" && (
              <SkillsLanguagesSection
                portfolio={draft}
                registryArtifacts={props.artifacts}
                onChange={handleDraftChange}
                onRefresh={props.onRefresh}
              />
            )}
            {activeSection === "volunteer" && (
              <VolunteerSection
                portfolio={draft}
                registryArtifacts={props.artifacts}
                onChange={handleDraftChange}
                onRefresh={props.onRefresh}
              />
            )}
            {activeSection === "awards" && (
              <AwardsPublicationsSection
                portfolio={draft}
                registryArtifacts={props.artifacts}
                onChange={handleDraftChange}
                onRefresh={props.onRefresh}
              />
            )}
            {activeSection === "interests" && (
              <InterestsReferencesSection
                portfolio={draft}
                registryArtifacts={props.artifacts}
                onChange={handleDraftChange}
                onRefresh={props.onRefresh}
              />
            )}
            {activeSection === "faq" && (
              <FaqSection
                portfolio={draft}
                registryArtifacts={props.artifacts}
                onChange={handleDraftChange}
                onRefresh={props.onRefresh}
              />
            )}
            {activeSection === "artifacts" && (
              <ArtifactsSection
                portfolio={draft}
                registryArtifacts={props.artifacts}
                onChange={handleDraftChange}
                onRefresh={props.onRefresh}
              />
            )}
          </section>
        </div>
      )}

      {viewMode === "preview" && <PublicPreviewPanel portfolio={draft} />}

      {viewMode === "json" && (
        <section className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-md">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h3 className="text-sm font-bold text-primary">Raw MasterPortfolio JSON</h3>
              <p className="text-xs text-muted-foreground">
                Edit raw JSON directly or apply it back to the Visual Editor.
              </p>
            </div>
            <button
              type="button"
              disabled={rawParseStatus.portfolio === null}
              onClick={applyRawJsonToVisual}
              className="rounded bg-secondary px-3 py-1.5 text-xs font-semibold text-secondary-foreground hover:opacity-90 disabled:opacity-50"
            >
              Apply JSON to Visual Editor
            </button>
          </div>

          {rawParseStatus.error !== null && (
            <p className="break-words rounded border border-destructive bg-popover px-3 py-1.5 text-xs text-destructive [overflow-wrap:anywhere]">
              {rawParseStatus.error}
            </p>
          )}

          <textarea
            value={rawJsonText}
            onChange={(e) => setRawJsonText(e.target.value)}
            rows={26}
            className="w-full rounded border border-border bg-popover p-3 font-mono text-xs leading-relaxed text-popover-foreground focus:border-primary focus:outline-none"
          />
        </section>
      )}
    </div>
  );
}
