import { parseAttachmentUri } from '@/shared/uri/resourceUri'
import {
  CAPABILITIES,
  DEFAULT_CONFIG,
  MODELS,
  OFFICIAL_CHANNEL,
  SEARCH_SETTINGS,
  SKILLS,
  TOOL_GROUPS,
  type AgentRecord,
} from './catalog'
import type { Activity } from './activity'
import { createAdmission } from './admission'
import type { RunConfig } from './config'
import type { Branch, Conversations } from './conversations'
import type { FileStore } from './files'
import { bodyOf, failure, json, noContent, sse, type DemoRequest, type DemoResponse } from './http'
import type { Inbox } from './inbox'
import type { Runs } from './runs'

export interface RouteDeps {
  convos: Conversations
  activity: Activity
  inbox: Inbox
  files: FileStore
  runs: Runs
  agents: AgentRecord[]
  configs: Map<string, RunConfig>
}

// The references one resolve request may name (conversation/httpapi maxResolveRefs).
const MAX_RESOLVE_REFS = 64

// A route's two path captures ('' when it has fewer).
type Params = readonly [string, string]
type Handler = (params: Params, req: DemoRequest) => DemoResponse | Promise<DemoResponse>
type Route = [method: string, pattern: RegExp, handler: Handler]

const STATIC: Record<string, unknown> = {
  '/api/capabilities': CAPABILITIES,
  '/api/health': { status: 'ok', version: 'dev' },
  '/api/models': MODELS,
  '/api/models/presets': [],
  '/api/channels': [],
  '/api/channels/official': { channels: [OFFICIAL_CHANNEL] },
  '/api/channels/presets': [],
  '/api/request-formats': { formats: [] },
  '/api/machines': { machines: [] },
  '/api/machines/host': { pairing: false, host: null },
  '/api/environment/default': { machine_id: '', host_id: '', sandbox: true },
  '/api/environments': [],
  '/api/host-ui': { available: false },
  '/api/tools': { tools: [], groups: TOOL_GROUPS },
  '/api/skills': { skills: SKILLS },
}

