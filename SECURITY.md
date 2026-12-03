# Security policy

Orbit Runtime is in developer preview. Do not expose the local development server directly to the internet.

## Important deployment warning

Orbit's local distribution uses email/password login and an HttpOnly, SameSite=Lax session cookie. Protected handlers derive `tenant_id` from the server-side session and ignore caller-supplied `X-Orbit-Tenant-ID`; Agent, Run/DSH trace, memory, task, Session and credential queries are tenant-scoped.

For an internet-facing production deployment, place Orbit behind HTTPS and replace or federate the local identity store with OIDC/SAML plus MFA/account recovery. The Compose edition already uses PostgreSQL-durable session-token digests, exact-origin protection for cookie-authenticated writes, distributed login throttling, forced RLS, tenant-scoped encrypted secrets and isolated workers; production operators must still configure network policy, trusted origins, backups and identity lifecycle controls.

## Reporting a vulnerability

Please report vulnerabilities privately to the project maintainers. Do not open a public issue containing exploit details, credentials, private prompts, customer data or provider responses.

Reports should include the affected version, impact, reproduction steps using synthetic data, and any suggested mitigation.

## Credential handling

- Never paste production credentials into an issue or chat transcript.
- Rotate a credential immediately if it has been exposed.
- Prefer a platform KMS or secret manager in production. The local distribution encrypts tenant model credentials with AES-256-GCM and keeps its master key in an environment variable or macOS Keychain.
- Credential APIs are write-only: list responses contain endpoint/model metadata and a four-character key hint, never the secret value.
- Model keys are encrypted in tenant-RLS PostgreSQL rows, never persisted in Session, Work or Task payloads, and decrypted only for an authorized tenant runtime operation.
- Losing `ORBIT_CREDENTIAL_MASTER_KEY` makes existing ciphertext unrecoverable. Replacing it without a migration is intentionally rejected by authenticated decryption.
- The DSH runtime receives an allowlisted child environment and talks to Orbit only through authenticated broker tools, so unrelated control-plane secrets do not cross the runtime boundary.
