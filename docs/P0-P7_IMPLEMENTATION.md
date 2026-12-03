# P0–P7 implementation record

This document records the developer-preview acceptance baseline. It describes shipped behavior, not future production claims.

## P0 — durable multi-tenant foundation

- Docker Compose runs Web, Control API, Work Worker, Runtime Worker, PostgreSQL and MinIO.
- PostgreSQL is authoritative for identity, durable sessions, Work, DSH projections, credentials, organization, workspace metadata, plugins, checkpoints, policy, audit and usage.
- Tenant tables use forced RLS; workers claim with `FOR UPDATE SKIP LOCKED`, renewable leases and fencing tokens.
- Local JSON is an explicit development fallback. `orbit-import-json` provides an idempotent upgrade path.

## P1 — DSH as the Agent Kernel

- The dedicated Runtime Worker owns tenant/workspace-scoped DSH processes.
- DSH owns the live turn and raw JSONL journal; Orbit stores durable materialized events and runtime generations.
- Work Agent steps create/reuse DSH Sessions. A failed engine can be replaced using the engine-neutral `orbit.handoff/v1` manifest.

## P2 — central context and cloud workspace

- Tenant, Agent and Run workspaces are logical database records with explicit mounts.
- File and link inputs become immutable Resources with MIME type, SHA-256, schema and lineage; MinIO stores bodies and large outputs.
- Context Packages carry the minimum objective, constraints and Resource/Artifact references required to reconstruct a turn.

## P3 — unified plugin plane

- The registry models source, skill, renderer and sink manifests with schema, permissions, risk, version, cost and visibility.
- DSH Cordis tools search/invoke plugins, read Resources, discover/delegate Agents, exchange structured messages, submit Artifacts and report blockers.
- Orbit Broker owns authorization and side effects. Models never receive Docker, host or database credentials.

## P4 — selective recovery

- Every completed step has a Step Commit.
- Safe Checkpoints are created at approval and external side-effect boundaries rather than after every model token or internal thought.
- Pending/delivered receipts prevent ambiguous side-effect replay; skipped delivery does not claim a receipt.

## P5 — real Work lifecycle

- Prompt → DSH plugin-aware draft → editable/published immutable version → Resource binding → run → approval → delivery is implemented.
- Manual, five-field Cron and signed/replay-protected Webhook triggers are supported.
- The operating-report reference produces Markdown, CSV and Orbit dataset Artifacts from a sales CSV.

## P6 — position Agents and collaboration

- Department, Position, Agent Profile, Assignment, Collaboration Thread, Message and Context Package are tenant-scoped and persisted.
- Discovery filters by role, permission and load. Delegation enforces depth/participant limits and loop detection.
- Agent Center combines Work, DSH, Docker/plugin, approval, Artifact and collaboration projections.

## P7 — governance and operations

- Tenant Policy Bundles are versioned and reversible; the executor enforces plugin allowlists, maximum steps and configured run-cost limits.
- Usage ledger, audit events, distributed login throttling, exact-origin write protection and encrypted write-only model credentials are implemented.
- Compose health, backup and restore scripts are included.
- Full Go tests, TypeScript/Next production build, DSH doctor, npm production audit, PostgreSQL/MinIO integrations, service restart and browser E2E form the acceptance gate.

## Acceptance evidence (2026-08-21)

- A real Qwen-backed DSH planner searched the tenant plugin registry and produced the canonical five-step operating-report plan.
- WorkRun `wrun_c7d9f5741b82e8b8` executed DSH Session `session_8d5a2e444362dda8`, generation 1, with 66 centrally projected events.
- The run produced three MinIO Artifacts, paused for approval, completed after approval and survived full image rebuild/restart with the authenticated browser session intact.
- PostgreSQL authentication/Work RLS integration tests and MinIO round-trip tests passed; both npm production dependency audits reported zero vulnerabilities.

## Explicit non-claims

The open-source Compose edition is a production-shaped developer preview. Internet-facing deployments still require HTTPS, OIDC/SAML, MFA/account recovery, an organization-specific network policy, operational alerting and an external KMS. Signed third-party plugin publishing and full OTLP export are ecosystem/hardening work, not silently represented as complete here.
