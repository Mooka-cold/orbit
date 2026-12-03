# Architecture

## Ownership

Orbit Control Plane is authoritative for tenants, workspaces, users, Tasks, Runtime generations, policy, approvals, budgets, artifacts and the central durable projection of Session Events.

DeepSeek Harness is authoritative for one live agent's turn, step and tool-call lifecycle. DSH derives model history from its append-only Session Event Log. Orbit records the recoverable surface and lifecycle events without rewriting their runtime sequence; token-level `assistant/chunk` deltas stay in the tenant DSH journal instead of causing a central write per token.

The sandbox plane is authoritative for files and processes created during tool execution. A model runtime receives a capability to one sandbox; it never receives the Docker socket.

Codex App Server is one specialized coding runtime. In the personal MVP it is the default for `orbit_dev_agent`, but the Agent profile may select Claude Code or another registered coding Runtime and declare an ordered fallback. The local Codex Runner reuses the Mac user's existing login, while each `(tenant_id, run_id)` receives a detached Git worktree; the source checkout remains unchanged. Runtime-native threads are resumable implementation details, while Orbit stores the Git patch, step commit and approval as the portable source of truth. A centralized multi-tenant deployment must replace shared local logins with tenant-scoped credentials and runtime homes.

## Tenant runtime boundary

The local distribution uses process isolation:

```text
(tenant A, workspace 1) → DSH process A1 → Session A, Session B
(tenant A, workspace 2) → DSH process A2 → Session C
(tenant B, workspace 1) → DSH process B1 → Session D
```

The runtime key is `(tenant_id, workspace_id)`. Session identifiers are not authorization tokens. Every Repository and Controller method requires `tenant_id`; the API derives it exclusively from the authenticated HttpOnly session and ignores caller-supplied tenant headers.

Production authentication must replace the local header with a verified principal from an identity provider. A reverse proxy must remove caller-supplied identity headers before setting its own.

## Runtime protocol

The dedicated Runtime Worker launches the official `dsh-jsonrpc-agent` executable and initializes it over newline-delimited JSON-RPC. The process remains alive for later prompts. Orbit waits for the prompt's durable inbox receipt and the subsequent whole-agent `idle` status before completing an HTTP request.

Every durable DSH surface/lifecycle event is appended to Orbit with:

- Orbit sequence: contiguous order in the central Store
- runtime sequence: original DSH `seq`
- event type and lossless JSON data for the projected event
- Orbit recording time

The projection includes user/assistant messages, turn and step boundaries, request metadata, tool/todo events and terminal errors. DSH keeps the raw stream journal, including token deltas. This separation prevents write amplification while preserving the material needed for context rebuild and future cross-engine handoff.

DSH `0.1.0-rc.8` does not expose byte-for-byte persisted-process resume through its SDK server. Orbit therefore treats process loss as a new Runtime generation and rebuilds model context from the central Session projection, Context Package, Resource references, step commits and the latest safe Checkpoint. External side effects are protected by pending/delivered receipts and are never inferred from model text.

## Credential boundary

Orbit stores every model credential in a tenant-RLS PostgreSQL row keyed by `(tenant_id, provider)` and encrypts its payload with AES-256-GCM. The envelope binds tenant, provider and version as authenticated data. The API returns only metadata and a four-character key hint; no read-secret endpoint exists. The master key comes from `ORBIT_CREDENTIAL_MASTER_KEY` or the macOS Keychain launcher and is never stored beside ciphertext.

The Runtime Worker resolves a credential only for the requested tenant/provider. A DSH child starts from an environment allowlist containing basic process settings, its tenant paths, an internal broker endpoint and only that model credential. Database, signing, cloud and other tenant secrets are excluded. Saving, rotating or deleting a credential revokes that tenant's live DSH processes; the next request resolves the latest version.

The DSH profile exposes Orbit-controlled Cordis tools for plugin search/invocation, immutable Resource reads, Agent discovery/delegation and structured collaboration. It exposes no Docker socket, host filesystem or credential lookup. Side-effecting providers execute through Orbit Broker with a short-lived capability containing tenant, Run, plugin, argument hash, expiry and policy version.

## Persistence

