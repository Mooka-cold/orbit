"use client";

import { cn } from "@/lib/cn";
import type { ButtonHTMLAttributes, ReactNode } from "react";

export type ChipProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  active?: boolean;
  children: ReactNode;
};

export function Chip({ active, children, className, ...rest }: ChipProps) {
  return (
    <button
      type="button"
      className={cn(
        "inline-flex items-center gap-1.5 rounded-pill border px-2.5 py-1.5 text-[10px] font-bold transition-colors",
        active
          ? "border-primary-tint bg-primary-tint text-primary"
          : "border-line bg-surface text-muted-fg hover:border-line-soft",
        className,
      )}
      {...rest}
    >
      {children}
    </button>
  );
}
