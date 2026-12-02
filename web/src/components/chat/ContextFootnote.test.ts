import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import ContextFootnote from './ContextFootnote.vue'
import { summarizeUsage } from '@/features/chat/usage'
import { parseImageGenMeta } from '@/features/chat/mappers/displayMetadata'
import type { Message } from '@/features/chat/types'

let seq = 0
const round = (usage: NonNullable<Message['usage']>, extra: Partial<Message> = {}): Message => ({
  id: `m${++seq}`,
  conversationId: 'c',
  role: 'assistant',
  content: '',
  timestamp: seq,
  status: 'sent',
  usage,
  ...extra,
})
const text = (prompt: number, completion = 0) => round({ prompt, completion, cached: 0 })
const image = (generatedImages: number) =>
  round({ prompt: 0, completion: 0, cached: 0, generatedImages })
// A pure-image round billed by tokens: its upstream reports them, it reads no context.
const billedImage = () =>
  round(
    { prompt: 12, completion: 100, cached: 0, generatedImages: 1 },
    { imageGen: parseImageGenMeta({ model: 'img', pure_image: true }) }
  )
interface Line {
  shown: boolean
  html: string
  label?: string
  /** What is on screen, the words for assistive tech left out. */
  visible?: string
  sr?: string
  warns?: boolean
}
// window null: the model has no registered context window.
const render = (messages: Message[], window: number | null = 200_000): Line => {
  const usage = summarizeUsage(messages, window ?? undefined)
  const wrapper = mount(ContextFootnote, { props: { usage } })
  const line = wrapper.find('[data-testid="context-footnote"]')
  if (!line.exists()) return { shown: false, html: wrapper.html() }
  return {
    shown: true,
    html: wrapper.html(),
    label: line.attributes('title'),
    visible: line
      .findAll('[aria-hidden="true"]')
      .map((item) => item.text())
      .join(' '),
    sr: line.get('span:not([aria-hidden])').text(),
    warns: line.element.parentElement?.classList.contains('is-warn'),
  }
}

describe('ContextFootnote: the context line above the composer', () => {
  it('keeps the context and its warning after an image round, and counts no images', () => {
    const line = render([text(169_000, 1_000), image(1)])
    expect(line).toMatchObject({ shown: true, warns: true })
    expect(line.label).toContain('上下文已用 170k / 200k（85%）')
    expect(line.visible).toContain('170k')
    for (const words of [line.label, line.visible, line.sr]) {
      expect(words).not.toContain('张')
      expect(words).not.toContain('图片')
    }
  })

  it('shows nothing when the rounds only generated images and counted no tokens', () => {
    expect(render([image(2), image(1)]).shown).toBe(false)
  })

  it('shows nothing, not a lone cache rate, for image rounds billed by tokens', () => {
    const line = render([billedImage()])
    expect(line.shown).toBe(false)
    expect(line.html).not.toContain('0%')
  })

  it('shows the context alone when the model has no registered window', () => {
    const line = render([text(1_000)], null)
    expect(line).toMatchObject({ shown: true, warns: false })
    expect(line.visible).toContain('1k')
    expect(line.label).toBe('上下文已用 1k，缓存命中 0%')
  })

  it('shows the context of a round that sent no input', () => {
    const line = render([round({ prompt: 0, completion: 5, cached: 0 })])
    expect(line.shown).toBe(true)
    expect(line.visible).toContain('5')
    expect(line.label).toBe('上下文已用 5 / 200k（0%）')
  })

  it('shows nothing before any usage', () => {
    expect(mount(ContextFootnote).find('[data-testid="context-footnote"]').exists()).toBe(false)
  })
})
