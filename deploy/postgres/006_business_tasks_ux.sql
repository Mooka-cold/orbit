BEGIN;

CREATE TABLE IF NOT EXISTS teams (
  tenant_id text NOT NULL REFERENCES tenants(tenant_id) ON DELETE CASCADE,
  id text NOT NULL, name text NOT NULL, description text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id)
);

CREATE TABLE IF NOT EXISTS team_memberships (
  tenant_id text NOT NULL, team_id text NOT NULL, user_id text NOT NULL,
  relationship text NOT NULL CHECK (relationship IN ('leader','member','auditor')),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,team_id,user_id),
  FOREIGN KEY (tenant_id,team_id) REFERENCES teams(tenant_id,id) ON DELETE CASCADE,
  FOREIGN KEY (tenant_id,user_id) REFERENCES users(tenant_id,id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS business_tasks (
  tenant_id text NOT NULL, id text NOT NULL, team_id text NOT NULL,
  title text NOT NULL, objective text NOT NULL DEFAULT '',
  requester_user_id text NOT NULL DEFAULT '', owner_user_id text NOT NULL DEFAULT '',
  owner_agent_id text NOT NULL DEFAULT '', work_id text, current_run_id text,
  status text NOT NULL, health text NOT NULL DEFAULT 'normal', priority text NOT NULL DEFAULT 'normal',
  current_stage text NOT NULL DEFAULT '', attention_reason text NOT NULL DEFAULT '',
  deadline_at timestamptz, sla_minutes integer NOT NULL DEFAULT 30,
  completion_criteria jsonb NOT NULL DEFAULT '[]', input_status jsonb NOT NULL DEFAULT '{}', output_status jsonb NOT NULL DEFAULT '{}',
  budget_usd numeric(14,6) NOT NULL DEFAULT 0, cost_usd numeric(14,6) NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz,
  PRIMARY KEY (tenant_id,id),
  UNIQUE (tenant_id,current_run_id),
  FOREIGN KEY (tenant_id,team_id) REFERENCES teams(tenant_id,id),
  FOREIGN KEY (tenant_id,work_id) REFERENCES works(tenant_id,id)
);
CREATE INDEX IF NOT EXISTS business_tasks_portfolio_idx ON business_tasks(tenant_id,team_id,status,health,deadline_at,updated_at DESC);
CREATE INDEX IF NOT EXISTS business_tasks_requester_idx ON business_tasks(tenant_id,requester_user_id,updated_at DESC);

CREATE TABLE IF NOT EXISTS task_status_events (
  tenant_id text NOT NULL, id text NOT NULL, task_id text NOT NULL,
  event_type text NOT NULL, from_status text, to_status text,
  actor_type text NOT NULL DEFAULT 'system', actor_id text NOT NULL DEFAULT '',
  summary text NOT NULL, metadata jsonb NOT NULL DEFAULT '{}', created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id),
  FOREIGN KEY (tenant_id,task_id) REFERENCES business_tasks(tenant_id,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS task_status_events_task_idx ON task_status_events(tenant_id,task_id,created_at DESC);

CREATE TABLE IF NOT EXISTS user_inbox_items (
  tenant_id text NOT NULL, id text NOT NULL, task_id text NOT NULL,
  assignee_user_id text NOT NULL DEFAULT '', assignee_role text NOT NULL DEFAULT '',
  item_type text NOT NULL, title text NOT NULL, detail text NOT NULL DEFAULT '',
  impact text NOT NULL DEFAULT '', action_label text NOT NULL DEFAULT '查看任务',
  state text NOT NULL DEFAULT 'open', priority text NOT NULL DEFAULT 'normal', due_at timestamptz,
  source_type text NOT NULL DEFAULT '', source_id text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(), completed_at timestamptz,
  PRIMARY KEY (tenant_id,id),
  UNIQUE (tenant_id,source_type,source_id,item_type),
  FOREIGN KEY (tenant_id,task_id) REFERENCES business_tasks(tenant_id,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS user_inbox_open_idx ON user_inbox_items(tenant_id,state,assignee_user_id,priority,due_at,created_at);

ALTER TABLE work_runs ADD COLUMN IF NOT EXISTS business_task_id text;

INSERT INTO teams(tenant_id,id,name,description)
SELECT tenant_id,'team_default','默认团队','由 Orbit 为现有租户创建的默认业务团队'
FROM tenants ON CONFLICT DO NOTHING;

INSERT INTO team_memberships(tenant_id,team_id,user_id,relationship)
SELECT tenant_id,'team_default',id,CASE WHEN role IN ('platform_admin','tenant_admin') THEN 'leader' ELSE 'member' END
FROM users ON CONFLICT DO NOTHING;

DO $$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['teams','team_memberships','business_tasks','task_status_events','user_inbox_items'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',tbl);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',tbl);
    IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE schemaname=current_schema() AND tablename=tbl AND policyname='tenant_isolation') THEN
      EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = current_setting(''orbit.tenant_id'', true)) WITH CHECK (tenant_id = current_setting(''orbit.tenant_id'', true))',tbl);
    END IF;
  END LOOP;
END $$;

GRANT SELECT,INSERT,UPDATE,DELETE ON teams,team_memberships,business_tasks,task_status_events,user_inbox_items TO orbit_app;

COMMIT;
