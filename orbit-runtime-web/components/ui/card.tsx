import { cn } from "@/lib/cn";
import type { HTMLAttributes, ReactNode } from "react";

export type CardProps = HTMLAttributes<HTMLDivElement> & {
  children: ReactNode;
  pad?: "none" | "sm" | "md" | "lg";
  elevated?: boolean;
};

const padClass = {
  none: "",
  sm: "p-3",
  md: "p-[18px] sm:p-[19px]",
  lg: "p-6",
};

export function Card({ children, className, pad = "md", elevated = false, ...rest }: CardProps) {
  return (
    <div
      className={cn(
        "rounded-lg border border-line bg-surface shadow-card",
        padClass[pad],
        elevated && "shadow-runtime",
        className,
      )}
      {...rest}
    >
      {children}
    </div>
  );
}

export function CardHeader({ children, className, ...rest }: HTMLAttributes<HTMLDivElement>) {
  return (
    <div className={cn("flex items-center justify-between", className)} {...rest}>
      {children}
    </div>
  );
}

export function CardTitle({ children, className }: { children: ReactNode; className?: string }) {
  return <h2 className={cn("m-0 text-[15px] font-bold", className)}>{children}</h2>;
}
