// Client for the Go control plane. Server Components forward the authenticated
// cookie; interactive components use the public browser API URL directly.

const BASE = process.env.ORBIT_API_URL || "http://localhost:8080";

export type RunState = "created" | "context_ready" | "policy_check" | "awaiting_approval" | "tool_executing" | "persisting_state" | "done" | "failed";

export type Span = {
  id: string;
  run_id: string;
  parent_span_id?: string;
  kind: string;
  state: RunState;
  input: unknown;
  output?: unknown;
  policy_decision_id?: string;
  tool_call_id?: string;
  started_at: string;
  finished_at?: string;
  latency_ms?: number;
  error?: string;
};

export type RunSummary = {
  run_id: string;
  agent_id: string;
  tool: string;
  intent_text: string;
  state: RunState;
  latency_ms: number;
  cost_usd: number;
  started_at: string;
  finished_at: string;
  error_text?: string;
};

export type RunDetail = {
  run_id: string;
  spans: Span[];
  count: number;
};

export type WorkRunSummary = {
  id: string;
  work_id: string;
  owner_agent_id: string;
  state: string;
  trigger_type: string;
  created_at: string;
  updated_at: string;
  error?: string;
  artifacts: Array<{ id: string; name: string; media_type: string }>;
};

export async function listWorkRuns(cookie?: string, agentID?: string): Promise<WorkRunSummary[]> {
  const query = agentID ? `?agent_id=${encodeURIComponent(agentID)}` : "";
  const response = await fetch(`${BASE}/api/work-runs${query}`, authInit(cookie));
  if (!response.ok) throw new Error(`listWorkRuns: ${response.status}`);
  return ((await response.json()) as { runs: WorkRunSummary[] }).runs;
}

export type Skill = {
  id?: string;
  name: string;
  side_effect: "read" | "write" | "external" | "destructive";
  display_name?: string;
  description?: string;
  version?: string;
  risk?: string;
  permissions?: string[];
  health?: string;
  builtin?: boolean;
};

export type CreateRunRequest = {
  intent: unknown;
  auto_approve?: boolean;
};

const authInit = (cookie?: string): RequestInit => ({ cache: "no-store", credentials: "include", headers: cookie ? { Cookie: cookie } : undefined });

export type BusinessTask = {
  id: string;
  team_id: string;
  team_name: string;
  title: string;
  objective: string;
  requester_user_id: string;
  owner_user_id?: string;
  owner_agent_id?: string;
  work_id?: string;
  current_run_id?: string;
  status: string;
  health: string;
  priority: string;
  current_stage?: string;
  attention_reason?: string;
  deadline_at?: string;
  sla_minutes: number;
  completion_criteria: unknown[];
  input_status: unknown;
  output_status: unknown;
  budget_usd: number;
  cost_usd: number;
  created_at: string;
  updated_at: string;
  finished_at?: string;
};

export type InboxItem = {
  id: string;
  task_id: string;
  task_title: string;
  type: string;
  title: string;
  detail: string;
  impact: string;
  action_label: string;
  state: string;
  priority: string;
  due_at?: string;
  created_at: string;
  completed_at?: string;
};

export type BusinessHome = {
  role_label: string;
  metrics: {
    total: number;
    completed: number;
    running: number;
    waiting_for_me: number;
    at_risk: number;
    failed: number;
    on_time_numerator: number;
    on_time_denominator: number;
    cost_usd: number;
  };
  attention: InboxItem[];
  recent_tasks: BusinessTask[];
};

export type BusinessTaskDetail = {
  task: BusinessTask;
  steps: Array<{ id: string; name: string; kind: string; capability?: string; state: string; error?: string; started_at?: string; finished_at?: string }>;
  artifacts: Array<{ id: string; name: string; media_type: string; size: number; sha256: string; created_at: string }>;
  events: Array<{ id: string; type: string; from_status?: string; to_status?: string; actor_type: string; actor_id?: string; summary: string; created_at: string }>;
  approval_id?: string;
  approval_state?: string;
  run_error?: string;
};

export type Requirement = {
  id: string;
  team_id: string;
  title: string;
  objective: string;
  brief: { problem?: string; users?: string[]; scope?: string[]; acceptance?: string[]; constraints?: string[] };
  initiator_type: "human" | "agent" | "system";
  initiator_id: string;
  status: string;
  health: string;
  priority: string;
  current_stage: string;
  attention_reason?: string;
  deadline_at?: string;
  budget_usd: number;
  cost_usd: number;
  created_at: string;
  updated_at: string;
  completed_at?: string;
};

