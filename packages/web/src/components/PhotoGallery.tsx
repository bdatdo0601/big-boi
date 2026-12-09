import { ChevronLeft, ChevronRight, X } from "lucide-react";
import { useState } from "react";

import type { GalleryPhoto } from "../lib/content.js";

export interface PhotoGalleryProps {
  readonly photos: readonly GalleryPhoto[];
}

export function PhotoGallery(props: PhotoGalleryProps) {
  const [activeIndex, setActiveIndex] = useState<number | null>(null);

  if (props.photos.length === 0) {
    return (
      <div className="rounded-lg border border-border bg-card p-6 text-center text-sm text-muted-foreground">
        No gallery memories uploaded yet.
      </div>
    );
  }

  const activePhoto = activeIndex !== null ? props.photos[activeIndex] : undefined;

  function showNext(): void {
    setActiveIndex((prev) => (prev === null ? 0 : (prev + 1) % props.photos.length));
  }

  function showPrev(): void {
    setActiveIndex((prev) =>
      prev === null ? 0 : (prev - 1 + props.photos.length) % props.photos.length,
    );
  }

  return (
    <>
      <div className="columns-1 gap-4 space-y-4 sm:columns-2 lg:columns-3">
        {props.photos.map((photo, index) => (
          <button
            key={photo.key}
            type="button"
            onClick={() => setActiveIndex(index)}
            className="block w-full cursor-pointer break-inside-avoid overflow-hidden rounded-lg border border-border bg-card shadow-lg transition-transform hover:-translate-y-0.5"
          >
            <img
              src={photo.url}
              alt={photo.key}
              loading="lazy"
              className="h-auto w-full object-cover"
            />
          </button>
        ))}
      </div>

      {activePhoto !== undefined && activeIndex !== null && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 p-4"
          role="dialog"
          aria-modal="true"
        >
          <div className="relative flex max-h-[90vh] max-w-4xl flex-col items-center gap-3 rounded-xl border border-border bg-card p-4 shadow-2xl">
            <div className="flex w-full items-center justify-between text-xs text-muted-foreground">
              <span>
                {activePhoto.key} ({String(activeIndex + 1)} / {String(props.photos.length)})
              </span>
              <button
                type="button"
                onClick={() => setActiveIndex(null)}
                aria-label="Close photo"
                className="cursor-pointer rounded border border-border bg-popover p-1 text-popover-foreground hover:border-primary"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <img
              src={activePhoto.url}
              alt={activePhoto.key}
              className="max-h-[75vh] w-auto rounded-lg object-contain"
            />

            <div className="flex items-center gap-3">
              <button
                type="button"
                onClick={showPrev}
                className="inline-flex cursor-pointer items-center gap-1 rounded-lg border border-border bg-popover px-3 py-1 text-xs text-popover-foreground hover:border-primary"
              >
                <ChevronLeft className="h-3.5 w-3.5" />
                Prev
              </button>
              <button
                type="button"
                onClick={showNext}
                className="inline-flex cursor-pointer items-center gap-1 rounded-lg border border-border bg-popover px-3 py-1 text-xs text-popover-foreground hover:border-primary"
              >
                Next
                <ChevronRight className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        </div>
      )}
    </>
  );
}
