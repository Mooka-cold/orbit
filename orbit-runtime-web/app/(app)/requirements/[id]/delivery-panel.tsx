"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { CheckCircle2, Circle, Code2, Download, LoaderCircle, RefreshCw, ShieldCheck, XCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import type { RequirementDelivery, RequirementDeliveryStage } from "@/lib/api";

const API = process.env.NEXT_PUBLIC_ORBIT_API_URL || "http://localhost:8080";
const STATES: Record<string, string> = { pending: "等待前序完成", queued: "排队中", running: "执行中", completed: "已完成", failed: "执行失败", cancelled: "已取消", awaiting_approval: "等待人工验收", approved: "已接受", rejected: "已拒绝", skipped: "未执行" };
const ROLES: Record<string, string> = { implement: "开发", developer: "开发", test: "测试", tester: "测试", review: "代码审查", reviewer: "代码审查", approval: "人工验收" };

export function DeliveryPanel({ requirementID, delivery, defaultAcceptance }: { requirementID: string; delivery: RequirementDelivery | null; defaultAcceptance: string[] }) {
  const router = useRouter();
  const [criteria, setCriteria] = useState((delivery?.acceptance?.length ? delivery.acceptance : defaultAcceptance).join("\n"));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [viewedEvidence, setViewedEvidence] = useState(false);
  const [confirmedEvidence, setConfirmedEvidence] = useState(false);
  const run = delivery?.run;
  const active = Boolean(run && ["queued", "planning", "running"].includes(run.state));
  const approvalPending = delivery?.approval?.state === "pending";
  const canStart = Boolean(delivery && (!run || run.state === "cancelled"));
  const acceptance = criteria.split("\n").map(line => line.trim()).filter(Boolean);
  const evidenceKey = `${run?.id || ""}:${delivery?.approval?.id || ""}`;
  useEffect(() => { setViewedEvidence(false); setConfirmedEvidence(false); setNote(""); }, [evidenceKey]);
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => router.refresh(), 2500);
    return () => window.clearInterval(timer);
  }, [active, router]);

  async function mutate(path: string, body: unknown) {
    setBusy(true); setError("");
    try {
      const response = await fetch(`${API}${path}`, { method: "POST", credentials: "include", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
      const result = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(result.error || `操作失败 (${response.status})`);
      router.refresh();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "操作失败，请重试"); }
    finally { setBusy(false); }
  }

  return <section aria-label="需求交付与验收" className="rounded-lg border border-line bg-white p-5 shadow-card">
    <div className="flex flex-wrap items-start justify-between gap-3">
      <div><h2 className="m-0 flex items-center gap-2 text-[14px] font-extrabold"><ShieldCheck size={17} className="text-primary"/>开发交付与验收</h2><p className="mb-0 mt-2 text-[11px] leading-5 text-muted-fg-3">确认验收标准后，开发、测试和审查 Agent 依次执行。接受交付代表本轮开发验收通过，合并与上线需另行完成。</p></div>
      {run && <span className="rounded-full bg-warm-alt px-3 py-1 text-[10px] font-bold">{run.state === "completed" ? "开发已验收 · 尚未代表上线" : STATES[run.state] || run.state}</span>}
    </div>
    {!delivery ? <div role="alert" className="mt-4 flex items-center justify-between gap-3 rounded-md bg-warning/10 p-3 text-[11px]"><span>交付信息暂时无法加载，暂不能启动或验收开发。</span><Button size="sm" onClick={() => router.refresh()}><RefreshCw size={12}/>重新加载</Button></div> : <>
      {canStart ? <div className="mt-4 rounded-md bg-warm-alt p-4"><label htmlFor="delivery-acceptance" className="block text-[11px] font-bold">本轮验收标准</label><p className="my-2 text-[10px] leading-5 text-muted-fg-3">每行一项可验证的结果。启动后保存为本轮快照，三个岗位都会依据同一标准交付。</p><textarea id="delivery-acceptance" value={criteria} onChange={event => setCriteria(event.target.value)} rows={3} placeholder="例如：需求详情页可查看开发、测试、审查的真实执行结果。" className="w-full rounded-md border border-line bg-white p-3 text-[11px] leading-6 outline-none focus:border-primary"/><div className="mt-3 flex flex-wrap items-center justify-between gap-3"><span className="text-[10px] text-muted-fg-4">在独立 Git 工作区执行，失败后保留已完成步骤与证据。</span><Button variant="primary" size="sm" disabled={busy || acceptance.length === 0} onClick={() => mutate(`/api/requirements/${requirementID}/develop`, { acceptance })}>{busy ? <LoaderCircle size={13} className="animate-spin"/> : <Code2 size={13}/>}{run ? "确认标准并重新开发" : "确认标准并开始开发"}</Button></div></div> : <div className="mt-4"><h3 className="m-0 text-[11px] font-bold">本轮验收标准</h3>{delivery.acceptance.length ? <ol className="mb-0 mt-2 list-decimal space-y-1 pl-5 text-[11px] leading-6 text-muted-fg-3">{delivery.acceptance.map((item, index) => <li key={index}>{item}</li>)}</ol> : <p className="mb-0 mt-2 text-[11px] text-muted-fg-4">本轮未记录验收标准，请结合需求讨论审查交付。</p>}</div>}
      {run && <>
        {delivery.checkpoints.some(cp => cp.kind === "repair_requested") && <div role="status" className="mt-4 rounded-md bg-warning/10 p-3 text-[11px] leading-6"><b>正在按返修闭环推进</b><p className="m-0">已记录 {delivery.checkpoints.filter(cp => cp.kind === "repair_requested").length} 次返修请求。开发修改后必须重新测试、审查；旧结论仅作历史证据。最多自动返修 2 轮，返修总时限 1 小时，最终仍需人工验收。</p></div>}
        <div className="mt-5 grid gap-3 lg:grid-cols-3">{delivery.stages.map(stage => <StageCard key={stage.id} stage={stage} onViewEvidence={() => setViewedEvidence(true)}/>)}</div>
        <div className="mt-4 grid gap-4 lg:grid-cols-2">
          <ArtifactList delivery={delivery} onView={() => setViewedEvidence(true)}/>
          <div className="rounded-md border border-line p-3"><h3 className="m-0 text-[11px] font-bold">恢复状态</h3><p className="mb-0 mt-2 text-[10px] leading-5 text-muted-fg-3">{delivery.recovery.reason || "执行状态已持久化。"}</p><p className="mb-0 mt-1 text-[10px] text-muted-fg-4">已完成 {delivery.recovery.completed_steps} 个步骤{delivery.recovery.next_step ? ` · 下一步：${delivery.recovery.next_step}` : ""}</p>{delivery.checkpoints.length > 0 && <details className="mt-2 text-[10px]"><summary className="cursor-pointer font-bold">查看 {delivery.checkpoints.length} 个恢复记录</summary><ul className="mb-0 mt-2 list-none space-y-2 p-0">{delivery.checkpoints.map(checkpoint => <li key={checkpoint.id} className="border-l-2 border-line pl-2 leading-5"><b>{checkpoint.reason || checkpoint.kind}</b><span className="block text-muted-fg-4">{checkpoint.safe_to_resume ? "可安全恢复" : "需检查执行现场"} · {formatTime(checkpoint.created_at)}</span></li>)}</ul></details>}{delivery.recovery.can_retry && <Button className="mt-3" size="sm" disabled={busy} onClick={() => mutate(`/api/work-runs/${run.id}/retry`, {})}><RefreshCw size={12}/>从失败步骤恢复</Button>}</div>
        </div>
        {run.error && <div role="alert" className="mt-4 rounded-md border border-primary/20 bg-primary-tint p-3 text-[11px] leading-6"><b className="block">本轮未能完成</b><span className="whitespace-pre-wrap break-words">{run.error}</span></div>}
        {approvalPending && <div className="mt-4 rounded-md border border-warning/30 bg-warning/10 p-4"><h3 className="m-0 text-[12px] font-bold">等待你验收开发结果</h3><p className="mb-0 mt-2 text-[11px] leading-6">{delivery.approval?.reason}</p><label className="mt-3 flex items-start gap-2 text-[11px] leading-5"><input type="checkbox" checked={confirmedEvidence} disabled={!viewedEvidence} onChange={event => setConfirmedEvidence(event.target.checked)} className="mt-1"/><span>我已查看上方交付物或步骤执行证据，并逐项核对验收标准。{!viewedEvidence && <span className="block text-[10px] text-muted-fg-4">请先打开一个交付物，或展开步骤中的执行证据。</span>}</span></label><textarea aria-label="验收意见" value={note} onChange={event => setNote(event.target.value)} rows={2} placeholder="填写验收意见；拒绝时请说明需要修正的问题。" className="mt-3 w-full rounded-md border border-line bg-white p-3 text-[11px] outline-none focus:border-primary"/><div className="mt-3 flex flex-wrap gap-2"><Button variant="primary" size="sm" disabled={busy || !delivery.ready || !viewedEvidence || !confirmedEvidence} onClick={() => mutate(`/api/approvals/${delivery.approval!.id}/decide`, { decision: "approved", note: note.trim() || "已查看执行证据并逐项核对验收标准，接受本轮开发交付。" })}><CheckCircle2 size={12}/>接受开发交付</Button><Button size="sm" disabled={busy || !note.trim()} onClick={() => mutate(`/api/approvals/${delivery.approval!.id}/decide`, { decision: "rejected", note: note.trim() })}><XCircle size={12}/>拒绝并说明问题</Button></div>{!delivery.ready && <p className="mb-0 mt-2 text-[10px] text-muted-fg-4">交付条件尚未全部满足，暂不能接受。</p>}</div>}
        {delivery.approval && !approvalPending && <p className="mb-0 mt-4 rounded-md bg-warm-alt p-3 text-[11px] leading-6">人工验收：{STATES[delivery.approval.state] || delivery.approval.state}{delivery.approval.decision_note ? ` · ${delivery.approval.decision_note}` : ""}</p>}
        <p className="mb-0 mt-3 break-all text-[9px] text-muted-fg-5">Run: {run.id}</p>
      </>}
    </>}
    {error && <div role="alert" className="mt-3 rounded-md bg-primary-tint p-3 text-[11px] text-primary">{error}</div>}
  </section>;
}

