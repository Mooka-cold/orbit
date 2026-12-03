# Contributing

Thank you for helping make dependable agents accessible to small businesses.

## Principles

- Tenant isolation and safe failure take priority over convenience.
- Never log, commit, copy into a sandbox or return a credential.
- Keep DSH behind its published protocol and pinned version.
- Add evidence for behavior: unit tests for state, integration tests for boundaries, and UI verification for product changes.
- Preserve an understandable local path; optional infrastructure must not make first contribution prohibitively difficult.

## Development

```bash
make setup
make doctor
make test
```

Run the API and web app with `make run-api` and `make run-web`.

## Pull requests

Describe the user outcome, security impact, persistence or compatibility impact, and commands used to verify the change. New tenant-scoped data must include a negative cross-tenant test. New tools must document side effects, approval behavior, idempotency and sandbox requirements.

Do not include customer data, provider responses or API keys in issues, fixtures, screenshots or logs.
