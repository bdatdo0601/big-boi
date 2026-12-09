import { animated, to as interpolate, useSprings } from "@react-spring/web";
import { useDrag } from "@use-gesture/react";
import { useRef, useState } from "react";

import { useGlobalAnimation } from "../lib/animation.js";

export interface KeywordCardStackProps {
  readonly keywords: readonly string[];
}

interface CardTargetState {
  readonly x: number;
  readonly y: number;
  readonly scale: number;
  readonly rot: number;
  readonly delay: number;
}

function deterministicTilt(index: number): number {
  const seed = ((index * 7 + 3) % 19) - 9;

  return seed * 0.9;
}

function targetSpringForIndex(index: number): CardTargetState {
  return {
    x: 0,
    y: index * -4,
    scale: 1,
    rot: deterministicTilt(index),
    delay: index * 90,
  };
}

function buildTransform(r: number, s: number): string {
  return `perspective(1500px) rotateX(30deg) rotateY(${String(r / 10)}deg) rotateZ(${String(r)}deg) scale(${String(s)})`;
}

function resolveFlickDirection(xDir: number, mx: number, index: number): number {
  if (xDir !== 0) {
    return xDir < 0 ? -1 : 1;
  }

  if (mx < -4) {
    return -1;
  }

  if (mx > 4) {
    return 1;
  }

  return index % 2 === 0 ? 1 : -1;
}

export function KeywordCardStack(props: KeywordCardStackProps) {
  const items = props.keywords.length > 0 ? props.keywords : ["Software Engineer", "Builder"];
  const animate = useGlobalAnimation();
  const goneRef = useRef<Set<number>>(new Set());
  const [, setGoneVersion] = useState(0);

  const [springs, api] = useSprings(items.length, (i) => ({
    ...targetSpringForIndex(i),
    from: animate ? { x: 0, rot: 0, scale: 1.4, y: -600 } : targetSpringForIndex(i),
  }));

  function resetCards(): void {
    goneRef.current.clear();
    setGoneVersion((v) => v + 1);
    void api.start((i) => targetSpringForIndex(i));
  }

  const bind = useDrag(
    ({ args: [rawIndex], active, movement: [mx], direction: [xDir], velocity: [vx] }) => {
      const index = Number(rawIndex);
      const dir = resolveFlickDirection(xDir, mx, index);

      if (!active) {
        goneRef.current.add(index);
        setGoneVersion((v) => v + 1);
      }

      void api.start((i) => {
        if (index !== i) {
          return undefined;
        }

        const isGone = goneRef.current.has(index);
        const flyDist = (typeof window !== "undefined" ? window.innerWidth : 1200) + 280;
        const x = isGone ? flyDist * dir : active ? mx : 0;
        const rot = mx / 100 + (isGone ? dir * 14 * Math.max(0.5, vx) : deterministicTilt(i));
        const scale = active ? 1.08 : 1;

        return {
          x,
          rot,
          scale,
          delay: 0,
          config: { friction: 50, tension: active ? 800 : isGone ? 200 : 500 },
        };
      });

      if (!active && goneRef.current.size === items.length) {
        window.setTimeout(() => {
          resetCards();
        }, 260);
      }
    },
    { pointer: { touch: true } },
  );

  return (
    <div className="mx-auto mt-8 flex w-full flex-col items-center overflow-visible py-4">
      <div className="relative h-[220px] w-full max-w-[380px] overflow-visible">
        {springs.map((spring, i) => {
          const keyword = items[i] ?? "Builder";
          const isGone = goneRef.current.has(i);

          return (
            <animated.div
              key={`${keyword}-${String(i)}`}
              style={{
                position: "absolute",
                inset: 0,
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                pointerEvents: "none",
                zIndex: i + 1,
                willChange: "transform",
                transform: interpolate(
                  [spring.x, spring.y],
                  (itemX, itemY) => `translate3d(${String(itemX)}px,${String(itemY)}px,0)`,
                ),
              }}
            >
              <animated.div
                {...bind(i)}
                onDragStart={(e) => e.preventDefault()}
                style={{
                  height: 144,
                  width: 340,
                  touchAction: "none",
                  pointerEvents: isGone ? "none" : "auto",
                  transform: interpolate([spring.rot, spring.scale], buildTransform),
                  backgroundColor: "var(--popover)",
                  backgroundImage:
                    "linear-gradient(to bottom, var(--popover-foreground) 0.5px, transparent 0.3px), linear-gradient(var(--popover) 42px, var(--popover-foreground) 0.5px)",
                  backgroundSize: "28px 28px, 28px 28px",
                  backgroundPosition: "0 0, 0 1px",
                  boxShadow: "0 6px 18px rgba(0, 0, 0, 0.35)",
                  border: "2.5px solid var(--accent-foreground)",
                  borderRadius: "24px",
                }}
                className="flex cursor-grab select-none items-center justify-center px-4 text-center active:cursor-grabbing"
              >
                <h4
                  className="text-3xl font-bold text-input"
                  style={{ fontFamily: "'Kalam', cursive" }}
                >
                  {keyword}
                </h4>
              </animated.div>
            </animated.div>
          );
        })}
      </div>
    </div>
  );
}
