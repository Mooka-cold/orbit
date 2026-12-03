import Link from "next/link";
import { Topbar } from "@/components/ui/topbar";
import { Card } from "@/components/ui/card";
import { Tag } from "@/components/ui/tag";
import { Chip } from "@/components/ui/chip";
import { Button } from "@/components/ui/button";
import { AgentIdentityCard } from "@/components/sections/agent-identity";
import { MemoryLifecycle } from "@/components/sections/memory-lifecycle";
import { MemoryWriter } from "./memory-writer";
import {
  listAgents,
  getAgent,
  getAgentMemory,
  listRuns,
  getRun,
  listWorkRuns,
  type AgentView,
  type AgentMemoryPayload,
  type MemoryRecord,
  type MemoryState,
  type RunSummary,
  type RunDetail,
  type WorkRunSummary,
} from "@/lib/api";
import { cookies } from "next/headers";
import {
  Activity,
  AlertCircle,
  Bot,
  CheckCircle2,
  Clock,
  History,
  Layers,
  Lock,
  Sparkles,
  Trash2,
  Wrench,
  GitBranch,
} from "lucide-react";

type Tab = "overview" | "traces" | "capabilities" | "memory" | "versions";
const TABS: { key: Tab; label: string; icon: typeof Bot }[] = [
  { key: "overview", label: "概览", icon: Activity },
  { key: "traces", label: "运行轨迹", icon: GitBranch },
  { key: "capabilities", label: "能力", icon: Wrench },
  { key: "memory", label: "记忆", icon: Layers },
  { key: "versions", label: "版本", icon: History },
];

type SearchParams = { agent?: string; tab?: string; run?: string };

