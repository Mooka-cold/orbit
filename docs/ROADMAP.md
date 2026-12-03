# Orbit delivery status

This file separates shipped behavior from the longer product direction.

## Implemented

- Compose topology: Web, Control API, independent Worker, PostgreSQL and MinIO.
- PostgreSQL Work/Auth repositories, RLS policies, durable login sessions, immutable Work versions, Run/Step/Approval/Artifact records.
- PostgreSQL queue claims with `FOR UPDATE SKIP LOCKED`, leases, heartbeats and fencing-token rejection.
- Work Center flow for the operating-report reference: Prompt draft, publish, CSV validation, anomaly evidence, Markdown/CSV artifacts, approval and delivery step.
- Signed inbound Webhook triggers with five-minute replay windows, body HMAC verification and required event idempotency keys.
- Persistent Skill Registry with HTTP/CSV/anomaly/Webhook manifests and argument-bound five-minute Capability Tokens.
- Department, Position, Agent Profile, Assignment, structured collaboration Thread/Message, maximum depth/participants, and tenant filtering.
- Agent Center projection of owned Work and delivery state.
- Explicit Demo Mode; normal production start does not inject fake Runs or memory.
- PostgreSQL/MinIO integration tests, browser E2E and zero known high-severity npm production vulnerabilities.
- PostgreSQL-authoritative DSH Session/Event projections, encrypted model credentials, organization snapshots, plugin manifests, context packages, checkpoints, side-effect receipts, policy versions and usage records.
- Cloud-style tenant/agent/run workspaces with immutable file/link Resources, schemas, hashes, lineage and MinIO-backed outputs.
- Separate DSH Runtime Worker. Work Agent steps create or reuse DSH Sessions and retain runtime generation metadata.
- Cordis adapters for plugin search/invocation, Resource reads, Agent discovery/delegation, collaboration messages, Artifact submission and blocker reporting.
- Selective checkpoints at approval and side-effect boundaries, per-step commits, delivery receipts, and `orbit.handoff/v1` manifests for Codex or another engine.
- Cron scheduler with PostgreSQL row locking and signed, replay-protected Webhook triggers.
- Versioned tenant Policy Bundles, plugin allowlists, run/step budgets, usage ledger, audit events and distributed login throttling.
- Backup, restore and health-check scripts for the Compose distribution.

## Production hardening still required

- HTTP and Webhook outbound enforcement includes private-address blocking, timeout, signatures and idempotency receipts. A tenant administrator UI for domain allowlists and signature rotation is still required.
- DSH live JSONL journals remain the source for token deltas; PostgreSQL stores durable materialized events. Automatic reconstruction starts a new runtime generation from the central context package rather than pretending to resume an upstream process byte-for-byte.
- Local JSON repositories are retained only as explicit development/test fallbacks. Historical installations should export through the API before switching to PostgreSQL; a general importer for every early prototype shape is not provided.
- Email/password sessions, exact-origin write protection and distributed throttling are suitable for the local distribution. Internet-facing deployments still need HTTPS, OIDC/SAML, MFA and account recovery.
- Structured logs, audit events and usage ledgers ship now. OTLP trace/metric export, dashboards and alerts are not bundled yet.
- Built-in plugins are governed and persisted. A signed third-party Plugin SDK, trust store and marketplace workflow remain ecosystem work.
- Hard concurrent-model-call and token accounting requires provider-specific usage adapters; current enforcement covers configured run cost, step count and plugin allowlists.