Docker Compose uses PostgreSQL as the fact source for identity, Work, runtime projections, credentials, organization, workspace metadata, plugin manifests, checkpoints, policy, audit and usage. Tenant transactions set `orbit.tenant_id` and RLS provides a database-level boundary in addition to explicit tenant predicates. Workers claim Work with `FOR UPDATE SKIP LOCKED`, leases and monotonically increasing fencing tokens. MinIO owns Resource bodies, artifacts and snapshots. Atomically replaced JSON repositories remain available only when `ORBIT_DATABASE_URL` is absent, for focused development and unit tests.

Every production table includes `tenant_id` and forced PostgreSQL row-level security. Redis is intentionally absent from the first deployment baseline; PostgreSQL owns queueing, leases and trigger claims.

## Runtime adapters

Orbit is the durable enterprise collaboration control plane, not a coding-agent
implementation. Codex, DeepSeek Harness, Claude Code and future runtimes plug
into `internal/runtimeadapter` through a small engine-neutral contract:

- `Descriptor` exposes health, model, execution host and explicit capabilities.
- `Execute` accepts an Orbit-owned objective, context package, workspace and
  run identity, and returns artifacts plus the native runtime trace.
- Agent profiles store a preferred runtime and an ordered fallback list.
- Fallback is selected only before execution when a runtime is unavailable.
  Orbit never silently changes engines after a turn starts because the failed
  runtime may already have changed files or invoked tools.

Codex and DSH are in-process adapters over their existing worker protocols.
External workers (including Claude Code) can implement:

```text
GET  /v1/runtime/status?tenant_id=...&workspace_id=...
POST /v1/runtime/execute
Authorization: Bearer <deployment-scoped internal token>
```

Runtime sessions remain implementation details. Requirements, approvals,
artifacts, Git state, context packs and audit events remain owned by Orbit, so
a task can be handed to another engine without treating a vendor session as the
enterprise source of truth.

## Team memory and context assembly

Orbit owns organization memory; DSH, Codex and other engines only own the transient context of one live execution. The older per-Agent memory store remains a private preference/cache surface and is not a source of shared enterprise truth.

Team Memory uses four governed asset types: Chat, Wiki, CodeGraph and Skill. Every asset carries tenant/team scope, repository and branch scope, source Requirement/Run evidence, confidence, review state, version and validity timestamps. A task trajectory is only evidence. It becomes a reusable asset after extraction and review; candidates are never injected into an Agent prompt.

Before a Requirement starts development, Orbit applies ACL and scope filters, ranks only published/background assets relevant to the objective and repository, enforces item and token budgets, then persists an immutable `Memory Context Pack`. The same pack is included in the WorkRun input so DSH or Codex can consume it without owning it. Each selected asset produces a usage record with its selection reason, Requirement, Run and Context Pack identifiers.

When a development approval is accepted, Orbit creates idempotent Chat/Wiki candidates from the Requirement room, Run steps, artifacts and approval evidence. A reviewer can publish the candidate, retain it as non-authoritative background, or reject it. This forms the controlled loop: task → evidence → candidate → review → team asset → later task.

## Business task experience projection

`BusinessTask` is the user-facing aggregate for work accepted by an Agent. It does not replace `WorkRun`, `Approval`, `Artifact` or the DSH event journal. Instead, Orbit projects their business-relevant state into one tenant-scoped record and keeps the underlying identifiers as trace references.

The projection gives all roles one stable object and one detail URL:

- an employee sees the requested outcome, configuration state, current stage and deliverables;
- a team leader sees ownership, deadline, health, risks and intervention points;
- an auditor sees the same task plus approvals, immutable artifacts and technical trace references.

Existing Work runs are reconciled idempotently into Business tasks. New natural-language requests first create a `configuring` task and a configuration inbox item; subsequent guided configuration will bind the selected input/output plugins and publish a Work version. User inbox items are durable PostgreSQL records rather than ephemeral notifications.

## Tag-first Agent directory

An Agent is a first-class tenant object and does not require a Department or Position before it can work. Operators create an Agent with a name and composable discovery tags such as `orbit_dev_agent`, `orbit_pm_agent`, `orbit_test_agent`, domain tags such as `crm`, and capability hints such as `backend`.

Tags participate in Agent search, routing and delegation ranking. They never grant access by themselves: Skill authorization, data scope, budget and side-effect policy remain explicit policy decisions. Departments and Positions are optional governance overlays for enterprises that need reporting lines, budget ownership, SLA or reusable permission bundles.
