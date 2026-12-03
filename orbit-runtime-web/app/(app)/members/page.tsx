"use client";

import { useCallback, useEffect, useState } from "react";
import { Building2, CheckCircle2, LoaderCircle, ShieldCheck, UserPlus, Users } from "lucide-react";
import { Topbar } from "@/components/ui/topbar";
import { Card } from "@/components/ui/card";
import { Tag } from "@/components/ui/tag";

const API = process.env.NEXT_PUBLIC_ORBIT_API_URL || "http://localhost:8080";
type Tenant={id:string;name:string}; type User={id:string;tenant_id:string;email:string;name:string;role:"platform_admin"|"tenant_admin"|"member";created_at:string};

export default function MembersPage(){
  const [role,setRole]=useState(""); const [tenants,setTenants]=useState<Tenant[]>([]); const [tenantID,setTenantID]=useState(""); const [users,setUsers]=useState<User[]>([]);
  const [name,setName]=useState("");const [email,setEmail]=useState("");const [password,setPassword]=useState("");const [newRole,setNewRole]=useState("member");const [busy,setBusy]=useState(false);const [error,setError]=useState("");const [notice,setNotice]=useState("");
  const loadUsers=useCallback(async(id:string)=>{if(!id)return;const r=await fetch(`${API}/api/admin/users?tenant_id=${encodeURIComponent(id)}`,{credentials:"include",cache:"no-store"});const body=await r.json();if(!r.ok)throw new Error(body.error);setUsers(body.users??[])},[]);
  const load=useCallback(async()=>{try{const meR=await fetch(`${API}/api/auth/me`,{credentials:"include",cache:"no-store"});const me=await meR.json();if(!meR.ok)throw new Error(me.error);setRole(me.user.role);const endpoint=me.user.role==="platform_admin"?"/api/admin/tenants":"/api/tenants";const tR=await fetch(`${API}${endpoint}`,{credentials:"include",cache:"no-store"});const tBody=await tR.json();if(!tR.ok)throw new Error(tBody.error);const next=tBody.tenants??[];setTenants(next);const id=tenantID||next[0]?.id||"";setTenantID(id);await loadUsers(id);setError("")}catch(e){setError(e instanceof Error?e.message:"加载失败")}},[loadUsers,tenantID]);
  useEffect(()=>{void load()},[load]);
  async function createUser(e:React.FormEvent){e.preventDefault();setBusy(true);setError("");setNotice("");try{const r=await fetch(`${API}/api/admin/users`,{method:"POST",credentials:"include",headers:{"Content-Type":"application/json"},body:JSON.stringify({tenant_id:tenantID,name,email,password,role:newRole})});const body=await r.json();if(!r.ok)throw new Error(body.error);setName("");setEmail("");setPassword("");setNotice(`已为 ${body.email} 创建账号`);await loadUsers(tenantID)}catch(reason){setError(reason instanceof Error?reason.message:"创建失败")}finally{setBusy(false)}}
  return <><Topbar crumbs={[{label:"成员与策略"}]} title="租户成员" subtitle="账号只绑定一个租户；平台管理员可以完成租户首位管理员的安全开户，但不会因此读取该租户的 Agent 数据。"/>
  {error&&<div className="mb-4 rounded-md bg-danger/5 p-3 text-[11px] text-danger">{error}</div>}{notice&&<div className="mb-4 flex items-center gap-2 rounded-md bg-success/5 p-3 text-[11px] text-success"><CheckCircle2 size={13}/>{notice}</div>}
  <div className="grid gap-4 xl:grid-cols-[1fr_360px]">
    <Card pad="md"><header className="flex items-center justify-between"><div className="flex items-center gap-2"><Users size={15}/><h2 className="m-0 text-h-3 font-extrabold">成员目录</h2></div><Tag tone="primary">{users.length} 人</Tag></header>
    {role==="platform_admin"&&<label className="mt-4 block"><span className="text-[9px] font-bold text-muted-fg-3">管理租户</span><select value={tenantID} onChange={async e=>{setTenantID(e.target.value);await loadUsers(e.target.value)}} className="mt-1 h-10 w-full rounded-md border border-line bg-white px-3 text-[11px] font-bold">{tenants.map(t=><option key={t.id} value={t.id}>{t.name}</option>)}</select></label>}
    <ul className="m-0 mt-4 list-none divide-y divide-line p-0">{users.map(user=><li key={user.id} className="flex items-center gap-3 py-3"><span className="flex h-8 w-8 items-center justify-center rounded-md bg-warm-alt"><ShieldCheck size={14}/></span><span className="min-w-0 flex-1"><b className="block truncate text-[11px]">{user.name}</b><span className="block truncate text-[9px] text-muted-fg-4">{user.email}</span></span><Tag tone={user.role==="platform_admin"?"primary":user.role==="tenant_admin"?"warning":"muted"}>{user.role}</Tag></li>)}</ul></Card>
    <Card pad="md"><div className="flex items-center gap-2"><UserPlus size={15} className="text-coral"/><h2 className="m-0 text-h-3 font-extrabold">创建账号</h2></div><div className="mt-2 flex items-center gap-1.5 text-[9px] text-muted-fg-4"><Building2 size={11}/>{tenants.find(t=>t.id===tenantID)?.name??"当前租户"}</div>
    <form onSubmit={createUser} className="mt-4 space-y-3">{[["姓名",name,setName,"text"],["邮箱",email,setEmail,"email"],["初始密码",password,setPassword,"password"]].map(([label,value,setter,type])=><label key={String(label)} className="block"><span className="text-[9px] font-bold">{String(label)}</span><input type={String(type)} value={String(value)} onChange={e=>(setter as (v:string)=>void)(e.target.value)} minLength={type==="password"?10:undefined} required className="mt-1 h-10 w-full rounded-md border border-line px-3 text-[11px] outline-none focus:border-coral"/></label>)}
    <label className="block"><span className="text-[9px] font-bold">角色</span><select value={newRole} onChange={e=>setNewRole(e.target.value)} className="mt-1 h-10 w-full rounded-md border border-line bg-white px-3 text-[11px]"><option value="member">成员</option><option value="tenant_admin">租户管理员</option></select></label>
    <button disabled={busy||password.length<10} className="flex h-10 w-full items-center justify-center gap-2 rounded-md border-0 bg-coral text-[11px] font-extrabold text-white disabled:opacity-50">{busy&&<LoaderCircle size={13} className="animate-spin"/>}创建租户账号</button></form></Card>
  </div></>;
}
