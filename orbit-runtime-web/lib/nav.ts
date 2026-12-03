import { Bot, Inbox, Settings, Sparkles, Workflow } from "lucide-react";
import type { LucideIcon } from "lucide-react";

type NavLink = {
  label: string;
  href: string;
  aliases?: readonly string[];
};

type NavItem = NavLink & {
  icon: LucideIcon;
  pages?: readonly NavLink[];
};

export const navigation: readonly NavItem[] = [
  {
    label: "需求",
    href: "/requirements",
    icon: Sparkles,
    pages: [
      { label: "全部需求", href: "/requirements", aliases: ["/tasks"] },
      { label: "研发概览", href: "/home" },
      { label: "团队运行", href: "/team" },
    ],
  },
  { label: "我的待办", href: "/inbox", icon: Inbox },
  { label: "工作流", href: "/works", icon: Workflow },
  {
    label: "Agent",
    href: "/organization",
    icon: Bot,
    pages: [
      { label: "团队与岗位", href: "/organization" },
      { label: "运行档案", href: "/agents" },
      { label: "团队记忆", href: "/memory" },
    ],
  },
  {
    label: "设置",
    href: "/models",
    icon: Settings,
    pages: [
      { label: "模型与凭证", href: "/models" },
      { label: "能力与插件", href: "/skills" },
      { label: "执行环境", href: "/runtime" },
      { label: "成员与策略", href: "/members" },
    ],
  },
];

export function matchesNavPage(pathname: string, page: NavLink) {
  return [page.href, ...(page.aliases ?? [])].some(
    (path) => pathname === path || pathname.startsWith(path + "/"),
  );
}

export function currentNavItem(pathname: string) {
  return navigation.find((item) =>
    (item.pages ?? [item]).some((page) => matchesNavPage(pathname, page)),
  );
}

export const workspace = {
  name: "Northstar",
  env: "生产环境",
  agentCount: 12,
  quotaAvailable: 86,
};
