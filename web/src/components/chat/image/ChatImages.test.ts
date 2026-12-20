import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, ref } from 'vue'
import ChatImages from './ChatImages.vue'
import { provideLatestTurn, provideMessageTurn } from './imageFold'
import { MAX_SHOWN_RATIO } from './imageShape'
import { resetLiveImages } from './liveImagePreload'
import type { TurnRow } from '@/features/chat/utils/turns'
import { provideRetainedRow, provideRetainedStateStore } from '../retainedState'
import { detachFromBottomKey } from '../messageBubble/useStickToBottom'
import { IMAGE_LIGHTBOX_KEY, type ImageLightboxHost } from './imageLightboxContext'
import {
  IMAGE_REFERENCE_KEY,
  type ImageReferenceHost,
} from '@/features/chat/composables/useImageReference'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import {
  SESSION_IMAGE_REFRESH_KEY,
  createSessionImageRefresh,
} from '@/features/chat/composables/imageRefreshContext'

let wrapper: VueWrapper | undefined
afterEach(() => wrapper?.unmount())

describe('ChatImages', () => {
  it('renders a single image uncropped with lazy/async loading and opens the lightbox on click', async () => {
    const open = vi.fn()
    const lightbox: ImageLightboxHost = { open }
    wrapper = mount(ChatImages, {
      props: {
        items: [
          {
            src: 'https://signed.example.test/one.png',
            s3Key: 'images/generated/one.png',
            mimeType: 'image/png',
            ref: 'attachment:/msg-1/0',
          },
        ],
        source: 'assistant',
        conversationId: 'branch-1',
      },
      global: {
        provide: { [IMAGE_LIGHTBOX_KEY as symbol]: lightbox },
      },
    })

    expect(wrapper.find('[data-testid="chat-image-list"]').exists()).toBe(true)
    const img = wrapper.get('img')
    expect(img.attributes('loading')).toBe('lazy')
    expect(img.attributes('decoding')).toBe('async')
    expect(wrapper.find('[data-testid="chat-image-toggle"]').exists()).toBe(false)

    await wrapper.get('button').trigger('click')
    expect(open).toHaveBeenCalledWith(
      expect.objectContaining({
        index: 0,
        source: 'assistant',
        conversationId: 'branch-1',
      })
    )
    const openArg = open.mock.calls[0]?.[0] as { items: () => Array<{ src: string }> }
    expect(typeof openArg.items).toBe('function')
    expect(openArg.items()[0]?.src).toBe('https://signed.example.test/one.png')
  })

  it('renders generating skeletons at the size and ratio their images will land at, converging as images arrive', async () => {
    wrapper = mount(ChatImages, {
      props: {
        items: [],
        isStreaming: true,
        expectGenerating: true,
        generatingParams: { aspect_ratio: '16:9', n: 3 },
      },
    })

    const skeletons = wrapper.findAll('[data-testid="chat-image-skeleton"]')
    expect(skeletons).toHaveLength(3)
    const style = (skeletons[0]?.element as HTMLElement).style
    expect(Number(style.getPropertyValue('--shown-ratio'))).toBeCloseTo(16 / 9)
    // Placeholders are no fold candidates: the fold appears only once the images are in.
    expect(wrapper.find('[data-testid="chat-image-toggle"]').exists()).toBe(false)

    await wrapper.setProps({
      items: [{ src: 'https://signed.example.test/p1.png' }],
    })
    expect(wrapper.findAll('[data-testid="chat-image-skeleton"]')).toHaveLength(2)
    expect(wrapper.findAll('img')).toHaveLength(1)

    await wrapper.setProps({ isStreaming: false })
    expect(wrapper.findAll('[data-testid="chat-image-skeleton"]')).toHaveLength(0)
  })

  it('words the count of history images omitted for size limits', () => {
    wrapper = mount(ChatImages, { props: { items: [], imageGen: { oversized_count: 2 } } })
    const notice = wrapper.get('[data-testid="chat-image-notice"]').text()
    expect(notice).toBe('本轮有 2 张历史图片因大小限制未发送给模型')
    expect(notice).not.toContain('10 MiB')
    expect(notice).not.toContain('引用')
  })

  it('shows neutral shortfall copy when fewer images return than requested', () => {
    wrapper = mount(ChatImages, {
      props: {
        items: [
          { src: 'https://signed.example.test/1.png' },
          { src: 'https://signed.example.test/2.png' },
        ],
        isStreaming: false,
        imageGen: { requested_count: 4 },
      },
    })

    const notice = wrapper.get('[data-testid="chat-image-notice"]')
    expect(notice.text()).toBe('实际生成 2 / 4 张')
    expect(notice.text()).not.toContain('安全审核')
  })

  it('counts every image the call made when it shows only some of them', () => {
    const shown = [{ src: 'https://signed.example.test/2.png' }]
    wrapper = mount(ChatImages, {
      props: { items: shown, generatedCount: 2, imageGen: { requested_count: 2 } },
    })
    // One picture shows above in an earlier tool: the call still made both.
    expect(wrapper.find('[data-testid="chat-image-notice"]').exists()).toBe(false)
    expect(wrapper.findAll('img')).toHaveLength(1)

    wrapper.unmount()
    wrapper = mount(ChatImages, {
      props: { items: shown, generatedCount: 2, imageGen: { requested_count: 4 } },
    })
    expect(wrapper.get('[data-testid="chat-image-notice"]').text()).toBe('实际生成 2 / 4 张')
  })

  it('holds no placeholder for an image the call made but does not show', () => {
    wrapper = mount(ChatImages, {
      props: {
        items: [{ src: 'https://signed.example.test/2.png' }],
        generatedCount: 2,
        isStreaming: true,
        expectGenerating: true,
        generatingParams: { n: 3 },
      },
    })
    expect(wrapper.findAll('[data-testid="chat-image-skeleton"]')).toHaveLength(1)
  })

  it('recovers an unsigned history image on manual retry when automatic renewal returned nothing', async () => {
    const refreshSessionImages = vi.fn().mockResolvedValue(undefined)
    const resolve = vi
      .fn()
      .mockResolvedValueOnce({})
      .mockResolvedValue({
        'attachment:/node-1/0': {
          url: 'https://cdn.test/fresh.png',
          mime: 'image/png',
          key: 'images/unsigned.png',
          origin_key: 'o',
        },
      })
    const refreshHost = createSessionImageRefresh(
      (id) => id ?? undefined,
      resolve,
      refreshSessionImages
    )

    wrapper = mount(ChatImages, {
      props: {
        items: [{ src: '', s3Key: 'images/unsigned.png', ref: 'attachment:/node-1/0' }],
        conversationId: 'branch-77',
      },
      global: {
        provide: { [SESSION_IMAGE_REFRESH_KEY as symbol]: refreshHost },
      },
    })

    expect(wrapper.find('img').exists()).toBe(false)
    await vi.waitFor(() =>
      expect(resolve).toHaveBeenCalledWith('branch-77', ['attachment:/node-1/0'])
    )
    await wrapper.get('[data-testid="chat-image-refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('img').attributes('src')).toBe('https://cdn.test/fresh.png')
    expect(refreshSessionImages).not.toHaveBeenCalled()
  })

  it('keeps explicit history refresh for a legacy link without a reference', async () => {
    const refreshSessionImages = vi.fn().mockResolvedValue(undefined)
    const refreshHost = createSessionImageRefresh(
      (id) => id ?? undefined,
      vi.fn(),
      refreshSessionImages
    )

    wrapper = mount(ChatImages, {
      props: {
        items: [{ src: 'https://signed.example.test/expired.png', s3Key: 'images/a.png' }],
        conversationId: 'branch-42',
      },
      global: {
        provide: { [SESSION_IMAGE_REFRESH_KEY as symbol]: refreshHost },
      },
    })

    await wrapper.get('img').trigger('error')
    const refreshBtn = wrapper.get('[data-testid="chat-image-refresh"]')
    expect(wrapper.text()).toContain('图片加载失败')

    await refreshBtn.trigger('click')
    expect(refreshSessionImages).toHaveBeenCalledWith('branch-42')
  })
})

const pictures = (n: number) =>
  Array.from({ length: n }, (_, i) => ({ src: `https://signed.example.test/${i}.png` }))

// A chat card with one message row, wired the way ChatCard and MessageBubble wire it.
// Two turns: u1 → a1, then u2 → a2. Only u2 and a2 belong to the latest turn.
const conversation: TurnRow[] = [
  { id: 'u1', role: 'user' },
  { id: 'a1', role: 'assistant' },
  { id: 'u2', role: 'user' },
  { id: 'a2', role: 'assistant' },
]

function mountInTurn(opts: { messageId: string; count?: number }) {
  const shown = ref(true)
  const Row = defineComponent({
    setup() {
      provideRetainedRow('row-1')
      provideMessageTurn(() => opts.messageId)
      return () => h(ChatImages, { items: pictures(opts.count ?? 4) })
    },
  })
  const Card = defineComponent({
    setup() {
      provideRetainedStateStore()
      provideLatestTurn(
        () => conversation,
        () => false
      )
      return () => (shown.value ? h(Row) : null)
    },
  })
  return { wrapper: mount(Card), shown }
}

// Piled: the pile takes a click (a layer over it) and the toggle says 展开.
const piled = (w: VueWrapper) => w.find('[data-testid="chat-image-pile"]').exists()

describe('ChatImages: several images', () => {
  it('stacks up to three images one under another, each whole, with no fold control', () => {
    wrapper = mount(ChatImages, { props: { items: pictures(3) } })
    expect(wrapper.findAll('img')).toHaveLength(3)
    expect(wrapper.find('[data-testid="chat-image-toggle"]').exists()).toBe(false)
    expect(piled(wrapper)).toBe(false)
  })

  it('puts one toggle beside the first picture, first in the tab order, named for what it does', async () => {
    const images = mount(ChatImages, { props: { items: pictures(4) } })
    wrapper = images
    const list = images.get('[data-testid="chat-image-list"]')
    const toggle = () => images.get('[data-testid="chat-image-toggle"]')
    // Before every picture in the DOM; the layout sets it beside the first.
    expect(list.element.firstElementChild).toBe(toggle().element)
    expect(toggle().attributes('data-share-ui')).toBe('true')
    expect(toggle().text()).toBe('叠起')
    expect(toggle().attributes('aria-expanded')).toBe('true')
    expect(toggle().attributes('aria-label')).toBe('叠起 4 张图片')

    await toggle().trigger('click')
    expect(piled(images)).toBe(true)
    expect(toggle().text()).toBe('展开')
    expect(toggle().attributes('aria-expanded')).toBe('false')
    expect(toggle().attributes('aria-label')).toBe('展开 4 张图片')

    await toggle().trigger('click')
    expect(piled(images)).toBe(false)
    expect(toggle().text()).toBe('叠起')
  })

  it('keeps the toggle’s place while the pictures generate, and shows it once they all land', async () => {
    const images = mount(ChatImages, {
      props: { items: [], isStreaming: true, expectGenerating: true, generatingParams: { n: 4 } },
    })
    wrapper = images
    const toggle = () => images.get('[data-testid="chat-image-toggle"]')
    // Its column is laid out from the first placeholder, so no picture shrinks for it later.
    expect(toggle().classes()).toContain('is-waiting')
    expect(toggle().attributes('inert')).toBeDefined()
    expect(images.findAll('[data-testid="chat-image-skeleton"]')[0]?.classes()).toContain('is-lead')

    await images.setProps({ items: pictures(4), isStreaming: false })
    expect(toggle().classes()).not.toContain('is-waiting')
    expect(toggle().attributes('inert')).toBeUndefined()
    expect(images.findAll('[data-testid="chat-image"]')[0]?.classes()).toContain('is-lead')
  })

  it('keeps its click to itself', async () => {
    const outer = document.createElement('div')
    const heard = vi.fn()
    outer.addEventListener('click', heard)
    document.body.append(outer)
    wrapper = mount(ChatImages, { props: { items: pictures(4) }, attachTo: outer })
    await wrapper.get('[data-testid="chat-image-toggle"]').trigger('click')
    await wrapper.get('[data-testid="chat-image-toggle"]').trigger('click')
    expect(heard).not.toHaveBeenCalled()
    outer.remove()
  })

  it('while piled, the pictures take no input, the count shows, and a click on the pile opens it', async () => {
    const images = mount(ChatImages, { props: { items: pictures(4) } })
    wrapper = images
    const cells = () => images.findAll('[data-testid="chat-image"]')
    expect(cells().every((cell) => cell.attributes('inert') === undefined)).toBe(true)
    await images.get('[data-testid="chat-image-toggle"]').trigger('click')

    expect(cells().every((cell) => cell.attributes('inert') !== undefined)).toBe(true)
    // The count is drawn for the eye; the toggle's label says it to a screen reader.
    const count = images.get('[data-testid="chat-image-count"]')
    expect(count.text()).toBe('4 张')
    expect(count.attributes('aria-hidden')).toBe('true')
    // The pile is no control: no second tab stop, and a long press stays the message's.
    const pile = images.get('[data-testid="chat-image-pile"]')
    expect(pile.element.tagName).toBe('DIV')
    expect(pile.attributes('aria-hidden')).toBe('true')
    expect(images.findAll('button').filter((b) => !b.element.closest('[inert]'))).toHaveLength(1)

    await pile.trigger('click')
    expect(piled(images)).toBe(false)
    expect(cells().every((cell) => cell.attributes('inert') === undefined)).toBe(true)
  })

  it('piles the pictures themselves: the first on top, two beneath, the rest hidden under them', async () => {
    wrapper = mount(ChatImages, { props: { items: pictures(4) } })
    await wrapper.get('[data-testid="chat-image-toggle"]').trigger('click')
    const cells = wrapper.findAll('[data-testid="chat-image"]')
    // Every picture stays laid out (and loads), each at its own size.
    expect(wrapper.findAll('[data-testid="chat-image-list"] img')).toHaveLength(4)
    expect(cells.map((cell) => cell.attributes('data-depth'))).toEqual(['0', '1', '2', '2'])
    expect(cells.map((cell) => cell.classes('is-extra'))).toEqual([false, false, false, true])
    // The first paints over the rest, in both layouts.
    expect(cells.map((cell) => (cell.element as HTMLElement).style.zIndex)).toEqual([
      '4',
      '3',
      '2',
      '1',
    ])
  })

  it('opens the pile where it stands, from the toggle or the pile: the view stops following the bottom; folding leaves it be', async () => {
    const detach = vi.fn()
    wrapper = mount(ChatImages, {
      props: { items: pictures(4) },
      global: { provide: { [detachFromBottomKey as symbol]: detach } },
    })
    const toggle = wrapper.get('[data-testid="chat-image-toggle"]')
    await toggle.trigger('click')
    expect(detach).not.toHaveBeenCalled()
    await toggle.trigger('click')
    expect(detach).toHaveBeenCalledTimes(1)

    await toggle.trigger('click')
    await wrapper.get('[data-testid="chat-image-pile"]').trigger('click')
    expect(detach).toHaveBeenCalledTimes(2)
    expect(piled(wrapper)).toBe(false)
  })

  it('hands focus to the toggle when folding makes a focused picture inert; opening leaves it there', async () => {
    wrapper = mount(ChatImages, { props: { items: pictures(4) }, attachTo: document.body })
    const toggle = wrapper.get('[data-testid="chat-image-toggle"]')
    ;(wrapper.get('button[aria-label^="查看"]').element as HTMLElement).focus()
    await toggle.trigger('click')
    await wrapper.vm.$nextTick()
    expect(document.activeElement).toBe(toggle.element)

    await toggle.trigger('click')
    await wrapper.vm.$nextTick()
    expect(document.activeElement).toBe(toggle.element)
  })

  it("opens an earlier turn's many images folded and the latest turn's open", () => {
    const older = mountInTurn({ messageId: 'a1' })
    expect(piled(older.wrapper)).toBe(true)
    older.wrapper.unmount()

    const latest = mountInTurn({ messageId: 'a2' })
    wrapper = latest.wrapper
    expect(piled(wrapper)).toBe(false)
    expect(wrapper.findAll('[data-testid="chat-image-list"] img')).toHaveLength(4)
  })

  it('never folds three or fewer images, even in an earlier turn', () => {
    const { wrapper: w } = mountInTurn({ messageId: 'a1', count: 3 })
    wrapper = w
    expect(piled(wrapper)).toBe(false)
    expect(wrapper.find('[data-testid="chat-image-toggle"]').exists()).toBe(false)
    expect(wrapper.findAll('img')).toHaveLength(3)
  })

  it("keeps a reader's unfold over the turn's default when the row remounts", async () => {
    const turn = mountInTurn({ messageId: 'a1' })
    wrapper = turn.wrapper
    await wrapper.get('[data-testid="chat-image-toggle"]').trigger('click')
    expect(piled(wrapper)).toBe(false)

    turn.shown.value = false
    await wrapper.vm.$nextTick()
    turn.shown.value = true
    await wrapper.vm.$nextTick()
    expect(piled(wrapper)).toBe(false)
    expect(wrapper.findAll('[data-testid="chat-image-list"] img')).toHaveLength(4)
  })
})

describe('ChatImages: extreme ratios', () => {
  async function loaded(width: number, height: number) {
    const images = mount(ChatImages, { props: { items: pictures(1) } })
    wrapper = images
    const img = images.get('img')
    Object.defineProperty(img.element, 'naturalWidth', { value: width, configurable: true })
    Object.defineProperty(img.element, 'naturalHeight', { value: height, configurable: true })
    await img.trigger('load')
    return { images, img }
  }

  const cut = (img: { element: Element }) => {
    const style = (img.element as HTMLElement).style
    return {
      ratio: Number(style.getPropertyValue('--shown-ratio')),
      width: style.getPropertyValue('--natural-width'),
      height: style.getPropertyValue('--natural-height'),
    }
  }

  it('cuts a long screenshot from its top to the shown ratio and marks it 长图', async () => {
    const { images, img } = await loaded(1080, 3240)
    expect(img.classes()).toEqual(expect.arrayContaining(['is-cut', 'is-tall']))
    expect(cut(img)).toEqual({ ratio: 1 / MAX_SHOWN_RATIO, width: '1080px', height: '3240px' })
    expect(images.get('[data-testid="chat-image-crop-mark"]').text()).toBe('长图')
  })

  it('cuts a panorama around its middle to the shown ratio and marks it 全景', async () => {
    const { images, img } = await loaded(4000, 1000)
    expect(img.classes()).toEqual(expect.arrayContaining(['is-cut', 'is-wide']))
    expect(cut(img).ratio).toBe(MAX_SHOWN_RATIO)
    expect(images.get('[data-testid="chat-image-crop-mark"]').text()).toBe('全景')
  })

  it('cuts a small banner too, sized from its own pixels so it is not scaled up', async () => {
    const { img } = await loaded(728, 90)
    expect(img.classes()).toContain('is-cut')
    expect(cut(img)).toEqual({ ratio: MAX_SHOWN_RATIO, width: '728px', height: '90px' })
  })

  it('shows an ordinary photo whole, with no mark', async () => {
    const { images, img } = await loaded(1920, 1080)
    expect(img.classes()).not.toContain('is-cut')
    expect((img.element as HTMLElement).style.getPropertyValue('--shown-ratio')).toBe('')
    expect(images.find('[data-testid="chat-image-crop-mark"]').exists()).toBe(false)
  })
})

describe('ChatImages order and quoting', () => {
  const picture = (n: number, extra: Partial<MessageImageItem> = {}): MessageImageItem => ({
    src: `https://signed.example.test/${n}.png`,
    ref: `attachment:/n${n}/0`,
    alt: `图 ${n}`,
    ...extra,
  })

  it('numbers the pictures in their order only when asked and there are several', async () => {
    wrapper = mount(ChatImages, { props: { items: [picture(1), picture(2)], numbered: true } })
    expect(wrapper.findAll('[data-testid="chat-image-order"]').map((n) => n.text())).toEqual([
      '1',
      '2',
    ])
    await wrapper.setProps({ items: [picture(1)] })
    expect(wrapper.find('[data-testid="chat-image-order"]').exists()).toBe(false)
    await wrapper.setProps({ items: [picture(1), picture(2)], numbered: false })
    expect(wrapper.find('[data-testid="chat-image-order"]').exists()).toBe(false)
  })

  it('offers 引用 on a stored picture where something takes quotes, and quotes that picture', async () => {
    const insertReference = vi.fn().mockReturnValue({ ok: true })
    const host: ImageReferenceHost = { insertReference }
    const open = vi.fn()
    wrapper = mount(ChatImages, {
      props: {
        items: [picture(1), { src: 'data:image/png;base64,AA', alt: '内联图' }],
      },
      global: {
        provide: {
          [IMAGE_REFERENCE_KEY as symbol]: host,
          [IMAGE_LIGHTBOX_KEY as symbol]: { open },
        },
      },
    })
    const pills = wrapper.findAll('[data-testid="chat-image-quote"]')
    expect(pills).toHaveLength(1)
    expect(pills[0]!.text()).toBe('引用')
    expect(pills[0]!.find('svg[data-icon-library="hugeicons"]').exists()).toBe(true)
    expect(pills[0]!.attributes('data-share-ui')).toBe('true')

    await pills[0]!.trigger('click')
    expect(insertReference).toHaveBeenCalledWith(
      expect.objectContaining({ ref: 'attachment:/n1/0' })
    )
    expect(open).not.toHaveBeenCalled()
  })

  it('offers 引用 on a Read copy, by the original it was scaled from', () => {
    wrapper = mount(ChatImages, {
      props: { items: [picture(7, { ref: undefined, sourceRef: 'attachment:/n1/0' })] },
      global: { provide: { [IMAGE_REFERENCE_KEY as symbol]: { insertReference: vi.fn() } } },
    })
    expect(wrapper.find('[data-testid="chat-image-quote"]').exists()).toBe(true)
  })

  it('offers no 引用 where nothing takes quotes', () => {
    wrapper = mount(ChatImages, { props: { items: [picture(1)] } })
    expect(wrapper.find('[data-testid="chat-image-quote"]').exists()).toBe(false)
  })
})

describe('ChatImages: pictures arriving while the reply is made', () => {
  // jsdom has no HTMLImageElement.decode: each picture decodes when the test says so.
  const decodes = new Map<string, { resolve: () => void; reject: () => void }>()
  const settle = async (src: string, ok = true) => {
    const decode = decodes.get(src)!
    if (ok) decode.resolve()
    else decode.reject()
    await flushPromises()
  }
  beforeEach(() => {
    resetLiveImages()
    decodes.clear()
    HTMLImageElement.prototype.decode = vi.fn(function (this: HTMLImageElement) {
      return new Promise<void>((resolve, reject) => {
        decodes.set(this.src, {
          resolve: () => {
            // A long screenshot: only its size tells it is one.
            Object.defineProperty(this, 'naturalWidth', { value: 400 })
            Object.defineProperty(this, 'naturalHeight', { value: 2000 })
            resolve()
          },
          reject: () => reject(new Error('EncodingError')),
        })
      })
    })
  })
  afterEach(() => {
    delete (HTMLImageElement.prototype as Partial<HTMLImageElement>).decode
    vi.useRealTimers()
  })
  const A = 'https://signed.example.test/a.png'
  const B = 'https://signed.example.test/b.png'
  const skeletons = () => wrapper!.findAll('[data-testid="chat-image-skeleton"]')
  const shownSrcs = () => wrapper!.findAll('img').map((img) => img.attributes('src'))
  const generating = (n = 1) => ({
    items: [] as MessageImageItem[],
    isStreaming: true,
    expectGenerating: true,
    generatingParams: { aspect_ratio: '1:1', n },
  })

  it('keeps the placeholder in its place until the picture is decoded, then shows it at its size', async () => {
    wrapper = mount(ChatImages, { props: generating() })
    await wrapper.setProps({ items: [{ src: A }] })
    expect(skeletons()).toHaveLength(1)
    expect(shownSrcs()).toEqual([])

    await settle(A)
    expect(skeletons()).toHaveLength(0)
    expect(shownSrcs()).toEqual([A])
    // Sized from the decode, before the element's own load: cut and marked at once.
    expect(wrapper.get('img').classes()).toContain('is-cut')
    expect(wrapper.find('[data-testid="chat-image-crop-mark"]').text()).toBe('长图')
  })

  it('keeps the placeholder when the run ends before the picture is decoded', async () => {
    wrapper = mount(ChatImages, { props: generating() })
    await wrapper.setProps({ items: [{ src: A }] })
    await wrapper.setProps({ isStreaming: false, expectGenerating: false })
    expect(skeletons()).toHaveLength(1)

    await settle(A)
    expect(skeletons()).toHaveLength(0)
    expect(shownSrcs()).toEqual([A])
  })

  it('holds a tool result that lands together with the end of its call', async () => {
    wrapper = mount(ChatImages, { props: { ...generating(), source: 'tool_gen' } })
    await wrapper.setProps({ items: [{ src: A }], isStreaming: false, expectGenerating: false })
    expect(skeletons()).toHaveLength(1)
    expect(shownSrcs()).toEqual([])

    await settle(A)
    expect(shownSrcs()).toEqual([A])
  })

  it('never lets a later picture take an earlier placeholder’s place', async () => {
    wrapper = mount(ChatImages, { props: generating(2) })
    await wrapper.setProps({ items: [{ src: A }, { src: B }] })
    await settle(B)
    expect(shownSrcs()).toEqual([])
    expect(skeletons()).toHaveLength(2)

    await settle(A)
    expect(shownSrcs()).toEqual([A, B])
    expect(skeletons()).toHaveLength(0)
  })

  it('without placeholders, shows each picture only once decoded, in order', async () => {
    wrapper = mount(ChatImages, { props: { items: [], isStreaming: true } })
    await wrapper.setProps({ items: [{ src: A }] })
    expect(shownSrcs()).toEqual([])
    expect(skeletons()).toHaveLength(0)

    await wrapper.setProps({ items: [{ src: A }, { src: B }] })
    await settle(B)
    expect(shownSrcs()).toEqual([])
    await settle(A)
    expect(shownSrcs()).toEqual([A, B])
  })

  it('without placeholders, shows a slow picture as it loads after 1.5 s', async () => {
    vi.useFakeTimers()
    wrapper = mount(ChatImages, { props: { items: [], isStreaming: true } })
    await wrapper.setProps({ items: [{ src: A }] })
    await vi.advanceTimersByTimeAsync(1400)
    expect(shownSrcs()).toEqual([])
    await vi.advanceTimersByTimeAsync(100)
    expect(shownSrcs()).toEqual([A])
  })

  it('loads a picture that fails to decode in place, where its own error shows', async () => {
    wrapper = mount(ChatImages, { props: generating() })
    await wrapper.setProps({ items: [{ src: A }] })
    await settle(A, false)
    expect(shownSrcs()).toEqual([A])

    await wrapper.get('img').trigger('error')
    expect(wrapper.text()).toContain('图片加载失败')
  })

  it('shows a picture decoded before at once when its row remounts mid-run', async () => {
    wrapper = mount(ChatImages, { props: generating() })
    await wrapper.setProps({ items: [{ src: A }] })
    await settle(A)
    wrapper.unmount()

    wrapper = mount(ChatImages, { props: { ...generating(), items: [{ src: A }] } })
    expect(shownSrcs()).toEqual([A])
    expect(skeletons()).toHaveLength(0)
  })

  it('loads history as before: at once, lazily, never decoded ahead', () => {
    wrapper = mount(ChatImages, { props: { items: [{ src: A }, { src: B }] } })
    expect(shownSrcs()).toEqual([A, B])
    expect(wrapper.get('img').attributes('loading')).toBe('lazy')
    expect(HTMLImageElement.prototype.decode).not.toHaveBeenCalled()
  })

  it('asks a row opening around the pictures to clip them below', () => {
    wrapper = mount(ChatImages, { props: { items: [{ src: A }] } })
    expect(wrapper.attributes('data-flow-clip')).toBe('y')
  })

  it('renders a calm [附件已删除] placeholder for deleted attachments without retry loops', async () => {
    const resolve = vi.fn().mockResolvedValue({
      'attachment:/n-del/0': { key: '', mime: 'image/png', origin_key: '', deleted: true },
    })
    const refreshHost = createSessionImageRefresh((id) => id ?? undefined, resolve, vi.fn())

    wrapper = mount(ChatImages, {
      props: {
        items: [{ src: '', ref: 'attachment:/n-del/0', name: 'old.png', deleted: true }],
        conversationId: 'branch-del',
      },
      global: {
        provide: { [SESSION_IMAGE_REFRESH_KEY as symbol]: refreshHost },
      },
    })

    const placeholder = wrapper.get('[data-testid="chat-image-deleted"]')
    expect(placeholder.text()).toContain('[附件已删除]')
    expect(wrapper.find('[data-testid="chat-image-refresh"]').exists()).toBe(false)
    expect(resolve).not.toHaveBeenCalled()
  })

  it('transitions to terminal [附件已删除] when resolution reports deleted: true', async () => {
    const resolve = vi.fn().mockResolvedValue({
      'attachment:/n-gone/0': { key: '', mime: 'image/png', origin_key: '', deleted: true },
    })
    const refreshHost = createSessionImageRefresh((id) => id ?? undefined, resolve, vi.fn())

    wrapper = mount(ChatImages, {
      props: {
        items: [{ src: 'https://signed.example.test/gone.png', ref: 'attachment:/n-gone/0' }],
        conversationId: 'branch-gone',
      },
      global: {
        provide: { [SESSION_IMAGE_REFRESH_KEY as symbol]: refreshHost },
      },
    })

    await wrapper.get('img').trigger('error')
    await vi.waitFor(() => expect(resolve).toHaveBeenCalledTimes(1))
    await flushPromises()
    expect(wrapper.get('[data-testid="chat-image-deleted"]').text()).toContain('[附件已删除]')
    expect(wrapper.find('[data-testid="chat-image-refresh"]').exists()).toBe(false)
  })
})