function StageCard({ stage, onViewEvidence }: { stage: RequirementDeliveryStage; onViewEvidence: () => void }) {
  const running = stage.state === "running";
  const hasOutput = stage.output !== undefined && stage.output !== null;
  return <article className="min-w-0 rounded-md border border-line p-3">
    <div className="flex items-center gap-2">{stage.state === "completed" ? <CheckCircle2 size={15} className="text-success"/> : stage.state === "failed" ? <XCircle size={15} className="text-primary"/> : running ? <LoaderCircle size={15} className="animate-spin text-primary"/> : <Circle size={15} className="text-muted-fg-5"/>}<b className="text-[11px]">{stage.name || ROLES[stage.role] || stage.role}</b><span className="ml-auto text-[9px] text-muted-fg-4">{STATES[stage.state] || stage.state}</span></div>
    <p className="mb-0 mt-2 text-[10px] leading-5">{stage.agent_name || stage.agent_id || "尚未分配 Agent"}<span className="block text-[9px] text-muted-fg-4">{ROLES[stage.role] || stage.role} · {stage.engine || "等待执行"} · 第 {stage.attempt || 0} 次执行</span></p>
    {stage.started_at && <p className="mb-0 mt-1 text-[9px] leading-5 text-muted-fg-5">开始 {formatTime(stage.started_at)}{stage.finished_at ? ` · 结束 ${formatTime(stage.finished_at)}` : ""}</p>}
    {stage.error && <p className="mb-0 mt-2 whitespace-pre-wrap break-words rounded bg-primary-tint p-2 text-[10px] leading-5 text-primary">{stage.error}</p>}
    {hasOutput ? <details className="mt-3" onToggle={event => { if (event.currentTarget.open) onViewEvidence(); }}><summary className="cursor-pointer text-[10px] font-bold text-primary">{running || stage.state === "pending" ? "查看历史证据（本轮需重新验证）" : "查看执行证据与报告"}</summary><StageEvidence output={stage.output} sessionID={stage.session_id}/></details> : <p className="mb-0 mt-3 text-[9px] text-muted-fg-5">尚无执行证据</p>}
  </article>;
}

