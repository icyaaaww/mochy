import type { Page } from '@playwright/test'
import { activitySnapshot } from './entries'
export const defaults = {
  model: 'model-a',
  thinking: null,
  system_prompt: '',
  tools: ['web', 'runner'],
  skills: [],
}
const timestamp = '2026-09-24T00:00:00Z'
export const presets = [
  {
    id: 'preset-a',
    name: 'Writer',
    description: 'A',
    model: 'model-a',
    thinking: 'off',
    system_prompt: 'write clearly',
    tools: ['web'],
    skills: ['writing'],
    created_at: timestamp,
    updated_at: timestamp,
  },
  {
    id: 'preset-b',
    name: 'Coder',
    description: 'B',
    model: 'model-b',
    thinking: 'high',
    system_prompt: 'write code',
    tools: ['runner'],
    skills: [],
    created_at: timestamp,
    updated_at: timestamp,
  },
  {
    id: 'preset-invalid',
    name: 'Unavailable model',
    model: 'removed-model',
    thinking: null,
    system_prompt: '',
    tools: [],
    skills: [],
    created_at: timestamp,
    updated_at: timestamp,
  },
]
export function gate() {
  let release!: () => void
  const promise = new Promise<void>((resolve) => {
    release = resolve
  })
  return { promise, release }
}
export async function installAgentApi(page: Page) {
  const state = {
    agents: structuredClone(presets),
    defaults: structuredClone(defaults),
    requests: [] as any[],
    saves: [] as any[],
    agentsGate: undefined as ReturnType<typeof gate> | undefined,
    registryGate: undefined as ReturnType<typeof gate> | undefined,
    runGate: undefined as ReturnType<typeof gate> | undefined,
    saveGate: undefined as ReturnType<typeof gate> | undefined,
    agentsFail: false,
    registryFail: false,
    saveFail: false,
    chatFail: false,
    agentReads: 0,
    // Model B takes levels as Gemini does: off to high.
    thinkingLevels: {
      'model-a': ['off', 'low', 'medium', 'high', 'xhigh', 'max'],
      'model-b': ['off', 'low', 'medium', 'high'],
    } as Record<string, string[]>,
    unexpected: [] as string[],
  }
  let nextId = 10
  const histories = new Map<string, any[]>(
    ['tree-a', 'tree-b'].map((id) => [
      id,
      [
        { id: nextId++, role: 'user', content: `Question ${id}`, created_at: timestamp },
        {
          id: nextId++,
          role: 'assistant',
          content: `Answer ${id}`,
          model: 'model-a',
          mode: 'agent',
          created_at: timestamp,
        },
      ],
    ])
  )
  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const path = new URL(req.url()).pathname.replace('/api/v1', '')
    if (path === '/agents' && req.method() === 'GET') {
      state.agentReads++
      await state.agentsGate?.promise
      return route.fulfill(
        state.agentsFail
          ? { status: 503, json: { error: 'config offline' } }
          : {
              json: {
                agents: state.agents,
                default_model: 'model-a',
                default_config: state.defaults,
                runtime_config_supported: true,
              },
            }
      )
    }
    if (path.startsWith('/agents') && ['POST', 'PUT'].includes(req.method())) {
      const body = req.postDataJSON()
      state.saves.push(body)
      await state.saveGate?.promise
      if (state.saveFail) return route.fulfill({ status: 500, json: { error: 'save failed' } })
      const id = req.method() === 'PUT' ? path.split('/').pop()! : `saved-${nextId++}`
      const saved = { ...body, id, created_at: timestamp, updated_at: timestamp }
      state.agents = state.agents.filter((a) => a.id !== id).concat(saved)
      return route.fulfill({ json: saved })
    }
    if (path === '/registry/tools' || path === '/skills') {
      await state.registryGate?.promise
      if (state.registryFail)
        return route.fulfill({ status: 503, json: { error: 'registry offline' } })
      return route.fulfill({
        json:
          path === '/skills'
            ? { skills: [{ name: 'writing', description: 'Write' }] }
            : { tools: ['web', 'runner'] },
      })
    }
    if (path === '/chat') {
      const body = req.postDataJSON()
      state.requests.push(body)
      await state.runGate?.promise
      // Each conversation is a tree with one branch under the conversation's id.
      if (state.chatFail) {
        const id = body.sessionId
        histories.get(id)?.push(
          {
            id: nextId++,
            role: 'user',
            content: body.messages[0].content[0].text,
            created_at: timestamp,
          },
          {
            id: nextId++,
            role: 'assistant',
            content: '抱歉，发送消息时出现错误: upstream failed',
            model: body.forwardedProps.model,
            mode: body.forwardedProps.mode,
            created_at: timestamp,
          }
        )
        return route.fulfill({
          contentType: 'text/event-stream',
          body: `data: ${JSON.stringify({ type: 'RUN_STARTED', threadId: `tree_${id}`, sessionId: id, runId: 'run-error', mode: body.forwardedProps.mode })}\n\ndata: {"type":"RUN_ERROR","code":"upstream_error","message":"upstream failed"}\n\ndata: [DONE]\n\n`,
        })
      }
      const props = body.forwardedProps,
        id = body.sessionId || `tree-new-${nextId++}`,
        reply = `Reply ${state.requests.length}`
      const history = histories.get(id) || []
      if (!body.regenerate)
        history.push({
          id: nextId++,
          role: 'user',
          content: body.messages[0].content.map((p: any) => p.text || '').join(''),
          created_at: timestamp,
        })
      history.push({
        id: nextId++,
        role: 'assistant',
        content: reply,
        model: props.model,
        mode: props.mode,
        agent_id: props.agent,
        agent_name: state.agents.find((a) => a.id === props.agent)?.name,
        created_at: timestamp,
      })
      histories.set(id, history)
      const events = [
        {
          type: 'RUN_STARTED',
          threadId: `tree_${id}`,
          sessionId: id,
          runId: 'run-test',
          mode: props.mode,
          agentId: props.agent,
          agentName: state.agents.find((a) => a.id === props.agent)?.name,
        },
        { type: 'TEXT_MESSAGE_START', messageId: `reply-${nextId}`, role: 'assistant' },
        { type: 'TEXT_MESSAGE_CONTENT', messageId: `reply-${nextId}`, delta: reply },
        { type: 'TEXT_MESSAGE_END', messageId: `reply-${nextId}` },
        { type: 'RUN_FINISHED', threadId: `tree_${id}`, runId: 'run-test' },
      ]
      return route.fulfill({
        contentType: 'text/event-stream',
        body: events.map((e) => `data: ${JSON.stringify(e)}\n\n`).join('') + 'data: [DONE]\n\n',
      })
    }
    if (path === '/sessions/activity')
      return route.fulfill({
        json: activitySnapshot(
          ...[...histories].map(([id, messages]) => ({
            id,
            title:
              id === 'tree-a'
                ? 'Conversation A'
                : id === 'tree-b'
                  ? 'Conversation B'
                  : 'New test conversation',
            last_message: messages.at(-1)?.content,
            created_at: timestamp,
            updated_at: timestamp,
          }))
        ),
      })
    if (path === '/sessions/active') return route.fulfill({ json: { runs: [] } })
    if (/\/sessions\/.+\/events$/.test(path))
      return route.fulfill({ contentType: 'text/event-stream', body: 'data: [DONE]\n\n' })
    if (/\/sessions\/.+\/tasks$/.test(path)) return route.fulfill({ json: { tasks: [] } })
    if (/\/sessions\/.+\/inbox$/.test(path)) return route.fulfill({ json: { items: [] } })
    if (path.startsWith('/sessions/') && req.method() === 'GET')
      return route.fulfill({ json: { messages: histories.get(path.split('/').pop()!) || [] } })
    if (path.endsWith('/cancel')) {
      state.runGate?.release()
      return route.fulfill({ json: {} })
    }
    if (path === '/cloud-space/files')
      return route.fulfill({
        json: {
          files: [
            {
              id: 'preview',
              name: 'preview.txt',
              path: 'preview.txt',
              is_dir: false,
              size: 6,
              content_type: 'text/plain',
              preview_kind: 'text',
              previewable: true,
              created_at: timestamp,
            },
          ],
          total: 1,
          limit: 50,
          offset: 0,
          current_path: '',
        },
      })
    if (path === '/cloud-space/files/preview/content')
      return route.fulfill({
        status: 206,
        headers: { 'content-type': 'text/plain', 'content-range': 'bytes 0-5/6' },
        body: 'hello\n',
      })
    if (path === '/cloud-space/files' && req.method() === 'POST') return route.fulfill({ json: {} })
    if (path === '/containers/terminal-container')
      return route.fulfill({
        json: {
          id: 'terminal-container',
          image: 'sandbox',
          state: 'running',
          status: 'Up',
          created: 1,
          work_dir: '/workspace',
          network_mode: 'none',
        },
      })
    if (path === '/files/presign-upload')
      return route.fulfill({ status: 503, json: { error: 'direct upload unavailable' } })
    if (path === '/files/upload-to-s3') return route.fulfill({ json: { s3_key: 'test/image.png' } })
    if (path === '/containers')
      return route.fulfill({
        json: [
          {
            id: 'terminal-container',
            image: 'sandbox',
            state: 'running',
            status: 'Up',
            created: 1,
            work_dir: '/workspace',
            network_mode: 'none',
          },
        ],
      })
    const responses: Record<string, unknown> = {
      '/models': ['a', 'b'].map((s, index) => ({
        id: `model-${s}`,
        name: `Model ${s.toUpperCase()}`,
        description: '',
        position: index,
        provider_priority_enabled: false,
        created_at: timestamp,
        updated_at: timestamp,
      })),
      '/providers': [],
      // The deployment's official channels: none here. Routing orders them with the user's own.
      '/providers/official': { channels: [] },
      '/request-formats': { formats: [] },
      '/preferences': {},
    }
    if (path in responses) return route.fulfill({ json: responses[path] })
    const thinking = path.match(/^\/models\/([^/]+)\/thinking$/)
    if (thinking)
      return route.fulfill({
        json: { levels: state.thinkingLevels[decodeURIComponent(thinking[1]!)] ?? [] },
      })
    state.unexpected.push(`${req.method()} ${path}`)
    return route.fulfill({ json: {} })
  })
  await page.routeWebSocket(/\/containers\/terminal-container\/terminal/, (ws) => {
    ws.send(JSON.stringify({ type: 'ready' }))
    ws.send(Buffer.from('ready\r\n$ '))
  })
  return state
}
