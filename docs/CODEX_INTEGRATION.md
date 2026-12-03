# Orbit Dev Agent and Codex App Server

Orbit integrates Codex as a governed software-engineering engine, not as a second general chat surface. Orbit owns tenant identity, the Work state machine, assignment, approval, context packages, artifacts and audit. Codex owns one resumable coding thread inside one isolated Git worktree.

## Why App Server

The runtime worker uses `codex app-server` because Orbit needs the complete thread and turn lifecycle, structured item events, resumable thread identifiers and explicit approval handling. A `codex exec --json` adapter remains a viable fallback, but its process-oriented contract is less suitable for a durable multi-engine platform. The implementation is hidden behind `codexapp.Runtime`, so another Codex driver or coding engine can be added without changing Work.

## Execution flow

1. An administrator opens `/models` and confirms that Codex App Server is ready.
2. “Create Orbit Dev Agent” idempotently provisions the R&D department, software-engineer position, Codex AgentProfile and its Orbit workspace metadata.
3. A user submits a development objective from the same page.
4. Orbit creates and publishes a two-step Work: `Codex implementation and tests`, followed by `human patch review`.
5. The Work Worker claims the run using the existing PostgreSQL lease and fencing token.
6. The Control API resolves `AgentProfile.engine=codex` and forwards a minimal execution package to the authenticated Mac Runner.
7. The Mac Runner creates branch `orbit/<tenant_id>/<run_id>` and a linked Git worktree, starts App Server with the existing local Codex login, creates or resumes a thread, and starts a coding turn.
8. The resulting binary-safe Git patch is saved as `codex.patch` in the tenant artifact store. Orbit pauses at the human approval step.

Codex thread IDs accelerate continuation but are not Orbit's fact source. The Run input, completed step commits, base repository state, patch artifact and approval state are sufficient to reconstruct or hand off the work.

## Security boundary

- App Server receives an allowlisted environment and, in the personal MVP, reuses the local user's `CODEX_HOME`.
- The coding turn uses `workspace-write`, `approvalPolicy=never` and network disabled.
- Each Run uses its own `orbit/<tenant>/<run>` branch and linked Git worktree; the source checkout is not edited directly.
- Codex receives no PostgreSQL, MinIO, Qwen, signing or Docker Socket credentials.
- Codex may prepare a patch, but cannot merge, push or deploy through this integration.
- A human approval follows every development turn in the MVP.

The personal MVP deliberately supports one trusted Mac user and one source repository. A centralized multi-tenant release must switch back to tenant-specific `CODEX_HOME` directories and replace the local checkout with a tenant-authorized repository connector and short-lived checkout capability.

## Configuration

For the personal Mac MVP, run `make run-codex`. The host Runner reuses the existing `~/.codex` ChatGPT login, creates one isolated Git worktree per run under `~/.orbit/codex-runner`, and exposes only Orbit's bearer-authenticated internal execution API. Docker Desktop reaches it through `host.docker.internal:8091`; no OpenAI API key is copied into a container. Every Agent tagged `orbit_dev_agent` is forced onto this local Codex route.

The tenant API-key mode remains available for a later centralized deployment. In that mode, Orbit stores the key in the tenant-RLS credential vault and gives each tenant a separate `CODEX_HOME`.

## Internal API

- `GET /internal/codex/status`
- `POST /internal/codex/execute`
- `GET /api/codex/status`
- `POST /api/agents/orbit-dev`
- `POST /api/agents/orbit-dev/tasks`

The internal routes require the deployment-scoped runtime bearer token. Public routes derive the tenant exclusively from the authenticated Orbit session.
