# Orbit DSH Enterprise Runtime

This directory is the replaceable DSH data plane used by Orbit. One long-lived process serves multiple sessions from exactly one tenant workspace; a process never serves two tenants.

The initial open-source profile routes Qwen through DSH's generic OpenAI-compatible adapter and deliberately exposes only the safe `todo_write` model tool. Shell, filesystem, network, credentials and enterprise Skills stay disabled until they can pass through Orbit policy, approval and sandbox providers.

Install and verify:

```bash
npm install
npm run doctor
```

Orbit starts `node_modules/.bin/dsh-jsonrpc-agent runtime.cordis.yml` on demand. The child receives only its tenant workspace, tenant Session root and model-provider environment. JSON-RPC stdout is never mixed with application logs.

See [UPSTREAM.md](UPSTREAM.md) for the exact DSH version and upgrade policy.
