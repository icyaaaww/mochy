import { mount } from '@vue/test-utils'
import MarkdownIt from 'markdown-it'
import { createPinia, setActivePinia } from 'pinia'
import { describe, expect, it, vi } from 'vitest'
import { computed, defineComponent, h, nextTick, ref } from 'vue'
import MessageBubble from '../MessageBubble.vue'
import type { Message } from '@/features/chat'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import type { ResolvedAttachment } from '@/features/chat/wire'
import {
  SESSION_IMAGE_REFRESH_KEY,
  type SessionImageRefreshHost,
} from '@/features/chat/composables/imageRefreshContext'
import { BRANCH_ATTACHMENTS_KEY } from '../image/branchAttachments'
import { RESOLVE_DEBOUNCE_MS } from './useMarkdownAttachments'

vi.mock('@/shared/composables/useTheme', () => ({ useTheme: () => ({ isDark: ref(false) }) }))
vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ getModelById: () => undefined, resolveModelKey: () => undefined }),
}))
vi.mock('@/features/agent', () => ({ useAgentManagement: () => ({ agents: ref([]) }) }))

// Renders the Markdown it is given through the bubble's sanitize hook, as md-editor does.
const markdown = new MarkdownIt({ html: false })
const mdPreviewStub = defineComponent({
  props: { modelValue: String, sanitize: Function, editorId: String },
  setup: (props) => () =>
    h('div', {
      'data-testid': 'md-preview',
      'data-editor-id': props.editorId,
      innerHTML: (props.sanitize as (html: string) => string)(
        `<div class="md-editor-preview">${markdown.render(props.modelValue ?? '')}</div>`
      ),
    }),
})
const chatImagesStub = defineComponent({
  props: { items: Array, source: String, isStreaming: Boolean },
  setup: (props) => () =>
    h(
      'div',
      { 'data-testid': 'chat-images', 'data-source': props.source, 'data-live': props.isStreaming },
      (props.items as MessageImageItem[]).map((item) =>
        h('img', { src: item.src, 'data-ref': item.ref, 'data-source-ref': item.sourceRef })
      )
    ),
})

const shown = (url: string) => ({ src: url, ref: url })
const branch: Record<string, MessageImageItem> = {
  'attachment:/n1/0': { src: 'https://cdn.test/a.png', ref: 'attachment:/n1/0' },
  'attachment:/n1/1': { src: 'https://cdn.test/b.png', ref: 'attachment:/n1/1' },
  'attachment:/n2/0': shown('https://cdn.test/quoted.png'),
}

function mountReply(overrides: Partial<Message>, host?: SessionImageRefreshHost) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const message: Message = {
    id: 'm-1',
    conversationId: 'c-1',
    role: 'assistant',
    content: '',
    model: 'model-a',
    timestamp: 0,
    status: 'sent',
    ...overrides,
  }
  return mount(MessageBubble, {
    props: { message, isNew: false },
    global: {
      plugins: [pinia],
      stubs: { MdPreview: mdPreviewStub, ChatImages: chatImagesStub },
      provide: {
        [BRANCH_ATTACHMENTS_KEY as symbol]: computed(() => new Map(Object.entries(branch))),
        ...(host ? { [SESSION_IMAGE_REFRESH_KEY as symbol]: host } : {}),
      },
    },
  })
}

const SURFACE = '[data-message-surface="assistant"]'
const PILE = '[data-testid="chat-images"]'
const CARET = '[data-message-text] > [aria-hidden="true"]'
// Text bubbles: the surfaces that are not a pile.
const bubbles = (wrapper: ReturnType<typeof mountReply>) =>
  wrapper.findAll(SURFACE).filter((surface) => !surface.find(PILE).exists())
// The row's parts in order: a text bubble by its text (or its tools), a pile by its pictures.
const parts = (wrapper: ReturnType<typeof mountReply>) =>
  wrapper.findAll(SURFACE).map((part) =>
    part.find(PILE).exists()
      ? `images:${part
          .findAll('img')
          .map((img) => img.attributes('src'))
          .join(',')}`
      : part.find('[data-message-text]').exists()
        ? `text:${part.get('[data-message-text]').text()}`
        : 'tools'
  )

