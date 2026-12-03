BEGIN;

CREATE TABLE IF NOT EXISTS team_memory_assets (
  tenant_id text NOT NULL REFERENCES tenants(tenant_id) ON DELETE CASCADE,
  id text NOT NULL,
  team_id text NOT NULL DEFAULT 'team_default',
  asset_type text NOT NULL CHECK (asset_type IN ('chat','wiki','code_graph','skill')),
  title text NOT NULL,
  summary text NOT NULL DEFAULT '',
  content text NOT NULL,
  state text NOT NULL DEFAULT 'candidate' CHECK (state IN ('candidate','published','background','rejected','expired')),
  confidence text NOT NULL DEFAULT 'weak' CHECK (confidence IN ('strong','weak','background')),
  project_id text NOT NULL DEFAULT '',
  repository text NOT NULL DEFAULT '',
  branch text NOT NULL DEFAULT '',
  path_scopes text[] NOT NULL DEFAULT '{}',
  tags text[] NOT NULL DEFAULT '{}',
  source_requirement_id text NOT NULL DEFAULT '',
  source_run_id text NOT NULL DEFAULT '',
  evidence jsonb NOT NULL DEFAULT '{}',
  version integer NOT NULL DEFAULT 1 CHECK (version > 0),
  valid_from timestamptz,
  valid_to timestamptz,
  last_verified_at timestamptz,
  created_by text NOT NULL DEFAULT '',
  reviewed_by text NOT NULL DEFAULT '',
  review_note text NOT NULL DEFAULT '',
  fingerprint text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id),
  UNIQUE (tenant_id,fingerprint)
);
CREATE INDEX IF NOT EXISTS team_memory_assets_route_idx ON team_memory_assets(tenant_id,team_id,state,updated_at DESC);
CREATE INDEX IF NOT EXISTS team_memory_assets_source_idx ON team_memory_assets(tenant_id,source_requirement_id,source_run_id);

CREATE TABLE IF NOT EXISTS memory_context_packs (
  tenant_id text NOT NULL REFERENCES tenants(tenant_id) ON DELETE CASCADE,
  id text NOT NULL,
  team_id text NOT NULL,
  requirement_id text NOT NULL DEFAULT '',
  run_id text NOT NULL DEFAULT '',
  context_version bigint NOT NULL DEFAULT 0,
  objective text NOT NULL DEFAULT '',
  payload jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id)
);
CREATE INDEX IF NOT EXISTS memory_context_packs_requirement_idx ON memory_context_packs(tenant_id,requirement_id,created_at DESC);
CREATE INDEX IF NOT EXISTS memory_context_packs_run_idx ON memory_context_packs(tenant_id,run_id);

CREATE TABLE IF NOT EXISTS team_memory_usage (
  tenant_id text NOT NULL REFERENCES tenants(tenant_id) ON DELETE CASCADE,
  id text NOT NULL,
  asset_id text NOT NULL,
  requirement_id text NOT NULL DEFAULT '',
  run_id text NOT NULL DEFAULT '',
  context_pack_id text NOT NULL,
  selection_reason text NOT NULL DEFAULT '',
  used_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id),
  FOREIGN KEY (tenant_id,asset_id) REFERENCES team_memory_assets(tenant_id,id) ON DELETE CASCADE,
  FOREIGN KEY (tenant_id,context_pack_id) REFERENCES memory_context_packs(tenant_id,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS team_memory_usage_asset_idx ON team_memory_usage(tenant_id,asset_id,used_at DESC);
CREATE INDEX IF NOT EXISTS team_memory_usage_run_idx ON team_memory_usage(tenant_id,run_id,used_at);

DO $$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['team_memory_assets','memory_context_packs','team_memory_usage'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',tbl);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',tbl);
    IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE schemaname=current_schema() AND tablename=tbl AND policyname='tenant_isolation') THEN
      EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = current_setting(''orbit.tenant_id'', true)) WITH CHECK (tenant_id = current_setting(''orbit.tenant_id'', true))',tbl);
    END IF;
  END LOOP;
END $$;

GRANT SELECT,INSERT,UPDATE,DELETE ON team_memory_assets,memory_context_packs,team_memory_usage TO orbit_app;

COMMIT;
