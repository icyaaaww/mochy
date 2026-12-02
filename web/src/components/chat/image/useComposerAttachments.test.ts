import { describe, expect, it, vi } from 'vitest'
import {
  toImageAttachment,
  toSelectedImage,
  useComposerAttachments,
} from './useComposerAttachments'
import type { ImageAttachment } from '@/features/chat/types'

vi.mock('@/shared/composables/useFileUpload', () => ({
  uploadFileToS3: vi.fn(async () => ({ s3Key: 'images/uploaded/x.png', method: 'direct' })),
}))

const upload = (key: string): ImageAttachment => ({
  mimeType: 'image/png',
  data: '',
  url: `https://signed/${key}`,
  s3Key: key,
})
const quote: ImageAttachment = {
  mimeType: 'image/png',
  data: '',
  url: 'https://signed/orig',
  quotedRef: 'attachment:/n1/0',
}

describe('composer images', () => {
  it('takes a quote as ready to send: no upload, no missing-original error', () => {
    const selected = toSelectedImage(quote, 'q')
    expect(selected.uploadError).toBeUndefined()
    expect(selected.previewUrl).toBe('https://signed/orig')
    expect(toImageAttachment(selected, selected.previewUrl)).toEqual(quote)
  })

  it('still refuses an image that has nothing to send', () => {
    expect(toSelectedImage({ mimeType: 'image/png', data: '' }, 'x').uploadError).toBe(
      '原始图片不可用，请重新选择'
    )
  })

  it('keeps no preview it is not given and no quote an upload does not have', () => {
    const selected = toSelectedImage(upload('a'), 'a')
    expect(toImageAttachment(selected)).toEqual({
      mimeType: 'image/png',
      data: '',
      name: undefined,
      s3Key: 'a',
    })
  })

  it('moves an image one place at a time, keeping every image as it was', () => {
    const { selectedImages, addReferenceImage, moveImage } = useComposerAttachments({
      maxImages: () => 4,
    })
    addReferenceImage(upload('a'))
    addReferenceImage(quote)
    addReferenceImage(upload('b'))
    const ids = () => selectedImages.value.map((image) => image.s3Key ?? image.quotedRef)

    const quoteId = selectedImages.value[1]!.id
    moveImage(quoteId, -1)
    expect(ids()).toEqual(['attachment:/n1/0', 'a', 'b'])
    // At the edge it stays.
    moveImage(quoteId, -1)
    expect(ids()).toEqual(['attachment:/n1/0', 'a', 'b'])
    moveImage(quoteId, 1)
    moveImage(quoteId, 1)
    expect(ids()).toEqual(['a', 'b', 'attachment:/n1/0'])
    moveImage(quoteId, 1)
    expect(ids()).toEqual(['a', 'b', 'attachment:/n1/0'])
    expect(selectedImages.value[2]).toMatchObject({ quotedRef: 'attachment:/n1/0' })
    moveImage('missing', 1)
    expect(ids()).toEqual(['a', 'b', 'attachment:/n1/0'])
  })
})
