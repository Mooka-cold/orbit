#!/bin/sh
set -eu

psql --set=ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" --set=app_password="$POSTGRES_PASSWORD" <<'SQL'
SELECT format('CREATE ROLE orbit_app LOGIN PASSWORD %L', :'app_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'orbit_app') \gexec
SELECT format('ALTER ROLE orbit_app PASSWORD %L', :'app_password') \gexec
GRANT CONNECT ON DATABASE orbit TO orbit_app;
GRANT USAGE ON SCHEMA public TO orbit_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO orbit_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO orbit_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO orbit_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO orbit_app;

DO $$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['users','auth_sessions','agent_profiles','runtime_sessions','dsh_events','works','work_versions','work_runs','step_runs','approvals','artifacts','triggers','skill_manifests','departments','positions','assignments','collaboration_threads','collaboration_messages','kernel_spans','agent_memory','checkpoints','durable_tasks','audit_events']
  LOOP
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', tbl);
  END LOOP;
END $$;
SQL
