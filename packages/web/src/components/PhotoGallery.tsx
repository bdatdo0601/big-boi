import { animated, to, useSpring } from "@react-spring/web";
import { useDrag } from "@use-gesture/react";
import { ChevronLeft, ChevronRight, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { z } from "zod";

import { useGlobalAnimation } from "../lib/animation.js";
import type { GalleryPhoto } from "../lib/content.js";

const GalleryPhotoListSchema = z.array(
  z.object({
    key: z.string(),
    url: z.string(),
  }),
);

export interface PhotoGalleryProps {
  readonly photos: readonly GalleryPhoto[];
}

interface DraggableGalleryImageProps {
  readonly photo: GalleryPhoto;
  readonly index: number;
  readonly animate: boolean;
  readonly onOpen: (index: number) => void;
}

interface IndexedPhoto {
  readonly photo: GalleryPhoto;
  readonly index: number;
}

function clampDrag(value: number): number {
  return Math.max(-500, Math.min(500, value));
}

function useColumnCount(): number {
  const [cols, setCols] = useState(3);

  useEffect(() => {
    const update = (): void => {
      if (window.innerWidth < 640) {
        setCols(1);
      } else if (window.innerWidth < 1024) {
        setCols(2);
      } else {
        setCols(3);
      }
    };

    update();
    window.addEventListener("resize", update);

    return () => {
      window.removeEventListener("resize", update);
    };
  }, []);

  return cols;
}

function distributeToColumns(photos: readonly GalleryPhoto[], colCount: number): IndexedPhoto[][] {
  const columns: IndexedPhoto[][] = Array.from({ length: colCount }, () => []);

  photos.forEach((photo, index) => {
    const bucket = columns[index % colCount];

    if (bucket !== undefined) {
      bucket.push({ photo, index });
    }
  });

  return columns;
}

function DraggableGalleryImage(props: DraggableGalleryImageProps) {
  const animateRef = useRef(props.animate);
  const [dragging, setDragging] = useState(false);

  useEffect(() => {
    animateRef.current = props.animate;
  }, [props.animate]);

  const [springProps, api] = useSpring(() => ({
    from: { x: 0, y: 0, opacity: 1 },
    to: { x: 0, y: 0, opacity: 1 },
    config: { mass: 2, tension: 240, friction: 22 },
  }));

  const bind = useDrag(
    ({ active, tap, movement: [mx, my] }) => {
      if (tap) {
        props.onOpen(props.index);

        return;
      }

      setDragging(active);

      void api.start({
        x: active && animateRef.current ? clampDrag(mx) : 0,
        y: active && animateRef.current ? clampDrag(my) : 0,
        immediate: false,
        config: active ? { tension: 900, friction: 40 } : { mass: 1.5, tension: 240, friction: 18 },
      });
    },
    { filterTaps: true, pointer: { touch: true } },
  );

  return (
    <animated.div
      {...bind()}
      style={{
        touchAction: "none",
        position: "relative",
        zIndex: dragging ? 40 : 1,
        opacity: springProps.opacity,
        transform: to(
          [springProps.x, springProps.y],
          (x, y) => `translate3d(${String(x)}px, ${String(y)}px, 0)`,
        ),
      }}
      className="cursor-grab select-none overflow-hidden rounded-lg border border-border bg-card shadow-lg active:cursor-grabbing"
    >
      <img
        src={props.photo.url}
        alt={props.photo.key}
        loading="lazy"
        draggable={false}
        onDragStart={(e) => e.preventDefault()}
        className="pointer-events-none block h-auto w-full select-none object-cover"
      />
    </animated.div>
  );
}

export function PhotoGallery(props: PhotoGalleryProps) {
  const animate = useGlobalAnimation();
  const [photos, setPhotos] = useState<readonly GalleryPhoto[]>(props.photos);
  const [activeIndex, setActiveIndex] = useState<number | null>(null);
  const colCount = useColumnCount();

  useEffect(() => {
    setPhotos(props.photos);

    if (props.photos.length > 0) {
      return undefined;
    }

    let cancelled = false;

    const loadFallbackGallery = async (): Promise<void> => {
      try {
        const res = await fetch("/data/gallery.json");

        if (!res.ok) {
          return;
        }

        const parsed = GalleryPhotoListSchema.safeParse(await res.json());

        if (!cancelled && parsed.success && parsed.data.length > 0) {
          setPhotos(parsed.data);
        }
      } catch (error) {
        console.debug("Failed loading fallback gallery photos", error);
      }
    };

    void loadFallbackGallery();

    return () => {
      cancelled = true;
    };
  }, [props.photos]);

  if (photos.length === 0) {
    return (
      <div className="rounded-lg border border-border bg-card p-6 text-center text-sm text-muted-foreground">
        No gallery memories uploaded yet.
      </div>
    );
  }

  const columns = distributeToColumns(photos, colCount);
  const activePhoto = activeIndex !== null ? photos[activeIndex] : undefined;

  function showNext(): void {
    setActiveIndex((prev) => (prev === null ? 0 : (prev + 1) % photos.length));
  }

  function showPrev(): void {
    setActiveIndex((prev) => (prev === null ? 0 : (prev - 1 + photos.length) % photos.length));
  }

  return (
    <>
      <div className="flex w-full items-start gap-5">
        {columns.map((column, colIdx) => (
          <div key={String(colIdx)} className="flex min-w-0 flex-1 flex-col gap-5">
            {column.map(({ photo, index }) => (
              <DraggableGalleryImage
                key={photo.key}
                photo={photo}
                index={index}
                animate={animate}
                onOpen={setActiveIndex}
              />
            ))}
          </div>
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
                {activePhoto.key} ({String(activeIndex + 1)} / {String(photos.length)})
              </span>
              <button
                type="button"
                onClick={() => setActiveIndex(null)}
                aria-label="Close photo"
                className="cursor-pointer rounded-lg bg-secondary p-1.5 text-secondary-foreground shadow-md transition-colors hover:bg-primary hover:text-primary-foreground"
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
                className="inline-flex cursor-pointer items-center gap-1 rounded-lg bg-secondary px-3.5 py-1.5 text-xs font-semibold text-secondary-foreground shadow-md transition-colors hover:bg-primary hover:text-primary-foreground"
              >
                <ChevronLeft className="h-3.5 w-3.5" />
                Prev
              </button>
              <button
                type="button"
                onClick={showNext}
                className="inline-flex cursor-pointer items-center gap-1 rounded-lg bg-secondary px-3.5 py-1.5 text-xs font-semibold text-secondary-foreground shadow-md transition-colors hover:bg-primary hover:text-primary-foreground"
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
