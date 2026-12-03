import { cn } from "@/lib/cn";
import type { ReactNode } from "react";

export type SectionHeaderProps = {
  title: ReactNode;
  subtitle?: ReactNode;
  action?: ReactNode;
  className?: string;
  size?: "sm" | "md" | "lg";
};

export function SectionHeader({
  title,
  subtitle,
  action,
  className,
  size = "md",
}: SectionHeaderProps) {
  return (
    <div className={cn("flex items-end justify-between", className)}>
      <div>
        <h2
          className={cn(
            "m-0 font-extrabold tracking-tighter2",
            size === "lg" && "text-[32px] leading-[1.2] tracking-tighter3 max-w-[500px]",
            size === "md" && "text-[26px] leading-[1.2]",
            size === "sm" && "text-[15px]",
          )}
        >
          {title}
        </h2>
        {subtitle && (
          <p className="mt-1.5 mb-0 max-w-[380px] text-[14px] leading-[1.65] text-muted">
            {subtitle}
          </p>
        )}
      </div>
      {action}
    </div>
  );
}
