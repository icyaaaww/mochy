import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { reactive, ref, nextTick } from 'vue'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import ChatCard from './ChatCard.vue'
import { useChatStore } from '@/features/chat/stores/chatStore'
import type { Message, ToolCallState } from '@/features/chat/types'
import { BATCH_STAGGER_MS } from './batchEntrance'

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

const CONV = 'c'
const ROW = 100
const VIEW = 500

const tool = (id: string): ToolCallState => ({
  id,
  name: 'Bash',
  status: 'done',
  args: { command: 'pwd' },
  result: `${id} output`,
})
const assistant = (id: string, content: string, status: Message['status'] = 'sent'): Message => ({
  id,
  conversationId: CONV,
  role: 'assistant',
  content,
  timestamp: 1,
  status,
})
const user = (id: string): Message => ({ ...assistant(id, `ask ${id}`), role: 'user' })

/** Rows stack ROW apart in DOM order; the viewport shows [scrollTop, scrollTop + VIEW). */
function layoutRows(root: Element, viewport: HTMLElement, scrollTop: () => number) {
  viewport.getBoundingClientRect = () => ({ top: 0 }) as DOMRect
  root
    .querySelectorAll<HTMLElement>('.chat-share-message-row[data-message-id]')
    .forEach((el, i) => {
      el.getBoundingClientRect = () => ({ top: i * ROW - scrollTop(), height: ROW }) as DOMRect
    })
}

function setup(messages: Message[]) {
  const pinia = createPinia()
  const wrapper = mount(ChatCard, {
    props: { messages, isStreaming: true, conversationId: CONV },
    global: {
      plugins: [pinia],
      stubs: {
        ToolCallDetailsTransition: { template: '<div><slot /></div>' },
        ChatInput: true,
        ModelAvatar: true,
        MdPreview: { props: ['modelValue'], template: '<p>{{modelValue}}</p>' },
      },
    },
  })
  return { wrapper, chatStore: useChatStore(pinia) }
}
const settle = async () => {
  await nextTick()
  await nextTick()
  await nextTick()
}
beforeEach(() => {
  vi.useFakeTimers({
    toFake: ['setTimeout', 'clearTimeout', 'Date', 'requestAnimationFrame', 'cancelAnimationFrame'],
  })
})
afterEach(() => vi.useRealTimers())

const ENTRANCE = '.message-surface-enter, .ai-bubble-animate, .user-bubble-animate'
const rowOf = (root: Element, id: string) =>
  root.querySelector<HTMLElement>(`.chat-share-message-row[data-message-id="${id}"]`)!
/** Rows whose bubble plays its entrance. */
const entering = (root: Element, ids: string[]) =>
  ids.filter((id) => rowOf(root, id).querySelector(ENTRANCE))
/** Stagger delay per staggered row, in order. */
const staggered = (root: Element) =>
  new Map(
    [...root.querySelectorAll<HTMLElement>('.chat-share-message-row[data-message-id]')]
      .filter((el) => el.style.getPropertyValue('--entry-delay'))
      .map((el) => [el.dataset.messageId, el.style.getPropertyValue('--entry-delay')])
  )

