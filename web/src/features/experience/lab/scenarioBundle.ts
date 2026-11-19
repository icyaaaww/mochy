import {
  encodeBytes,
  CLIENT_VALUE,
  requestKey,
  SCHEMA_VERSION,
  type ClientKind,
  type RecordingBundle,
  type RecordingEvent,
  type SnapshotExchange,
} from '@/shared/experience/types'
import type { BackgroundTask } from '@/features/chat/composables/backgroundTasks'
import type { ImageAttachment, Message } from '@/features/chat/types'
import type { InboxEntry, QueuedMessageResponse, SessionMessage } from '@/shared/types'

// A constructed scenario is written as a client recording: the same events the
// recorder captures (client_snapshot, api_*, stream_*, ui_action), replayed by
// the same transport. The writer only keeps the server-side state a scripted
// conversation needs to write consistent responses. Nothing here runs during
// replay.
export const ASK_USER_LAB_TIMEOUT_MS = 15_000
const ASK_USER_ENGAGED_MS = 30 * 60_000
const EPOCH = Date.UTC(2026, 9, 1, 2, 0, 0)
const TREE = 'tree_motion_lab'
const MODEL = 'deepseek-v4.1-flash'

export function createScenarioWriter() {
  const events: RecordingEvent[] = []
  const encoder = new TextEncoder()
  const json = (value: unknown) => encoder.encode(JSON.stringify(value ?? null))
  let time = 0
  let sequence = 0
  let counter = 0
  const iso = (at = time) => new Date(EPOCH + at).toISOString()
  const uid = (prefix: string) => prefix + '-' + ++counter
  const push = (
    kind: ClientKind,
    meta?: Record<string, unknown>,
    body?: Uint8Array,
    connection?: string,
    at = time
  ) =>
    events.push({
      id: 'scenario-' + ++sequence,
      recording_id: 'scenario',
      source: 'client',
      kind,
      connection_id: connection,
      sequence,
      at: iso(at),
      offset_ms: at,
      ...(body ? { body: encodeBytes(body) } : {}),
      meta,
    })
  // One request/response pair. `repeat` marks standing server state: it answers
  // every matching request with the latest value at that time.
  const exchange = (
    method: string,
    url: string,
    response: unknown,
    options: { body?: unknown; latency?: number; repeat?: boolean; status?: number } = {}
  ) => {
    const id = uid('api')
    const key = requestKey(method, url)
    const meta = { url, method, key, ...(options.repeat ? { repeat: true } : {}) }
    // A scripted request without a body leaves the body unchecked on replay.
    push('api_request', meta, 'body' in options ? json(options.body) : undefined, id)
    const status = options.status ?? 200
    push('api_response', { url, status }, json(response), id, time + (options.latency ?? 0))
  }
  const written = new Map<string, string>()
  const standing = (url: string, response: unknown, method = 'GET') => {
    const text = JSON.stringify(response)
    if (written.get(method + url) === text) return
    written.set(method + url, text)
    exchange(method, url, response, { repeat: true })
  }
  const stream = (method: string, url: string, repeat = false, status = 200) => {
    const id = uid('stream')
    push(
      'stream_open',
      { url, method, partial: false, ...(repeat ? { repeat: true } : {}) },
      undefined,
      id
    )
    push(
      'stream_response',
      { status, content_type: status < 400 ? 'text/event-stream' : 'application/json' },
      undefined,
      id
    )
    return id
  }
  const chunk = (connection: string, text: string) =>
    push('stream_chunk', undefined, encoder.encode(text), connection)
  const end = (connection: string) => push('stream_end', { error: '' }, undefined, connection)
  // Server state the scripted conversation implies.
  const sessionPath = (id = TREE) => '/api/v1/sessions/' + id
  // A recording opens with the client snapshot: what the client holds at the
  // start, first-screen reads included (client_snapshot.meta.api).
  const firstScreen: Record<string, unknown> = {
    '/api/v1/sessions/activity': { activities: {} },
    '/api/v1/models': [
      { id: MODEL, name: MODEL, position: 0, created_at: iso(0), updated_at: iso(0) },
    ],
    '/api/v1/providers': [],
    '/api/v1/request-formats': { formats: ['openai', 'openai-response'] },
    '/api/v1/agents': {
      agents: [],
      default_model: MODEL,
      runtime_config_supported: true,
      default_config: {
        model: MODEL,
        thinking: null,
        system_prompt: '',
        tools: ['runner'],
        skills: [],
      },
    },
    '/api/v1/registry/tools': { tools: ['runner', 'web_search', 'web_fetch'] },
    '/api/v1/skills': { skills: [] },
    '/api/v1/machines': { machines: [] },
    '/api/v1/preferences': {},
    [sessionPath() + '/machine']: { machine_id: '' },
    [sessionPath() + '/questions']: { questions: [] },
  }
  const api: SnapshotExchange[] = Object.entries(firstScreen).map(([url, body]) => ({
    key: requestKey('GET', url),
    status: 200,
    body: encodeBytes(json(body)),
    at: iso(0),
  }))
  push('client_snapshot', {
    state: {
      path: `/chat/c/${TREE}`,
      chat: { conversations: [{ id: TREE, sessionId: TREE, title: '构造场景' }], messages: {} },
    },
    api,
    focus: { focused: true, visibility: 'visible' },
    viewport: { width: 1280, height: 800, dpr: 1 },
    version: 'scenario',
  })
  const messages: Message[] = []
  const toolHistory: SessionMessage[] = []
  const toolMetadata = new Map<string, Record<string, unknown>>()
  const tasks: BackgroundTask[] = []
  const rows: QueuedMessageResponse[] = []
  let running = false
  let runId = 0
  let version = 0
  let terminal = 'succeeded'
  let runConnections: string[] = []
  let pendingChat: string | undefined
  // The account activity feed: one long-lived stream, as in production.
  const activity = stream('GET', '/api/v1/sessions/activity/events', true)
  // Resuming a run reads the run's own stream; with no run the server says 404.
  const idle = () => {
    const id = stream('GET', sessionPath() + '/events', true, 404)
    chunk(id, JSON.stringify({ error: 'no active run' }))
    end(id)
  }
  idle()
  const latestRun = () =>
    runId
      ? {
          run_id: 'fixture-run-' + runId,
          session_id: TREE,
          status: running ? 'running' : terminal,
          final_message_id: messages.length,
        }
      : undefined
  const historyOf = (session: string) =>
    [
      ...messages.map((m, i) => ({
        ...m,
        id: m.dbId ?? i + 1,
        session,
        created_at: new Date(m.timestamp).toISOString(),
        extra: { _message_uid: m.id },
        mode: 'agent',
        branch: m.branch
          ? {
              ...m.branch,
              current: session.endsWith('mock-branch-b') ? 2 : 1,
              options: m.branch.options.map((o) => ({
                message_id: o.messageId,
                session_id: o.sessionId,
              })),
            }
          : undefined,
      })),
      ...toolHistory.map((m) => ({
        ...m,
        session: TREE,
        extra: { ...m.extra, _display: toolMetadata.get(m.tool_call_id ?? '') },
      })),
    ]
      .sort((a, b) => String(a.created_at).localeCompare(String(b.created_at)))
      .map((m, i) => ({ ...m, id: i + 1 }))
  // Every read the client may make reflects the state at this moment.
  const sync = () => {
    const run = latestRun()
    standing('/api/v1/sessions/active', {
      runs: running
        ? [{ threadId: TREE, runId: run?.run_id, mode: 'agent', startedAt: iso(0) }]
        : [],
    })
    standing(sessionPath(), { messages: historyOf(TREE) })
    if (messages.some((m) => m.branch))
      for (const branch of ['mock-branch-a', 'mock-branch-b'])
        standing(sessionPath(branch), { messages: historyOf(branch) })
    standing(sessionPath() + '/tree', {
      messages: messages
        .filter((message) => !message.hidden)
        .map((message, index) => ({
          id: index + 1,
          parent_id: index || undefined,
          session: TREE,
          role: message.role,
          content: message.content,
          model: message.model,
          created_at: new Date(message.timestamp).toISOString(),
        })),
    })
    standing(sessionPath() + '/tasks', { tasks })
    standing(sessionPath() + '/inbox', { items: rows })
  }
  const touch = () => {
    const run = latestRun()
    const value = {
      activities: {
        [TREE]: {
          version: ++version,
          branches: [
            {
              session_id: TREE,
              tree_id: TREE,
              title: '构造场景',
              last_message: '',
              pinned: false,
              updated_at: iso(0),
              running,
              latest_run: run,
              active_run: running ? run : undefined,
              has_unread: false,
              unread_runs: [],
            },
          ],
        },
      },
    }
    chunk(activity, 'event: activity\ndata: ' + JSON.stringify(value) + '\n\n')
    sync()
  }
  const closeRun = () => {
    running = false
    for (const id of runConnections) end(id)
    runConnections = []
    idle()
    touch()
  }
  const emit = (event: Record<string, unknown>) => {
    if (event.type === 'TOOL_CALL_START')
      toolHistory.push({
        role: 'assistant',
        content: '',
        model: MODEL,
        mode: 'agent',
        created_at: iso(),
        extra: { _message_uid: event.parentMessageId },
        tool_calls: [
          {
            id: String(event.toolCallId),
            type: 'function',
            function: { name: String(event.toolCallName), arguments: '' },
          },
        ],
      })
    if (event.type === 'TOOL_CALL_ARGS') {
      const call = toolHistory
        .flatMap((m) => m.tool_calls ?? [])
        .find((c) => c.id === event.toolCallId)
      if (call) call.function.arguments += String(event.delta ?? '')
    }
    if (event.type === 'TOOL_CALL_RESULT')
      toolHistory.push({
        role: 'tool',
        content: String(event.content ?? ''),
        tool_call_id: String(event.toolCallId),
        created_at: iso(),
        extra: { _message_uid: event.messageId ?? uid('result') },
      })
    if (event.type === 'CUSTOM' && event.name === 'tool_result_metadata') {
      const value = event.value as Record<string, unknown>
      toolMetadata.set(String(value.tool_call_id), value)
    }
    if (event.type === 'TEXT_MESSAGE_START')
      messages.push({
        id: String(event.messageId),
        conversationId: TREE,
        role: 'assistant',
        content: '',
        model: MODEL,
        timestamp: EPOCH + time,
        status: 'sent',
      })
    if (event.type === 'TEXT_MESSAGE_CONTENT') {
      const message = messages.find((x) => x.id === event.messageId)
      if (message) message.content += String(event.delta ?? '')
    }
    const data = 'id: ' + ++version + '\ndata: ' + JSON.stringify(event) + '\n\n'
    for (const id of runConnections) chunk(id, data)
    if (event.type === 'RUN_ERROR') {
      terminal = event.code === 'cancelled' ? 'cancelled' : 'failed'
      closeRun()
    }
  }
  // Run `apply` as of `delay` later, then return to the current time.
  const later = (delay: number, apply: () => void) => {
    const now = time
    time += delay
    apply()
    time = now
  }
  const action = (name: string, args: unknown[]) => push('ui_action', { action: name, args })
  const sendArgs = (content: string, attachments?: ImageAttachment[]) => [
    content,
    MODEL,
    false,
    attachments,
    undefined,
    undefined,
    undefined,
    'agent',
  ]
  // The user sends through the real composer path; idle, that opens a run.
  const user = (content: string, attachments?: ImageAttachment[]) => {
    action('sendMessage', sendArgs(content, attachments))
    pendingChat = stream('POST', '/api/v1/chat')
    messages.push({
      id: uid('user'),
      conversationId: TREE,
      role: 'user',
      content,
      timestamp: EPOCH + time,
      status: 'sent',
    })
  }
  const start = () => {
    running = true
    terminal = 'succeeded'
    runId++
    runConnections = [
      ...(pendingChat ? [pendingChat] : []),
      stream('GET', sessionPath() + '/events', true),
    ]
    pendingChat = undefined
    emit({
      type: 'RUN_STARTED',
      threadId: TREE,
      sessionId: TREE,
      runId: 'fixture-run-' + runId,
      mode: 'agent',
    })
    touch()
  }
  const finish = () => {
    emit({ type: 'RUN_FINISHED', threadId: TREE })
    closeRun()
  }
  // The user presses stop: the shell's cancel request, then the run's terminal event.
  const cancel = () => {
    action('stopStreaming', [])
    exchange('POST', sessionPath() + '/cancel', { status: 'cancelled' }, { latency: 80 })
    later(100, () => emit({ type: 'RUN_ERROR', code: 'cancelled', message: 'cancelled' }))
  }
  // A message sent while a run is active is queued in the session inbox. The
  // client draws its submission id; the recording keeps it (client_value).
  const queue = (content: string) => {
    action('sendMessage', sendArgs(content))
    const submission = 'submission-' + ++counter
    action(CLIENT_VALUE, ['inbox_submission_id', submission])
    const row: QueuedMessageResponse = {
      id: ++counter,
      submission_id: submission,
      status: 'pending',
      deliver: 'next_call',
      message: { role: 'user', content },
    }
    exchange('POST', sessionPath() + '/inbox', row, {
      // The body the composer posts (useChat buildRunInputContent).
      body: { role: 'user', content: [{ type: 'text', text: content }], submission_id: submission },
      latency: 180,
    })
    // Visible to inbox reads only once the client holds the reply.
    later(200, () => {
      rows.push(row)
      sync()
    })
  }
  const inboxEntry = (row: QueuedMessageResponse, message_id?: string): InboxEntry => ({
    inbox_id: row.id,
    submission_id: row.submission_id,
    kind: 'user_message',
    ...(message_id ? { message_id } : {}),
    message: row.message,
  })
  // The person withdraws a queued turn from its row (QueuedTurns).
  const withdraw = (row: QueuedMessageResponse) => {
    if (row.status !== 'pending') return
    action('withdrawQueued', [TREE, 'queued-' + row.submission_id])
    row.status = 'withdrawn'
    exchange('DELETE', `${sessionPath()}/inbox/${row.id}`, { ...row }, { latency: 120 })
    later(120, () => {
      emit({ type: 'CUSTOM', name: 'inbox_withdrawn', value: { entries: [inboxEntry(row)] } })
      sync()
    })
  }
  const deliver = (row: QueuedMessageResponse) => {
    if (row.status !== 'pending') return
    row.status = 'delivered'
    const entry = inboxEntry(row, uid('inbox'))
    // Delivered input is persisted into the conversation, as the backend does.
    messages.push({
      id: entry.message_id ?? uid('user'),
      conversationId: TREE,
      role: 'user',
      content: row.message.content,
      timestamp: EPOCH + time,
      status: 'sent',
    })
    emit({ type: 'CUSTOM', name: 'inbox_delivered', value: entry })
    sync()
  }
  // An exec_command still running when its yield time ends: the session ID is the task ID.
  const background = (callId: string, output = '', name = 'exec_command') => {
    const id = uid('task')
    tasks.push({
      id,
      call_id: callId,
      run_id: 'fixture-run-' + runId,
      tool: name,
      status: 'running',
      created_at: iso(),
      started_at: iso(),
    })
    emit({
      type: 'CUSTOM',
      name: 'tool_result_metadata',
      value: { tool_call_id: callId, background_task: { task_id: id, status: 'running' } },
    })
    emit({
      type: 'TOOL_CALL_RESULT',
      toolCallId: callId,
      content: `Wall time: 10.0020 seconds\nProcess running with session ID ${id}\nOutput:\n${output}`,
    })
    touch()
  }
  const settleTask = (status: BackgroundTask['status']) => {
    const task = tasks[0]
    if (task?.status !== 'running') return
    task.status = status
    task.finished_at = iso()
    touch()
  }
  // History reload is not a user action: a settled run is announced and the
  // production activity sync reconciles messages exactly as it does online.
  const refresh = () => {
    runId++
    touch()
  }
  const history = (count: number) => {
    messages.splice(
      0,
      messages.length,
      ...Array.from({ length: count }, (_, i) => ({
        id: uid('history'),
        conversationId: TREE,
        role: (i % 2 ? 'assistant' : 'user') as Message['role'],
        content: '历史消息 ' + (i + 1) + '\n\n检查滚动和历史恢复。',
        timestamp: EPOCH + time,
        status: 'sent' as const,
      }))
    )
    refresh()
  }
  // A reconnect snapshot carries the persisted identities of the same messages.
  const persist = () => {
    for (const [index, message] of messages.entries()) {
      message.dbId = index + 1
      message.sessionId = TREE
    }
    refresh()
  }
  const branch = () => {
    const last = messages.at(-1)
    if (last)
      last.branch = {
        current: 1,
        total: 2,
        options: [
          { messageId: 1, sessionId: 'mock-branch-a' },
          { messageId: 2, sessionId: 'mock-branch-b' },
        ],
      }
    refresh()
  }
  const switchBranch = (id: string) => action('switchMessageBranch', [TREE, id])
  // AskUserQuestion, as the backend registry answers it: the away clock runs only
  // while nobody watches, the countdown is published only before the user
  // engages, and an unwatched question settles with no answer.
  const questions = new Map<string, { texts: string[]; engaged: boolean; settled: boolean }>()
  const askEvent = (value: Record<string, unknown>) =>
    emit({ type: 'CUSTOM', name: 'ask_user_question', value })
  const windowOf = (engaged: boolean) => (engaged ? ASK_USER_ENGAGED_MS : ASK_USER_LAB_TIMEOUT_MS)
  const countdown = (call: string) => ({
    tool_call_id: call,
    status: 'pending',
    expires_in_ms: ASK_USER_LAB_TIMEOUT_MS,
    timeout_ms: ASK_USER_LAB_TIMEOUT_MS,
  })
  const ask = (call: string, texts: string[]) => {
    questions.set(call, { texts, engaged: false, settled: false })
    // Presence reports are acknowledged; the published state below is the reaction.
    exchange('POST', `${sessionPath()}/questions/${call}/presence`, {}, { repeat: true })
    // The server starts unwatched; this page's first report stops the clock.
    askEvent(countdown(call))
    later(40, () => askEvent({ tool_call_id: call, status: 'pending' }))
  }
  const away = (call: string) => {
    action('page_focus', [{ focused: false }])
    if (!questions.get(call)?.engaged) askEvent(countdown(call))
  }
  const back = (call: string) => {
    action('page_focus', [{ focused: true }])
    const question = questions.get(call)
    if (question && !question.engaged && !question.settled)
      askEvent({ tool_call_id: call, status: 'pending' })
  }
  const engage = (call: string) => {
    const question = questions.get(call)
    if (!question || question.engaged) return
    question.engaged = true
    askEvent({ tool_call_id: call, status: 'pending', engaged: true })
  }
  const settle = (call: string, answers?: Array<{ selected: string[]; other?: string }>) => {
    const question = questions.get(call)
    if (!question || question.settled) return
    question.settled = true
    const status = answers ? 'answered' : 'timed_out'
    const parts = question.texts.map((text, i) => {
      const a = answers?.[i]
      return `"${text}"="${[...(a?.selected ?? []), ...(a?.other ? [a.other] : [])].join(', ')}"`
    })
    askEvent({ tool_call_id: call, status })
    emit({
      type: 'CUSTOM',
      name: 'tool_result_metadata',
      value: { tool_call_id: call, ask_user_question: answers ? { status, answers } : { status } },
    })
    emit({
      type: 'TOOL_CALL_RESULT',
      toolCallId: call,
      messageId: uid('result'),
      content: answers
        ? `User has answered your questions: ${parts.join(', ')}. You can now continue with the user's answers in mind.`
        : `No response: the user was away for ${windowOf(question.engaged) / 1000}s without answering. Proceed using your best judgment based on the context so far, tell the user what you assumed, and re-ask later if it is still relevant.`,
    })
  }
  // The person clicks the real card; its submission reaches the server.
  const click = (selector: string, value?: string) =>
    action('dom_click', [{ selector, ...(value === undefined ? {} : { value }) }])
  const answer = (call: string, answers: Array<{ selected: string[]; other?: string }>) => {
    exchange(
      'POST',
      `${sessionPath()}/questions/${call}/answer`,
      { status: 'answered' },
      {
        body: { answers },
        latency: 60,
      }
    )
    later(60, () => settle(call, answers))
  }
  // Marking messages read is acknowledged whenever the client reports it.
  exchange('POST', sessionPath() + '/read', {}, { repeat: true })
  touch()

  return {
    uid,
    tasks,
    rows,
    /** Move the writer to an absolute scenario time. */
    at(value: number) {
      time = value
    },
    emit,
    start,
    finish,
    cancel,
    user,
    queue,
    withdraw,
    deliver,
    background,
    settleTask,
    history,
    persist,
    branch,
    switchBranch,
    ask,
    away,
    back,
    engage,
    settle,
    click,
    answer,
    bundle(): RecordingBundle {
      return {
        schema_version: SCHEMA_VERSION,
        events: [...events].sort((a, b) => a.offset_ms - b.offset_ms || a.sequence - b.sequence),
      }
    },
  }
}
