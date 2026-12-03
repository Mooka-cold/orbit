import { Card } from "@/components/ui/card";
import { Tag } from "@/components/ui/tag";
import { Button } from "@/components/ui/button";
import { CheckCircle2, ShieldAlert } from "lucide-react";

export function PolicyPanel({
  decisionId,
  decision,
  reason,
  scope,
  requiredBy,
  bundle,
}: {
  decisionId: string;
  decision: "allow" | "deny" | "require_approval";
  reason: string;
  scope: string[];
  requiredBy: string;
  bundle: string;
}) {
  const tone = decision === "allow" ? "success" : decision === "deny" ? "danger" : "warning";
  const label = decision === "allow" ? "允许执行" : decision === "deny" ? "已拦截" : "等待审批";
  const Icon = decision === "allow" ? CheckCircle2 : ShieldAlert;

  return (
    <Card className="p-4">
      <div className="mb-3 flex items-center justify-between">
        <span className="text-eyebrow font-extrabold uppercase tracking-wider text-muted-fg-4">
          策略决策
        </span>
        <Tag tone={tone}>
          <Icon size={10} /> {label}
        </Tag>
      </div>
      <div className="mb-3 rounded-md bg-warm-alt p-3 text-[12px] leading-[1.6] text-ink">{reason}</div>

      <dl className="grid grid-cols-[80px_1fr] gap-y-2 text-[11px]">
        <dt className="text-muted-fg-4">决策 ID</dt>
        <dd className="m-0 font-mono text-ink">{decisionId}</dd>
        <dt className="text-muted-fg-4">规则集</dt>
        <dd className="m-0 font-mono text-ink">{bundle}</dd>
        <dt className="text-muted-fg-4">最小权限</dt>
        <dd className="m-0">
          <ul className="m-0 list-none p-0">
            {scope.map((s) => (
              <li key={s} className="font-mono text-ink">
                {s}
              </li>
            ))}
          </ul>
        </dd>
        <dt className="text-muted-fg-4">触发</dt>
        <dd className="m-0 text-ink">{requiredBy}</dd>
      </dl>

      {decision === "require_approval" && (
        <div className="mt-4 flex gap-2">
          <Button variant="primary" size="sm" className="flex-1">
            批准
          </Button>
          <Button variant="ghost" size="sm" className="flex-1">
            拒绝
          </Button>
        </div>
      )}
    </Card>
  );
}
