import { MasterPortfolioSchema, type Artifact, type MasterPortfolio } from "@big-boi/schema";
import { Save, Upload } from "lucide-react";
import { useState } from "react";

import { savePortfolio, uploadArtifact } from "../api/client.js";

export interface PortfolioViewProps {
  readonly portfolio: MasterPortfolio | null;
  readonly artifacts: readonly Artifact[];
  readonly onRefresh: () => Promise<void>;
}

export function PortfolioView(props: PortfolioViewProps) {
  const [jsonText, setJsonText] = useState(
    props.portfolio !== null ? JSON.stringify(props.portfolio, null, 2) : "",
  );

  const [statusMessage, setStatusMessage] = useState<string>("");
  const [artifactTitle, setArtifactTitle] = useState("");
  const [artifactVisibility, setArtifactVisibility] = useState<"private" | "public">("private");
  const [selectedFile, setSelectedFile] = useState<File | null>(null);

  async function handleSavePortfolio() {
    try {
      const parsed = MasterPortfolioSchema.parse(JSON.parse(jsonText));
      await savePortfolio({ ...parsed, updatedAt: new Date().toISOString() });
      await props.onRefresh();
      setStatusMessage("Saved master portfolio");
    } catch (error) {
      setStatusMessage(error instanceof Error ? error.message : "Failed saving portfolio");
    }
  }

  async function handleUploadArtifact() {
    if (selectedFile === null || artifactTitle.trim().length === 0) {
      return;
    }

    await uploadArtifact({
      title: artifactTitle.trim(),
      kind: "image",
      visibility: artifactVisibility,
      file: selectedFile,
    });
    setArtifactTitle("");
    setSelectedFile(null);
    await props.onRefresh();
  }

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-slate-800 bg-slate-900/50 p-4 lg:col-span-7">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            <h2 className="text-sm font-semibold text-slate-100">
              Master Portfolio &amp; Evidence
            </h2>
            <p className="text-xs text-slate-400">
              Includes private phone, address, and brag evidence (stripped automatically on
              publish).
            </p>
          </div>
          <button
            type="button"
            onClick={() => void handleSavePortfolio()}
            className="inline-flex shrink-0 items-center gap-1 rounded bg-emerald-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-emerald-500"
          >
            <Save className="h-3.5 w-3.5" />
            Save JSON
          </button>
        </div>

        {statusMessage.length > 0 && (
          <p className="break-words rounded border border-slate-700 bg-slate-950 px-3 py-1.5 text-xs text-emerald-300 [overflow-wrap:anywhere]">
            {statusMessage}
          </p>
        )}

        <textarea
          value={jsonText}
          onChange={(e) => setJsonText(e.target.value)}
          rows={22}
          placeholder="Paste or edit MasterPortfolio JSON..."
          className="w-full rounded border border-slate-700 bg-slate-950 p-3 font-mono text-xs text-slate-100"
        />
      </section>

      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-slate-800 bg-slate-900/50 p-4 lg:col-span-5">
        <h2 className="text-sm font-semibold text-slate-100">Artifacts Registry</h2>
        <div className="space-y-2 rounded border border-slate-800 bg-slate-950/60 p-3">
          <input
            value={artifactTitle}
            onChange={(e) => setArtifactTitle(e.target.value)}
            placeholder="Artifact title"
            className="w-full rounded border border-slate-700 bg-slate-950 px-2.5 py-1.5 text-xs text-slate-100"
          />
          <div className="flex flex-wrap items-center gap-2">
            <select
              value={artifactVisibility}
              onChange={(e) =>
                setArtifactVisibility(e.target.value === "public" ? "public" : "private")
              }
              className="rounded border border-slate-700 bg-slate-950 px-2 py-1 text-xs text-slate-100"
            >
              <option value="private">Private</option>
              <option value="public">Public</option>
            </select>
            <input
              type="file"
              onChange={(e) => setSelectedFile(e.target.files?.[0] ?? null)}
              className="min-w-0 flex-1 text-xs text-slate-300"
            />
          </div>
          <button
            type="button"
            onClick={() => void handleUploadArtifact()}
            className="inline-flex items-center gap-1 rounded bg-slate-800 px-3 py-1.5 text-xs font-medium text-slate-100 hover:bg-slate-700"
          >
            <Upload className="h-3.5 w-3.5" />
            Upload Artifact
          </button>
        </div>

        <div className="max-h-96 space-y-2 overflow-y-auto overflow-x-hidden">
          {props.artifacts.map((art) => (
            <div
              key={art.id}
              className="flex min-w-0 items-center justify-between gap-2 overflow-hidden rounded border border-slate-800 bg-slate-950/60 px-3 py-2 text-xs"
            >
              <div className="min-w-0 flex-1">
                <p className="break-words font-medium text-slate-100 [overflow-wrap:anywhere]">
                  {art.title}
                </p>
                <p title={art.assetKey} className="truncate font-mono text-[11px] text-slate-400">
                  {art.assetKey}
                </p>
              </div>
              <span className="shrink-0 rounded border border-slate-700 px-1.5 py-0.5 text-[10px] text-slate-300">
                {art.visibility}
              </span>
            </div>
          ))}
        </div>
      </section>
    </div>
  );
}
