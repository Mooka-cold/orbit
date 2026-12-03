import { ChevronRight } from "lucide-react";
import Link from "next/link";
import { Fragment } from "react";

export type Crumb = { label: string; href?: string };

export function Breadcrumb({ items }: { items: Crumb[] }) {
  return (
    <nav className="flex items-center gap-1 text-[11px] text-muted-fg-4">
      {items.map((it, i) => {
        const isLast = i === items.length - 1;
        return (
          <Fragment key={i}>
            {it.href && !isLast ? (
              <Link href={it.href} className="hover:text-ink">
                {it.label}
              </Link>
            ) : (
              <span className={isLast ? "text-ink" : ""}>{it.label}</span>
            )}
            {!isLast && <ChevronRight size={11} className="text-muted-fg-7" />}
          </Fragment>
        );
      })}
    </nav>
  );
}
