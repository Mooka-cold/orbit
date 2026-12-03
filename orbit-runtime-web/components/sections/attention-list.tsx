import { Card } from "@/components/ui/card";
import { Tag } from "@/components/ui/tag";
import { ChevronRight } from "lucide-react";

export type AttentionItem = {
  tag: string;
  tagTone: "primary" | "success" | "warning" | "muted";
  title: string;
  detail: string;
  time: string;
  agent?: string;
};

export function AttentionList({ items }: { items: AttentionItem[] }) {
  return (
    <Card pad="none">
      <ul className="m-0 list-none divide-y divide-line p-0">
        {items.map((it, i) => (
          <li
            key={i}
            className="flex items-start gap-3 p-[14px] transition-colors hover:bg-warm-alt"
          >
            <div className="min-w-0 flex-1">
              <div className="mb-1 flex items-center gap-2">
                <Tag tone={it.tagTone}>{it.tag}</Tag>
                <span className="text-[10px] text-muted-fg-4">{it.time}</span>
                {it.agent && <span className="text-[10px] text-muted-fg-4">· {it.agent}</span>}
              </div>
              <p className="m-0 text-[12px] font-extrabold text-ink">{it.title}</p>
              <p className="m-0 mt-0.5 text-[11px] leading-[1.55] text-muted-fg-2">{it.detail}</p>
            </div>
            <ChevronRight size={14} className="mt-1 shrink-0 text-muted-fg-7" />
          </li>
        ))}
      </ul>
    </Card>
  );
}
