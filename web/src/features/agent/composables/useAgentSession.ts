import { computed, ref, watch, type Ref } from 'vue'
import { useAgentManagement } from './useAgentManagement'
import { useAgentStore } from '../stores/agentStore'
import type { Agent, CreateAgentRequest } from '../types'
import type { DraftConfig, PresetOverride, SaveTargetSnapshot, WorkMode } from '../sessionTypes'
import { toolLabels } from '../sessionTypes'
import {
  SESSION_OVERRIDE_KEYS,
  applyOverrideToCreateRequest,
  baseFromDefaultConfig,
  baseFromSavedAgent,
  buildPatchRequest,
  buildPresetWireOverrides,
  cloneField,
  cloneOverride,
  equalsField,
  isOverrideEmpty,
  pruneOverrideAgainstBase,
  resolveDraft,
  sameOverride,
  setOverrideField,
  type OverrideValueMap,
  type SessionOverrideKey,
} from '../overrideSchema'
import {
  findRememberedModel,
  readRememberedSelection,
  writeRememberedSelection,
  type RememberedSelection,
} from '../rememberedSelection'
import type { Model } from '@/features/chat/composables/useModelManagement'
import { findModelByRef } from '@/shared/lib/modelRef'
import {
  getImageCapabilities,
  isPureImageModel,
  outputsImage,
  sanitizeImageParams,
  supportsAgentTools,
  type ImageParams,
} from '@/shared/models/imageCapabilities'
import type { NativeAgentSelection } from '@/shared/types'
import { readThinking } from '../thinking'

export const TEMPORARY_ID = 'temporary'

export interface ModeSwitchResult {
  ok: boolean
  switchedModel?: Model
  reason?: 'no_agent_model'
}

const sameDraft = (a: DraftConfig, b: DraftConfig): boolean =>
  SESSION_OVERRIDE_KEYS.every((k) => equalsField(k, a[k] as never, b[k] as never))

