import { Topbar } from "@/components/ui/topbar";
import { StatCard } from "@/components/ui/stat-card";
import { Card } from "@/components/ui/card";
import { Chip } from "@/components/ui/chip";
import { AttentionList } from "@/components/sections/attention-list";
import { RecentRuns } from "@/components/sections/recent-runs";
import { listRuns, type RunSummary, type RunState } from "@/lib/api";
import { cookies } from "next/headers";

function relativeTime(iso: string): string {
  if (!iso) return "—";
  const t = new Date(iso).getTime();
  const now = Date.now();
  const sec = Math.max(0, Math.floor((now - t) / 1000));
  if (sec < 60) return `${sec} 秒前`;
  if (sec < 3600) return `${Math.floor(sec / 60)} 分钟前`;
  if (sec < 86400) return `${Math.floor(sec / 3600)} 小时前`;
  return `${Math.floor(sec / 86400)} 天前`;
}

function stateToRow(r: RunSummary) {
  // Map kernel state to the row's UI state.
  // failed-with-approval-needed reads as "needs_approval" so the user can see it.
  const awaiting = r.state === "failed" && r.error_text?.includes("requires human approval");
  const state: "done" | "failed" | "needs_approval" = r.state === "done"
    ? "done"
    : awaiting
      ? "needs_approval"
      : "failed";
  return {
    id: r.run_id,
    agent: r.agent_id || "—",
    intent: r.intent_text || r.tool || "(无意图说明)",
    state,
    duration: r.latency_ms > 0 ? `${(r.latency_ms / 1000).toFixed(1)}s` : "—",
    cost: "$ 0.00",
    when: relativeTime(r.started_at),
  };
}

const STATE_LABEL: Record<RunState, string> = {
  created: "创建",
  context_ready: "上下文就绪",
  policy_check: "策略检查",
  awaiting_approval: "待审批",
  tool_executing: "工具执行",
  persisting_state: "持久化",
  done: "完成",
  failed: "失败",
};

export default async function WorkspacePage() {
	const cookie = (await cookies()).toString();
  let runs: RunSummary[] = [];
  let apiUp = true;
  try {
		runs = await listRuns(cookie);
  } catch {
    apiUp = false;
  }

  const recent = runs.slice(0, 6).map(stateToRow);
  const completedCount = runs.filter((r) => r.state === "done").length;
  const failedCount = runs.filter((r) => r.state === "failed").length;
  const totalLatency = runs.reduce((sum, r) => sum + (r.latency_ms || 0), 0);

  return (
    <>
      <Topbar
        crumbs={[{ label: "工作空间" }]}
        title="租户工作空间"
        subtitle={
          apiUp
            ? `已连接 runtime-server · ${runs.length} 个 run`
            : "runtime-server 未连接"
        }
        actions={[
          { label: "导出报告", variant: "ghost" },
          { label: "开启新 Run", variant: "primary" },
        ]}
      />

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <StatCard label="最近 Run 数" value={runs.length} delta={{ text: apiUp ? "实时" : "API down", tone: apiUp ? "up" : "down" }} />
        <StatCard label="完成" value={completedCount} delta={{ text: `${runs.length - completedCount} 进行中`, tone: "neutral" }} />
        <StatCard label="需审批 / 失败" value={failedCount} delta={{ text: failedCount > 0 ? "需要人工" : "全部 OK", tone: failedCount > 0 ? "neutral" : "up" }} />
        <StatCard label="累计耗时" value={`${(totalLatency / 1000).toFixed(1)}s`} />
      </div>

      <div className="mt-5 flex flex-wrap items-center gap-2">
        <Chip active>全部 ({runs.length})</Chip>
        <Chip>运行中</Chip>
        <Chip>需审批</Chip>
        <Chip>异常</Chip>
        <Chip>仅我的</Chip>
      </div>

      <div className="mt-5 grid grid-cols-1 gap-4 lg:grid-cols-[1.4fr_1fr]">
        <Card pad="md">
          <header className="mb-3 flex items-center justify-between">
            <h2 className="m-0 text-h-3 font-extrabold">需要你听见</h2>
            <span className="text-[10px] text-muted-fg-4">最近 30 分钟</span>
          </header>
          <AttentionList
            items={[
              {
                tag: "需审批",
                tagTone: "warning",
                title: "Mori 请求访问 7 天漏斗数据",
                detail: "DataQuery 需要人工授权（数据源: warehouse_prod）。",
                time: "2 分钟前",
                agent: "Mori · 财务研究",
              },
              {
                tag: "异常",
                tagTone: "primary",
                title: "Sage 长上下文工具调用超时",
                detail: "连续 3 次工具调用超过 8s。已自动降级到简略模式。",
                time: "6 分钟前",
                agent: "Sage · 内容审校",
              },
              {
                tag: "建议",
                tagTone: "success",
                title: "在 Northstar 中归并两个相邻 Skill",
                detail: "pdf.read 与 pdf.read_fast 行为重叠 92%。",
                time: "12 分钟前",
              },
            ]}
          />
        </Card>
        <Card pad="md">
          <header className="mb-3 flex items-center justify-between">
            <h2 className="m-0 text-h-3 font-extrabold">最近 Run</h2>
            <span className="text-[10px] text-muted-fg-4">来自 runtime-server</span>
          </header>
          {apiUp && recent.length > 0 ? (
            <RecentRuns rows={recent} />
          ) : (
            <div className="rounded-md bg-warm-alt p-6 text-center text-[12px] text-muted-fg-2">
              {apiUp ? "暂无 Run" : "runtime-server 未启动 · 运行 `go run ./cmd/runtime-server`"}
            </div>
          )}
        </Card>
      </div>
    </>
  );
}
