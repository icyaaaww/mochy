import type { Message } from '../types'
import type { ModelResolver } from '@/shared/lib/modelRef'
import { displaySources } from '../groupToolCallMessages'

export const TIME_SEPARATOR_GAP_MS = 5 * 60 * 1000

type Timed = Pick<Message, 'timestamp' | 'contentEnd' | 'previousContentAt'>
const validTime = (at: number | undefined): at is number =>
  typeof at === 'number' && Number.isFinite(at) && at > 0
const sameDay = (a: number, b: number) => new Date(a).toDateString() === new Date(b).toDateString()

export const shouldShowTimeSeparator = (prev: Timed | undefined, cur: Timed): boolean => {
  if (!validTime(cur.timestamp)) return false
  if (!prev || !validTime(prev.timestamp)) return true
  const last = prev.contentEnd ?? prev.timestamp
  // Later text in an earlier bubble must not erase an existing boundary.
  const before =
    last > cur.timestamp && validTime(cur.previousContentAt)
      ? Math.max(prev.timestamp, Math.min(last, cur.previousContentAt))
      : last
  return !sameDay(before, cur.timestamp) || cur.timestamp - before > TIME_SEPARATOR_GAP_MS
}

export interface ConversationLabel {
  showTime: boolean
  hideLabel: boolean
}

const speakerModelOf = (m: Message, resolveModel?: ModelResolver) => {
  const raw = m.speakerModel ?? m.model
  return resolveModel ? resolveModel(raw) : raw
}

const sameSpeaker = (a: Message, b: Message, resolveModel?: ModelResolver) =>
  a.agent === b.agent &&
  speakerModelOf(a, resolveModel) === speakerModelOf(b, resolveModel) &&
  a.mode === b.mode

/** Time and attribution are independent. Notices only end attribution when
 * they start a new execution; a date separator never does. */
export function conversationLabels(
  messages: readonly Message[],
  superseded?: ReadonlySet<Message>,
  resolveModel?: ModelResolver
): ConversationLabel[] {
  const folded = (m: Message) => superseded?.has(displaySources(m).members[0]!) ?? !!m.superseded
  let previous: Timed | undefined
  let speaker: Message | undefined
  return messages.map((message) => {
    const showTime = shouldShowTimeSeparator(previous, message)
    const hideLabel =
      message.role === 'assistant' &&
      !!speaker &&
      sameSpeaker(speaker, message, resolveModel) &&
      folded(speaker) === folded(message) &&
      !(speaker.replyRun && message.replyRun && speaker.replyRun !== message.replyRun)
    if (validTime(message.timestamp)) {
      previous = {
        timestamp: message.timestamp,
        contentEnd: Math.max(previous?.contentEnd ?? 0, message.contentEnd ?? message.timestamp),
      }
    }
    if (message.role === 'assistant') speaker = message
    else if (!(message.hidden && message.continuesRun)) speaker = undefined
    return { showTime, hideLabel }
  })
}
