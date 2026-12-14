import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick, ref, type Ref } from 'vue'
import MessageBubble from './MessageBubble.vue'
import type { Message } from '@/features/chat'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { provideRetainedStateStore } from './retainedState'

vi.mock('@/shared/composables/useTheme', () => ({
  useTheme: () => ({ isDark: ref(false) }),
}))

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ getModelById: () => undefined }),
}))

vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

const mdPreviewStub = {
  props: ['modelValue'],
  template: '<div class="md-editor"><p>{{ modelValue }}</p></div>',
}

function makeMessage(overrides: Partial<Message>): Message {
  return {
    id: 'm-1',
    conversationId: 'c-1',
    role: 'assistant',
    content: 'done',
    timestamp: Date.now(),
    status: 'sent',
    ...overrides,
  }
}

// A chat card's list in miniature: one store, rows that unmount and mount again.
function mountRow(initial: Message, retainKey: Ref<string>) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const message = ref(initial)
  const shown = ref(true)
  const wrapper = mount(
    defineComponent({
      setup() {
        provideRetainedStateStore()
        return () =>
          shown.value
            ? h(MessageBubble, {
                key: retainKey.value,
                message: message.value,
                retainKey: retainKey.value,
              })
            : null
      },
    }),
    { global: { plugins: [pinia], stubs: { MdPreview: mdPreviewStub } } }
  )
  const hide = async () => {
    shown.value = false
    await nextTick()
  }
  const show = async () => {
    shown.value = true
    await nextTick()
  }
  return { wrapper, message, hide, show }
}

const reasoningFolded = (wrapper: ReturnType<typeof mount>) =>
  wrapper.get('.reasoning-collapse-wrapper').classes().includes('grid-rows-[0fr]')

describe('MessageBubble folds across a remount', () => {
  const settled = () => makeMessage({ reasoning_content: 'Thinking it over.' })

  it("restores the reader's opened reasoning under the same row key", async () => {
    const row = mountRow(settled(), ref('r1'))
    expect(reasoningFolded(row.wrapper)).toBe(true)
    await row.wrapper.get('.grid .cursor-pointer').trigger('click')
    expect(reasoningFolded(row.wrapper)).toBe(false)
    await row.hide()
    await row.show()
    expect(reasoningFolded(row.wrapper)).toBe(false)
    row.wrapper.unmount()
  })

  it('folds the reasoning by default under a fresh row key', async () => {
    const key = ref('r1')
    const row = mountRow(settled(), key)
    await row.wrapper.get('.grid .cursor-pointer').trigger('click')
    await row.hide()
    key.value = 'r2'
    await row.show()
    expect(reasoningFolded(row.wrapper)).toBe(true)
    row.wrapper.unmount()
  })

  it('applies the automatic fold for a step that ended while the row was away', async () => {
    const thinking = makeMessage({
      status: 'streaming',
      content: '',
      reasoningStatus: 'thinking',
      reasoning_content: 'Thinking it over.',
    })
    const row = mountRow(thinking, ref('r1'))
    expect(reasoningFolded(row.wrapper)).toBe(false)
    await row.hide()
    row.message.value = { ...thinking, status: 'sent', reasoningStatus: 'done', content: 'done' }
    await row.show()
    expect(reasoningFolded(row.wrapper)).toBe(true)
    row.wrapper.unmount()
  })

  it("keeps the reader's fold over the automatic one after a remount", async () => {
    const thinking = makeMessage({
      status: 'streaming',
      content: '',
      reasoningStatus: 'thinking',
      reasoning_content: 'Thinking it over.',
    })
    const row = mountRow(thinking, ref('r1'))
    usePreferenceStore().reasoningShowHeader = true
    await nextTick()
    const header = () => row.wrapper.get('.flow-root > .cursor-pointer')
    await header().trigger('click') // fold
    await header().trigger('click') // reopen: the reader has taken over
    await row.hide()
    await row.show()
    row.message.value = { ...thinking, status: 'sent', reasoningStatus: 'done', content: 'done' }
    await vi.waitFor(() => expect(row.wrapper.find('.typing-dots').exists()).toBe(false))
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(reasoningFolded(row.wrapper)).toBe(false)
    row.wrapper.unmount()
  })

  it("restores an opened hidden message without the opening's inline animation", async () => {
    const key = ref('r1')
    const row = mountRow(makeMessage({ hidden: true, content: 'system context' }), key)
    const content = () => row.wrapper.get('.markdown-content.relative')
    expect(content().classes()).toContain('max-h-[3.5rem]')
    await row.wrapper.get('.cursor-pointer.select-none').trigger('click')
    expect(content().classes()).not.toContain('max-h-[3.5rem]')
    await row.hide()
    await row.show()
    expect(content().classes()).not.toContain('max-h-[3.5rem]')
    expect((content().element as HTMLElement).style.maxHeight).toBe('')
    await row.hide()
    key.value = 'r2'
    await row.show()
    expect(content().classes()).toContain('max-h-[3.5rem]')
    row.wrapper.unmount()
  })
})

// Requirement: a folded thought is named by how long it took ("思考 x 秒"); one with no
// recorded time keeps "思考过程". While it thinks there is no such line by default, and
// the always-on header still says "思考中".
describe('MessageBubble names a thought by its time', () => {
  const foldedLine = (wrapper: ReturnType<typeof mount>) =>
    wrapper.get('.grid .cursor-pointer').text()

  it('shows the recorded time once folded, and 思考过程 without one', async () => {
    const timed = mountRow(
      makeMessage({ reasoning_content: 'Hm.', reasoningMs: 42_000 }),
      ref('t1')
    )
    expect(reasoningFolded(timed.wrapper)).toBe(true)
    expect(foldedLine(timed.wrapper)).toBe('思考 42 秒')
    timed.wrapper.unmount()
    const old = mountRow(makeMessage({ reasoning_content: 'Hm.' }), ref('t2'))
    expect(foldedLine(old.wrapper)).toBe('思考过程')
    old.wrapper.unmount()
  })

  it('says 思考中 on the always-on header while thinking, then the time', async () => {
    const thinking = makeMessage({
      status: 'streaming',
      content: '',
      reasoningStatus: 'thinking',
      reasoning_content: 'Hm.',
    })
    const row = mountRow(thinking, ref('t3'))
    usePreferenceStore().reasoningShowHeader = true
    await nextTick()
    const header = () => row.wrapper.get('.flow-root > .cursor-pointer').text()
    expect(header()).toBe('思考中')
    row.message.value = {
      ...thinking,
      reasoningStatus: 'done',
      status: 'sent',
      content: 'done',
      reasoningMs: 2_000,
    }
    await nextTick()
    expect(header()).toBe('思考 2 秒')
    row.wrapper.unmount()
  })
})
