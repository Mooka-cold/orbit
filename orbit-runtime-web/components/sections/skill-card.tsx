import { Card } from "@/components/ui/card";
import { Tag } from "@/components/ui/tag";
import { IconBox } from "@/components/ui/icon-box";
import { ShieldCheck, Activity, Globe, FileText, BookOpen } from "lucide-react";

const iconMap = {
  shield: ShieldCheck,
  activity: Activity,
  globe: Globe,
  file: FileText,
  book: BookOpen,
} as const;

export type SkillCardProps = {
  name: string;
  description: string;
  sideEffect: "read" | "write" | "external" | "destructive";
  state: "stable" | "beta" | "deprecated";
  version: string;
  iconKey: keyof typeof iconMap;
  contract: { input: string; output: string };
  callCount?: string;
};

const sideTone = {
  read: "success",
  write: "warning",
  external: "warning",
  destructive: "danger",
} as const;

const stateTone = {
  stable: "success",
  beta: "warning",
  deprecated: "muted",
} as const;

export function SkillCard(props: SkillCardProps) {
  const Icon = iconMap[props.iconKey];
  return (
    <Card pad="md">
      <div className="flex items-start gap-3">
        <IconBox tone="warm" size="md">
          <Icon size={18} strokeWidth={2} />
        </IconBox>
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <h3 className="m-0 text-h-3 font-extrabold">{props.name}</h3>
            <Tag tone={stateTone[props.state]}>
              {props.state === "stable" ? "稳定" : props.state === "beta" ? "测试" : "弃用"}
            </Tag>
            <span className="text-[10px] text-muted-fg-4">{props.version}</span>
          </div>
          <p className="m-0 mt-1 text-[11px] leading-[1.6] text-muted-fg-2">{props.description}</p>
        </div>
        <Tag tone={sideTone[props.sideEffect]}>
          {props.sideEffect === "read"
            ? "只读"
            : props.sideEffect === "write"
              ? "可写"
              : props.sideEffect === "external"
                ? "外部副作用"
                : "破坏性"}
        </Tag>
      </div>
      <div className="mt-3 grid grid-cols-2 gap-2 text-[10px]">
        <div className="rounded-md bg-warm-alt p-2">
          <div className="text-muted-fg-4">输入契约</div>
          <div className="mt-0.5 font-mono text-ink">{props.contract.input}</div>
        </div>
        <div className="rounded-md bg-warm-alt p-2">
          <div className="text-muted-fg-4">输出契约</div>
          <div className="mt-0.5 font-mono text-ink">{props.contract.output}</div>
        </div>
      </div>
      {props.callCount && (
        <div className="mt-2 text-[10px] text-muted-fg-4">今日调用 {props.callCount}</div>
      )}
    </Card>
  );
}
