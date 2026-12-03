"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { Archive, Check, X } from "lucide-react";
import { Button } from "@/components/ui/button";

const API=process.env.NEXT_PUBLIC_ORBIT_API_URL||"http://localhost:8080";

export function MemoryReviewActions({assetID}:{assetID:string}){
  const [busy,setBusy]=useState("");const [error,setError]=useState("");const router=useRouter();
  async function decide(decision:"publish"|"background"|"reject"){
    setBusy(decision);setError("");
    try{const response=await fetch(`${API}/api/team-memory/${assetID}/review`,{method:"POST",credentials:"include",headers:{"Content-Type":"application/json"},body:JSON.stringify({decision,note:decision==="publish"?"团队审核通过":decision==="background"?"保留为背景提示":"证据或适用范围不足"})});const data=await response.json().catch(()=>({}));if(!response.ok)throw new Error(data.error||"审核失败");router.refresh()}catch(reason){setError(reason instanceof Error?reason.message:"审核失败")}finally{setBusy("")}
  }
  return <div className="mt-3"><div className="flex flex-wrap gap-2"><Button variant="primary" size="sm" disabled={!!busy} onClick={()=>decide("publish")}><Check size={11}/>发布</Button><Button size="sm" disabled={!!busy} onClick={()=>decide("background")}><Archive size={11}/>仅作背景</Button><Button size="sm" disabled={!!busy} onClick={()=>decide("reject")}><X size={11}/>拒绝</Button></div>{error&&<p className="mb-0 mt-2 text-[9px] text-primary">{error}</p>}</div>
}
