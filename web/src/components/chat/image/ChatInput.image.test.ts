import { nextTick } from 'vue'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useChatStore } from '@/features/chat/stores/chatStore'
import type { ImageReferenceResult } from '@/features/chat/composables/useImageReference'
import type { ImageAttachment } from '@/features/chat/types'
import ChatInput from '../ChatInput.vue'
import ChatNotice from '../ChatNotice.vue'

vi.mock('@/shared/composables/useVisualViewport', () => ({
  holdVisualViewport: () => vi.fn(),
}))

let wrapper: VueWrapper | undefined

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

const reference = (key: string): ImageAttachment => ({
  mimeType: 'image/png',
  data: '',
  url: `https://signed.example.test/${key}.png`,
  s3Key: `images/${key}.png`,
})

const addReference = (w: VueWrapper, key: string) =>
  (
    w.vm as unknown as { addReferenceImage: (image: ImageAttachment) => ImageReferenceResult }
  ).addReferenceImage(reference(key))

const stopButton = (w: VueWrapper) => w.find('[aria-label="停止生成"]')
const continueButton = (w: VueWrapper) => w.find('[data-testid="continue-run"]')
const sendButton = (w: VueWrapper) => w.get('[aria-label="发送消息"]')
const lastDraft = (w: VueWrapper) => w.emitted('draft')?.at(-1)

describe('ChatInput image generation behaviors', () => {
  it('supports contextual placeholder and requireText for pure-image models', async () => {
    wrapper = mount(ChatInput, {
      props: {
        composerKey: 'conv-img-1',
        placeholder: '描述想生成的画面，支持附参考图…',
        requireText: true,
        maxImages: 4,
      },
    })

    const textarea = wrapper.get<HTMLTextAreaElement>('textarea')
    expect(textarea.attributes('placeholder')).toBe('描述想生成的画面，支持附参考图…')

    expect(addReference(wrapper, 'generated/ref').ok).toBe(true)
    await nextTick()

    // With requireText=true, image alone cannot send without a prompt.
    const sendBtn = sendButton(wrapper)
    expect(sendBtn.attributes('disabled')).toBeDefined()

    await textarea.setValue('keep lighting and change background to sunset')
    expect(sendBtn.attributes('disabled')).toBeUndefined()

    await sendBtn.trigger('click')
    expect(wrapper.emitted('send')).toEqual([
      [
        {
          text: 'keep lighting and change background to sunset',
          attachments: [
            expect.objectContaining({
              s3Key: 'images/generated/ref.png',
              mimeType: 'image/png',
            }),
          ],
        },
      ],
    ])
  })

  it('enforces dynamic maxImages cap without duplicating a composer notice on quote refusal', async () => {
    wrapper = mount(ChatInput, {
      props: {
        composerKey: 'conv-img-cap',
        maxImages: 2,
      },
    })

    expect(addReference(wrapper, '1').ok).toBe(true)
    expect(addReference(wrapper, '2').ok).toBe(true)
    expect(addReference(wrapper, '3')).toEqual({ ok: false, notice: '最多添加 2 张图片' })
    await nextTick()
    // Quote refusals are reported once by the caller's top header capsule, not inline in ChatInput.
    expect(wrapper.findComponent(ChatNotice).exists()).toBe(false)
  })

  it('restores a withdrawn turn with its text and images onto a model without image input, warns, and blocks sending', async () => {
    const store = useChatStore()
    wrapper = mount(ChatInput, {
      props: {
        composerKey: 'conv-img-restore',
        maxImages: 0,
      },
    })

    const queued = reference('uploaded/queued')
    store.restoreToComposer('conv-img-restore', 're-edit this image', [queued])
    await nextTick()

    expect(wrapper.get<HTMLTextAreaElement>('textarea').element.value).toBe('re-edit this image')
    expect(wrapper.findAll('img')).toHaveLength(1)
    expect(wrapper.text()).toContain('当前模型不支持图片输入')
    expect(sendButton(wrapper).attributes('disabled')).toBeDefined()
    expect(store.composerRestores['conv-img-restore']).toBeUndefined()

    // Switching to a model that takes images sends the withdrawn turn as it was.
    await wrapper.setProps({ maxImages: 4 })
    await sendButton(wrapper).trigger('click')
    expect(wrapper.emitted('send')).toEqual([
      [{ text: 're-edit this image', attachments: [queued] }],
    ])
  })
})

