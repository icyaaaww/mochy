import { describe, expect, it } from 'vitest'
import type { Provider } from '@/features/provider'
import { bindingRef } from '@/features/provider/bindings'
import type { UserMachine } from '@/features/machines'
import {
  channelBlocked,
  channelName,
  draftOf,
  draftProblem,
  endpointCheck,
  executionLabel,
  formatLabel,
  hasModel,
  hostName,
  keptEndpoints,
  keptRoutingPolicy,
  matchCatalogModel,
  requestUrls,
  unreadReason,
  urlHost,
  type ChannelDraft,
} from './channelRules'

const draft = (over: Partial<ChannelDraft> = {}): ChannelDraft => ({
  name: '',
  baseUrl: 'https://api.example.com/v1',
  apiKey: '',
  formats: ['openai'],
  endpoints: {},
  executionMode: 'server',
  machineId: '',
  routingPolicy: {},
  ...over,
})
const machine = (over: Partial<UserMachine>): UserMachine =>
  ({ id: 'm1', name: 'MacBook', hostname: 'mbp.local', online: true, ...over }) as UserMachine

describe('formats', () => {
  it('names the known formats and shows an unknown one as sent', () => {
    expect(formatLabel('openai')).toBe('OpenAI 兼容')
    expect(formatLabel('google')).toBe('Gemini')
    expect(formatLabel('future-api')).toBe('future-api')
  })
})

describe('matching an ID to a model', () => {
  it('matches an ID against the user’s own model list first, then the built-in one', () => {
    const catalog = [{ id: 'grok-5', name: 'Grok 5' }]
    const presets = [
      { id: 'claude-haiku-5-5', name: 'Claude Haiku 5.5' },
      { id: 'grok-5', name: 'Grok 5 (built-in)' },
    ]
    expect(matchCatalogModel('x-ai/grok-5', catalog, presets)).toBe(catalog[0])
    expect(matchCatalogModel('claude-haiku-5-5-20261001', catalog, presets)?.id).toBe(
      'claude-haiku-5-5'
    )
    // Without the built-in catalog (an older server) only the user's list is matched.
    expect(matchCatalogModel('claude-haiku-5-5', catalog)).toBeUndefined()
    // One more word may be another model: not linked from either list.
    expect(matchCatalogModel('claude-haiku-5-5-mini', catalog, presets)).toBeUndefined()
  })

  it('offers a built-in model only while the user’s list does not hold it', () => {
    // Two of the user's tie on the same words; the built-in copy of one of them is no way out.
    const catalog = [
      { id: 'gpt-5.5', name: 'A' },
      { id: 'gpt-5-5', name: 'B' },
    ]
    expect(matchCatalogModel('openai/gpt_5_5', catalog, [{ id: 'gpt-5.5', name: 'P' }])).toBe(
      undefined
    )
    expect(matchCatalogModel('gpt-5.5', catalog, [{ id: 'gpt-5.5', name: 'P' }])).toBe(catalog[0])
  })
})

