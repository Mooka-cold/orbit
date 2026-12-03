BEGIN;

CREATE TABLE IF NOT EXISTS plugin_install_requests (
  tenant_id text NOT NULL,
  id text NOT NULL,
  task_id text NOT NULL,
  requested_by text NOT NULL,
  plugin_name text NOT NULL,
  status text NOT NULL DEFAULT 'requested' CHECK (status IN ('requested','in_review','ready','rejected')),
  reason text NOT NULL DEFAULT '',
  requirements jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id),
  UNIQUE (tenant_id,task_id,plugin_name),
  FOREIGN KEY (tenant_id,task_id) REFERENCES business_tasks(tenant_id,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS plugin_install_requests_status_idx ON plugin_install_requests(tenant_id,status,updated_at DESC);

ALTER TABLE plugin_install_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE plugin_install_requests FORCE ROW LEVEL SECURITY;
DO $$ BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE schemaname=current_schema() AND tablename='plugin_install_requests' AND policyname='tenant_isolation') THEN
    CREATE POLICY tenant_isolation ON plugin_install_requests
      USING (tenant_id = current_setting('orbit.tenant_id', true))
      WITH CHECK (tenant_id = current_setting('orbit.tenant_id', true));
  END IF;
END $$;

GRANT SELECT,INSERT,UPDATE,DELETE ON plugin_install_requests TO orbit_app;

COMMIT;
