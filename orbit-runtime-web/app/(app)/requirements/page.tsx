import Link from "next/link";
import { cookies } from "next/headers";
import { Bot, MessageCircleMore, Sparkles } from "lucide-react";
import { Topbar } from "@/components/ui/topbar";
import { Card } from "@/components/ui/card";
import { Tag } from "@/components/ui/tag";
import { listRequirements } from "@/lib/api";
import { relativeTime } from "@/lib/business-ui";
import { NewRequirement } from "./new-requirement";

const STATUS:Record<string,string>={clarifying:"澄清中",forming_team:"组队中",planned:"已规划",executing:"执行中",reviewing:"审查中",releasing:"发布中",observing:"观察中",completed:"已完成",cancelled:"已取消"};

export default async function RequirementsPage(){const items=await listRequirements((await cookies()).toString());return <><Topbar crumbs={[{label:"需求"}]} title="需求中心" subtitle="一个需求，一个协作群，一支动态 Agent 团队，直到交付上线。"/><div className="grid gap-4 xl:grid-cols-[340px_minmax(0,1fr)]"><Card pad="lg"><NewRequirement/></Card><Card pad="sm"><div className="border-b border-line px-4 py-3"><h2 className="m-0 text-h-3 font-extrabold">全部需求</h2><p className="m-0 mt-1 text-[10px] text-muted-fg-4">按风险和最近讨论排序</p></div><div className="divide-y divide-line">{items.map(item=><Link key={item.id} href={`/requirements/${item.id}`} className="grid gap-3 p-4 hover:bg-warm-alt md:grid-cols-[minmax(0,1fr)_130px_100px_20px] md:items-center"><div className="min-w-0"><div className="flex items-center gap-2"><Sparkles size={13} className="shrink-0 text-primary"/><b className="truncate text-[13px]">{item.title}</b></div><p className="m-0 mt-1 line-clamp-2 text-[10px] leading-5 text-muted-fg-3">{item.objective}</p><div className="mt-2 flex items-center gap-2 text-[9px] text-muted-fg-5"><Bot size={10}/>{item.initiator_type==="agent"?"Agent 发起":"人发起"}<span>·</span>{item.current_stage}</div></div><Tag tone={item.health==="high_risk"?"danger":item.health==="attention"?"warning":"success"}>{STATUS[item.status]||item.status}</Tag><span className="text-[9px] text-muted-fg-5">{relativeTime(item.updated_at)}</span><MessageCircleMore size={14} className="text-primary"/></Link>)}{!items.length&&<div className="flex min-h-64 flex-col items-center justify-center text-center"><MessageCircleMore size={26} className="text-primary"/><b className="mt-3 text-[12px]">还没有需求群</b><span className="mt-1 text-[10px] text-muted-fg-4">从左侧描述第一个需求即可开始</span></div>}</div></Card></div></>}
