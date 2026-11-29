import { shouldShowTimeSeparator } from './conversationLabels'
import type { AguiEvent } from '@/shared/types/agui'
import { previousContentAt } from '@/shared/api/sse/mochyProfile'
import type { Message } from '../types'

export interface ContentSpan {
  start?: number
  end?: number
  previous?: number
}
export interface ContentTiming {
  body?: ContentSpan
  tools?: Record<string, ContentSpan>
}

export const timingOf = (extra?: Record<string, unknown>): ContentTiming =>
  (extra?.['_content_timing'] as ContentTiming | undefined) ?? {}

export const spanFields = (span?: ContentSpan): Partial<Message> =>
  span?.start
    ? {
        timestamp: span.start,
        contentEnd: span.end ?? span.start,
        previousContentAt: span.previous,
      }
    : {}

// Thinking shares the first tool row until a body exists. Both use the same
// span after history loading and live segmentation.
export const joinedSpan = (first?: ContentSpan, next?: ContentSpan): ContentSpan | undefined => {
  if (!first?.start) return next
  if (!next?.start) return first
  return { ...first, end: Math.max(first.end ?? first.start, next.end ?? next.start) }
}

export const touchContent = (msg: Message, event: AguiEvent, replyRun?: string) => {
  const at = event.timestamp ?? Date.now()
  if (!msg.contentEnd) {
    msg.timestamp = at
    msg.previousContentAt = previousContentAt(event)
  }
  msg.contentEnd = at
  msg.replyRun = replyRun
}

export const separatesToolPrelude = (message: Message, event: AguiEvent) =>
  !!message.reasoning_content &&
  shouldShowTimeSeparator(message, {
    timestamp: event.timestamp ?? Date.now(),
    previousContentAt: previousContentAt(event),
  })
