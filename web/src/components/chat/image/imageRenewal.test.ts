import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import { ApiClientError } from '@/shared/api/errors'
import {
  createSessionImageRefresh,
  IMAGE_BATCH_MS,
  SESSION_IMAGE_REFRESH_KEY,
} from '@/features/chat/composables/imageRefreshContext'
import type { ResolvedAttachment } from '@/features/chat/wire'
import { IMAGE_LIGHTBOX_KEY } from './imageLightboxContext'
import ChatImages from './ChatImages.vue'
import ComposerImageTray from './ComposerImageTray.vue'
import ImageLightbox from './ImageLightbox.vue'
import MessageUserImages from './MessageUserImages.vue'
import ToolCallImages from '../toolCall/ToolCallImages.vue'

const prefetch = vi.hoisted(() => vi.fn())
const saveImage = vi.hoisted(() => vi.fn())
vi.mock('@/shared/utils/saveImage', () => ({
  saveImage,
  prefersNativeShare: () => false,
  prefetchImageBlob: async (src: string) => {
    prefetch(src)
    return null
  },
}))

const attachment = 'attachment:/preview/0'
const old = 'https://cdn.test/preview?sig=old'
const fresh = 'https://cdn.test/preview?sig=fresh'
const item = {
  src: old,
  ref: attachment,
  sourceRef: 'attachment:/original/2',
  alt: '预览',
  s3Key: 'images/preview',
  originKey: 'o',
  mimeType: 'image/png',
}
const answer = (url: string): Record<string, ResolvedAttachment> => ({
  [attachment]: { key: 'images/preview', mime: 'image/png', url, origin_key: 'o' },
})
function setup() {
  const branch = ref('branch-a')
  const resolve = vi.fn().mockResolvedValue(answer(fresh))
  const reload = vi.fn()
  const open = vi.fn()
  const read = vi.fn().mockRejectedValue(new Error('unavailable'))
  const host = createSessionImageRefresh(() => branch.value, resolve, reload, read)
  const global = {
    stubs: { Teleport: true },
    provide: {
      [SESSION_IMAGE_REFRESH_KEY as symbol]: host,
      [IMAGE_LIGHTBOX_KEY as symbol]: { open },
    },
  }
  return { global, resolve, reload, branch, open, read }
}

