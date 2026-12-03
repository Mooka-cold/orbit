import { cookies } from "next/headers";
import { Topbar } from "@/components/ui/topbar";
import { Chip } from "@/components/ui/chip";
import { SkillCard } from "@/components/sections/skill-card";
import { listBusinessTasks, listSkills } from "@/lib/api";
import { Card } from "@/components/ui/card";
import { CircleAlert } from "lucide-react";
import { MissingPluginAction } from "./missing-plugin-action";

export default async function SkillsPage({ searchParams }: { searchParams: Promise<{ q?: string }> }) {
  const query = ((await searchParams).q || "").trim().toLowerCase();
  const cookie = (await cookies()).toString();
  const skills = await listSkills(cookie);
  const visible = query ? skills.filter(skill => `${skill.name} ${skill.display_name || ""} ${skill.description || ""}`.toLowerCase().includes(query)) : skills;
  const linkedTask = query && visible.length === 0 ? (await listBusinessTasks(cookie).catch(() => [])).find(task => `${task.attention_reason} ${task.objective}`.toLowerCase().includes(query)) : undefined;
  return <>
    <Topbar crumbs={[{ label: "Skill Registry" }]} title="受治理的 Skill Registry" subtitle="DSH 只看到权限过滤后的候选能力；实际调用由 Orbit Broker 签发短期、参数绑定的 Capability Token。" />
    <div className="flex flex-wrap items-center gap-2"><Chip active>{query ? `搜索：${query}` : `全部 ${skills.length}`}</Chip><Chip>健康</Chip><Chip>需审批</Chip><Chip>租户私有</Chip></div>
    {query && visible.length === 0 && <Card pad="lg" className="mt-3"><div className="flex items-start gap-3"><CircleAlert size={18} className="mt-0.5 shrink-0 text-warning"/><div className="min-w-0 flex-1"><h2 className="m-0 text-h-3 font-extrabold">当前租户尚未安装 {query}</h2><p className="mb-0 mt-2 text-[10px] leading-5 text-muted-fg-3">Orbit 不会用通用 HTTP 调用冒充正式连接器。完成下面的接入申请后，管理员会获得一条包含任务上下文、凭证要求和治理要求的待办。</p><ol className="mb-0 mt-4 grid gap-2 pl-5 text-[10px] leading-5 text-muted-fg-3 sm:grid-cols-2"><li>准备公众号 AppID、AppSecret 和已认证账号</li><li>管理员安装 Plugin 并将密钥写入租户凭证库</li><li>完成权限、IP 白名单与健康检查</li><li>返回原任务重新检查并生成执行方案</li></ol><MissingPluginAction pluginName={query} taskID={linkedTask?.id} taskTitle={linkedTask?.title}/></div></div></Card>}
    <div className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
      {visible.map((skill) => <SkillCard key={skill.id || skill.name} name={skill.name} description={skill.description || "租户注册能力"} sideEffect={skill.side_effect} state={skill.health === "healthy" ? "stable" : "beta"} version={`v${skill.version || "0.1.0"}`} iconKey={skill.name.startsWith("csv") ? "file" : skill.name.startsWith("http") || skill.name.startsWith("webhook") ? "globe" : "activity"} contract={{ input: skill.permissions?.join(", ") || "JSON Schema", output: "Artifact / structured JSON" }} callCount={skill.builtin ? "内置" : "租户安装"}/>) }
    </div>
  </>;
}
