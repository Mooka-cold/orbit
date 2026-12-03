BEGIN;

CREATE TABLE IF NOT EXISTS organization_snapshots (
  tenant_id text PRIMARY KEY REFERENCES tenants(tenant_id) ON DELETE CASCADE,
  data jsonb NOT NULL DEFAULT '{"departments":[],"positions":[],"agents":[],"assignments":[],"threads":[]}',
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS audit_events (
  tenant_id text NOT NULL, id bigserial, actor_id text, action text NOT NULL,
  target_type text, target_id text, request_id text, metadata jsonb NOT NULL DEFAULT '{}',
  occurred_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant_id,id)
);
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS action text;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS target_type text;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS target_id text;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS request_id text;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS metadata jsonb NOT NULL DEFAULT '{}';
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS occurred_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE triggers ADD COLUMN IF NOT EXISTS configuration jsonb NOT NULL DEFAULT '{}';

CREATE TABLE IF NOT EXISTS handoff_manifests (
  tenant_id text NOT NULL, id text NOT NULL, run_id text NOT NULL, source_engine text NOT NULL,
  target_engine text NOT NULL, state text NOT NULL, manifest jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(), accepted_at timestamptz,
  PRIMARY KEY (tenant_id,id)
);

CREATE TABLE IF NOT EXISTS plugin_manifests (
  tenant_id text NOT NULL, id text NOT NULL, name text NOT NULL, kind text NOT NULL,
  version text NOT NULL, manifest jsonb NOT NULL, updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id), UNIQUE (tenant_id,name,version)
);

CREATE TABLE IF NOT EXISTS login_throttle (
  key_hash text PRIMARY KEY, attempt_count integer NOT NULL DEFAULT 0,
  window_started_at timestamptz NOT NULL DEFAULT now(), blocked_until timestamptz
);

CREATE TABLE IF NOT EXISTS model_credentials (
  tenant_id text NOT NULL REFERENCES tenants(tenant_id) ON DELETE CASCADE,
  provider text NOT NULL, envelope jsonb NOT NULL, updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,provider)
);

DO $$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['organization_snapshots','audit_events','handoff_manifests','plugin_manifests','model_credentials'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',tbl);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',tbl);
    IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE schemaname=current_schema() AND tablename=tbl AND policyname='tenant_isolation') THEN
      EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = current_setting(''orbit.tenant_id'', true)) WITH CHECK (tenant_id = current_setting(''orbit.tenant_id'', true))',tbl);
    END IF;
  END LOOP;
END $$;

DROP POLICY IF EXISTS tenant_isolation ON plugin_manifests;
CREATE POLICY tenant_isolation ON plugin_manifests
  USING (tenant_id = '*' OR tenant_id = current_setting('orbit.tenant_id', true))
  WITH CHECK (tenant_id = '*' OR tenant_id = current_setting('orbit.tenant_id', true));

GRANT SELECT,INSERT,UPDATE,DELETE ON organization_snapshots,audit_events,handoff_manifests,plugin_manifests,model_credentials TO orbit_app;
GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO orbit_app;
GRANT SELECT,INSERT,UPDATE,DELETE ON login_throttle TO orbit_app;

COMMIT;
