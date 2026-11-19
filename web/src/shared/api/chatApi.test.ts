import { describe, expect, it, vi } from 'vitest'

const { mockStreamSse } = vi.hoisted(() => ({
  mockStreamSse: vi.fn(async () => {}),
}))

vi.mock('@/shared/api/base', () => ({
  chatApiClient: { get: vi.fn(), post: vi.fn(), delete: vi.fn(), patch: vi.fn() },
  getRuntimeApiUrl: (path: string) => `http://test-api${path}`,
  isAuthEnabled: false,
  notifyUnauthorized: vi.fn(),
}))

vi.mock('@/shared/services/clientExecutor', () => ({
  getClientExecutorContext: () => ({
    clientInstanceId: 'instance-1',
    clientExecutorId: 'executor-1',
  }),
}))

vi.mock('@/shared/api/errors', () => ({
  normalizeApiError: vi.fn((e: unknown) => e),
}))

vi.mock('@/shared/api/request', () => ({
  requestWithPolicy: vi.fn(async (op: (signal: AbortSignal) => Promise<unknown>) =>
    op(new AbortController().signal)
  ),
}))

vi.mock('@/shared/api/sse', () => ({
  createAgUiStreamAdapter: vi.fn(() => ({
    handleMessage: vi.fn(),
    ensureCompleted: vi.fn(),
  })),
  streamSse: mockStreamSse,
  NON_RECOVERABLE_CHAT_STREAM_MESSAGE: 'non-recoverable',
}))

import {
  answerQuestion,
  fetchPendingQuestions,
  reportQuestionPresence,
  queueMessage,
  streamChatMessage,
  streamSessionEvents,
  withdrawQueuedMessage,
  setQueuedDelivery,
  fetchSessionInbox,
} from '@/shared/api/chatApi'
import { requestWithPolicy } from '@/shared/api/request'
import { chatApiClient } from '@/shared/api/base'

describe('streamSessionEvents', () => {
  it('includes offset query parameter in URL', async () => {
    await streamSessionEvents('thread-abc', {}, undefined, 42)

    expect(mockStreamSse).toHaveBeenCalledWith(
      'http://test-api/api/v1/sessions/thread-abc/events?offset=42',
      expect.anything(),
      expect.anything()
    )
  })

  it('defaults offset to 0 when not provided', async () => {
    mockStreamSse.mockClear()
    await streamSessionEvents('thread-xyz', {})

    expect(mockStreamSse).toHaveBeenCalledWith(
      'http://test-api/api/v1/sessions/thread-xyz/events?offset=0',
      expect.anything(),
      expect.anything()
    )
  })

  it('uses from=round (no offset) when resuming from the in-progress round', async () => {
    mockStreamSse.mockClear()
    await streamSessionEvents('thread-abc', {}, undefined, 'round')

    expect(mockStreamSse).toHaveBeenCalledWith(
      'http://test-api/api/v1/sessions/thread-abc/events?from=round',
      expect.anything(),
      expect.anything()
    )
  })

  it('encodes threadId in URL path', async () => {
    mockStreamSse.mockClear()
    await streamSessionEvents('thread/with spaces', {})

    expect(mockStreamSse).toHaveBeenCalledWith(
      'http://test-api/api/v1/sessions/thread%2Fwith%20spaces/events?offset=0',
      expect.anything(),
      expect.anything()
    )
  })
})

describe('streamChatMessage', () => {
  it('keeps AG-UI SSE and attaches the current executor context to every run input', async () => {
    mockStreamSse.mockClear()

    await streamChatMessage({ messages: [{ role: 'user', content: 'hello' }] }, {})

    const [, init] = mockStreamSse.mock.calls[0] as unknown as [string, RequestInit, unknown]
    expect(init).toMatchObject({ method: 'POST' })
    expect(JSON.parse(init.body as string)).toEqual({
      messages: [{ role: 'user', content: 'hello' }],
      clientInstanceId: 'instance-1',
      clientExecutorId: 'executor-1',
    })
  })
})

describe('session inbox', () => {
  const runOperation = () => {
    const request = vi.mocked(requestWithPolicy)
    request.mockReset()
    request.mockImplementation(async (op) => op(new AbortController().signal))
    return request
  }
  const reply = { data: { id: 3, message: { role: 'user', content: 'hi' } } }

  it('queries a submission snapshot without changing its identity', async () => {
    runOperation()
    vi.mocked(chatApiClient.get).mockResolvedValueOnce({ data: { items: [reply.data] } })
    await expect(fetchSessionInbox('tree/1', 'submission-1')).resolves.toEqual({
      items: [reply.data],
    })
    expect(chatApiClient.get).toHaveBeenCalledWith(
      '/api/v1/sessions/tree%2F1/inbox',
      expect.objectContaining({ params: { submission_id: 'submission-1' } })
    )
  })

  it('queues a turn on the encoded session without retrying', async () => {
    const request = runOperation()
    vi.mocked(chatApiClient.post).mockResolvedValueOnce(reply)
    const message = { role: 'user' as const, content: [{ type: 'text' as const, text: 'hi' }] }
    await expect(queueMessage('tree/1', message)).resolves.toEqual(reply.data)
    expect(chatApiClient.post).toHaveBeenCalledWith(
      '/api/v1/sessions/tree%2F1/inbox',
      message,
      expect.anything()
    )
    expect(request.mock.calls[0]?.[1]).toMatchObject({ retryCount: 0 })
  })

  it('withdraws by inbox id', async () => {
    runOperation()
    vi.mocked(chatApiClient.delete).mockResolvedValueOnce(reply)
    await expect(withdrawQueuedMessage('tree/1', 3)).resolves.toEqual(reply.data)
    expect(chatApiClient.delete).toHaveBeenCalledWith(
      '/api/v1/sessions/tree%2F1/inbox/3',
      expect.anything()
    )
  })

  it('changes delivery by inbox id without retrying', async () => {
    const request = runOperation()
    vi.mocked(chatApiClient.patch).mockResolvedValueOnce(reply)
    await expect(setQueuedDelivery('tree/1', 3, 'now')).resolves.toEqual(reply.data)
    expect(chatApiClient.patch).toHaveBeenCalledWith(
      '/api/v1/sessions/tree%2F1/inbox/3',
      { deliver: 'now' },
      expect.anything()
    )
    expect(request.mock.calls[0]?.[1]).toMatchObject({ retryCount: 0 })
  })
})

