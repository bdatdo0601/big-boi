import { animated, useSpring } from "@react-spring/web";
import { useDrag } from "@use-gesture/react";
import { ChevronLeft, ChevronRight, X } from "lucide-react";
import { useRef, useState } from "react";

import { useGlobalAnimation } from "../lib/animation.js";
import type { GalleryPhoto } from "../lib/content.js";

export interface PhotoGalleryProps {
  readonly photos: readonly GalleryPhoto[];
}

interface DraggableGalleryImageProps {
  readonly photo: GalleryPhoto;
  readonly index: number;
  readonly animate: boolean;
  readonly onOpen: (index: number) => void;
}

function clampDrag(value: number): number {
  return Math.max(-500, Math.min(500, value));
}

function DraggableGalleryImage(props: DraggableGalleryImageProps) {
  const draggedRef = useRef(false);

  const [springProps, api] = useSpring(() => ({
    from: props.animate ? { x: 0, y: -80, opacity: 0 } : { x: 0, y: 0, opacity: 1 },
    to: { x: 0, y: 0, opacity: 1 },
    delay: props.animate ? Math.min(props.index * 40, 400) : 0,
    config: { mass: 4, tension: 240, friction: 26 },
  }));

  const bind = useDrag(({ down, movement: [mx, my] }) => {
    if (down && (Math.abs(mx) > 8 || Math.abs(my) > 8)) {
      draggedRef.current = true;
    }

    void api.start({
      x: down && props.animate ? clampDrag(mx) : 0,
      y: down && props.animate ? clampDrag(my) : 0,
      immediate: down,
      config: { mass: 0.5, tension: 350, friction: 24 },
    });

    if (!down) {
      window.setTimeout(() => {
        draggedRef.current = false;
      }, 60);
    }
  });

  return (
    <div {...bind()} style={{ touchAction: "none" }} className="break-inside-avoid">
      <animated.div
        style={springProps}
        className="overflow-hidden rounded-lg border border-border bg-card shadow-lg"
      >
        <button
          type="button"
          onClick={() => {
            if (!draggedRef.current) {
              props.onOpen(props.index);
            }
          }}
          className="block w-full cursor-pointer"
        >
          <img
            src={props.photo.url}
            alt={props.photo.key}
            loading="lazy"
            draggable={false}
            className="h-auto w-full select-none object-cover transition-transform hover:scale-[1.01]"
          />
        </button>
      </animated.div>
    </div>
  );
}

export function PhotoGallery(props: PhotoGalleryProps) {
  const animate = useGlobalAnimation();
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
          <DraggableGalleryImage
            key={photo.key}
            photo={photo}
            index={index}
            animate={animate}
            onOpen={setActiveIndex}
          />
        ))}
      </div>

      {activePhoto !== undefined && activeIndex !== null && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 p-4"
          role="dialog"
          aria-modal="true"
          onClick={() => setActiveIndex(null)}
        >
          <div
            className="relative flex max-h-[90vh] max-w-4xl flex-col items-center gap-3 rounded-xl border border-border bg-card p-4 shadow-2xl"
            onClick={(e) => e.stopPropagation()}
          >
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
