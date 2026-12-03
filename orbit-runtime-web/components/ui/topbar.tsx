import { Breadcrumb, type Crumb } from "./breadcrumb";
import { Button } from "./button";

export type TopbarProps = {
  crumbs: Crumb[];
  title: string;
  subtitle?: string;
  actions?: { label: string; variant?: "primary" | "ghost"; onClick?: () => void }[];
};

export function Topbar({ crumbs, title, subtitle, actions }: TopbarProps) {
  return (
    <header className="mb-5 flex items-start justify-between gap-5">
      <div>
        <Breadcrumb items={crumbs} />
        <h1 className="mb-0 mt-1.5 text-h-1 font-extrabold tracking-tighter2">{title}</h1>
        {subtitle && <p className="mt-2 mb-0 text-[12px] text-muted">{subtitle}</p>}
      </div>
      {actions && actions.length > 0 && (
        <div className="flex shrink-0 items-center gap-2">
          {actions.map((a, i) => (
            <Button key={i} variant={a.variant ?? "ghost"}>
              {a.label}
            </Button>
          ))}
        </div>
      )}
    </header>
  );
}
