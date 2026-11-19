import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { RunAgentInput } from '@/shared/types'
import { chatApiClient } from '@/shared/api/base'
import { ApiClientError } from '@/shared/api/errors'
import { cancelRunAdmission, streamChatMessage } from '@/shared/api/chatApi'

vi.mock('@/shared/api/base', () => ({
  chatApiClient: { post: vi.fn() },
  getRuntimeApiUrl: (path: string) => 'http://test-api' + path,
  isAuthEnabled: false,
  notifyUnauthorized: vi.fn(),
}))
vi.mock('@/shared/services/clientExecutor', () => ({
  getClientExecutorContext: () => ({ clientInstanceId: 'client-1' }),
}))

const response = (...events: object[]) =>
  new Response(events.map((event) => 'data: ' + JSON.stringify(event) + '\n\n').join(''), {
    headers: { 'content-type': 'text/event-stream' },
  })
const started = { type: 'RUN_STARTED', threadId: 'tree-1', runId: 'run-1', sessionId: 'branch-1' }
const finished = { type: 'RUN_FINISHED', threadId: 'tree-1', runId: 'run-1' }
const operation = (): RunAgentInput => ({
  runId: 'run-1',
  threadId: 'tree-1',
  sessionId: 'session-1',
  continue: true,
  messages: [],
  forwardedProps: { model: 'model-1' },
})

