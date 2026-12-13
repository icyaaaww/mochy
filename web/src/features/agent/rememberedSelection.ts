import { readAppStorage, writeAppStorage } from '@/shared/lib/storage/appStorage'
import { normalizeRunStartedImageParams, type ImageParams } from '@/shared/models/imageCapabilities'
import { parsePresetOverride, type PresetOverride } from './overrideSchema'
import type { WorkMode } from './sessionTypes'

// The selector as the user last left it, so a new conversation starts from it: the mode, the
// instance, the temporary Agent's model and sparse per-instance whitelist overrides.
export interface RememberedSelection {
  mode: WorkMode
  /** A saved preset; absent means the temporary Agent. */
  agentId?: string
  /** The temporary Agent's model; the name finds it again if its ID changes. */
  modelId?: string
  modelName?: string
  /** Last tool-capable model used in Agent mode, for auto-switching back from image models. */
  lastAgentModelId?: string
  /** Last selected image model for Agent generate_image tool. */
  imageModelId?: string
  /** Per-model image generation parameter drafts. */
  imageParamsByModel?: Record<string, ImageParams>
  /** Sparse overrides on the temporary Agent's defaults (model lives in modelId above). */
  temporary?: PresetOverride
  /** Sparse overrides on saved presets, by preset ID (never carries instruction). */
  overrides: Record<string, PresetOverride>
}

const readImageParamsMap = (raw: unknown): Record<string, ImageParams> | undefined => {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined
  const out: Record<string, ImageParams> = {}
  for (const [modelId, value] of Object.entries(raw as Record<string, unknown>)) {
    const parsed = normalizeRunStartedImageParams(value)
    if (parsed) out[modelId] = parsed
  }
  return Object.keys(out).length > 0 ? out : undefined
}

const stripLegacyImageModel = (
  entry: PresetOverride | undefined
): { value: PresetOverride | undefined; stripped: boolean } => {
  if (!entry || !('imageModel' in entry)) return { value: entry, stripped: false }
  const rest = { ...entry }
  delete rest.imageModel
  return { value: Object.keys(rest).length > 0 ? rest : undefined, stripped: true }
}

const readOverridesMap = (
  raw: unknown
): { overrides: Record<string, PresetOverride>; stripped: boolean } => {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw))
    return { overrides: {}, stripped: false }
  const out: Record<string, PresetOverride> = {}
  let stripped = false
  for (const [id, entry] of Object.entries(raw as Record<string, unknown>)) {
    if (!id) continue
    const parsed = parsePresetOverride(entry)
    const clean = stripLegacyImageModel(parsed)
    if (clean.stripped) stripped = true
    if (clean.value) out[id] = clean.value
  }
  return { overrides: out, stripped }
}

// Earlier records ({ type: 'model', modelId, modelName }) read as the model alone.
// Legacy records with full-snapshot `copies`, `temporary.instruction`, or deprecated
// local `imageModelId` / `imageModel` overrides are discarded and rewritten clean so
// upgraded browsers never let hidden local state shadow the global default image model.
export function readRememberedSelection(): RememberedSelection {
  try {
    const raw = readAppStorage('lastManualChatSelection')
    if (!raw) return { mode: 'agent', overrides: {} }
    const saved = JSON.parse(raw) as Record<string, unknown>
    if (!saved || typeof saved !== 'object' || Array.isArray(saved)) {
      return { mode: 'agent', overrides: {} }
    }
    const str = (v: unknown) => (typeof v === 'string' ? v : undefined)
    const imageParamsByModel = readImageParamsMap(saved.imageParamsByModel)
    const tempClean = stripLegacyImageModel(
      parsePresetOverride(saved.temporary, { omitModel: true })
    )
    const overridesClean = readOverridesMap(saved.overrides)
    const cleaned: RememberedSelection = {
      mode: saved.mode === 'chat' ? 'chat' : 'agent',
      agentId: str(saved.agentId),
      modelId: str(saved.modelId),
      modelName: str(saved.modelName),
      lastAgentModelId: str(saved.lastAgentModelId),
      ...(imageParamsByModel ? { imageParamsByModel } : {}),
      ...(tempClean.value ? { temporary: tempClean.value } : {}),
      overrides: overridesClean.overrides,
    }
    const hasLegacyPoison =
      'copies' in saved ||
      'imageModelId' in saved ||
      tempClean.stripped ||
      overridesClean.stripped ||
      (!!saved.temporary &&
        typeof saved.temporary === 'object' &&
        !Array.isArray(saved.temporary) &&
        'instruction' in saved.temporary)
    if (hasLegacyPoison) {
      writeRememberedSelection(cleaned)
    }
    return cleaned
  } catch {
    return { mode: 'agent', overrides: {} }
  }
}

export function writeRememberedSelection(selection: RememberedSelection): void {
  writeAppStorage('lastManualChatSelection', JSON.stringify(selection))
}

export function findRememberedModel<T extends { id: string; name: string }>(
  selection: RememberedSelection,
  models: T[]
): T | undefined {
  return models.find(
    (m) =>
      (selection.modelId && m.id === selection.modelId) ||
      (selection.modelName && m.name === selection.modelName)
  )
}