export default async function AgentsPage({
  searchParams,
}: {
  searchParams: Promise<SearchParams>;
}) {
  const sp = await searchParams;
  const cookie = (await cookies()).toString();
  const agents = await listAgents(cookie);

  // Default to the first agent if no selection
  const selectedID = sp.agent && agents.some((a) => a.agent_id === sp.agent)
    ? sp.agent
    : agents[0]?.agent_id;
  const tab: Tab = (TABS.find((t) => t.key === sp.tab)?.key) ?? "overview";

  const agent = selectedID ? await safeGetAgent(selectedID, cookie) : null;
  const memory = selectedID ? await safeGetAgentMemory(selectedID, cookie) : null;
  const runs = selectedID ? await listRuns(cookie, selectedID).catch(() => [] as RunSummary[]) : [];
  const workRuns = selectedID ? await listWorkRuns(cookie, selectedID).catch(() => [] as WorkRunSummary[]) : [];
  const selectedRunID = sp.run && runs.some((run) => run.run_id === sp.run) ? sp.run : runs[0]?.run_id;
  const runDetail = tab === "traces" && selectedRunID ? await getRun(selectedRunID, cookie).catch(() => null) : null;

  return (
    <>
      <Topbar
        crumbs={[
          { label: "Agent 中心" },
          { label: agent ? `${agent.name} · ${agent.agent_id}` : "未选择" },
        ]}
        title={agent ? `${agent.name} · ${agent.description || "Agent"}` : "Agent 中心"}
        subtitle={
          agent
            ? `当前租户。Run 分布: ${agent.runs.done} done · ${agent.runs.failed} failed · ${agent.runs.awaiting_approval} 待审批 · ${agent.runs.in_progress} 进行中 · ${agent.memory_total} 条记忆 · 最后活跃 ${agent.last_active ?? "—"}`
            : "请选择一个 Agent"
        }
        actions={[
          { label: "克隆为草稿", variant: "ghost" },
          { label: "回滚版本", variant: "ghost" },
          { label: "发布新版本", variant: "primary" },
        ]}
      />

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[1.4fr_1fr]">
        <div className="flex flex-col gap-4">
          {/* Tab bar */}
          <nav className="flex items-center gap-1 border-b border-line">
            {TABS.map((t) => {
              const active = t.key === tab;
              return (
                <Link
                  key={t.key}
                  href={{ pathname: "/agents", query: { agent: selectedID, tab: t.key } }}
                  className={[
                    "flex items-center gap-1.5 px-3 py-2 text-[12px] font-bold transition-colors",
                    active
                      ? "border-b-2 border-coral text-ink"
                      : "text-muted-fg-3 hover:text-ink",
                  ].join(" ")}
                >
                  <t.icon size={12} /> {t.label}
                </Link>
              );
            })}
            {tab === "memory" && memory ? (
              <span className="ml-auto flex items-center gap-1.5 px-3 py-2 text-[10px] text-muted-fg-4">
                <Lock size={10} /> {memory.isolation_note}
              </span>
            ) : null}
          </nav>

          {agent ? (
            <>
              {tab === "overview" && <OverviewTab agent={agent} memory={memory} workRuns={workRuns} />}
              {tab === "traces" && <TracesTab agent={agent} runs={runs} selectedRunID={selectedRunID} detail={runDetail} />}
              {tab === "capabilities" && <CapabilitiesTab agent={agent} />}
              {tab === "memory" && memory ? <MemoryTab agent={agent} memory={memory} /> : null}
              {tab === "versions" && <VersionsTab agent={agent} />}
            </>
          ) : (
            <Card pad="md">
              <p className="m-0 text-[12px] text-muted-fg-3">没有可用的 Agent。</p>
            </Card>
          )}
        </div>

        {/* Right rail: agent switcher + identity */}
        <div className="flex flex-col gap-4">
          <Card pad="md">
            <h2 className="m-0 text-h-3 font-extrabold">切换 Agent</h2>
            <ul className="m-0 mt-3 list-none divide-y divide-line p-0">
              {agents.map((a) => {
                const active = a.agent_id === selectedID;
                return (
                  <li key={a.agent_id}>
                    <Link
                      href={{ pathname: "/agents", query: { agent: a.agent_id, tab } }}
                      className={[
                        "flex items-center gap-3 py-2.5 transition-colors",
                        active ? "text-ink" : "text-muted-fg-2 hover:text-ink",
                      ].join(" ")}
                    >
                      <span
                        className={[
                          "inline-flex h-7 w-7 items-center justify-center rounded-md",
                          active ? "bg-coral text-white" : "bg-warm-alt text-muted-fg-3",
                        ].join(" ")}
                      >
                        <Bot size={13} />
                      </span>
                      <span className="flex-1">
                        <span className="block text-[12px] font-bold">{a.name}</span>
                        <span className="block font-mono text-[10px] text-muted-fg-4">{a.agent_id}</span>
                      </span>
                      <span className="text-right text-[10px] text-muted-fg-4">
                        <span className="block">{a.runs.total} runs</span>
                        <span className="block">{a.memory_total} mem</span>
                      </span>
                    </Link>
                  </li>
                );
              })}
            </ul>
          </Card>

          {agent ? (
            <AgentIdentityCard
              name={agent.name}
              role={agent.description || "Agent"}
              version="v0.4 · stable"
              status={agent.status === "active" ? "active" : "draft"}
            />
          ) : null}

        </div>
      </div>
    </>
  );
}

