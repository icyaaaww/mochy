import { describe, expect, it } from 'vitest'
import type { WireEvent } from '@/shared/types'
import type { AguiEvent, AguiEventOf } from '@/shared/types/agui'
import streams from './testdata/profile-streams.json'
import {
  createWireReader,
  mochyName,
  previousContentAt,
  runInfo,
  toolResultDisplay,
  upcast,
} from './mochyProfile'

// One stream as the server writes it in each profile, frame for frame
// (internal/run/sse TestProfileStreamsForTheWebClient).
const stop = streams.find((s) => s.name === 'stop')
const p2 = (stop?.p2 ?? []) as WireEvent[]
const p3 = (stop?.p3 ?? []) as AguiEvent[]

const readAll = (events: WireEvent[]) => {
  const read = createWireReader()
  return events.map(read)
}

describe('the profile 3 reader', () => {
  it('reads a profile 2 stream as the server writes it in profile 3', () => {
    expect(p3.length).toBeGreaterThan(0)
    expect(readAll(p2)).toEqual(p3)
  })

  it('passes a profile 3 stream through unchanged', () => {
    expect(readAll(p3)).toEqual(p3)
  })

  it('reads what AG-UI 1.0 does not describe, or describes otherwise, as nothing', () => {
    const read = createWireReader()
    read(p3[0] as AguiEvent)
    expect(
      read({ type: 'TEXT_MESSAGE_DELTA', messageId: 'm', delta: 'x' } as never)
    ).toBeUndefined()
    expect(
      read({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'm', delta: 4 } as never)
    ).toBeUndefined()
  })

  it('takes each stream’s profile from its own RUN_STARTED', () => {
    const read = createWireReader()
    read(p3[0] as AguiEvent)
    expect(read({ type: 'CUSTOM', name: 'mochy.replay_end', value: {} })).toEqual({
      type: 'CUSTOM',
      name: 'mochy.replay_end',
      value: {},
    })
    read({ type: 'RUN_STARTED', threadId: 't2', runId: 'r2' })
    expect(read({ type: 'CUSTOM', name: 'replay_end' })).toEqual({
      type: 'CUSTOM',
      name: 'mochy.replay_end',
      value: {},
    })
  })

  it('reads events before any RUN_STARTED as profile 2', () => {
    const read = createWireReader()
    expect(read({ type: 'RUN_ERROR', code: 'RUN_ACTIVE', message: 'busy' })).toEqual({
      type: 'RUN_ERROR',
      code: 'RUN_ACTIVE',
      message: 'busy',
    })
  })
})

describe('upcast', () => {
  it('drops the time a profile 2 frame was written; the content time is the timestamp', () => {
    const written = { type: 'TEXT_MESSAGE_END', messageId: 'm', timestamp: 5 } as WireEvent
    expect(upcast(written as never)).toEqual({ type: 'TEXT_MESSAGE_END', messageId: 'm' })
    expect(upcast({ type: 'TEXT_MESSAGE_END', messageId: 'm', contentAt: 7 })).toEqual({
      type: 'TEXT_MESSAGE_END',
      messageId: 'm',
      timestamp: 7,
    })
  })

  it('makes a stop the cancelled outcome of the run, and leaves other errors errors', () => {
    const ids = { threadId: 't', runId: 'r' }
    expect(
      upcast({ type: 'RUN_ERROR', code: 'cancelled', message: 'run was cancelled' }, ids)
    ).toEqual({ type: 'RUN_FINISHED', threadId: 't', runId: 'r', outcome: { type: 'cancelled' } })
    expect(upcast({ type: 'RUN_ERROR', code: 'quota', message: 'no credit' }, ids)).toEqual({
      type: 'RUN_ERROR',
      code: 'quota',
      message: 'no credit',
    })
  })

  it('writes the members 1.0 requires that a profile 2 event lacks empty, as the server does', () => {
    const started = upcast({ type: 'RUN_STARTED', threadId: 't', mode: 'chat' })
    expect(started).toMatchObject({ runId: '', protocolVersion: '1.0' })
    expect(runInfo(started as AguiEventOf<'RUN_STARTED'>).mode).toBe('chat')
    expect(upcast({ type: 'RUN_FINISHED' })).toEqual({
      type: 'RUN_FINISHED',
      threadId: '',
      runId: '',
    })
  })

  it.each([
    ['image_content', { url: 'u', ref: 'attachment:/m/0' }],
    ['message_display', { image_gen: { model: 'gpt-image' } }],
  ])('names %s’s message message_id', (name, rest) => {
    expect(upcast({ type: 'CUSTOM', name, value: { messageId: 'm', ...rest } })).toEqual({
      type: 'CUSTOM',
      name: `mochy.${name}`,
      value: { message_id: 'm', ...rest },
    })
  })

  it('leaves the value of another CUSTOM event as sent', () => {
    expect(upcast({ type: 'CUSTOM', name: 'message_usage', value: { messageId: 'm' } })).toEqual({
      type: 'CUSTOM',
      name: 'mochy.message_usage',
      value: { messageId: 'm' },
    })
  })
})

describe('reading what Mochy adds', () => {
  const custom = (name: string): AguiEventOf<'CUSTOM'> => ({ type: 'CUSTOM', name, value: {} })

  it('names only its own CUSTOM events', () => {
    expect(mochyName(custom('mochy.message_usage'))).toBe('message_usage')
    expect(mochyName(custom('message_usage'))).toBeUndefined()
    expect(mochyName(custom('acme.message_usage'))).toBeUndefined()
  })

  it('ignores run fields of the wrong type', () => {
    const started: AguiEventOf<'RUN_STARTED'> = {
      type: 'RUN_STARTED',
      threadId: 't',
      runId: 'r',
      metadata: { 'mochy.model': 4, 'mochy.mode': 'sideways', 'mochy.execId': 'e' },
    }
    expect(runInfo(started)).toMatchObject({ model: undefined, mode: undefined, execId: 'e' })
  })

  it('reads the time of the content before', () => {
    const event: AguiEvent = {
      type: 'TEXT_MESSAGE_CONTENT',
      messageId: 'm',
      delta: 'x',
      metadata: { 'mochy.previousContentAt': 10 },
    }
    expect(previousContentAt(event)).toBe(10)
    expect(previousContentAt({ type: 'TEXT_MESSAGE_END', messageId: 'm' })).toBeUndefined()
  })

  it('reads a tool result’s display only when it is an object', () => {
    const result = (metadata?: Record<string, unknown>): AguiEventOf<'TOOL_CALL_RESULT'> => ({
      type: 'TOOL_CALL_RESULT',
      messageId: 'm',
      toolCallId: 'c',
      content: 'ok',
      metadata,
    })
    const display = { background_task: { task_id: 't', status: 'running' } }
    expect(toolResultDisplay(result({ 'mochy.display': display }))).toEqual(display)
    for (const odd of ['x', [display], null, 1])
      expect(toolResultDisplay(result({ 'mochy.display': odd }))).toBeUndefined()
    expect(toolResultDisplay(result({ 'acme.display': display }))).toBeUndefined()
    expect(toolResultDisplay(result())).toBeUndefined()
  })
})
