import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { computed, defineComponent, h, nextTick, ref, type Ref } from 'vue'
import type { Message } from '@/features/chat/types'
import type { ResolvedAttachment } from '@/features/chat/wire'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import {
  createSessionImageRefresh,
  SESSION_IMAGE_REFRESH_KEY,
  type SessionImageRefreshHost,
} from '@/features/chat/composables/imageRefreshContext'
import { BRANCH_ATTACHMENTS_KEY } from '../image/branchAttachments'
import { RESOLVE_DEBOUNCE_MS, useMarkdownAttachments } from './useMarkdownAttachments'

const resolved = (url: string, extra: Partial<ResolvedAttachment> = {}): ResolvedAttachment => ({
  key: `k-${url}`,
  mime: 'image/png',
  url,
  origin_key: `o-${url}`,
  ...extra,
})

function setup(options: {
  markdown: string
  own?: Record<string, ResolvedAttachment>
  branch?: Record<string, MessageImageItem>
  host?: Partial<SessionImageRefreshHost> | null
}) {
  const markdown = ref(options.markdown)
  const message: Ref<Message> = ref({
    id: 'm-1',
    conversationId: 'c-1',
    role: 'assistant',
    content: options.markdown,
    timestamp: 0,
    ...(options.own ? { resolvedAttachments: options.own } : {}),
  })
  const resolveAttachments =
    options.host?.resolveAttachments ??
    vi.fn(async () => ({}) as Record<string, ResolvedAttachment>)
  const host =
    options.host === null
      ? undefined
      : createSessionImageRefresh((id) => id ?? undefined, resolveAttachments, vi.fn())
  let api!: ReturnType<typeof useMarkdownAttachments>
  const wrapper = mount(
    defineComponent({
      setup() {
        api = useMarkdownAttachments({ markdown, message })
        return () => h('div')
      },
    }),
    {
      global: {
        provide: {
          [BRANCH_ATTACHMENTS_KEY as symbol]: computed(
            () => new Map(Object.entries(options.branch ?? {}))
          ),
          ...(host ? { [SESSION_IMAGE_REFRESH_KEY as symbol]: host } : {}),
        },
      },
    }
  )
  const pile = () => {
    const segment = api.segments.value.find((s) => s.kind === 'images')
    return segment?.kind === 'images' ? api.imagesOf(segment.images) : []
  }
  return {
    api,
    markdown,
    message,
    wrapper,
    pile,
    resolveAttachments,
    host,
  }
}

const settle = async () => {
  await vi.advanceTimersByTimeAsync(RESOLVE_DEBOUNCE_MS)
  await vi.runAllTimersAsync()
}