function TracesTab({ agent, runs, selectedRunID, detail }: { agent: AgentView; runs: RunSummary[]; selectedRunID?: string; detail: RunDetail | null }) {
  return <div className="grid gap-4 xl:grid-cols-[300px_1fr]">
    <Card pad="md">
      <h2 className="m-0 text-h-3 font-extrabold">{agent.name} 的运行</h2>
      <p className="m-0 mt-1 text-[10px] text-muted-fg-4">仅当前租户 · {runs.length} 个 Run</p>
      <ul className="m-0 mt-3 list-none space-y-2 p-0">
        {runs.map(run => <li key={run.run_id}><Link href={{pathname:"/agents",query:{agent:agent.agent_id,tab:"traces",run:run.run_id}}} className={`block rounded-md border p-3 ${run.run_id===selectedRunID?"border-coral bg-primary-tint":"border-line hover:bg-warm-alt"}`}>
          <div className="flex items-center gap-2"><span className="min-w-0 flex-1 truncate font-mono text-[10px] font-bold">{run.run_id}</span><Tag tone={run.state==="done"?"success":run.state==="failed"?"danger":"warning"}>{run.state}</Tag></div>
          <div className="mt-1 truncate text-[10px] text-muted-fg-3">{run.intent_text || run.tool || "无描述"}</div>
          <div className="mt-1 text-[9px] text-muted-fg-4">{new Date(run.started_at).toLocaleString("zh-CN")} · {run.latency_ms}ms</div>
        </Link></li>)}
        {!runs.length && <li className="py-8 text-center text-[11px] text-muted-fg-4">该 Agent 暂无运行轨迹</li>}
      </ul>
    </Card>
    <Card pad="md">
      <header className="flex items-center justify-between"><div><h2 className="m-0 text-h-3 font-extrabold">执行轨迹</h2><div className="mt-1 font-mono text-[9px] text-muted-fg-4">{selectedRunID ?? "—"}</div></div>{detail && <Tag tone="primary">{detail.count} spans</Tag>}</header>
      {detail ? <ol className="m-0 mt-4 list-none space-y-3 p-0">{detail.spans.map((span,index)=><li key={span.id} className="rounded-md border border-line bg-warm-alt p-3">
        <div className="flex items-center gap-2"><span className="flex h-5 w-5 items-center justify-center rounded-full bg-ink text-[9px] font-bold text-white">{index+1}</span><b className="text-[11px]">{span.kind}</b><Tag tone={span.state==="done"?"success":span.state==="failed"?"danger":"warning"}>{span.state}</Tag><span className="ml-auto text-[9px] text-muted-fg-4">{span.latency_ms ?? 0}ms</span></div>
        {span.error && <div className="mt-2 rounded bg-danger/5 p-2 text-[10px] text-danger">{span.error}</div>}
        <details className="mt-2"><summary className="cursor-pointer text-[9px] font-bold text-muted-fg-3">查看输入 / 输出</summary><pre className="mt-2 max-h-64 overflow-auto whitespace-pre-wrap text-[9px] leading-4 text-muted-fg-2">{JSON.stringify({input:span.input,output:span.output},null,2)}</pre></details>
      </li>)}</ol> : <div className="py-16 text-center text-[11px] text-muted-fg-4">选择一个 Run 查看完整轨迹</div>}
    </Card>
  </div>;
}

// ─────────────────────────────────────────────────────────────────────────────
// Tabs
// ─────────────────────────────────────────────────────────────────────────────

function OverviewTab({ agent, memory, workRuns }: { agent: AgentView; memory: AgentMemoryPayload | null; workRuns: WorkRunSummary[] }) {
  const hist = memory?.count_by_state ?? {};
  const r = agent.runs;
  // Truthful run histogram. Sum must equal Total — the kernel never lies.
  const runStats = [
    { key: "done", label: "done · 完成", value: r.done, tone: "success" as const, icon: CheckCircle2, heartbeat: false as const },
    { key: "awaiting_approval", label: "awaiting_approval · 待审批", value: r.awaiting_approval, tone: "warning" as const, icon: AlertCircle, heartbeat: false as const },
    { key: "failed", label: "failed · 失败", value: r.failed, tone: "danger" as const, icon: AlertCircle, heartbeat: false as const },
    { key: "in_progress", label: "in_progress · 进行中", value: r.in_progress, tone: "muted" as const, icon: Activity, heartbeat: true as const },
  ];
  const stages = [
    { key: "active", label: "active · 活跃（直接可召回）", count: hist.active ?? 0, state: "active" as const },
    { key: "review", label: "review · 待复核（即将进入压缩）", count: hist.review ?? 0, state: "review" as const },
    { key: "compressed", label: "compressed · 已压缩（保留摘要）", count: hist.compressed ?? 0, state: "compressed" as const },
    { key: "expired", label: "expired · 14 天宽限（召回已锁）", count: hist.expired ?? 0, state: "expired" as const },
    { key: "erased", label: "erased · 已擦除（原文+向量+LoRA 全部清空）", count: hist.erased ?? 0, state: "erased" as const },
  ];
  return (
    <>
      <Card pad="md">
        <header className="flex items-center justify-between"><div><h2 className="m-0 text-h-3 font-extrabold">当前岗位 Work</h2><p className="m-0 mt-1 text-[10px] text-muted-fg-4">工作、审批、交付物与执行轨迹已经归入 Agent 中心。</p></div><Link href="/works" className="text-[10px] font-bold text-primary">进入工作中心 →</Link></header>
        <div className="mt-3 space-y-2">{workRuns.slice(0, 4).map((run) => <Link key={run.id} href="/works" className="flex items-center gap-3 rounded-md border border-line-soft p-3 hover:bg-warm-alt"><span className="flex h-7 w-7 items-center justify-center rounded-full bg-primary-tint"><Activity size={12} className="text-primary"/></span><div className="min-w-0 flex-1"><b className="block truncate font-mono text-[10px]">{run.id}</b><span className="text-[9px] text-muted-fg-4">{run.trigger_type} · {new Date(run.created_at).toLocaleString("zh-CN")}</span></div><Tag tone={run.state === "completed" ? "success" : run.state === "failed" ? "danger" : "warning"}>{run.state}</Tag></Link>)}{workRuns.length === 0 && <div className="py-6 text-center text-[10px] text-muted-fg-4">该 Agent 尚未领取 Work</div>}</div>
      </Card>
      <Card pad="md">
        <header className="mb-3 flex items-center justify-between">
          <h2 className="m-0 text-h-3 font-extrabold">Run 分布（按终止态）</h2>
          <span className="font-mono text-[10px] text-muted-fg-4">total · {r.total}</span>
        </header>
        <p className="m-0 text-[11px] text-muted-fg-3">
          每个 Run 按其最近 span 的终止态计入对应桶。一个 Run 只算一次。
        </p>
        <div className="mt-3 grid grid-cols-2 gap-3">
          {runStats.map((m) => (
            <div key={m.key} className="rounded-md bg-warm-alt p-3">
              <div className="flex items-center gap-1.5 text-[10px] text-muted-fg-4">
                <m.icon size={11} /> {m.label}
              </div>
              <div className="mt-1 flex items-baseline gap-2">
                <div className="text-metric font-extrabold">{m.value}</div>
                {m.heartbeat && m.value > 0 && agent.in_flight_run_id ? (
                  <span className="inline-flex items-center gap-1 text-[10px] text-warning">
                    <span className="inline-block h-1.5 w-1.5 animate-pulse-coral rounded-full bg-coral" />
                    alive · {agent.in_flight_age_sec ?? 0}s · {agent.in_flight_state} · {agent.in_flight_run_id}
                  </span>
                ) : null}
              </div>
            </div>
          ))}
        </div>
      </Card>

      <Card pad="md">
        <h2 className="m-0 text-h-3 font-extrabold">5 段记忆生命周期</h2>
        <p className="m-0 mt-1 text-[11px] text-muted-fg-3">
          该 Agent 写下的记忆沿此生命周期推进。状态由写入者（该 Agent 自身）维护。
        </p>
        <div className="mt-4">
          <MemoryLifecycle stages={stages} />
        </div>
      </Card>
    </>
  );
}