describe('request addresses', () => {
  it('appends the format’s path to the channel’s Base URL', () => {
    expect(requestUrls('https://x.com/v1/', 'openai', undefined, 'm')).toEqual([
      { label: '', url: 'https://x.com/v1/chat/completions' },
    ])
    expect(requestUrls('https://x.com', 'anthropic', undefined, 'm')[0]!.url).toBe(
      'https://x.com/v1/messages'
    )
  })

  it('gives Gemini its plain and streaming addresses, the model in the path', () => {
    expect(requestUrls('https://x.com', 'google', undefined, 'gemini-3-pro')).toEqual([
      { label: '普通', url: 'https://x.com/v1beta/models/gemini-3-pro:generateContent' },
      {
        label: '流式',
        url: 'https://x.com/v1beta/models/gemini-3-pro:streamGenerateContent?alt=sse',
      },
    ])
  })

  it('previews a Gemini full endpoint as the server sends it: the SDK’s alt=sse is kept', () => {
    const at = (url: string) =>
      requestUrls('https://x.com', 'google', { mode: 'full', url }, 'gemini-3-pro').map(
        (r) => r.url
      )
    expect(at('https://r.com/v1beta/models/{model}:{method}')).toEqual([
      'https://r.com/v1beta/models/gemini-3-pro:generateContent',
      'https://r.com/v1beta/models/gemini-3-pro:streamGenerateContent?alt=sse',
    ])
    // A template with a query of its own keeps it on both; streaming adds alt=sse, the
    // query written anew in key order.
    expect(at('https://r.com/m/{model}:{method}?key=abc')).toEqual([
      'https://r.com/m/gemini-3-pro:generateContent?key=abc',
      'https://r.com/m/gemini-3-pro:streamGenerateContent?alt=sse&key=abc',
    ])
    // A parameter the template sets itself wins over the SDK's.
    expect(at('https://r.com/m/{model}:{method}?alt=json')[1]).toBe(
      'https://r.com/m/gemini-3-pro:streamGenerateContent?alt=json'
    )
  })

  it('fills {model} in any format’s full endpoint', () => {
    const full = { mode: 'full' as const, url: 'https://r.com/{model}/chat' }
    expect(requestUrls('https://x.com', 'openai', full, 'gpt-5.5')[0]!.url).toBe(
      'https://r.com/gpt-5.5/chat'
    )
  })

  it('says the server’s placeholder rules where the field is', () => {
    expect(
      endpointCheck('https://x.com', 'openai', { mode: 'full', url: 'https://r.com/{method}' })
        .error
    ).toBe('{method} 仅用于 Gemini 格式')
    expect(
      endpointCheck('https://x.com', 'google', { mode: 'base', url: 'https://r.com/{model}' }).error
    ).toMatch('Base URL 不能包含')
    expect(
      endpointCheck('https://x.com', 'openai', { mode: 'full', url: 'https://r.com/{model}/chat' })
    ).toEqual({})
  })

  it('uses a format’s own Base URL or its full endpoint as given', () => {
    const base = { mode: 'base' as const, url: 'https://relay.com/gemini' }
    expect(requestUrls('https://x.com/v1', 'google', base, 'g')[0]!.url).toBe(
      'https://relay.com/gemini/v1beta/models/g:generateContent'
    )
    const full = { mode: 'full' as const, url: 'https://relay.com/chat' }
    expect(requestUrls('https://x.com/v1', 'openai', full, 'm')[0]!.url).toBe(
      'https://relay.com/chat'
    )
  })

  it('blocks an empty or invalid address, and a Gemini endpoint without its placeholders', () => {
    expect(endpointCheck('https://x.com', 'openai', { mode: 'full', url: '' }).error).toBeTruthy()
    expect(endpointCheck('https://x.com', 'openai', { mode: 'base', url: 'nope' }).error).toBe(
      '地址格式无效'
    )
    expect(
      endpointCheck('https://x.com', 'google', { mode: 'full', url: 'https://r.com/gemini' }).error
    ).toMatch('{model}')
  })

  it('asks about a Base URL that looks like a whole endpoint, or repeats its version', () => {
    expect(endpointCheck('https://x.com/v1/chat/completions', 'openai', undefined).warning).toMatch(
      '完整端点'
    )
    expect(endpointCheck('https://x.com/v1', 'anthropic', undefined).warning).toMatch('/v1')
    expect(endpointCheck('https://x.com/v1', 'openai', undefined)).toEqual({})
  })

  it('drops the address of a format no longer offered', () => {
    const ep = { mode: 'base' as const, url: 'https://r.com' }
    expect(keptEndpoints(['openai'], { openai: ep, google: ep })).toEqual({ openai: ep })
  })
})

