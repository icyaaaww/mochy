import type { Message } from '../types'

export type TurnRow = Pick<Message, 'id' | 'role' | 'continuesRun'>

/**
 * A turn runs from a user message to the next one that does not continue the run: a
 * notice delivered inside a run joins that run's turn.
 */
export const startsTurn = (message: Pick<Message, 'role' | 'continuesRun'>): boolean =>
  message.role === 'user' && !message.continuesRun

/** The ids of the latest turn: the message that starts it and everything after. */
export function latestTurnIds(messages: readonly TurnRow[]): Set<string> {
  const start = Math.max(0, messages.map(startsTurn).lastIndexOf(true))
  return new Set(messages.slice(start).map((m) => m.id))
}