describe('useMarkdownAttachments', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it("shows a picture from the reply's own resolved attachments first", async () => {
    const { pile, resolveAttachments } = setup({
      markdown: '![猫](attachment:/n1/0)',
      own: { 'attachment:/n1/0': resolved('https://own.test/a.png') },
      branch: { 'attachment:/n1/0': { src: 'https://branch.test/a.png', ref: 'attachment:/n1/0' } },
    })
    expect(pile()).toEqual([
      {
        src: 'https://own.test/a.png',
        mimeType: 'image/png',
        s3Key: 'k-https://own.test/a.png',
        ref: 'attachment:/n1/0',
        originKey: 'o-https://own.test/a.png',
        alt: '猫',
      },
    ])
    await settle()
    expect(resolveAttachments).not.toHaveBeenCalled()
  })

  it("falls back to the branch's images on the page, without asking", async () => {
    const item = { src: 'https://branch.test/a.png', ref: 'attachment:/n1/0' }
    const { pile, resolveAttachments } = setup({
      markdown: '![](attachment:/n1/0)',
      branch: { 'attachment:/n1/0': item },
    })
    expect(pile()).toEqual([item])
    await settle()
    expect(resolveAttachments).not.toHaveBeenCalled()
  })

  it('asks the server once, in one batch, for the references it cannot show yet', async () => {
    const resolveAttachments = vi.fn(async () => ({
      'attachment:/n1/0': resolved('https://srv.test/a.png', {
        source_ref: 'attachment:/n0/1',
      }),
      'attachment:/n2/0': resolved('https://srv.test/b.png'),
    }))
    const { pile, api } = setup({
      markdown: '![](attachment:/n1/0)\n\n> ![](attachment:/n2/0)',
      host: { resolveAttachments },
    })
    // Still being asked: left out of the pile, not shown as unavailable.
    expect(pile()).toEqual([])
    await settle()
    expect(resolveAttachments).toHaveBeenCalledTimes(1)
    expect(resolveAttachments).toHaveBeenCalledWith('c-1', ['attachment:/n2/0', 'attachment:/n1/0'])
    expect(pile()).toMatchObject([
      { src: 'https://srv.test/a.png', ref: 'attachment:/n1/0', sourceRef: 'attachment:/n0/1' },
    ])
    expect(api.sanitize.resolveAttachmentSrc?.('attachment:/n2/0')).toBe('https://srv.test/b.png')
  })

  it('shows a desktop picture from its inline bytes', async () => {
    const { pile } = setup({
      markdown: '![](attachment:/n1/0)',
      own: {
        'attachment:/n1/0': { key: 'k', mime: 'image/webp', data: 'AAAA', origin_key: 'o' },
      },
    })
    expect(pile()[0]?.src).toBe('data:image/webp;base64,AAAA')
  })

  it('shows a reference the server has nothing for as unavailable, and asks no more', async () => {
    const { pile, resolveAttachments, markdown } = setup({ markdown: '![x](attachment:/n9/0)' })
    await settle()
    expect(pile()).toEqual([{ src: '', ref: 'attachment:/n9/0', alt: 'x' }])
    markdown.value = '![x](attachment:/n9/0)\n\n更多文字'
    await settle()
    expect(resolveAttachments).toHaveBeenCalledTimes(1)
  })

  it('shows references as unavailable when asking fails, and says so', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const { pile } = setup({
      markdown: '![](attachment:/n1/0)',
      host: { resolveAttachments: vi.fn(async () => Promise.reject(new Error('offline'))) },
    })
    await settle()
    expect(pile()).toEqual([{ src: '', ref: 'attachment:/n1/0' }])
    expect(warn).toHaveBeenCalled()
    warn.mockRestore()
  })

  it('asks again at a refresh for what failed, while a stream keeps the history unread', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const resolveAttachments = vi
      .fn()
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValue({ 'attachment:/n1/0': resolved('https://srv.test/a.png') })
    const { pile, host } = setup({
      markdown: '![](attachment:/n1/0)',
      host: { resolveAttachments },
    })
    await settle()
    expect(pile()).toEqual([{ src: '', ref: 'attachment:/n1/0' }])

    if (!host) throw new Error('Missing attachment host')
    await host.renew('c-1', 'attachment:/n1/0', '', true)
    await settle()
    expect(resolveAttachments).toHaveBeenCalledTimes(2)
    expect(pile()).toMatchObject([{ src: 'https://srv.test/a.png', ref: 'attachment:/n1/0' }])
    warn.mockRestore()
  })

  it('asks again at a refresh only for what the page does not hold', async () => {
    const resolveAttachments = vi.fn(async (_id: unknown, _refs: readonly string[]) => ({
      'attachment:/n2/0': resolved('https://srv.test/b.png'),
    }))
    const { host } = setup({
      markdown: '![](attachment:/n1/0)\n\n![](attachment:/n2/0)',
      own: { 'attachment:/n1/0': resolved('https://own.test/a.png') },
      host: { resolveAttachments },
    })
    await settle()
    if (!host) throw new Error('Missing attachment host')
    await host.renew('c-1', 'attachment:/n2/0', 'https://srv.test/b.png', true)
    await settle()
    expect(resolveAttachments.mock.calls.map((call) => call[1])).toEqual([
      ['attachment:/n2/0'],
      ['attachment:/n2/0'],
    ])
  })

  it('keeps the piles of a reply watched as it streamed live once it ends', async () => {
    const { api, message } = setup({ markdown: '![](attachment:/n1/0)' })
    expect(api.live.value).toBe(false)
    message.value = { ...message.value, status: 'streaming' }
    await nextTick()
    expect(api.live.value).toBe(true)
    message.value = { ...message.value, status: 'sent' }
    await nextTick()
    // A picture resolved after the end still arrives as the stream's would.
    expect(api.live.value).toBe(true)
  })

  it('with nowhere to ask, shows what it cannot resolve as unavailable at once', () => {
    const { pile } = setup({ markdown: '![](attachment:/n1/0)', host: null })
    expect(pile()).toEqual([{ src: '', ref: 'attachment:/n1/0' }])
  })

  it('asks only for new references as a streamed reply names them', async () => {
    const resolveAttachments = vi.fn(async (_id: unknown, refs: readonly string[]) =>
      Object.fromEntries(refs.map((ref) => [ref, resolved(`https://srv.test/${ref.slice(-4)}`)]))
    )
    const { markdown } = setup({ markdown: '![](attachment:/n1/0)', host: { resolveAttachments } })
    await settle()
    markdown.value = '![](attachment:/n1/0)\n\n再看 ![](attachment:/n1/1)'
    await settle()
    expect(resolveAttachments.mock.calls.map((call) => call[1])).toEqual([
      ['attachment:/n1/0'],
      ['attachment:/n1/1'],
    ])
  })

  it('versions the text by what its inner pictures show from, not by its piles', async () => {
    const own: Record<string, ResolvedAttachment> = {}
    const { api, message } = setup({
      markdown: '> ![](attachment:/n1/0)\n\n![](attachment:/n1/1)',
      own,
    })
    const before = api.textVersion.value
    message.value = {
      ...message.value,
      resolvedAttachments: { 'attachment:/n1/1': resolved('https://srv.test/pile.png') },
    }
    expect(api.textVersion.value).toBe(before)
    message.value = {
      ...message.value,
      resolvedAttachments: { 'attachment:/n1/0': resolved('https://srv.test/quote.png') },
    }
    expect(api.textVersion.value).not.toBe(before)
  })
})
