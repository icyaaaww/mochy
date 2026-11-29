import type { RunInfo } from '@/shared/api/sse/mochyProfile'
import type { Message } from '../types'

export type ResumeFrom = string | 'round' | undefined

export interface StreamCursor {
  cursor: string | undefined
}

export const createStreamCursor = (): StreamCursor => ({
  cursor: undefined,
})

export const resetStreamCursor = (cursor: StreamCursor): void => {
  cursor.cursor = undefined
}

export const recordStreamCursor = (cursor: StreamCursor, id: string | undefined): void => {
  if (id) cursor.cursor = id
}

export const cursorSignature = (cursor: StreamCursor): string => cursor.cursor ?? ''

export const nextResumeFrom = (cursor: StreamCursor, dbHoldsEarlierRounds: boolean): ResumeFrom => {
  if (cursor.cursor) return cursor.cursor
  return dbHoldsEarlierRounds ? 'round' : undefined
}

export const hasCursorGap = (bound: boolean, from: ResumeFrom, run: RunInfo): boolean => {
  if (!bound || from === 'round') return false
  // Native run/sse: resumeCursor without liveCursor signals an evicted/lost cursor.
  return run.resumeCursor !== undefined && run.liveCursor === undefined
}

// A round resume after history that was read before the run's last round ended:
// the streamed round does not follow what the list holds.
export const hasRoundGap = (from: ResumeFrom, run: RunInfo, held: Message[] | undefined): boolean =>
  from === 'round' &&
  !!run.roundAfter &&
  !held?.some((m) => (m.sourceMessageId ?? m.id) === run.roundAfter)

export const hasLiveBacklog = (run: RunInfo): boolean =>
  run.liveCursor !== undefined && run.liveCursor !== run.resumeCursor
