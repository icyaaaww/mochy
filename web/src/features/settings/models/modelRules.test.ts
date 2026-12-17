import { describe, expect, it } from 'vitest'
import { renamedInPriority } from '@/features/provider/bindings'
import type { CatalogModel, ChannelEntry, OfficialChannel, Provider } from '@/features/provider'
import type { UserMachine } from '@/features/machines'
import {
  autoCompactionThreshold,
  channelIdOption,
  channelIdOptions,
  compactionThresholdProblem,
  firstUsableModel,
  freeIds,
  fullCompactionThreshold,
  modelIdProblem,
  parseWindow,
  priorityOf,
  routesFor,
  sendProblem,
  sendableRoutes,
  suggestedId,
  sweetCompactionThreshold,
  tokensInputValue,
  tokensLabel,
  viaLabel,
  type ModelWorld,
} from './modelRules'

const provider = (over: Partial<Provider> & Pick<Provider, 'id'>): Provider => ({
  name: over.id.toUpperCase(),
  enabled: true,
  executionMode: 'server',
  machineId: '',
  inlineImages: false,
  baseUrl: 'https://x.com',
  hasApiKey: true,
  supportedFormats: ['openai'],
  endpoints: {},
  bindings: [],
  position: 0,
  createdAt: '',
  updatedAt: '',
  ...over,
})
const official = (over: Partial<OfficialChannel> = {}): OfficialChannel => ({
  id: 'managed:official',
  name: '官方渠道',
  label: '官方',
  models: [],
  balance: 5,
  position: null,
  ...over,
})
const model = (id: string, over: Partial<CatalogModel> = {}): CatalogModel => ({
  id,
  name: id,
  description: '',
  providerPriorityEnabled: false,
  thinkingLevels: null,
  officialThinkingLevels: null,
  position: 0,
  createdAt: '',
  updatedAt: '',
  ...over,
})
const own = (p: Provider): ChannelEntry => ({ id: p.id, provider: p })
const off = (o: OfficialChannel): ChannelEntry => ({ id: o.id, official: o })
const machines = [
  { id: 'mbp', name: 'MacBook', hostname: 'mbp', online: true, supports_model_requests: true },
  { id: 'nas', name: 'NAS', hostname: 'nas', online: false, supports_model_requests: true },
] as unknown as UserMachine[]
const world = (entries: ChannelEntry[], catalog: CatalogModel[]): ModelWorld => ({
  entries,
  catalog,
  machines,
  machinesLoaded: true,
})
const b = (modelId: string, overrideApiId?: string, format = 'openai') => ({
  modelId,
  overrideApiId,
  supportedFormats: [format],
})

