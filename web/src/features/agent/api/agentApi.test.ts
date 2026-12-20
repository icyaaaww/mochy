import { beforeEach, describe, expect, it, vi } from 'vitest'
import { chatApiClient } from '@/shared/api/base'
import { createHttpStatusError } from '@/shared/api/errors'
import {
  createAgent,
  deleteAgent,
  fetchAgents,
  fetchMemorySections,
  fetchRegistrySkills,
  fetchRegistryTools,
  patchAgentOverrides,
  reorderAgents,
  updateAgent,
} from './agentApi'

vi.mock('@/shared/api/base', () => ({
  chatApiClient: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    patch: vi.fn(),
    delete: vi.fn(),
  },
}))

const get = vi.mocked(chatApiClient.get)
const post = vi.mocked(chatApiClient.post)
const put = vi.mocked(chatApiClient.put)
const patch = vi.mocked(chatApiClient.patch)
const del = vi.mocked(chatApiClient.delete)

beforeEach(() => {
  vi.clearAllMocks()
})

describe('agentApi (native /api/*)', () => {
  it('filters read_only built-ins and maps nested spec & default_config on GET /api/agents', async () => {
    get.mockResolvedValue({
      data: {
        agents: [
          {
            id: 'builtin:agent',
            kind: 'builtin',
            version: 1,
            read_only: true,
            spec: { name: 'Agent', instructions: '', mode: 'agent', tool_groups: ['fs'] },
          },
          {
            id: 'agent_1',
            kind: 'user',
            version: 3,
            read_only: false,
            spec: {
              name: 'Coder',
              description: 'Writes code',
              instructions: 'Read first.',
              model: 'mdl_123',
              model_key: 'claude-opus-5-5',
              thinking: 'high',
              mode: 'agent',
              tool_groups: ['runner', 'web'],
              skills: ['review'],
            },
            created_at: '2026-11-20T00:00:00Z',
            updated_at: '2026-11-21T00:00:00Z',
          },
        ],
        default_config: {
          model: 'mdl_123',
          model_key: 'claude-opus-5-5',
          thinking: '',
          instructions: 'Default prompt',
          tool_groups: ['agent', 'runner', 'web'],
          skills: [],
        },
      },
    })

    const res = await fetchAgents()
    expect(get).toHaveBeenCalledWith(
      '/api/agents',
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
    expect(res.agents).toEqual([
      {
        id: 'agent_1',
        version: 3,
        mode: 'agent',
        name: 'Coder',
        description: 'Writes code',
        system_prompt: 'Read first.',
        model: 'claude-opus-5-5',
        thinking: 'high',
        tools: ['runner', 'web'],
        skills: ['review'],
        memory_sections: [],
        envPolicy: 'default',
        created_at: '2026-11-20T00:00:00Z',
        updated_at: '2026-11-21T00:00:00Z',
      },
    ])
    expect(res.default_config).toEqual({
      model: 'claude-opus-5-5',
      thinking: null,
      system_prompt: 'Default prompt',
      tools: ['agent', 'runner', 'web'],
      skills: [],
    })
  })

  it('sends nested spec with mode=agent on POST and version on PUT/DELETE', async () => {
    const serverAgent = {
      id: 'agent_abc',
      kind: 'user',
      version: 2,
      read_only: false,
      spec: {
        name: 'Writer',
        description: 'Docs',
        instructions: 'Write clearly.',
        model: 'mdl_1',
        model_key: 'gpt-6',
        thinking: 'medium',
        mode: 'agent' as const,
        tool_groups: ['web'],
        skills: ['edit'],
      },
      created_at: '2026-11-22T00:00:00Z',
      updated_at: '2026-11-22T00:00:00Z',
    }
    post.mockResolvedValue({ data: serverAgent })
    put.mockResolvedValue({ data: { ...serverAgent, version: 3 } })
    del.mockResolvedValue({ data: '' })

    const created = await createAgent({
      name: 'Writer',
      description: 'Docs',
      system_prompt: 'Write clearly.',
      model: 'gpt-6',
      thinking: 'medium',
      tools: ['web'],
      skills: ['edit'],
    })
    expect(post).toHaveBeenCalledWith(
      '/api/agents',
      {
        spec: {
          name: 'Writer',
          description: 'Docs',
          instructions: 'Write clearly.',
          model: 'gpt-6',
          thinking: 'medium',
          mode: 'agent',
          tool_groups: ['web'],
          skills: ['edit'],
        },
      },
      expect.anything()
    )
    expect(created.version).toBe(2)

    const updated = await updateAgent('agent_abc', {
      version: 2,
      name: 'Writer',
      description: 'Docs',
      system_prompt: 'Write clearly.',
      model: 'gpt-6',
      thinking: null,
      tools: ['web'],
      skills: ['edit'],
    })
    expect(put).toHaveBeenCalledWith(
      '/api/agents/agent_abc',
      {
        version: 2,
        spec: expect.objectContaining({ mode: 'agent', thinking: '' }),
      },
      expect.anything()
    )
    expect(updated.version).toBe(3)

    await deleteAgent('agent_abc', 3)
    expect(del).toHaveBeenCalledWith(
      '/api/agents/agent_abc',
      expect.objectContaining({ params: { version: 3 } })
    )

    await reorderAgents(['agent_abc'])
    expect(post).toHaveBeenCalledWith('/api/agents/reorder', { ids: ['agent_abc'] })
  })

  it('preserves mode=chat on GET/PUT and sends sparse overrides on PATCH /api/agents/{id}', async () => {
    const serverChatAgent = {
      id: 'agent_chat',
      kind: 'user',
      version: 4,
      read_only: false,
      spec: {
        name: 'Talker',
        description: 'Chat persona',
        instructions: 'Keep it brief.',
        model: 'mdl_1',
        model_key: 'gpt-6',
        image_model: '',
        thinking: 'low',
        mode: 'chat' as const,
        tool_groups: [],
        skills: [],
      },
      created_at: '2026-11-22T00:00:00Z',
      updated_at: '2026-11-22T00:00:00Z',
    }
    put.mockResolvedValueOnce({ data: serverChatAgent })
    const updated = await updateAgent('agent_chat', {
      version: 3,
      mode: 'chat',
      name: 'Talker',
      description: 'Chat persona',
      system_prompt: 'Keep it brief.',
      model: 'gpt-6',
      thinking: 'low',
      tools: [],
      skills: [],
    })
    expect(put).toHaveBeenCalledWith(
      '/api/agents/agent_chat',
      {
        version: 3,
        spec: expect.objectContaining({ mode: 'chat' }),
      },
      expect.anything()
    )
    expect(updated.mode).toBe('chat')

    patch.mockResolvedValueOnce({ data: { ...serverChatAgent, version: 5 } })
    const patched = await patchAgentOverrides('agent_chat', {
      version: 4,
      name: 'Talker',
      thinking: 'off',
      tools: [],
      image_model: '',
    })
    expect(patch).toHaveBeenCalledWith(
      '/api/agents/agent_chat',
      {
        version: 4,
        name: 'Talker',
        thinking: 'off',
        tools: [],
        image_model: '',
      },
      expect.anything()
    )
    expect(patched.version).toBe(5)
  })

  it('reads switchable groups from /api/tools and filters disable_model_invocation on /api/skills', async () => {
    get.mockResolvedValueOnce({
      data: { tools: [{ name: 'Read' }], groups: ['agent', 'runner', 'web'] },
    })
    expect(await fetchRegistryTools()).toEqual({ tools: ['agent', 'runner', 'web'] })
    expect(get).toHaveBeenCalledWith('/api/tools', expect.anything())

    get.mockResolvedValueOnce({
      data: {
        skills: [
          { name: 'review', description: 'Code review' },
          { name: 'secret', description: 'Hidden', disable_model_invocation: true },
        ],
      },
    })
    expect(await fetchRegistrySkills()).toEqual({
      skills: [{ name: 'review', description: 'Code review' }],
    })
    expect(get).toHaveBeenCalledWith('/api/skills', expect.anything())
  })

  it('reads memory sections from a spec and sends them only when the request names them', async () => {
    const spec = {
      name: 'Coder',
      instructions: '',
      mode: 'agent' as const,
      memory_sections: ['work', 'home'],
    }
    const serverAgent = { id: 'agent_1', kind: 'user', version: 2, read_only: false, spec }
    put.mockResolvedValue({ data: serverAgent })
    const base = { version: 1, name: 'Coder', system_prompt: '' }

    const updated = await updateAgent('agent_1', { ...base, memory_sections: ['work', 'home'] })
    expect(updated.memory_sections).toEqual(['work', 'home'])
    expect(put.mock.calls[0]?.[1]).toMatchObject({
      spec: { memory_sections: ['work', 'home'] },
    })

    // Not named: left out, so the server keeps what it has.
    await updateAgent('agent_1', base)
    const sent = (put.mock.calls[1]?.[1] as { spec: Record<string, unknown> }).spec
    expect('memory_sections' in sent).toBe(false)

    // [] is sent as [], which clears them.
    await updateAgent('agent_1', { ...base, memory_sections: [] })
    expect(put.mock.calls[2]?.[1]).toMatchObject({ spec: { memory_sections: [] } })
  })

  it('lists memory sections, and passes any failure on, a 404 included', async () => {
    get.mockResolvedValueOnce({
      data: {
        sections: [{ name: 'go-infra', description: 'Go 工具链' }, { name: 'new' }],
      },
    })
    expect(await fetchMemorySections()).toEqual([
      { name: 'go-infra', description: 'Go 工具链' },
      { name: 'new', description: '' },
    ])
    expect(get).toHaveBeenCalledWith('/api/memory/sections', expect.anything())

    get.mockRejectedValueOnce(createHttpStatusError(404, 'Not Found', {}))
    await expect(fetchMemorySections()).rejects.toThrow()

    get.mockRejectedValue(createHttpStatusError(500, 'Internal Server Error', {}))
    await expect(fetchMemorySections()).rejects.toThrow()
  })

  it('persists default_lock_env independently without writing legacy env_policy, while reading both', async () => {
    const serverAgent = {
      id: 'agent_iso',
      kind: 'user',
      version: 1,
      read_only: false,
      spec: {
        name: 'Sandbox Reviewer',
        instructions: 'Review untrusted repo.',
        mode: 'agent' as const,
        default_lock_env: true,
      },
    }
    post.mockResolvedValueOnce({ data: serverAgent })
    const created = await createAgent({
      name: 'Sandbox Reviewer',
      system_prompt: 'Review untrusted repo.',
      envPolicy: 'isolated',
    })
    expect(created.envPolicy).toBe('isolated')
    const createdBody = post.mock.calls.at(-1)?.[1] as { spec: Record<string, unknown> }
    expect(createdBody.spec.default_lock_env).toBe(true)
    expect(createdBody.spec).not.toHaveProperty('env_policy')

    put.mockResolvedValueOnce({
      data: { ...serverAgent, version: 2, spec: { ...serverAgent.spec, default_lock_env: false } },
    })
    const updated = await updateAgent('agent_iso', {
      version: 1,
      name: 'Sandbox Reviewer',
      system_prompt: 'Review untrusted repo.',
      envPolicy: 'default',
    })
    expect(updated.envPolicy).toBe('default')
    const updatedBody = put.mock.calls.at(-1)?.[1] as { spec: Record<string, unknown> }
    expect(updatedBody.spec.default_lock_env).toBe(false)
    expect(updatedBody.spec).not.toHaveProperty('env_policy')
  })
})
