"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { Bot, Building2, KeyRound, LoaderCircle, ShieldCheck } from "lucide-react";

const API = process.env.NEXT_PUBLIC_ORBIT_API_URL || "http://localhost:8080";
type Tenant = { id: string; name: string };

export default function LoginPage() {
  const router = useRouter();
  const [loading, setLoading] = useState(true);
  const [needsSetup, setNeedsSetup] = useState(false);
  const [tenants, setTenants] = useState<Tenant[]>([]);
  const [tenantID, setTenantID] = useState("");
  const [email, setEmail] = useState("");
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    fetch(`${API}/api/auth/status`, { cache: "no-store", credentials: "include" })
      .then(async (r) => { const body = await r.json(); if (!r.ok) throw new Error(body.error); setNeedsSetup(Boolean(body.needs_setup)); const next = (body.tenants ?? []) as Tenant[]; setTenants(next); setTenantID(next[0]?.id ?? ""); })
      .catch((reason) => setError(reason instanceof Error ? reason.message : "无法连接 Orbit Runtime"))
      .finally(() => setLoading(false));
  }, []);

  async function submit(event: React.FormEvent) {
    event.preventDefault(); setBusy(true); setError("");
    try {
      const response = await fetch(`${API}/api/auth/${needsSetup ? "setup" : "login"}`, {
        method: "POST", credentials: "include", headers: { "Content-Type": "application/json" },
        body: JSON.stringify(needsSetup ? { tenant_id: tenantID, email, name, password } : { email, password }),
      });
      const body = await response.json(); if (!response.ok) throw new Error(body.error || "登录失败");
      router.push("/requirements"); router.refresh();
    } catch (reason) { setError(reason instanceof Error ? reason.message : "登录失败"); }
    finally { setBusy(false); }
  }

  return <main className="flex min-h-screen items-center justify-center bg-bg px-5 py-12">
    <div className="grid w-full max-w-[920px] overflow-hidden rounded-xl border border-line bg-surface shadow-xl md:grid-cols-[1.05fr_1fr]">
      <section className="bg-ink p-9 text-white md:p-12">
        <div className="flex h-11 w-11 items-center justify-center rounded-lg bg-coral"><Bot size={22}/></div>
        <h1 className="mb-0 mt-8 text-[30px] font-extrabold tracking-tight">Orbit Runtime</h1>
        <p className="mt-3 max-w-sm text-[13px] leading-6 text-white/65">一个账号固定归属一个租户。Agent、运行轨迹、记忆、任务、模型凭证与 DSH Session 都由服务端会话划定边界。</p>
        <div className="mt-9 space-y-3 text-[11px] text-white/75">
          <div className="flex items-center gap-2"><ShieldCheck size={14} className="text-success"/>HttpOnly 会话，不信任前端 tenant_id</div>
          <div className="flex items-center gap-2"><Building2 size={14} className="text-success"/>租户级查询与写入隔离</div>
          <div className="flex items-center gap-2"><KeyRound size={14} className="text-success"/>密码仅保存强哈希</div>
        </div>
      </section>
      <section className="p-9 md:p-12">
        <div className="text-[10px] font-extrabold uppercase tracking-[.18em] text-coral">{needsSetup ? "首次安装" : "租户登录"}</div>
        <h2 className="mb-1 mt-2 text-[22px] font-extrabold">{needsSetup ? "创建平台管理员" : "欢迎回来"}</h2>
        <p className="m-0 text-[11px] text-muted-fg-3">{needsSetup ? "不会生成默认密码；首位管理员完成安全初始化。" : "登录后只显示账号所属租户的数据。"}</p>
        {loading ? <div className="mt-10 flex items-center gap-2 text-[12px] text-muted-fg-3"><LoaderCircle size={15} className="animate-spin"/>检查安装状态…</div> :
        <form onSubmit={submit} className="mt-7 space-y-4">
          {needsSetup && <label className="block"><span className="text-[10px] font-bold">初始租户</span><select value={tenantID} onChange={(e)=>setTenantID(e.target.value)} className="mt-1.5 h-11 w-full rounded-md border border-line bg-white px-3 text-[12px] outline-none focus:border-coral">{tenants.map(t=><option key={t.id} value={t.id}>{t.name}</option>)}</select></label>}
          {needsSetup && <label className="block"><span className="text-[10px] font-bold">姓名</span><input value={name} onChange={(e)=>setName(e.target.value)} required className="mt-1.5 h-11 w-full rounded-md border border-line px-3 text-[12px] outline-none focus:border-coral"/></label>}
          <label className="block"><span className="text-[10px] font-bold">邮箱</span><input type="email" autoComplete="username" value={email} onChange={(e)=>setEmail(e.target.value)} required className="mt-1.5 h-11 w-full rounded-md border border-line px-3 text-[12px] outline-none focus:border-coral"/></label>
          <label className="block"><span className="text-[10px] font-bold">密码</span><input type="password" autoComplete={needsSetup ? "new-password" : "current-password"} minLength={10} value={password} onChange={(e)=>setPassword(e.target.value)} required className="mt-1.5 h-11 w-full rounded-md border border-line px-3 text-[12px] outline-none focus:border-coral"/><span className="mt-1 block text-[9px] text-muted-fg-4">至少 10 个字符</span></label>
          {error && <div role="alert" className="rounded-md bg-danger/5 p-3 text-[11px] text-danger">{error}</div>}
          <button disabled={busy || !email || password.length<10 || (needsSetup && (!tenantID || !name))} className="flex h-11 w-full items-center justify-center gap-2 rounded-md border-0 bg-coral text-[12px] font-extrabold text-white disabled:opacity-50">{busy && <LoaderCircle size={14} className="animate-spin"/>}{needsSetup ? "完成初始化并登录" : "登录 Orbit"}</button>
        </form>}
      </section>
    </div>
  </main>;
}