it('holds a replayed backlog off screen, then shows it at once with one staggered entrance', async () => {
  // History from the DB; the round being replayed adds its tool step, a reply,
  // the user's interjection and the reply still being written.
  const messages = reactive<Message[]>([user('u0'), assistant('a0', 'earlier')])
  const { wrapper, chatStore } = setup(messages)
  try {
    await settle()
    const viewport = wrapper.get('[data-keyboard-scroll]').element as HTMLElement
    let top = 0
    Object.defineProperties(viewport, {
      clientHeight: { configurable: true, value: VIEW },
      scrollHeight: { configurable: true, get: () => Math.max(VIEW, rowCount() * ROW) },
      scrollTop: {
        configurable: true,
        get: () => top,
        set: (value: number) => (top = Math.min(value, Math.max(0, rowCount() * ROW - VIEW))),
      },
    })
    const rowCount = () => wrapper.findAll('.chat-share-message-row[data-message-id]').length

    const token = chatStore.holdReplay(CONV)
    await settle()
    messages.push({ ...assistant('t1', ''), tool_calls: [tool('t1')] })
    messages.push(assistant('r1', 'first answer'))
    messages.push(user('u2'))
    for (const id of ['r2', 'r3', 'r4']) messages.push(assistant(id, `more ${id}`))
    messages.push(assistant('r5', 'still writing', 'streaming'))
    await settle()
    await vi.advanceTimersByTimeAsync(2000)
    await settle()

    // Held: nothing of the backlog is on screen, history untouched.
    expect(
      wrapper.findAll('[data-message-id]').map((w) => w.attributes('data-message-id'))
    ).toEqual(['u0', 'a0'])
    chatStore.releaseReplay(token)
    await nextTick()
    // Lay the freshly mounted rows out before the entrance measures them.
    layoutRows(wrapper.element, viewport, () => top)
    await settle()

    const ids = wrapper.findAll('[data-message-id]').map((w) => w.attributes('data-message-id'))
    expect(ids).toEqual(['u0', 'a0', 't1', 'r1', 'u2', 'r2', 'r3', 'r4', 'r5'])
    // Each batched bubble plays its own entrance, laid out at once (no row grow-in);
    // history plays nothing.
    expect(wrapper.findAll('[data-flow-enter="true"]')).toHaveLength(0)
    expect(entering(wrapper.element, ids as string[])).toEqual(ids.slice(2))
    // Followed to the bottom: rows 4..8 are on screen and start top to bottom;
    // off-screen backlog rows (t1, r1) start at once.
    const stagger = staggered(wrapper.element)
    expect([...stagger.keys()]).toEqual(['u2', 'r2', 'r3', 'r4', 'r5'])
    expect([...stagger.values()]).toEqual([0, 1, 2, 3, 4].map((i) => `${i * BATCH_STAGGER_MS}ms`))
    await vi.advanceTimersByTimeAsync(20) // the follow is written on the next frame
    expect(top).toBe(rowCount() * ROW - VIEW)

    // Live from here: a new step queues and enters on its own, as before.
    messages.at(-1)!.status = 'sent'
    messages.push(assistant('r6', 'live'))
    await settle()
    await vi.advanceTimersByTimeAsync(500)
    await settle()
    expect(wrapper.find('[data-message-id="r6"]').attributes('data-flow-enter')).toBe('true')
    expect(staggered(wrapper.element).has('r6')).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('a reader scrolled up into history keeps their place; only rows in view are staggered', async () => {
  const history = Array.from({ length: 6 }, (_, i) => assistant(`h${i}`, `old ${i}`))
  const messages = reactive<Message[]>(history)
  const { wrapper, chatStore } = setup(messages)
  try {
    await settle()
    const viewport = wrapper.get('[data-keyboard-scroll]').element as HTMLElement
    const rowCount = () => wrapper.findAll('.chat-share-message-row[data-message-id]').length
    let top = 0
    Object.defineProperties(viewport, {
      clientHeight: { configurable: true, value: VIEW },
      scrollHeight: { configurable: true, get: () => rowCount() * ROW },
      scrollTop: { configurable: true, get: () => top, set: (v: number) => (top = v) },
    })
    // The reader has scrolled up (a real gesture detaches following).
    viewport.dispatchEvent(new WheelEvent('wheel', { deltaY: -30 }))
    top = 300
    viewport.dispatchEvent(new Event('scroll'))

    const token = chatStore.holdReplay(CONV)
    await settle()
    for (const id of ['b0', 'b1', 'b2']) messages.push(assistant(id, `backlog ${id}`))
    await settle()
    chatStore.releaseReplay(token)
    await nextTick()
    layoutRows(wrapper.element, viewport, () => top)
    await settle()

    // View [300, 800) = rows 3..7: history h3..h5 and backlog b0, b1. Only backlog
    // enters, and only the rows in view are staggered.
    expect(top).toBe(300)
    expect(entering(wrapper.element, ['h3', 'h4', 'h5', 'b0', 'b1', 'b2'])).toEqual([
      'b0',
      'b1',
      'b2',
    ])
    expect([...staggered(wrapper.element)]).toEqual([
      ['b0', '0ms'],
      ['b1', `${BATCH_STAGGER_MS}ms`],
    ])
  } finally {
    wrapper.unmount()
  }
})

it('a live row joining a released step later enters on its own, not with the batch', async () => {
  const messages = reactive<Message[]>([user('u0')])
  const { wrapper, chatStore } = setup(messages)
  try {
    await settle()
    const token = chatStore.holdReplay(CONV)
    await settle()
    // A parallel group's first tool row, still running, is in the backlog.
    const running: ToolCallState = { ...tool('t1'), status: 'running', result: undefined }
    messages.push({
      ...assistant('g1', '', 'streaming'),
      sourceMessageId: 's',
      tool_calls: [running],
    })
    await settle()
    chatStore.releaseReplay(token)
    await settle()
    await vi.advanceTimersByTimeAsync(2000)
    await settle()

    // Its sibling streams in live, onto the same round (same step key).
    messages.push({
      ...assistant('g2', '', 'streaming'),
      sourceMessageId: 's',
      tool_calls: [tool('t2')],
    })
    await settle()
    await vi.advanceTimersByTimeAsync(20)
    await settle()
    const rows = wrapper.findAll('.chat-share-message-row[data-message-id]')
    expect(rows.map((w) => w.attributes('data-message-id'))).toEqual(['u0', 'g1', 'g2'])
    // The quiet after the release put the stall dots up behind the running tool: the
    // live row opens from them, in their place.
    expect(rows.at(-1)!.attributes('data-flow-enter')).toBe('false')
    expect(wrapper.findAll('[data-stall-indicator]')).toHaveLength(0)
    expect(staggered(wrapper.element).size).toBe(0)
  } finally {
    wrapper.unmount()
  }
})

it('a released placeholder still queued behind an open tool enters live once it shows', async () => {
  const messages = reactive<Message[]>([user('u0')])
  const { wrapper, chatStore } = setup(messages)
  try {
    await settle()
    const token = chatStore.holdReplay(CONV)
    await settle()
    // The backlog ends between steps: a finished tool with nothing after it yet,
    // and the next reply created but still empty.
    messages.push({ ...assistant('t1', ''), tool_calls: [tool('t1')] })
    messages.push(assistant('p', '', 'streaming'))
    await settle()
    chatStore.releaseReplay(token)
    await settle()
    expect(wrapper.find('[data-message-id="p"]').exists()).toBe(false)

    // The first live token: the tool finishes, then the reply shows, as live content.
    messages.at(-1)!.content = 'live'
    await settle()
    // Checked as it shows: the entering mark lasts only the entrance.
    for (let ms = 0; ms < 2000 && !wrapper.find('[data-message-id="p"]').exists(); ms += 20) {
      await vi.advanceTimersByTimeAsync(20)
      await settle()
    }
    const row = wrapper.find('[data-message-id="p"]')
    expect(row.exists()).toBe(true)
    expect(row.attributes('data-flow-enter')).toBe('true')
    expect(staggered(wrapper.element).has('p')).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('a live burst of steps already final opens each row behind the step it cut short, staggered, as no batch', async () => {
  const messages = reactive<Message[]>([user('u0'), assistant('a', 'writing', 'streaming')])
  const { wrapper } = setup(messages)
  const rows = () =>
    wrapper
      .findAll('.chat-share-message-row[data-message-id]')
      .map((row) => row.element as HTMLElement)
  let top = 0
  // Rows stack ROW apart in DOM order, measured whenever the entrance asks; the viewport sits at 0.
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
    this: HTMLElement
  ) {
    const index = rows().indexOf(this)
    return { top: index < 0 ? 0 : index * ROW - top, height: ROW } as DOMRect
  })
  try {
    await settle()
    const viewport = wrapper.get('[data-keyboard-scroll]').element as HTMLElement
    Object.defineProperties(viewport, {
      clientHeight: { configurable: true, value: VIEW },
      scrollHeight: { configurable: true, get: () => Math.max(VIEW, rows().length * ROW) },
      scrollTop: {
        configurable: true,
        get: () => top,
        set: (value: number) => (top = Math.min(value, Math.max(0, rows().length * ROW - VIEW))),
      },
    })
    // One upstream burst: the reply ends, two instant tools, the next reply starts.
    Object.assign(messages[1]!, { content: 'writing done', status: 'sent' })
    messages.push({ ...assistant('t1', ''), tool_calls: [tool('t1')] })
    messages.push({ ...assistant('t2', ''), tool_calls: [tool('t2')] })
    messages.push(assistant('r', 'next', 'streaming'))
    await settle()
    expect(wrapper.find('[data-message-id="t1"]').exists()).toBe(false)
    // The cut-short reply plays its finish, then the rest shows at once.
    for (let ms = 0; ms < 2000 && !wrapper.find('[data-message-id="t1"]').exists(); ms += 20) {
      await vi.advanceTimersByTimeAsync(20)
      await settle()
    }
    const ids = rows().map((el) => el.dataset.messageId)
    expect(ids).toEqual(['u0', 'a', 't1', 't2', 'r'])
    // Opened like live rows, so the view follows them instead of jumping to the end; their
    // bubbles pop in a little apart, as a batch's do.
    for (const id of ['t1', 't2', 'r'])
      expect(wrapper.get(`[data-message-id="${id}"]`).attributes('data-flow-enter')).toBe('true')
    expect([...staggered(wrapper.element)]).toEqual([
      ['t1', '0ms'],
      ['t2', `${BATCH_STAGGER_MS}ms`],
      ['r', `${2 * BATCH_STAGGER_MS}ms`],
    ])
  } finally {
    vi.restoreAllMocks()
    wrapper.unmount()
  }
})
