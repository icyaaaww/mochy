import { describe, expect, it, vi } from 'vitest'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import {
  quotableAttachmentRef,
  toReferenceAttachment,
  useImageReference,
  type ComposerReferenceTarget,
  type ImageReferenceResult,
} from './useImageReference'

// A Read of an attachment: the server names the original it was scaled from.
const scaledCopy: MessageImageItem = {
  src: 'https://signed.example.test/scaled.jpg',
  s3Key: 'images/scaled/lake.jpg',
  mimeType: 'image/jpeg',
  ref: 'attachment:/tool-2/0',
  sourceRef: 'attachment:/msg-1/0',
  alt: 'lake',
}

const original: MessageImageItem = {
  src: 'https://signed.example.test/lake.png',
  s3Key: 'images/generated/lake.png',
  mimeType: 'image/png',
  ref: 'attachment:/msg-1/0',
}

const target = (result: ImageReferenceResult = { ok: true }): ComposerReferenceTarget => ({
  addReferenceImage: vi.fn().mockReturnValue(result),
  focus: vi.fn(),
})

describe('quotableAttachmentRef', () => {
  it('quotes an image by its own reference, canonical', () => {
    expect(quotableAttachmentRef({ ref: 'attachment:/msg-9/1' })).toBe('attachment:/msg-9/1')
    expect(quotableAttachmentRef({ ref: 'Attachment:/msg-9/1' })).toBe('attachment:/msg-9/1')
  })

  it('quotes a Read copy as the original it was scaled from', () => {
    expect(quotableAttachmentRef(scaledCopy)).toBe('attachment:/msg-1/0')
  })

  it.each([
    ['an inline image without a stored key', {}],
    ['a malformed reference', { ref: 'attachment:/msg-1/01' }],
    ['a space reference', { ref: 'space:/msg-1/0' }],
    ['nothing', undefined],
  ])('refuses %s', (_, item) => {
    expect(quotableAttachmentRef(item)).toBeUndefined()
  })
})

describe('toReferenceAttachment', () => {
  it('names what it quotes and no stored key or bytes', () => {
    expect(toReferenceAttachment(original)).toEqual({
      mimeType: 'image/png',
      data: '',
      url: 'https://signed.example.test/lake.png',
      name: '参考图',
      quotedRef: 'attachment:/msg-1/0',
    })
  })

  it("previews a Read copy as the original when the branch holds it, never with the copy's key", () => {
    const lookup = vi.fn((ref: string) => (ref === original.ref ? original : undefined))
    const attachment = toReferenceAttachment(scaledCopy, lookup)
    expect(lookup).toHaveBeenCalledWith('attachment:/msg-1/0')
    expect(attachment).toMatchObject({
      url: 'https://signed.example.test/lake.png',
      mimeType: 'image/png',
      quotedRef: 'attachment:/msg-1/0',
    })
    expect(attachment).not.toHaveProperty('s3Key')
  })

  it('previews a Read copy as itself when the original is not loaded', () => {
    expect(toReferenceAttachment(scaledCopy, () => undefined)).toMatchObject({
      url: 'https://signed.example.test/scaled.jpg',
      quotedRef: 'attachment:/msg-1/0',
    })
  })

  it('keeps the reference without copying a temporary preview URL into a draft', () => {
    expect(toReferenceAttachment({ ...original, src: 'blob:preview' })).toMatchObject({
      quotedRef: original.ref,
      url: '',
    })
  })

  it('makes nothing of an image that cannot be quoted', () => {
    expect(toReferenceAttachment({ src: 'data:image/png;base64,AA' })).toBeUndefined()
  })
})

describe('useImageReference', () => {
  it('inserts the quote, focuses the composer, and notifies on success', () => {
    const composer = target()
    const onNotice = vi.fn()
    const host = useImageReference({ target: () => composer, maxImages: () => 4, onNotice })

    expect(host.insertReference(original)).toEqual({ ok: true })
    expect(composer.addReferenceImage).toHaveBeenCalledWith(toReferenceAttachment(original))
    expect(composer.focus).toHaveBeenCalledOnce()
    expect(onNotice).toHaveBeenCalledWith('已引作参考图', 'success')
  })

  it('uses the branch preview of the original for a Read copy', () => {
    const composer = target()
    const host = useImageReference({
      target: () => composer,
      maxImages: () => 4,
      previewByRef: (ref) => (ref === original.ref ? original : undefined),
    })
    host.insertReference(scaledCopy)
    expect(composer.addReferenceImage).toHaveBeenCalledWith(
      expect.objectContaining({ url: original.src, quotedRef: 'attachment:/msg-1/0' })
    )
  })

  it('refuses with feedback when the model takes no images', () => {
    const composer = target()
    const onNotice = vi.fn()
    const host = useImageReference({ target: () => composer, maxImages: () => 0, onNotice })

    const res = host.insertReference(original)
    expect(res.ok).toBe(false)
    expect(res.notice).toContain('不支持参考图')
    expect(composer.addReferenceImage).not.toHaveBeenCalled()
    expect(onNotice).toHaveBeenCalledWith(res.notice, 'error')
  })

  it('refuses an inline image without a stored key, whatever its link', () => {
    const composer = target()
    const host = useImageReference({ target: () => composer, maxImages: () => 4 })
    for (const src of ['https://signed.example.test/x.png', 'blob:https://app.test/dead']) {
      const res = host.insertReference({ src, s3Key: 'images/x.png' })
      expect(res.ok).toBe(false)
      expect(res.notice).toContain('没有保存在对话里')
    }
    expect(composer.addReferenceImage).not.toHaveBeenCalled()
  })

  it('refuses when no composer is there', () => {
    const host = useImageReference({ target: () => undefined, maxImages: () => 4 })
    expect(host.insertReference(original)).toEqual({ ok: false, notice: '输入框暂不可用' })
  })

  it('passes on the refusal of a full composer', () => {
    const composer = target({ ok: false, notice: '最多添加 2 张图片' })
    const onNotice = vi.fn()
    const host = useImageReference({ target: () => composer, maxImages: () => 2, onNotice })

    expect(host.insertReference(original)).toEqual({ ok: false, notice: '最多添加 2 张图片' })
    expect(composer.focus).not.toHaveBeenCalled()
    expect(onNotice).toHaveBeenCalledWith('最多添加 2 张图片', 'error')
  })

  it('suppresses onNotice on failure when notifyError is false while still returning the refusal', () => {
    const onNotice = vi.fn()
    const noImageHost = useImageReference({ target: () => target(), maxImages: () => 0, onNotice })
    const capHost = useImageReference({
      target: () => target({ ok: false, notice: '最多添加 2 张图片' }),
      maxImages: () => 2,
      onNotice,
    })

    expect(noImageHost.insertReference(original, { notifyError: false })).toEqual({
      ok: false,
      notice: '当前模型不支持参考图，请先切换到支持图生图的模型',
    })
    expect(capHost.insertReference(original, { notifyError: false })).toEqual({
      ok: false,
      notice: '最多添加 2 张图片',
    })
    expect(onNotice).not.toHaveBeenCalled()
  })
})
