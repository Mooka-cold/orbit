"use client";

import Link from "next/link";
import { useMemo, useState } from "react";
import { ArrowLeft, CheckCircle2, CircleAlert, LoaderCircle, PlugZap, Save, ShieldCheck } from "lucide-react";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import type { BusinessTask } from "@/lib/api";

const API = process.env.NEXT_PUBLIC_ORBIT_API_URL || "http://localhost:8080";
type ConfigResult = { task: BusinessTask; required_plugins: string[]; missing_plugins: string[]; ready: boolean };
type InputConfig = { kind: string; description: string };
type OutputConfig = { kind: string; description: string; schedule: string; approval_required: boolean };

function record(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : {};
}

export function TaskConfiguration({ task: initialTask }: { task: BusinessTask }) {
  const previousInput = record(initialTask.input_status);
  const previousOutput = record(initialTask.output_status);
  const wechat = /微信|wechat/i.test(`${initialTask.title} ${initialTask.objective}`);
  const [task, setTask] = useState(initialTask);
  const [input, setInput] = useState<InputConfig>({
    kind: String(previousInput.kind || "manual"),
    description: String(previousInput.description || (wechat ? "由我提供文章标题、正文、封面和摘要" : "由我按任务需要提供资料")),
  });
  const [output, setOutput] = useState<OutputConfig>({
    kind: String(previousOutput.kind || (wechat ? "wechat" : "orbit")),
    description: String(previousOutput.description || (wechat ? "发布到已授权的微信公众号" : "在 Orbit 中生成可下载交付物")),
    schedule: String(previousOutput.schedule || "manual"),
    approval_required: previousOutput.approval_required !== false,
  });
  const [criteria, setCriteria] = useState(Array.isArray(task.completion_criteria) ? task.completion_criteria.join("\n") : "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<ConfigResult | null>(null);
  const complete = useMemo(() => input.description.trim() && output.description.trim(), [input, output]);

  async function submit(confirm: boolean) {
    setBusy(true); setError("");
    try {
      const response = await fetch(`${API}/api/business-tasks/${task.id}/configuration`, {
        method: "PATCH", credentials: "include", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ input, output, completion_criteria: criteria.split("\n").map(v => v.trim()).filter(Boolean), confirm }),
      });
      const body = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(body.error || `保存失败 (${response.status})`);
      const value = body as ConfigResult; setResult(value); setTask(value.task);
    } catch (e) { setError(e instanceof Error ? e.message : "保存失败"); }
    finally { setBusy(false); }
  }

  return <div className="grid gap-4 xl:grid-cols-[minmax(0,1fr)_320px]">
    <div className="space-y-4">
      <Card pad="lg">
        <div className="flex items-center gap-3"><Step number="1" done={Boolean(input.description.trim())}/><div><h2 className="m-0 text-h-3 font-extrabold">任务从哪里获得内容？</h2><p className="mb-0 mt-1 text-[10px] text-muted-fg-4">选择业务输入方式，不需要填写 Plugin 名称。</p></div></div>
        <div className="mt-4 grid gap-3 sm:grid-cols-2">
          <Field label="输入方式"><select value={input.kind} onChange={e=>setInput({...input,kind:e.target.value})} className="input"><option value="manual">每次人工提供</option><option value="file">上传文件</option><option value="url">网页或链接</option><option value="api">业务系统 API</option></select></Field>
          <Field label="需要提供什么"><input value={input.description} onChange={e=>setInput({...input,description:e.target.value})} className="input" placeholder="例如：标题、正文、封面和摘要"/></Field>
        </div>
      </Card>
      <Card pad="lg">
        <div className="flex items-center gap-3"><Step number="2" done={Boolean(output.description.trim())}/><div><h2 className="m-0 text-h-3 font-extrabold">Agent 最终要交付什么？</h2><p className="mb-0 mt-1 text-[10px] text-muted-fg-4">外部发布属于高风险动作，默认必须人工确认。</p></div></div>
        <div className="mt-4 grid gap-3 sm:grid-cols-2">
          <Field label="交付位置"><select value={output.kind} onChange={e=>setOutput({...output,kind:e.target.value})} className="input"><option value="orbit">Orbit 表格或文件</option><option value="file">下载文件</option><option value="webhook">发送到业务系统</option><option value="wechat">微信公众号</option></select></Field>
          <Field label="交付说明"><input value={output.description} onChange={e=>setOutput({...output,description:e.target.value})} className="input"/></Field>
          <Field label="运行方式"><select value={output.schedule} onChange={e=>setOutput({...output,schedule:e.target.value})} className="input"><option value="manual">按需手动发起</option><option value="daily">每天定时</option><option value="event">业务事件触发</option></select></Field>
          <label className="flex items-center gap-2 self-end rounded-md border border-line bg-warm-alt px-3 py-3 text-[10px] font-bold"><input type="checkbox" checked={output.approval_required} onChange={e=>setOutput({...output,approval_required:e.target.checked})}/>发布前需要负责人审批</label>
        </div>
      </Card>
      <Card pad="lg">
        <div className="flex items-center gap-3"><Step number="3" done={Boolean(criteria.trim())}/><div><h2 className="m-0 text-h-3 font-extrabold">怎样算完成？</h2><p className="mb-0 mt-1 text-[10px] text-muted-fg-4">每行一条可检查的标准；暂时不填也可以保存草稿。</p></div></div>
        <textarea value={criteria} onChange={e=>setCriteria(e.target.value)} rows={4} className="mt-4 w-full rounded-md border border-line p-3 text-[11px] leading-5" placeholder={wechat?"文章内容通过负责人审批\n微信公众号返回发布成功结果\n保留文章链接和发布回执":"交付物可以打开并满足目标"}/>
      </Card>
      {error&&<div className="rounded-md border border-danger/30 bg-danger/5 p-3 text-[10px] text-danger">{error}</div>}
      <div className="flex flex-wrap gap-2"><Link href={`/tasks/${task.id}`}><Button><ArrowLeft size={12}/>返回任务</Button></Link><Button disabled={busy||!complete} onClick={()=>void submit(false)}><Save size={12}/>保存草稿</Button><Button variant="primary" disabled={busy||!complete} onClick={()=>void submit(true)}>{busy?<LoaderCircle size={12} className="animate-spin"/>:<ShieldCheck size={12}/>}确认配置并检查能力</Button></div>
    </div>
    <aside className="space-y-4">
      <Card pad="md"><h2 className="m-0 text-h-3 font-extrabold">Agent 的理解</h2><p className="mt-3 text-[11px] leading-6 text-muted-fg-3">{task.objective}</p><div className="mt-3 rounded-md bg-warm-alt p-3 text-[10px] leading-5">当前阶段：{task.current_stage||"明确任务信息"}<br/>草稿会持续保存在这条任务中。</div></Card>
      <Card pad="md"><div className="flex items-center gap-2"><PlugZap size={15}/><h2 className="m-0 text-h-3 font-extrabold">执行能力检查</h2></div>{!result?<p className="mb-0 mt-3 text-[10px] leading-5 text-muted-fg-4">确认配置后，Orbit 会检索当前租户可用的 Plugin，并先做权限和健康度检查。</p>:result.ready?<div className="mt-3 flex gap-2 rounded-md bg-success/10 p-3 text-[10px] text-success"><CheckCircle2 size={14}/>所需能力已就绪，可以进入执行方案阶段。</div>:<div className="mt-3 rounded-md border border-warning/30 bg-warning/10 p-3"><div className="flex gap-2 text-[10px] font-bold text-warning"><CircleAlert size={14}/>还缺少执行能力</div><ul className="mb-0 mt-2 pl-5 font-mono text-[9px]">{result.missing_plugins.map(name=><li key={name}>{name}</li>)}</ul><p className="mb-0 mt-2 text-[9px] leading-5 text-muted-fg-3">任务和配置均已保存。安装并授权后可从这里继续，不会丢失当前信息。</p><Link href={`/skills?q=${encodeURIComponent(result.missing_plugins.join(" "))}`} className="mt-3 inline-block text-[10px] font-bold text-primary">前往 Plugin 中心 →</Link></div>}</Card>
    </aside>
  </div>;
}

function Step({number,done}:{number:string;done:boolean}) { return <span className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-full text-[11px] font-extrabold ${done?"bg-success text-white":"bg-warm text-muted-fg-3"}`}>{done?<CheckCircle2 size={15}/>:number}</span>; }
function Field({label,children}:{label:string;children:React.ReactNode}) { return <label className="text-[10px] font-bold text-muted-fg-3 [&_.input]:mt-1.5 [&_.input]:h-10 [&_.input]:w-full [&_.input]:rounded-md [&_.input]:border [&_.input]:border-line [&_.input]:bg-white [&_.input]:px-3 [&_.input]:text-[11px]">{label}{children}</label>; }