function setMapEntry<T>(target: Ref<Record<string, T>>, key: string, value: T | undefined) {
  if (value !== undefined) {
    target.value = { ...target.value, [key]: value }
  } else if (key in target.value) {
    const rest = { ...target.value }
    delete rest[key]
    target.value = rest
  }
}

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
  const imageParamsByModel = ref<Record<string, ImageParams>>({})
  const rememberedImageModel = ref<string>('')

  // Sparse working state: temporary keeps its chosen model separately from ability overrides;
  // saved presets store only whitelisted fields that differ from their live server definition.
  const temporaryModel = ref<string>('')
  const temporaryOverride = ref<PresetOverride>({})
  const overrides = ref<Record<string, PresetOverride>>({})
  const inFlightPatches = new Set<{ id: string; edits: Map<SessionOverrideKey, unknown> }>()
  let temporaryUntouched = true
  let sawAgents = store.loaded || store.agents.length > 0
  let lastResetSeq = store.resetSeq

  // A model ref from history or saved config may be a canonical key or server catalogId (mdl_...).
  const resolveModelKey = (id: string | undefined): string | undefined =>
    findModelByRef(models.value, id)?.id
  const findModel = (id: string) => models.value.find((m) => m.id === id)

  const findAgentModel = (): Model | undefined => {
    for (const id of [remembered.lastAgentModelId, firstUsable()]) {
      if (!id) continue
      const hit = findModel(id)
      if (hit && supportsAgentTools(hit)) return hit
    }
    return models.value.find(supportsAgentTools)
  }

  // The remembered model while the list still has it, else the first that can send.
  const startingModel = (forMode: WorkMode = remembered.mode) => {
    const candidate = findRememberedModel(remembered, models.value)?.id || firstUsable()
    if (forMode === 'agent') {
      const m = findModel(candidate)
      if (m && !supportsAgentTools(m)) return findAgentModel()?.id || candidate
    }
    return candidate
  }

  const findSaved = (id: string) => store.agents.find((a) => a.id === id)
  const temporaryBase = () => baseFromDefaultConfig(store.defaultConfig, temporaryModel.value)
  const savedBase = (a: Agent) => baseFromSavedAgent(a, firstUsable())

  const activeSaved = computed(() => findSaved(activeId.value))
  const isSavedActive = () => activeId.value !== TEMPORARY_ID && !!activeSaved.value

  // Settings-only prompt derived live from the authoritative server record or defaults.
  // Saved presets never trim; temporary Chat trims to match what is sent.
  const activeInstruction = computed(
    () => activeSaved.value?.system_prompt ?? store.defaultConfig?.system_prompt ?? ''
  )
  const effectiveInstruction = computed(() =>
    activeSaved.value || mode.value === 'agent'
      ? activeInstruction.value
      : activeInstruction.value.trim()
  )

  const currentDraft = (): DraftConfig => {
    if (activeId.value !== TEMPORARY_ID && activeSaved.value) {
      return resolveDraft(savedBase(activeSaved.value), overrides.value[activeId.value])
    }
    return resolveDraft(temporaryBase(), temporaryOverride.value)
  }

  let quiet = false
  let touched = false
  function quietly(update: () => void) {
    quiet = true
    try {
      update()
    } finally {
      quiet = false
    }
  }

  function isModified(id: string): boolean {
    if (id === TEMPORARY_ID) {
      if (!store.defaultConfig) return !isOverrideEmpty(temporaryOverride.value)
      return !isOverrideEmpty(pruneOverrideAgainstBase(temporaryOverride.value, temporaryBase()))
    }
    const saved = findSaved(id)
    if (!saved) return false
    return !isOverrideEmpty(pruneOverrideAgainstBase(overrides.value[id], savedBase(saved)))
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
      model: temporaryModel.value,
    },
    ...store.agents.map((a) => ({
      id: a.id,
      name: a.name,
      status: status(a.id),
      model: overrides.value[a.id]?.model || a.model || firstUsable(),
    })),
  ])

  const pruneOverridesMap = (
    map: Record<string, PresetOverride>,
    keepUnknown = false
  ): { next: Record<string, PresetOverride>; changed: boolean } => {
    let changed = false
    const next: Record<string, PresetOverride> = {}
    for (const [id, ov] of Object.entries(map)) {
      if (id === TEMPORARY_ID) {
        changed = true
        continue
      }
      const saved = findSaved(id)
      const pruned = saved
        ? pruneOverrideAgainstBase(ov, savedBase(saved))
        : keepUnknown && !isOverrideEmpty(ov)
          ? cloneOverride(ov)
          : undefined
      if (pruned) {
        next[id] = pruned
        if (!sameOverride(ov, pruned)) changed = true
      } else {
        changed = true
      }
    }
    return { next, changed }
  }

  function remember() {
    const activeObj = findModel(currentDraft().model)
    const lastAgentModelId =
      mode.value === 'agent' && activeObj && supportsAgentTools(activeObj)
        ? activeObj.id
        : remembered.lastAgentModelId
    const cleanedParams: Record<string, ImageParams> = {}
    for (const [id, params] of Object.entries(imageParamsByModel.value)) {
      if (params && Object.keys(params).length > 0) cleanedParams[id] = { ...params }
    }
    // Skip pruning temporary overrides while defaultConfig is still loading (null) so
    // explicit clears like `tools: []` survive cold-start writes before defaults arrive.
    const cleanedTemp = store.defaultConfig
      ? pruneOverrideAgainstBase(temporaryOverride.value, temporaryBase())
      : isOverrideEmpty(temporaryOverride.value)
        ? undefined
        : cloneOverride(temporaryOverride.value)
    const { next: cleanedOverrides } = pruneOverridesMap(overrides.value, true)
    remembered = {
      mode: mode.value,
      agentId: activeId.value === TEMPORARY_ID ? undefined : activeId.value,
      modelId: temporaryModel.value,
      modelName: findModel(temporaryModel.value)?.name,
      ...(lastAgentModelId ? { lastAgentModelId } : {}),
      ...(rememberedImageModel.value ? { imageModelId: rememberedImageModel.value } : {}),
      ...(Object.keys(cleanedParams).length > 0 ? { imageParamsByModel: cleanedParams } : {}),
      ...(cleanedTemp ? { temporary: cleanedTemp } : {}),
      overrides: cleanedOverrides,
    }
    writeRememberedSelection(remembered)
  }

  function recordUserChange() {
    if (quiet) return
    touched = true
    pendingModel = undefined
    remember()
  }

  function setPresetOverride(id: string, next: PresetOverride | undefined) {
    setMapEntry(overrides, id, next && !isOverrideEmpty(next) ? next : undefined)
  }

  function setField<K extends SessionOverrideKey>(key: K, value: OverrideValueMap[K]) {
    if (activeId.value === TEMPORARY_ID || !activeSaved.value) {
      if (key === 'model') {
        if (!quiet) temporaryUntouched = false
        temporaryModel.value = value as string
      } else {
        temporaryOverride.value =
          setOverrideField(temporaryOverride.value, temporaryBase(), key, value) ?? {}
      }
      recordUserChange()
      return
    }
    const saved = activeSaved.value
    setPresetOverride(
      saved.id,
      setOverrideField(overrides.value[saved.id], savedBase(saved), key, value)
    )
    for (const p of inFlightPatches) {
      if (p.id === saved.id) p.edits.set(key, cloneField(key, value))
    }
    recordUserChange()
  }

  // Read-only display draft with runtime-frozen arrays; mutations route through setField.
  const draft = computed<DraftConfig>(currentDraft)

  watch(
    () => [mode.value, activeId.value] as const,
    () => {
      recordUserChange()
    },
    { flush: 'sync' }
  )

  const currentImageParams = computed<ImageParams>({
    get: () => imageParamsByModel.value[draft.value.model] ?? {},
    set: (next) => setImageParams(draft.value.model, next),
  })

  function setImageParams(modelId: string, next: ImageParams) {
    if (!modelId) return
    const target = findModel(modelId)
    const sanitized = target
      ? sanitizeImageParams(next, getImageCapabilities(target))
      : Object.keys(next).length > 0
        ? { ...next }
        : undefined
    setMapEntry(imageParamsByModel, modelId, sanitized)
    remember()
  }

  const effectiveImageModel = computed(() => {
    const candidate = isSavedActive()
      ? draft.value.imageModel
      : temporaryOverride.value.imageModel === ''
        ? ''
        : draft.value.imageModel || rememberedImageModel.value || ''
    if (!candidate) return ''
    if (models.value.length === 0) return candidate
    const resolved = findModelByRef(models.value, candidate)
    return resolved && outputsImage(resolved) ? resolved.id : ''
  })

  function setImageModel(modelId: string) {
    if (!isSavedActive()) rememberedImageModel.value = modelId
    setField('imageModel', modelId)
  }

  function switchMode(nextMode: WorkMode): ModeSwitchResult {
    if (nextMode === mode.value) return { ok: true }
    if (nextMode === 'chat') {
      mode.value = 'chat'
      return { ok: true }
    }
    const current = findModel(draft.value.model)
    if (!current || supportsAgentTools(current)) {
      mode.value = 'agent'
      return { ok: true }
    }
    const fallback = findAgentModel()
    if (!fallback) return { ok: false, reason: 'no_agent_model' }
    quietly(() => {
      mode.value = 'agent'
      setField('model', fallback.id)
    })
    recordUserChange()
    return { ok: true, switchedModel: fallback }
  }

  // A remembered preset can be chosen once the presets have loaded.
  let pendingAgent: string | undefined
  // A resumed conversation's model (key or catalogId) may wait for the catalog to load.
  let pendingModel: string | undefined

  function applyPending() {
    const id = pendingAgent
    if (!id || touched || !findSaved(id)) return
    pendingAgent = undefined
    quietly(() => select(id))
  }

  function applyPendingModel() {
    if (!pendingModel || touched) return
    const key = resolveModelKey(pendingModel)
    if (!key) return
    pendingModel = undefined
    quietly(() => {
      setField('model', key)
      if (activeId.value === TEMPORARY_ID) temporaryUntouched = false
    })
  }

  function reconcileWithAgents() {
    if (store.resetSeq !== lastResetSeq) {
      lastResetSeq = store.resetSeq
      sawAgents = false
      return
    }
    if (store.loaded || store.agents.length > 0) sawAgents = true
    if (!sawAgents) return

    const { next: nextOverrides, changed } = pruneOverridesMap(overrides.value)
    let fellBack = false
    if (activeId.value !== TEMPORARY_ID && !activeSaved.value) {
      fellBack = true
      quietly(() => {
        activeId.value = TEMPORARY_ID
      })
    } else if (activeSaved.value?.mode === 'chat' && mode.value !== 'chat') {
      quietly(() => {
        mode.value = 'chat'
      })
    }
    if (changed) overrides.value = nextOverrides

    if (touched) {
      if (changed || fellBack) remember()
    } else {
      // Never leak a resumed historical conversation's mode/model into localStorage;
      // only reconcile remembered overrides and deleted remembered agentId.
      const { next: nextRememberedOverrides, changed: overridesChanged } = pruneOverridesMap(
        remembered.overrides
      )
      let rememberedChanged = overridesChanged
      let nextAgentId = remembered.agentId
      if (nextAgentId && !findSaved(nextAgentId)) {
        nextAgentId = undefined
        rememberedChanged = true
      }
      if (rememberedChanged) {
        remembered = { ...remembered, agentId: nextAgentId, overrides: nextRememberedOverrides }
        writeRememberedSelection(remembered)
      }
    }
    applyPending()
  }

  watch(() => [store.agents, store.loaded, store.resetSeq] as const, reconcileWithAgents)

  watch(
    () => [models.value, firstUsable(), store.defaultConfig] as const,
    () => {
      if (temporaryUntouched && !touched) {
        quietly(() => {
          temporaryModel.value = startingModel()
        })
      }
      if (store.defaultConfig) {
        const prunedTemp = pruneOverrideAgainstBase(temporaryOverride.value, temporaryBase()) ?? {}
        if (!sameOverride(temporaryOverride.value, prunedTemp)) {
          temporaryOverride.value = prunedTemp
        }
      }
      applyPendingModel()
    },
    { deep: true }
  )

  function select(id: string) {
    const saved = id === TEMPORARY_ID ? undefined : findSaved(id)
    if (id !== TEMPORARY_ID && !saved) return
    if (saved?.mode === 'chat' && mode.value !== 'chat') {
      const apply = () => {
        activeId.value = id
        mode.value = 'chat'
      }
      if (quiet) apply()
      else {
        quietly(apply)
        recordUserChange()
      }
      return
    }
    activeId.value = id
  }

  function resetCurrent() {
    if (!isSavedActive()) temporaryOverride.value = {}
    else setPresetOverride(activeId.value, undefined)
    recordUserChange()
  }

  // A conversation starts from what the user last chose.
  function newSession() {
    sessionVersion++
    remembered = readRememberedSelection()
    imageParamsByModel.value = { ...(remembered.imageParamsByModel ?? {}) }
    rememberedImageModel.value = remembered.imageModelId ?? ''
    touched = false
    pendingModel = undefined
    quietly(() => {
      overrides.value = { ...remembered.overrides }
      temporaryModel.value = startingModel()
      temporaryOverride.value = remembered.temporary ?? {}
      temporaryUntouched = true
      activeId.value = TEMPORARY_ID
      mode.value = remembered.mode
    })
    pendingAgent = remembered.agentId
    applyPending()
  }
  newSession()

  // Continue with what a previous turn used, unless the user has already chosen something for the
  // next one. Only the resumed model is applied; the rest of the preset stays live from server.
  function resume(last: { mode: WorkMode; agent?: string; model?: string }) {
    pendingAgent = undefined
    pendingModel = undefined
    if (touched) return
    quietly(() => {
      mode.value = last.mode
      select(last.agent && findSaved(last.agent) ? last.agent : TEMPORARY_ID)
      const key = resolveModelKey(last.model)
      if (key) {
        setField('model', key)
        if (activeId.value === TEMPORARY_ID) temporaryUntouched = false
      } else if (last.model) {
        pendingModel = last.model
      }
    })
  }

  function captureSaveSnapshot(): SaveTargetSnapshot {
    const saved = activeSaved.value
    const current = draft.value
    if (saved) {
      const ov = pruneOverrideAgainstBase(overrides.value[saved.id], savedBase(saved))
      return {
        targetId: saved.id,
        baseVersion: saved.version,
        initialAction: isModified(saved.id) ? 'update' : 'new',
        initialName: saved.name,
        overrideSnapshot: cloneOverride(ov),
        draftSnapshot: current,
        instructionPreview: saved.system_prompt,
        baseDescription: saved.description,
        baseMode: saved.mode,
        ...(saved.memory_sections ? { baseMemorySections: [...saved.memory_sections] } : {}),
      }
    }
    const tempOv = store.defaultConfig
      ? pruneOverrideAgainstBase(temporaryOverride.value, temporaryBase())
      : temporaryOverride.value
    return {
      targetId: null,
      baseVersion: null,
      initialAction: 'new',
      initialName: '',
      overrideSnapshot: cloneOverride(tempOv),
      draftSnapshot: current,
      instructionPreview: store.defaultConfig?.system_prompt ?? '',
    }
  }

  async function save(name: string, update: boolean, locked?: SaveTargetSnapshot): Promise<Agent> {
    const version = sessionVersion
    const snap = locked ?? captureSaveSnapshot()
    const trimmedName = name.trim()

    if (update) {
      if (!snap.targetId || snap.baseVersion === null) {
        throw new Error('当前不是已保存的 Agent，无法更新。')
      }
      if (!findSaved(snap.targetId)) {
        throw new Error('该 Agent 已被删除，无法更新。')
      }
      const nextName = trimmedName !== snap.initialName ? trimmedName : undefined
      if (nextName === undefined && isOverrideEmpty(snap.overrideSnapshot)) {
        throw new Error('没有需要保存的修改。')
      }
      const patchReq = buildPatchRequest(snap.baseVersion, snap.overrideSnapshot, nextName)
      const patch = { id: snap.targetId, edits: new Map<SessionOverrideKey, unknown>() }
      inFlightPatches.add(patch)
      let agent: Agent
      try {
        agent = await management.patchAgent(snap.targetId, patchReq)
      } finally {
        inFlightPatches.delete(patch)
      }
      // Keep any newer edits made while the PATCH request was in flight (including reverting a
      // field back to the old baseline, which deleted its override key before the response landed).
      if (version === sessionVersion) {
        const current = overrides.value[agent.id]
        if (current || patch.edits.size > 0) {
          const remaining: PresetOverride = {}
          for (const key of SESSION_OVERRIDE_KEYS) {
            const val = patch.edits.has(key)
              ? patch.edits.get(key)
              : current?.[key] !== undefined &&
                  !(
                    snap.overrideSnapshot[key] !== undefined &&
                    equalsField(key, current[key] as never, snap.overrideSnapshot[key] as never)
                  )
                ? current[key]
                : undefined
            if (val !== undefined) {
              ;(remaining as Record<string, unknown>)[key] = cloneField(key, val as never)
            }
          }
          setPresetOverride(agent.id, pruneOverrideAgainstBase(remaining, savedBase(agent)))
        }
        if (activeId.value === snap.targetId) remember()
      }
      return agent
    }

    const liveSaved = snap.targetId ? findSaved(snap.targetId) : undefined
    const baseImageModel = liveSaved ? liveSaved.image_model : snap.draftSnapshot.imageModel
    const baseSections = liveSaved ? liveSaved.memory_sections : snap.baseMemorySections
    const baseReq: CreateAgentRequest = {
      name: trimmedName,
      ...(snap.targetId
        ? {
            description: liveSaved?.description ?? snap.baseDescription,
            mode: liveSaved?.mode ?? snap.baseMode ?? 'agent',
            system_prompt: liveSaved?.system_prompt ?? snap.instructionPreview,
          }
        : { system_prompt: store.defaultConfig?.system_prompt ?? snap.instructionPreview }),
      model: liveSaved?.model || snap.draftSnapshot.model,
      ...(baseImageModel ? { image_model: baseImageModel } : {}),
      thinking: readThinking(liveSaved?.thinking ?? snap.draftSnapshot.thinking),
      tools: [...(liveSaved?.tools ?? snap.draftSnapshot.tools)],
      skills: [...(liveSaved?.skills ?? snap.draftSnapshot.skills)],
      ...(baseSections ? { memory_sections: [...baseSections] } : {}),
    }
    const createReq = snap.targetId
      ? applyOverrideToCreateRequest(baseReq, snap.overrideSnapshot)
      : baseReq

    const agent = await management.addAgent(createReq)
    // Do not discard newer edits made while a save request was in flight.
    if (version === sessionVersion) {
      const originId = snap.targetId ?? TEMPORARY_ID
      if (activeId.value === originId && sameDraft(draft.value, snap.draftSnapshot)) {
        quietly(() => {
          if (originId === TEMPORARY_ID) temporaryOverride.value = {}
          else setPresetOverride(originId, undefined)
          activeId.value = agent.id
        })
        remember()
      }
    }
    return agent
  }

  function settings(): NativeAgentSelection {
    const config = draft.value
    const activeModel = findModel(config.model)
    const pureImage = isPureImageModel(activeModel)
    const imageParams = outputsImage(activeModel)
      ? sanitizeImageParams(
          imageParamsByModel.value[config.model],
          getImageCapabilities(activeModel)
        )
      : undefined
    const saved = activeSaved.value
    const isChat = mode.value === 'chat' || saved?.mode === 'chat'

    if (saved) {
      const ov = pruneOverrideAgainstBase(overrides.value[saved.id], savedBase(saved))
      const wireOverrides = buildPresetWireOverrides(config, ov, {
        chat: isChat,
        pureImage,
        hasImageTool: !isChat && config.tools.includes('image'),
      })
      return {
        kind: 'preset',
        presetId: saved.id,
        chat: isChat,
        overrides: wireOverrides,
        ...(imageParams ? { imageParams } : {}),
      }
    }

    const instruction = effectiveInstruction.value
    const imageModel =
      !isChat && config.tools.includes('image') && effectiveImageModel.value
        ? effectiveImageModel.value
        : undefined
    return {
      kind: 'temporary',
      chat: isChat,
      ...(config.model ? { model: config.model } : {}),
      ...(pureImage ? {} : { thinking: config.thinking }),
      ...(isChat
        ? instruction
          ? { systemPrompt: instruction }
          : {}
        : {
            inline: {
              instructions: instruction,
              tools: [...config.tools],
              skills: [...config.skills],
            },
          }),
      ...(imageModel ? { imageModel } : {}),
      ...(imageParams ? { imageParams } : {}),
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
    activeInstruction,
    effectiveInstruction,
    modified,
    instances,
    tools,
    imageParamsByModel,
    currentImageParams,
    setImageParams,
    effectiveImageModel,
    setImageModel,
    setField,
    switchMode,
    select,
    captureSaveSnapshot,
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