describe('quoted images in the composer', () => {
  const quote = (node: string, idx = 0): ImageAttachment => ({
    mimeType: 'image/png',
    data: '',
    url: `https://signed.example.test/${node}.png`,
    name: '参考图',
    quotedRef: `attachment:/${node}/${idx}`,
  })
  const setText = (w: VueWrapper, text: string, images: ImageAttachment[]) =>
    (w.vm as unknown as { setText: (t: string, a: ImageAttachment[]) => void }).setText(
      text,
      images
    )

  it('sends a quote among uploads in order, by what it quotes, without fetching it', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch')
    wrapper = mount(ChatInput, { props: { composerKey: 'quote-send', maxImages: 4 } })
    addReference(wrapper, 'uploaded/a')
    const vm = wrapper.vm as unknown as {
      addReferenceImage: (image: ImageAttachment) => ImageReferenceResult
    }
    expect(vm.addReferenceImage(quote('n1')).ok).toBe(true)
    addReference(wrapper, 'uploaded/b')
    await nextTick()

    expect(wrapper.text()).not.toContain('原始图片不可用')
    await sendButton(wrapper).trigger('click')
    const sent = (wrapper.emitted('send')?.[0]?.[0] as { attachments: ImageAttachment[] })
      .attachments
    expect(sent.map((a) => a.s3Key ?? a.quotedRef)).toEqual([
      'images/uploaded/a.png',
      'attachment:/n1/0',
      'images/uploaded/b.png',
    ])
    expect(sent[1]).toEqual(quote('n1'))
    expect(fetchSpy).not.toHaveBeenCalled()
    fetchSpy.mockRestore()
  })

  it('shows uploads and quotes in one numbered row and sends them in the order the row is moved to', async () => {
    wrapper = mount(ChatInput, { props: { composerKey: 'quote-move', maxImages: 4 } })
    addReference(wrapper, 'uploaded/a')
    const vm = wrapper.vm as unknown as {
      addReferenceImage: (image: ImageAttachment) => ImageReferenceResult
    }
    vm.addReferenceImage(quote('n1'))
    await nextTick()
    const tiles = wrapper.findAll('[data-testid="composer-image"]')
    expect(tiles.map((t) => t.get('[data-testid="composer-image-order"]').text())).toEqual([
      '1',
      '2',
    ])
    expect(tiles.map((t) => t.find('[data-testid="composer-image-quote"]').exists())).toEqual([
      false,
      true,
    ])

    await tiles[1]!.get('[aria-label="前移 参考图"]').trigger('click')
    const moved = wrapper.findAll('[data-testid="composer-image"]')
    expect(moved[0]!.find('[data-testid="composer-image-quote"]').exists()).toBe(true)

    await sendButton(wrapper).trigger('click')
    const sent = (wrapper.emitted('send')?.[0]?.[0] as { attachments: ImageAttachment[] })
      .attachments
    expect(sent.map((a) => a.quotedRef ?? a.s3Key)).toEqual([
      'attachment:/n1/0',
      'images/uploaded/a.png',
    ])
    expect(sent[0]).toEqual(quote('n1'))
  })

  it('refills an edited message in its order, each quote still a quote', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch')
    wrapper = mount(ChatInput, { props: { composerKey: 'quote-edit', maxImages: 4 } })
    // History gives a quote its original's stored key as well.
    const historyQuote = { ...quote('n2', 1), s3Key: 'images/orig.png' }
    setText(wrapper, 'again', [reference('uploaded/c'), historyQuote])
    await nextTick()

    await sendButton(wrapper).trigger('click')
    const sent = (wrapper.emitted('send')?.[0]?.[0] as { attachments: ImageAttachment[] })
      .attachments
    expect(sent).toHaveLength(2)
    expect(sent.map((a) => a.quotedRef)).toEqual([undefined, 'attachment:/n2/1'])
    expect(fetchSpy).not.toHaveBeenCalled()
    fetchSpy.mockRestore()
  })

  it('brings a withdrawn quote back as a quote', async () => {
    const store = useChatStore()
    wrapper = mount(ChatInput, { props: { composerKey: 'quote-restore', maxImages: 4 } })
    store.restoreToComposer('quote-restore', 'withdrawn', [quote('n3')])
    await nextTick()
    await sendButton(wrapper).trigger('click')
    expect(wrapper.emitted('send')).toEqual([[{ text: 'withdrawn', attachments: [quote('n3')] }]])
  })

  it('keeps a quote in the draft it saves for a queued turn', async () => {
    const store = useChatStore()
    store.saveInboxComposerDraft('quote-draft', '', [])
    wrapper = mount(ChatInput, { props: { composerKey: 'quote-draft', maxImages: 4 } })
    const vm = wrapper.vm as unknown as {
      addReferenceImage: (image: ImageAttachment) => ImageReferenceResult
    }
    vm.addReferenceImage(quote('n4'))
    await nextTick()
    expect(store.inboxComposerDrafts['quote-draft']?.attachments).toEqual([quote('n4')])
  })
})