export function createRoutes(deps: RouteDeps) {
  const { convos, activity, inbox, files, runs, agents } = deps
  const admission = createAdmission(deps)
  const settings: Record<string, Record<string, unknown>> = {
    '/api/memory/settings': { enabled: false },
    '/api/experience/consent': { enabled: false },
    '/api/model/settings': { manual_channel_switch: false },
    '/api/tools/web-settings': { ...SEARCH_SETTINGS },
  }
  let agentSeq = 0

  const branchOr404 = (id: string, then: (branch: Branch) => DemoResponse) => {
    const branch = convos.branch(id)
    return branch ? then(branch) : failure(404, `branch ${id} not found`, 'not_found')
  }
  const touchBranch = (id: string) => {
    const branch = convos.branch(id)
    if (branch) activity.touch(convos.treeOf(branch))
  }

  const routes: Route[] = [
    ['GET', /^\/api\/activity\/list$/, () => json(activity.snapshot())],
    ['GET', /^\/api\/activity\/stream$/, () => sse(activity.stream())],
    [
      'POST',
      /^\/api\/activity\/trees\/([^/]+)\/ack$/,
      ([tree], req) => {
        const acked = new Set(bodyOf<{ runs?: string[] }>(req).runs ?? [])
        const found = convos.trees.get(tree)
        for (const id of found?.branches ?? []) {
          const branch = convos.branches.get(id)
          if (branch) branch.unreadRuns = branch.unreadRuns.filter((r) => !acked.has(r.run_id))
        }
        if (found) activity.touch(found)
        return noContent()
      },
    ],
    [
      'POST',
      /^\/api\/activity\/branches\/([^/]+)\/(read|unread)$/,
      ([id, verb], req) =>
        branchOr404(id, (branch) => {
          if (verb === 'read') {
            branch.unreadRuns = []
            branch.markedUnread = false
            branch.readUpTo = Math.max(branch.readUpTo, bodyOf<{ up_to?: number }>(req).up_to ?? 0)
          } else branch.markedUnread = true
          touchBranch(branch.id)
          return noContent()
        }),
    ],
    [
      'PATCH',
      /^\/api\/branches\/([^/]+)$/,
      ([id], req) =>
        branchOr404(id, (branch) => {
          const pinned = bodyOf<{ pinned?: boolean }>(req).pinned
          if (typeof pinned === 'boolean') branch.pinned = pinned
          touchBranch(branch.id)
          return noContent()
        }),
    ],
    [
      'DELETE',
      /^\/api\/branches\/([^/]+)$/,
      ([id]) =>
        branchOr404(id, (branch) => {
          branch.deleted = true
          activity.touch(convos.treeOf(branch))
          return noContent()
        }),
    ],
    [
      'GET',
      /^\/api\/branches\/([^/]+)\/messages$/,
      ([id]) => branchOr404(id, (branch) => json(convos.branchMessages(branch))),
    ],
    [
      'GET',
      /^\/api\/trees\/([^/]+)\/messages$/,
      ([id]) => {
        const tree = convos.trees.get(id) ?? convos.trees.get(convos.branch(id)?.tree ?? '')
        return tree ? json(convos.treeMessages(tree)) : failure(404, `tree ${id} not found`)
      },
    ],
    [
      'GET',
      /^\/api\/branches\/([^/]+)\/leaf$/,
      ([id]) => branchOr404(id, (branch) => json({ branch_id: branch.id })),
    ],
    [
      'GET',
      /^\/api\/branches\/([^/]+)\/events$/,
      ([id], req) => {
        const asked = req.query.get('run')
        const run = asked ? runs.get(asked) : runs.active(id)
        if (!run) return failure(404, 'no active run', 'not_found')
        return sse(
          runs.follow(
            run,
            !asked && req.query.get('from') === 'round' ? 'round' : 'start',
            req.headers['last-event-id']
          )
        )
      },
    ],
    [
      'POST',
      /^\/api\/branches\/([^/]+)\/attachments\/resolve$/,
      ([id], req) =>
        branchOr404(id, (branch) => {
          const refs = bodyOf<{ refs?: unknown }>(req).refs
          if (!Array.isArray(refs) || refs.length === 0 || refs.length > MAX_RESOLVE_REFS)
            return failure(400, `refs: give 1 to ${MAX_RESOLVE_REFS}`, 'invalid_request')
          // What is not an attachment reference is left out, as what does not resolve is.
          const parsed = refs.flatMap((ref) => {
            const at = typeof ref === 'string' ? parseAttachmentUri(ref) : undefined
            return at ? [at] : []
          })
          return json({ resolved: convos.resolve(branch, parsed) })
        }),
    ],
    ['GET', /^\/api\/branches\/([^/]+)\/questions$/, () => json({ questions: [] })],
    [
      'GET',
      /^\/api\/branches\/([^/]+)\/environment$/,
      ([id]) => branchOr404(id, (b) => json({ branch_id: b.id, tree_id: b.tree, mounts: [] })),
    ],
    ['POST', /^\/api\/branches\/([^/]+)\/environment\/mounts$/, () => noContent()],
    ['DELETE', /^\/api\/branches\/([^/]+)\/environment\/mounts$/, () => noContent()],
    ['GET', /^\/api\/trees\/([^/]+)\/tasks$/, () => json({ tasks: [] })],
    [
      'GET',
      /^\/api\/branches\/([^/]+)\/inbox$/,
      ([id], req) => json({ items: inbox.list(id, req.query.get('key') ?? undefined) }),
    ],
    [
      'PATCH',
      /^\/api\/inbox\/([^/]+)\/delivery$/,
      ([item], req) => {
        const found = inbox.find(item)
        if (!found) return failure(404, `inbox item ${item} not found`, 'not_found')
        const refused = inbox.setDelivery(found, bodyOf<{ deliver?: string }>(req).deliver ?? '')
        if (refused === 'not_pending') return failure(409, 'inbox: item not pending', 'not_pending')
        if (refused === 'not_promotable')
          return failure(
            400,
            'inbox: item not promotable: isolated turn stays queued',
            'invalid_inbox_item'
          )
        return json(inbox.view(found))
      },
    ],
    [
      'DELETE',
      /^\/api\/inbox\/([^/]+)$/,
      ([item]) => {
        const found = inbox.find(item)
        if (!found) return failure(404, `inbox item ${item} not found`, 'not_found')
        if (!inbox.withdraw(found)) return failure(409, 'inbox: item not pending', 'not_pending')
        touchBranch(found.branch)
        return noContent()
      },
    ],
    ['POST', /^\/api\/trees$/, (_, req) => admission.admit('new', '', req)],
    ['POST', /^\/api\/trees\/([^/]+)\/fork$/, ([id], req) => admission.admit('fork', id, req)],
    [
      'POST',
      /^\/api\/branches\/([^/]+)\/(messages|regenerate|continue)$/,
      ([id, verb], req) => admission.admit(verb as 'messages' | 'regenerate' | 'continue', id, req),
    ],
    [
      'POST',
      /^\/api\/branches\/([^/]+)\/cancel$/,
      ([id]) => {
        const run = runs.active(id)
        if (run) runs.cancel(run)
        return noContent()
      },
    ],
    [
      'POST',
      /^\/api\/runs\/stop$/,
      (_, req) => {
        const run = runs.get(bodyOf<{ key?: string }>(req).key ?? '')
        if (run) runs.cancel(run)
        return noContent()
      },
    ],
    ['POST', /^\/api\/branches\/([^/]+)\/switch-channel$/, () => noContent()],
    [
      'POST',
      /^\/api\/questions\/([^/]+)\/(answer|presence)$/,
      () => failure(404, 'no such question'),
    ],
    [
      'POST',
      /^\/api\/files\/presign-upload$/,
      () => failure(503, 'direct upload unavailable', 'unavailable'),
    ],
    [
      'POST',
      /^\/api\/files\/upload$/,
      async (_, req) => {
        const form = req.body instanceof FormData ? req.body : undefined
        const file = form?.get('file')
        if (!(file instanceof File)) return failure(400, 'file is required', 'invalid_request')
        const dir = String(form?.get('path') || 'uploads')
        const stored = await files.put(
          file,
          file.type || 'application/octet-stream',
          dir,
          file.name
        )
        return json({
          s3_key: stored.key,
          meta: { name: file.name, size: file.size, content_type: file.type },
        })
      },
    ],
    ['GET', /^\/api\/agents$/, () => json({ agents, default_config: DEFAULT_CONFIG })],
    [
      'GET',
      /^\/api\/agents\/([^/]+)$/,
      ([id]) => {
        const agent = agents.find((a) => a.id === id)
        return agent ? json(agent) : failure(404, `agent ${id} not found`, 'not_found')
      },
    ],
    [
      'POST',
      /^\/api\/agents$/,
      (_, req) => {
        const now = new Date().toISOString()
        const agent: AgentRecord = {
          id: `agent-${++agentSeq}`,
          kind: 'custom',
          version: 1,
          read_only: false,
          spec: bodyOf<{ spec: AgentRecord['spec'] }>(req).spec,
          created_at: now,
          updated_at: now,
        }
        agents.push(agent)
        return json(agent, 201)
      },
    ],
    [
      'PUT',
      /^\/api\/agents\/([^/]+)$/,
      ([id], req) => {
        const agent = agents.find((a) => a.id === id)
        if (!agent) return failure(404, `agent ${id} not found`, 'not_found')
        agent.spec = bodyOf<{ spec: AgentRecord['spec'] }>(req).spec
        agent.version++
        agent.updated_at = new Date().toISOString()
        return json(agent)
      },
    ],
    [
      'PATCH',
      /^\/api\/agents\/([^/]+)$/,
      ([id], req) => {
        const agent = agents.find((a) => a.id === id)
        if (!agent) return failure(404, `agent ${id} not found`, 'preset_not_found')
        const body = bodyOf<{
          version?: number
          name?: string
          model?: string
          image_model?: string
          thinking?: string
          tools?: string[]
          skills?: string[]
        }>(req)
        if (typeof body.version !== 'number' || body.version !== agent.version) {
          return failure(409, 'version conflict', 'conflict')
        }
        const hasChange =
          body.name !== undefined ||
          body.model !== undefined ||
          body.image_model !== undefined ||
          body.thinking !== undefined ||
          body.tools !== undefined ||
          body.skills !== undefined
        if (!hasChange) return failure(400, 'no fields to update', 'bad_request')
        if (
          body.name !== undefined &&
          agents.some((a) => a.id !== id && a.spec.name.trim() === body.name!.trim())
        ) {
          return failure(409, 'name taken', 'name_taken')
        }
        agent.spec = {
          ...agent.spec,
          ...(body.name !== undefined ? { name: body.name } : {}),
          ...(body.model !== undefined ? { model: body.model } : {}),
          ...(body.image_model !== undefined ? { image_model: body.image_model } : {}),
          ...(body.thinking !== undefined ? { thinking: body.thinking } : {}),
          ...(body.tools !== undefined ? { tool_groups: [...body.tools] } : {}),
          ...(body.skills !== undefined ? { skills: [...body.skills] } : {}),
        }
        agent.version++
        agent.updated_at = new Date().toISOString()
        return json(agent)
      },
    ],
    [
      'DELETE',
      /^\/api\/agents\/([^/]+)$/,
      ([id]) => {
        const at = agents.findIndex((a) => a.id === id)
        if (at < 0) return failure(404, `agent ${id} not found`, 'not_found')
        agents.splice(at, 1)
        return noContent()
      },
    ],
    ['POST', /^\/api\/agents\/reorder$/, () => noContent()],
    [
      'GET',
      /^\/api\/models\/([^/]+)\/route-preview$/,
      ([id]) =>
        json({
          hops: [
            {
              channel: OFFICIAL_CHANNEL.id,
              name: OFFICIAL_CHANNEL.name,
              upstream: id,
              location: { kind: 'server' },
              available: true,
            },
          ],
        }),
    ],
  ]

  return async (req: DemoRequest): Promise<DemoResponse> => {
    if (req.method === 'GET' && req.path in STATIC) return json(STATIC[req.path])
    const setting = settings[req.path]
    if (setting) {
      if (req.method === 'PUT' || req.method === 'PATCH') Object.assign(setting, bodyOf(req))
      return json(setting)
    }
    for (const [method, pattern, handler] of routes) {
      if (method !== req.method) continue
      const match = pattern.exec(req.path)
      if (!match) continue
      const [first = '', second = ''] = match.slice(1).map((p) => decodeURIComponent(p))
      return handler([first, second], req)
    }
    console.warn('[image-demo] unhandled', req.method, req.path)
    return failure(404, `no route for ${req.method} ${req.path}`, 'not_found')
  }
}
