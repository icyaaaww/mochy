import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ChatCard from './ChatCard.vue'
import { mapSessionMessages } from '@/features/chat/mappers/sessionMappers'
import type { Message } from '@/features/chat/types'
import { summarizeUsage, type TokenUsage } from '@/features/chat/usage'

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

const CONV = 'tree_1'
const usage = (prompt: number, cached: number, completion: number): TokenUsage => ({
  prompt,
  completion,
  cached,
})
let seq = 0
const message = (role: Message['role'], extra: Partial<Message> = {}): Message => ({
  id: `m${++seq}`,
  conversationId: CONV,
  role,
  content: role === 'user' ? '问题' : '回答',
  timestamp: seq,
  status: 'sent',
  ...extra,
})

let wrapper: ReturnType<typeof mount> | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

function setup(messages: Message[], contextWindow?: number) {
  wrapper = mount(ChatCard, {
    attachTo: document.body,
    props: { messages, conversationId: CONV, contextWindow },
    global: {
      plugins: [createPinia()],
      stubs: {
        ChatInput: true,
        ModelAvatar: true,
        MdPreview: { props: ['modelValue'], template: '<p>{{ modelValue }}</p>' },
      },
    },
  })
  return wrapper
}

const footnote = (w: ReturnType<typeof mount>) => w.find('[data-testid="context-footnote"]')

describe('ChatCard usage: the line beside the timer', () => {
  const twoRounds = () => [
    message('user'),
    message('assistant', { usage: usage(40_000, 30_000, 300) }),
    message('user'),
    message('assistant', { usage: usage(53_300, 50_000, 400) }),
  ]

  it('shows the ring, the tokens in context and the cache hit rate, without words', () => {
    const w = setup(twoRounds(), 128_000)
    const line = footnote(w)
    const visible = line.findAll('.footnote-item').map((el) => el.text())
    expect(visible).toEqual(['53.7k', '86%'])
    expect(line.find('.ring-arc').exists()).toBe(true)
    expect(line.find('.is-unknown').exists()).toBe(false)
    expect(line.attributes('title')).toBe('上下文已用 53.7k / 128k（42%），缓存命中 86%')
    expect(line.find('.sr-only').text()).toBe(line.attributes('title'))
  })

  it('sits above the composer, not under it, and is not a control', () => {
    const w = setup(twoRounds(), 128_000)
    const row = w.find('.chat-dock-row > .context-footnote').element
    expect(row.parentElement?.nextElementSibling?.tagName.toLowerCase()).toBe('chat-input-stub')
    expect(footnote(w).element.tagName).toBe('P')
    expect(row.querySelector('button, [role="button"], [tabindex]')).toBeNull()
  })

  it('turns to the warning state from 80% of the window', () => {
    const at = (prompt: number) =>
      setup([message('assistant', { usage: usage(prompt, 0, 1) })], 100_000)
        .find('.context-footnote')
        .classes()
    expect(at(79_000)).not.toContain('is-warn')
    expect(at(80_000)).toContain('is-warn')
  })

  it('draws a dashed ring and only the tokens when the model has no window', () => {
    const w = setup(twoRounds())
    expect(footnote(w).find('.is-unknown').exists()).toBe(true)
    expect(footnote(w).find('.ring-arc').exists()).toBe(false)
    expect(footnote(w).attributes('title')).toBe('上下文已用 53.7k，缓存命中 86%')
  })

  it('shows nothing before any round reported usage', () => {
    const w = setup([message('user'), message('assistant')], 128_000)
    expect(footnote(w).exists()).toBe(false)
  })

  it('reads the same numbers from history as from the live stream', () => {
    const history = mapSessionMessages(
      [
        { id: 1, role: 'user', content: 'q' },
        {
          id: 2,
          role: 'assistant',
          content: '',
          tool_calls: [
            { id: 'a', function: { name: 'Read', arguments: '{}' } },
            { id: 'b', function: { name: 'Read', arguments: '{}' } },
          ],
          response_meta: {
            usage: {
              prompt_tokens: 20_000,
              completion_tokens: 50,
              prompt_token_details: { cached_tokens: 0 },
            },
          },
        },
        { role: 'tool', content: 'x', tool_call_id: 'a' },
        { role: 'tool', content: 'y', tool_call_id: 'b' },
        {
          id: 3,
          role: 'assistant',
          content: 'done',
          response_meta: {
            usage: {
              prompt_tokens: 29_920,
              completion_tokens: 80,
              prompt_token_details: { cached_tokens: 20_000 },
            },
          },
        },
      ],
      CONV
    )
    const w = setup(history, 100_000)
    // Two rounds, though the first is split into two tool-call entries.
    expect(summarizeUsage(history, 100_000)?.rounds).toBe(2)
    expect(footnote(w).attributes('title')).toBe('上下文已用 30k / 100k（30%），缓存命中 40%')
  })
})
