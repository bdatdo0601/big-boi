import { animated, useSpring } from "@react-spring/web";
import type { ReactNode } from "react";

import { useGlobalAnimation } from "../lib/animation.js";

export interface ProfileCardProps {
  readonly title?: string;
  readonly subtitle?: string;
  readonly header?: ReactNode;
  readonly children?: ReactNode;
  readonly footer?: ReactNode;
  readonly className?: string;
}

export function ProfileCard(props: ProfileCardProps) {
  const animate = useGlobalAnimation();

  const cardSpring = useSpring({
    from: animate ? { opacity: 0, y: 20 } : { opacity: 1, y: 0 },
    to: { opacity: 1, y: 0 },
    config: { duration: animate ? 450 : 0 },
  });

  const headerSpring = useSpring({
    from: animate ? { opacity: 0, y: -20 } : { opacity: 1, y: 0 },
    to: { opacity: 1, y: 0 },
    delay: animate ? 150 : 0,
    config: { duration: animate ? 450 : 0 },
  });

  const contentSpring = useSpring({
    from: animate ? { opacity: 0 } : { opacity: 1 },
    to: { opacity: 1 },
    delay: animate ? 300 : 0,
    config: { duration: animate ? 450 : 0 },
  });

  const hasHeader = props.header !== undefined || props.title !== undefined;

  return (
    <animated.article
      style={cardSpring}
      className={`relative mt-5 w-full rounded-lg border border-border bg-card px-5 pb-5 pt-11 text-input shadow-xl ${
        props.className ?? ""
      }`}
    >
      {hasHeader && (
        <animated.div
          style={headerSpring}
          className="absolute -top-5 left-[8%] z-10 flex min-h-[52px] w-[84%] flex-col items-center justify-center rounded-lg border border-border bg-popover px-4 py-2 text-center text-popover-foreground shadow-lg"
        >
          {props.header !== undefined ? (
            props.header
          ) : (
            <>
              <h3 className="text-xl font-bold text-input">{props.title}</h3>
              {props.subtitle !== undefined && (
                <span className="text-xs font-medium text-success">{props.subtitle}</span>
              )}
            </>
          )}
        </animated.div>
      )}

      <animated.div style={contentSpring}>{props.children}</animated.div>

      {props.footer !== undefined && (
        <animated.div style={contentSpring} className="mt-4 pt-2">
          {props.footer}
        </animated.div>
      )}
    </animated.article>
  );
}
