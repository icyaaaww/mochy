import type { ImageParams } from '@/shared/models/imageCapabilities'
import type { WireAgentSelection } from '@/shared/types'
import {
  baseFromDefaultConfig,
  baseFromSavedAgent,
  setOverrideField,
  type PresetOverride,
} from './overrideSchema'
import type { WorkMode } from './sessionTypes'
import { readThinking } from './thinking'
import type { Agent, AgentConfiguration } from './types'

export const BUILTIN_CHAT_PRESET_ID = 'builtin:chat'
export const BUILTIN_AGENT_PRESET_ID = 'builtin:agent'
const TEMPORARY_ID = 'temporary'

export interface SessionDecodeContext {
  savedAgents: readonly Agent[]
  agentsLoaded: boolean
  defaultConfig: AgentConfiguration | null
  resolveModelKey: (ref: string | undefined) => string | undefined
  firstUsable: () => string
}

export interface DecodedSessionState {
  mode: WorkMode
  activeId: string
  pendingAgent?: string
  temporaryModel?: string
  temporaryUntouched: boolean
  pendingModel?: string
  temporaryOverride: PresetOverride
  presetOverride?: { id: string; override: PresetOverride | undefined }
  rememberedImageModel: string
  imageParams?: { modelId: string; params: ImageParams }
}

const isBuiltinPreset = (id: string | undefined): boolean =>
  id === BUILTIN_CHAT_PRESET_ID || id === BUILTIN_AGENT_PRESET_ID

function resolveRefOrKeep(
  ref: string | undefined,
  resolveModelKey: (ref: string | undefined) => string | undefined
): string {
  if (!ref) return ''
  return resolveModelKey(ref) ?? ref
}

/**
 * Pure round-trip inverse of `useAgentSession.settings()` + `encodeAgentSelection()`.
 * Converts a server `WireAgentSelection` into the sparse UI working state without
 * duplicating server-side preset resolution.
 */
export function sessionFromSelection(
  wire: WireAgentSelection,
  ctx: SessionDecodeContext
): DecodedSessionState {
  const modelKey = ctx.resolveModelKey(wire.model)
  const pendingModel = wire.model && !modelKey ? wire.model : undefined

  // User-saved Agent preset selection (Chat mode is decoupled from saved presets).
  if (wire.preset_id && !isBuiltinPreset(wire.preset_id) && !wire.chat) {
    const saved = ctx.savedAgents.find((a) => a.id === wire.preset_id && a.mode !== 'chat')
    if (saved) {
      const base = baseFromSavedAgent(saved, ctx.firstUsable())
      let ov: PresetOverride | undefined
      if (modelKey) ov = setOverrideField(ov, base, 'model', modelKey)
      if (wire.thinking !== undefined) {
        ov = setOverrideField(ov, base, 'thinking', readThinking(wire.thinking))
      }
      if (wire.tools !== undefined) {
        ov = setOverrideField(ov, base, 'tools', [...wire.tools])
      }
      if (wire.skills !== undefined) {
        ov = setOverrideField(ov, base, 'skills', [...wire.skills])
      }
      if (wire.image_model !== undefined) {
        const imgKey =
          wire.image_model === '' ? '' : resolveRefOrKeep(wire.image_model, ctx.resolveModelKey)
        ov = setOverrideField(ov, base, 'imageModel', imgKey)
      }
      const effectiveModel = modelKey ?? base.model
      return {
        mode: 'agent',
        activeId: saved.id,
        temporaryUntouched: true,
        pendingModel,
        temporaryOverride: {},
        presetOverride: { id: saved.id, override: ov },
        rememberedImageModel: '',
        ...(wire.image_params && effectiveModel
          ? { imageParams: { modelId: effectiveModel, params: { ...wire.image_params } } }
          : {}),
      }
    }
    // Preset list has not loaded yet: wait for reconciliation to re-apply.
    if (!ctx.agentsLoaded) {
      return {
        mode: 'agent',
        activeId: TEMPORARY_ID,
        pendingAgent: wire.preset_id,
        temporaryModel: modelKey,
        temporaryUntouched: !modelKey,
        pendingModel,
        temporaryOverride: {},
        rememberedImageModel: '',
      }
    }
    // Preset was deleted: degrade cleanly to temporary while keeping model/thinking/tools/skills/imageModel.
  }

  // Temporary chat or temporary agent (inline / builtin:chat / builtin:agent).
  const isChat =
    wire.chat === true ||
    wire.preset_id === BUILTIN_CHAT_PRESET_ID ||
    (!wire.inline && !wire.preset_id)
  const mode: WorkMode = isChat ? 'chat' : 'agent'
  const tempModel = modelKey ?? ctx.firstUsable()
  const base = baseFromDefaultConfig(ctx.defaultConfig, tempModel)
  let tempOv: PresetOverride | undefined

  if (wire.thinking !== undefined) {
    tempOv = setOverrideField(tempOv, base, 'thinking', readThinking(wire.thinking))
  }
  if (!isChat) {
    const tools = wire.inline?.tools ?? wire.tools
    if (tools !== undefined) {
      tempOv = setOverrideField(tempOv, base, 'tools', [...tools])
    }
    const skills = wire.inline?.skills ?? wire.skills
    if (skills !== undefined) {
      tempOv = setOverrideField(tempOv, base, 'skills', [...skills])
    }
    if (wire.image_model !== undefined) {
      const imgKey =
        wire.image_model === '' ? '' : resolveRefOrKeep(wire.image_model, ctx.resolveModelKey)
      tempOv = setOverrideField(tempOv, base, 'imageModel', imgKey)
    } else if (tools?.includes('image') && base.imageModel !== '') {
      // settings() omits image_model on temporary agent when cleared; preserve explicit clear over defaultConfig.
      tempOv = setOverrideField(tempOv, base, 'imageModel', '')
    }
  }

  const rememberedImg =
    wire.image_model && wire.image_model !== ''
      ? resolveRefOrKeep(wire.image_model, ctx.resolveModelKey)
      : ''

  return {
    mode,
    activeId: TEMPORARY_ID,
    temporaryModel: modelKey,
    temporaryUntouched: !modelKey,
    pendingModel,
    temporaryOverride: tempOv ?? {},
    rememberedImageModel: rememberedImg,
    ...(wire.image_params && (modelKey ?? tempModel)
      ? { imageParams: { modelId: modelKey ?? tempModel, params: { ...wire.image_params } } }
      : {}),
  }
}
