import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAgentStore } from './agentStore'
import { useAgentManagement } from '@/features/agent/composables/useAgentManagement'
import {
  createAgent,
  deleteAgent,
  fetchAgents,
  fetchRegistrySkills,
  fetchRegistryTools,
  patchAgentOverrides,
  reorderAgents,
  updateAgent,
} from '@/features/agent/api/agentApi'
import { notifyAccountReset } from '@/shared/lib/accountReset'
import type { Agent, AgentListResponse } from '@/features/agent/types'

vi.mock('@/features/agent/api/agentApi', () => ({
  fetchAgents: vi.fn(),
  fetchRegistryTools: vi.fn(),
  fetchRegistrySkills: vi.fn(),
  createAgent: vi.fn(),
  updateAgent: vi.fn(),
  patchAgentOverrides: vi.fn(),
  deleteAgent: vi.fn(),
  reorderAgents: vi.fn(),
}))
vi.mock('@/shared/api/base', () => ({
  onRuntimeApiOriginChange: vi.fn(() => () => {}),
}))

const makeAgent = (id: string, version = 1, systemPrompt = 'prompt'): Agent => ({
  id,
  version,
  mode: 'agent',
  name: id,
  system_prompt: systemPrompt,
  model: 'model-a',
  thinking: 'high',
  tools: ['web'],
  skills: [],
  created_at: '',
  updated_at: '',
})

