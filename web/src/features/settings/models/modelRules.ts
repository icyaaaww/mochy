// The rules the model pages follow, kept apart from them so they can be tested: which
// channels a request for a model tries and in what order, which of them can send now,
// what keeps a model from being sent, and how its own channel order follows an ID.
import {
  officialChannelExhausted,
  type CatalogModel,
  type ChannelEntry,
  type Provider,
  type ProviderPriorityEntry,
} from '@/features/provider'
import { bindingKey, heldBy } from '@/features/provider/bindings'
import type { UserMachine } from '@/features/machines/types'
import { channelBlocked } from '@/features/settings/channels/channelRules'
import { closeness, sureMatch, type Named } from '@/features/settings/channels/modelMatch'

/** What the rules read: the channels in the order tried, the model list, the computers. */
export interface ModelWorld {
  entries: ChannelEntry[]
  catalog: CatalogModel[]
  machines: UserMachine[]
  /** Until the computers have loaded, none is said to be offline. */
  machinesLoaded: boolean
}

/** One channel a request for the model tries: under which ID, in which format. */
export interface Route {
  channelId: string
  channelName: string
  official: boolean
  /** The ID the channel is called with. */
  apiModelId: string
  format?: string
  /** Why the request skips it now; '' when it can send. */
  blocked: string
}

const routeKey = (channelId: string, apiModelId: string) => `${channelId}::${apiModelId}`
export const keyOfRoute = (r: Pick<Route, 'channelId' | 'apiModelId'>) =>
  routeKey(r.channelId, r.apiModelId)
const keyOfEntry = (p: ProviderPriorityEntry) => routeKey(p.providerId, p.apiModelId)

/**
 * The enabled channels a request for the model tries, in order, as the backend resolves
 * them: the channel list's order, or the model's own once it has one (a channel it does
 * not name goes after those it does). A channel that is configured but cannot send now
 * (its computer offline, its balance used up) is listed, marked blocked.
 */
export const routesFor = (world: ModelWorld, modelId: string): Route[] => {
  const all: Route[] = []
  for (const e of world.entries) {
    if (e.official) {
      if (e.official.models.includes(modelId))
        all.push({
          channelId: e.id,
          channelName: e.official.name,
          official: true,
          apiModelId: modelId,
          blocked: officialChannelExhausted(e.official) ? '渠道余额已用尽' : '',
        })
      continue
    }
    const p = e.provider
    if (!p.enabled) continue
    const blocked = channelBlocked(p, world.machines, world.machinesLoaded)
    for (const b of p.bindings.filter((x) => x.modelId === modelId))
      all.push({
        channelId: p.id,
        channelName: p.name,
        official: false,
        apiModelId: bindingKey(b),
        format: b.supportedFormats[0] ?? p.supportedFormats[0],
        blocked,
      })
  }
  const model = world.catalog.find((m) => m.id === modelId)
  if (!model?.providerPriorityEnabled || !model.providerPriority?.length) return all
  const rank = new Map(model.providerPriority.map((p, i) => [keyOfEntry(p), i]))
  // Unnamed ones keep their order after the named: a finite rank, so the sort stays stable.
  const at = (r: Route) => rank.get(keyOfRoute(r)) ?? rank.size
  return [...all].sort((a, b) => at(a) - at(b))
}

/** The routes a request can take now: those configured, less the ones it would skip. */
export const sendableRoutes = (world: ModelWorld, modelId: string) =>
  routesFor(world, modelId).filter((r) => !r.blocked)

/** Why a request for the model cannot be sent now; '' when it can. */
export const sendProblem = (world: ModelWorld, modelId: string): string => {
  if (!world.catalog.some((m) => m.id === modelId)) return '模型已删除，请重新选择'
  const routes = routesFor(world, modelId)
  if (!routes.length) return '无可用渠道'
  if (routes.some((r) => !r.blocked)) return ''
  const channels = new Set(routes.map((r) => r.channelId))
  return channels.size > 1
    ? `${channels.size} 个渠道均不可用`
    : `「${routes[0]!.channelName}」不可用`
}

/** What a new agent starts on: the first model in the list that can be sent now. */
export const firstUsableModel = (world: ModelWorld) =>
  (world.catalog.find((m) => !sendProblem(world, m.id)) ?? world.catalog[0])?.id ?? ''

/** The channels a model is sent through now, by name, in order: "A · B 等 4 个". */
export const viaLabel = (routes: Route[]) => {
  const names = [...new Set(routes.map((r) => r.channelName))]
  return names.length > 3
    ? `${names.slice(0, 3).join(' · ')} 等 ${names.length} 个`
    : names.join(' · ')
}

// --- The model's own channel order ------------------------------------------------

/** The model's own order, as saved: the routes as they stand after a drag. */
export const priorityOf = (routes: Route[]): ProviderPriorityEntry[] =>
  routes.map((r) => ({ providerId: r.channelId, apiModelId: r.apiModelId }))

/**
 * A channel's ID renamed (the server replaces the binding): the model's own order keeps
 * the place it gave the old ID. Undefined when nothing names it.
 */
export const renamedInPriority = (
  priority: ProviderPriorityEntry[] | undefined,
  providerId: string,
  from: string,
  to: string
): ProviderPriorityEntry[] | undefined => {
  if (!priority?.some((p) => p.providerId === providerId && p.apiModelId === from)) return
  return priority.map((p) =>
    p.providerId === providerId && p.apiModelId === from ? { providerId, apiModelId: to } : p
  )
}

