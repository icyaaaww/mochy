import { describe, expect, it } from 'vitest'
import {
  createStreamCursor,
  cursorSignature,
  hasCursorGap,
  hasLiveBacklog,
  hasRoundGap,
  nextResumeFrom,
  recordStreamCursor,
  resetStreamCursor,
} from './streamCursor'
import type { AgUiRunStartedEvent } from '@/shared/types'
import type { Message } from '../types'

const started = (extra: Partial<AgUiRunStartedEvent> = {}): AgUiRunStartedEvent => ({
  type: 'RUN_STARTED',
  threadId: 'tree-1',
  runId: 'run-1',
  ...extra,
})

describe('streamCursor', () => {
  it('records and resets opaque native cursors', () => {
    const cursor = createStreamCursor()
    expect(cursorSignature(cursor)).toBe('')
    expect(nextResumeFrom(cursor, false)).toBeUndefined()
    expect(nextResumeFrom(cursor, true)).toBe('round')

    recordStreamCursor(cursor, '1.4')
    expect(cursorSignature(cursor)).toBe('1.4')
    expect(nextResumeFrom(cursor, false)).toBe('1.4')
    expect(nextResumeFrom(cursor, true)).toBe('1.4')

    // Events without an SSE id (e.g. RUN_STARTED, replay_end) leave the cursor intact.
    recordStreamCursor(cursor, undefined)
    recordStreamCursor(cursor, '')
    expect(cursorSignature(cursor)).toBe('1.4')

    resetStreamCursor(cursor)
    expect(cursorSignature(cursor)).toBe('')
  })

  it('detects cursor loss when resumeCursor arrives without liveCursor', () => {
    const lost = started({ resumeCursor: '1.2' })
    const healthy = started({ resumeCursor: '1.2', liveCursor: '1.5' })
    const fresh = started()

    expect(hasCursorGap(true, '1.2', lost)).toBe(true)
    expect(hasCursorGap(true, '1.2', healthy)).toBe(false)
    expect(hasCursorGap(true, '1.2', fresh)).toBe(false)
    // Unbound streams and from=round resumes do not treat cursor metadata as a gap.
    expect(hasCursorGap(false, '1.2', lost)).toBe(false)
    expect(hasCursorGap(true, 'round', lost)).toBe(false)
  })

  it('reports live backlog only when liveCursor differs from resumeCursor', () => {
    expect(hasLiveBacklog(started({ resumeCursor: '1.2', liveCursor: '1.5' }))).toBe(true)
    expect(hasLiveBacklog(started({ resumeCursor: '1.2', liveCursor: '1.2' }))).toBe(false)
    expect(hasLiveBacklog(started({ resumeCursor: '1.2' }))).toBe(false)
    expect(hasLiveBacklog(started())).toBe(false)
  })

  it('reports a round gap only for a round resume whose last round the list does not hold', () => {
    const held = [{ id: 'local', sourceMessageId: 'm1' }, { id: 'm2' }] as Message[]
    expect(hasRoundGap('round', { roundAfter: 'm1' }, held)).toBe(false)
    expect(hasRoundGap('round', { roundAfter: 'm2' }, held)).toBe(false)
    expect(hasRoundGap('round', { roundAfter: 'm3' }, held)).toBe(true)
    expect(hasRoundGap('round', { roundAfter: 'm3' }, undefined)).toBe(true)
    expect(hasRoundGap('round', {}, held)).toBe(false)
    expect(hasRoundGap('1.2', { roundAfter: 'm3' }, held)).toBe(false)
  })
})