describe('the channel form', () => {
  it('starts from the channel, the Key empty', () => {
    const p = {
      name: 'P',
      baseUrl: 'https://x.com',
      supportedFormats: ['openai'],
      executionMode: 'machine',
      machineId: 'm1',
      hasApiKey: true,
      endpoints: {},
    } as unknown as Provider
    expect(draftOf(p)).toEqual({
      name: 'P',
      baseUrl: 'https://x.com',
      apiKey: '',
      formats: ['openai'],
      endpoints: {},
      executionMode: 'machine',
      machineId: 'm1',
      routingPolicy: {},
    })
  })

  it('deep-copies per-channel routing policy overrides into the draft', () => {
    const p = {
      name: 'P',
      baseUrl: 'https://x.com',
      supportedFormats: ['openai'],
      executionMode: 'server',
      machineId: '',
      hasApiKey: true,
      endpoints: {},
      routingPolicy: { stickyTtlSec: 1800, slowTtftAuto: true },
    } as unknown as Provider
    const d = draftOf(p)
    expect(d.routingPolicy).toEqual({ stickyTtlSec: 1800, slowTtftAuto: true })
    d.routingPolicy.stickyTtlSec = 600
    expect(p.routingPolicy?.stickyTtlSec).toBe(1800)
  })

  it('names a channel left unnamed after its host', () => {
    expect(channelName(draft({ baseUrl: 'https://api.deepseek.com' }))).toBe('deepseek.com')
    expect(channelName(draft({ name: '  Mine ' }))).toBe('Mine')
    expect(channelName(draft({ baseUrl: '' }), 'Old')).toBe('Old')
  })

  it('says what keeps the form from being saved', () => {
    expect(draftProblem(draft())).toBe('')
    expect(draftProblem(draft({ baseUrl: '' }))).toBe('填写 Base URL 或名称')
    expect(draftProblem(draft({ baseUrl: '', name: 'Local' }))).toBe('')
    expect(draftProblem(draft({ baseUrl: 'not a url' }))).toBe('Base URL 格式无效')
    expect(draftProblem(draft({ formats: [] }))).toBe('请至少选择一种接口格式')
    expect(draftProblem(draft({ executionMode: 'machine' }))).toBe('请选择发送请求的电脑')
  })

  it('checks the address of each chosen format', () => {
    const d = draft({ endpoints: { openai: { mode: 'full', url: '' } } })
    expect(draftProblem(d)).toMatch('OpenAI 兼容 的请求地址')
    expect(draftProblem({ ...d, formats: ['anthropic'] })).toBe('')
  })

  it('validates per-channel routing policy overrides and raw custom drafts', () => {
    expect(draftProblem(draft({ routingPolicy: { stickyTtlSec: 10 } }))).toMatch('缓存粘性窗口')
    expect(draftProblem(draft({ routingPolicy: { slowTtftSec: 3 } }))).toMatch('慢首字响应阈值')
    expect(draftProblem(draft({ routingPolicy: { firstFrameTimeoutSec: 5 } }))).toMatch(
      '首字超时红线'
    )
    expect(
      draftProblem(draft({ routingPolicy: { slowTtftSec: 60, firstFrameTimeoutSec: 60 } }))
    ).toBe('首字超时红线须大于慢首字响应阈值')
    expect(
      draftProblem(draft({ routingPolicy: { slowTtftSec: 30, firstFrameTimeoutSec: 120 } }))
    ).toBe('')

    // Raw unparsed/out-of-range custom drafts stay in ChannelDraft (JSON-serializable across step switches)
    // and keep draftProblem blocking submission until fixed.
    const invalidMinuteDraft = draft({
      routingPolicy: { stickyTtlSec: { raw: '9999', unit: 'min' } },
    })
    const serialized = JSON.parse(JSON.stringify(invalidMinuteDraft)) as ChannelDraft
    expect(serialized.routingPolicy.stickyTtlSec).toEqual({ raw: '9999', unit: 'min' })
    expect(draftProblem(serialized)).toMatch('缓存粘性窗口')
    expect(draftProblem(draft({ routingPolicy: { stickyTtlSec: { raw: '', unit: 'sec' } } }))).toBe(
      '请输入有效的整数时长'
    )
    expect(draftProblem(draft({ routingPolicy: { slowTtftSec: { raw: '12.5' } } }))).toBe(
      '请输入有效的整数秒数'
    )
    expect(draftProblem(draft({ routingPolicy: { firstFrameTimeoutSec: { raw: '5' } } }))).toMatch(
      '首字超时红线'
    )
  })

  it('extracts valid routing overrides from a channel draft via keptRoutingPolicy', () => {
    expect(
      keptRoutingPolicy({
        stickyTtlSec: 1800,
        slowTtftSec: 0,
        slowTtftAuto: false,
        firstFrameTimeoutSec: 120,
      })
    ).toEqual({
      stickyTtlSec: 1800,
      slowTtftSec: 0,
      slowTtftAuto: false,
      firstFrameTimeoutSec: 120,
    })
    expect(
      keptRoutingPolicy({
        stickyTtlSec: { raw: '9999', unit: 'min' },
        slowTtftSec: 30,
      })
    ).toEqual({ slowTtftSec: 30 })
  })
})