describe('AskUserQuestion', () => {
  const runOperation = () => {
    const request = vi.mocked(requestWithPolicy)
    request.mockReset()
    request.mockImplementation(async (op) => op(new AbortController().signal))
    return request
  }
  const answers = [{ selected: ['MySQL'] }, { selected: [], other: 'SQLite' }]
  const httpError = (status: number) => Object.assign(new Error(`HTTP ${status}`), { status })

  describe('answerQuestion', () => {
    it('posts on the encoded session and call with durable-answer retries', async () => {
      const request = runOperation()
      vi.mocked(chatApiClient.post).mockResolvedValueOnce({ data: {} })
      await expect(answerQuestion('tree/1', 'call/1', answers)).resolves.toBe('accepted')
      expect(chatApiClient.post).toHaveBeenCalledWith(
        '/api/v1/sessions/tree%2F1/questions/call%2F1/answer',
        { answers },
        expect.anything()
      )
      expect(request).toHaveBeenCalledWith(
        expect.any(Function),
        expect.objectContaining({ retryCount: Infinity, retryMaxDelayMs: 5000 })
      )
    })

    it('reports settled when the question is no longer pending (409)', async () => {
      runOperation()
      vi.mocked(chatApiClient.post).mockRejectedValueOnce(httpError(409))
      await expect(answerQuestion('tree', 'call', answers)).resolves.toBe('settled')
    })

    it.each([400, 403, 500])('surfaces a %i to the caller', async (status) => {
      runOperation()
      vi.mocked(chatApiClient.post).mockRejectedValueOnce(httpError(status))
      await expect(answerQuestion('tree', 'call', answers)).rejects.toThrow(`HTTP ${status}`)
    })

    it('surfaces a network failure to the caller', async () => {
      runOperation()
      vi.mocked(chatApiClient.post).mockRejectedValueOnce(new Error('network'))
      await expect(answerQuestion('tree', 'call', answers)).rejects.toThrow('network')
    })
  })

  describe('reportQuestionPresence', () => {
    it('posts client, seq and state on the encoded path without retrying', async () => {
      const request = runOperation()
      const presence = { client: 'tab', seq: 7, watching: true, engaged: false }
      vi.mocked(chatApiClient.post).mockResolvedValueOnce({ data: {} })
      await expect(reportQuestionPresence('tree/1', 'call/1', presence)).resolves.toBeUndefined()
      expect(chatApiClient.post).toHaveBeenCalledWith(
        '/api/v1/sessions/tree%2F1/questions/call%2F1/presence',
        presence,
        expect.anything()
      )
      expect(request).toHaveBeenCalledWith(
        expect.any(Function),
        expect.objectContaining({ retryCount: 0 })
      )
    })
  })

  describe('fetchPendingQuestions', () => {
    const question = { tool_call_id: 'call_1', status: 'pending', expires_in_ms: 5000 }

    it('returns the pending questions of the encoded session', async () => {
      runOperation()
      vi.mocked(chatApiClient.get).mockResolvedValueOnce({ data: { questions: [question] } })
      await expect(fetchPendingQuestions('tree/1')).resolves.toEqual([question])
      expect(chatApiClient.get).toHaveBeenCalledWith(
        '/api/v1/sessions/tree%2F1/questions',
        expect.anything()
      )
    })

    it.each([
      ['an empty list', { questions: [] }],
      ['a missing list', {}],
      ['a non-array list', { questions: 'nope' }],
      ['no body', undefined],
    ])('treats %s as none pending', async (_, data) => {
      runOperation()
      vi.mocked(chatApiClient.get).mockResolvedValueOnce({ data })
      await expect(fetchPendingQuestions('tree')).resolves.toEqual([])
    })

    it.each([404, 405, 503])(
      'treats %i (missing, older or unsupported) as none pending',
      async (status) => {
        runOperation()
        vi.mocked(chatApiClient.get).mockRejectedValueOnce(httpError(status))
        await expect(fetchPendingQuestions('tree')).resolves.toEqual([])
      }
    )

    it('surfaces other failures', async () => {
      runOperation()
      vi.mocked(chatApiClient.get).mockRejectedValueOnce(httpError(500))
      await expect(fetchPendingQuestions('tree')).rejects.toThrow('HTTP 500')
      vi.mocked(chatApiClient.get).mockRejectedValueOnce(httpError(403))
      await expect(fetchPendingQuestions('tree')).rejects.toThrow('HTTP 403')
    })
  })
})
