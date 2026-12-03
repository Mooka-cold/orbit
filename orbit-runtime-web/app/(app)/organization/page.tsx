"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { Bot, Building2, Check, LoaderCircle, MessageSquare, Plus, Search, Tags, WandSparkles, X } from "lucide-react";
import { Topbar } from "@/components/ui/topbar";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";

const API = process.env.NEXT_PUBLIC_ORBIT_API_URL || "http://localhost:8080";
const ROLE_TAGS = [
  ["orbit_pm_agent", "产品", "澄清需求并组织协作"],
  ["orbit_architect_agent", "架构", "设计架构、接口和数据模型"],
  ["orbit_dev_agent", "研发", "使用 Codex 编写与测试代码"],
  ["orbit_test_agent", "测试", "验证变更并提交测试证据"],
  ["orbit_reviewer_agent", "审查", "审计结果、风险和交付物"],
  ["orbit_release_agent", "发布", "构建、发布、回滚和线上观察"],
] as const;
const TEAM_PRESET = [
  ["orbit_pm_agent","Orbit 产品 Agent"],
  ["orbit_architect_agent","Orbit 架构 Agent"],
  ["orbit_dev_agent","Orbit Dev Agent"],
  ["orbit_test_agent","Orbit 测试 Agent"],
  ["orbit_reviewer_agent","Orbit 审查 Agent"],
  ["orbit_release_agent","Orbit 发布 Agent"],
] as const;

type Department = { id: string; name: string };
type Position = { id: string; department_id?: string; name: string; responsibilities: string[]; allowed_skills: string[]; budget_usd: number; sla_minutes: number };
type Agent = { id: string; name: string; position_id?: string; engine: string; fallback_engines?: string[]; model: string; status: string; current_load: number; success_rate: number; tags?: string[] };
type Assignment = { id: string; work_run_id: string; agent_id: string; state: string; depth: number; context: { objective: string } };
type Thread = { id: string; title: string; work_run_id: string; participant_agent_ids: string[]; messages: { id: string; type: string; sender_agent_id: string; content: string; created_at: string }[] };
type Organization = { departments: Department[]; positions: Position[]; agents: Agent[]; assignments: Assignment[]; threads: Thread[] };

async function call<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`${API}${path}`, { ...init, credentials: "include", cache: "no-store", headers: { "Content-Type": "application/json", ...(init?.headers || {}) } });
  const body = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(body.error || `请求失败 (${response.status})`);
  return body as T;
}