describe('run admission retries', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })
  afterEach(() => {
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  it.each([
    ['ordinary turn', {}],
    ['continue', { continue: true }],
    ['regenerate', { regenerate: true }],
    ['branch', { branchParentMessageId: 9 }],
    ['root branch', { branchFromRoot: true }],
  ])('retries %s with the same frozen payload and run identity', async (_, mode) => {
    const input = { ...operation(), continue: undefined, ...mode }
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(new Response('unavailable', { status: 503 }))
      .mockRejectedValueOnce(new TypeError('connection reset'))
      .mockResolvedValueOnce(response(started, finished))
    const onRetry = vi.fn()
    const done = streamChatMessage(input, { onRetry })
    input.forwardedProps!.model = 'changed-after-click'
    await vi.advanceTimersByTimeAsync(3000)
    await done
    expect(fetch).toHaveBeenCalledTimes(3)
    const bodies = fetch.mock.calls.map(([, init]) => init?.body)
    expect(new Set(bodies).size).toBe(1)
    expect(JSON.parse(bodies[0] as string)).toMatchObject({
      runId: 'run-1',
      forwardedProps: { model: 'model-1' },
      clientInstanceId: 'client-1',
    })
    expect(onRetry).toHaveBeenCalledTimes(2)
  })

  it.each([502, 503, 504])('waits through HTTP %i before acceptance', async (status) => {
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(new Response('unavailable', { status }))
      .mockResolvedValueOnce(response(started, finished))
    const done = streamChatMessage(operation(), {})
    await vi.advanceTimersByTimeAsync(1000)
    await done
    expect(fetch).toHaveBeenCalledTimes(2)
  })

  it.each([400, 401, 403, 409, 429, 500])('does not retry HTTP %i', async (status) => {
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(new Response('rejected', { status }))
    await expect(streamChatMessage(operation(), {})).rejects.toMatchObject({ status })
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('retries a lost response before RUN_STARTED, but never after it', async () => {
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(response())
      .mockResolvedValueOnce(response(started))
    const onEvent = vi.fn()
    const done = streamChatMessage(operation(), { onEvent })
    const rejection = expect(done).rejects.toThrow('流式连接中断')
    await vi.advanceTimersByTimeAsync(1000)
    await rejection
    expect(fetch).toHaveBeenCalledTimes(2)
    expect(onEvent).toHaveBeenCalledExactlyOnceWith(started, undefined)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('recovers a lost ordinary-send response as the original queued receipt', async () => {
    const turn = {
      threadId: 'tree-queued',
      sessionId: 'session-queued',
      id: 42,
      submission_id: 'run-1',
      status: 'pending',
      message: { role: 'user', content: 'hello' },
    }
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockRejectedValueOnce(new TypeError('response lost'))
      .mockResolvedValueOnce(new Response(JSON.stringify(turn), { status: 202 }))
    const onQueued = vi.fn(),
      onEvent = vi.fn(),
      onDone = vi.fn(),
      onError = vi.fn()
    const done = streamChatMessage(
      { ...operation(), continue: undefined },
      { onQueued, onEvent, onDone, onError }
    )
    await vi.advanceTimersByTimeAsync(1000)
    await done
    expect(fetch).toHaveBeenCalledTimes(2)
    expect(fetch.mock.calls[0]?.[1]?.body).toBe(fetch.mock.calls[1]?.[1]?.body)
    expect(onQueued).toHaveBeenCalledExactlyOnceWith(turn)
    expect(onEvent).not.toHaveBeenCalled()
    expect(onDone).not.toHaveBeenCalled()
    expect(onError).not.toHaveBeenCalled()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('does not retry a terminal business RUN_ERROR', async () => {
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      response({
        type: 'RUN_ERROR',
        message: 'operation rejected',
        code: 'CONFLICT',
      })
    )
    const onDone = vi.fn()
    await streamChatMessage(operation(), { onDone })
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(onDone).toHaveBeenCalledOnce()
  })

  it('does not retry when the transport breaks after a terminal event', async () => {
    let reads = 0
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue({
      ok: true,
      body: {
        getReader: () => ({
          read: async () => {
            if (reads++ === 0)
              return {
                done: false,
                value: new TextEncoder().encode(
                  'data: ' + JSON.stringify({ type: 'RUN_ERROR', message: 'rejected' }) + '\n\n'
                ),
              }
            throw new TypeError('connection reset')
          },
        }),
      },
    } as unknown as Response)
    const onDone = vi.fn()
    await expect(streamChatMessage(operation(), { onDone })).rejects.toMatchObject({
      kind: 'network',
    })
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(onDone).toHaveBeenCalledOnce()
  })

  it('cancels immediately while waiting and never resubmits', async () => {
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('', { status: 503 }))
    const abort = new AbortController()
    const done = streamChatMessage(operation(), {}, abort.signal)
    const rejection = expect(done).rejects.toMatchObject({ kind: 'abort' })
    await vi.advanceTimersByTimeAsync(0)
    abort.abort()
    await rejection
    await vi.advanceTimersByTimeAsync(6000)
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('retries exact cancellation through an outage until its durable receipt', async () => {
    const post = vi
      .mocked(chatApiClient.post)
      .mockReset()
      .mockRejectedValueOnce(
        new ApiClientError({ kind: 'http', status: 503, message: 'unavailable' })
      )
      .mockRejectedValueOnce(new TypeError('offline'))
      .mockResolvedValueOnce({ data: { status: 'cancelled' } })
    const cancellation = cancelRunAdmission('run/id-1')
    await vi.advanceTimersByTimeAsync(3000)
    await cancellation
    expect(post).toHaveBeenCalledTimes(3)
    for (const [url, body] of post.mock.calls) {
      expect(url).toBe('/api/v1/runs/run%2Fid-1/cancel')
      expect(body).toBeUndefined()
    }
  })

  it('does not retry a conflicting cancellation identity', async () => {
    const post = vi
      .mocked(chatApiClient.post)
      .mockReset()
      .mockRejectedValue(new ApiClientError({ kind: 'http', status: 409, message: 'conflict' }))
    await expect(cancelRunAdmission('run-1')).rejects.toMatchObject({ status: 409 })
    expect(post).toHaveBeenCalledTimes(1)
  })

  it('requires stable run identity for admission retries', async () => {
    const fetch = vi.spyOn(globalThis, 'fetch').mockRejectedValue(new TypeError('offline'))
    await expect(streamChatMessage({ ...operation(), runId: undefined }, {})).rejects.toMatchObject(
      { kind: 'network' }
    )
    expect(fetch).toHaveBeenCalledTimes(1)
  })
})
