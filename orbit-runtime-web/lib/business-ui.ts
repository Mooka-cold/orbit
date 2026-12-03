export const TASK_STATUS: Record<string, string> = {
  configuring: "配置中", waiting_confirmation: "待确认", queued: "已排队", running: "进行中",
  waiting_me: "等待我", waiting_others: "等待他人", at_risk: "有风险", completed: "已完成",
  rejected: "未通过", failed: "失败", cancelled: "已取消",
};
export const HEALTH_LABEL: Record<string, string> = { normal: "正常", attention: "需关注", high_risk: "高风险" };
export function statusTone(status: string): "success" | "warning" | "danger" | "primary" | "muted" {
  if (status === "completed") return "success"; if (status === "failed" || status === "rejected") return "danger";
  if (status === "waiting_me" || status === "at_risk") return "warning"; if (status === "running") return "primary"; return "muted";
}
export function healthTone(health: string): "success" | "warning" | "danger" { if (health === "normal") return "success"; return health === "high_risk" ? "danger" : "warning"; }
export function relativeTime(iso?: string): string { if (!iso) return "—"; const seconds=Math.max(0,Math.floor((Date.now()-new Date(iso).getTime())/1000)); if(seconds<60)return `${seconds} 秒前`;if(seconds<3600)return `${Math.floor(seconds/60)} 分钟前`;if(seconds<86400)return `${Math.floor(seconds/3600)} 小时前`;return `${Math.floor(seconds/86400)} 天前`; }
export function deadlineText(iso?: string): string { if(!iso)return "未设置";const remaining=new Date(iso).getTime()-Date.now();return remaining<0?`截止于 ${relativeDuration(-remaining)}前`:`剩余 ${relativeDuration(remaining)}`; }
function relativeDuration(ms:number):string{const minutes=Math.max(1,Math.round(ms/60000));if(minutes<60)return `${minutes} 分钟`;if(minutes<1440)return `${Math.round(minutes/60)} 小时`;return `${Math.round(minutes/1440)} 天`;}
