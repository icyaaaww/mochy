import type { ShallowRef } from 'vue'
import type { ImageParams } from '@/shared/models/imageCapabilities'
import type { NativeAgentSelection, WirePresetOverrides } from '@/shared/types'
import { RECORDED_CHAT_ACTIONS, type ChatActions } from './actions'

type RecordedChatAction = (typeof RECORDED_CHAT_ACTIONS)[number]

// Recordings made before NativeAgentSelection carried flat settings fields or positional
// send arguments; translate them at the replay boundary so production paths stay strictly typed.
const POSITIONAL_SEND = [
  'text',
  'model',
  'thinking',
  'attachments',
  'agent',
  'systemPrompt',
  'agentConfig',
  'mode',
] as const

const isNativeSelection = (value: unknown): value is NativeAgentSelection =>
  !!value &&
  typeof value === 'object' &&
  !Array.isArray(value) &&
  (((value as { kind?: unknown; overrides?: unknown }).kind === 'preset' &&
    typeof (value as { overrides?: unknown }).overrides === 'object') ||
    (value as { kind?: unknown }).kind === 'temporary')

export function legacyToSelection(raw: unknown): NativeAgentSelection | undefined {
  if (raw == null) return undefined
  if (isNativeSelection(raw)) return raw
  if (typeof raw !== 'object' || Array.isArray(raw)) return undefined
  const obj = raw as Record<string, unknown>
  const mode = typeof obj.mode === 'string' ? obj.mode : ''
  const model = typeof obj.model === 'string' ? obj.model.trim() : undefined
  const agent = typeof obj.agent === 'string' ? obj.agent.trim() : undefined
  const rawPrompt = obj.systemPrompt ?? obj.system_prompt
  const systemPrompt = typeof rawPrompt === 'string' ? rawPrompt : undefined
  const rawImageModel = obj.imageModel ?? obj.image_model
  const imageModel = typeof rawImageModel === 'string' ? rawImageModel : undefined
  const rawImageParams = obj.imageParams ?? obj.image_params
  const imageParams =
    rawImageParams && typeof rawImageParams === 'object' && !Array.isArray(rawImageParams)
      ? (rawImageParams as ImageParams)
      : undefined
  const rawThinking = obj.thinking
  const thinking =
    typeof rawThinking === 'string' && rawThinking.trim()
      ? rawThinking.trim()
      : typeof rawThinking === 'boolean'
        ? rawThinking
          ? 'high'
          : 'off'
        : undefined
  const rawCfg = obj.agentConfig ?? obj.agent_config
  const rawConfig =
    rawCfg && typeof rawCfg === 'object' && !Array.isArray(rawCfg)
      ? (rawCfg as { system_prompt?: unknown; tools?: unknown; skills?: unknown })
      : undefined

  if (
    !mode &&
    !model &&
    !agent &&
    !systemPrompt &&
    !thinking &&
    !rawConfig &&
    !imageModel &&
    !imageParams
  ) {
    return undefined
  }
  const list = (v: unknown) =>
    Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : undefined
  if (agent) {
    const chat = mode === 'chat'
    const tools = list(rawConfig?.tools)
    const skills = list(rawConfig?.skills)
    const overrides: WirePresetOverrides = {
      ...(model ? { model } : {}),
      ...(thinking ? { thinking } : {}),
      ...(!chat && tools !== undefined ? { tools } : {}),
      ...(!chat && skills !== undefined ? { skills } : {}),
      ...(!chat && imageModel !== undefined ? { image_model: imageModel } : {}),
    }
    return {
      kind: 'preset',
      presetId: agent,
      chat,
      overrides,
      ...(imageParams ? { imageParams } : {}),
    }
  }
  // Legacy model-only or prompt-only recordings (without mode='agent' or agentConfig) ran in Chat mode.
  const chat = mode === 'chat' || (mode !== 'agent' && !rawConfig)
  const promptText =
    systemPrompt || (typeof rawConfig?.system_prompt === 'string' ? rawConfig.system_prompt : '')
  const inline =
    !chat && rawConfig
      ? {
          instructions:
            typeof rawConfig.system_prompt === 'string'
              ? rawConfig.system_prompt
              : (systemPrompt ?? ''),
          tools: list(rawConfig.tools) ?? [],
          skills: list(rawConfig.skills) ?? [],
        }
      : undefined
  return {
    kind: 'temporary',
    chat,
    ...(model ? { model } : {}),
    ...(thinking ? { thinking } : {}),
    ...(chat
      ? promptText
        ? { systemPrompt: promptText }
        : {}
      : inline
        ? { inline }
        : systemPrompt
          ? { systemPrompt }
          : {}),
    ...(!chat && imageModel ? { imageModel } : {}),
    ...(imageParams ? { imageParams } : {}),
  }
}

const normalizeSendArg = (raw: unknown): unknown => {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return raw
  const obj = raw as Record<string, unknown>
  if ('selection' in obj) return raw
  const selection = legacyToSelection(obj)
  return {
    text: obj.text,
    ...(obj.attachments !== undefined ? { attachments: obj.attachments } : {}),
    ...(selection ? { selection } : {}),
  }
}

const normalizeReplayArgs = (name: RecordedChatAction, args: unknown[]): unknown[] => {
  if (name === 'sendMessage') {
    if (typeof args[0] === 'string') {
      const legacy = {
        ...Object.fromEntries(POSITIONAL_SEND.map((field, i) => [field, args[i]])),
        ...(args[8] as object | undefined),
      }
      return [normalizeSendArg(legacy)]
    }
    return args.length ? [normalizeSendArg(args[0])] : args
  }
  if (name === 'regenerateMessage' && args.length >= 3) {
    return [args[0], args[1], legacyToSelection(args[2])]
  }
  if (name === 'continueRun' && args.length >= 2) {
    return [args[0], legacyToSelection(args[1]), ...args.slice(2)]
  }
  if (name === 'editMessage' && args.length >= 4) {
    return [args[0], args[1], args[2], legacyToSelection(args[3]), ...args.slice(4)]
  }
  return args
}

export function replayChatAction(
  slot: ShallowRef<ChatActions | undefined>,
  name: string,
  args: unknown[]
): unknown {
  const actions = slot.value
  if (!actions) throw new Error('聊天界面尚未挂载')
  if (!(RECORDED_CHAT_ACTIONS as readonly string[]).includes(name))
    throw new Error(`未知聊天操作：${name}`)
  const recordedName = name as RecordedChatAction
  const action = actions[recordedName] as (...a: unknown[]) => unknown
  return action(...normalizeReplayArgs(recordedName, args))
}
