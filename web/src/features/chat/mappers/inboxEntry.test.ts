import { describe, expect, it } from 'vitest'
import { normalizeInboxEntry } from './inboxEntry'
import { extractUserAttachments } from './sessionMappers'
import type { InboxEntry } from '@/features/chat/wire'

const entry = (files: string[], quotedRefs?: string[]): InboxEntry => ({
  seq: 1,
  kind: 'user_message',
  message: { role: 'user', content: 'mix' },
  files,
  ...(quotedRefs ? { quoted_refs: quotedRefs } : {}),
})

describe('normalizeInboxEntry', () => {
  it('keeps the order of a mixed send and marks only the quoted file', () => {
    const normalized = normalizeInboxEntry(
      entry(
        ['image/png;u/new-1.png', 'image/png;u/orig.png', 'image/jpeg;u/new-2.jpg'],
        ['', 'attachment:/n1/0', '']
      )
    )
    const attachments = extractUserAttachments(normalized.message!)
    expect(attachments.map((a) => a.s3Key)).toEqual(['u/new-1.png', 'u/orig.png', 'u/new-2.jpg'])
    expect(attachments.map((a) => a.quotedRef)).toEqual([undefined, 'attachment:/n1/0', undefined])
  })

  it('aligns quotes by position even when a file before them cannot be read', () => {
    const normalized = normalizeInboxEntry(
      entry(['', 'image/png;u/orig.png'], ['', 'attachment:/n2/1'])
    )
    const attachments = extractUserAttachments(normalized.message!)
    expect(attachments).toHaveLength(1)
    expect(attachments[0]?.quotedRef).toBe('attachment:/n2/1')
  })

  it('reads an entry without quoted_refs, as an older server sends it, as uploads', () => {
    const normalized = normalizeInboxEntry(entry(['image/png;u/a.png']))
    const attachments = extractUserAttachments(normalized.message!)
    expect(attachments).toEqual([
      { mimeType: 'image/png', data: '', url: undefined, s3Key: 'u/a.png' },
    ])
  })
})
