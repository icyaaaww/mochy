import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent, h, nextTick, reactive, ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import ChatCard from './ChatCard.vue'
import { revealMessage } from './messageRevealer'
import { setChatLayout } from '@/test/setup'
import { renderConversationImage } from '@/features/chat/share/exportConversationImage'
import type { Message, TodoMeta, ToolCallState } from '@/features/chat/types'

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))
vi.mock('@/shared/composables/useTheme', () => ({
  useTheme: () => ({ isDark: ref(false) }),
}))
vi.mock('@/shared/motion/followLayout', () => ({
  followLayout: vi.fn(),
  holdFollow: () => undefined,
}))
vi.mock('@/features/chat/share/exportConversationImage', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/features/chat/share/exportConversationImage')>()
  return {
    ...actual,
    renderConversationImage: vi.fn(async () => ({
      ok: true,
      blob: new Blob(['img'], { type: 'image/jpeg' }),
    })),
    copyConversationImage: vi.fn(async () => ({ ok: true })),
    downloadConversationImage: vi.fn(async () => ({ ok: true, method: 'download' })),
  }
})

const BubbleStub = defineComponent({
  props: { message: { type: Object, required: true }, autoExpandedToolIds: Set },
  emits: ['render-state'],
  setup(props, { emit }) {
    emit('render-state', { units: ['body'], pending: false })
    return () =>
      h(
        'article',
        {
          'data-open': props.autoExpandedToolIds?.has(props.message.tool_calls?.[0]?.id),
          'data-testid': 'stub-bubble',
          'data-message-id': (props.message as Message).id,
        },
        (props.message as Message).content || (props.message as Message).tool_calls?.[0]?.name || ''
      )
  },
})

function makeTodoMsg(callId: string, meta: TodoMeta, extra: Partial<Message> = {}): Message {
  return {
    id: extra.id ?? `msg-${callId}`,
    conversationId: 'c-1',
    role: 'assistant',
    content: '',
    timestamp: 1000,
    status: 'sent',
    tool_calls: [
      {
        id: callId,
        name: 'TodoWrite',
        args: '{}',
        status: 'done',
        result: 'ok',
        meta: { todo: meta },
      },
    ],
    ...extra,
  }
}

function makeToolMsg(id: string, name: string, extra: Partial<ToolCallState> = {}): Message {
  return {
    id,
    conversationId: 'c-1',
    role: 'assistant',
    content: '',
    timestamp: 2000,
    status: 'sent',
    tool_calls: [
      {
        id: `tc-${id}`,
        name,
        args: '{}',
        status: 'done',
        result: 'ok',
        ...extra,
      },
    ],
  }
}

function mountCard(messages: Message[], props: Record<string, unknown> = {}) {
  setChatLayout({ viewport: 800, row: 100 })
  return mount(ChatCard, {
    props: {
      messages,
      conversationId: 'c-1',
      isRunning: false,
      isStreaming: false,
      ...props,
    },
    attachTo: document.body,
    global: {
      plugins: [createPinia()],
      stubs: {
        ChatInput: true,
        ModelAvatar: true,
        MdPreview: true,
        MessageBubble: BubbleStub,
      },
    },
  })
}

