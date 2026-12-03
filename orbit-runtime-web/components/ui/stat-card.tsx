import { cn } from "@/lib/cn";
import type { ReactNode } from "react";

export type StatCardProps = {
  label: string;
  value: ReactNode;
  delta?: { text: string; tone?: "up" | "down" | "neutral" };
  className?: string;
};

export function StatCard({ label, value, delta, className }: StatCardProps) {
  const deltaToneClass =
    delta?.tone === "up"
      ? "text-success"
      : delta?.tone === "down"
        ? "text-primary"
        : "text-success";

  return (
    <div className={cn("rounded-lg border border-line bg-surface p-[17px] shadow-card", className)}>
      <span className="text-[11px] text-muted-fg-4">{label}</span>
      <strong className="mt-2 block text-stat font-extrabold tracking-tighter2">{value}</strong>
      {delta ? (
        <em className={cn("mt-1 block text-[11px] not-italic font-bold", deltaToneClass)}>
          {delta.text}
        </em>
      ) : null}
    </div>
  );
}