export type RequirementParticipant = { type: "human"|"agent"|"system"; id: string; display_name: string; role: string; state: string; joined_at: string };
export type RequirementMessage = { id: string; thread_id: string; type: string; sender_type: "human"|"agent"|"system"; sender_id: string; sender_name: string; content: string; reply_to_id?: string; payload: unknown; created_at: string };
export type RequirementTask = { id: string; requirement_id: string; parent_task_id?: string; title: string; description: string; type: string; state: string; assignee_type?: string; assignee_id?: string; dependency_ids: string[]; created_at: string; updated_at: string; completed_at?: string };
export type TeamMemoryState = "candidate"|"published"|"background"|"rejected"|"expired";
export type TeamMemoryAsset = { id:string; team_id:string; type:"chat"|"wiki"|"code_graph"|"skill"; title:string; summary:string; content:string; state:TeamMemoryState; confidence:"strong"|"weak"|"background"; project_id?:string; repository?:string; branch?:string; path_scopes:string[]; tags:string[]; source_requirement_id?:string; source_run_id?:string; evidence:unknown; version:number; last_verified_at?:string; created_by:string; reviewed_by?:string; review_note?:string; created_at:string; updated_at:string };
export type MemoryContextPack = { id:string; team_id:string; requirement_id:string; run_id?:string; context_version:number; objective:string; assets:Array<{id:string;type:string;title:string;summary:string;content:string;confidence:string;repository?:string;branch?:string;source_run_id?:string;evidence?:unknown;selection_reason:string}>; created_at:string };
export type RequirementDetail = {
  requirement: Requirement;
  thread: { id: string; requirement_id: string; title: string; status: string; summary: string; context_version: number; participants: RequirementParticipant[]; messages: RequirementMessage[]; created_at: string; updated_at: string };
  tasks: RequirementTask[];
  execution?: { run_id: string; work_id: string; state: string; error?: string; updated_at: string };
  agent_turn?: { id: string; requirement_id: string; thread_id: string; user_message_id: string; session_id?: string; state: "queued"|"running"|"completed"|"failed"; attempt: number; error?: string; created_at: string; updated_at: string; finished_at?: string };
  memory_pack?: MemoryContextPack | null;
  memory_preview?: MemoryContextPack | null;
  memory_candidates?: TeamMemoryAsset[];
};

export async function listRequirements(cookie?: string): Promise<Requirement[]> {
  const response = await fetch(`${BASE}/api/requirements`, authInit(cookie));
  if (!response.ok) throw new Error(`listRequirements: ${response.status}`);
  return ((await response.json()) as { requirements: Requirement[] }).requirements;
}

export async function getRequirement(id: string, cookie?: string): Promise<RequirementDetail> {
  const response = await fetch(`${BASE}/api/requirements/${encodeURIComponent(id)}`, authInit(cookie));
  if (!response.ok) throw new Error(`getRequirement: ${response.status}`);
  return response.json();
}

export type RequirementDeliveryStage = {
  id: string; name: string; role: string; agent_id: string; agent_name: string;
  state: string; attempt: number; engine?: string; session_id?: string;
  error?: string; output?: unknown; started_at?: string; finished_at?: string;
};
export type RequirementDelivery = {
  run: (WorkRunSummary & { approval_id?: string; input?: unknown }) | null;
  approval?: { id: string; state: string; reason: string; decision_note?: string } | null;
  checkpoints: Array<{ id: string; kind: string; reason: string; safe_to_resume: boolean; created_at: string }>;
  acceptance: string[];
  stages: RequirementDeliveryStage[];
  artifacts: Array<{ id: string; name: string; media_type: string; size: number; sha256: string; created_at: string }>;
  recovery: { can_retry: boolean; reason: string; completed_steps: number; next_step?: string };
  ready: boolean;
};

