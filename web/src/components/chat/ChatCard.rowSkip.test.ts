import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { nextTick, defineComponent, h, ref, type ComponentPublicInstance } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import ChatCard from './ChatCard.vue'
import ChatInput from './ChatInput.vue'
import { setChatLayout } from '@/test/setup'
import { chooseFromMessageMenu } from '@/test/messageMenu'
import type { Message } from '@/features/chat/types'

// Sharing starts from the host's session panel, which calls this.
const startShare = async (w: { vm: unknown }) => {
  ;(w.vm as { startShare: () => void }).startShare()
  await nextTick()
}

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

const message = (index: number, extra: Partial<Message> = {}): Message => ({
  id: `m${index}`,
  conversationId: 'c',
  role: index % 2 ? 'assistant' : 'user',
  content: `message ${index}`,
  timestamp: 1_700_000_000_000 + index * 60_000,
  status: 'sent',
  ...extra,
})

const BubbleStub = defineComponent({
  name: 'MessageBubble',
  props: { message: { type: Object, required: true } },
  emits: ['render-state', 'branch'],
  setup: (props) => () =>
    h('article', { 'data-message-surface': 'user' }, (props.message as Message).content),
})

// Re-renders of each mounted component, by name: the list may re-render as rows
// arrive and are measured; a row whose own content did not change must not.
function tracking() {
  const updates: Record<string, number> = {}
  const mixin = {
    beforeUpdate(this: ComponentPublicInstance) {
      const name = this.$options.name || this.$options.__name || '?'
      updates[name] = (updates[name] ?? 0) + 1
    },
  }
  return { updates, mixin }
}

const mountList = (messages: Message[], mixin: object) =>
  mount(ChatCard, {
    props: { messages, isStreaming: false, conversationId: 'c' },
    attachTo: document.body,
    global: {
      plugins: [createPinia()],
      mixins: [mixin],
      stubs: { ModelAvatar: true, MdPreview: true, MessageBubble: BubbleStub },
    },
  })

