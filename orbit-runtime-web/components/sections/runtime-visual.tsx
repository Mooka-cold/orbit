import { cn } from "@/lib/cn";
import { ArrowRight } from "lucide-react";

export type Step = {
  label: string;
  detail?: string;
  tone?: "primary" | "neutral" | "success";
};

export function RuntimeVisual({
  steps,
  className,
  label = "Runtime",
  meta,
}: {
  steps: Step[];
  className?: string;
  label?: string;
  meta?: string;
}) {
  return (
    <div
      className={cn(
        "relative overflow-hidden rounded-xl border border-ink bg-ink p-5 text-white shadow-runtimeDark",
        className,
      )}
    >
      <div className="absolute -right-20 -top-20 h-[260px] w-[260px] rounded-full bg-primary opacity-20 blur-3xl" />
      <div className="absolute -bottom-20 -left-10 h-[220px] w-[220px] rounded-full bg-accent opacity-15 blur-3xl" />
      <div className="relative">
        <div className="flex items-center justify-between">
          <span className="text-eyebrow font-extrabold uppercase tracking-wider text-white/60">
            {label}
          </span>
          {meta && (
            <span className="rounded-pill border border-white/15 px-2.5 py-1 text-[10px] font-bold text-white/80">
              {meta}
            </span>
          )}
        </div>
        <ol className="mt-4 flex flex-wrap items-stretch gap-2.5">
          {steps.map((s, i) => (
            <li key={i} className="flex min-w-0 flex-1 items-stretch">
              <div
                className={cn(
                  "flex min-w-0 flex-1 flex-col gap-1 rounded-md border p-3",
                  s.tone === "primary"
                    ? "border-primary-tint bg-primary/20"
                    : s.tone === "success"
                      ? "border-accent/40 bg-accent/20"
                      : "border-white/10 bg-white/5",
                )}
              >
                <span className="text-eyebrow font-extrabold uppercase tracking-wider text-white/50">
                  {String(i + 1).padStart(2, "0")}
                </span>
                <strong className="text-[13px] font-extrabold leading-tight">{s.label}</strong>
                {s.detail && <span className="text-[10px] text-white/55">{s.detail}</span>}
              </div>
              {i < steps.length - 1 && (
                <div className="grid w-6 place-items-center text-white/40">
                  <ArrowRight size={14} />
                </div>
              )}
            </li>
          ))}
        </ol>
      </div>
    </div>
  );
}
