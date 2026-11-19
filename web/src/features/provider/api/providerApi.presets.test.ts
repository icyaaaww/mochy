import { beforeEach, describe, expect, it, vi } from 'vitest'

const mockGet = vi.fn()
const mockPost = vi.fn()

vi.mock('@/shared/api/base', () => ({
  chatApiClient: {
    get: (...args: unknown[]) => mockGet(...args),
    post: (...args: unknown[]) => mockPost(...args),
  },
}))

let executor: { clientExecutorId?: string; clientInstanceId?: string } = {}
vi.mock('@/shared/services/clientExecutor', () => ({
  getClientExecutorContext: () => executor,
}))

import { fetchBalance, fetchProviderPresets, fetchProviders, probeChannel } from './providerApi'
import { ChannelReadError, fetchProviderModels } from './fetchProviderModels'
import { remoteModelsError } from '../composables/useRemoteModels'

const apiProvider = (over: Record<string, unknown> = {}) => ({
  id: 'p1',
  name: 'DeepSeek',
  enabled: true,
  base_url: 'https://api.deepseek.com',
  has_api_key: true,
  supported_formats: ['openai'],
  endpoints: {},
  bindings: [],
  position: 0,
  created_at: '',
  updated_at: '',
  ...over,
})

beforeEach(() => {
  mockGet.mockReset()
  mockPost.mockReset()
  executor = {}
})

describe('a channel the server knows', () => {
  it('carries the known channel’s id the server worked out, and none when it is no known one', async () => {
    mockGet.mockResolvedValue({
      data: [apiProvider({ preset_id: 'deepseek' }), apiProvider({ id: 'p2' })],
    })
    const [known, other] = await fetchProviders()
    expect(known!.presetId).toBe('deepseek')
    expect(other).not.toHaveProperty('presetId')
  })
})

describe('fetchProviderPresets', () => {
  it('reads GET /providers/presets into the client’s shape, with what is left out empty', async () => {
    mockGet.mockResolvedValue({
      data: [
        {
          id: 'openrouter',
          name: 'OpenRouter',
          group: 'relay',
          match: ['openrouter.ai'],
          base_url: 'https://openrouter.ai/api/v1',
          formats: ['openrouter'],
          model_list: 'openrouter',
          balance: 'openrouter_key',
          key_prefixes: ['sk-or-v1-'],
          links: {
            api_key: 'https://openrouter.ai/settings/keys',
            docs: 'https://openrouter.ai/docs',
          },
        },
      ],
    })
    const [p] = await fetchProviderPresets()
    expect(mockGet).toHaveBeenCalledWith('/api/v1/providers/presets')
    expect(p).toEqual({
      id: 'openrouter',
      name: 'OpenRouter',
      group: 'relay',
      match: ['openrouter.ai'],
      baseUrl: 'https://openrouter.ai/api/v1',
      formats: ['openrouter'],
      endpoints: {},
      modelList: 'openrouter',
      balance: 'openrouter_key',
      keyPrefixes: ['sk-or-v1-'],
      keyHints: [],
      links: {
        apiKey: 'https://openrouter.ai/settings/keys',
        console: undefined,
        docs: 'https://openrouter.ai/docs',
        models: undefined,
        billing: undefined,
      },
    })
  })
})

describe('probeChannel', () => {
  const answer = (data: Record<string, unknown>) => mockPost.mockResolvedValue({ data })

  it('reads a saved channel by its id, with its stored key unless one is typed', async () => {
    answer({ auth: 'ok', models: [] })
    await probeChannel({ providerId: 'p1' })
    expect(mockPost).toHaveBeenLastCalledWith(
      '/api/v1/providers/probe',
      { provider_id: 'p1', api_key: undefined },
      { signal: undefined }
    )
    await probeChannel({ providerId: 'p1', apiKey: 'sk-new' })
    expect(mockPost.mock.lastCall![1]).toEqual({ provider_id: 'p1', api_key: 'sk-new' })
  })

  it('sends a draft’s key in the body, and its computer only when it sends from one', async () => {
    answer({ auth: 'ok', models: [] })
    const draft = {
      baseUrl: 'https://api.deepseek.com',
      formats: ['openai'],
      endpoints: {},
      apiKey: 'sk-x',
      executionMode: 'server' as const,
      machineId: 'mbp',
    }
    await probeChannel(draft)
    expect(mockPost.mock.lastCall![1]).toEqual({
      base_url: 'https://api.deepseek.com',
      formats: ['openai'],
      endpoints: {},
      api_key: 'sk-x',
      execution_mode: 'server',
    })
    await probeChannel({ ...draft, apiKey: '', executionMode: 'machine' })
    expect(mockPost.mock.lastCall![1]).toMatchObject({ api_key: undefined, machine_id: 'mbp' })
  })

  it('maps the read: its models with what they say, its errors, its balance', async () => {
    answer({
      auth: 'ok',
      models: [
        {
          id: 'm',
          name: 'M',
          context_window: 200000,
          max_output: 8192,
          price_in: 3,
          price_out: 15,
          price_currency: 'USD',
          free: false,
        },
      ],
      models_error: undefined,
      balance: {
        kind: 'key_remaining',
        amount: '7.60',
        currency: 'USD',
        limit: 10,
        used_month: 2.4,
        free_requests_left: 37,
      },
    })
    const r = await probeChannel({ providerId: 'p1' })
    expect(r.models[0]).toEqual({
      id: 'm',
      name: 'M',
      contextWindow: 200000,
      maxOutput: 8192,
      priceIn: 3,
      priceOut: 15,
      priceCurrency: 'USD',
      free: false,
    })
    expect(r.balance).toEqual({
      kind: 'key_remaining',
      amount: '7.60',
      currency: 'USD',
      limit: 10,
      usedMonth: 2.4,
      freeRequestsLeft: 37,
      low: undefined,
    })
  })

  it('reads a missing model list as an empty one', async () => {
    answer({ auth: 'invalid', error: { kind: 'auth', status: 401 } })
    const r = await probeChannel({ providerId: 'p1' })
    expect(r.models).toEqual([])
    expect(r.error).toEqual({ kind: 'auth', status: 401 })
  })
})

