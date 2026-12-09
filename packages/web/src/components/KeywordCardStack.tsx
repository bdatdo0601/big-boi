import { animated, to as interpolate, useSprings } from "@react-spring/web";
import { useDrag } from "@use-gesture/react";
import { RotateCcw } from "lucide-react";
import { useState } from "react";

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

export function KeywordCardStack(props: KeywordCardStackProps) {
  const items = props.keywords.length > 0 ? props.keywords : ["Software Engineer", "Builder"];
  const animate = useGlobalAnimation();
  const [gone] = useState<Set<number>>(() => new Set());
  const [remainingCount, setRemainingCount] = useState(items.length);

  const [springs, api] = useSprings(items.length, (i) => ({
    ...targetSpringForIndex(i),
    from: animate ? { x: 0, rot: 0, scale: 1.4, y: -600 } : targetSpringForIndex(i),
  }));

  function resetCards(): void {
    gone.clear();
    setRemainingCount(items.length);
    void api.start((i) => targetSpringForIndex(i));
  }

  function flickTopCard(): void {
    const topIndex = items.findLastIndex((_, idx) => !gone.has(idx));

    if (topIndex === -1) {
      resetCards();

      return;
    }

    gone.add(topIndex);
    setRemainingCount(items.length - gone.size);

    void api.start((i) => {
      if (i !== topIndex) {
        return {};
      }

      return {
        x: (i % 2 === 0 ? 1 : -1) * (300 + window.innerWidth),
        rot: (i % 2 === 0 ? 1 : -1) * 18,
        scale: 1,
        delay: 0,
        config: { friction: 50, tension: 200 },
      };
    });

    if (gone.size === items.length) {
      window.setTimeout(() => {
        resetCards();
      }, 300);
    }
  }

  const bind = useDrag(
    ({ args: [rawIndex], down, movement: [mx], direction: [xDir], velocity: [vx] }) => {
      const index = Number(rawIndex);
      const dir = xDir < 0 ? -1 : 1;
      const triggered = !down && (Math.abs(mx) > 40 || vx > 0.2);

      if (triggered) {
        gone.add(index);
        setRemainingCount(items.length - gone.size);
      }

      void api.start((i) => {
        if (index !== i) {
          return {};
        }

        const isGone = gone.has(index);
        const x = isGone ? (240 + window.innerWidth) * dir : down ? mx : 0;
        const rot = mx / 100 + (isGone ? dir * 10 * Math.max(0.4, vx) : deterministicTilt(i));
        const scale = down ? 1.1 : 1;

        return {
          x,
          rot,
          scale,
          delay: 0,
          config: { friction: 50, tension: down ? 800 : isGone ? 200 : 500 },
        };
      });

      if (!down && gone.size === items.length) {
        window.setTimeout(() => {
          resetCards();
        }, 250);
      }
    },
  );

  return (
    <div className="mx-auto mt-8 flex w-full flex-col items-center overflow-hidden py-4">
      <div className="relative h-[220px] w-full max-w-[380px]">
        {springs.map((spring, i) => {
          const keyword = items[i] ?? "Builder";

          return (
            <animated.div
              key={`${keyword}-${String(i)}`}
              style={{
                position: "absolute",
                inset: 0,
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                willChange: "transform",
                transform: interpolate(
                  [spring.x, spring.y],
                  (itemX, itemY) => `translate3d(${String(itemX)}px,${String(itemY)}px,0)`,
                ),
              }}
            >
              <div
                {...bind(i)}
                style={{ touchAction: "none" }}
                className="cursor-grab active:cursor-grabbing"
              >
                <animated.div
                  style={{
                    height: 144,
                    width: 340,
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
                  className="flex select-none items-center justify-center px-4 text-center"
                >
                  <h4
                    className="text-3xl font-bold text-input"
                    style={{ fontFamily: "'Kalam', cursive" }}
                  >
                    {keyword}
                  </h4>
                </animated.div>
              </div>
            </animated.div>
          );
        })}
      </div>

      <div className="mt-2 flex items-center gap-3 text-xs text-muted-foreground">
        <span>Drag &amp; toss card ({String(remainingCount)} left)</span>
        <button
          type="button"
          onClick={flickTopCard}
          className="cursor-pointer rounded-full border border-border bg-popover px-2.5 py-0.5 font-semibold text-popover-foreground hover:border-primary"
        >
          Flip Next
        </button>
        {remainingCount < items.length && (
          <button
            type="button"
            onClick={resetCards}
            aria-label="Reset cards"
            className="inline-flex cursor-pointer items-center gap-1 rounded-full border border-border bg-popover px-2 py-0.5 text-popover-foreground hover:border-primary"
          >
            <RotateCcw className="h-3 w-3" />
            Reset
          </button>
        )}
      </div>
    </div>
  );
}
