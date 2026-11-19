import type {
  ActiveRunListResponse,
  AgUiEvent,
  CancelRunResponse,
  ChatMessageResponse,
  InboxDeliveryRequest,
  InboxSnapshotResponse,
  QueuedMessageResponse,
  QueuedTurnResponse,
  RunAgentInputMessage,
  RunAgentInput,
  SessionMessagesResponse,
} from '@/shared/types'
import {
  chatApiClient,
  getRuntimeApiUrl,
  isAuthEnabled,
  notifyUnauthorized,
} from '@/shared/api/base'
import { normalizeApiError, type ApiClientError } from '@/shared/api/errors'
import { requestWithPolicy } from '@/shared/api/request'
import {
  createAgUiStreamAdapter,
  NON_RECOVERABLE_CHAT_STREAM_MESSAGE,
  streamSse,
} from '@/shared/api/sse'
import { getClientExecutorContext } from '@/shared/services/clientExecutor'

// The service is restarting or out of reach; a request it never took can be sent again.
const isServiceRecovering = (error: ApiClientError): boolean =>
  error.kind === 'network' ||
  error.kind === 'timeout' ||
  error.status === 502 ||
  error.status === 503 ||
  error.status === 504

// Chat API - SSE 流式接口
export interface StreamChatCallbacks {
  onEvent?: (event: AgUiEvent, id?: string) => void // 接收到 AG-UI 事件；id 为 SSE 事件 id（流 offset）
  onDone?: () => void // 收到 RUN_FINISHED / RUN_ERROR / [DONE]
  onError?: (error: string) => void // 发生错误
  onOpen?: () => void // SSE 连接建立成功（HTTP 200 响应头已收到）
  onQueued?: (turn: QueuedTurnResponse) => void
  onRetry?: () => void // 请求尚未确认受理，正在等待服务恢复
}

export const streamChatMessage = async (
  request: RunAgentInput,
  callbacks: StreamChatCallbacks,
  abortSignal?: AbortSignal
): Promise<void> => {
  // Freeze the whole operation, including executor context, before the first attempt.
  const body = JSON.stringify({ ...request, ...getClientExecutorContext() })
  const retryAdmission = !!request.runId
  let started = false

  try {
    await requestWithPolicy(
      async (signal) => {
        let queued = false
        const adapter = createAgUiStreamAdapter({
          onEvent: (event, id) => {
            if (event.type === 'RUN_STARTED') started = true
            callbacks.onEvent?.(event, id)
          },
          onDone: () => {
            started = true
            callbacks.onDone?.()
          },
        })
        await streamSse(
          getRuntimeApiUrl('/api/v1/chat'),
          {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body,
            ...(isAuthEnabled && { credentials: 'include' }),
          },
          {
            signal,
            retryCount: 0,
            timeoutMs: 0,
            onUnauthorized: notifyUnauthorized,
            onMessage: adapter.handleMessage,
            onResponse: async (response) => {
              if (response.status !== 202) return false
              const turn = (await response.json()) as QueuedTurnResponse
              queued = started = true
              callbacks.onQueued?.(turn)
              return true
            },
          }
        )
        if (!queued) adapter.ensureCompleted()
      },
      {
        retryCount: retryAdmission ? Infinity : 0,
        retryDelayMs: 1000,
        retryMaxDelayMs: 5000,
        timeoutMs: 0,
        // After acceptance the caller resumes the durable event stream; never POST again.
        shouldRetry: (error) =>
          !started &&
          (isServiceRecovering(error) || error.message === NON_RECOVERABLE_CHAT_STREAM_MESSAGE),
        onRetry: callbacks.onRetry,
      },
      abortSignal
    )
  } catch (error) {
    const apiError = normalizeApiError(error, NON_RECOVERABLE_CHAT_STREAM_MESSAGE)
    console.error('Error streaming chat message:', apiError)
    callbacks.onError?.(apiError.message)
    throw apiError
  }
}

// SSE 重连端点 - 基于 threadId 续接事件流
export const streamSessionEvents = async (
  threadId: string,
  callbacks: StreamChatCallbacks,
  abortSignal?: AbortSignal,
  // number: resume at that stream offset (inclusive); 'round': from the start of
  // the in-progress round — everything earlier is already persisted.
  offset: number | 'round' = 0
): Promise<void> => {
  const query = offset === 'round' ? 'from=round' : `offset=${offset}`
  const adapter = createAgUiStreamAdapter({
    onEvent: callbacks.onEvent,
    onDone: callbacks.onDone,
  })

  try {
    await streamSse(
      getRuntimeApiUrl(`/api/v1/sessions/${encodeURIComponent(threadId)}/events?${query}`),
      {
        method: 'GET',
        ...(isAuthEnabled && { credentials: 'include' }),
      },
      {
        signal: abortSignal,
        retryCount: 0,
        timeoutMs: 0,
        onUnauthorized: notifyUnauthorized,
        onMessage: adapter.handleMessage,
        onOpen: callbacks.onOpen,
      }
    )
    adapter.ensureCompleted()
  } catch (error) {
    const apiError = normalizeApiError(error, NON_RECOVERABLE_CHAT_STREAM_MESSAGE)
    callbacks.onError?.(apiError.message)
    throw apiError
  }
}

