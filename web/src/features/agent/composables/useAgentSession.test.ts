import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { effectScope, nextTick, ref } from 'vue'
import { useAgentStore } from '../stores/agentStore'
import { useAgentSession } from './useAgentSession'
import { writeAppStorage } from '@/shared/lib/storage/appStorage'
import {
  createAgent,
  updateAgent,
  fetchAgents,
  fetchRegistryTools,
  fetchRegistrySkills,
} from '../api/agentApi'
import type { Agent } from '../types'
vi.mock('../api/agentApi', () => ({
  createAgent: vi.fn(),
  updateAgent: vi.fn(),
  fetchAgents: vi.fn(),
  fetchRegistryTools: vi.fn(),
  fetchRegistrySkills: vi.fn(),
  reorderAgents: vi.fn(),
}))
const saved: Agent = {
  id: 'saved-1',
  name: '写作',
  model: 'model-a',
  tools: ['web'],
  skills: [],
  system_prompt: '简洁',
  created_at: '',
  updated_at: '',
}
// The model a conversation starts on when none is remembered: the first that can send.
const usable = ref('model-a')
type TestModel = { id: string; catalogId?: string; name: string; description: string }
const defaultModels = (): TestModel[] => [
  { id: 'model-a', catalogId: 'mdl_a', name: 'A', description: '' },
  { id: 'model-b', catalogId: 'mdl_b', name: 'B', description: '' },
]
function setup(
  agents: Agent[] = [structuredClone(saved)],
  initialModels: TestModel[] = defaultModels()
) {
  const store = useAgentStore()
  store.registryTools = ['web', 'runner']
  store.defaultConfig = {
    model: 'model-a',
    thinking: null,
    system_prompt: '',
    tools: ['web'],
    skills: [],
  }
  store.agents = agents
  const modelsRef = ref<TestModel[]>(initialModels)
  const scope = effectScope()
  const session = scope.run(() => useAgentSession(modelsRef, () => usable.value))!
  return { store, session, modelsRef, scope }
}
describe('Agent working instances', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.clearAllMocks()
    usable.value = 'model-a'
  })
  it('starts on the first model that can send, with no default model', () => {
    usable.value = 'model-b'
    const { session: s, scope } = setup()
    expect(s.draft.value.model).toBe('model-b')
    scope.stop()
  })
  it('follows the first usable model while the temporary Agent is untouched', async () => {
    const { session: s, scope } = setup()
    usable.value = 'model-b'
    await nextTick()
    expect(s.draft.value.model).toBe('model-b')
    s.draft.value.tools = []
    usable.value = 'model-a'
    await nextTick()
    expect(s.draft.value.model).toBe('model-b')
    scope.stop()
  })
  it('keeps a remembered model over the first usable one', () => {
    writeAppStorage(
      'lastManualChatSelection',
      JSON.stringify({ mode: 'agent', modelId: 'model-b' })
    )
    const { session: s, scope } = setup()
    expect(s.draft.value.model).toBe('model-b')
    scope.stop()
  })
  it('a saved Agent without a model starts on the first usable one', () => {
    usable.value = 'model-b'
    const { session: s, scope } = setup([{ ...structuredClone(saved), model: '' }])
    s.select('saved-1')
    expect(s.draft.value.model).toBe('model-b')
    expect(s.instances.value.find((i) => i.id === 'saved-1')?.model).toBe('model-b')
    expect(s.modified.value).toBe(false)
    scope.stop()
  })
  it('starts temporary with only available default tools and never auto-saves', () => {
    const { session: s, scope } = setup()
    expect(s.activeId.value).toBe('temporary')
    expect(s.draft.value.tools).toEqual(['web'])
    s.draft.value.model = 'model-b'
    expect(createAgent).not.toHaveBeenCalled()
    expect(updateAgent).not.toHaveBeenCalled()
    scope.stop()
  })
  it('snapshots a runtime Agent and excludes tools and identity from Chat', () => {
    const { session: s, scope } = setup()
    s.select('saved-1')
    s.draft.value.tools.push('runner')
    const a = s.settings()
    s.draft.value.tools = []
    expect(a.agentConfig?.tools).toEqual(['web', 'runner'])
    expect(a.agent).toBe('saved-1')
    s.mode.value = 'chat'
    expect(s.settings()).toMatchObject({ model: 'model-a', systemPrompt: '简洁' })
    expect(s.settings()).not.toHaveProperty('agentConfig')
    expect(s.settings()).not.toHaveProperty('agent')
    s.mode.value = 'agent'
    expect(s.settings().agentConfig?.tools).toEqual([])
    scope.stop()
  })
  it('keeps separate edits per instance without saving them', () => {
    const { store, session: s, scope } = setup()
    s.draft.value.model = 'model-b'
    s.select('saved-1')
    s.draft.value.instruction = 'changed'
    expect(s.modified.value).toBe(true)
    expect(store.agents[0]?.system_prompt).toBe('简洁')
    s.select('temporary')
    expect(s.draft.value.model).toBe('model-b')
    s.select('saved-1')
    expect(s.draft.value.instruction).toBe('changed')
    expect(createAgent).not.toHaveBeenCalled()
    expect(updateAgent).not.toHaveBeenCalled()
    scope.stop()
  })
  it('persists only explicit save and retains the working copy if save fails', async () => {
    const { session: s, scope } = setup()
    s.draft.value.instruction = 'new'
    vi.mocked(createAgent).mockRejectedValueOnce(new Error('offline'))
    await expect(s.save('My Agent', false)).rejects.toThrow('offline')
    expect(s.draft.value.instruction).toBe('new')
    expect(s.activeId.value).toBe('temporary')
    vi.mocked(createAgent).mockResolvedValue({
      ...saved,
      id: 'new-1',
      name: 'My Agent',
      system_prompt: 'new',
    })
    await s.save('My Agent', false)
    expect(createAgent).toHaveBeenLastCalledWith(
      expect.objectContaining({ name: 'My Agent', system_prompt: 'new', tools: ['web'] })
    )
    expect(s.activeId.value).toBe('new-1')
    scope.stop()
  })
  it('does not let a delayed save replace a new conversation', async () => {
    const { session: s, scope } = setup()
    let resolve!: (a: Agent) => void
    vi.mocked(createAgent).mockImplementation(
      () =>
        new Promise((r) => {
          resolve = r
        })
    )
    const pending = s.save('Saved', false)
    s.newSession()
    resolve({ ...saved, id: 'new' })
    await pending
    expect(s.activeId.value).toBe('temporary')
    scope.stop()
  })
  it('updates late-loaded defaults without overwriting user edits', async () => {
    const { store, session: s, scope } = setup()
    store.defaultConfig!.tools.push('s3')
    await nextTick()
    expect(s.draft.value.tools).toEqual(['web', 's3'])
    s.draft.value.tools = []
    store.defaultConfig!.tools = ['web']
    await nextTick()
    expect(s.draft.value.tools).toEqual([])
    scope.stop()
  })
  it('saves thinking with the complete Agent configuration even while Chat is active', async () => {
    const { session: s, scope } = setup()
    s.select('saved-1')
    s.draft.value.thinking = 'off'
    s.draft.value.tools = []
    expect(s.modified.value).toBe(true)
    s.mode.value = 'chat'
    vi.mocked(updateAgent).mockImplementation(async (id, req) => ({ ...saved, ...req, id }))
    await s.save('写作', true)
    expect(updateAgent).toHaveBeenCalledWith(
      'saved-1',
      expect.objectContaining({ thinking: 'off', tools: [], system_prompt: '简洁' })
    )
    expect(s.modified.value).toBe(false)
    s.select('temporary')
    s.select('saved-1')
    expect(s.draft.value.thinking).toBe('off')
    expect(s.draft.value.tools).toEqual([])
    scope.stop()
  })
})

