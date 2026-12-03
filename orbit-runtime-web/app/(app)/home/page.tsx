import Link from "next/link";
import { cookies } from "next/headers";
import { Bot, CheckCircle2, CircleAlert, MessageCircleMore, Rocket, Sparkles, Users } from "lucide-react";
import { Topbar } from "@/components/ui/topbar";
import { StatCard } from "@/components/ui/stat-card";
import { Card } from "@/components/ui/card";
import { Tag } from "@/components/ui/tag";
import { listRequirements } from "@/lib/api";
import { relativeTime } from "@/lib/business-ui";

const STATUS:Record<string,string>={clarifying:"澄清中",forming_team:"组队中",planned:"已规划",executing:"执行中",reviewing:"审查中",releasing:"发布中",observing:"观察中",completed:"已完成",cancelled:"已取消"};

export default async function HomePage(){
  const items=await listRequirements((await cookies()).toString());
  const active=items.filter(item=>!["completed","cancelled"].includes(item.status));
  const waiting=items.filter(item=>item.status==="clarifying"||item.health==="attention");
  const risks=items.filter(item=>item.health==="high_risk");
  const releases=items.filter(item=>item.status==="releasing"||item.status==="observing");
  return <>
    <Topbar crumbs={[{label:"工作台"}]} title="Orbit 研发团队" subtitle="从一个需求开始，让人与 Agent 在同一个群里完成澄清、开发、测试和发布。"/>
    <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
      <StatCard label="进行中的需求" value={active.length} delta={{text:`共 ${items.length} 个需求`,tone:"neutral"}}/>
      <StatCard label="等待你参与" value={waiting.length} delta={{text:waiting.length?"需要澄清或决策":"当前无阻塞",tone:waiting.length?"down":"up"}}/>
      <StatCard label="风险与阻塞" value={risks.length} delta={{text:risks.length?"需要团队介入":"团队运行正常",tone:risks.length?"down":"up"}}/>
      <StatCard label="发布与观察" value={releases.length} delta={{text:"上线结果回到原需求群",tone:"neutral"}}/>
    </div>
    <div className="mt-5 grid gap-4 xl:grid-cols-[1.25fr_.75fr]">
      <Card pad="md"><header className="flex items-center justify-between"><div><h2 className="m-0 text-h-3 font-extrabold">正在推进的需求</h2><p className="m-0 mt-1 text-[10px] text-muted-fg-4">需求是主线，群聊承载全部上下文</p></div><Link href="/requirements" className="text-[10px] font-bold text-primary">进入需求中心 →</Link></header><div className="mt-3 divide-y divide-line">{active.slice(0,6).map(item=><Link key={item.id} href={`/requirements/${item.id}`} className="grid grid-cols-[32px_minmax(0,1fr)_auto] items-center gap-3 py-3 hover:bg-warm-alt"><span className="flex h-8 w-8 items-center justify-center rounded-full bg-primary-tint text-primary"><MessageCircleMore size={14}/></span><span className="min-w-0"><b className="block truncate text-[12px]">{item.title}</b><span className="mt-1 block truncate text-[9px] text-muted-fg-4">{item.current_stage} · {item.objective}</span></span><span className="text-right"><Tag tone={item.health==="high_risk"?"danger":item.health==="attention"?"warning":"success"}>{STATUS[item.status]||item.status}</Tag><span className="mt-1 block text-[9px] text-muted-fg-5">{relativeTime(item.updated_at)}</span></span></Link>)}{!active.length&&<div className="flex min-h-48 flex-col items-center justify-center text-center"><CheckCircle2 size={25} className="text-success"/><b className="mt-3 text-[12px]">当前没有进行中的需求</b><Link href="/requirements?new=1" className="mt-2 text-[10px] font-bold text-primary">发起第一个需求 →</Link></div>}</div></Card>
      <div className="space-y-4"><Card pad="md"><div className="flex items-center gap-2"><Sparkles size={15} className="text-primary"/><h2 className="m-0 text-h-3 font-extrabold">开始一次迭代</h2></div><p className="mb-0 mt-3 text-[10px] leading-5 text-muted-fg-3">无需先选流程、插件或运行引擎。描述问题后，需求 Agent 会在群里澄清，并按 Tag 邀请合适的研发 Agent。</p><Link href="/requirements?new=1" className="mt-4 flex h-10 items-center justify-center gap-2 rounded-md bg-primary text-[11px] font-extrabold text-white"><Sparkles size={13}/>发起需求</Link></Card><Card pad="md"><h2 className="m-0 text-h-3 font-extrabold">研发闭环</h2><div className="mt-4 space-y-3"><Flow icon={<Users size={13}/>} title="组建团队" text="按角色 Tag、权限与负载邀请 Agent"/><Flow icon={<Bot size={13}/>} title="协作执行" text="讨论、任务、决策和交付都留在需求群"/><Flow icon={<Rocket size={13}/>} title="发布观察" text="审批上线后将指标和反馈写回原群"/></div></Card>{risks.length>0&&<Card pad="md"><div className="flex items-center gap-2 text-primary"><CircleAlert size={14}/><b className="text-[11px]">{risks.length} 个需求需要介入</b></div></Card>}</div>
    </div>
  </>;
}

function Flow({icon,title,text}:{icon:React.ReactNode;title:string;text:string}){return <div className="flex gap-3"><span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md bg-warm-alt text-primary">{icon}</span><span><b className="block text-[10px]">{title}</b><span className="mt-1 block text-[9px] leading-4 text-muted-fg-4">{text}</span></span></div>}
