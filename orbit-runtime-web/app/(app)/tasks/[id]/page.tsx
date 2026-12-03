import Link from "next/link";
import { cookies } from "next/headers";
import { notFound } from "next/navigation";
import { Bot, CalendarClock, CheckCircle2, Circle, Download, FileText, ShieldCheck, TriangleAlert } from "lucide-react";
import { Topbar } from "@/components/ui/topbar";
import { Card } from "@/components/ui/card";
import { Tag } from "@/components/ui/tag";
import { getBusinessTask } from "@/lib/api";
import { deadlineText, HEALTH_LABEL, TASK_STATUS, healthTone, relativeTime, statusTone } from "@/lib/business-ui";

const API = process.env.NEXT_PUBLIC_ORBIT_API_URL || "http://localhost:8080";

export default async function TaskDetailPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  const detail = await getBusinessTask(id, (await cookies()).toString()).catch(() => null);
  if (!detail) notFound();
  const task = detail.task;
  const needsConfiguration = task.status === "configuring";
  return <>
    <Topbar crumbs={[{ label: "任务", href: "/tasks" }, { label: task.title }]} title={task.title} subtitle={`${task.team_name} · 当前需要：${task.attention_reason || "等待 Agent 按计划完成"}`}/>
    <div className="grid gap-4 xl:grid-cols-[minmax(0,1fr)_320px]">
      <div className="space-y-4">
        <Card pad="lg">
          <div className="flex flex-wrap items-center gap-2"><Tag tone={statusTone(task.status)}>{TASK_STATUS[task.status] || task.status}</Tag><Tag tone={healthTone(task.health)}>{HEALTH_LABEL[task.health] || task.health}</Tag><span className="text-[10px] text-muted-fg-4">优先级 · {task.priority}</span></div>
          <h2 className="mb-0 mt-5 text-h-3 font-extrabold">目标与完成标准</h2><p className="mb-0 mt-2 text-[12px] leading-6 text-muted-fg-2">{task.objective}</p>
          {needsConfiguration && <div className="mt-4 rounded-md border border-warning/30 bg-warning/10 p-4"><div className="flex items-center gap-2"><TriangleAlert size={15} className="text-warning"/><b className="text-[11px]">任务还需要配置</b></div><p className="mb-0 mt-2 text-[10px] leading-5 text-muted-fg-3">Agent 会引导你确认内容来源、交付位置、运行方式、完成标准和审批要求，草稿会随时保存。</p><Link href={`/tasks/${task.id}/configure`} className="mt-3 inline-flex rounded-md bg-primary px-4 py-2 text-[10px] font-bold text-white">继续配置这条任务 →</Link></div>}
        </Card>
        {detail.steps.length > 0 && <Card pad="lg"><h2 className="m-0 text-h-3 font-extrabold">当前进展</h2><div className="mt-4 space-y-2">{detail.steps.map((step, index) => <div key={step.id} className="flex items-start gap-3 rounded-md border border-line-soft p-3">{step.state === "completed" ? <CheckCircle2 size={15} className="mt-0.5 text-success"/> : <Circle size={15} className="mt-0.5 text-muted-fg-5"/>}<div className="min-w-0 flex-1"><div className="flex gap-2"><b className="text-[11px]">{index + 1}. {step.name}</b><span className="text-[9px] text-muted-fg-5">{step.state}</span></div>{step.error && <div className="mt-1 text-[10px] text-primary">{step.error}</div>}</div><span className="text-[9px] text-muted-fg-5">{step.capability || step.kind}</span></div>)}</div></Card>}
        {detail.artifacts.length > 0 && <Card pad="lg"><h2 className="m-0 text-h-3 font-extrabold">交付物</h2><p className="mt-1 text-[10px] text-muted-fg-4">这些是任务实际产生的业务结果。</p><div className="mt-3 grid gap-2 sm:grid-cols-2">{detail.artifacts.map(artifact => <a key={artifact.id} href={`${API}/api/artifacts/${artifact.id}`} className="flex items-center gap-3 rounded-md border border-line p-3 hover:bg-warm-alt"><FileText size={16} className="text-primary"/><span className="min-w-0 flex-1"><b className="block truncate text-[11px]">{artifact.name}</b><span className="text-[9px] text-muted-fg-5">{artifact.media_type} · {artifact.size} bytes</span></span><Download size={12}/></a>)}</div></Card>}
        <Card pad="lg"><details><summary className="cursor-pointer text-[11px] font-extrabold">查看技术执行详情</summary><div className="mt-4 rounded-md bg-warm-alt p-4 font-mono text-[9px] leading-5 text-muted-fg-3">BusinessTask {task.id}<br/>Work {task.work_id || "未绑定"}<br/>Run {task.current_run_id || "未启动"}<br/>Agent {task.owner_agent_id || "未分配"}</div></details></Card>
      </div>
      <aside className="space-y-4">
        <Card pad="md"><h2 className="m-0 text-h-3 font-extrabold">责任与时间</h2><dl className="mt-4 space-y-3 text-[10px]"><Row label="主 Agent"><Bot size={11}/>{task.owner_agent_id || "待分配"}</Row><Row label="截止时间"><CalendarClock size={11}/>{deadlineText(task.deadline_at)}</Row><Row label="SLA">{task.sla_minutes} 分钟</Row><Row label="成本">${task.cost_usd.toFixed(2)} / ${task.budget_usd.toFixed(2)}</Row></dl></Card>
        {detail.approval_state && <Card pad="md"><div className="flex items-center gap-2"><ShieldCheck size={15} className="text-warning"/><h2 className="m-0 text-h-3 font-extrabold">审批</h2></div><p className="mt-2 text-[10px] text-muted-fg-3">当前状态：{detail.approval_state}</p>{detail.approval_state === "pending" && <Link href="/works" className="text-[10px] font-bold text-primary">查看并审批 →</Link>}</Card>}
        <Card pad="md"><h2 className="m-0 text-h-3 font-extrabold">关键时间线</h2><div className="mt-3 space-y-3">{detail.events.map(event => <div key={event.id} className="border-l-2 border-line pl-3"><b className="block text-[10px]">{event.summary}</b><span className="mt-1 block text-[9px] text-muted-fg-5">{relativeTime(event.created_at)} · {event.actor_type}</span></div>)}{!detail.events.length && <div className="text-[10px] text-muted-fg-4">执行事件将在这里显示</div>}</div></Card>
      </aside>
    </div>
  </>;
}

function Row({ label, children }: { label: string; children: React.ReactNode }) { return <div className="flex justify-between gap-3"><dt className="text-muted-fg-4">{label}</dt><dd className="m-0 flex items-center gap-1 font-bold">{children}</dd></div>; }