export default function OrganizationPage() {
  const [data, setData] = useState<Organization>({ departments: [], positions: [], agents: [], assignments: [], threads: [] });
  const [agentName, setAgentName] = useState("Orbit Dev Agent");
  const [tags, setTags] = useState<string[]>(["orbit_dev_agent"]);
  const [tagInput, setTagInput] = useState("");
  const [engine, setEngine] = useState("");
  const [filter, setFilter] = useState("");
  const [departmentName, setDepartmentName] = useState("");
  const [positionName, setPositionName] = useState("");
  const [departmentID, setDepartmentID] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);

  const refresh = useCallback(async () => {
    try {
      const snapshot = await call<Organization>("/api/organization");
      setData(snapshot);
      setDepartmentID((value) => value || snapshot.departments?.[0]?.id || "");
      setError("");
    } catch (reason) { setError(reason instanceof Error ? reason.message : "加载失败"); }
  }, []);
  useEffect(() => { void refresh(); }, [refresh]);

  const visibleAgents = useMemo(() => {
    const query = filter.trim().toLowerCase();
    if (!query) return data.agents;
    return data.agents.filter((agent) => `${agent.name} ${(agent.tags || []).join(" ")} ${agent.engine}`.toLowerCase().includes(query));
  }, [data.agents, filter]);

  function addTag(raw: string) {
    const tag = raw.trim().toLowerCase().replace(/\s+/g, "_");
    if (tag && !tags.includes(tag)) setTags([...tags, tag]);
    setTagInput("");
  }

  async function createAgent() {
    if (!agentName.trim()) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const agent = await call<Agent>("/api/agent-profiles", { method:"POST", body:JSON.stringify({name:agentName.trim(), tags, engine:engine||undefined, fallback_engines:engine==="codex"?["claude-code"]:engine==="claude-code"?["codex"]:[], success_rate:1}) });
      setNotice(`${agent.name} 已创建；Orbit 将根据 Tag 发现和路由它。`);
      setAgentName(""); setTags([]); await refresh();
    } catch (reason) { setError(reason instanceof Error ? reason.message : "创建失败"); }
    finally { setBusy(false); }
  }

  async function completeDevelopmentTeam() {
    setBusy(true); setError(""); setNotice("");
    try {
      const existing=new Set(data.agents.flatMap(agent=>agent.tags||[]));
      let created=0;
      for(const [tag,name] of TEAM_PRESET){
        if(existing.has(tag))continue;
        if(tag==="orbit_dev_agent") await call("/api/agents/orbit-dev",{method:"POST"});
        else await call("/api/agent-profiles",{method:"POST",body:JSON.stringify({name,tags:[tag],success_rate:1})});
        created++;
      }
      setNotice(created?`已补齐 ${created} 个岗位 Agent。需求现在可以按 Tag 自动组队。`:"标准研发团队已经完整，无需重复创建。");
      await refresh();
    } catch(reason){setError(reason instanceof Error?reason.message:"研发团队创建失败");}
    finally{setBusy(false);}
  }

  async function updateTags(agent: Agent, nextTags: string[]) {
    setBusy(true); setError("");
    try { await call(`/api/agent-profiles/${agent.id}`, {method:"PATCH", body:JSON.stringify({tags:nextTags})}); await refresh(); }
    catch (reason) { setError(reason instanceof Error ? reason.message : "Tag 更新失败"); }
    finally { setBusy(false); }
  }

  async function createGovernance(kind: "department"|"position") {
    setBusy(true); setError("");
    try {
      if (kind === "department") await call("/api/departments", {method:"POST",body:JSON.stringify({name:departmentName})});
      else await call("/api/positions", {method:"POST",body:JSON.stringify({department_id:departmentID,name:positionName,responsibilities:[],allowed_skills:[]})});
      setDepartmentName(""); setPositionName(""); await refresh();
    } catch (reason) { setError(reason instanceof Error ? reason.message : "创建失败"); }
    finally { setBusy(false); }
  }

  const agentOf = (id: string) => data.agents.find((agent) => agent.id === id);
  return <>
    <Topbar crumbs={[{ label:"团队" }]} title="Agent 团队" subtitle="先创建 Agent，再用角色 Tag 组建可被需求自动发现的产品、架构、开发、测试、审查和发布团队。" />
    {error && <div role="alert" className="mb-4 rounded-md bg-primary-tint p-3 text-[11px] text-primary">{error}</div>}
    {notice && <div role="status" className="mb-4 rounded-md bg-success/5 p-3 text-[11px] text-success">{notice}</div>}

    <div className="grid gap-4 xl:grid-cols-[390px_minmax(0,1fr)]">
      <div className="space-y-4">
        <Card pad="lg">
          <div className="flex items-center gap-2"><Bot size={17} className="text-primary"/><h2 className="m-0 text-h-3 font-extrabold">创建 Agent</h2></div>
          <p className="mb-4 mt-2 text-[10px] leading-5 text-muted-fg-3">只需要名称和至少一个角色 Tag。引擎会根据角色给出默认值，之后仍可调整。</p>
          <label className="block text-[10px] font-bold text-muted-fg-3">名称<input autoFocus value={agentName} onChange={(event)=>setAgentName(event.target.value)} placeholder="例如：Orbit 开发助手" className="mt-1.5 h-10 w-full rounded-md border border-line px-3 text-[12px] outline-none focus:border-primary"/></label>
          <div className="mt-4 text-[10px] font-bold text-muted-fg-3">选择角色</div>
          <div className="mt-2 grid gap-2 sm:grid-cols-2">{ROLE_TAGS.map(([tag,label,description]) => {
            const selected = tags.includes(tag);
            return <button key={tag} type="button" onClick={()=>setTags(selected?tags.filter((item)=>item!==tag):[...tags,tag])} className={`rounded-md border p-3 text-left transition ${selected?"border-primary bg-primary-tint":"border-line bg-white hover:bg-warm-alt"}`}><span className="flex items-center gap-1.5 text-[10px] font-extrabold">{selected?<Check size={11}/>:<Plus size={11}/>} {label}</span><span className="mt-1 block font-mono text-[8px] text-primary">{tag}</span><span className="mt-1 block text-[8px] leading-4 text-muted-fg-4">{description}</span></button>;
          })}</div>
          <label className="mt-4 block text-[10px] font-bold text-muted-fg-3">自定义 Tag<div className="mt-1.5 flex gap-2"><input value={tagInput} onChange={(event)=>setTagInput(event.target.value)} onKeyDown={(event)=>{if(event.key==="Enter"){event.preventDefault();addTag(tagInput)}}} placeholder="例如：backend 或 crm" className="h-9 min-w-0 flex-1 rounded-md border border-line px-3 font-mono text-[10px] outline-none focus:border-primary"/><Button size="sm" onClick={()=>addTag(tagInput)} disabled={!tagInput.trim()}>添加</Button></div></label>
          <div className="mt-3 flex min-h-7 flex-wrap gap-1.5">{tags.map((tag)=><span key={tag} className="inline-flex items-center gap-1 rounded-pill bg-ink px-2.5 py-1 font-mono text-[9px] text-white">{tag}<button aria-label={`移除 ${tag}`} onClick={()=>setTags(tags.filter((item)=>item!==tag))} className="border-0 bg-transparent p-0 text-white"><X size={10}/></button></span>)}</div>
          <details className="mt-3 rounded-md border border-line bg-warm-alt p-3"><summary className="cursor-pointer text-[9px] font-bold">高级：选择底层 Runtime</summary><label className="mt-3 block text-[9px] text-muted-fg-3">首选 Runtime<select value={engine} onChange={(event)=>setEngine(event.target.value)} className="mt-1 h-9 w-full rounded-md border border-line bg-white px-3 text-[10px]"><option value="">根据角色自动选择</option><option value="codex">Codex</option><option value="claude-code">Claude Code</option><option value="deepseek-harness">DeepSeek Harness</option></select></label><p className="mb-0 mt-2 text-[8px] leading-4 text-muted-fg-4">研发 Agent 默认 Codex，并可在执行前降级到 Claude Code；运行开始后不会静默切换。</p></details>
          <Button variant="primary" fullWidth disabled={busy || !agentName.trim() || tags.length===0} onClick={createAgent} className="mt-4"><Bot size={13}/>创建 Agent</Button>
        </Card>

        <details className="rounded-lg border border-line bg-white p-4">
          <summary className="cursor-pointer text-[11px] font-extrabold"><Building2 size={13} className="mr-2 inline"/>可选：组织治理</summary>
          <p className="text-[9px] leading-5 text-muted-fg-4">需要预算、SLA、汇报关系或岗位权限时再配置，不影响 Agent 创建。</p>
          <div className="flex gap-2"><input value={departmentName} onChange={(event)=>setDepartmentName(event.target.value)} placeholder="部门名称" className="h-9 min-w-0 flex-1 rounded-md border border-line px-3 text-[10px]"/><Button size="sm" disabled={!departmentName.trim()||busy} onClick={()=>createGovernance("department")}>创建部门</Button></div>
          <div className="mt-2 grid grid-cols-[1fr_1fr_auto] gap-2"><select value={departmentID} onChange={(event)=>setDepartmentID(event.target.value)} className="h-9 rounded-md border border-line bg-white px-2 text-[10px]"><option value="">选择部门</option>{data.departments.map((department)=><option key={department.id} value={department.id}>{department.name}</option>)}</select><input value={positionName} onChange={(event)=>setPositionName(event.target.value)} placeholder="岗位名称" className="h-9 min-w-0 rounded-md border border-line px-3 text-[10px]"/><Button size="sm" disabled={!departmentID||!positionName.trim()||busy} onClick={()=>createGovernance("position")}>创建岗位</Button></div>
        </details>
      </div>

      <div className="space-y-4">
        <Card pad="lg">
          <div className="flex flex-wrap items-center gap-3"><div className="min-w-0 flex-1"><h2 className="m-0 text-h-3 font-extrabold">Agent 名录</h2><p className="mb-0 mt-1 text-[9px] text-muted-fg-4">{data.agents.length} 个 Agent · Tag 用于发现，权限由 Policy 与 Skill 授权决定</p></div><Button size="sm" disabled={busy} onClick={completeDevelopmentTeam}>{busy?<LoaderCircle size={12} className="animate-spin"/>:<WandSparkles size={12}/>}补齐标准研发团队</Button><label className="relative"><Search size={12} className="absolute left-3 top-2.5 text-muted-fg-4"/><input value={filter} onChange={(event)=>setFilter(event.target.value)} placeholder="搜索名称或 Tag" className="h-8 w-48 rounded-md border border-line pl-8 pr-3 text-[10px] outline-none focus:border-primary"/></label></div>
          {visibleAgents.length===0?<div className="py-20 text-center text-[11px] text-muted-fg-4">还没有匹配的 Agent。左侧只需两步即可创建。</div>:<div className="mt-5 grid gap-3 md:grid-cols-2">{visibleAgents.map((agent)=><AgentCard key={agent.id} agent={agent} positions={data.positions} busy={busy} onUpdateTags={(next)=>updateTags(agent,next)} onUpdateRuntime={async(primary,fallback)=>{setBusy(true);setError("");try{await call(`/api/agent-profiles/${agent.id}`,{method:"PATCH",body:JSON.stringify({engine:primary,fallback_engines:fallback?[fallback]:[]})});await refresh()}catch(reason){setError(reason instanceof Error?reason.message:"Runtime 更新失败")}finally{setBusy(false)}}}/>)}</div>}
        </Card>

        <Card pad="lg">
          <div className="flex items-center gap-2"><MessageSquare size={15} className="text-primary"/><h2 className="m-0 text-h-3 font-extrabold">协作动态</h2></div>
          {data.assignments.length===0&&data.threads.length===0?<div className="py-10 text-center text-[10px] text-muted-fg-4">Agent 接受、委派或交付任务后，结构化事件会显示在这里。</div>:<div className="mt-4 space-y-2">{data.assignments.map((assignment)=><div key={assignment.id} className="rounded-md border border-line-soft p-3"><div className="flex justify-between text-[10px]"><b>{agentOf(assignment.agent_id)?.name||assignment.agent_id}</b><span>{assignment.state} · depth {assignment.depth}</span></div><div className="mt-1 text-[10px] text-muted-fg-4">{assignment.context?.objective}</div></div>)}{data.threads.flatMap((thread)=>thread.messages.map((message)=><div key={message.id} className="rounded-md bg-warm-alt p-3"><div className="text-[9px] font-bold uppercase text-primary">{message.type} · {agentOf(message.sender_agent_id)?.name||message.sender_agent_id}</div><div className="mt-1 text-[11px]">{message.content}</div></div>))}</div>}
        </Card>
      </div>
    </div>
  </>;
}