describe('fetchBalance', () => {
  it('reads GET /providers/{id}/balance, the id escaped, its amount kept as the text it is', async () => {
    mockGet.mockResolvedValue({
      data: { kind: 'account', amount: '79.37', currency: 'CNY', low: false },
    })
    expect(await fetchBalance('a/b')).toEqual({
      kind: 'account',
      amount: '79.37',
      currency: 'CNY',
      limit: undefined,
      usedMonth: undefined,
      freeRequestsLeft: undefined,
      low: false,
    })
    expect(mockGet).toHaveBeenCalledWith(`/api/v1/providers/${encodeURIComponent('a/b')}/balance`, {
      params: {},
    })
  })
})

describe('a channel sent from this tab', () => {
  it('names this tab to the server in a probe and a balance read', async () => {
    executor = { clientExecutorId: 'ex1', clientInstanceId: 'tab1' }
    mockPost.mockResolvedValue({ data: { auth: 'ok', models: [] } })
    await probeChannel({ providerId: 'p1' })
    expect(mockPost.mock.lastCall![1]).toMatchObject({
      client_executor_id: 'ex1',
      client_instance_id: 'tab1',
    })
    mockGet.mockResolvedValue({ data: { kind: 'account', amount: '1.00', currency: 'CNY' } })
    await fetchBalance('p1')
    expect(mockGet.mock.lastCall![1]).toEqual({
      params: { client_executor_id: 'ex1', client_instance_id: 'tab1' },
    })
  })

  it('sends an instance alone before this tab has registered as an executor', async () => {
    executor = { clientInstanceId: 'tab1' }
    mockPost.mockResolvedValue({ data: { auth: 'ok', models: [] } })
    await probeChannel({ providerId: 'p1' })
    expect(mockPost.mock.lastCall![1]).toEqual({
      provider_id: 'p1',
      api_key: undefined,
      client_instance_id: 'tab1',
    })
  })
})

describe('fetchProviderModels: a channel’s list, read by the server', () => {
  it('lists the models by ID', async () => {
    mockPost.mockResolvedValue({ data: { auth: 'ok', models: [{ id: 'b' }, { id: 'a' }] } })
    expect((await fetchProviderModels({ providerId: 'p1' })).map((m) => m.id)).toEqual(['a', 'b'])
  })

  it('a read that failed to list says why; a public list with a rejected key still lists', async () => {
    mockPost.mockResolvedValue({
      data: { auth: 'unknown', models: [], models_error: { kind: 'network' } },
    })
    await expect(fetchProviderModels({ providerId: 'p1' })).rejects.toBeInstanceOf(ChannelReadError)

    mockPost.mockResolvedValue({
      data: { auth: 'invalid', error: { kind: 'auth', status: 401 }, models: [] },
    })
    await expect(fetchProviderModels({ providerId: 'p1' })).rejects.toMatchObject({
      probe: { kind: 'auth', status: 401 },
    })

    mockPost.mockResolvedValue({
      data: { auth: 'invalid', error: { kind: 'auth', status: 401 }, models: [{ id: 'x' }] },
    })
    expect(await fetchProviderModels({ providerId: 'p1' })).toHaveLength(1)
  })

  it('an empty list with nothing wrong is an empty list', async () => {
    mockPost.mockResolvedValue({ data: { auth: 'unknown', models: [] } })
    expect(await fetchProviderModels({ providerId: 'p1' })).toEqual([])
  })
})

describe('remoteModelsError: what a failed read says', () => {
  it('by what the channel did', () => {
    const say = (kind: 'auth' | 'network' | 'region' | 'quota' | 'http', status?: number) =>
      remoteModelsError(new ChannelReadError({ kind, status }))
    expect(say('auth', 401)).toBe('渠道拒绝了 Key，请检查或更换 Key')
    expect(say('network')).toBe('连不上渠道的服务器')
    expect(say('region', 403)).toBe('渠道不接受来自服务器所在地区的请求')
    expect(say('quota', 402)).toBe('Key 有效，但余额不足')
    expect(say('http', 502)).toBe('渠道返回了错误（HTTP 502）')
    expect(say('http')).toBe('渠道返回了错误')
  })

  it('a request to the server that failed is the network’s, not the key’s', () => {
    expect(remoteModelsError(new Error('Network Error'))).not.toContain('Key')
  })
})
