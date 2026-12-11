import type { ReactNode } from "react";

export type SemanticVariant = "ok" | "warn" | "danger" | "info" | "neutral";

export interface BadgeProps {
  readonly variant?: SemanticVariant | undefined;
  readonly className?: string | undefined;
  readonly children: ReactNode;
}

export function Badge(props: BadgeProps) {
  const variant = props.variant ?? "neutral";

  return (
    <span className={`badge badge-${variant}${props.className ? ` ${props.className}` : ""}`}>
      {props.children}
    </span>
  );
}

export interface AlertBannerProps {
  readonly variant?: Exclude<SemanticVariant, "neutral"> | undefined;
  readonly role?: "alert" | "status" | undefined;
  readonly className?: string | undefined;
  readonly children: ReactNode;
}

export function AlertBanner(props: AlertBannerProps) {
  const variant = props.variant ?? "info";

  return (
    <div
      role={props.role ?? (variant === "danger" ? "alert" : "status")}
      className={`alert alert-${variant}${props.className ? ` ${props.className}` : ""}`}
    >
      {props.children}
    </div>
  );
}

const TAB_BASE_CLS =
  "inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-[8px] border px-3 py-1.5 text-xs no-underline transition-colors duration-150";

export function tabBtnCls(active: boolean): string {
  return active
    ? `${TAB_BASE_CLS} border-accent/28 bg-accent-soft font-semibold text-accent-text`
    : `${TAB_BASE_CLS} border-transparent bg-transparent font-medium text-muted-foreground hover:bg-surface-alt hover:text-foreground`;
}
