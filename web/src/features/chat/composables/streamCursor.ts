import type { AgUiRunStartedEvent } from '@/shared/types'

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

export const hasCursorGap = (
  bound: boolean,
  from: ResumeFrom,
  event: AgUiRunStartedEvent
): boolean => {
  if (!bound || from === 'round') return false
  // Native run/sse: resumeCursor without liveCursor signals an evicted/lost cursor.
  return event.resumeCursor !== undefined && event.liveCursor === undefined
}

export const hasLiveBacklog = (event: AgUiRunStartedEvent): boolean =>
  event.liveCursor !== undefined && event.liveCursor !== event.resumeCursor