describe('routesFor: the channels a request tries, in order', () => {
  const a = provider({ id: 'a', bindings: [b('m'), b('other')] })
  const c = provider({ id: 'c', bindings: [b('m', 'm-on-c', 'anthropic'), b('m', 'm-2')] })
  const o = official({ models: ['m'] })

  it('follows the channel list, each of the model’s IDs on a channel a route of its own', () => {
    const routes = routesFor(world([own(a), off(o), own(c)], [model('m')]), 'm')
    expect(routes.map((r) => [r.channelId, r.apiModelId, r.format])).toEqual([
      ['a', 'm', 'openai'],
      ['managed:official', 'm', undefined],
      ['c', 'm-on-c', 'anthropic'],
      ['c', 'm-2', 'openai'],
    ])
    expect(routes[1]!.official).toBe(true)
  })

  it('leaves out a disabled channel and an ID linked to another model', () => {
    const disabled = provider({ id: 'd', enabled: false, bindings: [b('m')] })
    const routes = routesFor(world([own(disabled), own(a)], [model('m')]), 'm')
    expect(routes.map((r) => r.channelId)).toEqual(['a'])
    expect(routesFor(world([own(a)], [model('x')]), 'x')).toEqual([])
  })

  it('takes the model’s own order once it has one; channels it does not name go after', () => {
    const m = model('m', {
      providerPriorityEnabled: true,
      providerPriority: [
        { providerId: 'c', apiModelId: 'm-2' },
        { providerId: 'managed:official', apiModelId: 'm' },
      ],
    })
    const routes = routesFor(world([own(a), off(o), own(c)], [m]), 'm')
    expect(routes.map((r) => `${r.channelId}/${r.apiModelId}`)).toEqual([
      'c/m-2',
      'managed:official/m',
      'a/m',
      'c/m-on-c',
    ])
  })

  it('an own order switched off, or empty, follows the channel list', () => {
    const order = [{ providerId: 'c', apiModelId: 'm-2' }]
    for (const m of [
      model('m', { providerPriorityEnabled: false, providerPriority: order }),
      model('m', { providerPriorityEnabled: true, providerPriority: [] }),
    ])
      expect(routesFor(world([own(a), own(c)], [m]), 'm')[0]!.channelId).toBe('a')
  })

  it('marks a channel that cannot send now, and keeps it listed', () => {
    const nas = provider({
      id: 'n',
      executionMode: 'machine',
      machineId: 'nas',
      bindings: [b('m')],
    })
    const gone = provider({
      id: 'g',
      executionMode: 'machine',
      machineId: 'old',
      bindings: [b('m')],
    })
    const broke = official({ models: ['m'], balance: 0 })
    const routes = routesFor(world([own(nas), own(gone), off(broke), own(a)], [model('m')]), 'm')
    expect(routes.map((r) => r.blocked)).toEqual([
      'NAS 离线',
      '绑定的电脑已移除',
      '渠道余额已用尽',
      '',
    ])
  })

  it('says nothing of a computer before the computers have loaded', () => {
    const nas = provider({
      id: 'n',
      executionMode: 'machine',
      machineId: 'nas',
      bindings: [b('m')],
    })
    const w = { ...world([own(nas)], [model('m')]), machinesLoaded: false }
    expect(routesFor(w, 'm')[0]!.blocked).toBe('')
  })
})

describe('sendable routes and what keeps a model from being sent', () => {
  const nas = provider({ id: 'n', name: '家用 NAS', executionMode: 'machine', machineId: 'nas' })
  const live = provider({ id: 'a', name: 'AiHubMix', bindings: [b('m')] })

  it('a configured but blocked channel is not sendable', () => {
    const w = world([own({ ...nas, bindings: [b('m')] }), own(live)], [model('m')])
    expect(routesFor(w, 'm')).toHaveLength(2)
    expect(sendableRoutes(w, 'm').map((r) => r.channelName)).toEqual(['AiHubMix'])
    expect(sendProblem(w, 'm')).toBe('')
  })

  it('names the one channel when it is the only one and cannot send', () => {
    const w = world([own({ ...nas, bindings: [b('m'), b('m', 'm2')] })], [model('m')])
    expect(sendProblem(w, 'm')).toBe('「家用 NAS」不可用')
  })

  it('counts the channels when none of several can send', () => {
    const broke = official({ models: ['m'], balance: 0 })
    const w = world([own({ ...nas, bindings: [b('m')] }), off(broke)], [model('m')])
    expect(sendProblem(w, 'm')).toBe('2 个渠道均不可用')
  })

  it('a model with no channel, and a model no longer in the list', () => {
    const w = world([own(live)], [model('m'), model('lonely')])
    expect(sendProblem(w, 'lonely')).toBe('无可用渠道')
    expect(sendProblem(w, 'deleted')).toBe('模型已删除，请重新选择')
  })

  it('a new agent starts on the first model that can be sent, else the first, else none', () => {
    const w = world([own(live)], [model('lonely'), model('m')])
    expect(firstUsableModel(w)).toBe('m')
    expect(firstUsableModel(world([], [model('lonely')]))).toBe('lonely')
    expect(firstUsableModel(world([], []))).toBe('')
  })

  it('says the channels by name, at most three', () => {
    const r = (channelName: string) => ({
      channelId: channelName,
      channelName,
      official: false,
      apiModelId: 'm',
      blocked: '',
    })
    expect(viaLabel([r('A'), r('A'), r('B')])).toBe('A · B')
    expect(viaLabel(['A', 'B', 'C', 'D'].map(r))).toBe('A · B · C 等 4 个')
  })
})