const advanceBatch = () => vi.advanceTimersByTimeAsync(IMAGE_BATCH_MS)
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
})
const mounted: VueWrapper[] = []
afterEach(() => {
  mounted.splice(0).forEach((w) => w.unmount())
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('reading attachment bytes after link failure', () => {
  const blob = new Blob(['preview'], { type: 'image/png' })
  beforeEach(() => {
    vi.stubGlobal(
      'URL',
      class extends URL {
        static createObjectURL = vi.fn(() => 'blob:preview')
        static revokeObjectURL = vi.fn()
      }
    )
  })

  it.each([fresh, old])(
    'shares one read after the renewed address %s fails, including saving',
    async (address) => {
      const { global, read, resolve, branch } = setup()
      read.mockResolvedValue(blob)
      resolve.mockResolvedValue(answer(address))
      const pile = mount(ChatImages, { props: { items: [item] }, global })
      const box = mount(ImageLightbox, {
        props: { items: [item], open: true, index: 0, source: 'tool_read' },
        global,
      })
      mounted.push(pile, box)
      const fail = async () => {
        await Promise.all([pile, box].map((w) => w.get('img').trigger('error')))
        await advanceBatch()
      }
      await fail()
      expect(read).not.toHaveBeenCalled()
      expect(box.get('img').attributes('src')).toBe(address)
      prefetch.mockClear()
      await fail()
      expect(read.mock.calls).toEqual([['branch-a', attachment, expect.any(AbortSignal)]])
      expect(URL.createObjectURL).toHaveBeenCalledOnce()
      for (const w of [pile, box]) expect(w.get('img').attributes('src')).toBe('blob:preview')
      expect(prefetch).not.toHaveBeenCalled()
      saveImage.mockResolvedValue('cancelled')
      await box.get('[data-testid="lightbox-save"]').trigger('click')
      expect(saveImage).toHaveBeenCalledWith(
        'blob:preview',
        expect.objectContaining({ preloadedBlob: blob })
      )
      await fail()
      expect(read).toHaveBeenCalledOnce()
      expect(resolve).toHaveBeenCalledOnce()
      branch.value = 'branch-b'
      await advanceBatch()
      expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:preview')
      expect(pile.get('img').attributes('src')).toBe(old)
    }
  )

  it('isolates two refs with one URL and drops late bytes after leaving the branch', async () => {
    const { global, read, resolve, branch } = setup()
    resolve.mockResolvedValue({})
    let finish!: (data: Blob) => void
    read.mockImplementationOnce(
      () =>
        new Promise((done) => {
          finish = done
        })
    )
    const other = { ...item, ref: 'attachment:/preview/1' }
    const pile = mount(ChatImages, { props: { items: [item, other] }, global })
    mounted.push(pile)
    await Promise.all(pile.findAll('img').map((img) => img.trigger('error')))
    await advanceBatch()
    expect(read.mock.calls.map((args) => args[1])).toEqual([attachment, other.ref])
    expect(pile.text()).toContain('图片加载失败')
    branch.value = 'branch-b'
    expect(read.mock.calls[0]?.[2].aborted).toBe(true)
    finish(blob)
    await advanceBatch()
    expect(URL.createObjectURL).not.toHaveBeenCalled()
    expect(pile.findAll('img').map((img) => img.attributes('src'))).toEqual([old, old])
  })

  it('recovers a reference without a URL, including manual retry of undecodable bytes', async () => {
    const { global, read, resolve } = setup()
    resolve.mockResolvedValue({})
    read.mockResolvedValue(blob)
    const pile = mount(ChatImages, { props: { items: [{ ...item, src: '' }] }, global })
    mounted.push(pile)
    await advanceBatch()
    expect(pile.get('img').attributes('src')).toBe('blob:preview')
    await pile.get('img').trigger('error')
    expect(read).toHaveBeenCalledOnce()
    vi.mocked(URL.createObjectURL).mockReturnValueOnce('blob:retry')
    await pile.get('[data-testid="chat-image-refresh"]').trigger('click')
    await advanceBatch()
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:preview')
    expect(pile.get('img').attributes('src')).toBe('blob:retry')
    expect(read).toHaveBeenCalledTimes(2)
    expect(resolve).toHaveBeenCalledTimes(2)
  })

  it('refreshes both the composer tray and its open lightbox after a broken proxy preview', async () => {
    const { global, resolve, read, open } = setup()
    resolve.mockResolvedValueOnce({})
    read.mockResolvedValue(blob)
    const tray = mount(ComposerImageTray, {
      props: {
        images: [{ id: 'q', data: '', size: 0, mimeType: 'image/png', quotedRef: attachment }],
      },
      global,
    })
    mounted.push(tray)
    await advanceBatch()
    expect(tray.get('img').attributes('src')).toBe('blob:preview')
    await tray.get('img').trigger('error')
    await tray.get('[aria-label^="预览"]').trigger('click')
    const request = open.mock.calls[0]?.[0]
    const box = mount(ImageLightbox, { props: { ...request, open: true }, global })
    mounted.push(box)
    expect(box.get('img').attributes('src')).toBe('blob:preview')
    await box.get('img').trigger('error')
    await box.get('[data-testid="lightbox-refresh"]').trigger('click')
    await advanceBatch()
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:preview')
    for (const w of [tray, box]) expect(w.get('img').attributes('src')).toBe(fresh)
    expect(resolve).toHaveBeenCalledTimes(2)
    expect(read).toHaveBeenCalledOnce()
  })

  it('allows manual recovery after a denied renewal without a read from a late sibling', async () => {
    const { global, read, resolve } = setup()
    resolve.mockRejectedValueOnce(
      new ApiClientError({ kind: 'http', status: 404, message: 'not found' })
    )
    const pile = mount(ChatImages, { props: { items: [item] }, global })
    const copy = mount(ChatImages, { props: { items: [item] }, global })
    mounted.push(pile, copy)
    for (const w of [pile, copy]) {
      await w.get('img').trigger('error')
      await advanceBatch()
    }
    expect(read).not.toHaveBeenCalled()
    expect(resolve).toHaveBeenCalledOnce()
    await copy.get('[data-testid="chat-image-refresh"]').trigger('click')
    await advanceBatch()
    for (const w of [pile, copy]) expect(w.get('img').attributes('src')).toBe(fresh)
    expect(resolve).toHaveBeenCalledTimes(2)
  })

  it('allows a new attempt after the content endpoint returned 404', async () => {
    const { global, read, resolve } = setup()
    resolve.mockResolvedValue({})
    read.mockRejectedValueOnce(new ApiClientError({ kind: 'http', status: 404, message: 'gone' }))
    read.mockResolvedValue(blob)
    const pile = mount(ChatImages, { props: { items: [{ ...item, src: '' }] }, global })
    mounted.push(pile)
    await advanceBatch()
    expect(read).toHaveBeenCalledOnce()
    await pile.get('[data-testid="chat-image-refresh"]').trigger('click')
    await advanceBatch()
    expect(read).toHaveBeenCalledTimes(2)
    expect(pile.get('img').attributes('src')).toBe('blob:preview')
  })

  it('does not turn cancellation of a renewal into a content request', async () => {
    const { global, read, resolve } = setup()
    resolve.mockRejectedValue(new DOMException('cancelled', 'AbortError'))
    const pile = mount(ChatImages, { props: { items: [item] }, global })
    mounted.push(pile)
    await pile.get('img').trigger('error')
    await advanceBatch()
    expect(read).not.toHaveBeenCalled()
  })
})

describe('renewing visible branch images', () => {
  it('shares one lookup across a pile, Read tile, quoted thumbnail and open lightbox', async () => {
    const { global, resolve, reload, open } = setup()
    const pile = mount(ChatImages, { props: { items: [item] }, global })
    const tool = mount(ToolCallImages, {
      props: { images: [old], imageItems: [item], label: 'Read' },
      global,
    })
    const quote = mount(MessageUserImages, {
      props: {
        attachments: [
          { url: old, data: '', mimeType: 'image/png', ref: attachment, quotedRef: item.sourceRef },
        ],
      },
      global,
    })
    const box = mount(ImageLightbox, {
      props: { items: [item], open: true, index: 0, source: 'tool_read' },
      global,
    })
    mounted.push(pile, tool, quote, box)
    await Promise.all([pile, tool, quote, box].map((w) => w.get('img').trigger('error')))
    await advanceBatch()
    expect(resolve.mock.calls).toEqual([['branch-a', [attachment]]])
    expect(reload).not.toHaveBeenCalled()
    for (const w of [pile, tool, quote, box]) expect(w.get('img').attributes('src')).toBe(fresh)
    await tool.get('button').trigger('click')
    expect(open.mock.calls[0]?.[0].items()).toEqual([{ ...item, src: fresh }])
    expect(item.src).toBe(old)
  })

  it.each([fresh, old])(
    'renews %s again after a successful load, but never loops on persistent errors',
    async (firstUrl) => {
      const later = () => vi.setSystemTime(Date.now() + 5 * 60_000)
      const { global, resolve } = setup()
      const secondUrl = 'https://cdn.test/preview?sig=second'
      resolve.mockResolvedValueOnce(answer(firstUrl)).mockResolvedValue(answer(secondUrl))
      const pile = mount(ChatImages, { props: { items: [item] }, global })
      mounted.push(pile)
      await pile.get('img').trigger('error')
      await advanceBatch()
      expect(pile.get('img').attributes('src')).toBe(firstUrl)
      await pile.get('img').trigger('load')

      // A different copy failing in the same burst must not trigger another lookup.
      const tool = mount(ToolCallImages, {
        props: { images: [old], imageItems: [item], label: 'Read' },
        global,
      })
      mounted.push(tool)
      await tool.get('img').trigger('error')
      await advanceBatch()
      expect(resolve).toHaveBeenCalledTimes(1)

      // A newly opened lightbox may need another signature long after the row loaded.
      later()
      const box = mount(ImageLightbox, {
        props: { items: [item], open: true, index: 0, source: 'tool_read' },
        global,
      })
      mounted.push(box)
      expect(box.get('img').attributes('src')).toBe(firstUrl)
      await Promise.all([pile, box].map((w) => w.get('img').trigger('error')))
      await advanceBatch()
      expect(resolve).toHaveBeenCalledTimes(2)
      for (const w of [pile, box]) expect(w.get('img').attributes('src')).toBe(secondUrl)

      // A request that takes minutes to fail still isn't a successful load.
      later()
      await Promise.all([pile, box].map((w) => w.get('img').trigger('error')))
      await advanceBatch()
      expect(resolve).toHaveBeenCalledTimes(2)
      expect(pile.find('[data-testid="chat-image-refresh"]').exists()).toBe(true)
      expect(box.find('[data-testid="lightbox-refresh"]').exists()).toBe(true)
    }
  )

  it('remounts even a byte-identical URL once, then waits for manual retry', async () => {
    const { global, resolve } = setup()
    resolve.mockResolvedValueOnce(answer(old))
    const pile = mount(ChatImages, { props: { items: [item] }, global })
    mounted.push(pile)
    const first = pile.get('img')
    await first.trigger('error')
    await advanceBatch()
    expect(pile.get('img').element).not.toBe(first.element)
    expect(pile.get('img').attributes('src')).toBe(old)
    await pile.get('img').trigger('error')
    await advanceBatch()
    expect(resolve).toHaveBeenCalledTimes(1)
    expect(pile.text()).toContain('图片加载失败')
    await pile.get('[data-testid="chat-image-refresh"]').trigger('click')
    await advanceBatch()
    expect(pile.get('img').attributes('src')).toBe(fresh)
  })

  it.each([old, fresh])(
    'keeps the newer cold-start DOM and prefetch when renewal returns %s',
    async (returned) => {
      const { global, resolve } = setup()
      let finish!: (value: ReturnType<typeof answer>) => void
      resolve.mockImplementationOnce(
        () =>
          new Promise((done) => {
            finish = done
          })
      )
      const pile = mount(ChatImages, { props: { items: [item] }, global })
      mounted.push(pile)
      await pile.get('img').trigger('error')
      await advanceBatch()
      const items = [{ ...item, src: fresh }]
      await pile.setProps({ items })
      prefetch.mockClear()
      const box = mount(ImageLightbox, {
        props: { items, open: true, index: 0, source: 'tool_read' },
        global,
      })
      mounted.push(box)
      const thumbnail = pile.get('img').element
      const fullSize = box.get('img').element
      expect(prefetch.mock.calls).toEqual([[fresh]])
      finish(answer(returned))
      await advanceBatch()
      expect(pile.get('img').attributes('src')).toBe(fresh)
      expect(pile.get('img').element).toBe(thumbnail)
      expect(box.get('img').element).toBe(fullSize)
      expect(prefetch.mock.calls).toEqual([[fresh]])
    }
  )

  it('ignores a late map branch response even for the same ref and URL', async () => {
    const { global, resolve, branch } = setup()
    let finish!: (value: ReturnType<typeof answer>) => void
    resolve.mockImplementationOnce(
      () =>
        new Promise((done) => {
          finish = done
        })
    )
    const pile = mount(ChatImages, { props: { items: [item], conversationId: 'entry' }, global })
    mounted.push(pile)
    await pile.get('img').trigger('error')
    await advanceBatch()
    branch.value = 'branch-b'
    await advanceBatch()
    await pile.get('img').trigger('error')
    await advanceBatch()
    finish(answer('https://cdn.test/wrong-branch'))
    await advanceBatch()
    expect(pile.get('img').attributes('src')).toBe(fresh)
    expect(resolve.mock.calls).toEqual([
      ['branch-a', [attachment]],
      ['branch-b', [attachment]],
    ])
  })

  it.each(['empty', 'offline'])(
    'remounts the original same-origin URL after an %s manual lookup',
    async (outcome) => {
      const { global, resolve, reload } = setup()
      const address = '/api/blob/preview'
      resolve.mockResolvedValueOnce({})
      if (outcome === 'offline') resolve.mockRejectedValueOnce(new Error('offline'))
      else resolve.mockResolvedValueOnce({})
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      try {
        const pile = mount(ChatImages, { props: { items: [{ ...item, src: address }] }, global })
        mounted.push(pile)
        const first = pile.get('img')
        await first.trigger('error')
        await advanceBatch()
        await pile.get('[data-testid="chat-image-refresh"]').trigger('click')
        await flushPromises()
        const retry = pile.get('img')
        expect(retry.element).not.toBe(first.element)
        expect(retry.attributes('src')).toBe(address)
        await retry.trigger('error')
        await advanceBatch()
        expect(resolve).toHaveBeenCalledTimes(2)
        expect(reload).not.toHaveBeenCalled()
        expect(pile.text()).toContain('图片加载失败')
      } finally {
        warn.mockRestore()
      }
    }
  )

  it('keeps a newer history URL after an empty lookup, including remount and manual retry', async () => {
    const { global, resolve } = setup()
    const pile = mount(ChatImages, { props: { items: [item] }, global })
    mounted.push(pile)
    await pile.get('img').trigger('error')
    await advanceBatch()
    expect(pile.get('img').attributes('src')).toBe(fresh)
    resolve.mockResolvedValue({})
    const latest = '/api/blob/latest'
    const items = [{ ...item, src: latest }]
    await pile.setProps({ items })
    await pile.get('img').trigger('error')
    await advanceBatch()
    const copy = mount(ChatImages, { props: { items }, global })
    mounted.push(copy)
    expect(copy.get('img').attributes('src')).toBe(latest)
    await pile.get('[data-testid="chat-image-refresh"]').trigger('click')
    await flushPromises()
    expect(pile.get('img').attributes('src')).toBe(latest)
  })

  it('recovers a pending quote and a failed tool thumbnail when manual signing returns nothing', async () => {
    const { global, resolve, open, reload } = setup()
    resolve.mockResolvedValue({})
    const tray = mount(ComposerImageTray, {
      props: {
        images: [
          {
            id: 'q',
            data: '',
            size: 0,
            mimeType: 'image/png',
            previewUrl: old,
            quotedRef: attachment,
          },
        ],
      },
      global,
    })
    const tool = mount(ToolCallImages, {
      props: { images: [old], imageItems: [item], label: 'Read' },
      global,
    })
    mounted.push(tray, tool)
    await tray.get('img').trigger('error')
    await tool.get('img').trigger('error')
    await advanceBatch()
    await tray.get('[aria-label^="预览"]').trigger('click')
    const request = open.mock.calls[0]?.[0]
    expect(request.items[0].ref).toBe(attachment)
    const box = mount(ImageLightbox, { props: { ...request, open: true }, global })
    mounted.push(box)
    await box.get('img').trigger('error')
    await box.get('[data-testid="lightbox-refresh"]').trigger('click')
    await flushPromises()
    for (const w of [box, tool, tray]) expect(w.get('img').attributes('src')).toBe(old)
    expect(resolve).toHaveBeenCalledTimes(2)
    expect(reload).not.toHaveBeenCalled()
  })

  it('ignores events from a departing lightbox image after navigating or closing', async () => {
    const { global, resolve } = setup()
    const box = mount(ImageLightbox, {
      props: {
        items: [item, { ...item, ref: 'attachment:/n/1', src: fresh }],
        index: 0,
        open: true,
        source: 'user',
      },
      global,
    })
    mounted.push(box)
    const first = box.get('img')
    await box.setProps({ index: 1 })
    await first.trigger('error')
    const second = box.get('img')
    expect(second.attributes('src')).toBe(fresh)
    await box.setProps({ open: false })
    await second.trigger('error')
    await advanceBatch()
    expect(resolve).not.toHaveBeenCalled()
  })

  it('ignores a late error on a removed quote after its neighbour takes the same position', async () => {
    const { global, resolve } = setup()
    const quote = {
      id: 'q',
      data: '',
      size: 0,
      mimeType: 'image/png',
      previewUrl: old,
      quotedRef: attachment,
    }
    const next = { ...quote, id: 'other', quotedRef: 'attachment:/n/1', previewUrl: fresh }
    const tray = mount(ComposerImageTray, { props: { images: [quote, next] }, global })
    mounted.push(tray)
    const removed = tray.get('img')
    await tray.setProps({ images: [next] })
    await removed.trigger('error')
    await advanceBatch()
    expect(resolve).not.toHaveBeenCalled()
    expect(tray.get('img').attributes('src')).toBe(fresh)
  })

  it('rearms a failed lookup when a second copy loads the original source', async () => {
    const { global, resolve } = setup()
    resolve.mockResolvedValueOnce({})
    const first = mount(ChatImages, { props: { items: [item] }, global })
    const second = mount(ChatImages, { props: { items: [item] }, global })
    mounted.push(first, second)
    await first.get('img').trigger('error')
    await advanceBatch()
    expect(first.text()).toContain('图片加载失败')
    const success = second.get('img').element
    await second.get('img').trigger('load')
    expect(first.get('img').attributes('src')).toBe(old)
    expect(second.get('img').element).toBe(success)
    vi.setSystemTime(Date.now() + 60_000)
    await second.get('img').trigger('error')
    await advanceBatch()
    expect(resolve).toHaveBeenCalledTimes(2)
    for (const w of [first, second]) expect(w.get('img').attributes('src')).toBe(fresh)
  })

  it('batches failures in separate tasks per branch and delivers only the corresponding URLs', async () => {
    const another = { ...item, ref: 'attachment:/preview/1' }
    const resolve = vi.fn(async (id: string, refs: readonly string[]) =>
      Object.fromEntries(
        refs.map((ref) => [
          ref,
          {
            key: 'k',
            mime: 'image/png',
            origin_key: 'o',
            url: `https://cdn.test/${id}/${ref.slice(-1)}`,
          },
        ])
      )
    )
    const host = createSessionImageRefresh((id) => id ?? 'a', resolve, vi.fn())
    const global = { provide: { [SESSION_IMAGE_REFRESH_KEY as symbol]: host } }
    const first = mount(ChatImages, {
      props: { items: [item, another], conversationId: 'a' },
      global,
    })
    const second = mount(ChatImages, { props: { items: [item], conversationId: 'b' }, global })
    mounted.push(first, second)
    const [one, two] = first.findAll('img')
    if (!one || !two) throw new Error('Expected both thumbnails')
    await one.trigger('error')
    await vi.advanceTimersByTimeAsync(5)
    await second.get('img').trigger('error')
    await two.trigger('error')
    expect(resolve).not.toHaveBeenCalled()
    await advanceBatch()
    expect(resolve.mock.calls).toEqual([
      ['a', [item.ref, another.ref]],
      ['b', [item.ref]],
    ])
    expect(first.findAll('img').map((img) => img.attributes('src'))).toEqual([
      'https://cdn.test/a/0',
      'https://cdn.test/a/1',
    ])
    expect(second.get('img').attributes('src')).toBe('https://cdn.test/b/0')
  })

  it('retains the pending batch and loaded preview when the view changes on the same branch', async () => {
    const view = ref({ session: 'branch-a' })
    const resolve = vi.fn().mockResolvedValue(answer(fresh))
    const host = createSessionImageRefresh(() => view.value.session, resolve, vi.fn())
    const global = { provide: { [SESSION_IMAGE_REFRESH_KEY as symbol]: host } }
    const pile = mount(ChatImages, { props: { items: [item] }, global })
    mounted.push(pile)
    await pile.get('img').trigger('error')
    view.value = { session: 'branch-a' }
    await advanceBatch()
    const renewed = pile.get('img')
    expect(renewed.attributes('src')).toBe(fresh)
    view.value = { session: 'branch-a' }
    await advanceBatch()
    expect(pile.get('img').element).toBe(renewed.element)
    expect(pile.get('img').attributes('src')).toBe(fresh)
    expect(resolve).toHaveBeenCalledOnce()
  })

  it('drops a queued renewal if the visible branch changed before dispatch', async () => {
    const { global, resolve, branch } = setup()
    const pile = mount(ChatImages, { props: { items: [item] }, global })
    mounted.push(pile)
    await pile.get('img').trigger('error')
    branch.value = 'branch-b'
    await advanceBatch()
    expect(resolve).not.toHaveBeenCalled()
    expect(pile.get('img').attributes('src')).toBe(old)
  })

  it.each(['blob:local', 'data:image/png;base64,YQ=='])(
    'retries local %s without server work',
    async (src) => {
      const { global, resolve, reload } = setup()
      const pile = mount(ChatImages, { props: { items: [{ ...item, src }] }, global })
      mounted.push(pile)
      await pile.get('img').trigger('error')
      await pile.get('[data-testid="chat-image-refresh"]').trigger('click')
      expect(pile.get('img').attributes('src')).toBe(src)
      expect(resolve).not.toHaveBeenCalled()
      expect(reload).not.toHaveBeenCalled()
    }
  )
})