// --- A model's IDs on its channels -------------------------------------------------

/** The channel's IDs no model holds yet: those it lists, and those it holds unlinked. */
export const freeIds = (p: Provider, listed: string[]) => {
  const unlinked = p.bindings.filter((b) => !b.modelId).map(bindingKey)
  return [...new Set([...listed, ...unlinked])].filter((id) => !heldBy(p, id))
}

/**
 * The ID a channel takes for a new model, untouched: one of its own verbatim, else one
 * surely naming the model, else the model's ID.
 */
export const suggestedId = (free: string[], model: Named) =>
  free.find((id) => id === model.id) ?? free.find((id) => sureMatch(id, [model])) ?? model.id

/** An ID the channel offers a new model, and the model already holding it ('' none). */
export interface ChannelIdOption {
  id: string
  heldBy: string
}
export const channelIdOption = (p: Pick<Provider, 'bindings'>, id: string): ChannelIdOption => ({
  id,
  heldBy: heldBy(p, id)?.modelId ?? '',
})

/**
 * The IDs to choose a new model's from: what the channel lists, the IDs it already holds,
 * and the current choice, those closest to the model first (else in that order).
 */
export const channelIdOptions = (
  p: Pick<Provider, 'bindings'>,
  listed: string[],
  model: Named,
  current: string
): ChannelIdOption[] =>
  [...new Set([...listed, ...p.bindings.map(bindingKey), ...(current ? [current] : [])])]
    .map((id) => ({ option: channelIdOption(p, id), n: closeness(id, model) }))
    .sort((a, b) => b.n - a.n)
    .map((o) => o.option)

// --- The model's fields ----------------------------------------------------------

/** "128000", "128k", "1.5M" → tokens; '' → unknown (undefined); unreadable → null. */
export const parseWindow = (text: string): number | undefined | null => {
  if (!text.trim()) return undefined
  const m = /^(\d+(?:\.\d+)?)\s*([km])?$/i.exec(text.replace(/[,_\s]/g, ''))
  if (!m) return null
  const unit = m[2]?.toLowerCase() === 'm' ? 1e6 : m[2] ? 1e3 : 1
  return Math.round(Number(m[1]) * unit) || null
}

/** A window in a few characters: 128K, 1M, 1.5M; '' when unknown. */
export const tokensLabel = (n?: number) => {
  if (!n) return ''
  if (n >= 1_000_000) return `${+(n / 1_000_000).toFixed(1)}M`
  if (n >= 1_000) return `${Math.round(n / 1000)}K`
  return String(n)
}

/**
 * Lossless input formatting for editable token fields: uses M/K shorthand only
 * when exact so arbitrary positive integers (e.g. 123456, 1048576) round-trip
 * without silent rounding.
 */
export const tokensInputValue = (n?: number) => {
  if (!n) return ''
  if (n >= 1_000_000 && n % 100_000 === 0) return `${n / 1_000_000}M`
  if (n >= 1_000 && n % 1_000 === 0) return `${n / 1_000}K`
  return String(n)
}

const COMPACTION_PROMPT_TOKENS = 2_000
const COMPACTION_OUTPUT_RESERVE_MAX = 24_000
const COMPACTION_CEILING = 820_000

/**
 * Automatic proactive compaction threshold matching the backend formula:
 * T_auto(W) = min(floor(0.85*W), W - 2K - O_reserve, floor(W*820K/(W+820K)))
 * where O_reserve = min(maxOutput, 24K, floor(0.25*W)) (skipping maxOutput when unknown).
 * Rounded down to 1K (or 5K when >= 300K). Returns 0 when window is unknown.
 */
export const autoCompactionThreshold = (window?: number, maxOutput?: number): number => {
  if (!window || window <= 0) return 0
  const w = Math.floor(window)
  const ratio = Math.floor((w * 85) / 100)
  let reserve = Math.min(COMPACTION_OUTPUT_RESERVE_MAX, Math.floor(w / 4))
  if (maxOutput && maxOutput > 0 && maxOutput < reserve) {
    reserve = Math.floor(maxOutput)
  }
  const headroom = w - COMPACTION_PROMPT_TOKENS - reserve
  const harmonic = Math.floor((w * COMPACTION_CEILING) / (w + COMPACTION_CEILING))
  const raw = Math.min(ratio, headroom, harmonic)
  if (raw <= 0) return 0
  if (raw >= 300_000) return Math.floor(raw / 5_000) * 5_000
  if (raw >= 1_000) return Math.floor(raw / 1_000) * 1_000
  return raw
}

/**
 * Validates a custom compaction threshold input against an optional known model window.
 * Ignored when auto is enabled.
 */
export const compactionThresholdProblem = (
  auto: boolean,
  raw: string,
  windowTokens?: number | null
): string => {
  if (auto) return ''
  const parsed = parseWindow(raw)
  if (parsed === undefined) return '请输入压缩阈值，或点击使用自动值'
  if (parsed === null || parsed <= 0) return '格式：160000、160K 或 450K'
  if (windowTokens && windowTokens > 0 && parsed > windowTokens) {
    return `不能超过模型上下文窗口（${tokensLabel(windowTokens)}）`
  }
  return ''
}

/** Why a model ID cannot be created; '' when it can. */
export const modelIdProblem = (id: string, catalog: Pick<CatalogModel, 'id'>[]) => {
  if (!id) return '请填写模型 ID'
  if (/\s/.test(id)) return '模型 ID 不能包含空格'
  return catalog.some((m) => m.id === id) ? '该模型 ID 已存在' : ''
}
