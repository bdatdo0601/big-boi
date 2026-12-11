import { Check, Film, ImagePlus, Link2, Loader2, Search, Upload, X } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";

import {
  applyMediaPosterUrl,
  isHeicFile,
  POSTER_FILE_ACCEPT,
  searchMediaPosters,
  uploadMediaPoster,
} from "../api/client.js";
import type { MediaReview, PosterOption } from "../api/schema.js";

export interface PosterPickerModalProps {
  readonly item: MediaReview;
  readonly currentPosterSrc: string | null;
  readonly onClose: () => void;
  readonly onApplied: (updated: MediaReview) => Promise<void>;
}

type PickerTab = "search" | "upload";

const CATALOG_OPTIONS: ReadonlyArray<readonly [string, string]> = [
  ["all", "All Catalogs"],
  ["TV-Series", "TV-Series"],
  ["Movie", "Movie"],
  ["Anime", "Anime"],
  ["Manga", "Manga"],
  ["Game", "Game"],
  ["Book", "Book"],
];

function resolveInitialCatalogType(mediaType: string): string {
  const lower = mediaType.trim().toLowerCase();

  switch (lower) {
    case "tv-series":
    case "tv":
    case "series":
    case "show":
      return "TV-Series";
    case "movie":
    case "film":
    case "documentary":
      return "Movie";
    case "anime":
      return "Anime";
    case "manga":
      return "Manga";
    case "game":
    case "games":
    case "video-game":
    case "video-games":
    case "videogame":
    case "videogames":
    case "video game":
    case "video games":
    case "gaming":
      return "Game";
    case "book":
    case "books":
    case "novel":
      return "Book";
    default:
      return "all";
  }
}

function isValidHttpUrl(raw: string): boolean {
  const trimmed = raw.trim();

  if (!URL.canParse(trimmed)) {
    return false;
  }

  const parsed = new URL(trimmed);

  return parsed.protocol === "http:" || parsed.protocol === "https:";
}

