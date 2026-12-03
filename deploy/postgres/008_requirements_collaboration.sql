BEGIN;

CREATE TABLE IF NOT EXISTS requirements (
  tenant_id text NOT NULL REFERENCES tenants(tenant_id) ON DELETE CASCADE,
  id text NOT NULL,
  team_id text NOT NULL DEFAULT 'team_default',
  title text NOT NULL,
  objective text NOT NULL,
  brief jsonb NOT NULL DEFAULT '{"problem":"","users":[],"scope":[],"acceptance":[],"constraints":[]}',
  initiator_type text NOT NULL CHECK (initiator_type IN ('human','agent','system')),
  initiator_id text NOT NULL,
  status text NOT NULL DEFAULT 'clarifying' CHECK (status IN ('clarifying','forming_team','planned','executing','reviewing','releasing','observing','completed','cancelled')),
  health text NOT NULL DEFAULT 'normal' CHECK (health IN ('normal','attention','high_risk')),
  priority text NOT NULL DEFAULT 'normal' CHECK (priority IN ('low','normal','high','urgent')),
  current_stage text NOT NULL DEFAULT '需求澄清',
  attention_reason text NOT NULL DEFAULT '',
  runtime_session_id text NOT NULL DEFAULT '',
  deadline_at timestamptz,
  budget_usd numeric(14,6) NOT NULL DEFAULT 0,
  cost_usd numeric(14,6) NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  completed_at timestamptz,
  PRIMARY KEY (tenant_id,id)
);

CREATE TABLE IF NOT EXISTS requirement_threads (
  tenant_id text NOT NULL,
  id text NOT NULL,
  requirement_id text NOT NULL,
  title text NOT NULL,
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','archived')),
  summary text NOT NULL DEFAULT '',
  context_version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id),
  UNIQUE (tenant_id,requirement_id),
  FOREIGN KEY (tenant_id,requirement_id) REFERENCES requirements(tenant_id,id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS requirement_participants (
  tenant_id text NOT NULL,
  thread_id text NOT NULL,
  participant_type text NOT NULL CHECK (participant_type IN ('human','agent','system')),
  participant_id text NOT NULL,
  display_name text NOT NULL,
  role text NOT NULL DEFAULT 'member',
  state text NOT NULL DEFAULT 'active' CHECK (state IN ('invited','active','left')),
  joined_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,thread_id,participant_type,participant_id),
  FOREIGN KEY (tenant_id,thread_id) REFERENCES requirement_threads(tenant_id,id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS requirement_messages (
  tenant_id text NOT NULL,
  id text NOT NULL,
  thread_id text NOT NULL,
  message_type text NOT NULL,
  sender_type text NOT NULL CHECK (sender_type IN ('human','agent','system')),
  sender_id text NOT NULL,
  sender_name text NOT NULL,
  content text NOT NULL DEFAULT '',
  reply_to_id text,
  correlation_id text NOT NULL DEFAULT '',
  idempotency_key text NOT NULL DEFAULT '',
  payload jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id,id),
  FOREIGN KEY (tenant_id,thread_id) REFERENCES requirement_threads(tenant_id,id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX IF NOT EXISTS requirement_messages_idempotency_idx ON requirement_messages(tenant_id,thread_id,idempotency_key) WHERE idempotency_key <> '';
CREATE INDEX IF NOT EXISTS requirement_messages_thread_idx ON requirement_messages(tenant_id,thread_id,created_at,id);

CREATE TABLE IF NOT EXISTS requirement_tasks (
  tenant_id text NOT NULL,
  id text NOT NULL,
  requirement_id text NOT NULL,
  parent_task_id text,
  title text NOT NULL,
  description text NOT NULL DEFAULT '',
  task_type text NOT NULL DEFAULT 'work',
  state text NOT NULL DEFAULT 'proposed' CHECK (state IN ('proposed','offered','accepted','in_progress','blocked','reviewing','completed','cancelled')),
  assignee_type text NOT NULL DEFAULT '',
  assignee_id text NOT NULL DEFAULT '',
  dependency_ids jsonb NOT NULL DEFAULT '[]',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  completed_at timestamptz,
  PRIMARY KEY (tenant_id,id),
  UNIQUE (tenant_id,requirement_id,title),
  FOREIGN KEY (tenant_id,requirement_id) REFERENCES requirements(tenant_id,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS requirement_tasks_requirement_idx ON requirement_tasks(tenant_id,requirement_id,state,updated_at DESC);

CREATE TABLE IF NOT EXISTS requirement_agent_turns (
  tenant_id text NOT NULL,
  id text NOT NULL,
  requirement_id text NOT NULL,
  thread_id text NOT NULL,
  user_message_id text NOT NULL,
  session_id text NOT NULL DEFAULT '',
  state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','running','completed','failed')),
  available_at timestamptz NOT NULL DEFAULT now(),
  lease_owner text,
  lease_until timestamptz,
  fencing_token bigint NOT NULL DEFAULT 0,
  attempt integer NOT NULL DEFAULT 0,
  error text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  finished_at timestamptz,
  PRIMARY KEY (tenant_id,id),
  UNIQUE (tenant_id,user_message_id),
  FOREIGN KEY (tenant_id,requirement_id) REFERENCES requirements(tenant_id,id) ON DELETE CASCADE,
  FOREIGN KEY (tenant_id,thread_id) REFERENCES requirement_threads(tenant_id,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS requirement_agent_turns_queue_idx ON requirement_agent_turns(tenant_id,state,available_at,created_at);

ALTER TABLE work_runs ADD COLUMN IF NOT EXISTS requirement_id text;
CREATE INDEX IF NOT EXISTS work_runs_requirement_idx ON work_runs(tenant_id,requirement_id,created_at DESC);

DO $$
DECLARE tbl text;
BEGIN
  FOREACH tbl IN ARRAY ARRAY['requirements','requirement_threads','requirement_participants','requirement_messages','requirement_tasks','requirement_agent_turns'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',tbl);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',tbl);
    IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE schemaname=current_schema() AND tablename=tbl AND policyname='tenant_isolation') THEN
      EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = current_setting(''orbit.tenant_id'', true)) WITH CHECK (tenant_id = current_setting(''orbit.tenant_id'', true))',tbl);
    END IF;
  END LOOP;
END $$;

GRANT SELECT,INSERT,UPDATE,DELETE ON requirements,requirement_threads,requirement_participants,requirement_messages,requirement_tasks,requirement_agent_turns TO orbit_app;

COMMIT;
