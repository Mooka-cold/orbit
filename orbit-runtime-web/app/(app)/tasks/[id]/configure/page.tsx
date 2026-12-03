import { cookies } from "next/headers";
import { notFound } from "next/navigation";
import { Topbar } from "@/components/ui/topbar";
import { getBusinessTask } from "@/lib/api";
import { TaskConfiguration } from "./task-configuration";

export default async function ConfigureTaskPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  const detail = await getBusinessTask(id, (await cookies()).toString()).catch(() => null);
  if (!detail) notFound();
  return <>
    <Topbar
      crumbs={[{ label: "任务", href: "/tasks" }, { label: detail.task.title, href: `/tasks/${id}` }, { label: "配置" }]}
      title="和 Agent 一起把任务配置完整"
      subtitle="先明确输入和交付，再检查 Plugin、权限与审批；配置会自动保存，不会直接发布内容。"
    />
    <TaskConfiguration task={detail.task} />
  </>;
}