describe('Remembered selection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })
  it('starts the next conversation with the last chosen mode, preset and edits', async () => {
    const { session: s, scope } = setup()
    s.select('saved-1')
    s.draft.value.instruction = 'changed'
    s.mode.value = 'chat'
    s.newSession()
    expect(s.mode.value).toBe('chat')
    expect(s.activeId.value).toBe('saved-1')
    expect(s.draft.value.instruction).toBe('changed')
    expect(s.modified.value).toBe(true)
    scope.stop()
    // A fresh page reads the same record.
    const again = setup()
    expect(again.session.activeId.value).toBe('saved-1')
    expect(again.session.draft.value.instruction).toBe('changed')
    again.scope.stop()
  })
  it("marks the temporary Agent's remembered edits until they are reset to the defaults", () => {
    const { session: s, scope } = setup()
    expect(s.modified.value).toBe(false)
    s.draft.value.tools = ['web', 'runner']
    s.draft.value.thinking = 'xhigh'
    expect(s.modified.value).toBe(true)
    expect(s.instances.value[0]?.status).toBe('已修改')
    s.newSession()
    expect(s.draft.value).toMatchObject({ tools: ['web', 'runner'], thinking: 'xhigh' })
    expect(s.modified.value).toBe(true)
    s.resetCurrent()
    expect(s.modified.value).toBe(false)
    expect(s.instances.value[0]?.status).toBe('默认配置')
    s.newSession()
    expect(s.draft.value.tools).toEqual(['web'])
    scope.stop()
  })
  it("remembers the temporary Agent's model as a choice, not an edit, and apart from presets'", () => {
    const { session: s, scope } = setup()
    s.draft.value.model = 'model-b'
    expect(s.modified.value).toBe(false)
    s.select('saved-1')
    s.draft.value.model = 'model-a'
    s.select('temporary')
    s.newSession()
    expect(s.draft.value.model).toBe('model-b')
    // Resetting the abilities leaves the model on screen, even one a conversation continued with.
    s.resume({ mode: 'agent', model: 'model-a' })
    s.draft.value.tools = []
    s.resetCurrent()
    expect(s.draft.value).toMatchObject({ model: 'model-a', tools: ['web'] })
    scope.stop()
  })
  it('reads the earlier model-only record, by ID or by name', () => {
    writeAppStorage(
      'lastManualChatSelection',
      JSON.stringify({ type: 'model', modelId: 'renamed', modelName: 'B' })
    )
    const { session: s, scope } = setup()
    expect(s.mode.value).toBe('agent')
    expect(s.activeId.value).toBe('temporary')
    expect(s.draft.value.model).toBe('model-b')
    scope.stop()
  })
  it('reads edits remembered while thinking was a switch: on as high', () => {
    const edits = { tools: ['web'], skills: [], instruction: '' }
    writeAppStorage(
      'lastManualChatSelection',
      JSON.stringify({
        mode: 'agent',
        agentId: 'saved-1',
        temporary: { ...edits, thinking: 'on' },
        copies: { 'saved-1': { ...edits, model: 'model-a', thinking: 'off' } },
      })
    )
    const { session: s, scope } = setup()
    expect(s.activeId.value).toBe('saved-1')
    expect(s.draft.value.thinking).toBe('off')
    s.select('temporary')
    expect(s.draft.value.thinking).toBe('high')
    expect(s.settings().thinking).toBe('high')
    scope.stop()
  })
  it('always sends and saves a level; none saved reads as high, unmodified', async () => {
    // Defaults and the preset were saved before levels, with nothing chosen.
    const { session: s, scope } = setup([{ ...structuredClone(saved), thinking: null }])
    expect(s.draft.value.thinking).toBe('high')
    expect(s.settings().thinking).toBe('high')
    expect(s.modified.value).toBe(false)
    s.select('saved-1')
    expect(s.draft.value.thinking).toBe('high')
    expect(s.modified.value).toBe(false)
    s.select('temporary')
    s.draft.value.thinking = 'max'
    expect(s.settings().thinking).toBe('max')
    vi.mocked(createAgent).mockImplementation(async (req) => ({ ...saved, ...req, id: 'new-1' }))
    await s.save('新的', false)
    expect(createAgent).toHaveBeenCalledWith(expect.objectContaining({ thinking: 'max' }))
    scope.stop()
  })
  it('a preset saved with a level starts from it, and a change to it is a modification', () => {
    const { session: s, scope } = setup([{ ...structuredClone(saved), thinking: 'xhigh' }])
    s.select('saved-1')
    expect(s.draft.value.thinking).toBe('xhigh')
    expect(s.modified.value).toBe(false)
    s.draft.value.thinking = 'low'
    expect(s.modified.value).toBe(true)
    scope.stop()
  })
  it('falls back to the temporary Agent when the remembered preset is gone', () => {
    writeAppStorage('lastManualChatSelection', JSON.stringify({ mode: 'agent', agentId: 'gone' }))
    const { session: s, scope } = setup()
    expect(s.activeId.value).toBe('temporary')
    scope.stop()
  })
  it('chooses the remembered preset once presets load, unless the user chose first', async () => {
    writeAppStorage(
      'lastManualChatSelection',
      JSON.stringify({ mode: 'agent', agentId: 'saved-1' })
    )
    const first = setup([])
    expect(first.session.activeId.value).toBe('temporary')
    first.store.agents = [structuredClone(saved)]
    await nextTick()
    expect(first.session.activeId.value).toBe('saved-1')
    first.scope.stop()
    setActivePinia(createPinia())
    const second = setup([])
    second.session.mode.value = 'chat'
    second.store.agents = [structuredClone(saved)]
    await nextTick()
    expect(second.session.activeId.value).toBe('temporary')
    second.scope.stop()
  })
  it("does not remember what continuing a conversation's last reply set up", () => {
    const { session: s, scope } = setup()
    s.resume({ mode: 'chat', agent: 'saved-1', model: 'model-b' })
    expect(s.mode.value).toBe('chat')
    expect(s.activeId.value).toBe('saved-1')
    s.newSession()
    expect(s.mode.value).toBe('agent')
    expect(s.activeId.value).toBe('temporary')
    expect(s.draft.value.model).toBe('model-a')
    scope.stop()
  })
  it('a change after continuing a conversation remembers the whole selector on screen', () => {
    const { session: s, scope } = setup()
    s.resume({ mode: 'chat', agent: 'saved-1', model: 'model-b' })
    s.draft.value.instruction = 'mine'
    s.newSession()
    expect(s.mode.value).toBe('chat')
    expect(s.activeId.value).toBe('saved-1')
    expect(s.draft.value).toMatchObject({ model: 'model-b', instruction: 'mine' })
    scope.stop()
  })
  it('a choice made before presets load is what the next conversation starts from', async () => {
    writeAppStorage(
      'lastManualChatSelection',
      JSON.stringify({ mode: 'agent', agentId: 'saved-1' })
    )
    const { store, session: s, scope } = setup([])
    s.mode.value = 'chat'
    store.agents = [structuredClone(saved)]
    await nextTick()
    expect(s.activeId.value).toBe('temporary')
    s.newSession()
    expect(s.mode.value).toBe('chat')
    expect(s.activeId.value).toBe('temporary')
    scope.stop()
  })
  it('forgets edits once saved, and continues with the saved preset', async () => {
    const { session: s, scope } = setup()
    s.draft.value.instruction = 'new'
    vi.mocked(createAgent).mockResolvedValue({ ...saved, id: 'new-1', system_prompt: 'new' })
    await s.save('My Agent', false)
    s.newSession()
    expect(s.activeId.value).toBe('new-1')
    expect(s.modified.value).toBe(false)
    s.select('temporary')
    expect(s.draft.value.instruction).toBe('')
    expect(s.modified.value).toBe(false)
    scope.stop()
  })
  it('resolves catalogId on resume immediately and reactively when the catalog loads late', async () => {
    const loaded = setup()
    loaded.session.resume({ mode: 'chat', model: 'mdl_b' })
    expect(loaded.session.draft.value.model).toBe('model-b')
    loaded.scope.stop()

    // Catalog not loaded yet when conversation reopens: applies once catalog arrives.
    setActivePinia(createPinia())
    localStorage.clear()
    usable.value = ''
    const deferred = setup([structuredClone(saved)], [])
    deferred.session.resume({ mode: 'agent', model: 'mdl_b' })
    expect(deferred.session.draft.value.model).toBe('')
    usable.value = 'model-a'
    deferred.modelsRef.value = defaultModels()
    await nextTick()
    expect(deferred.session.draft.value.model).toBe('model-b')
    deferred.scope.stop()

    // Does not clobber a manual user change made before the catalog finishes loading.
    setActivePinia(createPinia())
    localStorage.clear()
    usable.value = ''
    const edited = setup([structuredClone(saved)], [])
    edited.session.resume({ mode: 'agent', model: 'mdl_b' })
    edited.session.draft.value.instruction = 'custom'
    usable.value = 'model-a'
    edited.modelsRef.value = defaultModels()
    await nextTick()
    expect(edited.session.draft.value.model).toBe('')
    edited.scope.stop()

    // Starting a new session clears any pending resumed model from the prior conversation.
    setActivePinia(createPinia())
    localStorage.clear()
    usable.value = ''
    const switched = setup([structuredClone(saved)], [])
    switched.session.resume({ mode: 'agent', model: 'mdl_b' })
    switched.session.newSession()
    usable.value = 'model-a'
    switched.modelsRef.value = defaultModels()
    await nextTick()
    expect(switched.session.draft.value.model).toBe('model-a')
    switched.scope.stop()
  })
})

