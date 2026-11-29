import { describe, expect, it, vi } from 'vitest'
import { parseAgUiEventPayload } from '@/shared/api/sse/guards'

describe('parseAgUiEventPayload', () => {
  it('returns an object naming its type with every member it has', () => {
    const event = { type: 'RUN_STARTED', threadId: 't1', runId: 'r1', sessionId: 'b1', extra: 1 }
    expect(parseAgUiEventPayload(JSON.stringify(event))).toEqual(event)
  })

  it('leaves judging the event to the stream’s reader: unknown types and members pass', () => {
    const legacy = { type: 'TEXT_MESSAGE_DELTA', messageId: 'm1', delta: 'x' }
    expect(parseAgUiEventPayload(JSON.stringify(legacy))).toEqual(legacy)
  })

  it.each([
    ['', 'empty'],
    ['{not json', 'json_parse_failed'],
    ['[{"type":"RUN_STARTED"}]', 'schema_mismatch'],
    ['{"messageId":"m1"}', 'schema_mismatch'],
    ['{"type":3}', 'schema_mismatch'],
  ])('rejects %j as %s', (payload, kind) => {
    const onInvalid = vi.fn()
    expect(parseAgUiEventPayload(payload, onInvalid)).toBeNull()
    expect(onInvalid).toHaveBeenCalledWith({ kind, payload })
  })
})
