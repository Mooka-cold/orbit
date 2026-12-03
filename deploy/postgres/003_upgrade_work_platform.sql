BEGIN;

ALTER TABLE step_runs ADD COLUMN IF NOT EXISTS step_index integer NOT NULL DEFAULT 0;
ALTER TABLE work_runs DROP CONSTRAINT IF EXISTS work_runs_tenant_id_work_id_idempotency_key_key;
CREATE UNIQUE INDEX IF NOT EXISTS work_runs_idempotency_idx
  ON work_runs(tenant_id,work_id,idempotency_key)
  WHERE idempotency_key IS NOT NULL;

CREATE TABLE IF NOT EXISTS installation_state (
  singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  setup_complete boolean NOT NULL DEFAULT false,
  updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO installation_state(singleton,setup_complete) VALUES(true,false) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS login_identities (
  email text PRIMARY KEY, tenant_id text NOT NULL, user_id text NOT NULL
);
CREATE TABLE IF NOT EXISTS session_index (
  token_hash text PRIMARY KEY, tenant_id text NOT NULL
);
CREATE TABLE IF NOT EXISTS webhook_routes (
  trigger_id text PRIMARY KEY, tenant_id text NOT NULL, work_id text NOT NULL, key_hash text NOT NULL
);

GRANT SELECT, INSERT, UPDATE, DELETE ON installation_state,login_identities,session_index,webhook_routes TO orbit_app;

COMMIT;