function StageEvidence({ output, sessionID }: { output: unknown; sessionID?: string }) {
  const saved = evidenceRecord(output);
  const { engine_trace: _rawTrace, ...technical } = saved;
  const verdict = evidenceRecord(saved.verdict);
  const proof = evidenceRecord(saved.evidence);
  const criteria = Array.isArray(verdict.acceptance) ? verdict.acceptance.map(evidenceRecord) : [];
  const commands = Array.isArray(proof.commands) ? proof.commands.map(evidenceRecord) : [];
  const report = readableReport(typeof saved.engine_response === "string" ? saved.engine_response : typeof output === "string" && !Object.keys(saved).length ? output : "");
  const labels: Record<string, string> = { passed: "通过", failed: "未通过", blocked: "受阻" };
  return <div className="mt-3 space-y-3 text-[10px] leading-5">
    {typeof verdict.summary === "string" && <div className="rounded-md bg-warm-alt p-3"><b>{labels[String(verdict.verdict)] || "未提供明确结论"}</b><p className="mb-0 mt-1 whitespace-pre-wrap break-words">{verdict.summary}</p></div>}
    {criteria.length > 0 && <section><h4 className="m-0 text-[10px] font-bold">逐项验收证据</h4><ol className="mb-0 mt-2 list-none space-y-2 p-0">{criteria.map((criterion, index) => <li key={index} className="rounded-md border border-line p-2"><div className="flex items-start gap-2"><span className={`shrink-0 font-bold ${criterion.result === "passed" ? "text-success" : "text-primary"}`}>{labels[String(criterion.result)] || "未验证"}</span><b className="min-w-0 break-words">{typeof criterion.criterion === "string" ? criterion.criterion : `验收项 ${index + 1}`}</b></div><p className="mb-0 mt-1 whitespace-pre-wrap break-words text-muted-fg-3">{typeof criterion.evidence === "string" && criterion.evidence.trim() ? criterion.evidence : "未提供该项证据"}</p></li>)}</ol></section>}
    {report && <section><h4 className="m-0 text-[10px] font-bold">Agent 交付报告</h4><pre className="mb-0 mt-2 max-h-96 overflow-auto whitespace-pre-wrap break-words rounded-md bg-warm-alt p-3 font-sans text-[10px] leading-6">{report}</pre></section>}
    <section><h4 className="m-0 text-[10px] font-bold">实际执行命令</h4>{commands.length ? <ol className="mb-0 mt-2 list-none space-y-2 p-0">{commands.map((command, index) => <li key={index} className="rounded-md border border-line p-2"><div className="flex items-start gap-2"><code className="min-w-0 flex-1 whitespace-pre-wrap break-all">{typeof command.command === "string" ? command.command : "未记录命令"}</code><span className={`shrink-0 text-[9px] font-bold ${command.exit_code === 0 ? "text-success" : "text-primary"}`}>{typeof command.exit_code === "number" ? `退出码 ${command.exit_code}` : "退出码缺失"}</span></div><details className="mt-2"><summary className="cursor-pointer text-muted-fg-4">查看命令输出</summary><pre className="mb-0 mt-2 max-h-64 overflow-auto whitespace-pre-wrap break-words rounded-md bg-warm-alt p-2 text-[9px] leading-5">{typeof command.output === "string" && command.output ? command.output : "没有记录输出"}</pre></details></li>)}</ol> : <p className="mb-0 mt-1 text-muted-fg-4">尚无原生命令执行证据。</p>}</section>
    <details className="border-t border-line pt-2"><summary className="cursor-pointer text-[9px] text-muted-fg-5">开发者排障信息（非验收报告）</summary>{sessionID && <p className="my-2 break-all text-[9px] text-muted-fg-5">原生会话：{sessionID}</p>}<p>原始流式片段不在此展开，请按需下载下方诊断归档。旧记录的轨迹可能已截断，不代表完整审计。</p>{typeof saved.trace_artifact_id === "string" && saved.trace_artifact_id && <a className="text-primary underline" href={`${API}/api/artifacts/${encodeURIComponent(saved.trace_artifact_id)}`} target="_blank" rel="noreferrer">下载原始诊断轨迹</a>}<pre className="mb-0 mt-2 max-h-80 overflow-auto whitespace-pre-wrap break-words rounded-md bg-warm-alt p-2 text-[9px] leading-5">{JSON.stringify(technical, null, 2)}</pre></details>
  </div>;
}

