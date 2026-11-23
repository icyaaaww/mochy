import { computed, ref, watch, type Ref } from 'vue'
import { useAgentManagement } from './useAgentManagement'
import { useAgentStore } from '../stores/agentStore'
import type { Agent, AgentConfiguration, ChatRunSettings, RuntimeAgentConfig } from '../types'
import type { DraftConfig, WorkMode } from '../sessionTypes'
import { toolLabels } from '../sessionTypes'
import {
  findRememberedModel,
  readRememberedSelection,
  writeRememberedSelection,
  type RememberedSelection,
} from '../rememberedSelection'
import type { Model } from '@/features/chat/composables/useModelManagement'
import { findModelByRef } from '@/shared/lib/modelRef'
import { readThinking } from '../thinking'

export const TEMPORARY_ID = 'temporary'
const toConfiguration = (d: DraftConfig): AgentConfiguration => ({
  model: d.model,
  thinking: d.thinking,
  system_prompt: d.instruction,
  tools: [...d.tools],
  skills: [...d.skills],
})
// The temporary Agent's model is a choice of its own, not an edit to its defaults.
const abilities = (d: DraftConfig) => JSON.stringify({ ...toConfiguration(d), model: '' })
const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v))
/**
 * The chat's Agent selector. `models` is the model list; `firstUsable` names the model a
 * conversation starts on when none is remembered (the first that can send now). There is
 * no default model: a saved Agent names its own.
 */