// 保留原有的非流式 API（用于兼容）
export const sendChatMessage = async (request: RunAgentInput): Promise<ChatMessageResponse> => {
  let content = ''
  let reasoningContent = ''
  let runErrorMessage = ''

  await streamChatMessage(request, {
    onEvent: (event) => {
      switch (event.type) {
        case 'TEXT_MESSAGE_CONTENT':
          content += event.delta
          break
        case 'REASONING_MESSAGE_CONTENT':
          reasoningContent += event.delta
          break
        case 'RUN_ERROR':
          runErrorMessage = event.message
          break
      }
    },
  })

  if (runErrorMessage) {
    throw new Error(runErrorMessage)
  }

  return {
    role: 'assistant',
    content,
    reasoning_content: reasoningContent || undefined,
  }
}

// The entry to open for a branch: itself when it is an entry, else the newest
// entry continuing from its tail.
export const fetchBranchLeaf = async (id: string): Promise<string> =>
  requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<{ session_id: string }>(
        `/api/v1/sessions/${encodeURIComponent(id)}/leaf`,
        { signal }
      )
      return response.data.session_id
    },
    { retryCount: 1, timeoutMs: 10000 }
  )

// Session API - 获取会话消息列表
export const fetchSessionMessages = async (sessionId: string): Promise<SessionMessagesResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<SessionMessagesResponse>(
        `/api/v1/sessions/${sessionId}`,
        {
          signal,
        }
      )
      return response.data
    },
    {
      retryCount: 1,
      timeoutMs: 10000,
    }
  )
}

// Flat tree snapshot: one request regardless of the number of branches.
export const fetchConversationTree = async (
  treeId: string,
  signal?: AbortSignal
): Promise<SessionMessagesResponse> =>
  requestWithPolicy(
    async (requestSignal) => {
      const response = await chatApiClient.get<SessionMessagesResponse>(
        `/api/v1/sessions/${encodeURIComponent(treeId)}/tree`,
        { signal: requestSignal }
      )
      return response.data
    },
    { retryCount: 1, timeoutMs: 10000 },
    signal
  )

// Session API - 获取活跃运行列表
export const fetchActiveRuns = async (): Promise<ActiveRunListResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<ActiveRunListResponse>('/api/v1/sessions/active', {
        signal,
      })
      return response.data
    },
    {
      retryCount: 1,
      timeoutMs: 10000,
    }
  )
}

// A cancellation receipt also fences a still-in-flight admission for this exact run.
// onRetry: the receipt is held up by an outage and is being retried.
export const cancelRunAdmission = async (runId: string, onRetry?: () => void): Promise<void> => {
  await requestWithPolicy(
    async (signal) => {
      await chatApiClient.post('/api/v1/runs/' + encodeURIComponent(runId) + '/cancel', undefined, {
        signal,
      })
    },
    {
      retryCount: Infinity,
      retryDelayMs: 1000,
      retryMaxDelayMs: 5000,
      timeoutMs: 10000,
      shouldRetry: isServiceRecovering,
      onRetry,
    }
  )
}

// Session API - 取消运行
export const cancelRun = async (threadId: string): Promise<CancelRunResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.post<CancelRunResponse>(
        `/api/v1/sessions/${encodeURIComponent(threadId)}/cancel`,
        undefined,
        { signal }
      )
      return response.data
    },
    {
      retryCount: 0,
      timeoutMs: 10000,
    }
  )
}

// The branch's run stops retrying its channel and switches now: to the channel
// given (to, a provider id), or else to the next one. from: the provider the
// user saw the run on; the run drops the request once it is on another.
export const switchChannel = async (
  sessionId: string,
  { to, from }: { to?: string; from?: string } = {}
): Promise<void> => {
  await chatApiClient.post(`/api/v1/sessions/${encodeURIComponent(sessionId)}/switch-channel`, {
    ...(to ? { provider_id: to } : {}),
    ...(from ? { from_provider_id: from } : {}),
  })
}

export interface AskUserAnswerPayload {
  selected: string[]
  other?: string
}

// One client's report on a pending question; watching renews a short server lease.
// seq increases on every report from one client instance, so the server can drop
// a report that arrives after a newer one.
export interface AskUserPresencePayload {
  client: string
  seq: number
  watching: boolean
  engaged: boolean
}

// Same shape as the ask_user_question stream event value.
export interface AskUserQuestionPayload {
  tool_call_id: string
  status: string
  engaged?: boolean
  expires_in_ms?: number
  timeout_ms?: number
  prompt?: unknown
}

// accepted: the server took this submission. settled: the question was already
// answered, timed out or closed; the stream/history carries the outcome.
export type AskUserAnswerResult = 'accepted' | 'settled'

const questionsPath = (threadId: string) =>
  `/api/v1/sessions/${encodeURIComponent(threadId)}/questions`

const questionPath = (threadId: string, toolCallId: string, action: 'answer' | 'presence') =>
  `${questionsPath(threadId)}/${encodeURIComponent(toolCallId)}/${action}`