function AgentCard({agent,positions,busy,onUpdateTags,onUpdateRuntime}:{agent:Agent;positions:Position[];busy:boolean;onUpdateTags:(tags:string[])=>void;onUpdateRuntime:(primary:string,fallback:string)=>void}) {
  const [draft,setDraft]=useState("");
  const position=positions.find((item)=>item.id===agent.position_id);
  return <article className="rounded-lg border border-line-soft bg-warm-alt p-4"><div className="flex items-start gap-3"><span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md bg-white text-primary shadow-card"><Bot size={16}/></span><div className="min-w-0 flex-1"><h3 className="m-0 truncate text-[12px] font-extrabold">{agent.name}</h3><div className="mt-1 text-[9px] text-muted-fg-4">{agent.engine}{agent.fallback_engines?.length?` → ${agent.fallback_engines.join(" → ")}`:""} · {position?.name||"未绑定岗位"}</div></div><span className="h-2 w-2 rounded-full bg-success"/></div><div className="mt-3 flex flex-wrap gap-1.5">{(agent.tags||[]).map((tag)=><button key={tag} title="点击移除" disabled={busy} onClick={()=>onUpdateTags((agent.tags||[]).filter((item)=>item!==tag))} className="rounded-pill border-0 bg-white px-2 py-1 font-mono text-[8px] text-primary">{tag} ×</button>)}{!(agent.tags||[]).length&&<span className="text-[9px] text-muted-fg-4">尚未设置 Tag</span>}</div><div className="mt-3 flex gap-2"><input value={draft} onChange={(event)=>setDraft(event.target.value)} onKeyDown={(event)=>{if(event.key==="Enter"&&draft.trim()){event.preventDefault();onUpdateTags([...(agent.tags||[]),draft.trim()]);setDraft("")}}} placeholder="添加 Tag" className="h-7 min-w-0 flex-1 rounded border border-line bg-white px-2 font-mono text-[9px]"/><button aria-label="添加 Tag" disabled={busy||!draft.trim()} onClick={()=>{onUpdateTags([...(agent.tags||[]),draft.trim()]);setDraft("")}} className="border-0 bg-transparent text-primary"><Tags size={13}/></button></div><details className="mt-3 border-t border-line pt-3"><summary className="cursor-pointer text-[8px] font-bold text-muted-fg-4">Runtime 路由</summary><div className="mt-2 grid grid-cols-2 gap-2"><select aria-label={`${agent.name} 首选 Runtime`} value={agent.engine} disabled={busy} onChange={(event)=>onUpdateRuntime(event.target.value,agent.fallback_engines?.[0]||"")} className="h-8 rounded border border-line bg-white px-2 text-[8px]"><option value="codex">Codex</option><option value="claude-code">Claude Code</option><option value="deepseek-harness">DSH</option></select><select aria-label={`${agent.name} 备用 Runtime`} value={agent.fallback_engines?.[0]||""} disabled={busy} onChange={(event)=>onUpdateRuntime(agent.engine,event.target.value)} className="h-8 rounded border border-line bg-white px-2 text-[8px]"><option value="">无备用</option>{agent.engine!=="codex"&&<option value="codex">Codex</option>}{agent.engine!=="claude-code"&&<option value="claude-code">Claude Code</option>}{agent.engine!=="deepseek-harness"&&<option value="deepseek-harness">DSH</option>}</select></div></details></article>;
}
