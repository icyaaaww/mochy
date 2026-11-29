import { describe, expect, it } from 'vitest'
import { contentImages, contentText, isAguiEvent, isCancelled, requiredText } from './agui'

describe('isAguiEvent', () => {
  it.each([
    { type: 'RUN_STARTED', threadId: 't', runId: 'r' },
    { type: 'RUN_FINISHED', threadId: 't', runId: 'r', outcome: { type: 'cancelled' } },
    { type: 'RUN_ERROR', message: 'boom' },
    { type: 'TEXT_MESSAGE_CONTENT', messageId: 'm', delta: '' },
    { type: 'TOOL_CALL_START', toolCallId: 'c', toolCallName: 'Read' },
    { type: 'TOOL_CALL_RESULT', messageId: 'm', toolCallId: 'c', content: 'ok' },
    { type: 'TOOL_CALL_RESULT', messageId: 'm', toolCallId: 'c', content: [] },
    { type: 'CUSTOM', name: 'acme.x', value: null },
    { type: 'ACTIVITY_SNAPSHOT', messageId: 'a', activityType: 'plan', content: {} },
    { type: 'STEP_FINISHED', stepName: 's', timestamp: 3, metadata: { 'acme.k': 1 } },
    // Events the client does nothing with are still the protocol's.
    { type: 'SUBAGENT_STARTED', subagentRunId: 's', name: 'helper' },
    { type: 'STATE_DELTA', delta: [] },
    { type: 'MESSAGES_SNAPSHOT', messages: [] },
    { type: 'TEXT_MESSAGE_CHUNK' },
  ])('accepts %j', (event) => {
    expect(isAguiEvent(event)).toBe(true)
  })

  it.each([
    ['an unknown type', { type: 'TEXT_MESSAGE_DELTA', messageId: 'm', delta: 'x' }],
    ['a missing required member', { type: 'STEP_FINISHED' }],
    [
      'a required member of the wrong kind',
      { type: 'TEXT_MESSAGE_CONTENT', messageId: 'm', delta: 42 },
    ],
    ['no value on CUSTOM', { type: 'CUSTOM', name: 'acme.x' }],
    [
      'content that is not an object',
      { type: 'ACTIVITY_SNAPSHOT', messageId: 'a', activityType: 'p', content: 1 },
    ],
    ['a timestamp that is not a number', { type: 'RUN_ERROR', message: 'x', timestamp: '1' }],
    ['metadata that is not an object', { type: 'RUN_ERROR', message: 'x', metadata: [] }],
    ['no type', { messageId: 'm' }],
    ['not an object', ['RUN_ERROR']],
  ])('rejects %s', (_, event) => {
    expect(isAguiEvent(event)).toBe(false)
  })

  it('names the text members a type requires', () => {
    expect(requiredText('TOOL_CALL_RESULT')).toEqual(['messageId', 'toolCallId'])
    expect(requiredText('FUTURE_EVENT')).toEqual([])
  })
})

describe('reading the protocol', () => {
  it('tells a cancelled run from a finished one', () => {
    const finished = (outcome?: { type: 'cancelled' } | { type: 'success' }) =>
      isCancelled({ type: 'RUN_FINISHED', threadId: 't', runId: 'r', outcome })
    expect([finished({ type: 'cancelled' }), finished({ type: 'success' }), finished()]).toEqual([
      true,
      false,
      false,
    ])
  })

  it('reads a tool result’s text from either content form', () => {
    expect(contentText('ok')).toBe('ok')
    expect(
      contentText([
        { type: 'text', text: 'a' },
        { type: 'image', source: { type: 'url', value: 'u' } },
        { type: 'text', text: 'b' },
      ])
    ).toBe('ab')
  })

  it('reads a tool result’s images as img srcs, in part order', () => {
    expect(
      contentImages([
        { type: 'text', text: 'Read image: a.png' },
        { type: 'image', source: { type: 'url', value: '/blob/a?sig=1', mimeType: 'image/png' } },
        { type: 'image', source: { type: 'file', value: 'file-abc', provider: 'openai' } },
        { type: 'image', source: { type: 'data', value: 'AAAA', mimeType: 'image/jpeg' } },
        { type: 'image', source: { type: 'url', value: 'https://s3.example.com/b.png' } },
        { type: 'document', source: { type: 'url', value: 'https://example.com/a.pdf' } },
      ])
    ).toEqual(['/blob/a?sig=1', 'data:image/jpeg;base64,AAAA', 'https://s3.example.com/b.png'])
  })

  it('reads no images from text content', () => {
    expect(contentImages('Read image: a.png')).toEqual([])
    expect(contentImages([])).toEqual([])
    expect(contentImages([{ type: 'text', text: 'ok' }])).toEqual([])
  })
})
