import type { Event as CoreEvent } from '@ag-ui/core'

// @ag-ui/core types each event's `type` as a member of its EventType enum.
// Imported for types only, the stream compares plain strings, so each event
// takes its type's string value instead.
type WithStringType<E> = E extends { type: infer T extends string }
  ? Omit<E, 'type'> & { type: `${T}` }
  : never

/** One AG-UI 1.0 event, as @ag-ui/core describes it. */
export type AguiEvent = WithStringType<CoreEvent>

export type AguiEventType = AguiEvent['type']

export type AguiEventOf<T extends AguiEventType> = Extract<AguiEvent, { type: T }>