describe('message rows as their own components', () => {
  it('a new message re-renders the list but not the rows already on screen', async () => {
    setChatLayout({ viewport: 800, row: 100 })
    const messages = Array.from({ length: 6 }, (_, i) => message(i))
    const { updates, mixin } = tracking()
    const wrapper = mountList(messages, mixin)
    await flushPromises()
    const rows = wrapper.findAllComponents({ name: 'ChatMessageRow' }).length
    expect(rows).toBe(6)
    for (const key of Object.keys(updates)) delete updates[key]

    await wrapper.setProps({ messages: [...messages, message(6, { role: 'user' })] })
    await flushPromises()

    // The list did re-render for the new row...
    expect(updates.EnterGroup ?? 0).toBeGreaterThan(0)
    expect(wrapper.findAllComponents({ name: 'ChatMessageRow' })).toHaveLength(7)
    // ...and none of the six rows whose content is unchanged did.
    expect(updates.ChatMessageRow ?? 0).toBe(0)
    wrapper.unmount()
  })

  it('scrolling mounts the rows coming into view and leaves the mounted ones alone', async () => {
    setChatLayout({ viewport: 800, row: 100 })
    const messages = Array.from({ length: 60 }, (_, i) => message(i))
    const { updates, mixin } = tracking()
    const wrapper = mountList(messages, mixin)
    const scroller = wrapper.get('[data-keyboard-scroll]').element as HTMLElement
    // jsdom has no layout and keeps scrollTop at 0; let this scroller move.
    Object.defineProperty(scroller, 'scrollTop', { value: 0, writable: true, configurable: true })
    await flushPromises()
    const mounted = () =>
      wrapper.findAll('[data-message-id]').map((r) => r.attributes('data-message-id'))
    const before = mounted()
    for (const key of Object.keys(updates)) delete updates[key]

    scroller.dispatchEvent(new WheelEvent('wheel', { deltaY: 100 }))
    scroller.scrollTop = 2000
    scroller.dispatchEvent(new Event('scroll'))
    await flushPromises()

    expect(mounted()).not.toEqual(before)
    expect(updates.ChatMessageRow ?? 0).toBe(0)
    wrapper.unmount()
  })

  it('in the share preview, choosing a message re-renders only that row, undimmed', async () => {
    setChatLayout({ viewport: 800, row: 100 })
    const { updates, mixin } = tracking()
    const wrapper = mountList([message(0), message(1), message(2)], mixin)
    await flushPromises()
    await startShare(wrapper)
    await flushPromises()
    const content = (id: string) => wrapper.get(`[data-message-id="${id}"] .flow-root`)
    // Every message starts chosen.
    expect(content('m1').classes()).not.toContain('opacity-45')
    for (const key of Object.keys(updates)) delete updates[key]

    await wrapper.get('[data-testid="share-message-option-m1"]').trigger('click')
    await flushPromises()

    expect(content('m1').classes()).toContain('opacity-45')
    expect(content('m0').classes()).not.toContain('opacity-45')
    expect(updates.ChatMessageRow).toBe(1)
    wrapper.unmount()
  })

  it('a row whose content changed does re-render: the reply before a tool call', async () => {
    setChatLayout({ viewport: 800, row: 100 })
    const messages = [message(0), message(1)]
    const { updates, mixin } = tracking()
    const wrapper = mountList(messages, mixin)
    await flushPromises()
    for (const key of Object.keys(updates)) delete updates[key]

    // A tool call after the reply makes the reply "followed by a tool".
    const tool = message(2, {
      role: 'assistant',
      tool_calls: [{ id: 't', name: 'Read', arguments: '{}', status: 'success' } as never],
    })
    await wrapper.setProps({ messages: [...messages, tool] })
    await flushPromises()
    const reply = wrapper
      .findAllComponents({ name: 'ChatMessageRow' })
      .find((row) => (row.props('message') as Message).id === 'm1')!
    expect(reply.props('followedByTool')).toBe(true)
    expect(updates.ChatMessageRow).toBe(1)
    wrapper.unmount()
  })

  it('only a round opening on its tools sits close under the row above, not one that thinks first', async () => {
    setChatLayout({ viewport: 800, row: 100 })
    // Not Read/Edit/Write: those runs of tool-only rows fold into one bubble.
    const tools = [{ id: 't', name: 'WebSearch', arguments: '{}', status: 'success' } as never]
    const messages = [
      message(0),
      message(1, { content: '', tool_calls: tools }),
      message(3, { content: '', tool_calls: tools }),
      message(5, { content: '', reasoning_content: '想想', tool_calls: tools }),
      message(7, { content: 'reply' }),
      message(9, { reasoning_content: '再想想', tool_calls: tools }),
    ]
    const wrapper = mountList(messages, {})
    await flushPromises()
    const spacing = Object.fromEntries(
      wrapper
        .findAllComponents({ name: 'ChatMessageRow' })
        .map((row) => [(row.props('message') as Message).id, row.props('followedByTool')])
    )
    // Tool after tool: close. Tool, or text, before a thought: the full gap.
    expect(spacing).toMatchObject({ m1: true, m3: false, m5: false, m7: false })
    wrapper.unmount()
  })

  it('keeps full spacing when a monitor notice pill, time separator, or trailing attachment image sits between bubbles', async () => {
    setChatLayout({ viewport: 800, row: 100 })
    const tools = [{ id: 't', name: 'WebSearch', arguments: '{}', status: 'success' } as never]
    const base = 1_700_000_000_000
    const messages = [
      message(0, { timestamp: base }),
      message(1, { content: '', tool_calls: tools, timestamp: base + 60_000 }),
      message(2, {
        role: 'user',
        hidden: true,
        notice: true,
        continuesRun: true,
        content: '<monitor-notification>fired</monitor-notification>',
        timestamp: base + 90_000,
      }),
      message(3, { content: '', tool_calls: tools, timestamp: base + 120_000 }),
      message(5, { content: '', tool_calls: tools, timestamp: base + 120_000 + 10 * 60_000 }),
      message(7, {
        content: '看图\n\n![pic](attachment:/n1/0)',
        timestamp: base + 120_000 + 11 * 60_000,
      }),
      message(9, { content: '', tool_calls: tools, timestamp: base + 120_000 + 12 * 60_000 }),
    ]
    const wrapper = mountList(messages, {})
    await flushPromises()
    const spacing = Object.fromEntries(
      wrapper
        .findAllComponents({ name: 'ChatMessageRow' })
        .map((row) => [(row.props('message') as Message).id, row.props('followedByTool')])
    )
    expect(spacing).toMatchObject({ m1: false, m2: false, m3: false, m5: false, m7: false })
    wrapper.unmount()
  })

  it('an image dropped on the card while editing goes to the composer being edited', async () => {
    setChatLayout({ viewport: 800, row: 100 })
    const { mixin } = tracking()
    const wrapper = mountList([message(0), message(1)], mixin)
    await flushPromises()
    await chooseFromMessageMenu(wrapper, 'm0', 'edit')
    const editor = wrapper.findAllComponents(ChatInput).find((c) => c.props('editing'))!
    expect(editor.get<HTMLTextAreaElement>('textarea').element.value).toBe('message 0')

    // Not an image: the composer it reached says so, the main composer stays quiet.
    const drop = new Event('drop', { bubbles: true, cancelable: true }) as DragEvent
    const file = new File(['x'], 'notes.txt', { type: 'text/plain' })
    Object.defineProperty(drop, 'dataTransfer', { value: { types: ['Files'], files: [file] } })
    wrapper.get('[data-keyboard-scroll]').element.dispatchEvent(drop)
    await flushPromises()
    expect(editor.text()).toContain('notes.txt：只支持 PNG、JPEG、WebP、GIF 图片')
    const main = wrapper.findAllComponents(ChatInput).find((c) => !c.props('editing'))!
    expect(main.text()).not.toContain('只支持')
    wrapper.unmount()
  })

  it('a picture referenced while editing goes to the composer being edited, as a drop does', async () => {
    setChatLayout({ viewport: 800, row: 100 })
    const { mixin } = tracking()
    const wrapper = mountList([message(0), message(1)], mixin)
    await flushPromises()
    await chooseFromMessageMenu(wrapper, 'm0', 'edit')
    const card = wrapper.vm as unknown as {
      addReferenceImage: (a: {
        mimeType: string
        data: string
        url: string
        name: string
        s3Key: string
      }) => { ok: boolean }
    }

    const result = card.addReferenceImage({
      mimeType: 'image/png',
      data: '',
      url: 'https://signed.example.test/ref.png',
      name: '第 1 张生成图',
      s3Key: 'images/generated/ref.png',
    })
    await flushPromises()
    expect(result.ok).toBe(true)
    const editor = wrapper.findAllComponents(ChatInput).find((c) => c.props('editing'))!
    const main = wrapper.findAllComponents(ChatInput).find((c) => !c.props('editing'))!
    // The tray names a picture in its preview button, not in visible text.
    const held = (input: typeof editor) =>
      input.find('button[aria-label="预览 第 1 张生成图"]').exists()
    expect(held(editor)).toBe(true)
    expect(held(main)).toBe(false)
    wrapper.unmount()
  })

  it('the composer being edited sends under the same model limits as the main one', async () => {
    setChatLayout({ viewport: 800, row: 100 })
    const { updates, mixin } = tracking()
    const wrapper = mountList([message(0), message(1), message(2)], mixin)
    await wrapper.setProps({ composerLimits: { maxImages: 1, requireText: true } })
    await flushPromises()
    await chooseFromMessageMenu(wrapper, 'm0', 'edit')
    const composers = () => wrapper.findAllComponents(ChatInput)
    const editor = composers().find((c) => c.props('editing'))!
    const main = composers().find((c) => !c.props('editing'))!
    for (const input of [editor, main]) {
      expect(input.props('maxImages')).toBe(1)
      expect(input.props('requireText')).toBe(true)
    }

    // A model switch reaches the open editor, and no row that is not being edited.
    for (const key of Object.keys(updates)) delete updates[key]
    await wrapper.setProps({ composerLimits: { maxImages: 0, requireText: false } })
    await flushPromises()
    expect(
      composers()
        .find((c) => c.props('editing'))!
        .props('maxImages')
    ).toBe(0)
    expect(updates.ChatMessageRow ?? 0).toBe(1)
    wrapper.unmount()
  })

  it('editing another message moves the composer there, with that message in it', async () => {
    setChatLayout({ viewport: 800, row: 100 })
    const { mixin } = tracking()
    const wrapper = mountList([message(0), message(1), message(2)], mixin)
    await flushPromises()
    const edit = (id: string) => chooseFromMessageMenu(wrapper, id, 'edit')
    await edit('m0')

    // m0's composer closes as m2's opens, in one update: m2's must be the one held.
    await edit('m2')
    const editors = wrapper.findAllComponents(ChatInput).filter((c) => c.props('editing'))
    expect(editors).toHaveLength(1)
    expect(editors[0]!.get<HTMLTextAreaElement>('textarea').element.value).toBe('message 2')

    // And back up the list, where the closing row comes after the opening one.
    await edit('m0')
    const back = wrapper.findAllComponents(ChatInput).filter((c) => c.props('editing'))
    expect(back).toHaveLength(1)
    expect(back[0]!.get<HTMLTextAreaElement>('textarea').element.value).toBe('message 0')
    wrapper.unmount()
  })
})
