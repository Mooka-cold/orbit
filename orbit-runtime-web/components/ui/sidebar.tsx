"use client";

import { usePathname } from "next/navigation";
import Link from "next/link";
import { LogOut, Plus } from "lucide-react";
import { cn } from "@/lib/cn";
import { currentNavItem, matchesNavPage, navigation } from "@/lib/nav";

const API = process.env.NEXT_PUBLIC_ORBIT_API_URL || "http://localhost:8080";

export function Sidebar({ identity }: { identity: { user: { name: string; email: string; role: string }; tenant: { name: string } } }) {
  const pathname = usePathname();
  const current = currentNavItem(pathname);
  async function logout() {
    await fetch(`${API}/api/auth/logout`, { method: "POST", credentials: "include" });
    window.location.assign("/login");
  }

  return (
    <aside className="border-b border-line bg-surface px-3 py-4 md:min-h-screen md:w-[220px] md:shrink-0 md:border-b-0 md:border-r md:py-5">
      <div className="mb-3 flex items-center justify-between gap-3 md:mb-5 md:block">
        <Link href="/requirements" className="block px-2.5 text-[16px] font-extrabold tracking-tightish text-primary md:pb-7">
          Orbit
        </Link>
        <Link href="/requirements?new=1" className="mx-1 flex h-9 items-center justify-center gap-2 rounded-md bg-primary px-3 text-[11px] font-extrabold text-white shadow-card transition hover:opacity-90 md:h-10">
          <Plus size={14} aria-hidden="true" />发起需求
        </Link>
      </div>

      <nav aria-label="主导航" className="flex flex-wrap gap-1 md:flex-col">
        {navigation.map(({ href, label, icon: Icon }) => {
          const active = current?.href === href;
          return (
            <Link
              key={href}
              href={href}
              aria-current={active ? (pathname === href ? "page" : "location") : undefined}
              className={cn(
                "flex h-9 items-center gap-2 rounded-sm px-2.5 text-[12px] font-bold transition-colors md:h-10",
                active ? "bg-primary-tint text-primary" : "text-muted-fg-2 hover:bg-warm hover:text-ink",
              )}
            >
              <Icon size={16} strokeWidth={2.2} aria-hidden="true" />
              {label}
            </Link>
          );
        })}
      </nav>

      <div className="mx-1 mt-3 flex min-w-0 items-center gap-2 rounded-md bg-warm-alt px-2.5 py-2 text-[10px] text-muted-fg-4 md:mx-2 md:mt-6 md:block md:p-3">
        <div className="min-w-0 flex-1">
          <div>当前租户</div>
          <b className="block truncate text-[12px] font-extrabold text-ink">{identity.tenant.name}</b>
          <div className="mt-1.5 truncate">{identity.user.name} · {identity.user.email}</div>
        </div>
        <button onClick={logout} className="flex shrink-0 items-center gap-1.5 border-0 bg-transparent p-0 text-[10px] text-primary md:mt-3">
          <LogOut size={11} aria-hidden="true" />退出登录
        </button>
      </div>
    </aside>
  );
}

export function SectionNavigation() {
  const pathname = usePathname();
  const current = currentNavItem(pathname);
  if (!current?.pages) return null;

  return (
    <nav aria-label={current.label + "子导航"} className="mb-5 flex flex-wrap gap-1 border-b border-line">
      {current.pages.map((page) => {
        const active = matchesNavPage(pathname, page);
        return (
          <Link
            key={page.href}
            href={page.href}
            aria-current={active ? (pathname === page.href ? "page" : "location") : undefined}
            className={cn(
              "border-b-2 px-3 py-2 text-[11px] font-bold",
              active ? "border-primary text-primary" : "border-transparent text-muted-fg-3 hover:text-ink",
            )}
          >
            {page.label}
          </Link>
        );
      })}
    </nav>
  );
}
