import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ChatCard from './ChatCard.vue'
import MessageBubble from './MessageBubble.vue'
import RunActivity from './RunActivity.vue'
import DraftRouteHint from './DraftRouteHint.vue'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { useDraftStore } from '@/features/chat/stores/draftStore'
import type { Message } from '@/features/chat/types'
import { DEMO_CONVERSATION_ID } from '@/shared/utils/conversationId'

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

// Requirements under test: the card keys what it keeps for what it shows (entrances, the
// working symbol, the route line) on one identity, the draft or the entry and the view over
// it:
// - a switch between two drafts is a switch: the next draft's messages are not new
// - a view coming (a map node chosen) or going (the entry showing itself again) is a
//   switch: what it shows is not new
// - a send from the demo, a view of all the demo showed with the turn after it, is no
//   switch: the bubble just sent enters, and the working symbol stays
// - a held send (a draft's, a view's) going on as the branch its 202 named is no switch: the
//   bubble just sent keeps its entrance, and the working symbol and route line stay

const message = (id: string, role: Message['role'] = 'user'): Message => ({
  id,
  conversationId: 'c',
  role,
  content: `${role} ${id}`,
  timestamp: 1,
  status: 'sent',
})

let wrapper: ReturnType<typeof mount<typeof ChatCard>> | undefined
beforeEach(() => setActivePinia(createPinia()))
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})
function setup(props: { messages: Message[]; conversationId?: string; draftKey?: string }) {
  wrapper = mount(ChatCard, {
    props: { isStreaming: true, ...props },
    global: {
      stubs: {
        ChatInput: true,
        ModelAvatar: true,
        MdPreview: { props: ['modelValue'], template: '<p>{{ modelValue }}</p>' },
      },
    },
  })
  return wrapper
}
/** The bubbles that pop in as new, by message id. */
const popping = (w: ReturnType<typeof setup>) =>
  w
    .findAllComponents(MessageBubble)
    .filter((bubble) => bubble.props('isNew'))
    .map((bubble) => (bubble.props('message') as Message).id)
const symbolKey = (w: ReturnType<typeof setup>) => w.getComponent(RunActivity).props('scope')

describe('ChatCard: one identity for what it shows', () => {
  it('a switch from one draft to another shows the next one’s messages as they are', async () => {
    const drafts = useDraftStore()
    const first = drafts.create('first')
    const second = drafts.create('second')
    second.messages.push(message('u2'))
    const w = setup({ messages: first.messages, draftKey: 'first' })
    await flushPromises()
    const before = symbolKey(w)
    await w.setProps({ messages: second.messages, draftKey: 'second' })
    await flushPromises()
    expect(popping(w)).toEqual([])
    expect(symbolKey(w)).not.toBe(before)
  })

  it('a view going, its entry showing itself again, shows the entry’s history as it is', async () => {
    const store = useChatStore()
    const own = [
      message('u1'),
      message('a1', 'assistant'),
      message('u2'),
      message('a2', 'assistant'),
    ]
    store.showView({ sourceId: 'c', path: own.slice(0, 1), messages: [] })
    const w = setup({ messages: own.slice(0, 1), conversationId: 'c' })
    await flushPromises()
    store.leaveView()
    await w.setProps({ messages: own })
    await flushPromises()
    expect(popping(w)).toEqual([])
  })

  it('a map node chosen shows its path as it is, the working symbol started fresh', async () => {
    const store = useChatStore()
    const own = [message('u1'), message('a1', 'assistant')]
    // The node is on another branch, longer than what the entry showed.
    const node = [message('u1'), message('b1', 'assistant'), message('u2'), message('b2')]
    const w = setup({ messages: own, conversationId: 'c' })
    await flushPromises()
    const before = symbolKey(w)
    const view = store.showView({ sourceId: 'c', path: node, messages: [] })
    await w.setProps({ messages: view.path })
    await flushPromises()
    expect(popping(w)).toEqual([])
    expect(symbolKey(w)).not.toBe(before)
  })

  it('a send from the demo shows the bubble just sent entering, the symbol kept', async () => {
    const store = useChatStore()
    const demo = [message('d1'), message('d2', 'assistant')]
    store.messages[DEMO_CONVERSATION_ID] = demo
    const w = setup({ messages: demo, conversationId: DEMO_CONVERSATION_ID })
    await flushPromises()
    const before = symbolKey(w)
    // The send opens a view of the demo's messages and puts its turn in it, in one go.
    const path = demo.map((m) => ({ ...m }))
    const view = store.showView({ sourceId: DEMO_CONVERSATION_ID, path, messages: [] })
    view.messages.push(message('u1'))
    await w.setProps({ messages: [...view.path, ...view.messages] })
    await flushPromises()
    expect(popping(w)).toEqual(['u1'])
    expect(symbolKey(w)).toBe(before)
  })

  it.each(['draft', 'view'] as const)(
    'a %s going on as its branch at the 202 keeps the bubble just sent, its symbol and line',
    async (kind) => {
      const store = useChatStore()
      const drafts = useDraftStore()
      const sent = message('u1')
      const held =
        kind === 'draft'
          ? drafts.create('key')
          : store.showView({ sourceId: 'c', path: [message('q0')], messages: [] })
      const shown = () => (kind === 'draft' ? held.messages : [message('q0'), ...held.messages])
      const w = setup({
        messages: shown(),
        ...(kind === 'draft' ? { draftKey: 'key' } : { conversationId: 'c' }),
      })
      await flushPromises()
      held.messages.push(sent)
      await w.setProps({ messages: shown() })
      await flushPromises()
      expect(popping(w)).toEqual(['u1'])
      const symbol = symbolKey(w)
      const line = w.getComponent(DraftRouteHint).element
      // The 202: the held send is the branch's entry now, the same message objects in it.
      held.branch = 'branch_1'
      if (kind === 'draft') drafts.adopt('key', 'branch_1')
      else store.leaveView()
      await w.setProps({ messages: shown(), draftKey: undefined, conversationId: 'branch_1' })
      await flushPromises()
      expect(popping(w)).toEqual(['u1'])
      expect(symbolKey(w)).toBe(symbol)
      expect(w.getComponent(DraftRouteHint).element).toBe(line)
    }
  )
})
