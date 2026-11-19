import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { chatApiClient } from '@/shared/api/base'
import { nativeTransport, setTransport, transportFetch } from '@/shared/api/transport'
import {
  encodeBytes,
  REDACTED,
  requestKey,
  type RecordingBundle,
  type RecordingEvent,
} from '@/shared/experience/types'
import type { RunAgentInput } from '@/shared/types'
import { createReplayTransport, type ReplayTransport } from './replayTransport'
import { bodyMismatch } from './requestBody'

// Requirements under test (client replay, request bodies):
// - every non-GET request, axios and fetch, is compared with the recorded body
// - only values the replayed page cannot reproduce are ignored (run/message
//   ids, client executor, presence client/seq, masked credentials)
// - the same request passes; a changed message list, model parameter or branch
//   start stops playback at the first difference, through the existing report
// - standing entries and recordings without a body are not compared

const run = (over: Partial<RunAgentInput> = {}): RunAgentInput =>
  ({
    threadId: 'tree_1',
    sessionId: 'sess_1',
    runId: 'run_recorded',
    messages: [{ id: '1700000000000', role: 'user', content: [{ type: 'text', text: '你好' }] }],
    forwardedProps: { model: 'deepseek-v4.1-flash', thinking: false, mode: 'agent' },
    clientInstanceId: 'instance-recorded',
    clientExecutorId: 'executor-recorded',
    ...over,
  }) as RunAgentInput
// The same run as a replayed page posts it: fresh ids, its own client instance.
const replayed = (over: Partial<RunAgentInput> = {}) =>
  run({
    runId: 'run_replayed',
    messages: [{ id: '1800000000000', role: 'user', content: [{ type: 'text', text: '你好' }] }],
    clientInstanceId: 'instance-replayed',
    clientExecutorId: 'executor-replayed',
    ...over,
  } as Partial<RunAgentInput>)
const text = (value: unknown) => JSON.stringify(value)

