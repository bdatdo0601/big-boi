import type {
  Artifact,
  MasterPortfolio,
  PostDocument,
  PublicEvent,
  Reference,
  ResumeVersion,
} from "@big-boi/schema";
import {
  Bookmark,
  Briefcase,
  FileText,
  Lock,
  MessageSquare,
  Rocket,
  ScrollText,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";

import {
  getAuthStatus,
  getPortfolio,
  listArtifacts,
  listPosts,
  listPublicEventsPreview,
  listReferences,
  listResumes,
  publishSiteNow,
  type AuthMeResponse,
} from "./api/client.js";
import { AssistantPanel } from "./components/AssistantPanel.js";
import { BlogEditorView } from "./components/BlogEditorView.js";
import { PortfolioView } from "./components/PortfolioView.js";
import { ReferencesEventsView } from "./components/ReferencesEventsView.js";
import { ResumeStudioView } from "./components/ResumeStudioView.js";

type StudioTab = "posts" | "portfolio" | "resumes" | "references";

export function App() {
  const [auth, setAuth] = useState<AuthMeResponse | null>(null);
  const [authChecked, setAuthChecked] = useState(false);
  const [activeTab, setActiveTab] = useState<StudioTab>("posts");
  const [assistantOpen, setAssistantOpen] = useState(false);
  const [sseConnected, setSseConnected] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [statusBanner, setStatusBanner] = useState<string>("");
  const [statusError, setStatusError] = useState<string>("");

  const [posts, setPosts] = useState<PostDocument[]>([]);
  const [portfolio, setPortfolio] = useState<MasterPortfolio | null>(null);
  const [artifacts, setArtifacts] = useState<Artifact[]>([]);
  const [resumes, setResumes] = useState<ResumeVersion[]>([]);
  const [references, setReferences] = useState<Reference[]>([]);
  const [events, setEvents] = useState<PublicEvent[]>([]);

  const refreshAll = useCallback(async () => {
    const [nextPosts, nextPortfolio, nextArtifacts, nextResumes, nextRefs, nextEvents] =
      await Promise.all([
        listPosts(),
        getPortfolio(),
        listArtifacts(),
        listResumes(),
        listReferences(),
        listPublicEventsPreview(),
      ]);

    setPosts(nextPosts);
    setPortfolio(nextPortfolio);
    setArtifacts(nextArtifacts);
    setResumes(nextResumes);
    setReferences(nextRefs);
    setEvents(nextEvents);
  }, []);

  useEffect(() => {
    void getAuthStatus().then((status) => {
      setAuth(status);
      setAuthChecked(true);

      if (status !== null) {
        void refreshAll();
      }
    });
  }, [refreshAll]);

  useEffect(() => {
    if (auth === null) {
      return;
    }

    const source = new EventSource("/api/sse");
    source.addEventListener("ready", () => setSseConnected(true));
    source.addEventListener("post.updated", () => void refreshAll());
    source.addEventListener("reference.saved", () => void refreshAll());
    source.addEventListener("portfolio.updated", () => void refreshAll());
    source.addEventListener("resume.generated", () => void refreshAll());
    source.addEventListener("site.published", () => void refreshAll());
    source.onerror = () => setSseConnected(false);

    return () => source.close();
  }, [auth, refreshAll]);

  async function handlePublish() {
    setPublishing(true);
    setStatusBanner("");
    setStatusError("");

    try {
      const outcome = await publishSiteNow();
      setStatusBanner(
        `Published ${String(outcome.bundle.exportedPosts)} posts, ${String(outcome.bundle.exportedDocs)} docs, ${String(outcome.bundle.exportedReferences)} refs (${String(outcome.uploadedFiles)} files${outcome.invalidated ? ", CloudFront invalidated" : ""}).`,
      );
      await refreshAll();
    } catch (error) {
      setStatusError(error instanceof Error ? error.message : String(error));
    } finally {
      setPublishing(false);
    }
  }

  if (!authChecked) {
    return (
      <main className="flex min-h-screen items-center justify-center text-sm text-slate-400">
        Checking Pocket ID session...
      </main>
    );
  }

  if (auth === null) {
    return (
      <main className="flex min-h-screen flex-col items-center justify-center gap-4 p-6">
        <Lock className="h-8 w-8 text-emerald-400" />
        <h1 className="text-xl font-semibold">Big Boi Private Studio</h1>
        <p className="text-sm text-slate-400">
          Authenticate with your Passkey via Pocket ID on the Fleet mesh.
        </p>
        <a
          href="/auth/login"
          className="rounded bg-emerald-600 px-4 py-2 text-sm font-medium text-white hover:bg-emerald-500"
        >
          Sign in with Pocket ID
        </a>
      </main>
    );
  }

  const fleetUrl = auth.fleetUrl;

  return (
    <div className="min-h-screen overflow-x-hidden bg-slate-950 text-slate-100">
      <header className="border-b border-slate-800 bg-slate-950/90 px-4 py-3">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <span className="text-base font-bold tracking-tight text-slate-100">
              Big Boi Studio
            </span>
            <span
              className={`rounded-full px-2 py-0.5 text-[11px] ${
                sseConnected ? "bg-emerald-950 text-emerald-300" : "bg-slate-800 text-slate-400"
              }`}
            >
              {sseConnected ? "Live SSE" : "Connecting"}
            </span>
          </div>

          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => setAssistantOpen((prev) => !prev)}
              className="inline-flex items-center gap-1.5 rounded border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs font-medium text-slate-200 hover:bg-slate-800"
            >
              <MessageSquare className="h-3.5 w-3.5 text-emerald-400" />
              Fleet Assistant
            </button>
            <button
              type="button"
              disabled={publishing}
              onClick={() => void handlePublish()}
              className="inline-flex items-center gap-1.5 rounded bg-emerald-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-emerald-500 disabled:opacity-50"
            >
              <Rocket className="h-3.5 w-3.5" />
              {publishing ? "Publishing..." : "Publish Public Site"}
            </button>
          </div>
        </div>
      </header>

      <nav className="border-b border-slate-800 bg-slate-900/40 px-4">
        <div className="mx-auto flex max-w-7xl gap-2 overflow-x-auto py-2">
          <button
            type="button"
            onClick={() => setActiveTab("posts")}
            className={`inline-flex items-center gap-1.5 rounded px-3 py-1.5 text-xs font-medium ${
              activeTab === "posts"
                ? "bg-slate-800 text-emerald-300"
                : "text-slate-400 hover:text-slate-200"
            }`}
          >
            <FileText className="h-3.5 w-3.5" />
            Posts &amp; Thoughts
          </button>
          <button
            type="button"
            onClick={() => setActiveTab("portfolio")}
            className={`inline-flex items-center gap-1.5 rounded px-3 py-1.5 text-xs font-medium ${
              activeTab === "portfolio"
                ? "bg-slate-800 text-emerald-300"
                : "text-slate-400 hover:text-slate-200"
            }`}
          >
            <Briefcase className="h-3.5 w-3.5" />
            Portfolio &amp; Artifacts
          </button>
          <button
            type="button"
            onClick={() => setActiveTab("resumes")}
            className={`inline-flex items-center gap-1.5 rounded px-3 py-1.5 text-xs font-medium ${
              activeTab === "resumes"
                ? "bg-slate-800 text-emerald-300"
                : "text-slate-400 hover:text-slate-200"
            }`}
          >
            <ScrollText className="h-3.5 w-3.5" />
            A4 Resume Studio
          </button>
          <button
            type="button"
            onClick={() => setActiveTab("references")}
            className={`inline-flex items-center gap-1.5 rounded px-3 py-1.5 text-xs font-medium ${
              activeTab === "references"
                ? "bg-slate-800 text-emerald-300"
                : "text-slate-400 hover:text-slate-200"
            }`}
          >
            <Bookmark className="h-3.5 w-3.5" />
            References &amp; Events
          </button>
        </div>
      </nav>

      <main className="mx-auto max-w-7xl space-y-4 p-4">
        {statusBanner.length > 0 && (
          <div className="break-words rounded border border-emerald-700 bg-emerald-950/60 px-3 py-2 text-xs text-emerald-200 [overflow-wrap:anywhere]">
            {statusBanner}
          </div>
        )}
        {statusError.length > 0 && (
          <div className="break-words rounded border border-rose-700 bg-rose-950/60 px-3 py-2 text-xs text-rose-200 [overflow-wrap:anywhere]">
            {statusError}
          </div>
        )}

        {activeTab === "posts" && <BlogEditorView posts={posts} onRefresh={refreshAll} />}
        {activeTab === "portfolio" && (
          <PortfolioView portfolio={portfolio} artifacts={artifacts} onRefresh={refreshAll} />
        )}
        {activeTab === "resumes" && <ResumeStudioView resumes={resumes} onRefresh={refreshAll} />}
        {activeTab === "references" && (
          <ReferencesEventsView references={references} events={events} onRefresh={refreshAll} />
        )}
      </main>

      <AssistantPanel
        open={assistantOpen}
        fleetUrl={fleetUrl}
        onClose={() => setAssistantOpen(false)}
      />
    </div>
  );
}