describe('whether a channel can send now', () => {
  const on = (machineId: string) => ({ executionMode: 'machine' as const, machineId })

  it('only a channel sending from a computer can be stopped by it', () => {
    expect(channelBlocked({ executionMode: 'server', machineId: '' }, [], true)).toBe('')
    expect(channelBlocked({ executionMode: 'client', machineId: '' }, [], true)).toBe('')
  })

  it('says nothing before the computers have loaded', () => {
    expect(channelBlocked(on('m1'), [], false)).toBe('')
  })

  it('names a removed, offline or outdated computer', () => {
    expect(channelBlocked(on('gone'), [machine({})], true)).toBe('绑定的电脑已移除')
    expect(channelBlocked(on('m1'), [machine({ online: false })], true)).toBe('MacBook 离线')
    expect(channelBlocked(on('m1'), [machine({ supports_model_requests: false })], true)).toBe(
      'MacBook 需升级客户端'
    )
    expect(channelBlocked(on('m1'), [machine({ supports_model_requests: true })], true)).toBe('')
  })

  it('names where a channel sends from', () => {
    expect(executionLabel({ executionMode: 'server', machineId: '' }, [])).toBe('服务端')
    expect(executionLabel(on('m1'), [machine({ name: '' })])).toBe('mbp.local')
    expect(executionLabel(on('gone'), [])).toBe('我的电脑')
  })
})

describe('unreadReason', () => {
  it('says why a channel’s list cannot be read, and whether to try again', () => {
    expect(unreadReason('', null)).toEqual({
      title: '填写 Base URL 后可读取此渠道的模型',
      detail: '',
      retry: false,
    })
    expect(unreadReason('not a url', null)?.title).toBe(
      'Base URL 格式无效，修正后可读取此渠道的模型'
    )
    expect(unreadReason('https://relay.example.com/v1', 'API Key 无效或已过期')).toEqual({
      title: '未能读取此渠道的模型列表',
      detail: 'API Key 无效或已过期',
      retry: true,
    })
  })

  it('is nothing for a readable channel', () => {
    expect(unreadReason('https://relay.example.com/v1', null)).toBeNull()
  })
})

describe('urlHost', () => {
  it('the whole host, in lower case, whatever the path, port or spaces around it', () => {
    expect(urlHost('https://api.deepseek.com/v1')).toBe('api.deepseek.com')
    expect(urlHost('  https://API.DeepSeek.com/v1/  ')).toBe('api.deepseek.com')
    expect(urlHost('https://www.example.com')).toBe('www.example.com')
    expect(urlHost('http://127.0.0.1:11434/v1')).toBe('127.0.0.1')
  })

  it('is empty for what is not a URL yet', () => {
    expect(urlHost('')).toBe('')
    expect(urlHost('deepseek')).toBe('')
    expect(urlHost('api.deepseek.com/v1')).toBe('')
    expect(urlHost('https://')).toBe('')
  })
})

describe('hostName', () => {
  it('drops api. and www., and is empty for what is not a URL', () => {
    expect(hostName('https://api.deepseek.com/v1')).toBe('deepseek.com')
    expect(hostName('https://www.example.com')).toBe('example.com')
    expect(hostName('https://eu.api.deepseek.com')).toBe('eu.api.deepseek.com')
    expect(hostName('http://127.0.0.1:11434')).toBe('127.0.0.1')
    expect(hostName('deepseek')).toBe('')
  })
})

describe('hasModel', () => {
  const channel = {
    bindings: [
      bindingRef('gpt-5.5', 'gpt-5.5'),
      bindingRef('x-ai/grok-5', 'grok-5'),
      bindingRef('qwen3.5-max', ''),
    ],
  }
  it('holds a model under its own ID or linked under another', () => {
    expect(hasModel(channel, 'gpt-5.5')).toBe(true)
    expect(hasModel(channel, 'grok-5')).toBe(true)
  })
  it('does not count an unlinked ID that is the model ID', () => {
    expect(hasModel(channel, 'qwen3.5-max')).toBe(false)
  })
  it('does not hold a model it has no binding for', () => {
    expect(hasModel(channel, 'claude-opus-5-5')).toBe(false)
    expect(hasModel({ bindings: [] }, 'gpt-5.5')).toBe(false)
  })
})