describe('bodyMismatch', () => {
  const CHAT = '/api/v1/chat'

  it('treats a run with fresh run, message and client executor ids as the recorded run', () => {
    expect(bodyMismatch(CHAT, text(replayed()), text(run()))).toBeUndefined()
  })

  it('stops at a changed message list', () => {
    const more = replayed({
      messages: [
        { id: 'a', role: 'user', content: [{ type: 'text', text: '你好' }] },
        { id: 'b', role: 'user', content: [{ type: 'text', text: '再来' }] },
      ],
    } as Partial<RunAgentInput>)
    expect(bodyMismatch(CHAT, text(more), text(run()))).toBe('.messages.length：发送 2，录制 1')
    const edited = replayed({
      messages: [{ id: 'a', role: 'user', content: [{ type: 'text', text: '您好' }] }],
    } as Partial<RunAgentInput>)
    expect(bodyMismatch(CHAT, text(edited), text(run()))).toBe(
      '.messages[0].content[0].text：发送 "您好"，录制 "你好"'
    )
  })

  it('stops at changed model parameters', () => {
    const model = replayed({
      forwardedProps: { model: 'gpt-4o-mini', thinking: false, mode: 'agent' },
    })
    expect(bodyMismatch(CHAT, text(model), text(run()))).toBe(
      '.forwardedProps.model：发送 "gpt-4o-mini"，录制 "deepseek-v4.1-flash"'
    )
    const thinking = replayed({
      forwardedProps: { model: 'deepseek-v4.1-flash', thinking: true, mode: 'agent' },
    })
    expect(bodyMismatch(CHAT, text(thinking), text(run()))).toBe(
      '.forwardedProps.thinking：发送 "high"，录制 "off"'
    )
  })

  it('reads a recorded thinking switch as the level it meant', () => {
    for (const [sent, recordedSwitch] of [
      ['off', false],
      ['high', true],
    ] as const) {
      const replay = replayed({
        forwardedProps: { model: 'deepseek-v4.1-flash', thinking: sent, mode: 'agent' },
      })
      const recording = run({
        forwardedProps: { model: 'deepseek-v4.1-flash', thinking: recordedSwitch, mode: 'agent' },
      })
      expect(bodyMismatch(CHAT, text(replay), text(recording))).toBeUndefined()
    }
  })

  it('stops at a changed branch start', () => {
    const recorded = text(run({ branchParentMessageId: 13 }))
    expect(bodyMismatch(CHAT, text(replayed({ branchParentMessageId: 12 })), recorded)).toBe(
      '.branchParentMessageId：发送 12，录制 13'
    )
    expect(bodyMismatch(CHAT, text(replayed({ branchFromRoot: true })), text(run()))).toBe(
      '.branchFromRoot：发送 true，录制 无'
    )
  })

  it('stops at a continue that switches channels where the recording did not', () => {
    const cont = { continue: true, messages: [] }
    expect(
      bodyMismatch(CHAT, text(replayed({ ...cont, switchChannel: true })), text(run(cont)))
    ).toBe('.switchChannel：发送 true，录制 无')
  })

  it('stops at a continue that went to another channel than the recording', () => {
    const cont = { continue: true, switchChannel: true, messages: [] }
    expect(
      bodyMismatch(
        CHAT,
        text(replayed({ ...cont, channel: 'p2' })),
        text(run({ ...cont, channel: 'p3' }))
      )
    ).toBe('.channel：发送 "p2"，录制 "p3"')
  })

  it("ignores AskUserQuestion presence's per-tab client id and counter, not its state", () => {
    const path = '/api/v1/sessions/tree_1/questions/call_1/presence'
    const recorded = text({ client: 'tab-a', seq: 7, watching: true, answering: false })
    expect(
      bodyMismatch(
        path,
        text({ client: 'tab-b', seq: 1, watching: true, answering: false }),
        recorded
      )
    ).toBeUndefined()
    expect(
      bodyMismatch(
        path,
        text({ client: 'tab-b', seq: 1, watching: false, answering: false }),
        recorded
      )
    ).toBe('.watching：发送 false，录制 true')
  })

  it('compares credentials as the recording masked them, everything else as sent', () => {
    const path = '/api/v1/providers'
    const recorded = text({ name: 'ark', api_key: REDACTED })
    expect(bodyMismatch(path, text({ name: 'ark', api_key: 'sk-live' }), recorded)).toBeUndefined()
    expect(bodyMismatch(path, text({ name: 'qianfan', api_key: 'sk-live' }), recorded)).toBe(
      '.name：发送 "qianfan"，录制 "ark"'
    )
  })

  it('compares a body that is not JSON as text, and an empty body as null', () => {
    expect(bodyMismatch('/api/v1/x', 'raw', 'raw')).toBeUndefined()
    expect(bodyMismatch('/api/v1/x', 'raw', 'other')).toBe('.：发送 "raw"，录制 "other"')
    expect(bodyMismatch('/api/v1/x', 'null', 'null')).toBeUndefined()
  })
})

