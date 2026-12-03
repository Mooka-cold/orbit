import { cookies } from "next/headers";
import { BrainCircuit, CheckCircle2, Database, GitBranch, ShieldCheck } from "lucide-react";
import { Topbar } from "@/components/ui/topbar";
import { Card } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { listTeamMemory } from "@/lib/api";
import { MemoryReviewActions } from "./review-actions";

const TYPE_LABEL:Record<string,string>={chat:"任务现场",wiki:"团队知识",code_graph:"代码关系",skill:"工作方法"};

export default async function TeamMemoryPage(){
  const cookie=(await cookies()).toString();
  const assets=await listTeamMemory(cookie).catch(()=>[]);
  const candidates=assets.filter(item=>item.state==="candidate");
  const published=assets.filter(item=>item.state==="published"||item.state==="background");
  return <>
    <Topbar crumbs={[{label:"团队"},{label:"团队记忆"}]} title="团队记忆" subtitle="经验属于团队；只有经过权限过滤、证据检查和人工审核的资产，才会装配给 DSH、Codex 或其他 Agent。"/>
    <div className="grid gap-3 sm:grid-cols-3">
      <Metric icon={Database} label="团队资产" value={assets.length} detail="Chat · Wiki · CodeGraph · Skill"/>
      <Metric icon={ShieldCheck} label="待审核" value={candidates.length} detail="默认不会进入 Agent 上下文"/>
      <Metric icon={CheckCircle2} label="可装配" value={published.length} detail="按任务、仓库、版本和权限选择"/>
    </div>
    <div className="mt-4 grid gap-4 xl:grid-cols-[1.1fr_.9fr]">
      <Card pad="lg"><header><h2 className="m-0 text-h-3 font-extrabold">待审核经验</h2><p className="m-0 mt-1 text-[10px] leading-5 text-muted-fg-3">发布：可驱动未来任务；背景：只能作为提示；拒绝：不再参与装配。</p></header><div className="mt-4 space-y-3">{candidates.map(asset=><article key={asset.id} className="rounded-md border border-line p-4"><div className="flex items-center gap-2"><Badge tone="warning">{TYPE_LABEL[asset.type]||asset.type}</Badge><b className="min-w-0 flex-1 truncate text-[11px]">{asset.title}</b><span className="text-[9px] text-muted-fg-5">v{asset.version}</span></div><p className="mb-0 mt-2 text-[10px] leading-5 text-muted-fg-3">{asset.summary}</p><details className="mt-2"><summary className="cursor-pointer text-[9px] font-bold text-primary">查看内容与证据</summary><pre className="mt-2 max-h-56 overflow-auto whitespace-pre-wrap rounded bg-warm-alt p-3 text-[9px] leading-5">{asset.content}{"\n\n证据："}{JSON.stringify(asset.evidence,null,2)}</pre></details><MemoryReviewActions assetID={asset.id}/></article>)}{!candidates.length&&<Empty text="当前没有待审核经验。需求完成并经过代码/测试审批后，会自动产生候选资产。"/>}</div></Card>
      <Card pad="lg"><header><h2 className="m-0 text-h-3 font-extrabold">已发布资产</h2><p className="m-0 mt-1 text-[10px] leading-5 text-muted-fg-3">完整资产保存在团队池中，当前任务只获得相关部分。</p></header><div className="mt-4 space-y-3">{published.map(asset=><article key={asset.id} className="rounded-md border border-line-soft bg-warm-alt p-4"><div className="flex items-center gap-2"><Badge tone={asset.state==="published"?"success":"info"}>{asset.state==="published"?"已发布":"背景"}</Badge><b className="min-w-0 flex-1 truncate text-[11px]">{asset.title}</b></div><p className="mb-0 mt-2 text-[10px] leading-5 text-muted-fg-3">{asset.summary||asset.content}</p><div className="mt-3 flex flex-wrap gap-2 text-[8px] text-muted-fg-5"><span className="inline-flex items-center gap-1"><GitBranch size={9}/>{asset.repository||"团队通用"}{asset.branch?` / ${asset.branch}`:""}</span><span>来源 {asset.source_requirement_id||asset.source_run_id||"人工录入"}</span></div></article>)}{!published.length&&<Empty text="还没有已发布团队资产。先完成一次需求并审核候选经验。"/>}</div></Card>
    </div>
  </>;
}

function Metric({icon:Icon,label,value,detail}:{icon:typeof BrainCircuit;label:string;value:number;detail:string}){return <Card pad="md"><div className="flex items-center gap-3"><span className="flex h-9 w-9 items-center justify-center rounded-md bg-primary-tint text-primary"><Icon size={16}/></span><span><span className="block text-[9px] text-muted-fg-4">{label}</span><b className="block text-[20px] leading-6">{value}</b></span></div><p className="mb-0 mt-3 text-[9px] text-muted-fg-4">{detail}</p></Card>}
function Empty({text}:{text:string}){return <div className="rounded-md border border-dashed border-line px-5 py-10 text-center text-[10px] leading-5 text-muted-fg-4">{text}</div>}
