import { animated, to, useSpring } from "@react-spring/web";
import { useDrag } from "@use-gesture/react";
import { useEffect, useRef } from "react";

import { useGlobalAnimation } from "../lib/animation.js";

export interface HeroProfileProps {
  readonly imageUrl: string;
  readonly name: string;
  readonly label: string;
}

export function HeroProfile(props: HeroProfileProps) {
  const animate = useGlobalAnimation();
  const animateRef = useRef(animate);

  useEffect(() => {
    animateRef.current = animate;
  }, [animate]);

  const [springProps, api] = useSpring(() => ({
    from: { opacity: 0, x: 0, y: -80 },
    to: { opacity: 1, x: 0, y: 0 },
    config: { mass: 2, tension: 220, friction: 16 },
  }));

  const bind = useDrag(
    ({ active, movement: [mx, my] }) => {
      void api.start({
        x: active && animateRef.current ? mx : 0,
        y: active && animateRef.current ? my : 0,
        immediate: false,
        config: active ? { tension: 900, friction: 40 } : { mass: 2, tension: 220, friction: 15 },
      });
    },
    { pointer: { touch: true } },
  );

  return (
    <div className="mt-4 flex flex-col items-center text-center">
      <animated.img
        {...bind()}
        src={props.imageUrl}
        alt={props.name}
        draggable={false}
        onDragStart={(e) => e.preventDefault()}
        style={{
          touchAction: "none",
          opacity: springProps.opacity,
          transform: to(
            [springProps.x, springProps.y],
            (x, y) => `translate3d(${String(x)}px, ${String(y)}px, 0)`,
          ),
        }}
        className="mb-6 h-56 w-56 cursor-grab select-none rounded-full border-8 border-foreground object-cover shadow-2xl active:cursor-grabbing"
      />
      <h1 className="text-5xl font-bold tracking-tight text-primary">{props.name}</h1>
      <p className="mt-2 text-xl text-muted-foreground">{props.label}</p>
    </div>
  );
}