describe('ChatCard todo chapter folding', () => {
  it('keeps the live plan row mounted and open across the HUD handoff', async () => {
    const first = { step: 1, content: 'Inspect' }
    const second = { step: 2, content: 'Patch' }
    const pending = makeToolMsg('advance', 'TodoWrite', { status: 'running', result: undefined })
    pending.status = 'streaming'
    const messages = reactive([
      makeTodoMsg('init', {
        action: 'init',
        todos: [{ content: first.content, status: 'in_progress' }],
        started: first,
        active: first,
      }),
      pending,
    ])
    const original = Element.prototype.animate
    Element.prototype.animate = vi.fn(
      () => ({ cancel: vi.fn(), finished: Promise.resolve() }) as unknown as Animation
    )
    const wrapper = mountCard(messages, { isRunning: true, isStreaming: true })
    try {
      await flushPromises()
      const row = () => wrapper.get('[data-index][data-message-id="advance"]')
      const originalRow = row().element
      const msg = messages[1]
      const tool = msg?.tool_calls?.[0]
      if (!msg || !tool) throw new Error('Missing streaming plan update')
      Object.assign(tool, {
        status: 'done',
        result: 'ok',
        meta: {
          todo: {
            action: 'advance',
            todos: [{ content: second.content, status: 'in_progress' }],
            started: second,
            active: second,
            completed: [first],
          },
        },
      })
      msg.status = 'sent'
      await nextTick()
      expect(row().element).toBe(originalRow)
      expect(row().attributes('data-chapter-id')).toBe('todo-ch:tc-advance')
      expect(
        wrapper.get('[data-chapter-row-id="todo-ch:tc-advance"]').element.nextElementSibling
      ).toBe(originalRow)
      expect(row().get('article').attributes('data-open')).toBe('true')
      const hud = wrapper.get('[data-chapter-row-id="todo-ch:tc-advance"] [data-visual-phase]')
      expect(hud.attributes('data-visual-phase')).toBe('placeholder')
      await wrapper.get('[data-chapter-row-id="todo-ch:init"] button').trigger('click')
      expect(hud.attributes('data-visual-phase')).toBe('placeholder')
      expect(row().element).toBe(originalRow)
    } finally {
      wrapper.unmount()
      if (original) Element.prototype.animate = original
      else Reflect.deleteProperty(Element.prototype, 'animate')
    }
  })

  it('folds completed chapters, omits unstarted pending items, and remembers reader toggle overrides', async () => {
    const messages: Message[] = [
      makeTodoMsg('tw-1', {
        action: 'init',
        todos: [
          { content: 'Inspect auth', status: 'in_progress' },
          { content: 'Patch token', status: 'pending' },
          { content: 'Run checks', status: 'pending' },
        ],
        active: { step: 1, content: 'Inspect auth' },
        started: { step: 1, content: 'Inspect auth' },
      }),
      makeToolMsg('m-read', 'Read'),
      makeTodoMsg('tw-2', {
        action: 'advance',
        todos: [
          { content: 'Inspect auth', status: 'completed' },
          { content: 'Patch token', status: 'in_progress' },
          { content: 'Run checks', status: 'pending' },
        ],
        active: { step: 2, content: 'Patch token' },
        started: { step: 2, content: 'Patch token' },
        completed: [{ step: 1, content: 'Inspect auth' }],
      }),
      makeToolMsg('m-edit', 'Edit'),
    ]

    const wrapper = mountCard(messages, { isRunning: true, isStreaming: true })
    await flushPromises()

    const ch1 = wrapper.get('[data-chapter-id="todo-ch:tw-1"]')
    const ch2 = wrapper.get('[data-chapter-id="todo-ch:tw-2"]')
    expect(ch1.attributes('data-chapter-status')).toBe('completed')
    expect(ch1.attributes('data-expanded')).toBe('false')
    expect(ch2.attributes('data-chapter-status')).toBe('in_progress')
    expect(ch2.attributes('data-expanded')).toBe('true')
    expect(wrapper.find('[data-message-id="m-read"]').exists()).toBe(false)
    expect(wrapper.find('[data-message-id="msg-tw-2"]').exists()).toBe(true)
    expect(wrapper.find('[data-message-id="m-edit"]').exists()).toBe(true)
    expect(ch1.get('[data-testid="todo-chapter-steps"]').text()).toBe('1')
    expect(ch2.get('[data-testid="todo-chapter-steps"]').text()).toBe('1')
    expect(wrapper.text()).not.toContain('Run checks')

    await ch1.get('[data-testid="todo-chapter-toggle"]').trigger('click')
    await ch2.get('[data-testid="todo-chapter-toggle"]').trigger('click')
    await nextTick()

    expect(wrapper.get('[data-chapter-id="todo-ch:tw-1"]').attributes('data-expanded')).toBe('true')
    expect(wrapper.get('[data-chapter-id="todo-ch:tw-2"]').attributes('data-expanded')).toBe(
      'false'
    )
    expect(wrapper.find('[data-message-id="m-read"]').exists()).toBe(true)
    expect(wrapper.find('[data-message-id="m-edit"]').exists()).toBe(false)

    await wrapper.setProps({
      messages: [...messages, makeToolMsg('m-cmd', 'exec_command')],
    })
    await nextTick()
    expect(wrapper.get('[data-chapter-id="todo-ch:tw-1"]').attributes('data-expanded')).toBe('true')
    expect(wrapper.get('[data-chapter-id="todo-ch:tw-2"]').attributes('data-expanded')).toBe(
      'false'
    )
    wrapper.unmount()
  })

  it('locks chapter expanded when holding a pending AskUserQuestion', async () => {
    const messages: Message[] = [
      makeTodoMsg('tw-ask', {
        action: 'init',
        todos: [{ content: 'Confirm choice', status: 'in_progress' }],
        active: { step: 1, content: 'Confirm choice' },
        started: { step: 1, content: 'Confirm choice' },
      }),
      makeToolMsg('m-ask', 'AskUserQuestion', {
        status: 'running',
        meta: { askUser: { status: 'pending' } },
      }),
    ]

    const wrapper = mountCard(messages, { isRunning: true, isStreaming: true })
    await flushPromises()

    const ch = wrapper.get('[data-chapter-id="todo-ch:tw-ask"]')
    const toggle = ch.get<HTMLButtonElement>('[data-testid="todo-chapter-toggle"]')
    expect(ch.attributes('data-chapter-status')).toBe('blocked')
    expect(ch.attributes('data-expanded')).toBe('true')
    expect(toggle.element.disabled).toBe(true)
    expect(wrapper.find('[data-message-id="m-ask"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('auto-expands a collapsed chapter and targets the inner message row on registerMessageRevealer', async () => {
    const messages: Message[] = [
      makeTodoMsg('tw-rev-1', {
        action: 'init',
        todos: [{ content: 'Inspect logs', status: 'in_progress' }],
        active: { step: 1, content: 'Inspect logs' },
        started: { step: 1, content: 'Inspect logs' },
      }),
      makeToolMsg('m-first', 'Read'),
      makeToolMsg('m-target', 'Grep'),
      makeTodoMsg('tw-rev-2', {
        action: 'complete',
        todos: [{ content: 'Inspect logs', status: 'completed' }],
        completed: [{ step: 1, content: 'Inspect logs' }],
      }),
    ]

    const wrapper = mountCard(messages)
    await flushPromises()

    expect(wrapper.get('[data-chapter-id="todo-ch:tw-rev-1"]').attributes('data-expanded')).toBe(
      'false'
    )
    expect(revealMessage((id) => id === 'm-target')).toBe(true)
    await nextTick()
    expect(wrapper.get('[data-chapter-id="todo-ch:tw-rev-1"]').attributes('data-expanded')).toBe(
      'true'
    )
    const targetRow = wrapper.get('[data-message-id="m-target"]')
    expect(targetRow.attributes('data-index')).toBe('3')
    wrapper.unmount()
  })

  it('shows turn-end branch switcher and retry on a trailing collapsed chapter, and exports static chapter row in share mode', async () => {
    const branch = {
      current: 1,
      total: 2,
      options: [
        { messageId: 1, sessionId: 's-1' },
        { messageId: 2, sessionId: 's-2' },
      ],
    }
    const messages: Message[] = [
      makeTodoMsg(
        'tw-br-1',
        {
          action: 'init',
          todos: [{ content: 'Step 1', status: 'in_progress' }],
          active: { step: 1, content: 'Step 1' },
          started: { step: 1, content: 'Step 1' },
        },
        { branch }
      ),
      makeToolMsg('m-br-work', 'Read'),
      makeTodoMsg('tw-br-2', {
        action: 'complete',
        todos: [{ content: 'Step 1', status: 'completed' }],
        completed: [{ step: 1, content: 'Step 1' }],
      }),
    ]

    const wrapper = mountCard(messages)
    await flushPromises()

    await wrapper.get<HTMLButtonElement>('[aria-label="下一个分支"]').trigger('click')
    expect(wrapper.emitted('switch-branch')).toEqual([['s-2']])

    await wrapper.get<HTMLButtonElement>('[data-testid="todo-chapter-retry"]').trigger('click')
    expect(wrapper.emitted('regenerate')).toEqual([[{ messageId: 'msg-tw-br-2' }]])

    // Enter share preview: collapsed chapter gets 1 checkbox and locked toggle.
    ;(wrapper.vm as unknown as { startShare: () => void }).startShare()
    await nextTick()

    expect(wrapper.find('[data-testid="share-message-option-todo-ch:tw-br-1"]').exists()).toBe(true)
    expect(
      wrapper.get<HTMLButtonElement>('[data-testid="todo-chapter-toggle"]').element.disabled
    ).toBe(true)

    // Trigger copy export and inspect the rendered offscreen export DOM.
    let exportedText = ''
    let exportedChevronCount = -1
    vi.mocked(renderConversationImage).mockImplementationOnce(async (el) => {
      exportedText = el?.textContent ?? ''
      exportedChevronCount = el?.querySelectorAll('[data-icon="chevron-right"]').length ?? -1
      return { ok: true, blob: new Blob(['img'], { type: 'image/jpeg' }) }
    })
    await wrapper.get('[data-testid="share-copy"]').trigger('click')
    await flushPromises()
    expect(exportedText).toContain('Step 1')
    expect(exportedChevronCount).toBe(0)
    wrapper.unmount()
  })
})