describe('action slot of a model that needs a prompt', () => {
  const pureImage = { requireText: true, maxImages: 4 }

  it('keeps a disabled Send in place of Stop while only images are attached, and reports a draft', async () => {
    wrapper = mount(ChatInput, {
      props: { ...pureImage, composerKey: 'slot-stop', isStreaming: true, canStop: true },
    })
    expect(stopButton(wrapper).exists()).toBe(true)
    expect(lastDraft(wrapper)).toEqual([false])

    addReference(wrapper, 'ref')
    await nextTick()
    expect(stopButton(wrapper).exists()).toBe(false)
    expect(sendButton(wrapper).attributes('disabled')).toBeDefined()
    expect(lastDraft(wrapper)).toEqual([true])

    await wrapper.get('textarea').setValue('turn it to dusk')
    expect(sendButton(wrapper).attributes('disabled')).toBeUndefined()

    await wrapper.get('textarea').setValue('')
    expect(stopButton(wrapper).exists()).toBe(false)
    expect(sendButton(wrapper).attributes('disabled')).toBeDefined()

    await wrapper.get('[aria-label="移除 图片"]').trigger('click')
    expect(stopButton(wrapper).exists()).toBe(true)
    expect(lastDraft(wrapper)).toEqual([false])
  })

  it('keeps a disabled Send in place of Continue while only images are attached, and reports a draft', async () => {
    wrapper = mount(ChatInput, {
      props: { ...pureImage, composerKey: 'slot-continue', canContinue: true },
    })
    expect(continueButton(wrapper).exists()).toBe(true)

    addReference(wrapper, 'ref')
    await nextTick()
    expect(continueButton(wrapper).exists()).toBe(false)
    expect(sendButton(wrapper).attributes('disabled')).toBeDefined()
    expect(lastDraft(wrapper)).toEqual([true])
  })

  it('leaves a text model as it was: Stop while empty, and images alone can be sent', async () => {
    wrapper = mount(ChatInput, {
      props: { composerKey: 'slot-text', isStreaming: true, canStop: true, maxImages: 4 },
    })
    expect(stopButton(wrapper).exists()).toBe(true)

    addReference(wrapper, 'ref')
    await nextTick()
    expect(stopButton(wrapper).exists()).toBe(false)
    expect(sendButton(wrapper).attributes('disabled')).toBeUndefined()
  })
})