// PostgreSQL JSON aggregates and older Workers may encode empty lists as null.
// Default missing recovery facts conservatively so an incomplete payload never
// enables retry or acceptance in the requirement room.
export function normalizeRequirementDelivery(value: unknown): RequirementDelivery {
  const data = value && typeof value === "object" && !Array.isArray(value) ? value as Partial<RequirementDelivery> : {};
  return {
    ...data,
    run: data.run || null,
    approval: data.approval || null,
    acceptance: Array.isArray(data.acceptance) ? data.acceptance.filter(item => typeof item === "string") : [],
    stages: Array.isArray(data.stages) ? data.stages : [],
    artifacts: Array.isArray(data.artifacts) ? data.artifacts : [],
    checkpoints: Array.isArray(data.checkpoints) ? data.checkpoints : [],
    recovery: {
      can_retry: data.recovery?.can_retry === true,
      reason: typeof data.recovery?.reason === "string" ? data.recovery.reason : "恢复信息暂未提供。",
      completed_steps: typeof data.recovery?.completed_steps === "number" ? data.recovery.completed_steps : 0,
      next_step: data.recovery?.next_step,
    },
    ready: data.ready === true,
  };
}

export async function getRequirementDelivery(id: string, cookie?: string): Promise<RequirementDelivery> {
  const response = await fetch(`${BASE}/api/requirements/${encodeURIComponent(id)}/delivery`, authInit(cookie));
  if (!response.ok) throw new Error(`getRequirementDelivery: ${response.status}`);
  return normalizeRequirementDelivery(await response.json());
}

export async function previewRequirementMemoryPack(id: string, cookie?: string): Promise<MemoryContextPack> {
  const response = await fetch(`${BASE}/api/requirements/${encodeURIComponent(id)}/memory-pack`, authInit(cookie));
  if (!response.ok) throw new Error(`previewRequirementMemoryPack: ${response.status}`);
  return response.json();
}

export async function listTeamMemory(cookie?: string, state?: TeamMemoryState): Promise<TeamMemoryAsset[]> {
  const query = state ? `?state=${encodeURIComponent(state)}` : "";
  const response = await fetch(`${BASE}/api/team-memory${query}`, authInit(cookie));
  if (!response.ok) throw new Error(`listTeamMemory: ${response.status}`);
  return ((await response.json()) as { assets: TeamMemoryAsset[] }).assets;
}

export async function getBusinessHome(cookie?: string): Promise<BusinessHome> {
  const response = await fetch(`${BASE}/api/home`, authInit(cookie));
  if (!response.ok) throw new Error(`getBusinessHome: ${response.status}`);
  return response.json();
}

export async function listBusinessTasks(cookie?: string, status?: string): Promise<BusinessTask[]> {
  const query = status ? `?status=${encodeURIComponent(status)}` : "";
  const response = await fetch(`${BASE}/api/business-tasks${query}`, authInit(cookie));
  if (!response.ok) throw new Error(`listBusinessTasks: ${response.status}`);
  return ((await response.json()) as { tasks: BusinessTask[] }).tasks;
}

export async function getBusinessTask(id: string, cookie?: string): Promise<BusinessTaskDetail> {
  const response = await fetch(`${BASE}/api/business-tasks/${encodeURIComponent(id)}`, authInit(cookie));
  if (!response.ok) throw new Error(`getBusinessTask: ${response.status}`);
  return response.json();
}

export async function listInbox(cookie?: string, state = "open"): Promise<InboxItem[]> {
  const response = await fetch(`${BASE}/api/inbox?state=${encodeURIComponent(state)}`, authInit(cookie));
  if (!response.ok) throw new Error(`listInbox: ${response.status}`);
  return ((await response.json()) as { items: InboxItem[] }).items;
}

export async function listRuns(cookie?: string, agentID?: string): Promise<RunSummary[]> {
	const query = agentID ? `?agent_id=${encodeURIComponent(agentID)}` : "";
	const r = await fetch(`${BASE}/api/runs${query}`, authInit(cookie));
  if (!r.ok) throw new Error(`listRuns: ${r.status}`);
  const data = (await r.json()) as { runs: RunSummary[] };
  return data.runs;
}

export async function getRun(id: string, cookie?: string): Promise<RunDetail> {
	const r = await fetch(`${BASE}/api/runs/${id}`, authInit(cookie));
  if (!r.ok) throw new Error(`getRun ${id}: ${r.status}`);
  return (await r.json()) as RunDetail;
}

export async function listSkills(cookie?: string): Promise<Skill[]> {
  const r = await fetch(`${BASE}/api/skills`, authInit(cookie));
  if (!r.ok) throw new Error(`listSkills: ${r.status}`);
  const data = (await r.json()) as { skills: Skill[] };
  return data.skills;
}

export type MemoryState = "active" | "review" | "compressed" | "expired" | "erased";

export type MemoryRecord = {
  id: string;
  agent_id: string;
  content: string;
  source_run: string;
  state: MemoryState;
  created_at: string;
  expires_at?: string;
  erased_at?: string;
  recall_locked_at?: string;
};

