"use client";

import { useEffect, useRef, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { ArrowRight, Sparkles } from "lucide-react";
import { Button } from "@/components/ui/button";

const API=process.env.NEXT_PUBLIC_ORBIT_API_URL||"http://localhost:8080";

export function NewRequirement(){
  const [objective,setObjective]=useState("");const [busy,setBusy]=useState(false);const [error,setError]=useState("");
  const router=useRouter();const params=useSearchParams();const ref=useRef<HTMLTextAreaElement>(null);
  useEffect(()=>{if(params.get("new")==="1")ref.current?.focus()},[params]);
  async function create(){setBusy(true);setError("");try{const response=await fetch(`${API}/api/requirements`,{method:"POST",credentials:"include",headers:{"Content-Type":"application/json"},body:JSON.stringify({objective})});const body=await response.json();if(!response.ok)throw new Error(body.error||"创建需求失败");router.push(`/requirements/${body.requirement.id}`);router.refresh()}catch(reason){setError(reason instanceof Error?reason.message:"创建需求失败")}finally{setBusy(false)}}
  return <div><div className="flex items-center gap-2 text-[11px] font-extrabold text-primary"><Sparkles size={14}/>发起一个需求</div><p className="mb-0 mt-2 text-[10px] leading-5 text-muted-fg-4">只描述你想解决的问题。Orbit 会创建讨论群，由需求 Agent 在群里逐步澄清并组建团队。</p><textarea ref={ref} aria-label="描述需求" value={objective} onChange={event=>setObjective(event.target.value)} rows={6} placeholder="例如：希望 Orbit 支持根据 Agent Tag 自动组建研发团队，并在一个群里完成需求、开发、测试和发布。" className="mt-3 w-full resize-none rounded-md border border-line bg-white p-3 text-[12px] leading-6 outline-none focus:border-primary"/>{error&&<div role="alert" className="mt-2 text-[10px] text-primary">{error}</div>}<Button variant="primary" fullWidth className="mt-3" disabled={busy||!objective.trim()} onClick={create}>{busy?"正在创建需求群…":"创建需求讨论群"}<ArrowRight size={13}/></Button></div>
}
