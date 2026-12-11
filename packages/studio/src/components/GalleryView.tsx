import {
  Check,
  Copy,
  Eye,
  EyeOff,
  ImagePlus,
  Pencil,
  Sparkles,
  Trash2,
  Upload,
  X,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";

import {
  artifactFileUrl,
  deleteArtifact,
  deriveImageTitle,
  IMAGE_FILE_ACCEPT,
  isHeicFile,
  runMediaGC,
  updateArtifact,
  uploadArtifact,
  type MediaGCReport,
} from "../api/client.js";
import type { Artifact } from "../api/schema.js";
import { removeQueuedUploadById, validateGalleryUploadFile } from "../lib/galleryUpload.js";

export interface GalleryViewProps {
  readonly artifacts: readonly Artifact[];
  readonly onRefresh: () => Promise<void>;
}

type GalleryFilter = "gallery" | "all" | "public" | "private";

interface QueuedUpload {
  readonly id: string;
  readonly file: File;
  readonly previewUrl: string;
}

export function GalleryView(props: GalleryViewProps) {
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const queuedUrlsRef = useRef<string[]>([]);
  const copiedTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const [queue, setQueue] = useState<QueuedUpload[]>([]);
  const [failedPreviewIds, setFailedPreviewIds] = useState<ReadonlySet<string>>(() => new Set());
  const [titleInput, setTitleInput] = useState("");
  const [captionInput, setCaptionInput] = useState("");
  const [visibilityInput, setVisibilityInput] = useState<"public" | "private">("public");
  const [includeInGallery, setIncludeInGallery] = useState(true);
  const [dragOver, setDragOver] = useState(false);

  const [uploading, setUploading] = useState(false);
  const [uploadProgress, setUploadProgress] = useState("");
  const [gcRunning, setGcRunning] = useState(false);
  const [gcReport, setGcReport] = useState<MediaGCReport | null>(null);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [statusMessage, setStatusMessage] = useState("");
  const [errorMessage, setErrorMessage] = useState("");

  const [filter, setFilter] = useState<GalleryFilter>("gallery");
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editTitle, setEditTitle] = useState("");
  const [editCaption, setEditCaption] = useState("");
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [previewArtifact, setPreviewArtifact] = useState<Artifact | null>(null);

  useEffect(() => {
    const nextUrls: string[] = [];

    for (const item of queue) {
      nextUrls.push(item.previewUrl);
    }

    queuedUrlsRef.current = nextUrls;
  }, [queue]);

  useEffect(() => {
    return () => {
      if (copiedTimerRef.current !== null) {
        clearTimeout(copiedTimerRef.current);
      }

      for (const url of queuedUrlsRef.current) {
        URL.revokeObjectURL(url);
      }
    };
  }, []);

  useEffect(() => {
    if (previewArtifact === null) {
      return;
    }

    const onKeyDown = (event: KeyboardEvent): void => {
      if (event.key === "Escape") {
        setPreviewArtifact(null);
      }
    };

    window.addEventListener("keydown", onKeyDown);

    return () => {
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [previewArtifact]);

  const imageArtifacts = useMemo(() => {
    const images: Artifact[] = [];

    for (const art of props.artifacts) {
      if (art.kind === "image") {
        images.push(art);
      }
    }

    return images;
  }, [props.artifacts]);

  const counts = useMemo(() => {
    let galleryCount = 0;
    let publicCount = 0;
    let privateCount = 0;

    for (const art of imageArtifacts) {
      if (art.gallery === true) {
        galleryCount += 1;
      }

      if (art.visibility === "public") {
        publicCount += 1;
      } else {
        privateCount += 1;
      }
    }

    return {
      all: imageArtifacts.length,
      gallery: galleryCount,
      public: publicCount,
      private: privateCount,
    };
  }, [imageArtifacts]);

  const filteredArtifacts = useMemo(() => {
    const out: Artifact[] = [];

    for (const art of imageArtifacts) {
      if (filter === "gallery" && art.gallery !== true) {
        continue;
      }

      if (filter === "public" && art.visibility !== "public") {
        continue;
      }

      if (filter === "private" && art.visibility !== "private") {
        continue;
      }

      out.push(art);
    }

    return out;
  }, [imageArtifacts, filter]);

  function addFilesToQueue(fileList: FileList | null): void {
    if (fileList === null || fileList.length === 0) {
      return;
    }

    const nextItems: QueuedUpload[] = [];
    const rejected: string[] = [];

    for (const file of Array.from(fileList)) {
      const check = validateGalleryUploadFile(file);

      if (!check.valid) {
        rejected.push(`${file.name} (${check.reason})`);
        continue;
      }

      const id = `${file.name}-${String(file.size)}-${String(file.lastModified)}-${String(Math.random())}`;
      nextItems.push({
        id,
        file,
        previewUrl: URL.createObjectURL(file),
      });
    }

    if (nextItems.length > 0) {
      setQueue((prev) => [...prev, ...nextItems]);
    }

    if (rejected.length > 0) {
      setErrorMessage(`Skipped invalid file(s): ${rejected.join(", ")}.`);
    } else {
      setErrorMessage("");
    }
  }

  function removeQueuedItem(id: string): void {
    setQueue((prev) => {
      for (const item of prev) {
        if (item.id === id) {
          URL.revokeObjectURL(item.previewUrl);
        }
      }

      return removeQueuedUploadById(prev, id);
    });
    setFailedPreviewIds((prev) => {
      if (!prev.has(id)) {
        return prev;
      }

      const next = new Set(prev);
      next.delete(id);

      return next;
    });
  }

  function clearQueue(): void {
    setQueue((prev) => {
      for (const item of prev) {
        URL.revokeObjectURL(item.previewUrl);
      }

      return [];
    });
    setFailedPreviewIds(new Set());

    if (fileInputRef.current !== null) {
      fileInputRef.current.value = "";
    }
  }

  async function handleUploadQueue(): Promise<void> {
    if (queue.length === 0 || uploading) {
      return;
    }

    const itemsToUpload = [...queue];
    const totalCount = itemsToUpload.length;
    const singleItemTitle = totalCount === 1 ? titleInput.trim() : "";
    const resolvedGallery = visibilityInput === "private" ? false : includeInGallery;

    setUploading(true);
    setStatusMessage("");
    setErrorMessage("");

    let uploadedCount = 0;

    try {
      for (let i = 0; i < itemsToUpload.length; i += 1) {
        const item = itemsToUpload[i];

        if (item === undefined) {
          continue;
        }

        setUploadProgress(`Uploading ${String(i + 1)} / ${String(totalCount)}...`);

        const resolvedTitle =
          singleItemTitle.length > 0 ? singleItemTitle : deriveImageTitle(item.file.name);

        await uploadArtifact({
          title: resolvedTitle,
          caption: captionInput.trim(),
          kind: "image",
          visibility: visibilityInput,
          gallery: resolvedGallery,
          file: item.file,
        });
        uploadedCount += 1;
        removeQueuedItem(item.id);
      }

      if (fileInputRef.current !== null) {
        fileInputRef.current.value = "";
      }

      setTitleInput("");
      setCaptionInput("");
      await props.onRefresh();
      setStatusMessage(
        `Uploaded ${String(uploadedCount)} image${uploadedCount === 1 ? "" : "s"}. Click "Publish Public Site" to update the live gallery.`,
      );
    } catch (error) {
      const errMsg = error instanceof Error ? error.message : String(error);

      if (uploadedCount > 0) {
        await props.onRefresh().catch((refreshErr) => {
          console.debug("Partial upload refresh failed", refreshErr);
        });
        setErrorMessage(
          `Uploaded ${String(uploadedCount)} image${uploadedCount === 1 ? "" : "s"} before error: ${errMsg}`,
        );
      } else {
        setErrorMessage(errMsg);
      }
    } finally {
      setUploading(false);
      setUploadProgress("");
    }
  }

  async function handleRunGC(dryRun: boolean): Promise<void> {
    if (gcRunning) {
      return;
    }

    setGcRunning(true);
    setStatusMessage("");
    setErrorMessage("");

    try {
      const report = await runMediaGC(dryRun);
      setGcReport(report);

      if (report.orphanCount === 0) {
        setStatusMessage(
          `Media store clean (${String(report.scanned)} objects scanned, 0 orphans).`,
        );
      } else if (dryRun) {
        setStatusMessage(
          `Found ${String(report.orphanCount)} unreferenced object${report.orphanCount === 1 ? "" : "s"} out of ${String(report.scanned)} scanned.`,
        );
      } else {
        setStatusMessage(
          `Tagged/cleaned ${String(report.cleanedCount)} orphan object${report.cleanedCount === 1 ? "" : "s"}.`,
        );
      }
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setGcRunning(false);
    }
  }

  async function handleCopyMarkdown(art: Artifact): Promise<void> {
    const snippet = `![${art.title}](${art.assetKey})`;

    try {
      await navigator.clipboard.writeText(snippet);
      setCopiedId(art.id);

      if (copiedTimerRef.current !== null) {
        clearTimeout(copiedTimerRef.current);
      }

      copiedTimerRef.current = setTimeout(() => {
        copiedTimerRef.current = null;
        setCopiedId((prev) => (prev === art.id ? null : prev));
      }, 1500);
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : "Failed copying Markdown snippet");
    }
  }

  function startEdit(art: Artifact): void {
    setEditingId(art.id);
    setEditTitle(art.title);
    setEditCaption(art.caption ?? "");
    setConfirmDeleteId(null);
  }

  async function handleSaveEdit(id: string): Promise<void> {
    const trimmed = editTitle.trim();

    if (trimmed.length === 0) {
      setErrorMessage("Image title cannot be empty.");

      return;
    }

    setBusyId(id);
    setErrorMessage("");

    try {
      await updateArtifact(id, {
        title: trimmed,
        caption: editCaption.trim(),
      });
      setEditingId(null);
      await props.onRefresh();
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusyId(null);
    }
  }

  async function handleToggleGallery(art: Artifact): Promise<void> {
    setBusyId(art.id);
    setErrorMessage("");

    try {
      const nextGallery = art.gallery !== true;
      await updateArtifact(art.id, {
        gallery: nextGallery,
        visibility: nextGallery ? "public" : art.visibility,
      });
      await props.onRefresh();
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusyId(null);
    }
  }

  async function handleToggleVisibility(art: Artifact): Promise<void> {
    setBusyId(art.id);
    setErrorMessage("");

    try {
      const nextVis = art.visibility === "public" ? "private" : "public";
      await updateArtifact(
        art.id,
        nextVis === "private"
          ? { visibility: "private", gallery: false }
          : { visibility: "public" },
      );
      await props.onRefresh();
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusyId(null);
    }
  }

  async function handleDelete(id: string): Promise<void> {
    setBusyId(id);
    setErrorMessage("");

    try {
      await deleteArtifact(id);
      setConfirmDeleteId(null);

      if (previewArtifact?.id === id) {
        setPreviewArtifact(null);
      }

      await props.onRefresh();
      setStatusMessage("Deleted image artifact.");
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setBusyId(null);
    }
  }

  return (
    <div className="space-y-4">
      <section className="rounded-lg border border-border bg-card p-4 shadow-md">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 className="text-sm font-bold text-primary">Upload Images &amp; Gallery Memories</h2>
            <p className="text-xs text-muted-foreground">
              Upload one or more photos directly to Studio. Public gallery images appear in the
              homepage masonry gallery after publishing.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={gcRunning}
              onClick={() => {
                void handleRunGC(true);
              }}
              className="inline-flex shrink-0 items-center gap-1.5 rounded-lg border border-border bg-popover px-3 py-1.5 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
            >
              {gcRunning ? "Scanning..." : "Check Orphans"}
            </button>
            {gcReport !== null && gcReport.orphanCount > 0 && (
              <button
                type="button"
                disabled={gcRunning}
                onClick={() => {
                  void handleRunGC(false);
                }}
                className="inline-flex shrink-0 items-center gap-1.5 rounded-lg bg-destructive px-3 py-1.5 text-xs font-semibold text-destructive-foreground hover:opacity-90 disabled:opacity-50"
              >
                Clean {String(gcReport.orphanCount)} Orphans
              </button>
            )}
          </div>
        </div>

        <div
          onDragOver={(e) => {
            e.preventDefault();
            setDragOver(true);
          }}
          onDragLeave={() => setDragOver(false)}
          onDrop={(e) => {
            e.preventDefault();
            setDragOver(false);
            addFilesToQueue(e.dataTransfer.files);
          }}
          className={`mt-4 flex flex-col items-center justify-center rounded-lg border-2 border-dashed p-6 text-center transition-colors ${
            dragOver
              ? "border-primary bg-popover/80"
              : "border-border bg-popover/40 hover:border-primary/70"
          }`}
        >
          <ImagePlus className="mb-2 h-7 w-7 text-primary" />
          <p className="text-xs font-semibold text-foreground">
            Drag &amp; drop images here, or choose files from your device
          </p>
          <p className="mt-1 text-[11px] text-muted-foreground">
            Supports JPG, PNG, WebP, GIF, SVG, and HEIC/HEIF (auto-converted to JPEG, up to 25 MB
            per image)
          </p>
          <input
            ref={fileInputRef}
            type="file"
            accept={IMAGE_FILE_ACCEPT}
            multiple
            onChange={(e) => addFilesToQueue(e.target.files)}
            className="mt-3 text-xs text-foreground file:mr-3 file:cursor-pointer file:rounded-lg file:border-0 file:bg-secondary file:px-3 file:py-1.5 file:text-xs file:font-semibold file:text-secondary-foreground hover:file:opacity-90"
          />
        </div>

        {queue.length > 0 && (
          <div className="mt-4 space-y-3 rounded-lg border border-border bg-popover/50 p-3">
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 md:grid-cols-6">
              {queue.map((item) => {
                const previewFailed = failedPreviewIds.has(item.id);
                const heic = isHeicFile(item.file.name, item.file.type);

                return (
                  <div
                    key={item.id}
                    className="relative overflow-hidden rounded-lg border border-border bg-background"
                  >
                    {previewFailed ? (
                      <div className="flex h-24 w-full flex-col items-center justify-center gap-1 bg-popover px-2 text-center">
                        <ImagePlus className="h-5 w-5 text-primary" />
                        <span className="text-[10px] font-semibold text-foreground">
                          {heic ? "HEIC" : "Image"}
                        </span>
                        <span className="text-[9px] leading-tight text-muted-foreground">
                          {heic ? "Converts to JPEG on upload" : "Preview unavailable"}
                        </span>
                      </div>
                    ) : (
                      <img
                        src={item.previewUrl}
                        alt={item.file.name}
                        onError={() => {
                          setFailedPreviewIds((prev) => {
                            const next = new Set(prev);
                            next.add(item.id);

                            return next;
                          });
                        }}
                        className="h-24 w-full object-cover"
                      />
                    )}
                    <button
                      type="button"
                      aria-label={`Remove ${item.file.name}`}
                      onClick={() => removeQueuedItem(item.id)}
                      className="absolute right-1 top-1 rounded-full bg-black/70 p-1 text-white hover:bg-destructive"
                    >
                      <X className="h-3 w-3" />
                    </button>
                    <p className="truncate px-2 py-1 text-[10px] text-foreground">
                      {item.file.name}
                    </p>
                  </div>
                );
              })}
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-4">
              {queue.length === 1 && (
                <input
                  value={titleInput}
                  onChange={(e) => setTitleInput(e.target.value)}
                  placeholder="Title (optional, defaults to filename)"
                  className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
                />
              )}
              <input
                value={captionInput}
                onChange={(e) => setCaptionInput(e.target.value)}
                placeholder="Caption / memory note (optional)"
                className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
              />
              <select
                value={visibilityInput}
                onChange={(e) => {
                  const nextVis = e.target.value === "private" ? "private" : "public";
                  setVisibilityInput(nextVis);

                  if (nextVis === "private") {
                    setIncludeInGallery(false);
                  }
                }}
                className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground"
              >
                <option value="public">Public (visible on site)</option>
                <option value="private">Private (Studio only)</option>
              </select>
              <label className="flex items-center gap-2 rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground">
                <input
                  type="checkbox"
                  disabled={visibilityInput === "private"}
                  checked={visibilityInput === "private" ? false : includeInGallery}
                  onChange={(e) => setIncludeInGallery(e.target.checked)}
                />
                <span>Show in homepage gallery</span>
              </label>
            </div>

            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs text-muted-foreground">
                {uploadProgress.length > 0
                  ? uploadProgress
                  : `${String(queue.length)} file${queue.length === 1 ? "" : "s"} ready to upload`}
              </span>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  disabled={uploading}
                  onClick={clearQueue}
                  className="rounded border border-border bg-popover px-3 py-1.5 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
                >
                  Clear
                </button>
                <button
                  type="button"
                  disabled={uploading}
                  onClick={() => {
                    void handleUploadQueue();
                  }}
                  className="inline-flex items-center gap-1.5 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
                >
                  <Upload className="h-3.5 w-3.5" />
                  {uploading
                    ? "Uploading..."
                    : `Upload ${String(queue.length)} Image${queue.length === 1 ? "" : "s"}`}
                </button>
              </div>
            </div>
          </div>
        )}

        {statusMessage.length > 0 && <div className="alert alert-ok mt-3">{statusMessage}</div>}
        {errorMessage.length > 0 && <div className="alert alert-danger mt-3">{errorMessage}</div>}
      </section>

      <section className="space-y-3 rounded-lg border border-border bg-card p-4 shadow-md">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h3 className="text-sm font-bold text-primary">
            Media Library ({String(filteredArtifacts.length)})
          </h3>
          <div className="flex flex-wrap gap-1.5">
            {(
              [
                ["gallery", `Gallery (${String(counts.gallery)})`],
                ["all", `All Images (${String(counts.all)})`],
                ["public", `Public (${String(counts.public)})`],
                ["private", `Private (${String(counts.private)})`],
              ] as const
            ).map(([key, label]) => (
              <button
                key={key}
                type="button"
                onClick={() => setFilter(key)}
                className={`rounded px-2.5 py-1 text-xs font-semibold ${
                  filter === key
                    ? "bg-primary text-primary-foreground"
                    : "border border-border bg-popover text-popover-foreground hover:border-primary"
                }`}
              >
                {label}
              </button>
            ))}
          </div>
        </div>

        {filteredArtifacts.length === 0 ? (
          <div className="rounded-lg border border-border bg-popover/40 p-8 text-center text-xs text-muted-foreground">
            No images match this filter yet. Upload new photos above.
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
            {filteredArtifacts.map((art) => {
              const isBusy = busyId === art.id;
              const isEditing = editingId === art.id;
              const isConfirmingDelete = confirmDeleteId === art.id;
              const imgSrc = artifactFileUrl(art.id);

              return (
                <article
                  key={art.id}
                  className="flex flex-col overflow-hidden rounded-lg border border-border bg-background/70 shadow-sm"
                >
                  <button
                    type="button"
                    onClick={() => setPreviewArtifact(art)}
                    className="group relative block h-48 w-full overflow-hidden bg-popover text-left"
                  >
                    <img
                      src={imgSrc}
                      alt={art.alt ?? art.title}
                      loading="lazy"
                      className="h-full w-full object-cover transition-transform duration-200 group-hover:scale-[1.03]"
                    />
                    <div className="absolute left-2 top-2 flex flex-wrap gap-1">
                      {art.gallery === true && (
                        <span className="inline-flex items-center gap-1 rounded bg-primary/90 px-1.5 py-0.5 text-[10px] font-semibold text-primary-foreground shadow">
                          <Sparkles className="h-2.5 w-2.5" />
                          Gallery
                        </span>
                      )}
                      <span className="rounded bg-black/70 px-1.5 py-0.5 text-[10px] font-semibold text-white">
                        {art.visibility}
                      </span>
                      {art.url?.startsWith("/media/") === true && (
                        <span className="rounded bg-success/85 px-1.5 py-0.5 text-[10px] font-semibold text-success-foreground">
                          S3
                        </span>
                      )}
                      {art.url?.startsWith("/assets/legacy/") === true && (
                        <span className="rounded bg-secondary/90 px-1.5 py-0.5 text-[10px] font-semibold text-secondary-foreground">
                          Legacy
                        </span>
                      )}
                    </div>
                  </button>

                  <div className="flex flex-1 flex-col justify-between gap-2 p-3 text-xs">
                    {isEditing ? (
                      <div className="space-y-2">
                        <input
                          value={editTitle}
                          onChange={(e) => setEditTitle(e.target.value)}
                          placeholder="Image title"
                          className="w-full rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
                        />
                        <input
                          value={editCaption}
                          onChange={(e) => setEditCaption(e.target.value)}
                          placeholder="Caption (optional)"
                          className="w-full rounded border border-border bg-popover px-2 py-1 text-xs text-popover-foreground"
                        />
                        <div className="flex items-center gap-1.5">
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => {
                              void handleSaveEdit(art.id);
                            }}
                            className="inline-flex items-center gap-1 rounded bg-primary px-2 py-1 text-[11px] font-semibold text-primary-foreground"
                          >
                            <Check className="h-3 w-3" />
                            Save
                          </button>
                          <button
                            type="button"
                            onClick={() => setEditingId(null)}
                            className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground"
                          >
                            Cancel
                          </button>
                        </div>
                      </div>
                    ) : (
                      <div className="min-w-0 space-y-1">
                        <p className="break-words font-semibold text-foreground [overflow-wrap:anywhere]">
                          {art.title}
                        </p>
                        {art.caption !== undefined && art.caption.length > 0 && (
                          <p className="break-words text-[11px] text-muted-foreground [overflow-wrap:anywhere]">
                            {art.caption}
                          </p>
                        )}
                        <p className="truncate font-mono text-[10px] text-muted-foreground">
                          {art.assetKey}
                          {art.width !== undefined && art.height !== undefined
                            ? ` · ${String(art.width)}×${String(art.height)}`
                            : ""}
                        </p>
                      </div>
                    )}

                    <div className="flex flex-wrap items-center justify-between gap-1.5 border-t border-border/60 pt-2">
                      <div className="flex flex-wrap items-center gap-1">
                        <button
                          type="button"
                          disabled={isBusy}
                          onClick={() => {
                            void handleToggleGallery(art);
                          }}
                          className={`rounded-[8px] px-2 py-1 text-[11px] font-semibold ${
                            art.gallery === true
                              ? "bg-accent-soft text-accent-text"
                              : "border border-border bg-popover text-popover-foreground hover:border-primary"
                          }`}
                        >
                          {art.gallery === true ? "In Gallery" : "+ Gallery"}
                        </button>
                        <button
                          type="button"
                          disabled={isBusy}
                          title={art.visibility === "public" ? "Make private" : "Make public"}
                          onClick={() => {
                            void handleToggleVisibility(art);
                          }}
                          className="inline-flex items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground hover:border-primary"
                        >
                          {art.visibility === "public" ? (
                            <Eye className="h-3 w-3" />
                          ) : (
                            <EyeOff className="h-3 w-3" />
                          )}
                          {art.visibility}
                        </button>
                      </div>

                      <div className="flex items-center gap-1">
                        <button
                          type="button"
                          title="Copy Markdown image embed"
                          aria-label={`Copy Markdown for ${art.title}`}
                          onClick={() => {
                            void handleCopyMarkdown(art);
                          }}
                          className="inline-flex items-center gap-1 rounded border border-border bg-popover px-1.5 py-1 text-[10px] text-popover-foreground hover:border-primary"
                        >
                          <Copy className="h-3 w-3" />
                          {copiedId === art.id ? "Copied" : "MD"}
                        </button>
                        <button
                          type="button"
                          aria-label={`Edit ${art.title}`}
                          onClick={() => startEdit(art)}
                          className="rounded border border-border bg-popover p-1 text-popover-foreground hover:border-primary"
                        >
                          <Pencil className="h-3 w-3" />
                        </button>
                        {isConfirmingDelete ? (
                          <div className="flex items-center gap-1">
                            <button
                              type="button"
                              disabled={isBusy}
                              onClick={() => {
                                void handleDelete(art.id);
                              }}
                              className="rounded bg-destructive px-2 py-1 text-[11px] font-semibold text-destructive-foreground"
                            >
                              Delete
                            </button>
                            <button
                              type="button"
                              onClick={() => setConfirmDeleteId(null)}
                              className="rounded border border-border bg-popover px-1.5 py-1 text-[11px]"
                            >
                              No
                            </button>
                          </div>
                        ) : (
                          <button
                            type="button"
                            aria-label={`Delete ${art.title}`}
                            onClick={() => setConfirmDeleteId(art.id)}
                            className="rounded border border-border bg-popover p-1 text-destructive hover:border-destructive"
                          >
                            <Trash2 className="h-3 w-3" />
                          </button>
                        )}
                      </div>
                    </div>
                  </div>
                </article>
              );
            })}
          </div>
        )}
      </section>

      {previewArtifact !== null && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label={`Preview ${previewArtifact.title}`}
          onClick={(e) => {
            if (e.target === e.currentTarget) {
              setPreviewArtifact(null);
            }
          }}
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 p-4"
        >
          <div className="relative flex max-h-[90vh] max-w-4xl flex-col gap-3 rounded-xl border border-border bg-card p-4 shadow-2xl">
            <div className="flex items-center justify-between gap-4 text-xs text-muted-foreground">
              <span className="truncate font-semibold text-foreground">
                {previewArtifact.title}
              </span>
              <button
                type="button"
                aria-label="Close preview"
                onClick={() => setPreviewArtifact(null)}
                className="rounded bg-secondary p-1 text-secondary-foreground hover:bg-primary hover:text-primary-foreground"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <img
              src={artifactFileUrl(previewArtifact.id)}
              alt={previewArtifact.alt ?? previewArtifact.title}
              className="max-h-[75vh] w-auto rounded-lg object-contain"
            />
            {previewArtifact.caption !== undefined && previewArtifact.caption.length > 0 && (
              <p className="text-center text-xs text-foreground">{previewArtifact.caption}</p>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
