import { cn } from "@/lib/cn";
import { Circle } from "lucide-react";

export type Stage = {
  key: string;
  label: string;
  count?: number;
  tone?: "primary" | "warning" | "muted";
  state?: "active" | "review" | "compressed" | "expired" | "erased";
};

const stageStateClass: Record<NonNullable<Stage["state"]>, string> = {
  active: "bg-accent text-ink",
  review: "bg-warning text-white",
  compressed: "bg-warm text-muted-fg-4",
  expired: "bg-warm text-muted-fg-7",
  erased: "bg-warm text-muted-fg-7",
};

export function MemoryLifecycle({ stages, className }: { stages: Stage[]; className?: string }) {
  return (
    <ol className={cn("flex flex-col gap-2", className)}>
      {stages.map((s, i) => (
        <li
          key={s.key}
          className="flex items-center gap-3 rounded-md border border-line bg-surface p-3"
        >
          <div
            className={cn(
              "grid h-7 w-7 shrink-0 place-items-center rounded-full text-[11px] font-extrabold",
              s.state ? stageStateClass[s.state] : "bg-warm text-muted-fg-2",
            )}
          >
            {i + 1}
          </div>
          <div className="min-w-0 flex-1">
            <p className="m-0 text-[12px] font-extrabold text-ink">{s.label}</p>
            {s.count !== undefined && (
              <p className="m-0 text-[10px] text-muted-fg-4">{s.count} 条</p>
            )}
          </div>
          <Circle size={10} className="text-muted-fg-7" />
        </li>
      ))}
    </ol>
  );
}