export function PosterPickerModal(props: PosterPickerModalProps) {
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const searchSeqRef = useRef(0);

  const [activeTab, setActiveTab] = useState<PickerTab>("search");
  const [query, setQuery] = useState(props.item.title);

  const [catalogType, setCatalogType] = useState(() =>
    resolveInitialCatalogType(props.item.mediaType),
  );

  const [searching, setSearching] = useState(false);
  const [options, setOptions] = useState<PosterOption[]>([]);
  const [hasSearched, setHasSearched] = useState(false);
  const [selectedOption, setSelectedOption] = useState<PosterOption | null>(null);
  const [brokenUrls, setBrokenUrls] = useState<Record<string, boolean>>({});

  const [selectedFile, setSelectedFile] = useState<File | null>(null);
  const [filePreviewUrl, setFilePreviewUrl] = useState<string | null>(null);
  const [previewFailed, setPreviewFailed] = useState(false);
  const [dragOver, setDragOver] = useState(false);

  const [customUrl, setCustomUrl] = useState("");
  const [customUrlBroken, setCustomUrlBroken] = useState(false);

  const [applying, setApplying] = useState(false);
  const [errorMessage, setErrorMessage] = useState("");

  const runSearch = useCallback(async (q: string, mediaType: string): Promise<void> => {
    const trimmed = q.trim();

    if (trimmed.length === 0) {
      setErrorMessage("Enter a show, film, game, or book title to search.");

      return;
    }

    searchSeqRef.current += 1;
    const seq = searchSeqRef.current;

    setSearching(true);
    setErrorMessage("");
    setSelectedOption(null);

    try {
      const res = await searchMediaPosters(trimmed, mediaType === "all" ? "" : mediaType, 16);

      if (seq !== searchSeqRef.current) {
        return;
      }

      setOptions(res.options);
      setBrokenUrls({});
      setHasSearched(true);
    } catch (error) {
      if (seq !== searchSeqRef.current) {
        return;
      }

      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      if (seq === searchSeqRef.current) {
        setSearching(false);
      }
    }
  }, []);

  useEffect(() => {
    void runSearch(props.item.title, resolveInitialCatalogType(props.item.mediaType));
  }, [props.item.id, props.item.mediaType, props.item.title, runSearch]);

  useEffect(() => {
    return () => {
      if (filePreviewUrl !== null) {
        URL.revokeObjectURL(filePreviewUrl);
      }
    };
  }, [filePreviewUrl]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent): void => {
      if (event.key === "Escape" && !applying) {
        props.onClose();
      }
    };

    window.addEventListener("keydown", onKeyDown);

    return () => {
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [applying, props]);

  const chooseFile = useCallback((file: File | null): void => {
    setFilePreviewUrl((prev) => {
      if (prev !== null) {
        URL.revokeObjectURL(prev);
      }

      return file !== null ? URL.createObjectURL(file) : null;
    });
    setSelectedFile(file);
    setPreviewFailed(false);
    setErrorMessage("");
  }, []);

  useEffect(() => {
    if (activeTab !== "upload") {
      return;
    }

    const onPaste = (event: ClipboardEvent): void => {
      const items = event.clipboardData?.items;

      if (items === undefined) {
        return;
      }

      for (const clipItem of Array.from(items)) {
        if (clipItem.type.startsWith("image/")) {
          const pastedFile = clipItem.getAsFile();

          if (pastedFile !== null) {
            event.preventDefault();
            chooseFile(pastedFile);

            return;
          }
        }
      }
    };

    window.addEventListener("paste", onPaste);

    return () => {
      window.removeEventListener("paste", onPaste);
    };
  }, [activeTab, chooseFile]);

  async function applyRemotePoster(imageUrl: string): Promise<void> {
    if (applying) {
      return;
    }

    setApplying(true);
    setErrorMessage("");

    try {
      const updated = await applyMediaPosterUrl(props.item.id, imageUrl);
      await props.onApplied(updated);
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setApplying(false);
    }
  }

  async function handleUploadFile(): Promise<void> {
    if (selectedFile === null || applying) {
      return;
    }

    setApplying(true);
    setErrorMessage("");

    try {
      const updated = await uploadMediaPoster(props.item.id, selectedFile);
      await props.onApplied(updated);
    } catch (error) {
      setErrorMessage(error instanceof Error ? error.message : String(error));
    } finally {
      setApplying(false);
    }
  }

  const trimmedCustomUrl = customUrl.trim();
  const validCustomUrl = isValidHttpUrl(trimmedCustomUrl);

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={`Choose poster for ${props.item.title}`}
      onClick={(event) => {
        if (event.target === event.currentTarget && !applying) {
          props.onClose();
        }
      }}
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4 backdrop-blur-xs"
    >
      <div className="flex max-h-[90vh] w-full max-w-4xl flex-col overflow-hidden rounded-xl border border-border bg-card shadow-2xl">
        <header className="flex items-center justify-between gap-3 border-b border-border px-4 py-3">
          <div className="flex min-w-0 items-center gap-3">
            {props.currentPosterSrc !== null ? (
              <img
                src={props.currentPosterSrc}
                alt={props.item.title}
                className="h-12 w-8 shrink-0 rounded border border-border object-cover"
              />
            ) : (
              <div className="flex h-12 w-8 shrink-0 items-center justify-center rounded border border-border bg-popover">
                <Film className="h-4 w-4 text-primary/70" />
              </div>
            )}
            <div className="min-w-0">
              <h3 className="truncate text-sm font-bold text-primary">
                Change Poster — {props.item.title}
              </h3>
              <p className="text-[11px] text-muted-foreground">
                {props.item.mediaType} · Pick from catalog search, paste an image, or upload a file
              </p>
            </div>
          </div>

          <button
            type="button"
            disabled={applying}
            aria-label="Close poster picker"
            onClick={props.onClose}
            className="rounded border border-border bg-popover p-1.5 text-popover-foreground hover:border-primary disabled:opacity-50"
          >
            <X className="h-4 w-4" />
          </button>
        </header>

        <div className="flex items-center gap-2 border-b border-border bg-popover/40 px-4 pt-2.5">
          <button
            type="button"
            onClick={() => {
              setActiveTab("search");
              setErrorMessage("");
            }}
            className={`inline-flex items-center gap-1.5 border-b-2 px-3 pb-2 text-xs font-semibold transition-colors ${
              activeTab === "search"
                ? "border-primary text-primary"
                : "border-transparent text-muted-foreground hover:text-foreground"
            }`}
          >
            <Search className="h-3.5 w-3.5" />
            Search Posters
          </button>
          <button
            type="button"
            onClick={() => {
              setActiveTab("upload");
              setErrorMessage("");
            }}
            className={`inline-flex items-center gap-1.5 border-b-2 px-3 pb-2 text-xs font-semibold transition-colors ${
              activeTab === "upload"
                ? "border-primary text-primary"
                : "border-transparent text-muted-foreground hover:text-foreground"
            }`}
          >
            <Upload className="h-3.5 w-3.5" />
            Upload / Paste URL
          </button>
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto p-4">
          {errorMessage.length > 0 && <div className="alert alert-danger mb-3">{errorMessage}</div>}

          {activeTab === "search" ? (
            <div className="space-y-4">
              <form
                onSubmit={(event) => {
                  event.preventDefault();
                  void runSearch(query, catalogType);
                }}
                className="flex flex-col gap-2 sm:flex-row"
              >
                <div className="relative flex-1">
                  <Search className="pointer-events-none absolute left-2.5 top-2 h-3.5 w-3.5 text-muted-foreground" />
                  <input
                    type="search"
                    value={query}
                    onChange={(event) => setQuery(event.target.value)}
                    placeholder="Search show, movie, anime, game, or book..."
                    className="w-full rounded border border-border bg-popover py-1.5 pl-8 pr-2.5 text-xs text-popover-foreground"
                  />
                </div>
                <select
                  aria-label="Poster catalog type"
                  value={catalogType}
                  onChange={(event) => setCatalogType(event.target.value)}
                  className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground sm:w-40"
                >
                  {CATALOG_OPTIONS.map(([val, label]) => (
                    <option key={val} value={val}>
                      {label}
                    </option>
                  ))}
                </select>
                <button
                  type="submit"
                  disabled={searching || applying}
                  className="inline-flex items-center justify-center gap-1.5 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
                >
                  {searching ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Search className="h-3.5 w-3.5" />
                  )}
                  {searching ? "Searching..." : "Search"}
                </button>
              </form>

              {searching ? (
                <div className="flex flex-col items-center justify-center gap-2 rounded-lg border border-dashed border-border py-12 text-xs text-muted-foreground">
                  <Loader2 className="h-5 w-5 animate-spin text-primary" />
                  <span>Searching catalogs for poster options...</span>
                </div>
              ) : options.length === 0 ? (
                <div className="rounded-lg border border-dashed border-border p-8 text-center text-xs text-muted-foreground">
                  {hasSearched
                    ? "No poster matches found. Try an alternate title, switch to All Catalogs, or use the Upload / Paste URL tab."
                    : "Enter a title and click Search to browse poster options."}
                </div>
              ) : (
                <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4">
                  {options.map((opt) => {
                    const thumbSrc = opt.thumbUrl ?? opt.imageUrl;
                    const isSelected = selectedOption?.imageUrl === opt.imageUrl;
                    const isBroken = brokenUrls[thumbSrc] === true;

                    return (
                      <button
                        key={opt.imageUrl}
                        type="button"
                        disabled={applying}
                        onClick={() => setSelectedOption(opt)}
                        onDoubleClick={() => {
                          setSelectedOption(opt);
                          void applyRemotePoster(opt.imageUrl);
                        }}
                        className={`group flex flex-col overflow-hidden rounded-lg border text-left transition ${
                          isSelected
                            ? "border-primary ring-2 ring-primary/60"
                            : "border-border bg-background/60 hover:border-primary/60"
                        }`}
                      >
                        <div className="relative aspect-[2/3] w-full overflow-hidden bg-muted">
                          {isBroken ? (
                            <div className="flex h-full w-full flex-col items-center justify-center p-2 text-center text-[11px] text-muted-foreground">
                              <Film className="mb-1.5 h-5 w-5 text-primary/60" />
                              <span className="line-clamp-3">{opt.title}</span>
                            </div>
                          ) : (
                            <img
                              src={thumbSrc}
                              alt={opt.title}
                              referrerPolicy="no-referrer"
                              loading="lazy"
                              onError={() => {
                                setBrokenUrls((prev) => ({ ...prev, [thumbSrc]: true }));
                              }}
                              className="h-full w-full object-cover transition-transform duration-200 group-hover:scale-[1.03]"
                            />
                          )}
                          <span className="absolute left-1.5 top-1.5 rounded bg-black/75 px-1.5 py-0.5 text-[10px] font-semibold text-white">
                            {opt.source}
                          </span>
                          {isSelected && (
                            <span className="absolute right-1.5 top-1.5 rounded-full bg-primary p-1 text-primary-foreground shadow">
                              <Check className="h-3 w-3" />
                            </span>
                          )}
                        </div>
                        <div className="space-y-0.5 p-2">
                          <p className="line-clamp-2 text-xs font-semibold text-foreground">
                            {opt.title}
                          </p>
                          <p className="truncate text-[10px] text-muted-foreground">
                            {[opt.year, opt.mediaType, opt.subtitle]
                              .filter((part) => part !== undefined && part.length > 0)
                              .join(" · ")}
                          </p>
                        </div>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          ) : (
            <div className="space-y-5">
              <div className="space-y-3 rounded-lg border border-border bg-popover/40 p-4">
                <div className="flex items-center justify-between gap-2">
                  <div>
                    <h4 className="text-xs font-bold text-foreground">
                      Upload or Paste Poster Image
                    </h4>
                    <p className="text-[11px] text-muted-foreground">
                      Drag &amp; drop, browse a file, or paste (Cmd/Ctrl+V) an image from your
                      clipboard.
                    </p>
                  </div>
                  {selectedFile !== null && (
                    <button
                      type="button"
                      disabled={applying}
                      onClick={() => {
                        chooseFile(null);

                        if (fileInputRef.current !== null) {
                          fileInputRef.current.value = "";
                        }
                      }}
                      className="rounded border border-border bg-popover px-2 py-1 text-[11px] text-popover-foreground hover:border-primary"
                    >
                      Clear
                    </button>
                  )}
                </div>

                <div
                  onDragOver={(event) => {
                    event.preventDefault();
                    setDragOver(true);
                  }}
                  onDragLeave={() => setDragOver(false)}
                  onDrop={(event) => {
                    event.preventDefault();
                    setDragOver(false);
                    const dropped = event.dataTransfer.files[0] ?? null;

                    if (dropped !== null) {
                      chooseFile(dropped);
                    }
                  }}
                  className={`flex flex-col items-center justify-center rounded-lg border-2 border-dashed p-5 text-center transition-colors ${
                    dragOver
                      ? "border-primary bg-popover/80"
                      : "border-border bg-background/40 hover:border-primary/60"
                  }`}
                >
                  {filePreviewUrl !== null && selectedFile !== null ? (
                    <div className="flex flex-col items-center gap-2">
                      {previewFailed ? (
                        <div className="flex aspect-[2/3] h-44 flex-col items-center justify-center gap-1 rounded border border-border bg-popover px-3 text-center shadow">
                          <ImagePlus className="h-6 w-6 text-primary" />
                          <span className="text-xs font-semibold text-foreground">
                            {isHeicFile(selectedFile.name, selectedFile.type) ? "HEIC" : "Image"}
                          </span>
                          <span className="text-[11px] text-muted-foreground">
                            {isHeicFile(selectedFile.name, selectedFile.type)
                              ? "Converts to JPEG on upload"
                              : "Preview unavailable"}
                          </span>
                        </div>
                      ) : (
                        <img
                          src={filePreviewUrl}
                          alt={selectedFile.name}
                          onError={() => setPreviewFailed(true)}
                          className="aspect-[2/3] h-44 rounded border border-border object-cover shadow"
                        />
                      )}
                      <p className="text-xs font-medium text-foreground">{selectedFile.name}</p>
                    </div>
                  ) : (
                    <>
                      <ImagePlus className="mb-2 h-7 w-7 text-primary" />
                      <p className="text-xs font-semibold text-foreground">
                        Drop image here, paste from clipboard, or choose a file
                      </p>
                      <p className="mt-1 text-[11px] text-muted-foreground">
                        Supports JPEG, PNG, WebP, GIF, and HEIC/HEIF (up to 10 MB)
                      </p>
                    </>
                  )}
                  <input
                    ref={fileInputRef}
                    type="file"
                    accept={POSTER_FILE_ACCEPT}
                    onChange={(event) => {
                      const nextFile = event.target.files?.[0] ?? null;
                      chooseFile(nextFile);
                    }}
                    className="mt-3 text-xs text-foreground file:mr-3 file:cursor-pointer file:rounded-lg file:border-0 file:bg-secondary file:px-3 file:py-1.5 file:text-xs file:font-semibold file:text-secondary-foreground hover:file:opacity-90"
                  />
                </div>

                <div className="flex justify-end">
                  <button
                    type="button"
                    disabled={selectedFile === null || applying}
                    onClick={() => void handleUploadFile()}
                    className="inline-flex items-center gap-1.5 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
                  >
                    {applying ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <Upload className="h-3.5 w-3.5" />
                    )}
                    {applying ? "Uploading..." : "Upload & Apply Poster"}
                  </button>
                </div>
              </div>

              <div className="space-y-3 rounded-lg border border-border bg-popover/40 p-4">
                <div>
                  <h4 className="text-xs font-bold text-foreground">
                    Fetch &amp; Apply from Image URL
                  </h4>
                  <p className="text-[11px] text-muted-foreground">
                    Paste a direct image link. Studio downloads and caches it in media storage.
                  </p>
                </div>

                <div className="flex flex-col gap-2 sm:flex-row">
                  <div className="relative flex-1">
                    <Link2 className="pointer-events-none absolute left-2.5 top-2 h-3.5 w-3.5 text-muted-foreground" />
                    <input
                      type="url"
                      value={customUrl}
                      onChange={(event) => {
                        setCustomUrl(event.target.value);
                        setCustomUrlBroken(false);
                      }}
                      placeholder="https://image.tmdb.org/..."
                      className="w-full rounded border border-border bg-popover py-1.5 pl-8 pr-2.5 text-xs text-popover-foreground"
                    />
                  </div>
                  <button
                    type="button"
                    disabled={!validCustomUrl || applying}
                    onClick={() => void applyRemotePoster(trimmedCustomUrl)}
                    className="inline-flex items-center justify-center gap-1.5 rounded bg-secondary px-3 py-1.5 text-xs font-semibold text-secondary-foreground hover:opacity-90 disabled:opacity-50"
                  >
                    {applying ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
                    Fetch &amp; Apply URL
                  </button>
                </div>

                {validCustomUrl && (
                  <div className="flex items-center gap-3 pt-1">
                    {customUrlBroken ? (
                      <p className="text-[11px] text-muted-foreground">
                        Preview blocked by host referrer/CORS, or URL is not a direct image.
                      </p>
                    ) : (
                      <img
                        src={trimmedCustomUrl}
                        alt="Custom poster preview"
                        referrerPolicy="no-referrer"
                        onError={() => setCustomUrlBroken(true)}
                        className="aspect-[2/3] h-32 rounded border border-border object-cover shadow"
                      />
                    )}
                  </div>
                )}
              </div>
            </div>
          )}
        </div>

        <footer className="flex items-center justify-between gap-2 border-t border-border px-4 py-3">
          <span className="truncate text-[11px] text-muted-foreground">
            {activeTab === "search"
              ? selectedOption !== null
                ? `Selected: ${selectedOption.title} (${selectedOption.source})`
                : "Click an option to select, or double-click to apply immediately."
              : "Uploaded or fetched posters are marked manual and preserved across vault syncs."}
          </span>
          <div className="flex items-center gap-2">
            <button
              type="button"
              disabled={applying}
              onClick={props.onClose}
              className="rounded border border-border bg-popover px-3 py-1.5 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
            >
              Cancel
            </button>
            {activeTab === "search" && (
              <button
                type="button"
                disabled={selectedOption === null || applying}
                onClick={() => {
                  if (selectedOption !== null) {
                    void applyRemotePoster(selectedOption.imageUrl);
                  }
                }}
                className="inline-flex items-center gap-1.5 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
              >
                {applying ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Check className="h-3.5 w-3.5" />
                )}
                {applying ? "Applying..." : "Apply Selected Poster"}
              </button>
            )}
          </div>
        </footer>
      </div>
    </div>
  );
}
