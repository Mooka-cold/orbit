import { defineTool } from '@deepseek-ai/dsh-tools'

export const name = 'orbit-tools'
export const inject = ['tools']

function endpoint(path) {
  const base = (process.env.ORBIT_BROKER_URL || '').replace(/\/$/, '')
  if (!base) throw new Error('Orbit broker is not configured')
  return `${base}${path}`
}

async function broker(path, options = {}) {
  const response = await fetch(endpoint(path), {
    ...options,
    headers: {
      authorization: `Bearer ${process.env.ORBIT_BROKER_TOKEN || ''}`,
      'content-type': 'application/json',
      ...(options.headers || {}),
    },
  })
  const value = await response.json().catch(() => ({ error: `HTTP ${response.status}` }))
  if (!response.ok) throw new Error(value.error || `Orbit broker returned HTTP ${response.status}`)
  return value
}

const objectOutput = {
  schema: { type: 'object', additionalProperties: true },
  render: (_args, value) => [{ type: 'text', text: JSON.stringify(value) }],
}

export function apply(ctx) {
  ctx.tools.register(defineTool({
    name: 'orbit_search_plugins',
    description: 'Search the tenant-authorized Orbit plugin catalog. Use this before choosing an input source, skill, renderer, or output sink.',
    parameters: {
      query: { type: 'string', required: true, description: 'Capability or business goal to search for.' },
      kind: { type: 'string', description: 'Optional kind: source, skill, renderer, or sink.' },
    },
    output: objectOutput,
    async execute(args) {
      const params = new URLSearchParams({ tenant_id: process.env.ORBIT_TENANT_ID || '', q: args.query })
      if (args.kind) params.set('kind', args.kind)
      return broker(`/internal/dsh/plugins?${params}`)
    },
  }))

  ctx.tools.register(defineTool({
    name: 'orbit_read_resource',
    description: 'Read a tenant-scoped Orbit Resource by resource_ref. The broker verifies tenant isolation and content integrity.',
    parameters: {
      resource_ref: { type: 'string', required: true, description: 'Opaque Resource ID supplied in the task context.' },
    },
    output: objectOutput,
    execute: (args) => broker('/internal/dsh/resources/read', {
      method: 'POST',
      body: JSON.stringify({ tenant_id: process.env.ORBIT_TENANT_ID || '', resource_ref: args.resource_ref }),
    }),
  }))

  ctx.tools.register(defineTool({
    name: 'orbit_invoke_plugin',
    description: 'Invoke a plugin through the Orbit policy broker. Never invent a plugin name: select one returned by orbit_search_plugins.',
    parameters: {
      name: { type: 'string', required: true, description: 'Exact authorized plugin name.' },
      arguments_json: { type: 'string', required: true, description: 'JSON object matching the plugin input schema.' },
    },
    output: objectOutput,
    async execute(args) {
      let pluginArguments
      try { pluginArguments = JSON.parse(args.arguments_json) } catch { throw new Error('arguments_json must be valid JSON') }
      return broker('/internal/dsh/plugins/invoke', {
        method: 'POST',
        body: JSON.stringify({ tenant_id: process.env.ORBIT_TENANT_ID || '', name: args.name, arguments: pluginArguments }),
      })
    },
  }))

  ctx.tools.register(defineTool({
    name: 'orbit_find_agents',
    description: 'Find tenant agents eligible to help with a responsibility. Results are policy filtered and ranked by load and success rate.',
    parameters: { query: { type: 'string', required: true, description: 'Responsibility or capability needed.' } },
    output: objectOutput,
    execute: (args) => {
      const params = new URLSearchParams({ tenant_id: process.env.ORBIT_TENANT_ID || '', q: args.query })
      return broker(`/internal/dsh/agents?${params}`)
    },
  }))

  ctx.tools.register(defineTool({
    name: 'orbit_delegate_task',
    description: 'Offer a bounded subtask to an authorized agent using a minimal Context Package. Delegation depth and participant limits are enforced by Orbit.',
    parameters: {
      work_run_id: { type: 'string', required: true },
      agent_id: { type: 'string', required: true },
      from_agent_id: { type: 'string', required: true },
      objective: { type: 'string', required: true },
      expected_output: { type: 'string', required: true },
      parent_assignment_id: { type: 'string' },
    },
    output: objectOutput,
    execute: (args) => broker('/internal/dsh/delegate', {
      method: 'POST', body: JSON.stringify({ tenant_id: process.env.ORBIT_TENANT_ID || '', assignment: {
        work_run_id: args.work_run_id, agent_id: args.agent_id, from_agent_id: args.from_agent_id,
        parent_assignment_id: args.parent_assignment_id || '', context: { objective: args.objective, expected_output: args.expected_output, allowed_artifacts: [], constraints: {} },
      } }),
    }),
  }))

  function messageTool(toolName, messageType, description, artifactMode = false) {
    ctx.tools.register(defineTool({
      name: toolName,
      description,
      parameters: {
        thread_id: { type: 'string', required: true },
        sender_agent_id: { type: 'string', required: true },
        content: { type: 'string', required: true },
        artifact_id: { type: 'string', description: 'Artifact ID to reference when applicable.' },
        idempotency_key: { type: 'string', required: true },
      },
      output: objectOutput,
      execute: (args) => broker('/internal/dsh/messages', {
        method: 'POST', body: JSON.stringify({ tenant_id: process.env.ORBIT_TENANT_ID || '', thread_id: args.thread_id, message: {
          type: messageType, sender_agent_id: args.sender_agent_id, content: args.content,
          artifact_ids: artifactMode && args.artifact_id ? [args.artifact_id] : [], idempotency_key: args.idempotency_key,
        } }),
      }),
    }))
  }
  messageTool('orbit_send_message', 'progress.updated', 'Send a structured progress message to an Orbit collaboration thread.')
  messageTool('orbit_submit_artifact', 'artifact.created', 'Submit an existing tenant Artifact into a collaboration thread.', true)
  messageTool('orbit_report_blocker', 'blocker.reported', 'Report a blocker in a collaboration thread so the parent agent or a human can act.')
}
