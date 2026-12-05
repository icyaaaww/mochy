import type { WirePresetOverrides } from '@/shared/types'
import type {
  Agent,
  AgentConfiguration,
  CreateAgentRequest,
  PatchAgentOverridesRequest,
} from './types'
import { readThinking, type ThinkingLevel } from './thinking'

// Single source of truth for the session-editable preset override whitelist.
// Contract test verifies SESSION_OVERRIDE_WIRE_KEYS matches internal/agent/domain/testdata/run-overrides.json.
export const SESSION_OVERRIDE_KEYS = ['model', 'thinking', 'tools', 'skills', 'imageModel'] as const

export type SessionOverrideKey = (typeof SESSION_OVERRIDE_KEYS)[number]

export type OverrideWireKey = Exclude<keyof PatchAgentOverridesRequest, 'version' | 'name'>

export type RunEncodePolicy = 'alwaysSend' | 'sparse'

export interface RunEncodeContext {
  chat: boolean
  pureImage: boolean
  hasImageTool: boolean
}

export interface OverrideValueMap {
  model: string
  thinking: ThinkingLevel
  tools: string[]
  skills: string[]
  imageModel: string
}

export type OverrideBase = { [K in SessionOverrideKey]: OverrideValueMap[K] }

// Read-only display draft derived directly from the whitelist: every field is
// immutable at both type and runtime (Object.freeze) and `imageModel` uses '' for empty.
export type DraftConfig = {
  readonly [K in SessionOverrideKey]: OverrideValueMap[K] extends string[]
    ? readonly string[]
    : OverrideValueMap[K]
}

export type PresetOverride = {
  [K in SessionOverrideKey]?: OverrideValueMap[K]
}

export interface OverrideFieldSpec<K extends SessionOverrideKey> {
  wireKey: OverrideWireKey
  runPolicy: RunEncodePolicy
  equals: (a: OverrideValueMap[K], b: OverrideValueMap[K]) => boolean
  clone: (value: OverrideValueMap[K]) => OverrideValueMap[K]
  parse: (raw: unknown) => OverrideValueMap[K] | undefined
  encodeForRun: (
    out: WirePresetOverrides,
    value: OverrideValueMap[K],
    ctx: RunEncodeContext
  ) => void
  omitEmptyOnCreate?: boolean
}

const sameScalar = <T>(a: T, b: T) => a === b
const keepScalar = <T>(v: T) => v
const copyList = (v: readonly string[]) => [...v]
const sameList = (a: readonly string[], b: readonly string[]) =>
  a.length === b.length && a.every((item, i) => item === b[i])
const parseList = (raw: unknown): string[] | undefined =>
  Array.isArray(raw) ? raw.filter((x): x is string => typeof x === 'string') : undefined

const listSpec = <K extends 'tools' | 'skills'>(wireKey: K): OverrideFieldSpec<K> => ({
  wireKey,
  runPolicy: 'sparse',
  equals: sameList,
  clone: copyList,
  parse: parseList,
  encodeForRun: (out, v, ctx) => {
    if (!ctx.chat) out[wireKey] = [...v]
  },
})

export const OVERRIDE_FIELD_SPECS: { [K in SessionOverrideKey]: OverrideFieldSpec<K> } = {
  model: {
    wireKey: 'model',
    runPolicy: 'alwaysSend',
    equals: sameScalar,
    clone: keepScalar,
    parse: (r) => (typeof r === 'string' && r ? r : undefined),
    encodeForRun: (out, v) => {
      if (v) out.model = v
    },
  },
  thinking: {
    wireKey: 'thinking',
    runPolicy: 'alwaysSend',
    equals: sameScalar,
    clone: keepScalar,
    parse: (r) => (r == null ? undefined : readThinking(r)),
    encodeForRun: (out, v, ctx) => {
      if (!ctx.pureImage) out.thinking = v
    },
  },
  tools: listSpec('tools'),
  skills: listSpec('skills'),
  imageModel: {
    wireKey: 'image_model',
    runPolicy: 'sparse',
    equals: sameScalar,
    clone: keepScalar,
    parse: (r) => (typeof r === 'string' ? r : undefined),
    encodeForRun: (out, v, ctx) => {
      if (!ctx.chat && ctx.hasImageTool) out.image_model = v
    },
    omitEmptyOnCreate: true,
  },
}

export const SESSION_OVERRIDE_WIRE_KEYS: readonly OverrideWireKey[] = SESSION_OVERRIDE_KEYS.map(
  (k) => OVERRIDE_FIELD_SPECS[k].wireKey
)

const makeBase = (
  src: {
    thinking?: unknown
    tools?: string[]
    skills?: string[]
    image_model?: string
  } | null,
  model: string
): OverrideBase => ({
  model,
  thinking: readThinking(src?.thinking),
  tools: [...(src?.tools ?? [])],
  skills: [...(src?.skills ?? [])],
  imageModel: src?.image_model ?? '',
})

export const baseFromSavedAgent = (agent: Agent, fallbackModel: string): OverrideBase =>
  makeBase(agent, agent.model || fallbackModel)

export const baseFromDefaultConfig = (
  defaults: AgentConfiguration | null,
  model: string
): OverrideBase => makeBase(defaults, model)

