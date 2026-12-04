import {
  getImageCapabilities,
  isPureImageModel,
  outputsImage,
  sanitizeImageParams,
  type ImageParams,
} from '@/shared/models/imageCapabilities'
import type { WireAgentSelection } from '@/shared/types'
import { DEFAULT_MODEL, findModel, type AgentRecord } from './catalog'

/** What a run is configured with, resolved from the request's agent selection. */
export interface RunConfig {
  mode: 'chat' | 'agent'
  model: string
  imageParams?: ImageParams
  /** The model generate_image calls; only an Agent run with the image tool has one. */
  imageModel?: string
  tools: string[]
  agentId?: string
  agentName?: string
}

export type RunKind = 'pure-image' | 'multimodal' | 'text' | 'agent'

export const kindOf = (config: RunConfig): RunKind => {
  const model = findModel(config.model)
  if (isPureImageModel(model)) return 'pure-image'
  if (config.mode === 'agent') return 'agent'
  return outputsImage(model) ? 'multimodal' : 'text'
}

/** A request's selection over the agents it may name; `fallback` when it names nothing. */
export function resolveConfig(
  sel: WireAgentSelection | undefined,
  agents: AgentRecord[],
  fallback?: RunConfig
): RunConfig {
  if (!sel) return fallback ?? { mode: 'chat', model: DEFAULT_MODEL, tools: [] }
  const preset =
    sel.preset_id && sel.preset_id !== 'builtin:chat'
      ? agents.find((a) => a.id === sel.preset_id)
      : undefined
  const agent = !!sel.inline || (!!preset && !sel.chat)
  const tools = agent ? (sel.inline?.tools ?? sel.tools ?? preset?.spec.tool_groups ?? []) : []
  const modelKey = sel.model || preset?.spec.model || fallback?.model || DEFAULT_MODEL
  const imageModel =
    agent && tools.includes('image')
      ? sel.image_model !== undefined
        ? sel.image_model || undefined
        : preset?.spec.image_model
      : undefined
  const imageParams = sanitizeImageParams(
    sel.image_params,
    getImageCapabilities(findModel(modelKey))
  )
  return {
    mode: agent ? 'agent' : 'chat',
    model: modelKey,
    tools: [...tools],
    ...(imageParams ? { imageParams } : {}),
    ...(imageModel ? { imageModel } : {}),
    ...(agent && preset ? { agentId: preset.id, agentName: preset.spec.name } : {}),
  }
}