function readableReport(report: string) {
  return report.replace(/```(?:json)?\s*([\s\S]*?)```/g, (block, contents: string) => {
    try { return JSON.parse(contents)?.orbit_delivery ? "" : block; } catch { return block; }
  }).trim();
}

function ArtifactList({ delivery, onView }: {delivery: RequirementDelivery; onView: () => void}) {
  const technical = (name: string) => name.endsWith("native-trace.json") || name.endsWith("evidence.json");
  const renderItems = (debug: boolean) => <ul className="mb-0 mt-2 list-none space-y-2 p-0">{delivery.artifacts.filter(a => technical(a.name) === debug).map(artifact => {
    const stage = delivery.stages.find(s => artifact.name.startsWith(`${s.id}-`));
    const attempt = artifact.name.match(/-attempt-(\d+)-/)?.[1];
    const title = artifact.name.endsWith("report.md") ? "交付报告" : artifact.name.endsWith("changes.patch") ? "代码补丁" : artifact.name.endsWith("evidence.json") ? "结构化执行证据" : artifact.name.endsWith("native-trace.json") ? "原始诊断轨迹" : artifact.name;
    return <li key={artifact.id}><a href={`${API}/api/artifacts/${encodeURIComponent(artifact.id)}`} target="_blank" rel="noreferrer" onClick={debug ? undefined : onView} className="flex items-start gap-2 text-[11px] font-bold text-primary underline"><Download size={13}/><span>{stage ? `${ROLES[stage.role] || stage.role} · ` : ""}{title}{attempt ? ` · 第 ${attempt} 次` : ""}<span className="block text-[9px] font-normal text-muted-fg-4">{formatBytes(artifact.size)}</span></span></a><details className="mt-1 text-[9px] text-muted-fg-5"><summary>文件信息与校验</summary><p className="break-all">{artifact.name}<br/>SHA-256: {artifact.sha256 || "未提供"}<br/>{formatTime(artifact.created_at)}</p></details></li>;
  })}</ul>;
  return <div className="rounded-md border border-line p-3"><h3 className="m-0 text-[11px] font-bold">交付报告与代码</h3><p className="text-[10px] text-muted-fg-4">先看岗位结论和代码补丁；技术日志仅用于核实或排障。历史尝试保留，不代表最新结论。</p>{renderItems(false)}{!delivery.artifacts.length && <p className="text-[10px]">尚未生成交付物。</p>}<details className="mt-3 border-t border-line pt-2"><summary className="cursor-pointer text-[10px]">开发者诊断归档</summary><p className="text-[10px]">原始轨迹可能较大。新归档标明是否截断；旧记录完整性未知。不会仅凭原始日志认定验收通过。</p>{renderItems(true)}</details></div>;
}

function evidenceRecord(value: unknown): Record<string, unknown> {
  if (typeof value === "string") { try { return evidenceRecord(JSON.parse(value)); } catch { return {}; } }
  return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : {};
}

function formatTime(value: string) { return value ? new Date(value).toLocaleString("zh-CN", { hour12: false }) : "未记录时间"; }
function formatBytes(value: number) { return value < 1024 ? `${value} B` : value < 1024 * 1024 ? `${(value / 1024).toFixed(1)} KB` : `${(value / (1024 * 1024)).toFixed(1)} MB`; }
