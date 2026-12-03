# DeepSeek Harness pin

This runtime distribution uses DeepSeek Harness `0.1.0-rc.8`, inspected at upstream commit `141eb6fef83422698aef7a981029e843e8161534`.

The dependency is intentionally isolated behind the official newline-delimited JSON-RPC SDK protocol. Orbit does not import DSH internal TypeScript types. Upgrade DSH only after running the runtime doctor, tenant-isolation tests, protocol smoke test, and session-event replay tests.

DeepSeek Harness is MIT licensed and currently marked Developer Preview by its maintainers. Orbit Runtime is not affiliated with or endorsed by DeepSeek AI.