describe('the model’s own channel order', () => {
  it('saves the routes as they stand', () => {
    const routes = routesFor(
      world([own(provider({ id: 'a', bindings: [b('m', 'x')] }))], [model('m')]),
      'm'
    )
    expect(priorityOf(routes)).toEqual([{ providerId: 'a', apiModelId: 'x' }])
  })

  it('a renamed ID keeps the place the model gave it', () => {
    const order = [
      { providerId: 'a', apiModelId: 'old' },
      { providerId: 'b', apiModelId: 'old' },
    ]
    expect(renamedInPriority(order, 'a', 'old', 'new')).toEqual([
      { providerId: 'a', apiModelId: 'new' },
      { providerId: 'b', apiModelId: 'old' },
    ])
    // Nothing names it: nothing to write.
    expect(renamedInPriority(order, 'c', 'old', 'new')).toBeUndefined()
    expect(renamedInPriority(undefined, 'a', 'old', 'new')).toBeUndefined()
  })
})

describe('a new model’s IDs on its channels', () => {
  const p = provider({
    id: 'p',
    name: 'Relay',
    bindings: [b('claude-opus-5-5'), b('', 'claude-haiku-5-5-20261001')],
  })
  const target = { id: 'claude-haiku-5-5', name: 'Claude Haiku 5.5' }

  it('offers the IDs no model holds: listed ones and unlinked ones, linked ones left out', () => {
    expect(freeIds(p, ['claude-opus-5-5', 'gpt-5.5'])).toEqual([
      'gpt-5.5',
      'claude-haiku-5-5-20261001',
    ])
  })

  it('takes the sure match, else the model’s own ID', () => {
    const free = freeIds(p, ['claude-haiku-5-5-mini'])
    expect(suggestedId(free, target)).toBe('claude-haiku-5-5-20261001')
    expect(suggestedId(['claude-haiku-5-5-mini'], target)).toBe('claude-haiku-5-5')
    expect(suggestedId(['claude-haiku-5-5', 'x'], target)).toBe('claude-haiku-5-5')
  })

  it('says which model holds an ID; an unlinked one is held by none', () => {
    expect(channelIdOption(p, 'claude-opus-5-5').heldBy).toBe('claude-opus-5-5')
    expect(channelIdOption(p, 'claude-haiku-5-5-20261001').heldBy).toBe('')
    expect(channelIdOption(p, 'gpt-5.5')).toEqual({ id: 'gpt-5.5', heldBy: '' })
  })

  it('offers the listed IDs, those held and the current choice, closest first', () => {
    const listed = ['gpt-5.5', 'claude-haiku-5-5-mini', 'claude-opus-5-5', 'claude-haiku-4']
    expect(channelIdOptions(p, listed, target, 'claude-haiku-5-5')).toEqual([
      // All four of the model's words first, in the order gathered: listed, held, current.
      { id: 'claude-haiku-5-5-mini', heldBy: '' },
      { id: 'claude-haiku-5-5-20261001', heldBy: '' },
      { id: 'claude-haiku-5-5', heldBy: '' },
      { id: 'claude-haiku-4', heldBy: '' },
      // Held by another model: offered, but marked.
      { id: 'claude-opus-5-5', heldBy: 'claude-opus-5-5' },
      // Nothing in common: last, in the order listed.
      { id: 'gpt-5.5', heldBy: '' },
    ])
  })

  it('lists an ID once, and no current choice when there is none', () => {
    const ids = channelIdOptions(p, ['claude-opus-5-5', 'claude-opus-5-5'], target, '').map(
      (o) => o.id
    )
    expect(ids).toEqual(['claude-haiku-5-5-20261001', 'claude-opus-5-5'])
  })
})

