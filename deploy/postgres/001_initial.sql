BEGIN;

CREATE TABLE IF NOT EXISTS tenants (
  tenant_id text PRIMARY KEY,
  name text NOT NULL,
  isolation_mode text NOT NULL DEFAULT 'process',
  created_at timestamptz NOT NULL DEFAULT now()
);

-- These three tables contain only installation/login routing metadata. They
-- are intentionally global because tenant identity is not known until an
-- opaque login/session token has been resolved. Tenant-owned user/session
-- records remain in RLS-protected tables below.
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

CREATE TABLE IF NOT EXISTS users (
  tenant_id text NOT NULL REFERENCES tenants(tenant_id), id text NOT NULL,
  email text NOT NULL, name text NOT NULL, role text NOT NULL,
  password_salt text NOT NULL, password_hash text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant_id,id), UNIQUE(email)
);
CREATE TABLE IF NOT EXISTS auth_sessions (
  tenant_id text NOT NULL REFERENCES tenants(tenant_id), token_hash text PRIMARY KEY,
  user_id text NOT NULL, expires_at timestamptz NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id,user_id) REFERENCES users(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS agent_profiles (
  tenant_id text NOT NULL REFERENCES tenants(tenant_id), id text NOT NULL, position_id text,
  name text NOT NULL, engine text NOT NULL, model text NOT NULL DEFAULT '', status text NOT NULL,
  current_load integer NOT NULL DEFAULT 0, success_rate double precision NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS runtime_sessions (
  tenant_id text NOT NULL REFERENCES tenants(tenant_id), id text NOT NULL, workspace_id text NOT NULL,
  agent_id text NOT NULL, title text NOT NULL, model text NOT NULL, state text NOT NULL,
  runtime_generation bigint NOT NULL DEFAULT 0, last_response text NOT NULL DEFAULT '', error text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL, PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS dsh_events (
  tenant_id text NOT NULL, session_id text NOT NULL, seq bigint NOT NULL, runtime_seq bigint,
  event_type text NOT NULL, data jsonb NOT NULL, recorded_at timestamptz NOT NULL,
  PRIMARY KEY (tenant_id,session_id,seq), FOREIGN KEY (tenant_id,session_id) REFERENCES runtime_sessions(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS works (
  tenant_id text NOT NULL REFERENCES tenants(tenant_id), id text NOT NULL, name text NOT NULL,
  objective text NOT NULL, prompt text NOT NULL, owner_agent_id text NOT NULL, approval_user_id text,
  status text NOT NULL, current_version integer NOT NULL DEFAULT 0, budget_usd numeric(14,6) NOT NULL DEFAULT 0,
  deadline_minutes integer NOT NULL DEFAULT 30, draft_definition jsonb NOT NULL,
  created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL, PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS work_versions (
  tenant_id text NOT NULL, work_id text NOT NULL, version integer NOT NULL, definition jsonb NOT NULL,
  published_at timestamptz NOT NULL, PRIMARY KEY (tenant_id,work_id,version),
  FOREIGN KEY (tenant_id,work_id) REFERENCES works(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS work_runs (
  tenant_id text NOT NULL, id text NOT NULL, work_id text NOT NULL, work_version integer NOT NULL,
  owner_agent_id text NOT NULL, state text NOT NULL, trigger_type text NOT NULL,
  idempotency_key text, input jsonb NOT NULL DEFAULT '{}', error text NOT NULL DEFAULT '',
  cost_usd numeric(14,6) NOT NULL DEFAULT 0, created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL, finished_at timestamptz, available_at timestamptz NOT NULL DEFAULT now(),
  lease_owner text, lease_until timestamptz, fencing_token bigint NOT NULL DEFAULT 0,
  PRIMARY KEY (tenant_id,id), FOREIGN KEY (tenant_id,work_id) REFERENCES works(tenant_id,id)
);
CREATE INDEX IF NOT EXISTS work_runs_queue_idx ON work_runs(state,available_at,created_at);
CREATE UNIQUE INDEX IF NOT EXISTS work_runs_idempotency_idx ON work_runs(tenant_id,work_id,idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE TABLE IF NOT EXISTS step_runs (
  tenant_id text NOT NULL, id text NOT NULL, run_id text NOT NULL, definition_id text NOT NULL,
  name text NOT NULL, kind text NOT NULL, skill text, state text NOT NULL, input jsonb, output jsonb,
  error text NOT NULL DEFAULT '', step_index integer NOT NULL DEFAULT 0, attempt integer NOT NULL DEFAULT 0, fencing_token bigint NOT NULL DEFAULT 0,
  started_at timestamptz, finished_at timestamptz, PRIMARY KEY (tenant_id,id),
  FOREIGN KEY (tenant_id,run_id) REFERENCES work_runs(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS approvals (
  tenant_id text NOT NULL, id text NOT NULL, run_id text NOT NULL, step_run_id text NOT NULL,
  state text NOT NULL, requested_from text, reason text NOT NULL, decision_note text,
  created_at timestamptz NOT NULL, decided_at timestamptz, PRIMARY KEY (tenant_id,id),
  FOREIGN KEY (tenant_id,run_id) REFERENCES work_runs(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS artifacts (
  tenant_id text NOT NULL, id text NOT NULL, run_id text NOT NULL, name text NOT NULL,
  media_type text NOT NULL, object_key text NOT NULL, sha256 text NOT NULL, size bigint NOT NULL,
  created_at timestamptz NOT NULL, PRIMARY KEY (tenant_id,id),
  FOREIGN KEY (tenant_id,run_id) REFERENCES work_runs(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS triggers (
  tenant_id text NOT NULL, id text NOT NULL, work_id text NOT NULL, trigger_type text NOT NULL,
  cron_expr text, secret_hash text, enabled boolean NOT NULL DEFAULT true, last_fired_at timestamptz,
  created_at timestamptz NOT NULL, PRIMARY KEY (tenant_id,id),
  FOREIGN KEY (tenant_id,work_id) REFERENCES works(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS skill_manifests (
  tenant_id text NOT NULL, id text NOT NULL, name text NOT NULL, version text NOT NULL,
  manifest jsonb NOT NULL, health text NOT NULL, created_at timestamptz NOT NULL,
  PRIMARY KEY (tenant_id,id), UNIQUE(tenant_id,name,version)
);
CREATE TABLE IF NOT EXISTS departments (
  tenant_id text NOT NULL, id text NOT NULL, name text NOT NULL, created_at timestamptz NOT NULL,
  PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS positions (
  tenant_id text NOT NULL, id text NOT NULL, department_id text, name text NOT NULL,
  definition jsonb NOT NULL, created_at timestamptz NOT NULL, PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS assignments (
  tenant_id text NOT NULL, id text NOT NULL, work_run_id text NOT NULL, parent_assignment_id text,
  from_agent_id text, agent_id text NOT NULL, state text NOT NULL, depth integer NOT NULL,
  context_package jsonb NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL,
  PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS collaboration_threads (
  tenant_id text NOT NULL, id text NOT NULL, work_run_id text NOT NULL, title text NOT NULL,
  participant_agent_ids jsonb NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL,
  PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS collaboration_messages (
  tenant_id text NOT NULL, id text NOT NULL, thread_id text NOT NULL, message_type text NOT NULL,
  sender_agent_id text NOT NULL, receiver_agent_id text, correlation_id text NOT NULL,
  idempotency_key text, content jsonb NOT NULL, created_at timestamptz NOT NULL,
  PRIMARY KEY (tenant_id,id), UNIQUE NULLS NOT DISTINCT (tenant_id,thread_id,idempotency_key)
);
CREATE TABLE IF NOT EXISTS kernel_spans (
  tenant_id text NOT NULL, id text NOT NULL, run_id text NOT NULL, payload jsonb NOT NULL,
  started_at timestamptz NOT NULL, updated_at timestamptz NOT NULL, PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS agent_memory (
  tenant_id text NOT NULL, id text NOT NULL, agent_id text NOT NULL, payload jsonb NOT NULL,
  state text NOT NULL, created_at timestamptz NOT NULL, PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS checkpoints (
  tenant_id text NOT NULL, id text NOT NULL, run_id text NOT NULL, payload jsonb NOT NULL,
  created_at timestamptz NOT NULL, PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS durable_tasks (
  tenant_id text NOT NULL, id text NOT NULL, payload jsonb NOT NULL, state text NOT NULL,
  available_at timestamptz NOT NULL DEFAULT now(), lease_owner text, lease_until timestamptz,
  fencing_token bigint NOT NULL DEFAULT 0, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL,
  PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS audit_events (
  tenant_id text NOT NULL, id bigserial, actor_id text, event_type text NOT NULL,
  resource_type text NOT NULL, resource_id text NOT NULL, payload jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant_id,id)
);

DO $$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['users','auth_sessions','agent_profiles','runtime_sessions','dsh_events','works','work_versions','work_runs','step_runs','approvals','artifacts','triggers','skill_manifests','departments','positions','assignments','collaboration_threads','collaboration_messages','kernel_spans','agent_memory','checkpoints','durable_tasks','audit_events']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',tbl);
    IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE schemaname=current_schema() AND tablename=tbl AND policyname='tenant_isolation') THEN
      EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = current_setting(''orbit.tenant_id'', true)) WITH CHECK (tenant_id = current_setting(''orbit.tenant_id'', true))',tbl);
    END IF;
  END LOOP;
END $$;

INSERT INTO tenants(tenant_id,name) VALUES ('tenant_demo','Northstar Demo') ON CONFLICT DO NOTHING;
COMMIT;
