import { cookies } from "next/headers";
import { notFound } from "next/navigation";
import { Topbar } from "@/components/ui/topbar";
import { getRequirement, getRequirementDelivery, previewRequirementMemoryPack } from "@/lib/api";
import { RequirementRoom } from "./requirement-room";

export default async function RequirementPage({params}:{params:Promise<{id:string}>}){const {id}=await params;const cookie=(await cookies()).toString();const [detail,preview,delivery]=await Promise.all([getRequirement(id,cookie).catch(()=>null),previewRequirementMemoryPack(id,cookie).catch(()=>null),getRequirementDelivery(id,cookie).catch(()=>null)]);if(!detail)notFound();return <><Topbar crumbs={[{label:"需求",href:"/requirements"},{label:detail.requirement.title}]} title={detail.requirement.title} subtitle="需求主群 · 确认标准、团队协作、开发测试、审查和人工验收。"/><RequirementRoom detail={{...detail,memory_preview:preview}} delivery={delivery}/></>}
