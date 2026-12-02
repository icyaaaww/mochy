import { describe, expect, it } from 'vitest'
import { buildRunInputContent } from './chatRunHelpers'
import type { ImageAttachment } from '@/features/chat/types'

describe('buildRunInputContent', () => {
  it('builds one part per image in the order held, a quote by what it quotes', () => {
    const attachments: ImageAttachment[] = [
      { mimeType: 'image/png', data: '', s3Key: 'u/new-1.png', url: 'blob:1' },
      {
        mimeType: 'image/png',
        data: '',
        url: 'https://signed/orig.png',
        quotedRef: 'attachment:/n_1/0',
      },
      { mimeType: 'image/jpeg', data: 'AAAA' },
    ]
    expect(buildRunInputContent(' combine ', attachments)).toEqual([
      { type: 'text', text: 'combine' },
      { type: 's3_key', s3Key: 'u/new-1.png', mimeType: 'image/png' },
      { type: 'image_quote', quotedRef: 'attachment:/n_1/0', mimeType: 'image/png' },
      { type: 'binary', mimeType: 'image/jpeg', data: 'AAAA' },
    ])
  })

  it('sends a quote by what it quotes even when it also names a stored key', () => {
    const [part] = buildRunInputContent('', [
      {
        mimeType: 'image/png',
        data: '',
        s3Key: 'u/orig.png',
        quotedRef: 'attachment:/n2/1',
      },
    ])
    expect(part).toMatchObject({ type: 'image_quote', quotedRef: 'attachment:/n2/1' })
    expect(part).not.toHaveProperty('s3Key')
  })

  it('leaves out empty text', () => {
    expect(buildRunInputContent('  ', [])).toEqual([])
  })
})
