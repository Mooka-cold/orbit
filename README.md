# Orbit Runtime

Orbit Runtime is an open-source, multi-tenant work and agent collaboration platform for small and growing businesses. Orbit owns the enterprise control plane, durable Work state, policy and audit, while replaceable Runtime Adapters connect Codex, DeepSeek Harness, Claude Code-compatible workers and future agents.

> Status: developer preview. Local tenant login, multi-tenant boundaries and DSH integration are real and tested. Review [SECURITY.md](SECURITY.md) before exposing Orbit to a network.

## Why Orbit

Most agent harnesses are designed for one developer on one machine. Small businesses need a product that can run continuously while keeping customers, workspaces, credentials, costs and audit trails separate. Orbit makes those concerns first-class without hiding the underlying agent runtime.

## Architecture

```text
Web ── Control API ── PostgreSQL (RLS, queue, context, policy)
             │                    │
             │                 Work Worker ── governed plugins
             │                    │
             ├── Runtime Registry ── capability routing + safe pre-run fallback
             ├── DSH Worker ── tenant-scoped general-agent kernels
             ├── Codex / Claude Code Workers ── isolated Git worktrees
             └── MinIO ── resources, artifacts and snapshots
```

DSH owns a live general-agent loop; Codex or another coding Runtime owns one live coding turn. Orbit owns tenant identity, durable business state, runtime routing, patches and the portable record needed for cross-engine handoff. Runtime fallback occurs only before execution; a failed engine is never silently replaced after it may have produced side effects. See [docs/CODEX_INTEGRATION.md](docs/CODEX_INTEGRATION.md) for the local Codex Runner design.

See [docs/architecture.md](docs/architecture.md) for ownership and trust boundaries and [docs/P0-P7_IMPLEMENTATION.md](docs/P0-P7_IMPLEMENTATION.md) for the shipped milestone map and acceptance evidence.

## Quick start

Prerequisites:

- Go 1.22+
- Node.js 22.19+ or 24+
- Docker Desktop for sandboxed task execution

Install the pinned DSH runtime and web dependencies:

```bash
make setup
make doctor
```

Copy the environment template and create the local encryption master key:

```bash
cp .env.example .env
openssl rand -base64 32
```

Put the generated value in `ORBIT_CREDENTIAL_MASTER_KEY`. Start Orbit, then add each tenant's Qwen key in the write-only credential UI. `.env` is ignored by Git.

Production-shaped local start:

```bash
make compose-up
make run-codex
```

`make run-codex` runs on the Mac rather than in Docker and reuses the account shown by `codex login status`. Keep that process running while development Agents work. The Models page should show `local_mac` and `local_codex_login`; no OpenAI API key is copied into Orbit.

For an early JSON-based installation, back up first and run the idempotent importer once with `ORBIT_DATABASE_URL` and `ORBIT_CREDENTIAL_MASTER_KEY` set:

```bash
make import-json
```

Open:

- First-time tenant login: <http://localhost:3000/login>
- Work Center: <http://localhost:3000/works>
- Agent Center with Work + Orbit + DSH traces: <http://localhost:3000/agents>
- Organization and position Agents: <http://localhost:3000/organization>
- Agent Runtime Hub: <http://localhost:3000/runtime>
- Tenant model credentials: <http://localhost:3000/models>
- API health: <http://localhost:8080/api/health>

The included macOS launcher keeps both the encryption master key and the one-time Qwen import key in Keychain: `orbit-runtime/scripts/run-runtime-qwen.sh`.

## Safe defaults

- Every protected request derives tenant identity from an HttpOnly login session. Caller-supplied tenant headers are ignored.
- Passwords are stored as salted PBKDF2-HMAC-SHA256 hashes; session tokens are random and only their digests are retained server-side.
- The first installation creates no default password. The operator initializes the first platform administrator in `/login`.
- Cross-tenant Session lookup returns `404`, not another tenant's data.
- Each tenant workspace receives a separate long-lived DSH process and storage root.
- The DSH child receives an allowlisted environment instead of inheriting server secrets.
- Tenant model keys are write-only through the API and encrypted at rest with AES-256-GCM; the master key is never stored beside ciphertext.
- Qwen uses DSH's pinned generic OpenAI-compatible adapter with an explicit Qwen thinking dialect and bounded output.
- DSH discovers sources, skills, renderers, sinks and collaborators through Orbit Broker tools. Shell, Docker, host files and unrelated credentials are not exposed.
- Short-lived broker capabilities bind tenant, run, plugin, argument hash, expiry and policy version.
- Work claims use PostgreSQL `FOR UPDATE SKIP LOCKED`, renewable leases and fencing tokens.
- Reports and CSV outputs are stored in MinIO and downloaded through tenant-authorized API routes.
- Docker task containers have no network, a read-only root, dropped capabilities and resource limits.
- DSH is pinned to `0.1.0-rc.8` and upstream commit `141eb6fef83422698aef7a981029e843e8161534`.
- `orbit_dev_agent` defaults to Codex but can select another registered coding Runtime and an ordered fallback. Each coding Run uses an isolated workspace and mandatory patch review.

## Repository layout

```text
orbit-runtime/       Go control plane, tenant store, DSH process pool, task worker
orbit-dsh-runtime/   pinned official DSH JSON-RPC composition
orbit-runtime-web/   Next.js product interface
docs/                architecture and operating guidance
```

## Verification

For a development requirement, open its requirement room, confirm one testable
acceptance criterion per line, then start team delivery. Orbit assigns distinct
Codex developer, tester and reviewer profiles, preserves their individual
sessions and evidence, and stops for human acceptance. See
[docs/TEAM_DELIVERY.md](docs/TEAM_DELIVERY.md) for recovery and verification.

```bash
make test
```

The suite covers login-session restart persistence, RLS/cross-tenant isolation, `SKIP LOCKED` claims, fencing, Work idempotency and approval, MinIO round trips, governed capabilities, delegation limits, DSH prompt settlement, Docker recovery, and frontend production builds.

## Delivery status

The P0–P7 developer-preview slice is implemented: PostgreSQL fact sources and RLS, cloud-style workspaces, Resource/Artifact contracts, independent Work and Runtime workers, real DSH/Cordis broker tools, selective checkpoints, Cron and signed Webhooks, position-Agent collaboration, policy/usage/audit records, and engine-neutral handoff manifests. Production identity federation, MFA/account recovery, full OpenTelemetry export and signed third-party plugin distribution remain hardening work; see [docs/ROADMAP.md](docs/ROADMAP.md).

Contributions are welcome. Start with [CONTRIBUTING.md](CONTRIBUTING.md).

## License

Apache License 2.0. DeepSeek Harness is a separate MIT-licensed upstream project; see [orbit-dsh-runtime/UPSTREAM.md](orbit-dsh-runtime/UPSTREAM.md).
