import { Card } from "@/components/ui/card";
import { IconBox } from "@/components/ui/icon-box";
import { Tag } from "@/components/ui/tag";
import { cn } from "@/lib/cn";

export function AgentIdentityCard({
  name,
  role,
  version,
  status,
  className,
}: {
  name: string;
  role: string;
  version: string;
  status: "active" | "paused" | "draft";
  className?: string;
}) {
  return (
    <Card className={cn("p-4", className)}>
      <div className="flex items-center gap-3">
        <IconBox size="lg" tone="warm" className="text-[18px]">
          M
        </IconBox>
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <h3 className="m-0 text-h-3 font-extrabold tracking-tighter2">{name}</h3>
            <Tag tone={status === "active" ? "active" : "muted"}>
              {status === "active" ? "运行中" : status === "paused" ? "已暂停" : "草稿"}
            </Tag>
          </div>
          <p className="m-0 mt-0.5 text-[11px] text-muted-fg-4">{role}</p>
        </div>
        <span className="text-[10px] text-muted-fg-4">{version}</span>
      </div>
    </Card>
  );
}
