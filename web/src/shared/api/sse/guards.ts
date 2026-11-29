import type { WireEvent } from '@/shared/types'

// A frame's payload, parsed: an object naming its event type. Which events
// and members are valid is decided after the stream's profile is known
// (mochyProfile's reader, then agui.isAguiEvent), so members this layer
// does not know stay on the event for the layers above.

export type ParseInvalidKind = 'empty' | 'json_parse_failed' | 'schema_mismatch'
export interface ParseInvalidInfo {
  kind: ParseInvalidKind
  payload: string
}

const isTypedObject = (value: unknown): value is WireEvent =>
  typeof value === 'object' &&
  value !== null &&
  !Array.isArray(value) &&
  typeof (value as { type?: unknown }).type === 'string'

export const parseAgUiEventPayload = (
  payload: string,
  onInvalid?: (info: ParseInvalidInfo) => void
): WireEvent | null => {
  const trimmed = payload.trim()
  if (!trimmed) {
    onInvalid?.({ kind: 'empty', payload })
    return null
  }

  try {
    const parsed = JSON.parse(trimmed) as unknown
    if (isTypedObject(parsed)) return parsed
    onInvalid?.({ kind: 'schema_mismatch', payload })
    return null
  } catch {
    onInvalid?.({ kind: 'json_parse_failed', payload })
    return null
  }
}