describe('Agent configuration readiness', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })
  it('waits for both defaults and registry before allowing use; the default model is not used', async () => {
    const { session, scope } = setup()
    let release!: (value: { tools: string[] }) => void
    // The default configuration names model-b; a new agent still starts on the first usable model.
    vi.mocked(fetchAgents).mockResolvedValue({
      agents: [],
      default_config: {
        model: 'model-b',
        thinking: null,
        system_prompt: '',
        tools: ['web', 'runner'],
        skills: [],
      },
    })
    vi.mocked(fetchRegistryTools).mockReturnValue(
      new Promise((resolve) => {
        release = resolve
      })
    )
    vi.mocked(fetchRegistrySkills).mockResolvedValue({ skills: [] })
    const pending = session.load()
    await nextTick()
    expect(session.ready.value).toBe(false)
    expect(session.loading.value).toBe(true)
    release({ tools: ['web', 'runner'] })
    await pending
    expect(session.ready.value).toBe(true)
    expect(session.draft.value).toMatchObject({ model: 'model-a', tools: ['web', 'runner'] })
    scope.stop()
  })
  it('exposes a failed registry load and recovers on explicit retry', async () => {
    const { session, scope } = setup()
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(fetchAgents).mockResolvedValue({
      agents: [],
      default_config: {
        model: 'model-a',
        thinking: null,
        system_prompt: '',
        tools: ['web'],
        skills: [],
      },
    })
    vi.mocked(fetchRegistrySkills).mockResolvedValue({ skills: [] })
    vi.mocked(fetchRegistryTools)
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValue({ tools: ['web'] })
    await session.load()
    expect(session.ready.value).toBe(false)
    expect(session.loading.value).toBe(false)
    expect(session.loadError.value).toContain('重试')
    await session.load()
    expect(session.ready.value).toBe(true)
    expect(session.loadError.value).toBe('')
    scope.stop()
  })
})
