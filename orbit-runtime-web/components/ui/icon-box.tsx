import { cn } from "@/lib/cn";
import type { ReactNode } from "react";

/**
 * Square icon placeholder matching the iconbox in the HTML prototype.
 * Used when we don't have a real icon (e.g. inline glyphs from original designs).
 */
export function IconBox({
  children,
  className,
  size = "md",
  tone = "neutral",
}: {
  children?: ReactNode;
  className?: string;
  size?: "sm" | "md" | "lg";
  tone?: "neutral" | "primary" | "success" | "warm";
}) {
  const sizeClass = {
    sm: "h-[30px] w-[30px] rounded-[10px]",
    md: "h-[38px] w-[38px] rounded-[11px]",
    lg: "h-[42px] w-[42px] rounded-md",
  }[size];
  const toneClass = {
    neutral: "bg-warm",
    primary: "bg-primary-tint text-primary",
    success: "bg-success-bg text-success-dark",
    warm: "bg-warm text-ink",
  }[tone];
  return (
    <div
      className={cn(
        "grid place-items-center text-muted-fg",
        sizeClass,
        toneClass,
        className,
      )}
    >
      {children}
    </div>
  );
}
