import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { reactive, ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import ChatCard from './ChatCard.vue'
import ChatInput from './ChatInput.vue'
import { setChatLayout } from '@/test/setup'
import type { Message } from '@/features/chat/types'
import { layoutSpring } from '@/shared/motion/tokens'

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))
const followLayout = vi.hoisted(() => vi.fn())
vi.mock('@/shared/motion/followLayout', () => ({ followLayout, holdFollow: () => undefined }))
// jsdom has no Web Animations; the divider's own reveal is not what is tested here.
vi.mock('./compactionDividerMotion', () => ({ revealCompactionDivider: () => undefined }))

const user = (id: string): Message => ({
  id,
  conversationId: 'c',
  role: 'user',
  content: id,
  timestamp: 1,
  status: 'sent',
})

// A scroller laid out like a browser's: rows 100px and spacers at their height under a
// 800px viewport, content painted at its offset less the scroll position, scrollTop
// clamped to the range.
function layout(wrapper: ReturnType<typeof mount>) {
  const scroller = wrapper.get('[data-keyboard-scroll]').element as HTMLElement
  const content = wrapper.get('[data-keyboard-content]').element as HTMLElement
  const list = content.firstElementChild as HTMLElement
  const height = () =>
    [...list.children].reduce(
      (sum, el) =>
        sum +
        (el.classList.contains('chat-share-message-row')
          ? 100
          : parseFloat((el as HTMLElement).style.height) || 0),
      0
    )
  let top = 0
  const max = () => Math.max(0, height() - 800)
  Object.defineProperties(scroller, {
    scrollHeight: { configurable: true, get: () => Math.max(800, height()) },
    clientHeight: { configurable: true, get: () => 800 },
    scrollTop: {
      configurable: true,
      get: () => top,
      set: (v: number) => (top = Math.min(max(), Math.max(0, v))),
    },
  })
  vi.spyOn(content, 'getBoundingClientRect').mockImplementation(() =>
    DOMRect.fromRect({ x: 0, y: -top, width: 400, height: height() })
  )
  return { scroller, content, toBottom: () => (top = max()) }
}

const route = {
  via: {
    providerId: 'p',
    providerName: 'work',
    executionMode: 'machine' as const,
    available: true,
  },
  skipped: [],
}
const setup = async (extra: Record<string, unknown> = {}) => {
  setChatLayout({ viewport: 800, row: 100 })
  const messages = Array.from({ length: 12 }, (_, i) => user(`m${i}`))
  const wrapper = mount(ChatCard, {
    props: { messages, isStreaming: false, conversationId: 'c', ...extra },
    attachTo: document.body,
    global: {
      plugins: [createPinia()],
      stubs: { ChatInput: true, ModelAvatar: true, MdPreview: true },
    },
  })
  await flushPromises()
  const dom = layout(wrapper)
  dom.toBottom()
  dom.scroller.dispatchEvent(new Event('scroll'))
  await flushPromises()
  followLayout.mockClear()
  return { wrapper, messages, ...dom }
}

describe('a new row opens at its height and carries the conversation up', () => {
  it('re-pins once and moves the content from where it was painted', async () => {
    const { wrapper, messages, content, scroller } = await setup()
    const before = scroller.scrollTop
    await wrapper.setProps({ messages: [...messages, user('sent')] })
    const row = wrapper.get('[data-message-id="sent"]')
    expect(row.attributes('data-flow-enter')).toBe('true')
    // The row's own height is never animated: it opens laid out at its height.
    expect((row.element as HTMLElement).style.height).toBe('')
    // Pinned to the new bottom in the same task...
    expect(scroller.scrollTop).toBe(before + 100)
    // ...and the content painted back where it was, to follow on the layout spring once
    // the row's own (heavy) frame has painted.
    expect(followLayout).toHaveBeenCalledOnce()
    expect(followLayout).toHaveBeenCalledWith(content, -100, undefined, {
      afterPaint: true,
      spring: layoutSpring,
    })
    wrapper.unmount()
  })

  it("the draft's route line closes in the layout the sent bubble's row opens in", async () => {
    const { wrapper, messages } = await setup({ route })
    const fold = wrapper.get('.draft-route-fold').element as HTMLElement
    wrapper.findComponent(ChatInput).vm.$emit('send', { text: 'sent' })
    await wrapper.setProps({ messages: [...messages, user('sent')] })
    // Closed at once, not on its own fold after the row: the content moves once.
    expect(fold.style.gridTemplateRows).toBe('0fr')
    expect(followLayout).toHaveBeenCalledOnce()
    wrapper.unmount()
  })

  it('the compaction line opens on a row already on screen like a new row', async () => {
    const { wrapper, messages, content } = await setup()
    const list = reactive(messages)
    await wrapper.setProps({ messages: list })
    followLayout.mockClear()
    // Compaction marks a message already shown: its divider arrives, its row stays.
    list[list.length - 1]!.compactedAbove = true
    await flushPromises()
    expect(wrapper.find('[data-testid="compaction-divider"]').exists()).toBe(true)
    // Re-pinned across the patch and carried on the layout spring, in one move.
    expect(followLayout).toHaveBeenCalledOnce()
    expect(followLayout).toHaveBeenCalledWith(content, expect.any(Number), undefined, {
      afterPaint: true,
      spring: layoutSpring,
    })
    wrapper.unmount()
  })

  it('does not carry the content when the reader is away from the bottom', async () => {
    const { wrapper, messages, scroller } = await setup()
    scroller.scrollTop = 0
    scroller.dispatchEvent(new Event('scroll'))
    await flushPromises()
    await wrapper.setProps({ messages: [...messages, user('sent')] })
    // Nothing pinned to move with: the row just opens (following is stick-to-bottom's).
    expect(followLayout).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
