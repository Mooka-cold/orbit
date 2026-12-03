BEGIN;

CREATE TABLE IF NOT EXISTS workspaces (
  tenant_id text NOT NULL REFERENCES tenants(tenant_id), id text NOT NULL,
  name text NOT NULL, kind text NOT NULL CHECK (kind IN ('shared','department','agent')),
  owner_agent_id text, created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS workspace_mounts (
  tenant_id text NOT NULL, id text NOT NULL, workspace_id text NOT NULL, agent_id text NOT NULL,
  access text NOT NULL CHECK (access IN ('read','write')), mount_path text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant_id,id),
  FOREIGN KEY (tenant_id,workspace_id) REFERENCES workspaces(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS resources (
  tenant_id text NOT NULL, id text NOT NULL, workspace_id text NOT NULL,
  kind text NOT NULL CHECK (kind IN ('file','dataset','link')), name text NOT NULL,
  media_type text NOT NULL, object_key text, external_url text, sha256 text,
  size bigint NOT NULL DEFAULT 0 CHECK (size >= 0), version integer NOT NULL DEFAULT 1,
  source_plugin text NOT NULL, schema jsonb, created_by text,
  created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant_id,id),
  FOREIGN KEY (tenant_id,workspace_id) REFERENCES workspaces(tenant_id,id)
);
CREATE INDEX IF NOT EXISTS resources_workspace_idx ON resources(tenant_id,workspace_id,created_at DESC);
CREATE TABLE IF NOT EXISTS run_workspaces (
  tenant_id text NOT NULL, id text NOT NULL, run_id text NOT NULL, workspace_id text NOT NULL,
  state text NOT NULL, overlay_object_key text, created_at timestamptz NOT NULL DEFAULT now(),
  closed_at timestamptz, PRIMARY KEY (tenant_id,id),
  FOREIGN KEY (tenant_id,workspace_id) REFERENCES workspaces(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS workspace_snapshots (
  tenant_id text NOT NULL, id text NOT NULL, run_workspace_id text NOT NULL,
  checkpoint_id text, manifest jsonb NOT NULL, object_key text,
  created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS context_packages (
  tenant_id text NOT NULL, id text NOT NULL, run_id text, session_id text, agent_id text NOT NULL,
  version integer NOT NULL, objective text NOT NULL, package jsonb NOT NULL,
  policy_version text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id), UNIQUE (tenant_id,run_id,agent_id,version)
);
CREATE TABLE IF NOT EXISTS step_commits (
  tenant_id text NOT NULL, id text NOT NULL, run_id text NOT NULL, step_run_id text NOT NULL,
  attempt integer NOT NULL, input_hash text, output jsonb, artifact_ids jsonb NOT NULL DEFAULT '[]',
  policy_decision jsonb, token_count bigint NOT NULL DEFAULT 0, cost_usd numeric(14,6) NOT NULL DEFAULT 0,
  idempotency_key text, fencing_token bigint NOT NULL DEFAULT 0,
  committed_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant_id,id),
  UNIQUE (tenant_id,step_run_id,attempt)
);
CREATE TABLE IF NOT EXISTS run_checkpoints (
  tenant_id text NOT NULL, id text NOT NULL, run_id text NOT NULL, step_run_id text,
  kind text NOT NULL, reason text NOT NULL, event_seq bigint, snapshot_id text,
  context_package_id text, payload jsonb NOT NULL DEFAULT '{}', safe_to_resume boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant_id,id)
);
CREATE TABLE IF NOT EXISTS side_effect_receipts (
  tenant_id text NOT NULL, id text NOT NULL, run_id text NOT NULL, step_run_id text NOT NULL,
  provider text NOT NULL, idempotency_key text NOT NULL, request_hash text NOT NULL,
  state text NOT NULL, receipt jsonb NOT NULL DEFAULT '{}', created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id), UNIQUE (tenant_id,provider,idempotency_key)
);
CREATE TABLE IF NOT EXISTS outbox_events (
  tenant_id text NOT NULL, id text NOT NULL, run_id text NOT NULL, step_run_id text NOT NULL,
  topic text NOT NULL, idempotency_key text NOT NULL, payload jsonb NOT NULL,
  state text NOT NULL DEFAULT 'pending', available_at timestamptz NOT NULL DEFAULT now(),
  lease_owner text, lease_until timestamptz, fencing_token bigint NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(), delivered_at timestamptz,
  PRIMARY KEY (tenant_id,id), UNIQUE (tenant_id,topic,idempotency_key)
);
CREATE INDEX IF NOT EXISTS outbox_claim_idx ON outbox_events(state,available_at,created_at);
CREATE TABLE IF NOT EXISTS plugin_installations (
  tenant_id text NOT NULL, id text NOT NULL, plugin_name text NOT NULL, plugin_version text NOT NULL,
  enabled boolean NOT NULL DEFAULT true, configuration jsonb NOT NULL DEFAULT '{}',
  installed_by text, installed_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant_id,id),
  UNIQUE (tenant_id,plugin_name,plugin_version)
);
CREATE TABLE IF NOT EXISTS policy_bundles (
  tenant_id text NOT NULL, id text NOT NULL, version integer NOT NULL, state text NOT NULL,
  definition jsonb NOT NULL, created_by text, created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id), UNIQUE (tenant_id,version)
);
CREATE TABLE IF NOT EXISTS usage_ledger (
  tenant_id text NOT NULL, id bigserial, run_id text, agent_id text, metric text NOT NULL,
  amount numeric(20,6) NOT NULL, unit text NOT NULL, recorded_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id)
);

ALTER TABLE work_runs ADD COLUMN IF NOT EXISTS dsh_session_id text;
ALTER TABLE work_runs ADD COLUMN IF NOT EXISTS runtime_generation bigint NOT NULL DEFAULT 0;
ALTER TABLE work_runs ADD COLUMN IF NOT EXISTS goal_id text;
ALTER TABLE work_runs ADD COLUMN IF NOT EXISTS checkpoint_seq bigint NOT NULL DEFAULT 0;
ALTER TABLE work_runs ADD COLUMN IF NOT EXISTS agent_preset text;
ALTER TABLE artifacts ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'file';
ALTER TABLE artifacts ADD COLUMN IF NOT EXISTS schema jsonb;
ALTER TABLE artifacts ADD COLUMN IF NOT EXISTS lineage jsonb NOT NULL DEFAULT '[]';

INSERT INTO workspaces(tenant_id,id,name,kind)
SELECT tenant_id,'workspace_default','企业共享空间','shared' FROM tenants
ON CONFLICT DO NOTHING;

DO $$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['workspaces','workspace_mounts','resources','run_workspaces','workspace_snapshots','context_packages','step_commits','run_checkpoints','side_effect_receipts','outbox_events','plugin_installations','policy_bundles','usage_ledger']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',tbl);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',tbl);
    IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE schemaname=current_schema() AND tablename=tbl AND policyname='tenant_isolation') THEN
      EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = current_setting(''orbit.tenant_id'', true)) WITH CHECK (tenant_id = current_setting(''orbit.tenant_id'', true))',tbl);
    END IF;
  END LOOP;
END $$;

GRANT SELECT,INSERT,UPDATE,DELETE ON workspaces,workspace_mounts,resources,run_workspaces,workspace_snapshots,context_packages,step_commits,run_checkpoints,side_effect_receipts,outbox_events,plugin_installations,policy_bundles,usage_ledger TO orbit_app;
GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO orbit_app;

COMMIT;
