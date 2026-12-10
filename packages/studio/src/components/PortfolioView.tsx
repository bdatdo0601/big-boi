import { Save, Upload } from "lucide-react";
import { useState } from "react";

import { savePortfolio, uploadArtifact } from "../api/client.js";
import { MasterPortfolioSchema, type Artifact, type MasterPortfolio } from "../api/schema.js";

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
      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-7">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0 flex-1">
            <h2 className="text-sm font-bold text-primary">Master Portfolio &amp; Evidence</h2>
            <p className="text-xs text-muted-foreground">
              Includes private phone, address, and brag evidence (stripped automatically on
              publish).
            </p>
          </div>
          <button
            type="button"
            onClick={() => void handleSavePortfolio()}
            className="inline-flex shrink-0 items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
          >
            <Save className="h-3.5 w-3.5" />
            Save JSON
          </button>
        </div>

        {statusMessage.length > 0 && (
          <p className="break-words rounded border border-border bg-popover px-3 py-1.5 text-xs text-input [overflow-wrap:anywhere]">
            {statusMessage}
          </p>
        )}

        <textarea
          value={jsonText}
          onChange={(e) => setJsonText(e.target.value)}
          rows={22}
          placeholder="Paste or edit MasterPortfolio JSON..."
          className="w-full rounded border border-border bg-popover p-3 font-mono text-xs text-popover-foreground"
        />
      </section>

      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-5">
        <h2 className="text-sm font-bold text-primary">Artifacts Registry</h2>
        <div className="space-y-2 rounded border border-border bg-popover/50 p-3">
          <input
            value={artifactTitle}
            onChange={(e) => setArtifactTitle(e.target.value)}
            placeholder="Artifact title"
            className="w-full rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
          />
          <div className="flex flex-wrap items-center gap-2">
            <select
              value={artifactVisibility}
              onChange={(e) =>
                setArtifactVisibility(e.target.value === "public" ? "public" : "private")
              }
              className="rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
            >
              <option value="private">Private</option>
              <option value="public">Public</option>
            </select>
            <input
              type="file"
              onChange={(e) => setSelectedFile(e.target.files?.[0] ?? null)}
              className="min-w-0 flex-1 text-xs text-input"
            />
          </div>
          <button
            type="button"
            onClick={() => void handleUploadArtifact()}
            className="inline-flex items-center gap-1 rounded bg-secondary px-3 py-1.5 text-xs font-semibold text-secondary-foreground hover:opacity-90"
          >
            <Upload className="h-3.5 w-3.5" />
            Upload Artifact
          </button>
        </div>

        <div className="max-h-96 space-y-2 overflow-y-auto overflow-x-hidden">
          {props.artifacts.map((art) => (
            <div
              key={art.id}
              className="flex min-w-0 items-center justify-between gap-2 overflow-hidden rounded border border-border bg-background/60 px-3 py-2 text-xs"
            >
              <div className="min-w-0 flex-1">
                <p className="break-words font-semibold text-input [overflow-wrap:anywhere]">
                  {art.title}
                </p>
                <p
                  title={art.assetKey}
                  className="truncate font-mono text-[11px] text-muted-foreground"
                >
                  {art.assetKey}
                </p>
              </div>
              <span className="shrink-0 rounded border border-border bg-popover px-1.5 py-0.5 text-[10px] text-popover-foreground">
                {art.visibility}
              </span>
            </div>
          ))}
        </div>
      </section>
    </div>
  );
}
