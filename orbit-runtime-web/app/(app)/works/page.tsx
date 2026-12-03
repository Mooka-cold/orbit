"use client";

import { useCallback, useEffect, useState } from "react";
import { CheckCircle2, Circle, Database, FileText, Link2, LoaderCircle, Play, RotateCcw, Send, ShieldCheck, Upload, XCircle } from "lucide-react";
import { Topbar } from "@/components/ui/topbar";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";

const API = process.env.NEXT_PUBLIC_ORBIT_API_URL || "http://localhost:8080";
type Step = { id: string; name: string; kind: string; skill?: string; instructions?: string; state?: string; error?: string; output?: unknown };
type Port = { id: string; name: string; kind: string; required: boolean; media_types?: string[]; plugin?: string };
type Work = { id: string; name: string; objective: string; prompt: string; owner_agent_id: string; status: string; current_version: number; budget_usd: number; deadline_minutes: number; steps: Step[]; input_ports?: Port[]; output_ports?: Port[]; updated_at: string };
type Artifact = { id: string; name: string; media_type: string; size: number; sha256: string };
type Resource = { id: string; name: string; kind: string; media_type: string; size: number; sha256?: string; source_plugin: string; schema?: { columns?: Array<{name:string;type:string}> } };
type Approval = { id: string; state: string; reason: string };
type Checkpoint = { id: string; kind: string; reason: string; safe_to_resume: boolean; created_at: string };
type WorkRun = { id: string; work_id: string; state: string; steps: Step[]; artifacts: Artifact[]; approval_id?: string; error?: string; created_at: string; dsh_session_id?: string; runtime_generation?: number };

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`${API}${path}`, { ...init, credentials: "include", cache: "no-store", headers: { "Content-Type": "application/json", ...(init?.headers || {}) } });
  const body = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(body.error || `请求失败 (${response.status})`);
  return body as T;
}

