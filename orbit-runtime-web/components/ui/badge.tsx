import { cn } from "@/lib/cn";
import type { ReactNode } from "react";

type Tone = "neutral" | "primary" | "success" | "warning" | "info" | "danger";
type Variant = "solid" | "soft" | "outline" | "muted";

export type BadgeProps = {
  tone?: Tone;
  variant?: Variant;
  className?: string;
  children: ReactNode;
  icon?: ReactNode;
};

const toneVariantClass: Record<Tone, Record<Variant, string>> = {
  primary: {
    solid: "bg-primary text-white",
    soft: "bg-primary-tint text-primary",
    outline: "border border-primary-tint text-primary bg-white",
    muted: "bg-warm text-ink",
  },
  success: {
    solid: "bg-success-dark text-white",
    soft: "bg-success-bg text-success-dark",
    outline: "border border-success-bg text-success-dark bg-white",
    muted: "bg-warm text-ink",
  },
  warning: {
    solid: "bg-warning text-white",
    soft: "bg-warning-bg text-warning",
    outline: "border border-warning-bg text-warning bg-white",
    muted: "bg-warm text-ink",
  },
  info: {
    solid: "bg-info text-white",
    soft: "bg-info-bg text-info",
    outline: "border border-info-bg text-info bg-white",
    muted: "bg-warm text-ink",
  },
  danger: {
    solid: "bg-primary text-white",
    soft: "bg-primary-tint text-primary",
    outline: "border border-primary-tint text-primary bg-white",
    muted: "bg-warm text-ink",
  },
  neutral: {
    solid: "bg-ink text-white",
    soft: "bg-warm text-ink",
    outline: "border border-line text-ink bg-white",
    muted: "bg-warm text-muted",
  },
};

export function Badge({
  tone = "neutral",
  variant = "soft",
  className,
  children,
  icon,
}: BadgeProps) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1.5 rounded-pill px-2 py-0.5 text-[10px] font-extrabold",
        toneVariantClass[tone][variant],
        className,
      )}
    >
      {icon}
      {children}
    </span>
  );
}
