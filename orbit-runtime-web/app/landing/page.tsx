import { Brand } from "@/components/ui/brand";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { RuntimeVisual } from "@/components/sections/runtime-visual";
import { ArrowRight, Check } from "lucide-react";

export default function LandingPage() {
  return (
    <div className="min-h-screen bg-bg">
      {/* Top bar (landing has no sidebar) */}
      <header className="mx-auto flex max-w-[1200px] items-center justify-between px-8 py-5">
        <Brand href="#" />
        <nav className="flex items-center gap-7 text-[12px] text-ink">
          <a className="hover:text-primary" href="#why">为什么需要</a>
          <a className="hover:text-primary" href="#pillars">四大支柱</a>
          <a className="hover:text-primary" href="#flow">运行流</a>
          <a className="hover:text-primary" href="#trust">信任与合规</a>
          <a className="hover:text-primary" href="#contact">联系</a>
        </nav>
        <div className="flex items-center gap-2">
          <Button variant="ghost" size="sm">登录</Button>
          <Button variant="primary" size="sm">申请内测 <ArrowRight size={12} /></Button>
        </div>
      </header>

      {/* Hero */}
      <section className="mx-auto max-w-[1200px] px-8 pt-12">
        <div className="grid grid-cols-1 gap-10 lg:grid-cols-[1.1fr_1fr]">
          <div>
            <Badge tone="primary" variant="soft" className="mb-5">
              <span className="size-1.5 rounded-full bg-primary" /> Closed Beta · 2025 Q3
            </Badge>
            <h1 className="m-0 text-[54px] font-extrabold leading-[1.05] tracking-tighter4">
              让自治运行，<br />
              <span className="text-primary">始终有边界。</span>
            </h1>
            <p className="mt-5 max-w-[440px] text-[15px] leading-[1.7] text-muted">
              Orbit Runtime 是面向多租户的 AI Agent 运行时平台。把每一次"行动"放进显式状态机，把每一次"授权"交给可审计的策略引擎，让你的 Agent 真正落地到生产。
            </p>
            <div className="mt-7 flex items-center gap-3">
              <Button variant="primary" size="lg">开启一次 Run <ArrowRight size={14} /></Button>
              <Button variant="ghost" size="lg">查看工作空间</Button>
            </div>
            <ul className="mt-7 flex flex-wrap items-center gap-x-5 gap-y-2 text-[11px] text-muted-fg-4">
              {["SOC 2 Type II", "ISO 27001", "多租户隔离", "完整审计链路"].map((p) => (
                <li key={p} className="inline-flex items-center gap-1.5">
                  <Check size={11} className="text-success" /> {p}
                </li>
              ))}
            </ul>
          </div>

          <div>
            <RuntimeVisual
              meta="rt_01HX8F1"
              steps={[
                { label: "意图", detail: "自然语言 → Intent DSL", tone: "primary" },
                { label: "策略", detail: "OPA / Cedar 规则集", tone: "neutral" },
                { label: "授权", detail: "短时凭据 + 范围白名单", tone: "neutral" },
                { label: "执行", detail: "Skill Gateway 调用", tone: "success" },
                { label: "回执", detail: "Checkpoint + 审计", tone: "neutral" },
              ]}
            />
          </div>
        </div>
      </section>

      {/* Pillars */}
      <section id="pillars" className="mx-auto mt-24 max-w-[1200px] px-8">
        <h2 className="m-0 text-display-2 font-extrabold tracking-tighter3">四大支柱</h2>
        <p className="mt-2.5 max-w-[440px] text-[14px] text-muted">
          不是功能清单，是被反复验证过的设计约束。
        </p>
        <div className="mt-7 grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
          {[
            { k: "ISOLATE", c: "每个 Run 一个独立 Runtime：进程、凭据、网络、状态都物理隔离。" },
            { k: "AUTHORIZE", c: "策略引擎判别式授权。LLM 只翻译意图，决策永远不交给它。" },
            { k: "RECOVER", c: "每一次状态推进都写 Checkpoint。断电、误操作、误审批都可回滚。" },
            { k: "AUDIT", c: "Span × Checkpoint × Policy 三向交叉审计，6 个月可重放。" },
          ].map((p) => (
            <div key={p.k} className="rounded-lg border border-line bg-surface p-5 shadow-card">
              <span className="text-eyebrow font-extrabold uppercase tracking-wider text-primary">
                {p.k}
              </span>
              <p className="m-0 mt-3 text-[12px] leading-[1.7] text-muted-fg-2">{p.c}</p>
            </div>
          ))}
        </div>
      </section>

      {/* CTA */}
      <section className="mx-auto mt-24 max-w-[1200px] px-8 pb-24">
        <div className="rounded-xl border border-line bg-ink p-10 text-white shadow-runtimeDark">
          <h2 className="m-0 max-w-[480px] text-[32px] font-extrabold leading-[1.15] tracking-tighter3">
            开始在你的工作空间里 <span className="text-primary">跑一次</span>。
          </h2>
          <p className="mt-3 max-w-[420px] text-[13px] text-white/65">
            15 分钟接入，1 分钟跑通 hello-world。所有 Run 都可回放、可审计、可重写策略。
          </p>
          <div className="mt-5 flex gap-3">
            <Button variant="primary" size="lg">申请内测 <ArrowRight size={14} /></Button>
            <Button variant="dark" size="lg" className="bg-white/10 text-white">阅读架构白皮书</Button>
          </div>
        </div>
      </section>
    </div>
  );
}
