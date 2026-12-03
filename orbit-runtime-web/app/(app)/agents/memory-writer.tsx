"use client";

// MemoryWriter is the agent's self-write UI surface. The textarea below is
// not a "comment" — it is the LLM's self-summarization in human-readable
// form. Submitting it produces a POST /api/agents/{id}/memory call with the
// X-Actor-AgentID header set to the agent's own id (immutable here, never
// user-editable). The form is the only legal entry point for a record to
// land in that agent's memory bucket.
//
// On success, the page is re-rendered (router.refresh) so the new record
// shows up at the top of the list with state=active, and a success chip
// with the record id appears for 5 seconds. On failure, a sticky banner at
// the top of the card surfaces the error — never hidden below the fold.

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { CheckCircle2, Loader2, Sparkles, AlertTriangle } from "lucide-react";

const API_BASE =
  process.env.NEXT_PUBLIC_ORBIT_API_URL || "http://localhost:8080";

const MIN_CONTENT_BYTES = 20;

type Props = {
  agentID: string;
  agentName: string;
};

export function MemoryWriter({ agentID, agentName }: Props) {
  const router = useRouter();
  const [content, setContent] = useState("");
  const [sourceRun, setSourceRun] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [success, setSuccess] = useState<string | null>(null);
  const [pending, startTransition] = useTransition();

  const tooShort = content.trim().length > 0 && content.trim().length < MIN_CONTENT_BYTES;

  function submit() {
    setError(null);
    setSuccess(null);
    const trimmed = content.trim();
    if (!trimmed) {
      setError("内容不能为空。");
      return;
    }
    if (trimmed.length < MIN_CONTENT_BYTES) {
      setError(`内容过短（${trimmed.length} / ${MIN_CONTENT_BYTES} 字节）。一句话的 LLM 总结太薄——写入审计后无法被未来的你理解。`);
      return;
    }
    startTransition(async () => {
      try {
		const r = await fetch(`${API_BASE}/api/agents/${agentID}/memory`, {
		  method: "POST",
		  credentials: "include",
          headers: {
            "Content-Type": "application/json",
            // Hardcoded: this is the agent's self-write. The UI does not
            // expose any way to override the actor id. That is the point.
            "X-Actor-AgentID": agentID,
          },
          body: JSON.stringify({
            content: trimmed,
            source_run: sourceRun.trim(),
          }),
        });
        if (!r.ok) {
          const body = await r.json().catch(() => ({ error: r.statusText }));
          throw new Error(body.error || `HTTP ${r.status}`);
        }
        const data = await r.json();
        const memID = data?.record?.id ?? "mem_?";
        setSuccess(`${memID} · state=active`);
        setContent("");
        setSourceRun("");
        // Force the Server Component to re-fetch the memory list.
        router.refresh();
        // Auto-clear success chip after 5s so it doesn't accumulate.
        setTimeout(() => setSuccess(null), 5000);
      } catch (e) {
        setError(e instanceof Error ? e.message : "unknown error");
      }
    });
  }

  return (
    <div className="rounded-md border-2 border-coral/30 bg-warm-alt p-3">
      {/* Error banner — top of card, always visible regardless of scroll */}
      {error ? (
        <div
          role="alert"
          className="mb-3 flex items-start gap-2 rounded-md border border-danger/40 bg-danger/5 p-2 text-[11px] text-danger"
        >
          <AlertTriangle size={12} className="mt-0.5 shrink-0" />
          <span className="flex-1 leading-relaxed">
            <span className="font-bold">提交失败：</span>
            {error}
          </span>
          <button
            onClick={() => setError(null)}
            className="ml-1 text-[10px] text-danger/70 hover:text-danger"
            aria-label="dismiss"
          >
            ✕
          </button>
        </div>
      ) : null}

      {/* Success chip — appears on top after a successful write */}
      {success ? (
        <div
          role="status"
          className="mb-3 flex items-center gap-2 rounded-md border border-success/40 bg-success/5 p-2 text-[11px] text-success"
        >
          <CheckCircle2 size={12} className="shrink-0" />
          <span className="font-bold">已写入：</span>
          <span className="font-mono text-[10px]">{success}</span>
        </div>
      ) : null}

      <div className="flex items-center gap-2">
        <span className="inline-flex h-6 w-6 items-center justify-center rounded-md bg-coral text-white">
          <Sparkles size={12} />
        </span>
        <span className="text-[12px] font-bold text-ink">
          {agentName} 自我总结
        </span>
        <span className="ml-auto text-[10px] text-muted-fg-4">
          写入者：{agentID}（不可改）
        </span>
      </div>
      <p className="m-0 mt-1 text-[10px] text-muted-fg-4">
        这条记录将以 <span className="font-mono">{agentID}</span> 的身份写入自己的私有记忆，<br />
        其它 Agent <span className="font-mono text-danger">永远看不到</span>。
      </p>
      <textarea
        value={content}
        onChange={(e) => setContent(e.target.value)}
        rows={3}
        minLength={MIN_CONTENT_BYTES}
        placeholder={`至少 ${MIN_CONTENT_BYTES} 字节。例：本周与 customer 沟通时发现 X 信号，建议在 v0.5 中加入 Y 预检。`}
        disabled={pending}
        className={[
          "mt-2 w-full resize-none rounded-md border bg-white p-2 text-[12px] leading-relaxed text-ink placeholder:text-muted-fg-4 focus:outline-none disabled:opacity-50",
          tooShort ? "border-danger/60 focus:border-danger" : "border-line focus:border-coral",
        ].join(" ")}
      />
      <div className="mt-2 flex items-center gap-2">
        <input
          type="text"
          value={sourceRun}
          onChange={(e) => setSourceRun(e.target.value)}
          placeholder="source_run（可选，如 run_01J4K0）"
          disabled={pending}
          className="flex-1 rounded-md border border-line bg-white px-2 py-1 font-mono text-[10px] text-ink placeholder:text-muted-fg-4 focus:border-coral focus:outline-none disabled:opacity-50"
        />
        <button
          onClick={submit}
          disabled={pending || tooShort || !content.trim()}
          className="inline-flex items-center gap-1.5 rounded-md bg-coral px-3 py-1 text-[11px] font-bold text-white transition-opacity disabled:opacity-40"
        >
          {pending ? <Loader2 size={11} className="animate-spin" /> : <Sparkles size={11} />}
          {pending ? "提交中" : "写入记忆"}
        </button>
      </div>
      {tooShort ? (
        <p className="m-0 mt-1 text-[10px] text-danger">
          ⚠ 当前 {content.trim().length} / {MIN_CONTENT_BYTES} 字节 · 后端将拒绝过短内容
        </p>
      ) : null}
    </div>
  );
}