describe('client replay compares non-GET request bodies', () => {
  let transport: ReplayTransport | undefined
  let errors: string[]
  let native: ReturnType<typeof vi.fn>
  let sequence = 0

  beforeEach(() => {
    vi.useFakeTimers({ now: 0 })
    errors = []
    native = vi.fn(() => Promise.reject(new Error('native request')))
    nativeTransport.adapter = native
    nativeTransport.fetch = native
  })
  afterEach(() => {
    transport?.dispose()
    transport = undefined
    setTransport()
    vi.useRealTimers()
    expect(native).not.toHaveBeenCalled()
  })

  const event = (
    kind: RecordingEvent['kind'],
    at: number,
    connection: string | undefined,
    meta: Record<string, unknown>,
    body?: string
  ): RecordingEvent => ({
    id: `e${++sequence}`,
    recording_id: 'r',
    source: 'client',
    kind,
    connection_id: connection,
    sequence,
    at: new Date(at).toISOString(),
    offset_ms: at,
    ...(body === undefined ? {} : { body: encodeBytes(new TextEncoder().encode(body)) }),
    meta,
  })
  const exchange = (method: string, url: string, body?: string, repeat = false) => {
    const id = `api-${++sequence}`
    const key = requestKey(method, url)
    return [
      event('api_request', 100, id, { url, method, key, ...(repeat ? { repeat } : {}) }, body),
      event('api_response', 150, id, { url, status: 200 }, '{"ok":true}'),
    ]
  }
  const chatStream = (body?: string) => [
    event('stream_open', 100, 'chat', { url: '/api/v1/chat', method: 'POST' }, body),
    event('stream_response', 120, 'chat', { status: 200, content_type: 'text/event-stream' }),
    event('stream_chunk', 130, 'chat', {}, 'data: {"type":"RUN_FINISHED"}\n\n'),
    event('stream_end', 140, 'chat', { error: '' }),
  ]
  const ANSWER = '/api/v1/sessions/tree_1/questions/call_1/answer'
  const PREFS = '/api/v1/preferences'
  function start(...events: RecordingEvent[][]) {
    const bundle: RecordingBundle = {
      schema_version: 1,
      events: [event('client_snapshot', 0, undefined, { state: {} }), ...events.flat()],
    }
    transport = createReplayTransport(
      bundle,
      () => Date.now(),
      (error) => errors.push(error)
    )
    transport.install()
    return transport
  }
  async function outcome<T>(request: Promise<T>, by = 1000) {
    const result = request.then(
      (value) => ({ value }),
      (error: unknown) => ({ error: String(error) })
    )
    await vi.advanceTimersByTimeAsync(by)
    return result
  }
  const send = (input: RunAgentInput) =>
    transportFetch('http://localhost/api/v1/chat', { method: 'POST', body: text(input) })

  it('fetch: the recorded run streams; a changed message list stops there, once', async () => {
    start(chatStream(text(run())))
    const same = await outcome(send(replayed()).then((r) => r.text()))
    expect(same).toEqual({ value: 'data: {"type":"RUN_FINISHED"}\n\n' })
    expect(errors).toEqual([])

    transport!.dispose()
    start(chatStream(text(run())))
    const edited = replayed({
      messages: [{ id: 'a', role: 'user', content: [{ type: 'text', text: '您好' }] }],
    } as Partial<RunAgentInput>)
    const changed = await outcome(send(edited))
    const message =
      '回放与录制不一致：POST /api/v1/chat 请求体 .messages[0].content[0].text：发送 "您好"，录制 "你好"'
    expect(changed).toEqual({ error: `Error: ${message}` })
    expect(errors).toEqual([message])
    expect(transport!.halted).toBe(true)
  })

  it('fetch: a changed branch start stops', async () => {
    start(chatStream(text(run({ branchParentMessageId: 13 }))))
    await outcome(send(replayed({ branchParentMessageId: 12 })))
    expect(errors).toEqual([
      '回放与录制不一致：POST /api/v1/chat 请求体 .branchParentMessageId：发送 12，录制 13',
    ])
  })

  it('axios: the recorded body answers; changed model parameters stop', async () => {
    start(exchange('PUT', PREFS, text({ default_model: 'deepseek-v4.1-flash', thinking: false })))
    const changed = await outcome(
      chatApiClient.put(PREFS, { default_model: 'gpt-4o-mini', thinking: false })
    )
    expect('error' in changed).toBe(true)
    expect(errors).toEqual([
      '回放与录制不一致：PUT /api/v1/preferences 请求体 .default_model：发送 "gpt-4o-mini"，录制 "deepseek-v4.1-flash"',
    ])

    transport!.dispose()
    errors = []
    start(exchange('POST', ANSWER, text({ answers: [{ selected: ['MySQL'] }] })))
    const same = await outcome(chatApiClient.post(ANSWER, { answers: [{ selected: ['MySQL'] }] }))
    expect(same).toMatchObject({ value: { status: 200, data: { ok: true } } })
    expect(errors).toEqual([])
  })

  it('axios: a mutation without a body is compared as null', async () => {
    start(exchange('POST', '/api/v1/sessions/tree_1/cancel', 'null'))
    const same = await outcome(chatApiClient.post('/api/v1/sessions/tree_1/cancel'))
    expect('value' in same).toBe(true)
    expect(errors).toEqual([])
  })

  it('does not compare standing entries or recordings that kept no body', async () => {
    start(
      exchange('POST', '/api/v1/sessions/tree_1/read', text({ run_ids: ['r1'] }), true),
      exchange('POST', ANSWER),
      chatStream()
    )
    const read = await outcome(
      chatApiClient.post('/api/v1/sessions/tree_1/read', { run_ids: ['r9'] })
    )
    const answer = await outcome(chatApiClient.post(ANSWER, { answers: [] }))
    const chat = await outcome(send(replayed({ branchFromRoot: true })))
    expect(['value' in read, 'value' in answer, 'value' in chat]).toEqual([true, true, true])
    expect(errors).toEqual([])
  })
})