function CapabilitiesTab({ agent }: { agent: AgentView }) {
  // Phase 0: capabilities are derived from the agent's last run's target tool.
  // Phase 1: read from agent registry.
  const known = ["warehouse.query", "pdf.read", "brief.write", "slack.post", "notion.append"];
  return (
    <Card pad="md">
      <header className="mb-3 flex items-center justify-between">
        <h2 className="m-0 text-h-3 font-extrabold">能力组合</h2>
        <Button variant="ghost" size="sm">添加 Skill</Button>
      </header>
      <p className="m-0 text-[11px] text-muted-fg-3">
        已绑定 {agent.runs.total > 0 ? "5" : "0"} 个 Skill，{agent.name} 实际可调用的工具集由策略引擎按 run 授权。
      </p>
      <div className="mt-3 flex flex-wrap items-center gap-2">
        {known.map((s) => (
          <Chip key={s} active={s !== "notion.append"}>{s}</Chip>
        ))}
      </div>
    </Card>
  );
}

function MemoryTab({ agent, memory }: { agent: AgentView; memory: AgentMemoryPayload }) {
  const byState = memory.count_by_state;
  const histogram: Array<{ state: MemoryState; label: string; tone: "primary" | "warning" | "muted" | "success" | "danger" }> = [
    { state: "active", label: "active · 活跃", tone: "success" },
    { state: "review", label: "review · 待复核", tone: "warning" },
    { state: "compressed", label: "compressed · 已压缩", tone: "muted" },
    { state: "expired", label: "expired · 14 天宽限", tone: "danger" },
    { state: "erased", label: "erased · 已擦除", tone: "muted" },
  ];
  return (
    <>
      <Card pad="md">
        <h2 className="m-0 text-h-3 font-extrabold">记忆分布（仅 {memory.agent_id}）</h2>
        <p className="m-0 mt-1 text-[11px] text-muted-fg-3">
          {memory.isolation_note}
        </p>
        <div className="mt-4 flex flex-wrap items-center gap-2">
          {histogram.map((h) => (
            <Tag key={h.state} tone={h.tone}>
              {h.label} · {byState[h.state] ?? 0}
            </Tag>
          ))}
        </div>
      </Card>

      <Card pad="md">
        <h2 className="m-0 text-h-3 font-extrabold">{memory.count} 条记录</h2>
        <ul className="m-0 mt-3 list-none divide-y divide-line p-0">
          {memory.records.length === 0 ? (
            <li className="py-4 text-center text-[12px] text-muted-fg-4">
              该 Agent 当前没有任何记忆。
            </li>
          ) : (
            memory.records.map((r) => <MemoryRow key={r.id} record={r} />)
          )}
        </ul>
      </Card>

      <MemoryWriter agentID={memory.agent_id} agentName={agent.name} />
    </>
  );
}