describe('the model’s fields', () => {
  it.each([
    ['', undefined],
    ['128000', 128000],
    ['128k', 128000],
    ['128 K', 128000],
    ['1M', 1_000_000],
    ['1.5m', 1_500_000],
    ['1,000,000', 1_000_000],
    ['abc', null],
    ['0', null],
  ])('reads the window %j as %j', (text, tokens) => expect(parseWindow(text)).toBe(tokens))

  it('writes a window short', () => {
    expect(tokensLabel(undefined)).toBe('')
    expect(tokensLabel(128_000)).toBe('128K')
    expect(tokensLabel(1_000_000)).toBe('1M')
    expect(tokensLabel(1_048_576)).toBe('1M')
    expect(tokensLabel(1_050_000)).toBe('1.05M')
    expect(tokensLabel(1_500_000)).toBe('1.5M')
  })

  it('formats editable token inputs losslessly', () => {
    expect(tokensInputValue(undefined)).toBe('')
    expect(tokensInputValue(128_000)).toBe('128K')
    expect(tokensInputValue(1_000_000)).toBe('1M')
    expect(tokensInputValue(1_500_000)).toBe('1.5M')
    expect(tokensInputValue(1_048_576)).toBe('1048576')
    expect(tokensInputValue(123_456)).toBe('123456')
    expect(tokensInputValue(1_050_000)).toBe('1050K')
  })

  it('says why a model ID cannot be created', () => {
    const catalog = [model('taken')]
    expect(modelIdProblem('', catalog)).toBe('请填写模型 ID')
    expect(modelIdProblem('a b', catalog)).toBe('模型 ID 不能包含空格')
    expect(modelIdProblem('taken', catalog)).toBe('该模型 ID 已存在')
    expect(modelIdProblem('fresh', catalog)).toBe('')
  })

  it.each([
    [undefined, undefined, 0],
    [0, 0, 0],
    [32_000, undefined, 22_000],
    [64_000, undefined, 46_000],
    [128_000, undefined, 102_000],
    [200_000, undefined, 160_000],
    [256_000, undefined, 195_000],
    [500_000, undefined, 310_000],
    [1_000_000, undefined, 450_000],
    [2_000_000, undefined, 580_000],
    [32_000, 4_000, 26_000],
    [32_000, 500_000, 22_000],
  ])('computes auto compaction threshold for (%j, %j) -> %j', (win, maxOut, want) => {
    expect(autoCompactionThreshold(win, maxOut)).toBe(want)
  })

  it.each([
    [undefined, undefined, 0],
    [0, 0, 0],
    [128_000, undefined, 102_000],
    [128_000, 8_192, 108_000],
    [256_000, undefined, 217_000],
    [1_000_000, undefined, 850_000],
    [1_050_000, undefined, 890_000],
  ])('computes full compaction threshold for (%j, %j) -> %j', (win, maxOut, want) => {
    expect(fullCompactionThreshold(win, maxOut)).toBe(want)
  })

  it('computes sweet compaction threshold from preset when window matches, else falls back to auto', () => {
    expect(sweetCompactionThreshold(undefined, undefined, 1_050_000, 272_000)).toBe(0)
    expect(sweetCompactionThreshold(1_050_000, undefined, 1_050_000, 272_000)).toBe(272_000)
    expect(sweetCompactionThreshold(1_000_000, undefined, 1_000_000, 400_000)).toBe(400_000)
    // Capped at fullCompactionThreshold when preset sweet exceeds headroom.
    expect(sweetCompactionThreshold(128_000, undefined, 128_000, 120_000)).toBe(102_000)
    // Window edited away from preset window falls back to auto formula.
    expect(sweetCompactionThreshold(500_000, undefined, 1_050_000, 272_000)).toBe(310_000)
  })

  it('validates custom compaction threshold against known context window', () => {
    expect(compactionThresholdProblem('sweet', 0, 128_000)).toBe('')
    expect(compactionThresholdProblem('full', 0, 128_000)).toBe('')
    expect(compactionThresholdProblem('custom', 100_000, 128_000)).toBe('')
    expect(compactionThresholdProblem('custom', 200_000, 128_000)).toContain('128K')
    expect(compactionThresholdProblem('custom', 200_000, undefined)).toBe('')
    expect(compactionThresholdProblem('custom', 0, 128_000)).not.toBe('')
  })
})