describe('useAgentStore refresh coordinator', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('keeps the newer tools and skills when a previous page finishes loading last', async () => {
    const chat = useAgentManagement()
    const settings = useAgentManagement()
    let release!: () => void
    const pending = new Promise<void>((resolve) => (release = resolve))
    vi.mocked(fetchRegistryTools)
      .mockResolvedValueOnce({ tools: ['old'] })
      .mockResolvedValueOnce({ tools: ['web'] })
    vi.mocked(fetchRegistrySkills)
      .mockReturnValueOnce(pending.then(() => ({ skills: [] })))
      .mockResolvedValueOnce({ skills: [{ name: 'writing', description: 'Write' }] })

    const older = chat.loadRegistry()
    expect(await settings.loadRegistry()).toBe(true)
    release()
    await older
    expect(settings.registryTools.value).toEqual(['web'])
    expect(settings.registrySkills.value).toEqual([{ name: 'writing', description: 'Write' }])
  })

  it('accepts an earlier success when the newer registry load failed', async () => {
    const store = useAgentStore()
    let release!: () => void
    const pending = new Promise<void>((resolve) => (release = resolve))
    vi.mocked(fetchRegistryTools)
      .mockResolvedValueOnce({ tools: ['web'] })
      .mockResolvedValueOnce({ tools: ['runner'] })
    vi.mocked(fetchRegistrySkills)
      .mockReturnValueOnce(pending.then(() => ({ skills: [] })))
      .mockRejectedValueOnce(new Error('offline'))

    const older = store.loadRegistry()
    expect(await store.loadRegistry()).toBe(false)
    release()
    expect(await older).toBe(true)
    expect(store.registryTools).toEqual(['web'])
  })

  it('clears the registry on account reset and ignores replies from the previous account', async () => {
    const store = useAgentStore()
    vi.mocked(fetchRegistryTools).mockResolvedValue({ tools: ['web'] })
    vi.mocked(fetchRegistrySkills).mockResolvedValue({
      skills: [{ name: 'writing', description: 'Write' }],
    })
    await store.loadRegistry()
    const pending = store.loadRegistry()
    notifyAccountReset()
    await pending
    expect(store.registryTools).toEqual([])
    expect(store.registrySkills).toEqual([])
  })

  it('refreshes silently in background without flipping isLoading to true', async () => {
    let resolveFetch!: (res: AgentListResponse) => void
    vi.mocked(fetchAgents).mockImplementationOnce(
      () =>
        new Promise((r) => {
          resolveFetch = r
        })
    )
    const store = useAgentStore()
    const pending = store.refreshInBackground()
    expect(store.isLoading).toBe(false)

    resolveFetch({ agents: [makeAgent('a1', 2, 'fresh')] })
    expect(await pending).toBe(true)
    expect(store.isLoading).toBe(false)
    expect(store.loaded).toBe(true)
    expect(store.agents[0]?.system_prompt).toBe('fresh')
  })

  it('re-fetches without publishing a known-stale GET snapshot when invalidation arrives mid-flight', async () => {
    let resolveFirst!: (res: AgentListResponse) => void
    let resolveSecond!: (res: AgentListResponse) => void
    vi.mocked(fetchAgents)
      .mockImplementationOnce(
        () =>
          new Promise((r) => {
            resolveFirst = r
          })
      )
      .mockImplementationOnce(
        () =>
          new Promise((r) => {
            resolveSecond = r
          })
      )

    const store = useAgentStore()
    store.agents = [makeAgent('a1', 1, 'v1')]
    const first = store.refreshInBackground()
    // Coalesced invalidation sets staleDuringFetch instead of starting a parallel GET
    const second = store.refreshInBackground()
    expect(fetchAgents).toHaveBeenCalledTimes(1)

    // First response is missing a1 (stale); because staleDuringFetch is true, it must NOT be
    // published to store.agents (which would falsely drop overrides in reconcileWithAgents).
    resolveFirst({ agents: [] })
    await Promise.resolve()
    await Promise.resolve()
    expect(fetchAgents).toHaveBeenCalledTimes(2)
    expect(store.agents).toEqual([makeAgent('a1', 1, 'v1')])

    resolveSecond({ agents: [makeAgent('a1', 2, 'v2')] })
    await Promise.all([first, second])
    expect(store.agents[0]?.version).toBe(2)
    expect(store.agents[0]?.system_prompt).toBe('v2')
  })

  it('drops stale GET on mid-flight local write and triggers one follow-up fetch for concurrent remote changes', async () => {
    let resolveFirst!: (res: AgentListResponse) => void
    let resolveSecond!: (res: AgentListResponse) => void
    vi.mocked(fetchAgents)
      .mockImplementationOnce(
        () =>
          new Promise((r) => {
            resolveFirst = r
          })
      )
      .mockImplementationOnce(
        () =>
          new Promise((r) => {
            resolveSecond = r
          })
      )
    const store = useAgentStore()
    const pending = store.refreshInBackground()
    store.upsertAgent(makeAgent('a1', 3, 'local-v3'))

    // First GET is older than local write: must not clobber a1@v3 and must trigger follow-up GET.
    resolveFirst({ agents: [makeAgent('a1', 1, 'stale-v1'), makeAgent('a2', 1, 'remote-a2')] })
    await Promise.resolve()
    await Promise.resolve()
    expect(store.agents).toEqual([makeAgent('a1', 3, 'local-v3')])
    expect(fetchAgents).toHaveBeenCalledTimes(2)

    resolveSecond({ agents: [makeAgent('a1', 3, 'local-v3'), makeAgent('a2', 1, 'remote-a2')] })
    await pending
    expect(store.agents.map((a) => `${a.id}@${a.version}`)).toEqual(['a1@3', 'a2@1'])
  })

  it('enforces monotonic version in upsertAgent so late older responses never overwrite newer SSE state', () => {
    const store = useAgentStore()
    store.upsertAgent(makeAgent('a1', 3, 'sse-v3'))
    store.upsertAgent(makeAgent('a1', 2, 'late-v2'))
    expect(store.agents).toHaveLength(1)
    expect(store.agents[0]?.version).toBe(3)
    expect(store.agents[0]?.system_prompt).toBe('sse-v3')

    store.upsertAgent(makeAgent('a1', 4, 'fresh-v4'))
    expect(store.agents[0]?.version).toBe(4)
    expect(store.agents[0]?.system_prompt).toBe('fresh-v4')
  })

  it('ignores in-flight GET and cross-account write responses after account reset', async () => {
    const store = useAgentStore()
    const management = useAgentManagement()

    // Account switch resets store and drops any in-flight GET
    let resolveGet!: (res: AgentListResponse) => void
    vi.mocked(fetchAgents).mockImplementationOnce(
      () =>
        new Promise((r) => {
          resolveGet = r
        })
    )
    const pendingGet = store.refreshInBackground()
    notifyAccountReset()
    expect(store.agents).toEqual([])
    expect(store.loaded).toBe(false)

    resolveGet({ agents: [makeAgent('old-account', 1)] })
    await pendingGet
    expect(store.agents).toEqual([])
    expect(store.loaded).toBe(false)

    // In-flight add/edit/patch/remove from account A must never mutate account B's store.
    let resolveAdd!: (a: Agent) => void
    let resolveEdit!: (a: Agent) => void
    let resolvePatch!: (a: Agent) => void
    let resolveDelete!: () => void
    vi.mocked(createAgent).mockImplementationOnce(() => new Promise((r) => (resolveAdd = r)))
    vi.mocked(updateAgent).mockImplementationOnce(() => new Promise((r) => (resolveEdit = r)))
    vi.mocked(patchAgentOverrides).mockImplementationOnce(
      () => new Promise((r) => (resolvePatch = r))
    )
    vi.mocked(deleteAgent).mockImplementationOnce(() => new Promise((r) => (resolveDelete = r)))

    store.agents = [makeAgent('shared-id', 1, 'acct-a')]
    const pAdd = management.addAgent({ name: 'a', system_prompt: '' })
    const pEdit = management.editAgent('shared-id', { version: 1, name: 'a', system_prompt: '' })
    const pPatch = management.patchAgent('shared-id', { version: 1, thinking: 'low' })
    const pDel = management.removeAgent('shared-id', 1)

    // Switch to account B and seed account B's preset
    notifyAccountReset()
    store.upsertAgent(makeAgent('shared-id', 1, 'acct-b'))

    resolveAdd(makeAgent('acct-a-new', 1, 'from-a'))
    resolveEdit(makeAgent('shared-id', 2, 'from-a-edit'))
    resolvePatch(makeAgent('shared-id', 2, 'from-a-patch'))
    resolveDelete()
    await Promise.all([pAdd, pEdit, pPatch, pDel])

    expect(store.agents).toEqual([makeAgent('shared-id', 1, 'acct-b')])
  })

  it('defers background refresh during the 300ms drag-reorder debounce and applies it after reorder settles', async () => {
    vi.mocked(reorderAgents).mockResolvedValueOnce()
    vi.mocked(fetchAgents).mockResolvedValueOnce({
      agents: [makeAgent('b', 1), makeAgent('a', 2, 'updated-after-reorder')],
    })

    const store = useAgentStore()
    store.agents = [makeAgent('a', 1), makeAgent('b', 1)]

    expect(store.reorderAgent(0, 1)).toBe(true)
    expect(store.agents.map((a) => a.id)).toEqual(['b', 'a'])

    // Background SSE invalidation arrives before debounce fires: deferred, does not clobber order.
    await store.refreshInBackground()
    expect(fetchAgents).not.toHaveBeenCalled()
    expect(store.agents.map((a) => a.id)).toEqual(['b', 'a'])

    // Advance past 300ms debounce: reorderAgents runs, then deferred background refresh runs.
    await vi.advanceTimersByTimeAsync(300)
    expect(reorderAgents).toHaveBeenCalledWith(['b', 'a'])
    expect(fetchAgents).toHaveBeenCalledTimes(1)
    expect(store.agents.map((a) => a.id)).toEqual(['b', 'a'])
    expect(store.agents[1]?.system_prompt).toBe('updated-after-reorder')
  })

  it('preserves local drag order and updates defaultConfig/loaded during foreground loadAgents, then syncs after reorder', async () => {
    vi.mocked(reorderAgents).mockResolvedValueOnce()
    vi.mocked(fetchAgents)
      .mockResolvedValueOnce({
        agents: [makeAgent('a', 2, 'a-fg'), makeAgent('b', 2, 'b-fg')],
        default_config: {
          model: 'model-a',
          thinking: null,
          system_prompt: 'defaults',
          tools: ['web'],
          skills: [],
        },
      })
      .mockResolvedValueOnce({
        agents: [makeAgent('b', 2, 'b-fg'), makeAgent('a', 2, 'a-fg')],
      })

    const store = useAgentStore()
    store.agents = [makeAgent('a', 1), makeAgent('b', 1)]
    expect(store.reorderAgent(0, 1)).toBe(true)
    expect(store.agents.map((a) => a.id)).toEqual(['b', 'a'])

    // Foreground load updates defaultConfig, loaded, and preset contents without clobbering local drag order.
    expect(await store.loadAgents()).toBe(true)
    expect(store.loaded).toBe(true)
    expect(store.defaultConfig?.system_prompt).toBe('defaults')
    expect(store.agents.map((a) => a.id)).toEqual(['b', 'a'])
    expect(store.agents[0]?.system_prompt).toBe('b-fg')
    expect(store.agents[1]?.system_prompt).toBe('a-fg')

    // After reorder persists, deferred background refresh runs once to sync authoritative order.
    await vi.advanceTimersByTimeAsync(300)
    expect(reorderAgents).toHaveBeenCalledWith(['b', 'a'])
    expect(fetchAgents).toHaveBeenCalledTimes(2)
  })
})