// AskUserQuestion - 提交回答；已作答/已超时/已关闭返回 409 QUESTION_NOT_PENDING，以流里的结果为准
export const answerQuestion = async (
  threadId: string,
  toolCallId: string,
  answers: AskUserAnswerPayload[]
): Promise<AskUserAnswerResult> => {
  try {
    await requestWithPolicy(
      async (signal) => {
        await chatApiClient.post(
          questionPath(threadId, toolCallId, 'answer'),
          { answers },
          { signal }
        )
      },
      // The answer is idempotent. Keep the submitted payload until accepted or
      // explicitly settled, including a server replacement or a lost response.
      { retryCount: Infinity, retryDelayMs: 1000, retryMaxDelayMs: 5000, timeoutMs: 10000 }
    )
    return 'accepted'
  } catch (error) {
    if (normalizeApiError(error).status === 409) return 'settled'
    throw error
  }
}

// AskUserQuestion - 上报本页是否在看(可见+聚焦+近期有操作)及是否已开始作答；
// 没人在看才计时，超时不带答案，模型自行判断
export const reportQuestionPresence = async (
  threadId: string,
  toolCallId: string,
  presence: AskUserPresencePayload
): Promise<void> =>
  requestWithPolicy(
    async (signal) => {
      await chatApiClient.post(questionPath(threadId, toolCallId, 'presence'), presence, {
        signal,
      })
    },
    // Heartbeats repeat on their own; a retry would only report stale state.
    { retryCount: 0, timeoutMs: 10000 }
  )

// AskUserQuestion - 打开/续接会话时取回仍在等待的问题；会话不存在(404)、旧后端无此接口(405)或不支持(503)都视为没有
export const fetchPendingQuestions = async (
  threadId: string
): Promise<AskUserQuestionPayload[]> => {
  try {
    return await requestWithPolicy(
      async (signal) => {
        const response = await chatApiClient.get<{ questions?: unknown }>(questionsPath(threadId), {
          signal,
        })
        const questions = response.data?.questions
        return Array.isArray(questions) ? (questions as AskUserQuestionPayload[]) : []
      },
      { retryCount: 1, timeoutMs: 10000 }
    )
  } catch (error) {
    const status = normalizeApiError(error).status
    if (status === 404 || status === 405 || status === 503) return []
    throw error
  }
}

// Session inbox - 运行中排队一条用户消息，下一个模型调用边界送达（空闲时直接唤醒）
export const queueMessage = async (
  threadId: string,
  message: RunAgentInputMessage & { submission_id?: string }
): Promise<QueuedMessageResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.post<QueuedMessageResponse>(
        `/api/v1/sessions/${encodeURIComponent(threadId)}/inbox`,
        message,
        { signal }
      )
      return response.data
    },
    // Not idempotent: a retry after a lost response would queue the turn twice.
    { retryCount: 0, timeoutMs: 30000 }
  )
}

export const fetchSessionInbox = async (
  threadId: string,
  submissionId?: string
): Promise<InboxSnapshotResponse> =>
  requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<InboxSnapshotResponse>(
        `/api/v1/sessions/${encodeURIComponent(threadId)}/inbox`,
        { signal, params: submissionId ? { submission_id: submissionId } : undefined }
      )
      return response.data
    },
    { retryCount: 0, timeoutMs: 10000 }
  )

// Session inbox - 送达前撤回；已送达返回 409
export const withdrawQueuedMessage = async (
  threadId: string,
  inboxId: number
): Promise<QueuedMessageResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.delete<QueuedMessageResponse>(
        `/api/v1/sessions/${encodeURIComponent(threadId)}/inbox/${inboxId}`,
        { signal }
      )
      return response.data
    },
    { retryCount: 0, timeoutMs: 10000 }
  )
}

// Session inbox - 改送达时机：now 立即（运行中的工具转后台）/ next_call / run_end；已送达返回 409
export const setQueuedDelivery = async (
  threadId: string,
  inboxId: number,
  deliver: InboxDeliveryRequest
): Promise<QueuedMessageResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.patch<QueuedMessageResponse>(
        `/api/v1/sessions/${encodeURIComponent(threadId)}/inbox/${inboxId}`,
        { deliver },
        { signal }
      )
      return response.data
    },
    { retryCount: 0, timeoutMs: 10000 }
  )
}

// Pin and delete act on one entry (branch).
export const setSessionPinned = async (sessionId: string, pinned: boolean): Promise<void> => {
  await requestWithPolicy(
    async (signal) => {
      await chatApiClient.patch(
        `/api/v1/sessions/${encodeURIComponent(sessionId)}`,
        { pinned },
        { signal }
      )
    },
    { retryCount: 0, timeoutMs: 10000 }
  )
}

export const deleteSession = async (sessionId: string): Promise<void> => {
  await requestWithPolicy(
    async (signal) => {
      await chatApiClient.delete(`/api/v1/sessions/${encodeURIComponent(sessionId)}`, { signal })
    },
    { retryCount: 0, timeoutMs: 10000 }
  )
}