describe('a reply split at its pictures', () => {
  it('shows a reply without top-level pictures in one bubble, as before', () => {
    const wrapper = mountReply({ content: '只有文字。\n\n> ![](attachment:/n2/0)' })
    expect(bubbles(wrapper)).toHaveLength(1)
    expect(wrapper.find(PILE).exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="md-preview"]')).toHaveLength(1)
  })

  it('alternates text bubbles and bare piles in the reply’s order', () => {
    const wrapper = mountReply({
      content: '先看：\n\n![](attachment:/n1/0)\n![](attachment:/n1/1)\n\n再说明。',
    })
    expect(parts(wrapper)).toEqual([
      'text:先看：',
      'images:https://cdn.test/a.png,https://cdn.test/b.png',
      'text:再说明。',
    ])
  })

  it('keeps one message: one sender line, every part a surface of its menu', () => {
    const wrapper = mountReply({ content: 'a\n\n![](attachment:/n1/0)\n\nb' })
    expect(wrapper.findAll('[data-testid="message-sender"]')).toHaveLength(1)
    const surfaces = wrapper.findAll('[data-message-surface="assistant"]')
    expect(surfaces).toHaveLength(3)
    expect(wrapper.findAll(PILE).map((pile) => pile.attributes('data-source'))).toEqual([
      'assistant',
    ])
  })

  it('keeps tools in the first bubble, with the text before the first picture', () => {
    const wrapper = mountReply({
      content: '看这张\n\n![](attachment:/n1/0)\n\n完',
      tool_calls: [{ id: 't1', name: 'Bash', status: 'done', args: { command: 'ls' } }],
    })
    const [first, second, ...rest] = bubbles(wrapper)
    expect(rest).toEqual([])
    expect(first?.find('[data-tool-ids="t1"]').exists()).toBe(true)
    expect(first?.get('[data-message-text]').text()).toBe('看这张')
    expect(second?.find('[data-tool-ids]').exists()).toBe(false)
  })

  it('gives tools a bubble of their own when the reply opens with a picture', () => {
    const wrapper = mountReply({
      content: '![](attachment:/n1/0)\n\n说明',
      tool_calls: [{ id: 't1', name: 'Bash', status: 'done', args: { command: 'ls' } }],
    })
    const first = wrapper.get(SURFACE)
    expect(first.find('[data-tool-ids="t1"]').exists()).toBe(true)
    expect(first.find('[data-message-text]').exists()).toBe(false)
    expect(parts(wrapper)).toEqual(['tools', 'images:https://cdn.test/a.png', 'text:说明'])
  })

  it('draws no empty bubble for a reply that opens with a picture and has no tools', () => {
    const wrapper = mountReply({ content: '![](attachment:/n1/0)\n\n说明' })
    expect(parts(wrapper)).toEqual(['images:https://cdn.test/a.png', 'text:说明'])
  })

  it('stands the caret in the last text only', async () => {
    const wrapper = mountReply({
      content: 'a\n\n![](attachment:/n1/0)\n\nb',
      status: 'streaming',
      streamConnected: true,
    })
    await nextTick()
    const [lead, tail] = bubbles(wrapper)
    expect(lead?.get(CARET).attributes('style')).toContain('display: none')
    expect(tail?.find(CARET).exists()).toBe(true)
  })

  it('keeps the caret in the first bubble while no text follows a picture', () => {
    const wrapper = mountReply({ content: 'a\n\n![](attachment:/n1/0)' })
    expect(parts(wrapper)).toEqual(['text:a', 'images:https://cdn.test/a.png'])
    expect(wrapper.findAll(CARET)).toHaveLength(1)
    expect(bubbles(wrapper)[0]?.find(CARET).exists()).toBe(true)
  })

  it('shows a picture inside the text from its resolved address, in every part', () => {
    const wrapper = mountReply({
      content: '> ![](attachment:/n2/0)\n\n![](attachment:/n1/0)\n\n> ![](attachment:/n2/0)',
    })
    const quoted = wrapper.findAll('[data-message-text] img')
    expect(quoted.map((img) => img.attributes('src'))).toEqual([
      'https://cdn.test/quoted.png',
      'https://cdn.test/quoted.png',
    ])
    expect(quoted[0]!.attributes('data-attachment-ref')).toBe('attachment:/n2/0')
  })

  it('labels a pile picture that is a scaled copy by the original it came from', () => {
    const wrapper = mountReply({
      content: 'x\n\n![](attachment:/n3/0)',
      resolvedAttachments: {
        'attachment:/n3/0': {
          key: 'k3',
          mime: 'image/png',
          url: 'https://cdn.test/copy.png',
          source_ref: 'attachment:/n1/0',
          origin_key: 'o1',
        },
      },
    })
    const img = wrapper.get(`${PILE} img`)
    expect(img.attributes('src')).toBe('https://cdn.test/copy.png')
    expect(img.attributes('data-source-ref')).toBe('attachment:/n1/0')
  })

  it('opens a pile resolved after its stream ended as one of the stream’s own', async () => {
    vi.useFakeTimers()
    let answer: (resolved: Record<string, ResolvedAttachment>) => void = () => {}
    const resolveAttachments = vi.fn(
      () => new Promise<Record<string, ResolvedAttachment>>((resolve) => (answer = resolve))
    )
    const content = '看这张\n\n![](attachment:/n9/0)'
    const wrapper = mountReply(
      { content, status: 'streaming', streamConnected: true },
      { refreshSessionImages: vi.fn(), refreshes: ref(0), resolveAttachments }
    )
    await vi.advanceTimersByTimeAsync(RESOLVE_DEBOUNCE_MS)
    expect(resolveAttachments).toHaveBeenCalledTimes(1)
    expect(wrapper.find(PILE).exists()).toBe(false)

    const message = wrapper.props('message') as Message
    await wrapper.setProps({ message: { ...message, status: 'sent', streamConnected: false } })
    answer({
      'attachment:/n9/0': {
        key: 'k9',
        mime: 'image/png',
        url: 'https://cdn.test/9.png',
        origin_key: 'o9',
      },
    })
    await vi.runOnlyPendingTimersAsync()
    expect(wrapper.get(PILE).attributes('data-live')).toBe('true')
    vi.useRealTimers()
  })

  it('shows a pile of a reply loaded from history as history', () => {
    const wrapper = mountReply({ content: 'x\n\n![](attachment:/n1/0)' })
    expect(wrapper.get(PILE).attributes('data-live')).toBe('false')
  })

  it('leaves the reply’s own text untouched', () => {
    const content = 'a\n\n![](attachment:/n1/0)\n\nb'
    const wrapper = mountReply({ content })
    expect((wrapper.props('message') as Message).content).toBe(content)
  })
})
