# UX P0 Implementation

## Delivered slice

This increment establishes a shared business-task surface before adding role-specific power tools.

- `/home`: role-aware summary, personal actions and recent Agent tasks.
- `/tasks`: searchable task center with state, health, Agent, team and deadline.
- `/tasks/{id}`: one business detail page for requester, leader and future auditor views.
- `/inbox`: durable approval, configuration and failure actions.
- `/team`: initial leader metrics and risk queue.
- `POST /api/business-tasks`: captures a natural-language outcome as a resumable configuration task.

## Persistence and projection

Migration `006_business_tasks_ux.sql` adds teams, team membership, business tasks, task status events and user inbox items. All tenant-owned tables use forced PostgreSQL RLS. Existing Work runs are projected into Business tasks without changing the Work execution state machine.

The API reconciles projections before business-task reads. This is intentionally an incremental bridge: the Worker remains authoritative for Work execution, while BusinessTask is the stable user-facing aggregate.

## Next implementation slice

1. Replace the current configuration handoff with a conversational configuration session.
2. Render required fields from input/output plugin UI Schemas.
3. Add connection checks, sample-data preview and resumable drafts.
4. Add Leader interventions: approve, reassign, adjust deadline and retry.
5. Add audit queues and immutable Evidence Packages on top of the same task detail.