export type RunStats = {
  total: number;
  done: number;
  failed: number;
  awaiting_approval: number;
  in_progress: number;
};

export type AgentView = {
  agent_id: string;
  name: string;
  description: string;
  status: string;
  runs: RunStats;
  last_active?: string;
  in_flight_run_id?: string;
  in_flight_state?: string;
  in_flight_age_sec?: number;
  memory_by_state: Partial<Record<MemoryState, number>>;
  memory_total: number;
};

export type AgentMemoryPayload = {
  agent_id: string;
  records: MemoryRecord[];
  count: number;
  count_by_state: Partial<Record<MemoryState, number>>;
  isolation_note: string;
};

export async function listAgents(cookie?: string): Promise<AgentView[]> {
	const r = await fetch(`${BASE}/api/agents`, authInit(cookie));
  if (!r.ok) throw new Error(`listAgents: ${r.status}`);
  const data = (await r.json()) as { agents: AgentView[] };
  return data.agents;
}

export async function getAgent(id: string, cookie?: string): Promise<AgentView> {
	const r = await fetch(`${BASE}/api/agents/${id}`, authInit(cookie));
  if (!r.ok) throw new Error(`getAgent ${id}: ${r.status}`);
  return (await r.json()) as AgentView;
}

export async function getAgentMemory(id: string, cookie?: string): Promise<AgentMemoryPayload> {
	const r = await fetch(`${BASE}/api/agents/${id}/memory`, authInit(cookie));
  if (!r.ok) throw new Error(`getAgentMemory ${id}: ${r.status}`);
  return (await r.json()) as AgentMemoryPayload;
}

export async function createRun(req: CreateRunRequest): Promise<RunDetail> {
  const r = await fetch(`${BASE}/api/runs`, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
    cache: "no-store",
  });
  const data = await r.json();
  return data as RunDetail;
}

export async function checkHealth(): Promise<boolean> {
  try {
    const r = await fetch(`${BASE}/api/health`, { cache: "no-store" });
    return r.ok;
  } catch {
    return false;
  }
}

export type AgentTaskState = "planning" | "queued" | "running" | "paused" | "completed" | "failed";
export type AgentTaskStep = {
  index: number;
  command: string;
  state: "pending" | "running" | "completed" | "failed";
  output?: string;
  exit_code?: number;
  error?: string;
  started_at?: string;
  finished_at?: string;
};
export type AgentTask = {
  id: string;
  prompt: string;
  planned_by: string;
  state: AgentTaskState;
  steps: AgentTaskStep[];
  created_at: string;
  updated_at: string;
  error?: string;
};

export type Tenant = {
  id: string;
  name: string;
  isolation_mode: "process" | "logical" | "dedicated";
  created_at: string;
};

export type CredentialMetadata = {
  provider: string;
  label: string;
  base_url: string;
  model: string;
  key_hint: string;
  version: number;
  created_at: string;
  updated_at: string;
};

export type RuntimeEvent = {
  seq: number;
  runtime_seq?: number;
  type: string;
  data: unknown;
  recorded_at: string;
};

export type RuntimeSessionState = "created" | "starting" | "running" | "idle" | "failed" | "runtime_unavailable";

export type RuntimeSession = {
  id: string;
  tenant_id: string;
  workspace_id: string;
  agent_id: string;
  title: string;
  model: string;
  state: RuntimeSessionState;
  runtime_generation: number;
  events: RuntimeEvent[];
  last_response?: string;
  error?: string;
  created_at: string;
  updated_at: string;
};

export type RuntimeStatus = {
  state: "unconfigured" | "stopped" | "starting" | "ready" | "degraded";
  tenant_id: string;
  workspace_id: string;
  provider: string;
  model: string;
  pid?: number;
  generation: number;
  started_at?: string;
  last_error?: string;
  pinned_dsh: string;
};

export type RuntimeAdapterDescriptor = {
  id: "codex" | "deepseek-harness" | "claude-code" | string;
  display_name: string;
  state: "ready" | "on_demand" | "degraded" | "unconfigured";
  version?: string;
  model?: string;
  execution_host?: string;
  auth_mode?: string;
  capabilities: {
    planning: boolean;
    coding: boolean;
    tool_use: boolean;
    file_write: boolean;
    shell: boolean;
    resume: boolean;
    streaming: boolean;
    native_approval: boolean;
  };
  last_error?: string;
};
