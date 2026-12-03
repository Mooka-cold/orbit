"use client";

import Link from "next/link";
import { useState } from "react";
import { CheckCircle2, LoaderCircle, Send } from "lucide-react";
import { Button } from "@/components/ui/button";

const API = process.env.NEXT_PUBLIC_ORBIT_API_URL || "http://localhost:8080";

export function MissingPluginAction({ pluginName, taskID, taskTitle }: { pluginName: string; taskID?: string; taskTitle?: string }) {
  const [busy, setBusy] = useState(false);
  const [requestID, setRequestID] = useState("");
  const [error, setError] = useState("");
  async function requestInstall() {
    if (!taskID) return;
    setBusy(true); setError("");
    try {
      const response = await fetch(`${API}/api/plugin-install-requests`, {
        method: "POST", credentials: "include", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          task_id: taskID, plugin_name: pluginName,
          reason: `任务“${taskTitle || taskID}”需要该能力后才能继续`,
          requirements: pluginName === "wechat.official.publish" ? {
            credential_fields: ["AppID", "AppSecret"], account_requirement: "已认证微信公众号",
            permissions: ["草稿管理", "发布能力"], governance: ["密钥进入租户凭证库", "发布前人工审批", "记录发布回执"],
          } : { governance: ["声明输入输出 Schema", "声明授权方式和风险等级", "通过健康检查"] },
        }),
      });
      const body = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(body.error || `申请失败 (${response.status})`);
      setRequestID(body.id);
    } catch (e) { setError(e instanceof Error ? e.message : "申请失败"); }
    finally { setBusy(false); }
  }
  return <div className="mt-5 border-t border-line pt-4">
    {requestID ? <div className="rounded-md bg-success/10 p-4"><div className="flex items-center gap-2 text-[11px] font-extrabold text-success"><CheckCircle2 size={15}/>接入申请已进入管理员待办</div><p className="mb-0 mt-2 text-[10px] leading-5 text-muted-fg-3">申请编号：{requestID}。管理员安装、授权并通过健康检查后，返回原任务重新检查能力即可继续。</p><div className="mt-3 flex gap-3"><Link href="/inbox" className="text-[10px] font-bold text-primary">查看待办 →</Link>{taskID&&<Link href={`/tasks/${taskID}/configure`} className="text-[10px] font-bold text-primary">返回任务配置 →</Link>}</div></div> : <>
      {taskID ? <><p className="mt-0 text-[10px] text-muted-fg-3">关联任务：<b>{taskTitle}</b></p><Button variant="primary" disabled={busy} onClick={()=>void requestInstall()}>{busy?<LoaderCircle size={12} className="animate-spin"/>:<Send size={12}/>}发起 Plugin 接入申请</Button></> : <p className="mb-0 text-[10px] text-warning">当前链接没有关联任务。请从任务配置页的能力检查结果进入，Orbit 才能创建可追踪的接入申请。</p>}
      {error&&<div className="mt-3 text-[10px] text-danger">{error}</div>}
    </>}
  </div>;
}
