import { describe, expect, it } from 'vitest'
import { writeJsonCache } from '@/shared/lib/storage/jsonCache'
import { clearInboxRecovery, readInboxRecovery, writeInboxRecovery } from './inboxRecoveryStorage'

describe('inbox recovery storage', () => {
  it('keeps queued and delivered-but-not-yet-shown turns as they were across a reload', () => {
    const turn = (localId: string, status: 'queued' | 'delivered' | 'sending') => ({
      localId,
      inboxId: 1,
      text: localId,
      status,
      deliver: 'next_call' as const,
    })
    writeInboxRecovery({
      queued: { tree: [turn('q', 'queued'), turn('d', 'delivered'), turn('s', 'sending')] },
      restores: {},
      settled: [],
      drafts: {},
    })
    expect(readInboxRecovery()?.queued.tree?.map((item) => item.status)).toEqual([
      'queued',
      'delivered',
      'uncertain',
    ])
  })

  it('drops ephemeral blob URLs while preserving image data and storage keys', () => {
    writeInboxRecovery({
      queued: {},
      restores: {},
      settled: [],
      drafts: {
        tree: {
          text: '',
          attachments: [
            { mimeType: 'image/png', data: 'inline', s3Key: 'key', url: 'blob:expired' },
          ],
        },
      },
    })
    expect(readInboxRecovery()?.drafts?.tree?.attachments).toEqual([
      { mimeType: 'image/png', data: 'inline', s3Key: 'key' },
    ])
  })
  it('uses stable user identity and isolates different users', () => {
    writeJsonCache('authUser', { sub: 'user-a', name: 'old' })
    expect(
      writeInboxRecovery({
        queued: {},
        restores: {},
        settled: [],
        drafts: { tree: { text: 'mine' } },
      })
    ).toBe(true)
    writeJsonCache('authUser', { sub: 'user-a', name: 'new' })
    expect(readInboxRecovery()?.drafts?.tree?.text).toBe('mine')
    writeJsonCache('authUser', { sub: 'user-b' })
    expect(readInboxRecovery()).toBeUndefined()
    clearInboxRecovery()
    writeJsonCache('authUser', { sub: 'user-a' })
    expect(readInboxRecovery()).toBeUndefined()
  })
})
