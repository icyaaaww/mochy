import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import UsageDetails from './UsageDetails.vue'
import { summarizeUsage, type TokenUsage } from '@/features/chat/usage'
import type { Message } from '@/features/chat/types'
import { parseImageGenMeta } from '@/features/chat/mappers/displayMetadata'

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

  const imageRound = (generatedImages: number): Message => ({
    ...reply(0, 0, 0),
    usage: { prompt: 0, completion: 0, cached: 0, generatedImages },
  })
  const cells = (w: ReturnType<typeof render>) => w.findAll('dl > div').map((cell) => cell.text())

  it('keeps the context and its warning after an image round, and counts calls, not images', () => {
    const w = render([reply(169_000, 0, 1_000), imageRound(1)], 200_000)
    for (const part of ['上下文', '170k', '200k', '· 85%', '接近上限'])
      expect(w.text()).toContain(part)
    expect(cells(w).at(-1)).toBe('模型调用2 次')
    expect(w.text()).not.toContain('张')
  })

  it('shows tokens without a context row for image rounds billed by tokens', () => {
    const billed: Message = {
      ...reply(0, 0, 0),
      imageGen: parseImageGenMeta({ model: 'img', pure_image: true }),
      usage: { prompt: 12, completion: 100, cached: 0, generatedImages: 1 },
    }
    const w = render([billed], 200_000)
    expect(w.text()).not.toContain('上下文')
    expect(cells(w)).toEqual(['缓存命中0%', '输入12', '输出100', '模型调用1 次'])
  })

  it('has nothing to show for rounds that only generated images and counted no tokens', () => {
    expect(summarizeUsage([imageRound(2), imageRound(3)], 200_000)).toBeUndefined()
  })

  it('explains a missing window and still lists the four figures', () => {
    const w = render([reply(1000, 0, 0)])
    expect(w.text()).toContain('这个模型没有登记上下文窗口，可在模型管理里填写。')
    expect(cells(w)).toEqual(['缓存命中0%', '输入1k', '输出0', '模型调用1 次'])
  })

  it('shows no cache rate before any input was sent', () => {
    const w = render([reply(0, 0, 5)], 100_000)
    expect(cells(w)).toEqual(['缓存命中—', '输入0', '输出5', '模型调用1 次'])
  })
})
