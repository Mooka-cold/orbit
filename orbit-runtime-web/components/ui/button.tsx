"use client";

import { forwardRef, type ButtonHTMLAttributes } from "react";
import { cn } from "@/lib/cn";

type Variant = "primary" | "ghost" | "dark" | "subtle";
type Size = "sm" | "md" | "lg";

export type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: Variant;
  size?: Size;
  fullWidth?: boolean;
};

const variantClass: Record<Variant, string> = {
  primary: "bg-primary text-white border-primary hover:opacity-90",
  ghost: "bg-white text-ink border-line hover:bg-warm",
  dark: "bg-ink text-white border-ink hover:opacity-90",
  subtle: "bg-warm text-ink border-transparent hover:bg-warm/80",
};

const sizeClass: Record<Size, string> = {
  sm: "h-7 px-2.5 text-[10px]",
  md: "h-9 px-3.5 text-[12px]",
  lg: "h-10 px-4 text-[13px]",
};

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant = "ghost", size = "md", fullWidth, type = "button", ...rest }, ref) => {
    return (
      <button
        ref={ref}
        type={type}
        className={cn(
          "inline-flex items-center justify-center gap-1.5 rounded-pill border font-bold transition-colors disabled:cursor-not-allowed disabled:opacity-50",
          variantClass[variant],
          sizeClass[size],
          fullWidth && "w-full",
          className,
        )}
        {...rest}
      />
    );
  },
);
Button.displayName = "Button";
