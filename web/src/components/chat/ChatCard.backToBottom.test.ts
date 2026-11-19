import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent, h, nextTick, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ChatCard from './ChatCard.vue'
import type { Message } from '@/features/chat/types'

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

const message = (id: string): Message => ({
  id,
  conversationId: 'c',
  role: 'user',
  content: id,
  timestamp: 1,
  status: 'sent',
})

// jsdom has no layout: give the chat viewport an overflowing, clamped scroll range.
const SCROLL_HEIGHT = 480
const CLIENT_HEIGHT = 456
const tops = new WeakMap<Element, number>()
const isViewport = (el: Element) => el.classList.contains('overflow-y-auto')
const patched = ['scrollHeight', 'clientHeight', 'scrollTop'] as const
const originals = patched.map((key) => Object.getOwnPropertyDescriptor(Element.prototype, key))

beforeEach(() => {
  Object.defineProperty(Element.prototype, 'scrollHeight', {
    configurable: true,
    get() {
      return isViewport(this) ? SCROLL_HEIGHT : 0
    },
  })
  Object.defineProperty(Element.prototype, 'clientHeight', {
    configurable: true,
    get() {
      return isViewport(this) ? CLIENT_HEIGHT : 0
    },
  })
  Object.defineProperty(Element.prototype, 'scrollTop', {
    configurable: true,
    get() {
      return tops.get(this) ?? 0
    },
    set(value: number) {
      const max = isViewport(this) ? SCROLL_HEIGHT - CLIENT_HEIGHT : 0
      tops.set(this, Math.max(0, Math.min(max, value)))
    },
  })
})

afterEach(() => {
  patched.forEach((key, i) => {
    const descriptor = originals[i]
    if (descriptor) Object.defineProperty(Element.prototype, key, descriptor)
    else delete (Element.prototype as unknown as Record<string, unknown>)[key]
  })
})

describe('back-to-bottom on entry', () => {
  it('never renders the button while an overflowing conversation opens at the bottom', async () => {
    const mounts = vi.fn()
    const BackToBottomButton = defineComponent({
      setup: () => {
        mounts()
        return () => h('button')
      },
    })
    // Mount inside a render flush, as when a page swaps the card in.
    const show = ref(false)
    const Host = defineComponent({
      setup: () => () =>
        show.value
          ? h(ChatCard, { messages: [message('a'), message('b')], isStreaming: false })
          : null,
    })
    const wrapper = mount(Host, {
      attachTo: document.body,
      global: {
        plugins: [createPinia()],
        stubs: { ChatInput: true, ModelAvatar: true, MdPreview: true, BackToBottomButton },
      },
    })
    show.value = true
    await nextTick()
    await nextTick()

    const viewport = wrapper.get('.overflow-y-auto').element
    expect(viewport.scrollTop).toBe(SCROLL_HEIGHT - CLIENT_HEIGHT)
    expect(mounts).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})

describe('back-to-bottom while the run waits on the user', () => {
  const asking = (status: 'pending' | 'answered'): Message => ({
    id: 'q',
    conversationId: 'c',
    role: 'assistant',
    content: '',
    timestamp: 2,
    status: status === 'pending' ? 'streaming' : 'sent',
    tool_calls: [
      {
        id: 't',
        name: 'AskUserQuestion',
        args: { questions: [] },
        status: 'running',
        meta: { askUser: { status } },
      },
    ],
  })

  const mountScrolledAway = async (messages: Message[]) => {
    const props = vi.fn()
    const BackToBottomButton = defineComponent({
      props: { count: Number, completed: Boolean, waiting: Boolean },
      setup: (p) => () => {
        props({ ...p })
        return h('button', { 'data-testid': 'bottom' })
      },
    })
    const wrapper = mount(ChatCard, {
      props: { messages, isStreaming: false },
      attachTo: document.body,
      global: {
        plugins: [createPinia()],
        stubs: { ChatInput: true, ModelAvatar: true, MdPreview: true, BackToBottomButton },
      },
    })
    await nextTick()
    await nextTick()
    const viewport = wrapper.get('.overflow-y-auto').element as HTMLElement
    // The reader scrolls up into history: intent comes from input, not from the scroll.
    viewport.dispatchEvent(new WheelEvent('wheel', { deltaY: -120 }))
    viewport.scrollTop = 0
    viewport.dispatchEvent(new Event('scroll'))
    await nextTick()
    return { wrapper, last: () => props.mock.calls.at(-1)?.[0] }
  }

  it('tells a reader scrolled into history that a reply is pending', async () => {
    const { wrapper, last } = await mountScrolledAway([message('a'), asking('pending')])
    expect(wrapper.find('[data-testid="bottom"]').exists()).toBe(true)
    expect(last()?.waiting).toBe(true)
    wrapper.unmount()
  })

  it('drops the waiting state once the question settles', async () => {
    const { wrapper, last } = await mountScrolledAway([message('a'), asking('pending')])
    await wrapper.setProps({ messages: [message('a'), asking('answered')] })
    expect(last()?.waiting).toBe(false)
    wrapper.unmount()
  })
})
