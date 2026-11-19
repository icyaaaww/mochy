import { beforeEach, describe, expect, it } from 'vitest'
import { readAppStorage, writeAppStorage } from '@/shared/lib/storage/appStorage'
import { readJsonCache, writeJsonCache } from '@/shared/lib/storage/jsonCache'
import {
  forgetLastConversationMessages,
  readLastConversationMessages,
  writeLastConversationMessages,
} from './lastConversationCache'
import type { Message } from './types'

const message = (id: string, content = id): Message => ({
  id,
  conversationId: 'conv',
  role: 'assistant',
  content,
  timestamp: 1,
})

describe('lastConversationCache', () => {
  beforeEach(() => localStorage.clear())

  it('returns the history last written for that conversation and branch', () => {
    const history = [message('m1'), message('m2')]
    writeLastConversationMessages('conv', 'sess', history)

    expect(readLastConversationMessages('conv', 'sess')).toEqual(history)
  })

  it('keeps only the latest conversation', () => {
    writeLastConversationMessages('conv', 'sess', [message('m1')])
    writeLastConversationMessages('other', 'sess-2', [message('m2')])

    expect(readLastConversationMessages('conv', 'sess')).toBeNull()
    expect(readLastConversationMessages('other', 'sess-2')).toEqual([message('m2')])
  })

  it('misses for another conversation or another branch of it', () => {
    writeLastConversationMessages('conv', 'sess', [message('m1')])

    expect(readLastConversationMessages('other', 'sess')).toBeNull()
    expect(readLastConversationMessages('conv', 'sess-2')).toBeNull()
  })

  it('does not keep a history over its size budget, nor the one before it', () => {
    writeLastConversationMessages('conv', 'sess', [message('m1')])
    writeLastConversationMessages('big', 'sess', [message('m2', 'x'.repeat(1_000_001))])

    expect(readLastConversationMessages('big', 'sess')).toBeNull()
    expect(readLastConversationMessages('conv', 'sess')).toBeNull()
    expect(readAppStorage('lastConversationMessages')).toBeNull()
  })

  it('misses on a corrupt or outdated entry', () => {
    writeAppStorage('lastConversationMessages', '{not json')
    expect(readLastConversationMessages('conv', 'sess')).toBeNull()

    writeAppStorage(
      'lastConversationMessages',
      JSON.stringify({ v: 0, data: { conversationId: 'conv', sessionId: 'sess', messages: [] } })
    )
    expect(readLastConversationMessages('conv', 'sess')).toBeNull()
  })

  it('misses for another account signed in on the device', () => {
    writeJsonCache('authUser', { sub: 'user-a' })
    writeLastConversationMessages('conv', 'sess', [message('m1')])
    expect(readLastConversationMessages('conv', 'sess')).toEqual([message('m1')])

    writeJsonCache('authUser', { sub: 'user-b' })
    expect(readLastConversationMessages('conv', 'sess')).toBeNull()
  })

  it('stores the same entry writeJsonCache would, so any cache reader takes it', () => {
    writeJsonCache('authUser', { sub: 'user-a' })
    const history = [message('m1', 'quote " and \\ backslash\nnew line')]
    writeLastConversationMessages('conv', 'sess', history)

    expect(readJsonCache('lastConversationMessages', 1)).toEqual({
      account: 'user-a',
      conversationId: 'conv',
      sessionId: 'sess',
      messages: history,
    })
  })

  it('forgets on request', () => {
    writeLastConversationMessages('conv', 'sess', [message('m1')])
    forgetLastConversationMessages()

    expect(readLastConversationMessages('conv', 'sess')).toBeNull()
  })
})