export function useAgentSession(
  models: Readonly<Ref<(Model & { catalogId?: string })[]>>,
  firstUsable: () => string
) {
  const management = useAgentManagement()
  const store = useAgentStore()
  const ready = ref(false)
  const loading = ref(true)
  const loadError = ref('')
  const mode = ref<WorkMode>('agent')
  const activeId = ref(TEMPORARY_ID)
  let sessionVersion = 0
  let remembered: RememberedSelection = readRememberedSelection()
  // A model ref from history or saved config may be a canonical key or server catalogId (mdl_...).
  const resolveModelKey = (id: string | undefined): string | undefined =>
    findModelByRef(models.value, id)?.id
  // The remembered model while the list still has it, else the first that can send.
  const startingModel = () => findRememberedModel(remembered, models.value)?.id || firstUsable()
  const defaultDraft = (): DraftConfig => ({
    model: startingModel(),
    tools: [...(store.defaultConfig?.tools ?? [])],
    skills: [...(store.defaultConfig?.skills ?? [])],
    thinking: readThinking(store.defaultConfig?.thinking),
    instruction: store.defaultConfig?.system_prompt ?? '',
  })
  const fromSaved = (a: Agent): DraftConfig => ({
    // One saved before models were required starts where a new conversation would.
    model: a.model || firstUsable(),
    tools: [...(a.tools || [])],
    skills: [...(a.skills || [])],
    thinking: readThinking(a.thinking),
    instruction: a.system_prompt,
  })
  // The temporary Agent's defaults, keeping the model it is on.
  const temporaryDefaults = (model: string): DraftConfig => ({ ...defaultDraft(), model })
  // The temporary Agent starts from its remembered edits, else the defaults.
  const startingTemporary = (): DraftConfig =>
    remembered.temporary
      ? { ...clone(remembered.temporary), model: startingModel() }
      : defaultDraft()
  const copies = ref<Record<string, DraftConfig>>({})
  // The temporary copy as setup last left it; while unchanged it follows late-loaded defaults.
  let untouchedTemporary = ''
  function setTemporary(value: DraftConfig) {
    copies.value[TEMPORARY_ID] = value
    untouchedTemporary = JSON.stringify(value)
  }
  const draft = computed({
    get: () => copies.value[activeId.value]!,
    set: (value: DraftConfig) => {
      copies.value[activeId.value] = value
    },
  })
  const activeSaved = computed(() => store.agents.find((a) => a.id === activeId.value))
  function isModified(id: string) {
    const copy = copies.value[id]
    if (!copy) return false
    if (id === TEMPORARY_ID) return abilities(copy) !== abilities(defaultDraft())
    const saved = store.agents.find((a) => a.id === id)
    return (
      !!saved &&
      JSON.stringify(toConfiguration(copy)) !== JSON.stringify(toConfiguration(fromSaved(saved)))
    )
  }
  const modified = computed(() => isModified(activeId.value))
  const status = (id: string) =>
    id === TEMPORARY_ID
      ? isModified(id)
        ? '已修改'
        : '默认配置'
      : isModified(id)
        ? '有未保存修改'
        : '已保存'
  const tools = computed(() =>
    store.registryTools.map((id) => ({
      id,
      ...(toolLabels[id] || { name: id, description: '允许 Agent 按需使用' }),
    }))
  )
  const instances = computed(() => [
    {
      id: TEMPORARY_ID,
      name: '临时 Agent',
      status: status(TEMPORARY_ID),
      model: copies.value[TEMPORARY_ID]!.model,
    },
    ...store.agents.map((a) => ({
      id: a.id,
      name: a.name,
      status: status(a.id),
      model: copies.value[a.id]?.model || a.model || firstUsable(),
    })),
  ])
  // Any change the user makes remembers the selector as it now stands, so the next conversation
  // starts from what was on screen. Setting up a conversation (starting one, continuing its last
  // reply, late defaults) changes it too, but is not a choice.
  let quiet = false
  let touched = false
  function quietly(update: () => void) {
    quiet = true
    update()
    quiet = false
  }
  watch(
    () => [mode.value, activeId.value, copies.value],
    () => {
      if (quiet) return
      touched = true
      pendingModel = undefined
      remember()
    },
    { deep: true, flush: 'sync' }
  )
  function remember() {
    const { model, ...temporary } = copies.value[TEMPORARY_ID]!
    remembered = {
      mode: mode.value,
      agentId: activeId.value === TEMPORARY_ID ? undefined : activeId.value,
      modelId: model,
      modelName: models.value.find((m) => m.id === model)?.name,
      temporary: isModified(TEMPORARY_ID) ? clone(temporary) : undefined,
      copies: Object.fromEntries(
        Object.entries(copies.value)
          .filter(([id]) => id !== TEMPORARY_ID && isModified(id))
          .map(([id, d]) => [id, clone(d)])
      ),
    }
    writeRememberedSelection(remembered)
  }
  // A remembered preset can be chosen once the presets have loaded.
  let pendingAgent: string | undefined
  // A resumed conversation's model (key or catalogId) may wait for the catalog to load.
  let pendingModel: string | undefined
  function applyPending() {
    const id = pendingAgent
    if (!id || touched || !store.agents.some((a) => a.id === id)) return
    pendingAgent = undefined
    quietly(() => select(id))
  }
  function applyPendingModel() {
    if (!pendingModel || touched) return
    const key = resolveModelKey(pendingModel)
    if (!key) return
    pendingModel = undefined
    quietly(() => {
      draft.value.model = key
    })
  }
  watch(() => store.agents, applyPending)
  watch(
    () => [models.value, firstUsable(), store.defaultConfig],
    () => {
      if (JSON.stringify(copies.value[TEMPORARY_ID]) === untouchedTemporary)
        quietly(() => setTemporary(startingTemporary()))
      applyPendingModel()
    },
    { deep: true }
  )
  function select(id: string) {
    if (id !== TEMPORARY_ID) {
      const agent = store.agents.find((a) => a.id === id)
      if (!agent) return
      copies.value[id] ||= fromSaved(agent)
    }
    activeId.value = id
  }
  function resetCurrent() {
    draft.value = activeSaved.value
      ? fromSaved(activeSaved.value)
      : temporaryDefaults(draft.value.model)
  }
  // A conversation starts from what the user last chose.
  function newSession() {
    sessionVersion++
    remembered = readRememberedSelection()
    touched = false
    pendingModel = undefined
    quietly(() => {
      copies.value = clone(remembered.copies)
      setTemporary(startingTemporary())
      activeId.value = TEMPORARY_ID
      mode.value = remembered.mode
    })
    pendingAgent = remembered.agentId
    applyPending()
  }
  newSession()
  // Continue with what a previous turn used, unless the user has already chosen something for the
  // next one.
  function resume(last: { mode: WorkMode; agent?: string; model?: string }) {
    pendingAgent = undefined
    pendingModel = undefined
    if (touched) return
    quietly(() => {
      mode.value = last.mode
      select(store.agents.some((a) => a.id === last.agent) ? last.agent! : TEMPORARY_ID)
      const key = resolveModelKey(last.model)
      if (key) draft.value.model = key
      else if (last.model) pendingModel = last.model
    })
  }
  async function save(name: string, update: boolean) {
    const version = sessionVersion
    const snapshot = clone(draft.value)
    const request = {
      ...toConfiguration(snapshot),
      name: name.trim(),
      description: activeSaved.value?.description,
    }
    const originId = activeId.value
    const agent =
      update && activeSaved.value
        ? await management.editAgent(activeId.value, request)
        : await management.addAgent(request)
    // Do not discard newer edits made while a save request was in flight.
    if (
      version === sessionVersion &&
      activeId.value === originId &&
      JSON.stringify(draft.value) === JSON.stringify(snapshot)
    ) {
      copies.value[agent.id] = fromSaved(agent)
      activeId.value = agent.id
      if (originId === TEMPORARY_ID) setTemporary(temporaryDefaults(snapshot.model))
    }
    return agent
  }
  function settings(): ChatRunSettings {
    const config = clone(draft.value)
    return {
      mode: mode.value,
      model: config.model || undefined,
      thinking: config.thinking,
      ...(mode.value === 'agent'
        ? {
            agent: activeSaved.value?.id,
            agentConfig: {
              system_prompt: config.instruction,
              tools: config.tools,
              skills: config.skills,
            } satisfies RuntimeAgentConfig,
          }
        : { systemPrompt: config.instruction.trim() || undefined }),
    }
  }
  async function load() {
    loading.value = true
    ready.value = false
    loadError.value = ''
    const results = await Promise.all([management.loadAgents(), management.loadRegistry()])
    ready.value = results.every(Boolean)
    loading.value = false
    if (!ready.value) loadError.value = '配置加载失败，请重试。'
  }
  return {
    ready,
    loading,
    loadError,
    mode,
    draft,
    activeId,
    activeSaved,
    modified,
    instances,
    tools,
    select,
    save,
    resetCurrent,
    newSession,
    resume,
    settings,
    currentName: computed(() => activeSaved.value?.name || '临时 Agent'),
    skills: computed(() => store.registrySkills),
    load,
  }
}
