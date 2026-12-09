import { animated, useSpring } from "@react-spring/web";
import { useDrag } from "@use-gesture/react";

import { useGlobalAnimation } from "../lib/animation.js";

export interface HeroProfileProps {
  readonly imageUrl: string;
  readonly name: string;
  readonly label: string;
}

export function HeroProfile(props: HeroProfileProps) {
  const animate = useGlobalAnimation();

  const [springProps, api] = useSpring(() => ({
    from: animate ? { opacity: 0, x: 0, y: -100 } : { opacity: 1, x: 0, y: 0 },
    to: { opacity: 1, x: 0, y: 0 },
    config: { mass: 2, tension: 220, friction: 20 },
  }));

  const bind = useDrag(({ down, movement: [mx, my] }) => {
    void api.start({
      x: down && animate ? mx : 0,
      y: down && animate ? my : 0,
      immediate: down,
    });
  });

  return (
    <div className="mt-6 flex flex-col items-center text-center">
      <div
        {...bind()}
        style={{ touchAction: "none" }}
        className="cursor-grab active:cursor-grabbing"
      >
        <animated.img
          src={props.imageUrl}
          alt={props.name}
          draggable={false}
          style={springProps}
          className="mb-6 h-56 w-56 select-none rounded-full border-8 border-foreground object-cover shadow-2xl"
        />
      </div>
      <h1 className="text-5xl font-bold tracking-tight text-primary">{props.name}</h1>
      <p className="mt-2 text-xl text-muted-foreground">{props.label}</p>
    </div>
  );
}