function MemoryRow({ record }: { record: MemoryRecord }) {
  const stateTone: Record<MemoryState, "primary" | "warning" | "muted" | "success" | "danger"> = {
    active: "success",
    review: "warning",
    compressed: "muted",
    expired: "danger",
    erased: "muted",
  };
  return (
    <li className="py-3">
      <div className="flex items-center gap-2">
        <Tag tone={stateTone[record.state]}>{record.state}</Tag>
        <span className="font-mono text-[10px] text-muted-fg-4">{record.id}</span>
        <span className="ml-auto text-[10px] text-muted-fg-4">
          {new Date(record.created_at).toLocaleString("zh-CN")}
        </span>
      </div>
      <p className="m-0 mt-1 text-[12px] leading-relaxed text-ink">{record.content}</p>
      <div className="mt-1 flex items-center gap-3 text-[10px] text-muted-fg-4">
        <span>source_run · <span className="font-mono">{record.source_run}</span></span>
        {record.recall_locked_at ? (
          <span className="inline-flex items-center gap-1 text-danger">
            <Lock size={9} /> 召回已锁定 · {new Date(record.recall_locked_at).toLocaleDateString("zh-CN")}
          </span>
        ) : null}
        {record.expires_at ? (
          <span className="inline-flex items-center gap-1">
            <Trash2 size={9} /> 计划擦除 · {new Date(record.expires_at).toLocaleDateString("zh-CN")}
          </span>
        ) : null}
      </div>
    </li>
  );
}

function VersionsTab({ agent: _agent }: { agent: AgentView }) {
  const versions = [
    { v: "v0.5", s: "draft" as const, time: "编辑中", detail: "接入 brief.write v2" },
    { v: "v0.4", s: "stable" as const, time: "3 天前", detail: "policy_bundle 升级到 pb_8F2A" },
    { v: "v0.3", s: "deprecated" as const, time: "11 天前", detail: "已被 v0.4 取代" },
  ];
  return (
    <Card pad="md">
      <header className="mb-3 flex items-center justify-between">
        <h2 className="m-0 text-h-3 font-extrabold">版本历史</h2>
        <Button variant="ghost" size="sm">历史</Button>
      </header>
      <ul className="m-0 list-none divide-y divide-line p-0">
        {versions.map((row) => (
          <li key={row.v} className="flex items-center gap-3 py-2.5">
            <span className="font-mono text-[12px] font-bold text-ink">{row.v}</span>
            <Tag
              tone={
                row.s === "stable" ? "success" : row.s === "draft" ? "primary" : "muted"
              }
            >
              {row.s === "stable" ? "运行" : row.s === "draft" ? "草稿" : "已弃用"}
            </Tag>
            <span className="text-[10px] text-muted-fg-4">{row.time}</span>
            <span className="ml-auto text-[11px] text-muted-fg-2">{row.detail}</span>
            {row.s === "stable" ? (
              <CheckCircle2 size={12} className="text-success" />
            ) : null}
          </li>
        ))}
      </ul>
    </Card>
  );
}

// ─────────────────────────────────────────────────────────────────────────────
// Safe fetchers — never let the page crash if Go is down
// ─────────────────────────────────────────────────────────────────────────────
async function safeGetAgent(id: string, cookie: string): Promise<AgentView | null> {
  try {
	return await getAgent(id, cookie);
  } catch {
    return null;
  }
}

async function safeGetAgentMemory(id: string, cookie: string): Promise<AgentMemoryPayload | null> {
  try {
	return await getAgentMemory(id, cookie);
  } catch {
    return null;
  }
}
