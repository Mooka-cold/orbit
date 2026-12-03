# Orbit Go services

This module contains Orbit's Control API, durable Work Worker, dedicated DSH Runtime Worker, PostgreSQL repositories, MinIO-backed Resource/Artifact services and the hardened legacy Docker task executor.

The recommended local topology is the repository-level Docker Compose stack:

```bash
cd ..
make compose-up
```

The API never launches DSH or Docker directly in this topology. The Work Worker claims rows with PostgreSQL leases and fencing tokens; the Runtime Worker owns tenant/workspace-scoped DSH processes. Model credentials are resolved from encrypted tenant-RLS rows for each runtime generation, so rotation does not require a service restart.

Open:

- Work Center: <http://localhost:3000/works>
- DSH Runtime: <http://localhost:3000/runtime>
- Model credentials: <http://localhost:3000/models>
- API health: <http://localhost:8080/api/health>

DSH can search and invoke governed plugins, read immutable Resources, discover or delegate to Agents, send structured collaboration messages, submit Artifacts and report blockers through the Orbit Broker. It does not receive the Docker socket, host filesystem, database credentials or unrelated tenant secrets.

## Tests

```bash
go test ./...
```

Set `ORBIT_TEST_DATABASE_URL` and the `ORBIT_TEST_OBJECT_*` variables to include the PostgreSQL RLS and MinIO integration paths.

## Early JSON upgrade

The repository-level `make import-json` command imports legacy tenants, DSH Sessions/Events, encrypted credentials and organization snapshots without replacing existing rows. It is idempotent; back up before any production migration. Credential envelopes require their original master key; use `go run ./cmd/orbit-import-json --data-dir ./data/enterprise --skip-credentials` to migrate the remaining records when that key is unavailable, then configure model keys in the UI.

## Legacy Docker task sandbox

The `/api/tasks` compatibility surface still supports prompt-defined shell steps. Each step runs in a fresh no-network container with a read-only root, UID 65534, dropped capabilities, `no-new-privileges`, and CPU/memory/PID limits. Steps share only their task workspace, and completed steps are not repeated after restart.
