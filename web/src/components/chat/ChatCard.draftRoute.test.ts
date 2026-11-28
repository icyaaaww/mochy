import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ChatCard from './ChatCard.vue'
import EmptyGreeting from './emptyScreen/EmptyGreeting.vue'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { useDraftStore } from '@/features/chat/stores/draftStore'
import type { Message } from '@/features/chat/types'
import type { NextRoute } from '@/features/provider'

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

const CONV = 'tree_route'
const user = (id: string): Message => ({
  id,
  conversationId: CONV,
  role: 'user',
  content: `问题 ${id}`,
  timestamp: 1,
  status: 'sent',
})
const route: NextRoute = {
  via: { providerId: 'p', providerName: 'work · 百炼', executionMode: 'machine', available: true },
  skipped: [],
}

let wrapper: ReturnType<typeof mount> | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})
function setup(props: { messages: Message[]; route?: NextRoute | null; historyLoading?: boolean }) {
  wrapper = mount(ChatCard, {
    attachTo: document.body,
    props: { conversationId: CONV, ...props },
    global: {
      plugins: [createPinia()],
      stubs: {
        // Stands in for the composer: says whether it holds a draft, and sends it.
        ChatInput: {
          emits: ['draft', 'send'],
          template: `<div>
            <button data-testid="type" @click="$emit('draft', true)" />
            <button data-testid="clear" @click="$emit('draft', false)" />
            <button data-testid="send" @click="$emit('send', { text: 'hi' }); $emit('draft', false)" />
          </div>`,
        },
        ModelAvatar: true,
        MdPreview: { props: ['modelValue'], template: '<p>{{ modelValue }}</p>' },
      },
    },
  })
  return wrapper
}
const hint = (w: ReturnType<typeof mount>) => w.get('[data-testid="draft-route-hint"]')

describe('ChatCard: the draft’s channel, where its bubble will land', () => {
  it('sits after the conversation and says the route it is given', () => {
    const w = setup({ messages: [user('u1')], route })
    const content = w.get('[data-keyboard-content]').element
    expect(content.lastElementChild).toBe(hint(w).element)
    expect(hint(w).classes('is-open')).toBe(true)
    expect(hint(w).text()).toContain('将使用 work · 百炼')
  })

  it('passes the composer’s draft up to its card', async () => {
    const w = setup({ messages: [user('u1')] })
    await w.get('[data-testid="type"]').trigger('click')
    await w.get('[data-testid="clear"]').trigger('click')
    expect(w.emitted('draft')?.slice(-2)).toEqual([[true], [false]])
  })

  it('a send hands the line’s place to the new bubble', async () => {
    const w = setup({ messages: [user('u1')], route })
    await w.get('[data-testid="type"]').trigger('click')
    await w.get('[data-testid="send"]').trigger('click')
    await w.setProps({ route: null })
    expect(w.emitted('send')).toEqual([[{ text: 'hi' }]])
    expect(hint(w).classes('is-open')).toBe(false)
    expect(hint(w).classes('is-handed-off')).toBe(true)
  })

  it('a cleared draft just closes the line', async () => {
    const w = setup({ messages: [user('u1')], route })
    await w.get('[data-testid="type"]').trigger('click')
    await w.get('[data-testid="clear"]').trigger('click')
    await w.setProps({ route: null })
    expect(hint(w).classes('is-open')).toBe(false)
    expect(hint(w).classes('is-handed-off')).toBe(false)
  })

  it('switching from a new draft to an existing conversation drops the old hint', async () => {
    const w = setup({ messages: [], route })
    const oldHint = hint(w).element

    await w.setProps({ conversationId: 'other', messages: [user('u1')], route: null })

    expect(oldHint.isConnected).toBe(false)
    expect(hint(w).classes('is-open')).toBe(false)
    expect(hint(w).text()).toBe('')
  })

  // A fork (a branch run before its 202) shows over the conversation it came from, which
  // stays open under its own title.
  it('a conversation keeps its title chip, a fork over it too; a new conversation’s draft has none', async () => {
    const w = setup({ messages: [user('u1')] })
    useChatStore().showView({ sourceId: CONV, path: [], messages: [] })
    await w.setProps({ conversationTitle: 'Source' })
    expect(w.get('[data-testid="conversation-title"]').text()).toBe('Source')
    await w.setProps({
      conversationId: null,
      draftKey: useDraftStore().create().key,
      conversationTitle: undefined,
    })
    expect(w.find('[data-testid="conversation-title"]').exists()).toBe(false)
  })

  it('an empty conversation: greeting over the area, the line still first in the flow', () => {
    const w = setup({ messages: [], route })
    const greeting = w.getComponent(EmptyGreeting)
    expect(greeting.text()).toContain('还没有消息')
    // The greeting is not in the content flow, so the first bubble starts at the top.
    expect(w.get('[data-keyboard-content]').element.contains(greeting.element)).toBe(false)
    expect(hint(w).classes('is-open')).toBe(true)
  })

  it('an empty conversation still loading its history: the spinner, no greeting', () => {
    const w = setup({ messages: [], historyLoading: true })
    expect(w.find('[data-testid="conversation-history-loading"]').exists()).toBe(true)
    expect(w.text()).not.toContain('还没有消息')
  })

  it('a conversation with messages: no greeting', () => {
    const w = setup({ messages: [user('u1')] })
    expect(w.findComponent(EmptyGreeting).exists()).toBe(false)
  })
})
