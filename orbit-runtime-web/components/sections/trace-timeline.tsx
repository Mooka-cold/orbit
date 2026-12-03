import { cn } from "@/lib/cn";
import { Tag } from "@/components/ui/tag";
import { ChevronRight } from "lucide-react";

export type TraceStep = {
  id: string;
  kind: string;
  state: "done" | "running" | "pending" | "failed";
  duration?: string;
  detail?: string;
  artifactLabel?: string;
};

const stateTone = {
  done: "success",
  running: "primary",
  pending: "muted",
  failed: "primary",
} as const;

export function TraceTimeline({ steps, className }: { steps: TraceStep[]; className?: string }) {
  return (
    <ol className={cn("flex flex-col", className)}>
      {steps.map((s, i) => {
        const isLast = i === steps.length - 1;
        return (
          <li key={s.id} className="relative grid grid-cols-[28px_1fr] gap-3 pb-4">
            <div className="relative flex flex-col items-center">
              <div
                className={cn(
                  "z-10 grid h-7 w-7 place-items-center rounded-pill border-2 border-white text-[10px] font-extrabold",
                  s.state === "done" && "bg-accent text-ink",
                  s.state === "running" && "bg-primary text-white",
                  s.state === "pending" && "bg-warm text-muted-fg-4",
                  s.state === "failed" && "bg-primary text-white",
                )}
              >
                {i + 1}
              </div>
              {!isLast && <span className="absolute top-7 bottom-0 w-px bg-line" />}
            </div>
            <div
              className={cn(
                "rounded-md border p-3",
                s.state === "running" ? "border-primary-tint bg-primary-tint/30" : "border-line bg-surface",
              )}
            >
              <div className="flex items-center justify-between">
                <div className="flex items-center gap-2">
                  <span className="text-eyebrow font-extrabold uppercase tracking-wider text-muted-fg-4">
                    {s.kind}
                  </span>
                  <span className="text-[10px] font-mono text-muted-fg-7">{s.id}</span>
                </div>
                <div className="flex items-center gap-2">
                  {s.duration && <span className="text-[10px] text-muted-fg-4">{s.duration}</span>}
                  <Tag tone={stateTone[s.state]}>
                    {s.state === "done"
                      ? "完成"
                      : s.state === "running"
                        ? "运行中"
                        : s.state === "failed"
                          ? "失败"
                          : "等待"}
                  </Tag>
                </div>
              </div>
              {s.detail && <p className="m-0 mt-1.5 text-[12px] text-ink">{s.detail}</p>}
              {s.artifactLabel && (
                <p className="m-0 mt-1 text-[10px] text-muted-fg-4">{s.artifactLabel}</p>
              )}
            </div>
            {!isLast && <span className="hidden" />}
            {!isLast && <ChevronRight className="hidden" />}
          </li>
        );
      })}
    </ol>
  );
}
