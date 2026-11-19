import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import UsageDetails from './UsageDetails.vue'
import { summarizeUsage, type TokenUsage } from '@/features/chat/usage'
import type { Message } from '@/features/chat/types'

let seq = 0
const reply = (prompt: number, cached: number, completion: number): Message => ({
  id: `m${++seq}`,
  conversationId: 'c',
  role: 'assistant',
  content: '回答',
  timestamp: seq,
  status: 'sent',
  usage: { prompt, cached, completion } satisfies TokenUsage,
})
const render = (messages: Message[], window?: number) =>
  mount(UsageDetails, { props: { usage: summarizeUsage(messages, window)! } })

describe("UsageDetails: the session panel's usage section", () => {
  it('lists context against the window, cache hits, input, output and calls', () => {
    const text = render([reply(1000, 0, 50), reply(1200, 1000, 40)], 128_000).text()
    for (const part of [
      '上下文',
      '1.2k',
      '128k',
      '· 1%',
      '缓存命中',
      '45%',
      '输入',
      '2.2k',
      '输出',
      '90',
      '模型调用',
      '2 次',
    ])
      expect(text).toContain(part)
  })

  it('draws the context bar only when the window is known', () => {
    expect(
      render([reply(1000, 0, 1)], 100_000)
        .find('.usage-bar')
        .exists()
    ).toBe(true)
  })

  it('explains a missing window and a near-full one', () => {
    expect(
      render([reply(1000, 0, 1)])
        .find('.usage-note')
        .text()
    ).toBe('这个模型没有登记上下文窗口，可在模型管理里填写。')
    expect(
      render([reply(90_000, 0, 1)], 100_000)
        .find('.usage-note')
        .text()
    ).toBe('接近上限，超出时会压缩较早的对话。')
  })

  it('shows no cache rate before any input was sent', () => {
    expect(
      render([reply(0, 0, 5)], 100_000)
        .find('.usage-stats dd')
        .text()
    ).toBe('—')
  })
})
