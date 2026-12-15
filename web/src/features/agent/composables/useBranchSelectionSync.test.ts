import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { effectScope, nextTick, ref } from 'vue'
import { ApiClientError } from '@/shared/api/errors'
import { readAppStorage, removeAppStorage, writeAppStorage } from '@/shared/lib/storage/appStorage'
import { writeJsonCache } from '@/shared/lib/storage/jsonCache'
import { useAgentStore } from '../stores/agentStore'
import { useAgentSession } from './useAgentSession'
import {
  getBranchAgentSelection,
  putBranchAgentSelection,
  type BranchSelectionResponse,
} from '../api/branchSelectionApi'
import { patchAgentOverrides } from '../api/agentApi'
import type { Agent } from '../types'

vi.mock('../api/branchSelectionApi', () => ({
  getBranchAgentSelection: vi.fn(),
  putBranchAgentSelection: vi.fn(),
}))

vi.mock('../api/agentApi', () => ({
  createAgent: vi.fn(),
  updateAgent: vi.fn(),
  patchAgentOverrides: vi.fn(),
  fetchAgents: vi.fn(),
  fetchRegistryTools: vi.fn(),
  fetchRegistrySkills: vi.fn(),
  reorderAgents: vi.fn(),
}))

const mockGet = vi.mocked(getBranchAgentSelection)
const mockPut = vi.mocked(putBranchAgentSelection)
const mockPatch = vi.mocked(patchAgentOverrides)

const savedPreset: Agent = {
  id: 'p1',
  version: 1,
  mode: 'agent',
  name: 'Helper',
  model: 'model-a',
  tools: ['web'],
  skills: [],
  system_prompt: 'be concise',
  created_at: '',
  updated_at: '',
}

const makeModels = () =>
  ref([
    { id: 'model-a', catalogId: 'mdl_a', name: 'A', description: '' },
    { id: 'model-b', catalogId: 'mdl_b', name: 'B', description: '' },
    {
      id: 'img-1',
      catalogId: 'mdl_img1',
      name: 'Image 1',
      description: '',
      modalities: { in: ['text'], out: ['image'] },
      supportsTools: false,
    },
  ])

const flushMicrotasks = async () => {
  for (let i = 0; i < 6; i++) await Promise.resolve()
  await nextTick()
}

function createDeferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (err: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

describe('branch selection sync in useAgentSession', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    localStorage.clear()
  })

  function setup(onBranchSyncError = vi.fn()) {
    const store = useAgentStore()
    store.registryTools = ['web', 'image']
    store.agents = [structuredClone(savedPreset)]
    store.loaded = true
    store.defaultConfig = {
      model: 'model-a',
      thinking: null,
      system_prompt: '',
      tools: ['web'],
      skills: [],
    }
    const models = makeModels()
    const scope = effectScope()
    const session = scope.run(() =>
      useAgentSession(models, () => 'model-a', { onBranchSyncError })
    )!
    session.ready.value = true
    return { store, session, scope, onBranchSyncError }
  }

  it('hydrates from server selection, preserves version, and does not write localStorage on bound edits', async () => {
    const { session, scope } = setup()
    writeAppStorage(
      'lastManualChatSelection',
      JSON.stringify({ mode: 'agent', modelId: 'model-a' })
    )
    const beforeStorage = readAppStorage('lastManualChatSelection')

    mockGet.mockResolvedValueOnce({
      from: 'run',
      version: 2,
      selection: { preset_id: 'p1', model: 'mdl_a', tools: ['web'] },
    })
    mockPut.mockResolvedValueOnce({
      from: 'branch',
      version: 3,
      selection: {
        preset_id: 'p1',
        model: 'mdl_a',
        tools: ['web', 'image'],
        image_model: 'mdl_img1',
      },
    })

    const onLegacyFallback = vi.fn()
    session.bindBranch('br-1', { hydrate: true, onLegacyFallback })
    await flushMicrotasks()

    expect(onLegacyFallback).not.toHaveBeenCalled()
    expect(session.activeId.value).toBe('p1')

    session.setField('tools', ['web', 'image'])
    session.setImageModel('img-1')
    await flushMicrotasks()

    expect(mockPut).toHaveBeenCalledTimes(1)
    expect(mockPut.mock.calls[0]?.[0]).toBe('br-1')
    expect(mockPut.mock.calls[0]?.[2]).toBe(2)
    expect(readAppStorage('lastManualChatSelection')).toBe(beforeStorage)
    scope.stop()
  })

  const chat = { preset_id: 'builtin:chat', model: 'model-a' }
  const writing = { name: 'writing', description: '' }

  it('restores only available skills on the same account, branch and saved version after a Chat run', async () => {
    const { session, store, scope } = setup()
    store.registrySkills = [writing, { name: 'removed', description: '' }]
    session.bindBranch('a', { hydrate: false })
    mockPut.mockResolvedValueOnce({ from: 'branch', version: 1, selection: chat })
    session.setField('skills', ['writing', 'removed'])
    session.switchMode('chat')
    await flushMicrotasks()
    expect(mockPut.mock.calls[0]?.[1]).toMatchObject({ chat: true })
    expect(mockPut.mock.calls[0]?.[1]).not.toHaveProperty('inline')
    expect(readAppStorage('lastManualChatSelection')).toBeNull()
    scope.stop()

    const reopened = setup()
    reopened.store.registrySkills = [writing]
    async function open(branch: string, version: number) {
      reopened.session.newSession()
      mockGet.mockResolvedValueOnce({ from: 'run', version, selection: chat })
      reopened.session.bindBranch(branch)
      await flushMicrotasks()
      expect(reopened.session.mode.value).toBe('chat')
      return reopened.session.draft.value.skills
    }
    expect(await open('b', 1)).toEqual([])
    expect(await open('a', 1)).toEqual(['writing'])
    writeJsonCache('authUser', { sub: 'other' })
    expect(await open('a', 1)).toEqual([])
    removeAppStorage('authUser')
    expect(await open('a', 2)).toEqual([])
    reopened.scope.stop()
  })

  it('keeps the live preset when the Chat save finishes after leaving the branch', async () => {
    const { session, store, scope } = setup()
    const save = createDeferred<BranchSelectionResponse>()
    store.registrySkills = [writing, { name: 'new', description: '' }]
    store.agents = [{ ...savedPreset, skills: ['writing'] }]
    session.bindBranch('a', { hydrate: false })
    mockPut.mockReturnValueOnce(save.promise)
    session.select('p1')
    session.setField('skills', [])
    session.setField('skills', ['writing'])
    session.switchMode('chat')
    await flushMicrotasks()
    expect(mockPut).toHaveBeenCalledTimes(1)

    session.newSession()
    session.bindBranch('b', { hydrate: false })
    const saved = { from: 'branch', version: 1, selection: chat } as const
    save.resolve(saved)
    await flushMicrotasks()
    expect(session.activeId.value).toBe('temporary')
    store.agents = [{ ...savedPreset, skills: ['new'] }]
    session.newSession()
    mockGet.mockResolvedValueOnce(saved)
    session.bindBranch('a')
    await flushMicrotasks()
    expect(session.mode.value).toBe('chat')
    expect(session.activeId.value).toBe('p1')
    session.switchMode('agent')
    expect(session.draft.value.skills).toEqual(['new'])
    expect(session.settings()).toMatchObject({ presetId: 'p1' })
    session.newSession()
    scope.stop()
  })

  it('keeps an explicit clear on its own preset and drops it when the preset disappears', async () => {
    const { session, store, scope } = setup()
    store.registrySkills = [writing]
    store.agents = [{ ...savedPreset, skills: ['writing'] }]
    session.bindBranch('a', { hydrate: false })
    mockPut.mockResolvedValueOnce({ from: 'branch', version: 1, selection: chat })
    session.select('p1')
    session.setField('skills', [])
    session.switchMode('chat')
    await flushMicrotasks()

    const saved = { from: 'branch', version: 1, selection: chat } as const
    mockGet.mockResolvedValueOnce(saved).mockResolvedValueOnce(saved)
    session.newSession()
    session.bindBranch('a')
    await flushMicrotasks()
    expect(session.mode.value).toBe('chat')
    expect(session.activeId.value).toBe('p1')
    session.switchMode('agent')
    expect(session.settings()).toMatchObject({ presetId: 'p1', overrides: { skills: [] } })
    session.newSession()
    store.agents = []
    session.bindBranch('a')
    await flushMicrotasks()
    expect(session.activeId.value).toBe('temporary')
    expect(session.draft.value.skills).toEqual([])
    scope.stop()
  })

  it('invokes legacy fallback when server returns from="legacy"', async () => {
    const { session, scope } = setup()
    mockGet.mockResolvedValueOnce({ from: 'legacy', version: 0 })

    const onLegacyFallback = vi.fn()
    session.bindBranch('br-legacy', { hydrate: true, onLegacyFallback })
    await flushMicrotasks()

    expect(onLegacyFallback).toHaveBeenCalledTimes(1)
    scope.stop()
  })

  it('waits for in-flight hydration version before PUTing pre-emptive user edits without false 409', async () => {
    const onErr = vi.fn()
    const { session, scope } = setup(onErr)
    const deferred = createDeferred<BranchSelectionResponse>()
    mockGet.mockReturnValueOnce(deferred.promise)
    mockPut.mockResolvedValueOnce({
      from: 'branch',
      version: 4,
      selection: { preset_id: 'p1', model: 'mdl_b' },
    })

    session.bindBranch('br-race', { hydrate: true })
    session.select('p1')
    session.setField('model', 'model-b')
    await flushMicrotasks()

    // PUT must wait for GET to supply the authoritative server version (3).
    expect(mockPut).not.toHaveBeenCalled()

    deferred.resolve({ from: 'branch', version: 3, selection: { preset_id: 'p1', model: 'mdl_a' } })
    await flushMicrotasks()

    // Late GET must not overwrite the user's newer edit, and PUT uses server version 3.
    expect(session.draft.value.model).toBe('model-b')
    expect(mockPut).toHaveBeenCalledTimes(1)
    expect(mockPut.mock.calls[0]?.[2]).toBe(3)
    expect(onErr).not.toHaveBeenCalled()
    scope.stop()
  })

  it('discards late GET responses after switching conversations via sessionVersion guard', async () => {
    const { session, scope } = setup()
    const deferred = createDeferred<BranchSelectionResponse>()
    mockGet.mockReturnValueOnce(deferred.promise)

    session.bindBranch('br-old', { hydrate: true })
    // Switch away to a new conversation before GET resolves.
    session.newSession()

    deferred.resolve({
      from: 'branch',
      version: 2,
      selection: { preset_id: 'p1', model: 'mdl_b' },
    })
    await flushMicrotasks()

    expect(session.activeId.value).toBe('temporary')
    expect(session.draft.value.model).toBe('model-a')
    scope.stop()
  })

  it('keeps unbound new sessions writing localStorage with zero PUT calls', async () => {
    const { session, scope } = setup()
    session.bindBranch(undefined)
    session.select('p1')
    session.setField('model', 'model-b')
    await flushMicrotasks()

    expect(mockPut).not.toHaveBeenCalled()
    const stored = readAppStorage('lastManualChatSelection')
    expect(stored).toContain('p1')
    expect(stored).toContain('model-b')
    scope.stop()
  })

  it('reloads, rolls back UI and imageParams, and reports error on 409 conflict', async () => {
    const onErr = vi.fn()
    const { session, scope } = setup(onErr)
    mockGet
      .mockResolvedValueOnce({
        from: 'branch',
        version: 1,
        selection: { preset_id: 'p1', model: 'mdl_a' },
      })
      .mockResolvedValueOnce({
        from: 'branch',
        version: 2,
        selection: { preset_id: 'p1', model: 'mdl_b' },
      })
    mockPut.mockRejectedValueOnce(
      new ApiClientError({ kind: 'http', message: 'conflict', status: 409 })
    )

    session.bindBranch('br-conflict', { hydrate: true })
    await flushMicrotasks()
    expect(session.draft.value.model).toBe('model-a')

    session.setImageParams('model-a', { aspect_ratio: '3:4' })
    session.setField('tools', ['web', 'image'])
    await flushMicrotasks()

    expect(onErr).toHaveBeenCalledTimes(1)
    expect(session.draft.value.model).toBe('model-b')
    expect(session.draft.value.tools).toEqual(['web'])
    expect(session.imageParamsByModel.value).toEqual({})
    scope.stop()
  })

  it('applies newer multi-device SSE hints and ignores self-echoes', async () => {
    const { store, session, scope } = setup()
    mockGet
      .mockResolvedValueOnce({
        from: 'branch',
        version: 2,
        selection: { preset_id: 'p1', model: 'mdl_a' },
      })
      .mockResolvedValueOnce({
        from: 'branch',
        version: 2,
        selection: { preset_id: 'p1', model: 'mdl_b' },
      })
      .mockResolvedValueOnce({
        from: 'branch',
        version: 3,
        selection: { preset_id: 'p1', model: 'mdl_b' },
      })

    session.bindBranch('br-sse', { hydrate: true })
    await flushMicrotasks()
    expect(session.draft.value.model).toBe('model-a')

    // Self-echo (version <= 2) is ignored.
    store.notifyBranchSelectionChanged('br-sse')
    await flushMicrotasks()
    expect(session.draft.value.model).toBe('model-a')

    // Remote update (version 3 > 2) is applied.
    store.notifyBranchSelectionChanged('br-sse')
    await flushMicrotasks()
    expect(session.draft.value.model).toBe('model-b')
    scope.stop()
  })

  it('re-PUTs pruned selection after patching a preset on a bound branch', async () => {
    const { session, scope } = setup()
    mockGet.mockResolvedValueOnce({
      from: 'branch',
      version: 1,
      selection: { preset_id: 'p1', model: 'mdl_b' },
    })
    mockPatch.mockResolvedValueOnce({ ...savedPreset, version: 2, model: 'model-b' })
    mockPut.mockResolvedValueOnce({
      from: 'branch',
      version: 2,
      selection: { preset_id: 'p1', model: 'mdl_b' },
    })

    session.bindBranch('br-save', { hydrate: true })
    await flushMicrotasks()
    mockPut.mockClear()

    await session.save('Helper', true)
    await flushMicrotasks()

    expect(mockPatch).toHaveBeenCalledTimes(1)
    expect(mockPut).toHaveBeenCalledTimes(1)
    expect(mockPut.mock.calls[0]?.[0]).toBe('br-save')
    expect(mockPut.mock.calls[0]?.[2]).toBe(1)
    scope.stop()
  })
})
