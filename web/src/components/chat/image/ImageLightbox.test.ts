import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ImageLightbox from './ImageLightbox.vue'
import { useImageLightboxHost } from './useImageLightboxHost'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import {
  IMAGE_REFERENCE_KEY,
  type ImageReferenceHost,
} from '@/features/chat/composables/useImageReference'
import {
  SESSION_IMAGE_REFRESH_KEY,
  createSessionImageRefresh,
} from '@/features/chat/composables/imageRefreshContext'

const saveImageMock = vi.fn()
const prefetchImageBlobMock = vi.fn()
const prefersNativeShareMock = vi.fn()

vi.mock('@/shared/utils/saveImage', () => ({
  prefersNativeShare: () => prefersNativeShareMock(),
  prefetchImageBlob: (...args: unknown[]) => prefetchImageBlobMock(...args),
  saveImage: (...args: unknown[]) => saveImageMock(...args),
}))

let wrapper: VueWrapper | undefined
// The test config resets every mock before each test, so implementations are set here.
beforeEach(() => {
  saveImageMock.mockResolvedValue('downloaded')
  prefersNativeShareMock.mockReturnValue(false)
})
afterEach(() => {
  wrapper?.unmount()
})

describe('ImageLightbox', () => {
  it('prefetches Blob on open, saves synchronously using the preloaded Blob, and inserts reference image in 1 click', async () => {
    const blob = new Blob([new Uint8Array([1, 2, 3])], { type: 'image/png' })
    prefetchImageBlobMock.mockResolvedValue({
      blob,
      mimeType: 'image/png',
      filename: 'mochy-image.png',
    })
    const insertReference = vi.fn().mockReturnValue({ ok: true })
    const refHost: ImageReferenceHost = { insertReference }

    wrapper = mount(ImageLightbox, {
      attachTo: document.body,
      props: {
        open: true,
        index: 0,
        source: 'assistant',
        items: [
          {
            src: 'https://signed.example.test/gen.png',
            s3Key: 'images/generated/gen.png',
            mimeType: 'image/png',
            ref: 'attachment:/msg-1/0',
          },
        ],
        imageGen: { model_name: 'GPT Image', params: { aspect_ratio: '16:9' } },
      },
      global: {
        stubs: { Teleport: true },
        provide: { [IMAGE_REFERENCE_KEY as symbol]: refHost },
      },
    })

    await flushPromises()
    expect(prefetchImageBlobMock).toHaveBeenCalledWith(
      'https://signed.example.test/gen.png',
      expect.objectContaining({ mimeType: 'image/png' })
    )
    expect(wrapper.get('[data-testid="lightbox-source"]').text()).toContain('原图 · GPT Image')
    expect(wrapper.get('[data-testid="lightbox-source"]').text()).toContain('16:9')

    await wrapper.get('[data-testid="lightbox-save"]').trigger('click')
    expect(saveImageMock).toHaveBeenCalledWith(
      'https://signed.example.test/gen.png',
      expect.objectContaining({
        preloadedBlob: blob,
        filename: 'mochy-image.png',
      })
    )
    await flushPromises()
    expect(wrapper.get('[data-testid="lightbox-feedback"]').text()).toBe('已开始下载')

    await wrapper.get('[data-testid="lightbox-use-ref"]').trigger('click')
    expect(insertReference).toHaveBeenCalledWith(
      expect.objectContaining({ s3Key: 'images/generated/gen.png', ref: 'attachment:/msg-1/0' }),
      { notifyError: false }
    )
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('shows quote refusal feedback only inside the lightbox and stays open', async () => {
    prefetchImageBlobMock.mockResolvedValue(null)
    const insertReference = vi.fn().mockReturnValue({ ok: false, notice: '最多添加 4 张图片' })
    wrapper = mount(ImageLightbox, {
      attachTo: document.body,
      props: {
        open: true,
        index: 0,
        source: 'assistant',
        items: [{ src: 'https://signed.example.test/gen.png', ref: 'attachment:/msg-1/0' }],
      },
      global: {
        stubs: { Teleport: true },
        provide: { [IMAGE_REFERENCE_KEY as symbol]: { insertReference } },
      },
    })
    await flushPromises()

    await wrapper.get('[data-testid="lightbox-use-ref"]').trigger('click')
    expect(insertReference).toHaveBeenCalledWith(
      expect.objectContaining({ ref: 'attachment:/msg-1/0' }),
      { notifyError: false }
    )
    expect(wrapper.emitted('close')).toBeUndefined()
    expect(wrapper.get('[data-testid="lightbox-feedback"]').text()).toBe('最多添加 4 张图片')
  })

  it('clearly distinguishes scaled visual previews (tool_read / sourceRef) from full originals', () => {
    prefetchImageBlobMock.mockResolvedValue(null)
    wrapper = mount(ImageLightbox, {
      props: {
        open: true,
        index: 0,
        source: 'tool_read',
        items: [
          {
            src: 'https://signed.example.test/scaled.jpg',
            s3Key: 'images/scaled/scaled.jpg',
            sourceRef: 'attachment:/msg-1/0',
          },
        ],
      },
      global: { stubs: { Teleport: true } },
    })

    expect(wrapper.get('[data-testid="lightbox-source"]').text()).toBe(
      '视觉缩放预览（≤2000px / 512KB）'
    )
  })

  it.each([
    [
      'a Read in a tool card',
      'tool_read',
      { src: 'https://x/s.jpg', ref: 'attachment:/t/0' },
      '视觉缩放预览（≤2000px / 512KB）',
    ],
    [
      'a Read copy opened from a reply',
      'assistant',
      { src: 'https://x/s.jpg', ref: 'attachment:/t/0', sourceRef: 'attachment:/n/0' },
      '视觉缩放预览（≤2000px / 512KB）',
    ],
    [
      'a quote in the user’s message',
      'user',
      { src: 'https://x/q.png', ref: 'attachment:/n/0' },
      '原始附图',
    ],
    [
      'a reply’s own image',
      'assistant',
      { src: 'https://x/a.png', ref: 'attachment:/a/0' },
      '完整原图',
    ],
  ] as const)('labels %s as %s', (_, source, item, label) => {
    prefetchImageBlobMock.mockResolvedValue(null)
    wrapper = mount(ImageLightbox, {
      props: { open: true, index: 0, source, items: [item] },
      global: { stubs: { Teleport: true } },
    })
    expect(wrapper.get('[data-testid="lightbox-source"]').text()).toBe(label)
  })

  it.each([
    ['assistant', undefined, '完整原图', ''],
    ['user', undefined, '原始附图', ''],
    ['assistant', { model_name: 'GPT Image' }, '原图 · GPT Image', 'GPT Image'],
  ] as const)(
    'labels a %s image as what it shows only while it shows it',
    async (source, imageGen, loaded, failed) => {
      prefetchImageBlobMock.mockResolvedValue(null)
      wrapper = mount(ImageLightbox, {
        props: {
          open: true,
          index: 0,
          source,
          imageGen,
          items: [{ src: 'https://x/expired.png', ref: 'attachment:/a/0' }],
        },
        global: { stubs: { Teleport: true } },
      })
      const label = () => wrapper!.get('[data-testid="lightbox-source"]').text()
      expect(label()).toBe(loaded)
      await wrapper.get('[data-testid="lightbox-img"]').trigger('error')
      expect(wrapper.find('[data-testid="lightbox-refresh"]').exists()).toBe(true)
      expect(label()).toBe(failed)
    }
  )

  it('updates live when useImageLightboxHost source refreshes after URL expiry', async () => {
    prefetchImageBlobMock.mockResolvedValue(null)
    const liveItems = ref<MessageImageItem[]>([
      { src: '', s3Key: 'images/a.png', ref: 'attachment:/node-1/0' },
    ])
    const resolve = vi
      .fn()
      .mockResolvedValueOnce({})
      .mockResolvedValue({
        'attachment:/node-1/0': {
          url: 'https://signed.example.test/fresh.png',
          key: 'images/a.png',
          mime: 'image/png',
          origin_key: 'o',
        },
      })
    const refreshHost = createSessionImageRefresh((id) => id ?? undefined, resolve, vi.fn())

    const Host = defineComponent({
      setup() {
        const host = useImageLightboxHost()
        host.open({
          items: () => liveItems.value,
          index: 0,
          source: 'assistant',
          conversationId: 'branch-live',
        })
        return () => host.lightbox.value && h(host.lightbox.value, host.lightboxBindings.value)
      },
    })

    wrapper = mount(Host, {
      attachTo: document.body,
      global: {
        stubs: { Teleport: true },
        provide: { [SESSION_IMAGE_REFRESH_KEY as symbol]: refreshHost },
      },
    })

    await vi.dynamicImportSettled()
    await vi.waitFor(() => expect(resolve).toHaveBeenCalledOnce())
    expect(wrapper.find('[data-testid="lightbox-img"]').exists()).toBe(false)
    await wrapper.get('[data-testid="lightbox-refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="lightbox-img"]').attributes('src')).toBe(
      'https://signed.example.test/fresh.png'
    )
  })

  it('disables Save with loading label while prefetching on Web Share touch devices', async () => {
    prefersNativeShareMock.mockReturnValue(true)
    let resolveBlob!: (val: { blob: Blob; mimeType: string; filename: string }) => void
    prefetchImageBlobMock.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveBlob = resolve
        })
    )

    wrapper = mount(ImageLightbox, {
      props: {
        open: true,
        index: 0,
        source: 'assistant',
        items: [{ src: 'https://signed.example.test/ios.png', s3Key: 'images/ios.png' }],
      },
      global: { stubs: { Teleport: true } },
    })

    const saveBtn = wrapper.get('[data-testid="lightbox-save"]')
    expect(saveBtn.attributes('disabled')).toBeDefined()
    expect(saveBtn.text()).toContain('准备中…')

    resolveBlob({
      blob: new Blob([new Uint8Array([1])], { type: 'image/png' }),
      mimeType: 'image/png',
      filename: 'ios.png',
    })
    await flushPromises()

    expect(saveBtn.attributes('disabled')).toBeUndefined()
    expect(saveBtn.text()).toContain('保存')
  })

  it('restores focus to opener on close, handles missing s3Key, refresh, and keyboard navigation', async () => {
    prefetchImageBlobMock.mockResolvedValue(null)
    const refreshSessionImages = vi.fn().mockResolvedValue(undefined)
    const refreshHost = createSessionImageRefresh(
      (id) => id ?? undefined,
      vi.fn(),
      refreshSessionImages
    )
    const refHost: ImageReferenceHost = { insertReference: vi.fn() }

    const opener = document.createElement('button')
    document.body.appendChild(opener)
    opener.focus()

    wrapper = mount(ImageLightbox, {
      attachTo: document.body,
      props: {
        open: true,
        index: 0,
        source: 'assistant',
        conversationId: 'branch-9',
        items: [
          { src: 'https://signed.example.test/legacy-expired.png' },
          {
            src: 'https://signed.example.test/second.png',
            s3Key: 'images/second.png',
            ref: 'attachment:/n2/0',
          },
        ],
      },
      global: {
        stubs: { Teleport: true },
        provide: {
          [IMAGE_REFERENCE_KEY as symbol]: refHost,
          [SESSION_IMAGE_REFRESH_KEY as symbol]: refreshHost,
        },
      },
    })
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.get('[data-testid="image-lightbox"]').element)

    await wrapper.get('[data-testid="lightbox-img"]').trigger('error')
    expect(wrapper.get('[data-testid="lightbox-use-ref"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-testid="lightbox-feedback"]').text()).toContain('没有保存在对话里')

    await wrapper.get('[data-testid="lightbox-refresh"]').trigger('click')
    expect(refreshSessionImages).toHaveBeenCalledWith('branch-9')

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', cancelable: true }))
    expect(wrapper.emitted('update:index')).toEqual([[1]])

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
    expect(wrapper.emitted('close')).toHaveLength(1)

    await wrapper.setProps({ open: false })
    await flushPromises()
    expect(document.activeElement).toBe(opener)
    opener.remove()
  })

  it('leaves focus where an action moved it on close, as 引作参考图 does with the composer', async () => {
    prefetchImageBlobMock.mockResolvedValue(null)
    const opener = document.createElement('button')
    const composer = document.createElement('textarea')
    document.body.append(opener, composer)
    opener.focus()
    const insertReference = vi.fn(() => {
      composer.focus()
      return { ok: true }
    })

    wrapper = mount(ImageLightbox, {
      attachTo: document.body,
      props: {
        open: true,
        index: 0,
        source: 'assistant',
        items: [
          {
            src: 'https://signed.example.test/gen.png',
            s3Key: 'images/gen.png',
            ref: 'attachment:/n1/0',
          },
        ],
      },
      global: {
        stubs: { Teleport: true },
        provide: { [IMAGE_REFERENCE_KEY as symbol]: { insertReference } },
      },
    })
    await flushPromises()

    await wrapper.get('[data-testid="lightbox-use-ref"]').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
    await wrapper.setProps({ open: false })
    await flushPromises()
    expect(document.activeElement).toBe(composer)
    opener.remove()
    composer.remove()
  })

  it.each([
    [
      'an image with a server reference, its link expired',
      { src: '', ref: 'attachment:/n1/0' },
      true,
    ],
    [
      'a Read copy, by the original it was scaled from',
      { src: 'https://x/s.jpg', ref: 'attachment:/t1/0', sourceRef: 'attachment:/n1/0' },
      true,
    ],
    ['an inline image the server stored no key for', { src: 'data:image/png;base64,AA' }, false],
    [
      'an image with a stored key but no reference',
      { src: 'https://x/k.png', s3Key: 'images/k.png' },
      false,
    ],
  ])('offers 引作参考图 for %s: %s', async (_, item, quotable) => {
    prefetchImageBlobMock.mockResolvedValue(null)
    const insertReference = vi.fn().mockReturnValue({ ok: true })
    wrapper = mount(ImageLightbox, {
      attachTo: document.body,
      props: { open: true, index: 0, source: 'assistant', items: [item] },
      global: {
        stubs: { Teleport: true },
        provide: { [IMAGE_REFERENCE_KEY as symbol]: { insertReference } },
      },
    })
    await flushPromises()
    const button = wrapper.get('[data-testid="lightbox-use-ref"]')
    expect(button.attributes('disabled') === undefined).toBe(quotable)
    await button.trigger('click')
    expect(insertReference).toHaveBeenCalledTimes(quotable ? 1 : 0)
  })
  it('marks 引作参考图 with the quote icon', async () => {
    prefetchImageBlobMock.mockResolvedValue(null)
    wrapper = mount(ImageLightbox, {
      attachTo: document.body,
      props: {
        open: true,
        index: 0,
        source: 'assistant',
        items: [{ src: 'https://x/a.png', ref: 'attachment:/n1/0' }],
      },
      global: {
        stubs: { Teleport: true },
        provide: { [IMAGE_REFERENCE_KEY as symbol]: { insertReference: vi.fn() } },
      },
    })
    await flushPromises()
    const button = wrapper.get('[data-testid="lightbox-use-ref"]')
    expect(button.find('svg[data-icon-library="hugeicons"]').exists()).toBe(true)
    expect(button.text()).toBe('引作参考图')
  })

  it('previews a pending composer image without offering to quote it again', async () => {
    prefetchImageBlobMock.mockResolvedValue(null)
    wrapper = mount(ImageLightbox, {
      attachTo: document.body,
      props: {
        open: true,
        index: 0,
        source: 'composer',
        items: [{ src: 'blob:pending' }],
      },
      global: {
        stubs: { Teleport: true },
        provide: { [IMAGE_REFERENCE_KEY as symbol]: { insertReference: vi.fn() } },
      },
    })
    await flushPromises()
    expect(wrapper.find('[data-testid="lightbox-use-ref"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="lightbox-feedback"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('待发送图片')
  })
})
