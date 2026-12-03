"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Building2, CheckCircle2, CircleAlert, Code2, KeyRound, LoaderCircle, LockKeyhole,
  RefreshCw, RotateCcw, Save, Server, ShieldCheck, Trash2,
} from "lucide-react";
import { Topbar } from "@/components/ui/topbar";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import type { CredentialMetadata, Tenant } from "@/lib/api";

const API = process.env.NEXT_PUBLIC_ORBIT_API_URL || "http://localhost:8080";
const PROVIDER = "qwen";

export default function ModelsPage() {
  const [tenants, setTenants] = useState<Tenant[]>([]);
  const [tenantID, setTenantID] = useState("tenant_demo");
  const [credentials, setCredentials] = useState<CredentialMetadata[]>([]);
  const [apiKey, setAPIKey] = useState("");
  const [baseURL, setBaseURL] = useState("");
  const [model, setModel] = useState("");
  const [label, setLabel] = useState("");
  const [busy, setBusy] = useState<"load" | "save" | "delete" | "">("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [removeOpen, setRemoveOpen] = useState(false);
  const [removeText, setRemoveText] = useState("");
  const [testing, setTesting] = useState(false);
  const [codex, setCodex] = useState<{runtime:{state:string;model?:string;last_error?:string;workspace_root?:string;execution_host?:string;auth_mode?:string};dev_agent_id?:string;credential_configured:boolean;local_runner?:boolean}|null>(null);
  const [creatingDevAgent, setCreatingDevAgent] = useState(false);
  const [devObjective, setDevObjective] = useState("改进 Orbit 工作中心：让研发任务可以由 Codex 执行，并产出可审查的代码补丁和测试结果。");
  const [startingDevTask, setStartingDevTask] = useState(false);

  const current = useMemo(() => credentials.find((item) => item.provider === PROVIDER), [credentials]);

  const loadTenants = useCallback(async () => {
    const response = await fetch(`${API}/api/tenants`, { cache: "no-store", credentials: "include" });
    const body = await response.json();
    if (!response.ok) throw new Error(body.error || `租户加载失败 ${response.status}`);
    const next = (body.tenants ?? []) as Tenant[];
    setTenants(next);
    if (next.length && !next.some((tenant) => tenant.id === tenantID)) setTenantID(next[0].id);
  }, [tenantID]);

  const loadCredentials = useCallback(async () => {
    if (!tenantID) return;
    const response = await fetch(`${API}/api/credentials`, {
	  cache: "no-store", credentials: "include",
    });
    const body = await response.json();
    if (!response.ok) throw new Error(body.error || `凭证加载失败 ${response.status}`);
    const next = (body.credentials ?? []) as CredentialMetadata[];
    setCredentials(next);
    const configured = next.find((item) => item.provider === PROVIDER);
    setBaseURL(configured?.base_url ?? "");
    setModel(configured?.model ?? "");
    setLabel(configured?.label ?? "Qwen Production");
    setAPIKey("");
  }, [tenantID]);

  const refresh = useCallback(async () => {
    setBusy("load");
    try {
      await loadTenants();
      await loadCredentials();
      const codexResponse = await fetch(`${API}/api/codex/status`, { cache:"no-store", credentials:"include" });
      if (codexResponse.ok) setCodex(await codexResponse.json());
      setError("");
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "凭证中心连接失败");
    } finally {
      setBusy("");
    }
  }, [loadCredentials, loadTenants]);

  async function createDevAgent() {
    setCreatingDevAgent(true); setError(""); setNotice("");
    try {
      const response = await fetch(`${API}/api/agents/orbit-dev`, {method:"POST", credentials:"include"});
      const body = await response.json();
      if (!response.ok) throw new Error(body.error || "Orbit Dev Agent 创建失败");
      setNotice(`Orbit Dev Agent 已就绪 · ${body.id}`);
      const status = await fetch(`${API}/api/codex/status`, {cache:"no-store",credentials:"include"});
      if (status.ok) setCodex(await status.json());
    } catch (reason) { setError(reason instanceof Error ? reason.message : "Orbit Dev Agent 创建失败"); }
    finally { setCreatingDevAgent(false); }
  }

  async function startDevTask() {
    setStartingDevTask(true); setError(""); setNotice("");
    try {
      const response = await fetch(`${API}/api/agents/orbit-dev/tasks`, {method:"POST",credentials:"include",headers:{"Content-Type":"application/json"},body:JSON.stringify({objective:devObjective})});
      const body = await response.json();
      if (!response.ok) throw new Error(body.error || "研发任务创建失败");
      setNotice(`研发任务已交给 Orbit Dev Agent · Run ${body.run.id}`);
      window.location.href = "/works";
    } catch (reason) { setError(reason instanceof Error ? reason.message : "研发任务创建失败"); }
    finally { setStartingDevTask(false); }
  }

  useEffect(() => { void refresh(); }, [refresh]);

  async function saveCredential() {
    if (!baseURL.trim() || !model.trim() || (!current && !apiKey.trim())) return;
    setBusy("save"); setError(""); setNotice("");
    try {
      const response = await fetch(`${API}/api/credentials/${PROVIDER}`, {
        method: "PUT",
		credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ api_key: apiKey.trim(), base_url: baseURL.trim(), model: model.trim(), label: label.trim() }),
      });
      const body = await response.json();
      if (!response.ok) throw new Error(body.error || `保存失败 ${response.status}`);
      setAPIKey("");
      setNotice("凭证已加密保存。该租户的旧 Runtime 已撤销，下次对话将使用新版本启动。");
      await loadCredentials();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "凭证保存失败");
    } finally {
      setBusy("");
    }
  }

  async function deleteCredential() {
    if (removeText !== "REMOVE") return;
    setBusy("delete"); setError(""); setNotice("");
    try {
      const response = await fetch(`${API}/api/credentials/${PROVIDER}`, {
		method: "DELETE", credentials: "include",
      });
      if (!response.ok) {
        const body = await response.json();
        throw new Error(body.error || `移除失败 ${response.status}`);
      }
      setRemoveOpen(false); setRemoveText("");
      setNotice("Qwen 凭证已移除，相关 Runtime 已停止。该租户在配置新 Key 前无法调用模型。");
      await loadCredentials();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "凭证移除失败");
    } finally {
      setBusy("");
    }
  }

  async function testCredential() {
    if (!current) return; setTesting(true); setError(""); setNotice("");
    try { const response=await fetch(`${API}/api/credentials/${PROVIDER}/test`,{method:"POST",credentials:"include"});const body=await response.json();if(!response.ok)throw new Error(body.error||"连接测试失败");setNotice(`模型连接成功 · ${body.model} · ${body.latency_ms} ms`); }
    catch(reason){setError(reason instanceof Error?reason.message:"连接测试失败")} finally{setTesting(false)}
  }

  return <>
    <Topbar crumbs={[{ label: "设置" }]} title="模型与凭证"
      subtitle="查看 Codex 本机认证状态，管理租户的模型端点与 API Key。" />

    {error && <div role="alert" className="mb-4 flex items-start gap-2 rounded-md border border-primary/20 bg-primary-tint p-3 text-[11px] text-primary"><CircleAlert size={15}/><span>{error}</span></div>}
    {notice && <div role="status" className="mb-4 flex items-start gap-2 rounded-md border border-success/20 bg-success/5 p-3 text-[11px] text-success"><CheckCircle2 size={15}/><span>{notice}</span></div>}

    <div className="mb-4 grid gap-4 lg:grid-cols-[1fr_2fr]">
      <Card pad="md">
        <div className="flex items-center gap-2"><Building2 size={15} className="text-primary"/><b className="text-[11px]">凭证所属租户</b></div>
        <div className="mt-3 rounded-md border border-line bg-warm-alt px-3 py-3 text-[11px] font-bold">{tenants.find((tenant)=>tenant.id===tenantID)?.name ?? "正在识别登录租户…"}</div>
        <p className="mb-0 mt-3 text-[9px] leading-5 text-muted-fg-4">相同 Provider 在不同租户下使用不同密文和版本。Session ID 不能用于读取其他租户的凭证。</p>
      </Card>

      <Card pad="md">
        <div className="grid gap-3 sm:grid-cols-4">
          {[
            [LockKeyhole, "AES-256-GCM", "认证加密"],
            [KeyRound, "只写 API", "明文不回显"],
            [Building2, "Tenant Scope", "租户硬隔离"],
            [RotateCcw, "自动撤销", "轮换即停旧进程"],
          ].map(([Icon, title, detail]) => <div key={String(title)} className="rounded-md bg-warm-alt p-3">
            <Icon size={14} className="text-success"/><div className="mt-2 text-[10px] font-extrabold">{String(title)}</div><div className="mt-1 text-[8px] text-muted-fg-4">{String(detail)}</div>
          </div>)}
        </div>
      </Card>
    </div>

    <Card pad="md" className="mb-4">
      <div className="flex flex-wrap items-center gap-4">
        <span className="flex h-10 w-10 items-center justify-center rounded-md bg-ink text-white"><Code2 size={18}/></span>
        <div className="min-w-0 flex-1"><h2 className="m-0 text-[13px] font-extrabold">本机 Codex Runner</h2><p className="m-0 mt-1 text-[9px] text-muted-fg-4">所有 orbit_dev_agent 均在这台 Mac 执行 · 复用本机 ChatGPT 登录 · 隔离 Git Worktree</p></div>
        <span className={`rounded-pill px-2.5 py-1 text-[9px] font-bold ${codex?.runtime.state === "ready" ? "bg-success/10 text-success" : "bg-warm text-muted-fg-4"}`}>{codex?.runtime.state ?? "未接入"}</span>
        <Button variant="primary" disabled={creatingDevAgent || codex?.runtime.state !== "ready" || !codex?.credential_configured || Boolean(codex?.dev_agent_id)} onClick={createDevAgent}>
          {creatingDevAgent ? <LoaderCircle size={13} className="animate-spin"/> : <Code2 size={13}/>}{codex?.dev_agent_id ? "Dev Agent 已创建" : "创建 Orbit Dev Agent"}
        </Button>
      </div>
      {codex?.runtime.last_error && <div className="mt-3 rounded bg-primary-tint p-2 text-[9px] text-primary">{codex.runtime.last_error}</div>}
      {codex?.local_runner && <div className="mt-3 grid gap-2 rounded-md bg-success/5 p-3 text-[9px] text-success sm:grid-cols-3"><span>执行位置：本机 Mac</span><span>认证：Codex 本机登录态</span><span className="truncate" title={codex.runtime.workspace_root}>仓库：{codex.runtime.workspace_root}</span></div>}
      {codex && !codex.credential_configured && !codex.local_runner && <div className="mt-3 rounded bg-primary-tint p-3 text-[9px] text-primary">Codex Runner 未使用本机登录态。请先在 Mac 终端运行 <code>codex login</code>，再启动 <code>make run-codex</code>。</div>}
      {codex?.dev_agent_id && <div className="mt-4 grid gap-3 md:grid-cols-[1fr_auto]"><textarea aria-label="研发任务目标" rows={2} value={devObjective} onChange={(event)=>setDevObjective(event.target.value)} className="w-full rounded-md border border-line p-3 text-[11px] leading-5 outline-none focus:border-primary"/><Button variant="dark" disabled={startingDevTask || !devObjective.trim()} onClick={startDevTask}>{startingDevTask?<LoaderCircle size={13} className="animate-spin"/>:<Code2 size={13}/>}交给 Dev Agent</Button></div>}
    </Card>

    <Card pad="none" className="overflow-hidden">
      <header className="flex flex-wrap items-center justify-between gap-3 border-b border-line px-5 py-4">
        <div className="flex items-center gap-3">
          <div className="flex h-9 w-9 items-center justify-center rounded-md bg-ink text-white"><Server size={17}/></div>
          <div><h2 className="m-0 text-[14px] font-extrabold">Qwen OpenAI-compatible</h2><div className="mt-1 text-[9px] text-muted-fg-4">Provider route: <span className="font-mono">qwen</span></div></div>
        </div>
        <div className="flex items-center gap-2">
          <span className={`rounded-pill px-2.5 py-1 text-[9px] font-bold ${current ? "bg-success/10 text-success" : "bg-warm text-muted-fg-4"}`}>{current ? `已配置 · v${current.version}` : "未配置"}</span>
          <button aria-label="刷新凭证状态" title="刷新凭证状态" onClick={() => void refresh()} className="border-0 bg-transparent p-1 text-muted-fg-4"><RefreshCw size={13} className={busy === "load" ? "animate-spin" : ""}/></button>
        </div>
      </header>

      <div className="grid gap-6 p-5 xl:grid-cols-[1.45fr_1fr]">
        <div className="grid gap-4 sm:grid-cols-2">
          <label className="sm:col-span-2"><span className="text-[10px] font-extrabold">API Key</span>
            <input aria-label="Qwen API Key" type="password" autoComplete="new-password" spellCheck={false} value={apiKey} onChange={(event) => setAPIKey(event.target.value)}
              placeholder={current ? `${current.key_hint} · 留空表示保留当前 Key` : "粘贴新的 API Key"}
              className="mt-2 h-10 w-full rounded-sm border border-line px-3 font-mono text-[11px] outline-none focus:border-primary"/>
            <span className="mt-1.5 block text-[8px] text-muted-fg-4">保存后立即清空输入框；后端只返回尾号提示，不提供读取明文的接口。</span>
          </label>
          <label><span className="text-[10px] font-extrabold">显示名称</span>
            <input aria-label="凭证显示名称" value={label} onChange={(event) => setLabel(event.target.value)} placeholder="Qwen Production"
              className="mt-2 h-10 w-full rounded-sm border border-line px-3 text-[11px] outline-none focus:border-primary"/>
          </label>
          <label><span className="text-[10px] font-extrabold">模型 ID</span>
            <input aria-label="模型 ID" value={model} onChange={(event) => setModel(event.target.value)} placeholder="qwen3.8-max"
              className="mt-2 h-10 w-full rounded-sm border border-line px-3 font-mono text-[11px] outline-none focus:border-primary"/>
          </label>
          <label className="sm:col-span-2"><span className="text-[10px] font-extrabold">OpenAI 兼容 Base URL</span>
            <input aria-label="OpenAI 兼容 Base URL" value={baseURL} onChange={(event) => setBaseURL(event.target.value)} placeholder="https://example.com/compatible-mode/v1"
              className="mt-2 h-10 w-full rounded-sm border border-line px-3 font-mono text-[10px] outline-none focus:border-primary"/>
          </label>
          <div className="sm:col-span-2 flex flex-wrap items-center justify-between gap-3 border-t border-line pt-4">
            <div className="text-[8px] leading-4 text-muted-fg-4">保存会停止该租户现有 DSH 进程。DSH Developer Preview 暂不保证旧 Session 跨进程透明恢复，建议轮换后新建 Session。</div>
            {current && <Button onClick={testCredential} disabled={testing}>{testing ? <LoaderCircle size={13} className="animate-spin"/> : <RefreshCw size={13}/>}测试连接</Button>}
            <Button variant="primary" onClick={saveCredential}
              disabled={busy === "save" || !baseURL.trim() || !model.trim() || (!current && !apiKey.trim())}>
              {busy === "save" ? <LoaderCircle size={13} className="animate-spin"/> : <Save size={13}/>}保存并应用
            </Button>
          </div>
        </div>

        <aside className="rounded-md border border-line bg-warm-alt p-4">
          <div className="flex items-center gap-2"><ShieldCheck size={15} className="text-success"/><b className="text-[11px]">当前密钥状态</b></div>
          {current ? <dl className="mt-4 grid grid-cols-[82px_1fr] gap-x-3 gap-y-3 text-[9px]">
            <dt className="text-muted-fg-4">Key</dt><dd className="m-0 font-mono font-bold">{current.key_hint}</dd>
            <dt className="text-muted-fg-4">Model</dt><dd className="m-0 break-all font-mono">{current.model}</dd>
            <dt className="text-muted-fg-4">Endpoint</dt><dd className="m-0 break-all font-mono leading-4">{current.base_url}</dd>
            <dt className="text-muted-fg-4">Version</dt><dd className="m-0">{current.version}</dd>
            <dt className="text-muted-fg-4">Updated</dt><dd className="m-0">{new Date(current.updated_at).toLocaleString("zh-CN")}</dd>
          </dl> : <div className="mt-4 rounded-md border border-dashed border-line bg-white p-5 text-center text-[9px] leading-5 text-muted-fg-4"><KeyRound size={20} className="mx-auto mb-2"/>当前租户尚未配置 Qwen。填写左侧字段后保存。</div>}

          {current && <div className="mt-5 border-t border-line pt-4">
            {!removeOpen ? <button onClick={() => setRemoveOpen(true)} className="flex items-center gap-1.5 border-0 bg-transparent p-0 text-[9px] font-bold text-primary"><Trash2 size={12}/>移除该租户的 Qwen 凭证</button> : <div className="rounded-md border border-primary/20 bg-primary-tint p-3">
              <b className="text-[10px] text-primary">确认移除</b><p className="text-[8px] leading-4 text-primary">输入 REMOVE。此操作会停止该租户的模型 Runtime。</p>
              <input aria-label="输入 REMOVE 确认移除" value={removeText} onChange={(event) => setRemoveText(event.target.value)}
                className="h-8 w-full rounded-sm border border-primary/20 bg-white px-2 font-mono text-[10px] outline-none"/>
              <div className="mt-2 flex justify-end gap-2"><Button size="sm" onClick={() => { setRemoveOpen(false); setRemoveText(""); }}>取消</Button><Button size="sm" variant="dark" onClick={deleteCredential} disabled={busy === "delete" || removeText !== "REMOVE"}>{busy === "delete" ? <LoaderCircle size={12} className="animate-spin"/> : <Trash2 size={12}/>}确认移除</Button></div>
            </div>}
          </div>}
        </aside>
      </div>
    </Card>
  </>;
}