export default function WorksPage() {
  const [works, setWorks] = useState<Work[]>([]);
  const [selected, setSelected] = useState<Work | null>(null);
  const [runs, setRuns] = useState<WorkRun[]>([]);
  const [activeRun, setActiveRun] = useState<WorkRun | null>(null);
  const [approval, setApproval] = useState<Approval | null>(null);
  const [checkpoints, setCheckpoints] = useState<Checkpoint[]>([]);
  const [handoff, setHandoff] = useState("");
  const [prompt, setPrompt] = useState("每天读取销售 CSV，识别明显低于历史均值的门店，生成经营日报，经负责人审批后投递。");
  const [resource, setResource] = useState<Resource | null>(null);
  const [threshold, setThreshold] = useState(20);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const loadWorks = useCallback(async () => {
    try {
      const data = await request<{ works: Work[] }>("/api/works");
      const items = data.works || [];
      setWorks(items);
      setSelected((current) => current ? items.find((item) => item.id === current.id) || items[0] || null : items[0] || null);
    } catch (e) { setError(e instanceof Error ? e.message : "加载失败"); }
  }, []);

  const loadRuns = useCallback(async (workID: string) => {
    const data = await request<{ runs: WorkRun[] }>(`/api/works/${workID}/runs`);
    const items = data.runs || [];
    setRuns(items);
    if (items[0]) {
      const detail = await request<{ run: WorkRun; approval?: Approval; checkpoints?: Checkpoint[] }>(`/api/work-runs/${items[0].id}`);
      setActiveRun(detail.run);
      setApproval(detail.approval || null);
      setCheckpoints(detail.checkpoints || []);
    }
  }, []);

  useEffect(() => { void loadWorks(); }, [loadWorks]);
  useEffect(() => { if (selected) void loadRuns(selected.id).catch(() => undefined); }, [selected?.id, loadRuns]);
  useEffect(() => {
    if (!selected || !activeRun || !["queued", "planning", "running"].includes(activeRun.state)) return;
    const timer = window.setInterval(() => void loadRuns(selected.id), 1000);
    return () => window.clearInterval(timer);
  }, [selected, activeRun, loadRuns]);

  async function createDraft() {
    setBusy(true); setError("");
    try { const item = await request<Work>("/api/works/drafts", { method: "POST", body: JSON.stringify({ prompt }) }); await loadWorks(); setSelected(item); }
    catch (e) { setError(e instanceof Error ? e.message : "创建失败"); }
    finally { setBusy(false); }
  }

  async function saveDraft() {
    if (!selected) return;
    setBusy(true);
    try {
      const item = await request<Work>(`/api/works/${selected.id}`, { method: "PATCH", body: JSON.stringify({ name: selected.name, objective: selected.objective, owner_agent_id: selected.owner_agent_id, budget_usd: selected.budget_usd, deadline_minutes: selected.deadline_minutes }) });
      setSelected(item); await loadWorks();
    } catch (e) { setError(e instanceof Error ? e.message : "保存失败"); }
    finally { setBusy(false); }
  }

  async function publish() {
    if (!selected) return;
    setBusy(true);
    try { setSelected(await request<Work>(`/api/works/${selected.id}/publish`, { method: "POST" })); await loadWorks(); }
    catch (e) { setError(e instanceof Error ? e.message : "发布失败"); }
    finally { setBusy(false); }
  }

  async function startRun() {
    if (!selected || !resource) return;
    setBusy(true); setApproval(null);
    try {
      const item = await request<WorkRun>(`/api/works/${selected.id}/runs`, { method: "POST", body: JSON.stringify({ input: { resource_ref: resource.id, threshold_percent: threshold }, input_bindings: [{ port_id: "sales_data", resource_ref: resource.id, version: 1 }, { port_id: "threshold", value: threshold }], output_bindings: [{ port_id: "anomaly_table", plugin: "table.render", target: "orbit" }, { port_id: "daily_report", plugin: "artifact.store", target: "minio" }], idempotency_key: crypto.randomUUID(), trigger_type: "manual" }) });
      setActiveRun(item); await loadRuns(selected.id);
    } catch (e) { setError(e instanceof Error ? e.message : "试运行失败"); }
    finally { setBusy(false); }
  }

  async function uploadResource(file?: File) {
    if (!file) return;
    setBusy(true); setError("");
    try {
      const form = new FormData(); form.append("workspace_id", "workspace_default"); form.append("file", file);
      const response = await fetch(`${API}/api/resources/upload`, { method: "POST", credentials: "include", body: form });
      const body = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(body.error || `上传失败 (${response.status})`);
      setResource(body as Resource);
    } catch (e) { setError(e instanceof Error ? e.message : "上传失败"); }
    finally { setBusy(false); }
  }

  async function decide(decision: "approved" | "rejected") {
    if (!approval || !selected) return;
    setBusy(true);
    try { await request(`/api/approvals/${approval.id}/decide`, { method: "POST", body: JSON.stringify({ decision, note: "Work Center 人工决策" }) }); await loadRuns(selected.id); }
    catch (e) { setError(e instanceof Error ? e.message : "审批失败"); }
    finally { setBusy(false); }
  }

  async function createHandoff() {
    if (!activeRun) return; setBusy(true);
    try { const item = await request<{id:string}>(`/api/work-runs/${activeRun.id}/handoffs`, { method: "POST", body: JSON.stringify({ target_engine: "codex" }) }); setHandoff(item.id); }
    catch (e) { setError(e instanceof Error ? e.message : "创建接管清单失败"); }
    finally { setBusy(false); }
  }

  return <>
    <Topbar crumbs={[{ label: "工作流" }]} title="工作流" subtitle="描述目标、检查流程草案、绑定数据、沙箱试跑、审批发布，并从这里审计全过程。" />
    {error && <div className="mb-4 rounded-md border border-primary/20 bg-primary-tint p-3 text-[11px] text-primary">{error}</div>}
    <div className="grid gap-4 xl:grid-cols-[330px_minmax(0,1fr)]">
      <div className="space-y-4">
        <Card pad="lg">
          <h2 className="m-0 text-h-3 font-extrabold">创建一项工作</h2>
          <p className="text-[11px] leading-5 text-muted-fg-3">自然语言会先生成可编辑草案，不会直接产生外部副作用。</p>
          <textarea value={prompt} onChange={(e) => setPrompt(e.target.value)} rows={6} className="w-full resize-y rounded-md border border-line bg-white p-3 text-[12px] leading-5 outline-none focus:border-primary" />
          <Button variant="primary" fullWidth disabled={busy || !prompt.trim()} onClick={createDraft} className="mt-3"><Send size={13}/>{busy ? "处理中…" : "生成流程草案"}</Button>
        </Card>
        <Card pad="sm">
          <div className="px-1 pb-2 text-[10px] font-extrabold uppercase tracking-wider text-muted-fg-5">我的工作</div>
          <div className="space-y-1">
            {works.length === 0 && <div className="p-3 text-[11px] text-muted-fg-4">还没有工作，先创建一个草案。</div>}
            {works.map((item) => <button key={item.id} onClick={() => { setSelected(item); setActiveRun(null); }} className={`w-full rounded-md border-0 p-3 text-left ${selected?.id === item.id ? "bg-primary-tint" : "bg-transparent hover:bg-warm"}`}>
              <div className="truncate text-[12px] font-extrabold">{item.name}</div><div className="mt-1 flex justify-between text-[9px] text-muted-fg-4"><span>{item.status} · v{item.current_version}</span><span>{new Date(item.updated_at).toLocaleDateString()}</span></div>
            </button>)}
          </div>
        </Card>
      </div>

      {!selected ? <Card pad="lg"><div className="py-24 text-center text-muted-fg-4">选择或创建一项工作</div></Card> : <div className="space-y-4">
        <Card pad="lg">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div><div className="text-[10px] font-bold uppercase tracking-wider text-primary">{selected.status} · version {selected.current_version}</div><h2 className="m-0 mt-1 text-[20px] font-extrabold">流程草案</h2></div>
            <div className="flex gap-2">{selected.status === "draft" && <><Button disabled={busy} onClick={saveDraft}>保存草案</Button><Button variant="primary" disabled={busy} onClick={publish}><ShieldCheck size={13}/>确认并发布</Button></>}</div>
          </div>
          <div className="mt-5 grid gap-3 sm:grid-cols-2">
            <label className="text-[10px] font-bold text-muted-fg-3">名称<input disabled={selected.status !== "draft"} value={selected.name} onChange={(e) => setSelected({ ...selected, name: e.target.value })} className="mt-1.5 h-10 w-full rounded-md border border-line px-3 text-[12px] disabled:bg-warm" /></label>
            <label className="text-[10px] font-bold text-muted-fg-3">岗位 Agent<input disabled={selected.status !== "draft"} value={selected.owner_agent_id} onChange={(e) => setSelected({ ...selected, owner_agent_id: e.target.value })} className="mt-1.5 h-10 w-full rounded-md border border-line px-3 text-[12px] disabled:bg-warm" /></label>
            <label className="sm:col-span-2 text-[10px] font-bold text-muted-fg-3">目标<textarea disabled={selected.status !== "draft"} value={selected.objective} onChange={(e) => setSelected({ ...selected, objective: e.target.value })} rows={2} className="mt-1.5 w-full rounded-md border border-line p-3 text-[12px] disabled:bg-warm" /></label>
          </div>
          <ol className="m-0 mt-5 list-none space-y-2 p-0">{selected.steps.map((step, index) => <li key={step.id} className="flex items-center gap-3 rounded-md border border-line-soft bg-warm-alt p-3"><span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-white text-[10px] font-extrabold">{index + 1}</span><div className="min-w-0 flex-1"><div className="text-[12px] font-extrabold">{step.name}</div><div className="mt-0.5 truncate text-[10px] text-muted-fg-4">{step.kind} · {step.skill || "人工控制点"} · {step.instructions}</div></div></li>)}</ol>
          <div className="mt-5 grid gap-3 md:grid-cols-2"><PortList title="输入契约" ports={selected.input_ports || []}/><PortList title="输出契约" ports={selected.output_ports || []}/></div>
        </Card>

        <Card pad="lg">
          <div className="flex items-center justify-between gap-3"><div><h2 className="m-0 text-h-3 font-extrabold">绑定输入并试运行</h2><p className="mb-0 text-[10px] text-muted-fg-4">文件先进入企业共享空间，再通过不可变 Resource 引用绑定本次运行。</p></div><Button variant="dark" disabled={busy || selected.status !== "published" || !resource} onClick={startRun}><Play size={12}/>启动运行</Button></div>
          {selected.status !== "published" && <div className="mt-3 rounded-md bg-warm p-3 text-[10px] text-muted-fg-3">先确认流程并发布不可变版本，才能运行。</div>}
          <div className="mt-4 grid gap-3 md:grid-cols-[1fr_180px]">
            <div className="rounded-md border border-line bg-warm-alt p-4">{resource ? <div className="flex items-start gap-3"><Database size={18} className="mt-0.5 text-success"/><div className="min-w-0 flex-1"><b className="block truncate text-[12px]">{resource.name}</b><div className="mt-1 text-[9px] text-muted-fg-4">{resource.kind} · {resource.media_type} · {resource.size} bytes</div><div className="mt-2 flex flex-wrap gap-1">{resource.schema?.columns?.map((column)=><span key={column.name} className="rounded bg-white px-2 py-1 font-mono text-[8px]">{column.name}</span>)}</div><label className="mt-3 inline-flex cursor-pointer items-center gap-1 text-[9px] font-bold text-primary"><Upload size={11}/>更换文件<input type="file" accept=".csv,text/csv" className="hidden" onChange={(e)=>void uploadResource(e.target.files?.[0])}/></label></div></div> : <label className="flex min-h-28 cursor-pointer flex-col items-center justify-center rounded-md border border-dashed border-line bg-white text-center"><Upload size={20} className="text-primary"/><b className="mt-2 text-[11px]">上传销售 CSV</b><span className="mt-1 text-[9px] text-muted-fg-4">保存到 MinIO，并记录 Schema、Hash 和数据血缘</span><input type="file" accept=".csv,text/csv" className="hidden" onChange={(e)=>void uploadResource(e.target.files?.[0])}/></label>}</div>
            <label className="text-[10px] font-bold text-muted-fg-3">异常阈值 (%)<input type="number" value={threshold} onChange={(e) => setThreshold(Number(e.target.value))} className="mt-1.5 h-10 w-full rounded-md border border-line px-3"/><div className="mt-3 text-[9px] leading-5 text-muted-fg-5">输入插件：file.upload<br/>读取插件：csv.read<br/>结果：Table + Markdown + CSV</div></label>
          </div>
        </Card>

        {activeRun && <Card pad="lg">
          <div className="flex items-center justify-between"><div><h2 className="m-0 text-h-3 font-extrabold">运行轨迹</h2><div className="mt-1 font-mono text-[9px] text-muted-fg-5">{activeRun.id}{activeRun.dsh_session_id ? ` · Engine Session ${activeRun.dsh_session_id}${activeRun.runtime_generation ? ` · generation ${activeRun.runtime_generation}` : ""}` : ""}</div></div><RunBadge state={activeRun.state}/></div>
          {activeRun.error && <div className="mt-3 rounded-md bg-primary-tint p-3 text-[10px] text-primary">{activeRun.error}</div>}
          <div className="mt-4 space-y-2">{activeRun.steps.map((step) => <div key={step.id} className="rounded-md border border-line-soft p-3"><div className="flex items-center gap-2"><StepIcon state={step.state || "pending"}/><b className="text-[11px]">{step.name}</b><span className="ml-auto text-[9px] text-muted-fg-4">{step.skill || step.kind}</span></div>{step.error && <div className="mt-2 text-[10px] text-primary">{step.error}</div>}</div>)}</div>
          {approval?.state === "pending" && <div className="mt-4 flex flex-wrap items-center gap-3 rounded-md border border-warning/30 bg-warning/10 p-4"><ShieldCheck size={16}/><div className="min-w-0 flex-1"><b className="block text-[11px]">等待负责人审批</b><span className="text-[10px] text-muted-fg-4">{approval.reason}</span></div><Button disabled={busy} onClick={() => decide("rejected")}>拒绝</Button><Button disabled={busy} variant="primary" onClick={() => decide("approved")}>批准并继续</Button></div>}
          {activeRun.artifacts?.length > 0 && <div className="mt-4 grid gap-2 sm:grid-cols-2">{activeRun.artifacts.map((artifact) => <a href={`${API}/api/artifacts/${artifact.id}`} key={artifact.id} className="flex items-center gap-3 rounded-md bg-warm-alt p-3 hover:bg-warm"><FileText size={15} className="text-primary"/><div><b className="block text-[11px]">{artifact.name} ↓</b><span className="text-[9px] text-muted-fg-5">{artifact.media_type} · {artifact.size} bytes · {artifact.sha256.slice(0, 10)}</span></div></a>)}</div>}
          {checkpoints.length > 0 && <div className="mt-4 rounded-md border border-line p-3"><b className="text-[10px]">安全恢复点</b><div className="mt-2 space-y-1">{checkpoints.map((item)=><div key={item.id} className="flex gap-2 text-[9px] text-muted-fg-4"><ShieldCheck size={11} className={item.safe_to_resume?"text-success":"text-warning"}/><span>{item.kind} · {item.reason}</span><span className="ml-auto">{new Date(item.created_at).toLocaleTimeString()}</span></div>)}</div></div>}
          <div className="mt-4 flex items-center gap-2"><Button disabled={busy} onClick={createHandoff}>生成 Codex 接管清单</Button>{handoff && <span className="font-mono text-[9px] text-success">{handoff}</span>}</div>
          {activeRun.state === "failed" && <Button className="mt-4" onClick={async () => { await request(`/api/work-runs/${activeRun.id}/retry`, { method: "POST" }); await loadRuns(selected.id); }}><RotateCcw size={12}/>从失败步骤重试</Button>}
        </Card>}
        {runs.length > 1 && <div className="text-right text-[10px] text-muted-fg-5">该工作共有 {runs.length} 次运行</div>}
      </div>}
    </div>
  </>;
}

function RunBadge({ state }: { state: string }) { const colors: Record<string, string> = { completed: "bg-success/10 text-success", failed: "bg-primary-tint text-primary", awaiting_approval: "bg-warning/10 text-warning" }; return <span className={`rounded-pill px-3 py-1 text-[10px] font-extrabold ${colors[state] || "bg-warm text-ink"}`}>{state}</span>; }
function StepIcon({ state }: { state: string }) { if (state === "completed") return <CheckCircle2 size={14} className="text-success"/>; if (state === "failed") return <XCircle size={14} className="text-primary"/>; if (state === "running") return <LoaderCircle size={14} className="animate-spin text-primary"/>; return <Circle size={14} className="text-muted-fg-6"/>; }
function PortList({title,ports}:{title:string;ports:Port[]}) { return <div className="rounded-md border border-line p-3"><div className="text-[9px] font-extrabold uppercase tracking-wider text-muted-fg-4">{title}</div><div className="mt-2 space-y-2">{ports.length===0?<div className="text-[9px] text-muted-fg-5">旧版本尚未声明端口</div>:ports.map(port=><div key={port.id} className="flex items-center gap-2 text-[10px]">{title.startsWith("输入")?<Link2 size={11}/>:<FileText size={11}/>}<b>{port.name}</b><span className="ml-auto text-muted-fg-5">{port.plugin} · {port.required?"必需":"可选"}</span></div>)}</div></div> }
