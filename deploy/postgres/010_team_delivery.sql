BEGIN;

ALTER TABLE step_runs ADD COLUMN IF NOT EXISTS agent_id text NOT NULL DEFAULT '';
ALTER TABLE step_runs ADD COLUMN IF NOT EXISTS role text NOT NULL DEFAULT '';
ALTER TABLE step_runs ADD COLUMN IF NOT EXISTS engine text NOT NULL DEFAULT '';
ALTER TABLE step_runs ADD COLUMN IF NOT EXISTS session_id text NOT NULL DEFAULT '';
ALTER TABLE step_runs ADD COLUMN IF NOT EXISTS attempt integer NOT NULL DEFAULT 0;

-- A requirement has one active delivery. Finished/failed attempts stay available
-- for evidence; retry continues their existing Run rather than copying it.
CREATE UNIQUE INDEX IF NOT EXISTS work_runs_requirement_active_idx
  ON work_runs(tenant_id,requirement_id)
  WHERE requirement_id IS NOT NULL
    AND input->>'delivery_schema' = 'orbit.delivery/v1'
    AND state IN ('planning','queued','running','awaiting_approval');

COMMIT;
