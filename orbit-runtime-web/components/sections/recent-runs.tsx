import { Card } from "@/components/ui/card";
import { Tag } from "@/components/ui/tag";

export type RunRow = {
  id: string;
  agent: string;
  intent: string;
  state: "done" | "failed" | "running" | "needs_approval";
  duration: string;
  cost?: string;
  when: string;
};

const stateTone = {
  done: "success",
  failed: "danger",
  running: "primary",
  needs_approval: "warning",
} as const;
const stateLabel = {
  done: "完成",
  failed: "失败",
  running: "运行中",
  needs_approval: "待审批",
};

export function RecentRuns({ rows }: { rows: RunRow[] }) {
  return (
    <Card pad="none">
      <div className="grid grid-cols-[110px_1fr_1fr_90px_90px_70px] items-center gap-3 border-b border-line px-4 py-2.5 text-eyebrow font-extrabold uppercase tracking-wider text-muted-fg-4">
        <span>Run</span>
        <span>Agent</span>
        <span>意图</span>
        <span>状态</span>
        <span>耗时</span>
        <span className="text-right">成本</span>
      </div>
      <ul className="m-0 list-none divide-y divide-line p-0">
        {rows.map((r) => (
          <li
            key={r.id}
            className="grid grid-cols-[110px_1fr_1fr_90px_90px_70px] items-center gap-3 px-4 py-3 transition-colors hover:bg-warm-alt"
          >
            <span className="truncate font-mono text-[11px] text-ink">{r.id}</span>
            <span className="truncate text-[12px] text-ink">{r.agent}</span>
            <span className="truncate text-[12px] text-muted-fg-2">{r.intent}</span>
            <Tag tone={stateTone[r.state]}>{stateLabel[r.state]}</Tag>
            <span className="text-[11px] text-muted-fg-2">{r.duration}</span>
            <span className="text-right text-[11px] text-muted-fg-2">{r.cost ?? "—"}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}
