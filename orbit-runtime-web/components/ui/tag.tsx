import { cn } from "@/lib/cn";
import type { HTMLAttributes, ReactNode } from "react";

type Tone = "primary" | "success" | "warning" | "danger" | "muted" | "expired" | "active" | "review";

export type TagProps = HTMLAttributes<HTMLSpanElement> & {
  tone?: Tone;
  children: ReactNode;
};

const toneClass: Record<Tone, string> = {
  primary: "bg-primary-tint text-primary",
  success: "bg-success-bg text-success",
  warning: "bg-warning-bg text-warning",
  danger: "bg-primary-tint text-primary",
  muted: "bg-warm text-muted-fg-4",
  expired: "bg-warm text-muted-fg-4",
  active: "bg-success-bg text-success",
  review: "bg-warning-bg-alt text-warning-alt",
};

export function Tag({ tone = "muted", children, className, ...rest }: TagProps) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-pill px-2 py-0.5 text-[10px] font-extrabold",
        toneClass[tone],
        className,
      )}
      {...rest}
    >
      {children}
    </span>
  );
}