const freezeDraft = (raw: Record<SessionOverrideKey, unknown>): DraftConfig => {
  for (const k of SESSION_OVERRIDE_KEYS) {
    if (Array.isArray(raw[k])) Object.freeze(raw[k])
  }
  return Object.freeze(raw) as unknown as DraftConfig
}

export function resolveDraft(base: OverrideBase, override?: PresetOverride): DraftConfig {
  const out = {} as Record<SessionOverrideKey, unknown>
  for (const k of SESSION_OVERRIDE_KEYS) {
    const v = override?.[k]
    out[k] = OVERRIDE_FIELD_SPECS[k].clone((v !== undefined ? v : base[k]) as never)
  }
  return freezeDraft(out)
}

export const equalsField = <K extends SessionOverrideKey>(
  key: K,
  a: OverrideValueMap[K],
  b: OverrideValueMap[K]
): boolean => OVERRIDE_FIELD_SPECS[key].equals(a, b)

export const cloneField = <K extends SessionOverrideKey>(
  key: K,
  value: OverrideValueMap[K]
): OverrideValueMap[K] => OVERRIDE_FIELD_SPECS[key].clone(value)

export const isOverrideEmpty = (override?: PresetOverride): boolean =>
  !override || SESSION_OVERRIDE_KEYS.every((k) => override[k] === undefined)

export const sameOverride = (
  a: PresetOverride | undefined,
  b: PresetOverride | undefined
): boolean =>
  SESSION_OVERRIDE_KEYS.every((k) => {
    const av = a?.[k]
    const bv = b?.[k]
    return av === undefined && bv === undefined
      ? true
      : av !== undefined && bv !== undefined && equalsField(k, av as never, bv as never)
  })

const buildOverride = (
  pick: <K extends SessionOverrideKey>(key: K) => OverrideValueMap[K] | undefined
): PresetOverride | undefined => {
  const out: PresetOverride = {}
  for (const k of SESSION_OVERRIDE_KEYS) {
    const v = pick(k)
    if (v !== undefined) (out as Record<string, unknown>)[k] = v
  }
  return isOverrideEmpty(out) ? undefined : out
}

export const cloneOverride = (override?: PresetOverride): PresetOverride =>
  buildOverride((k) => {
    const v = override?.[k]
    return v !== undefined ? cloneField(k, v) : undefined
  }) ?? {}

export function setOverrideField<K extends SessionOverrideKey>(
  current: PresetOverride | undefined,
  base: OverrideBase,
  key: K,
  value: OverrideValueMap[K]
): PresetOverride | undefined {
  const next = cloneOverride(current)
  const spec = OVERRIDE_FIELD_SPECS[key]
  if (spec.equals(value, base[key])) delete next[key]
  else next[key] = spec.clone(value)
  return isOverrideEmpty(next) ? undefined : next
}

export const pruneOverrideAgainstBase = (
  override: PresetOverride | undefined,
  base: OverrideBase
): PresetOverride | undefined =>
  override
    ? buildOverride((k) => {
        const v = override[k]
        const spec = OVERRIDE_FIELD_SPECS[k]
        return v !== undefined && !spec.equals(v, base[k]) ? spec.clone(v) : undefined
      })
    : undefined

export function parsePresetOverride(
  raw: unknown,
  options: { omitModel?: boolean } = {}
): PresetOverride | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined
  const rec = raw as Record<string, unknown>
  return buildOverride((k) =>
    (options.omitModel && k === 'model') || !(k in rec)
      ? undefined
      : OVERRIDE_FIELD_SPECS[k].parse(rec[k])
  )
}

export function buildPresetWireOverrides(
  draft: DraftConfig,
  override: PresetOverride | undefined,
  ctx: RunEncodeContext
): WirePresetOverrides {
  const out: WirePresetOverrides = {}
  for (const k of SESSION_OVERRIDE_KEYS) {
    const spec = OVERRIDE_FIELD_SPECS[k]
    const v = spec.runPolicy === 'alwaysSend' ? draft[k] : override?.[k]
    if (v !== undefined) spec.encodeForRun(out, v as never, ctx)
  }
  return out
}

const applyToWire = (
  out: Record<string, unknown>,
  override: PresetOverride,
  omitEmptyOnCreate = false
) => {
  for (const k of SESSION_OVERRIDE_KEYS) {
    const v = override[k]
    if (v === undefined) continue
    const spec = OVERRIDE_FIELD_SPECS[k]
    if (omitEmptyOnCreate && spec.omitEmptyOnCreate && !v) delete out[spec.wireKey]
    else out[spec.wireKey] = spec.clone(v as never)
  }
}

export function buildPatchRequest(
  version: number,
  override: PresetOverride,
  name?: string
): PatchAgentOverridesRequest {
  const req: PatchAgentOverridesRequest = name !== undefined ? { version, name } : { version }
  applyToWire(req as unknown as Record<string, unknown>, override)
  return req
}

export function applyOverrideToCreateRequest(
  base: CreateAgentRequest,
  override: PresetOverride
): CreateAgentRequest {
  const req: CreateAgentRequest = {
    ...base,
    tools: [...(base.tools ?? [])],
    skills: [...(base.skills ?? [])],
    ...(base.memory_sections ? { memory_sections: [...base.memory_sections] } : {}),
  }
  applyToWire(req as unknown as Record<string, unknown>, override, true)
  return req
}
