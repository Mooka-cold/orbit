"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import {
  ArrowUp, Bot, Box, Building2, CheckCircle2, CircleDot, Code2, Cpu, LoaderCircle,
  MessageSquare, Plus, RefreshCw, ShieldCheck, TriangleAlert,
} from "lucide-react";
import { Topbar } from "@/components/ui/topbar";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import type { RuntimeAdapterDescriptor, RuntimeEvent, RuntimeSession, RuntimeStatus, Tenant } from "@/lib/api";

const API = process.env.NEXT_PUBLIC_ORBIT_API_URL || "http://localhost:8080";
const DEFAULT_WORKSPACE = "workspace_default";

const runtimeLabel: Record<RuntimeStatus["state"], string> = {
  unconfigured: "等待配置", stopped: "按需启动", starting: "启动中", ready: "运行正常", degraded: "运行异常",
};

const sessionLabel: Record<RuntimeSession["state"], string> = {
  created: "尚未对话", starting: "Runtime 启动中", running: "思考中", idle: "可继续", failed: "执行失败", runtime_unavailable: "Runtime 未就绪",
};

export default function RuntimePage() {
  const [tenants, setTenants] = useState<Tenant[]>([]);
  const [tenantID, setTenantID] = useState("tenant_demo");
  const [sessions, setSessions] = useState<RuntimeSession[]>([]);
  const [selectedID, setSelectedID] = useState("");
  const [runtime, setRuntime] = useState<RuntimeStatus | null>(null);
  const [runtimeAdapters, setRuntimeAdapters] = useState<RuntimeAdapterDescriptor[]>([]);
  const [prompt, setPrompt] = useState("请介绍你当前的运行时能力和安全边界，并给出一个三步工作计划。");
  const [sessionTitle, setSessionTitle] = useState("小微企业运营助手");
  const [busy, setBusy] = useState<"tenant" | "session" | "prompt" | "">("");
  const [error, setError] = useState("");

  const selected = useMemo(() => sessions.find((session) => session.id === selectedID) ?? sessions[0], [sessions, selectedID]);

  const refreshTenants = useCallback(async () => {
    const response = await fetch(`${API}/api/tenants`, { cache: "no-store", credentials: "include" });
    const body = await response.json();
    if (!response.ok) throw new Error(body.error || `租户加载失败 ${response.status}`);
    const next = (body.tenants ?? []) as Tenant[];
    setTenants(next);
    if (next.length && !next.some((tenant) => tenant.id === tenantID)) setTenantID(next[0].id);
  }, [tenantID]);

  const refreshTenantData = useCallback(async () => {
    if (!tenantID) return;
    const sessionsResponse = await fetch(`${API}/api/sessions`, { cache: "no-store", credentials: "include" });
    const sessionsBody = await sessionsResponse.json();
    if (!sessionsResponse.ok) throw new Error(sessionsBody.error || `Session 加载失败 ${sessionsResponse.status}`);
    const nextSessions = (sessionsBody.sessions ?? []) as RuntimeSession[];
    const activeSession = nextSessions.find((session) => session.id === selectedID) ?? nextSessions[0];
    const workspaceID = activeSession?.workspace_id || DEFAULT_WORKSPACE;
    const [runtimeResponse, adaptersResponse] = await Promise.all([
      fetch(`${API}/api/runtime/status?workspace_id=${encodeURIComponent(workspaceID)}`, { cache: "no-store", credentials: "include" }),
      fetch(`${API}/api/runtimes?workspace_id=${encodeURIComponent(workspaceID)}`, { cache: "no-store", credentials: "include" }),
    ]);
    const [runtimeBody, adaptersBody] = await Promise.all([runtimeResponse.json(), adaptersResponse.json()]);
    if (!runtimeResponse.ok) throw new Error(runtimeBody.error || `Runtime 加载失败 ${runtimeResponse.status}`);
    if (!adaptersResponse.ok) throw new Error(adaptersBody.error || `Runtime Adapter 加载失败 ${adaptersResponse.status}`);
    setSessions(nextSessions);
    setRuntime(runtimeBody as RuntimeStatus);
    setRuntimeAdapters((adaptersBody.runtimes ?? []) as RuntimeAdapterDescriptor[]);
  }, [selectedID, tenantID]);

  const refresh = useCallback(async () => {
    try {
      await refreshTenants();
      await refreshTenantData();
      setError("");
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "连接 Orbit Runtime 失败");
    }
  }, [refreshTenantData, refreshTenants]);

  useEffect(() => { void refresh(); }, [refresh]);
  useEffect(() => {
    const timer = window.setInterval(() => { if (!busy) void refreshTenantData(); }, 2500);
    return () => window.clearInterval(timer);
  }, [busy, refreshTenantData]);

  async function createSession() {
    if (!sessionTitle.trim()) return;
    setError("");
    setBusy("session");
    try {
      const response = await fetch(`${API}/api/sessions`, {
        method: "POST",
		credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ title: sessionTitle.trim(), workspace_id: DEFAULT_WORKSPACE, agent_id: "agent_ops" }),
      });
      const body = await response.json();
      if (!response.ok) throw new Error(body.error || "创建 Session 失败");
      setSelectedID((body as RuntimeSession).id);
      await refreshTenantData();
    } catch (reason) { setError(reason instanceof Error ? reason.message : "创建 Session 失败"); }
    finally { setBusy(""); }
  }

  async function sendPrompt() {
    if (!selected || !prompt.trim()) return;
    setBusy("prompt"); setError("");
    try {
      const response = await fetch(`${API}/api/sessions/${selected.id}/messages`, {
        method: "POST",
		credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ content: prompt }),
      });
      const body = await response.json();
      if (!response.ok) throw new Error(body.error || `发送失败 ${response.status}`);
      setPrompt("");
      await refreshTenantData();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "发送失败");
      await refreshTenantData();
    } finally { setBusy(""); }
  }

  return <>
    <Topbar crumbs={[{ label: "设置" }]} title="执行环境"
      subtitle="Orbit 负责组织、上下文、权限和审计；Codex、Claude Code、DSH 等 Runtime 负责执行。" />

    {error && <div className="mb-4 flex items-start gap-2 rounded-md border border-primary/20 bg-primary-tint p-3 text-[11px] text-primary"><TriangleAlert size={15}/><span>{error}</span></div>}

    <div className="mb-4 grid gap-3 md:grid-cols-3">
      {runtimeAdapters.map((adapter)=><Card key={adapter.id} pad="md"><div className="flex items-center gap-2"><Code2 size={15} className="text-primary"/><b className="min-w-0 flex-1 truncate text-[11px]">{adapter.display_name}</b><span className={`h-2 w-2 rounded-full ${adapter.state==="ready"||adapter.state==="on_demand"?"bg-success":adapter.state==="degraded"?"bg-primary":"bg-muted-fg-6"}`}/></div><div className="mt-3 text-[13px] font-extrabold">{adapter.state==="ready"?"运行正常":adapter.state==="on_demand"?"按需启动":adapter.state==="degraded"?"运行异常":"尚未接入"}</div><div className="mt-1 font-mono text-[8px] text-muted-fg-4">{adapter.id} · {adapter.model||adapter.version||"未配置模型"}</div><div className="mt-3 flex flex-wrap gap-1">{adapter.capabilities.coding&&<span className="rounded-pill bg-primary-tint px-2 py-1 text-[8px] text-primary">代码</span>}{adapter.capabilities.planning&&<span className="rounded-pill bg-warm px-2 py-1 text-[8px]">规划</span>}{adapter.capabilities.tool_use&&<span className="rounded-pill bg-warm px-2 py-1 text-[8px]">工具</span>}{adapter.capabilities.resume&&<span className="rounded-pill bg-warm px-2 py-1 text-[8px]">恢复</span>}</div>{adapter.last_error&&<p className="mb-0 mt-2 break-words text-[8px] leading-4 text-muted-fg-4">{adapter.last_error}</p>}</Card>)}
    </div>

    <div className="mb-4 grid gap-4 xl:grid-cols-[1fr_1fr_1.2fr]">
      <Card pad="md">
        <div className="flex items-center gap-2"><Building2 size={15} className="text-primary"/><b className="text-[11px]">当前租户</b></div>
        <div className="mt-3 rounded-md border border-line bg-warm-alt px-3 py-3 text-[11px] font-bold">{tenants.find((tenant)=>tenant.id===tenantID)?.name ?? "正在识别登录租户…"}</div>
        <p className="mb-0 mt-2 text-[9px] leading-4 text-muted-fg-4">租户由登录会话确定，前端无法切换或伪造。</p>
      </Card>

      <Card pad="md">
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-2"><Cpu size={15} className="text-primary"/><b className="text-[11px]">Runtime 健康</b></div>
          <button aria-label="刷新 Runtime 状态" title="刷新 Runtime 状态" onClick={() => void refresh()} className="border-0 bg-transparent text-muted-fg-4"><RefreshCw size={13}/></button>
        </div>
        <div className="mt-3 flex items-center gap-3">
          <span className={`h-2.5 w-2.5 rounded-full ${runtime?.state === "ready" ? "bg-success" : runtime?.state === "degraded" ? "bg-primary" : "bg-muted-fg-6"}`}/>
          <div aria-live="polite"><div className="text-[14px] font-extrabold">{runtime ? runtimeLabel[runtime.state] : "检测中"}</div><div className="mt-0.5 font-mono text-[9px] text-muted-fg-4">{runtime?.workspace_id ?? DEFAULT_WORKSPACE} · {runtime?.pinned_dsh ?? "DSH 0.1.0-rc.8"}</div></div>
        </div>
        <div className="mt-3 grid grid-cols-2 gap-2 text-[9px] text-muted-fg-4">
          <span>模型 <b className="text-ink">{runtime?.model ?? "—"}</b></span><span>代次 <b className="text-ink">{runtime?.generation ?? 0}</b></span>
          <span>隔离 <b className="text-ink">独立进程</b></span><span>PID <b className="text-ink">{runtime?.pid ?? "按需"}</b></span>
        </div>
      </Card>

      <Card pad="md">
        <div className="flex items-center gap-2"><ShieldCheck size={15} className="text-success"/><b className="text-[11px]">默认安全基线</b></div>
        <div className="mt-3 grid grid-cols-2 gap-2 text-[10px]">
          {["租户进程隔离", "中心事件投影", "Shell 默认关闭", "密钥加密入库"].map((label) => <div key={label} className="flex items-center gap-1.5 rounded-sm bg-warm-alt px-2 py-2"><CheckCircle2 size={12} className="text-success"/>{label}</div>)}
        </div>
      </Card>
    </div>

    <div className="grid min-h-[620px] gap-4 xl:grid-cols-[300px_1fr]">
      <Card pad="md" className="h-fit">
        <div className="flex items-center justify-between"><h2 className="m-0 text-h-3 font-extrabold">DSH Sessions</h2><span className="rounded-pill bg-warm px-2 py-1 text-[9px] font-bold">{sessions.length}</span></div>
        <div className="mt-3 flex gap-2">
          <input aria-label="新 Session 名称" value={sessionTitle} onChange={(event) => setSessionTitle(event.target.value)}
            className="h-9 min-w-0 flex-1 rounded-sm border border-line px-3 text-[10px] outline-none focus:border-primary"/>
          <Button aria-label="创建 Session" title="创建 Session" size="sm" variant="primary" onClick={createSession} disabled={busy === "session" || !sessionTitle.trim()}><Plus size={12}/></Button>
        </div>
        <div className="mt-3 space-y-2">
          {sessions.length === 0 && <div className="rounded-md border border-dashed border-line p-8 text-center text-[10px] text-muted-fg-4"><Bot size={20} className="mx-auto mb-2"/>创建第一个 Session</div>}
          {sessions.map((session) => <button key={session.id} onClick={() => setSelectedID(session.id)}
            className={`w-full rounded-md border p-3 text-left transition ${selected?.id === session.id ? "border-primary bg-primary-tint" : "border-line bg-white hover:bg-warm-alt"}`}>
            <div className="flex items-center gap-2"><CircleDot size={12} className={session.state === "idle" ? "text-success" : "text-muted-fg-5"}/><b className="min-w-0 flex-1 truncate text-[11px]">{session.title}</b></div>
            <div className="mt-1.5 flex items-center justify-between text-[9px] text-muted-fg-4"><span>{sessionLabel[session.state]}</span><span>{session.events?.length || 0} events</span></div>
          </button>)}
        </div>
      </Card>

      <Card pad="none" className="flex min-h-[620px] flex-col overflow-hidden">
        {!selected ? <div className="flex flex-1 items-center justify-center text-center text-muted-fg-4"><div><Box size={30} className="mx-auto mb-3"/><b>选择或创建一个 Session</b><p className="text-[10px]">同一租户工作空间中的多个 Session 复用长期 DSH Runtime。</p></div></div> : <>
          <header className="flex items-center justify-between border-b border-line px-5 py-4">
            <div><h2 className="m-0 text-[14px] font-extrabold">{selected.title}</h2><div className="mt-1 font-mono text-[9px] text-muted-fg-4">{selected.id} · {selected.model} · generation {selected.runtime_generation || "—"}</div></div>
            <span className="rounded-pill bg-warm px-2.5 py-1 text-[9px] font-bold">{sessionLabel[selected.state]}</span>
          </header>
          <div className="flex-1 space-y-3 overflow-auto bg-warm-alt px-5 py-5">
            {conversation(selected.events).length === 0 && <div className="mx-auto max-w-md py-16 text-center"><MessageSquare size={26} className="mx-auto text-muted-fg-6"/><h3 className="mb-1 mt-3 text-[13px]">开始一次受治理的对话</h3><p className="text-[10px] leading-5 text-muted-fg-4">第一次发送消息时，Orbit 才会为当前租户工作空间启动 DSH。可恢复的 Session 事件投影会同步回中心存储。</p></div>}
            {conversation(selected.events).map((message) => <div key={message.key} className={`flex ${message.role === "user" ? "justify-end" : "justify-start"}`}><div className={`max-w-[78%] rounded-lg px-4 py-3 text-[11px] leading-6 ${message.role === "user" ? "bg-ink text-white" : "border border-line bg-white text-ink"}`}><div className="mb-1 text-[8px] font-extrabold uppercase tracking-wider opacity-50">{message.role === "user" ? "You" : "DSH Agent"}</div>{message.text}</div></div>)}
            {selected.error && <div className="rounded-md border border-primary/20 bg-primary-tint p-3 text-[10px] leading-5 text-primary"><b>Runtime 没有完成本轮</b><div className="mt-1 font-mono">{selected.error}</div></div>}
          </div>
          <div className="border-t border-line bg-white p-4">
            <div className="flex items-end gap-2 rounded-md border border-line bg-warm-alt p-2 focus-within:border-primary">
              <textarea aria-label="发送给 Agent 的目标" value={prompt} onChange={(event) => setPrompt(event.target.value)} rows={2} placeholder="给 Agent 一个目标…"
                onKeyDown={(event) => { if (event.key === "Enter" && !event.shiftKey) { event.preventDefault(); void sendPrompt(); } }}
                className="min-h-[48px] flex-1 resize-none border-0 bg-transparent p-2 text-[11px] leading-5 outline-none"/>
              <Button aria-label={busy === "prompt" ? "Agent 正在执行" : "发送目标"} title="发送目标" variant="primary" size="sm" onClick={sendPrompt} disabled={busy === "prompt" || !prompt.trim()}>{busy === "prompt" ? <LoaderCircle size={13} className="animate-spin"/> : <ArrowUp size={13}/>}</Button>
            </div>
            <div className="mt-2 text-[8px] text-muted-fg-5">Enter 发送 · Shift+Enter 换行 · Shell 与宿主凭证关闭；Resource、插件和协作只能经 Orbit Broker 访问</div>
          </div>
        </>}
      </Card>
    </div>
  </>;
}

function conversation(events: RuntimeEvent[] | null | undefined): Array<{ key: string; role: "user" | "assistant"; text: string }> {
  const messages: Array<{ key: string; role: "user" | "assistant"; text: string }> = [];
  for (const event of events || []) {
    const data = asRecord(event.data);
    if (event.type === "user/message") {
      const text = textBlocks(data?.content);
      if (text) messages.push({ key: `${event.seq}-user`, role: "user", text });
    }
    if (event.type === "assistant/message") {
      const message = asRecord(data?.message);
      const text = textBlocks(message?.content);
      if (text) messages.push({ key: `${event.seq}-assistant`, role: "assistant", text });
    }
  }
  return messages;
}

function asRecord(value: unknown): Record<string, unknown> | undefined {
  return typeof value === "object" && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

function textBlocks(value: unknown): string {
  if (!Array.isArray(value)) return "";
  return value.flatMap((block) => {
    const record = asRecord(block);
    return record?.type === "text" && typeof record.text === "string" ? [record.text] : [];
  }).join("");
}
