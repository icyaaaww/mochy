import { touchContent, separatesToolPrelude } from '../utils/contentTiming'
import { restoreBodyThinking } from '../utils/streamBody'
import {
  applyAskUserState,
  parseAskUserEvent,
  parseAskUserMeta,
  imageSrc,
  parseBackgroundTaskMeta,
  parseToolImages,
} from '../mappers/displayMetadata'
import { toRaw } from 'vue'
import type {
  AgUiEvent,
  AgUiRunStartedEvent,
  ContextStart,
  InboxEntry,
  ProviderFallbackInfo,
  RunStop,
} from '@/shared/types'
import type {
  Message,
  RunTrouble,
  SubagentMeta,
  ToolCallState,
  ToolOutputMeta,
  ToolProgressMeta,
  WebFetchMeta,
} from '@/features/chat/types'
import { hasMessageBody, toolMessageId } from '@/features/chat/messageIdentity'
import { isInterrupted, supersedeMessage } from '@/features/chat/utils/runContinuation'
import { parseRunStop } from '@/features/chat/utils/runStop'
import {
  inboxNoticeToMessage,
  markContextStart,
  sessionMessageToMessage,
} from '@/features/chat/mappers/sessionMappers'
import { parseTokenUsage } from '../usage'
import { forgetSettledQuestion } from '../questionRecoveryStorage'

export interface StreamHandlerConfig {
  /** Reactive getter — may change mid-stream for ephemeral sessions */
  getConversationId: () => string
  /** The reactive messages map (messages.value) */
  messagesMap: { value: Record<string, Message[]> }
  model?: string
  agent?: string
  mode?: Message['mode']
  agentName?: string
  /** Pre-existing assistant message ID (skip auto-placeholder) */
  initialAssistantMsgId?: string
  /** Extra logic on RUN_STARTED (ephemeral upgrade, reconnect tracking) */
  onRunStarted?: (event: AgUiRunStartedEvent) => void
  /** Called when run ends (RUN_FINISHED / RUN_ERROR / stream done) */
  onRunComplete: () => void
  /** The run reported a (non-cancel) error on `message`; fires before onRunComplete. */
  onRunError?: (message: Message) => void
  /** A queued inbox item joined the run; `message` is its bubble when it renders as one. */
  onInboxDelivered?: (entry: InboxEntry, message?: Message) => void
  /** Queued items handed back undelivered (the run was stopped). */
  onInboxWithdrawn?: (entries: InboxEntry[]) => void
  /** The conversation's mounted machine changed during the run ('' = unmounted). */
  onMachineMount?: (machineId: string) => void
  /** The run entered (true) or left a non-generating step, e.g. context compaction. */
  onStep?: (stepName: string, active: boolean) => void
}

export interface StreamHandlerState {
  runClosed: boolean
  assistantMsgId: string
  streamModel: string | undefined
  streamAgent: string | undefined
  streamMode: Message['mode']
  streamAgentName: string | undefined
}

export interface StreamHandler {
  handleEvent: (event: AgUiEvent) => void
  handleDone: () => void
  setStreamConnected: (connected: boolean) => void
  findMsg: () => Message | undefined
  findTC: (id: string) => { msg: Message; tc: ToolCallState } | undefined
  closeAllStreaming: () => void
  /** Close after a user stop: as RUN_FINISHED, dropping a reply that produced nothing. */
  closeStopped: () => void
  /**
   * The run ended without an event saying so (its history was read instead): a
   * retrying line becomes what the run came to, finished or not.
   */
  settleTrouble: (finished: boolean) => void
  /** Readonly externally — use resetForNewStream / forceClose to mutate. */
  readonly state: Readonly<StreamHandlerState>
  /** Reset handler for a reconnection replay: clears runClosed, sets new assistantMsgId. */
  resetForNewStream: (assistantMsgId: string) => void
  /** Mark the run as closed without triggering onRunComplete (for external error handling). */
  forceClose: () => void
}

/**
 * CUSTOM event withdrawing the round in progress (`{ message_id }`): an attempt that
 * died left part of it, and the run generates it again as a new message.
 */
export const ROUND_DISCARD_EVENT = 'round_discard'

// Segment types that the state machine tracks
type SegmentKind = 'idle' | 'reasoning' | 'text' | 'tool_call'

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value)

const isToolProgressEvent = (
  value: unknown
): value is ToolProgressMeta & { tool_call_id: string } => {
  if (!isRecord(value) || typeof value.tool_call_id !== 'string') return false
  return ['done', 'total', 'bytes', 'total_bytes'].every((key) => Number.isFinite(value[key]))
}

const isContextStart = (value: unknown): value is ContextStart =>
  isRecord(value) &&
  typeof value.message_id === 'number' &&
  (value.message_uid === undefined || typeof value.message_uid === 'string')

const isInboxEntry = (value: unknown): value is InboxEntry =>
  isRecord(value) && typeof value.inbox_id === 'number' && typeof value.kind === 'string'

const isProviderFallbackInfo = (value: unknown): value is ProviderFallbackInfo => {
  if (!isRecord(value)) return false
  const maybeString = (field: string) =>
    value[field] === undefined || typeof value[field] === 'string'
  return (
    maybeString('from_provider_id') &&
    maybeString('from_provider_name') &&
    maybeString('from_model') &&
    maybeString('to_provider_id') &&
    maybeString('to_provider_name') &&
    maybeString('to_model') &&
    maybeString('reason') &&
    maybeString('error') &&
    (value.attempt === undefined || typeof value.attempt === 'number')
  )
}

const fallbackLabel = (name?: string, id?: string, model?: string, fallback = '默认渠道') =>
  name || id || model || fallback

interface RetryInfo {
  reason?: string
  attempt?: number
  max_retries?: number
  switchable?: boolean
  phase?: string
  /** The call's channel and its provider id (request_failed and machine_disconnected);
   *  request_failed: the failed call's error and the wait before the retry. */
  channel?: string
  provider_id?: string
  error?: string
  delay_ms?: number
}

const clearRetry = (message: Message) => {
  message.retryHint = undefined
}

const formatRetryHint = (info: RetryInfo): string => {
  if (info.reason === 'machine_disconnected') return '连接中断，正在重试'
  const count = info.attempt && info.max_retries ? `（${info.attempt}/${info.max_retries}）` : ''
  return `请求失败，正在重试${count}...`
}

export function createAgUiStreamHandler(config: StreamHandlerConfig): StreamHandler {
  const state: StreamHandlerState = {
    runClosed: false,
    assistantMsgId: config.initialAssistantMsgId || '',
    streamModel: config.model,
    streamAgent: config.agent,
    streamAgentName: config.agentName,
    streamMode: config.mode,
  }

  // ---------------------------------------------------------------------------
  // Internal segment state — replaces the old assistantMsgId-based tracking
  // ---------------------------------------------------------------------------

  let activeMsg: Message | null = null
  let activeKind: SegmentKind = 'idle'
  let reasoningOwnerId: string | undefined

  // Bind to pre-existing streaming message at init time
  if (config.initialAssistantMsgId) {
    const list = config.messagesMap.value[config.getConversationId()]
    const found = list?.find((m) => m.id === config.initialAssistantMsgId)
    if (found?.status === 'streaming') activeMsg = found
  }

  const syncAssistantMsgId = () => {
    state.assistantMsgId = activeMsg?.id || ''
  }

  // ---------------------------------------------------------------------------
  // List helpers
  // ---------------------------------------------------------------------------

  const getList = (): Message[] | undefined => config.messagesMap.value[config.getConversationId()]

  const ensureList = (): Message[] => {
    const id = config.getConversationId()
    if (!config.messagesMap.value[id]) config.messagesMap.value[id] = []
    return config.messagesMap.value[id]
  }

  const removeFromList = (msg: Message) => {
    const list = getList()
    if (!list) return
    const idx = list.indexOf(msg)
    if (idx >= 0) list.splice(idx, 1)
  }

  // ---------------------------------------------------------------------------
  // Message helpers
  // ---------------------------------------------------------------------------

  let replyRun: string | undefined
  let streamConnected = false
  const setStreamConnected = (connected: boolean) => {
    streamConnected = connected && !state.runClosed
    for (const msg of getList() ?? []) {
      if (msg.role === 'assistant' && msg.status === 'streaming') {
        msg.streamConnected = streamConnected
      }
    }
  }

  const makeAssistantMsg = (id: string, extra?: Partial<Message>): Message => ({
    id,
    conversationId: config.getConversationId(),
    role: 'assistant',
    content: '',
    timestamp: 0,
    replyRun,
    status: 'streaming',
    streamConnected,
    model: state.streamModel,
    speakerModel: state.streamModel,
    agent: state.streamAgent,
    agent_name: state.streamAgentName,
    mode: state.streamMode,
    ...extra,
  })

  const sealMsg = (msg: Message) => {
    msg.streamConnected = false
    msg.status = 'sent'
    if (msg.reasoningStatus === 'thinking') msg.reasoningStatus = 'done'
  }

  // ---------------------------------------------------------------------------
  // Segment state machine
  // ---------------------------------------------------------------------------

  /**
   * Determines whether the incoming event kind requires a new message container.
   *
   * Decision table (order matters — first match wins):
   *  eventKind === 'tool_call'                           → true  (TC always new)
   *  activeMsg null or not streaming                     → true  (nothing to append to)
   *  activeKind === 'idle'                               → false (unclaimed placeholder, claim it)
   *  activeKind === 'tool_call'                          → true  (TC segment, non-TC must split)
   *  activeKind === eventKind                            → false (same kind, append)
   *  activeKind === 'reasoning' && eventKind === 'text'  → false (prelude, share container)
   *  else                                                → true
   */
  const needsNewSegment = (kind: SegmentKind): boolean => {
    if (kind === 'tool_call') return true
    if (!activeMsg || activeMsg.status !== 'streaming') return true
    if (activeKind === 'idle') return false
    if (activeKind === 'tool_call') return true
    if (activeKind === kind) return false
    if (activeKind === 'reasoning' && kind === 'text') return false
    return true
  }

  /** Seal the active message and clear tracking. */
  const sealActive = () => {
    if (activeMsg) sealMsg(activeMsg)
    activeMsg = null
    activeKind = 'idle'
  }

  /**
   * Check if activeMsg drifted to a different conversation (ephemeral session upgrade).
   * If so, try to adopt a streaming assistant from the new conversation.
   */
  const checkConvSwitch = (): boolean => {
    if (!activeMsg) return false
    const list = getList()
    if (list?.includes(activeMsg)) return false

    // Conversation switched — detach from old msg
    activeMsg = null
    activeKind = 'idle'

    // Try to adopt from new conversation
    if (list) {
      for (let i = list.length - 1; i >= 0; i--) {
        const m = list[i]!
        if (m.role === 'assistant' && m.status === 'streaming') {
          activeMsg = m
          syncAssistantMsgId()
          break
        }
      }
    }
    return true // conv did switch
  }

  /**
   * Core routing function — replaces findMsg + ensurePlaceholder + prepareForContent + detachFromActiveTC.
   *
   * Returns the message to write into, or null if the event should be silently dropped
   * (happens when conversation switched to a non-existent list).
   */
  const ensureSegment = (kind: SegmentKind): Message | null => {
    const convSwitched = checkConvSwitch()

    if (!needsNewSegment(kind)) {
      // Claim idle placeholder or continue appending to same segment
      if (activeKind === 'idle') activeKind = kind
      if (activeKind === 'reasoning' && kind === 'text') activeKind = 'text'
      return activeMsg
    }

    // --- Need a new segment. Handle the outgoing activeMsg. ---

    if (kind === 'tool_call' && activeMsg?.status === 'streaming') {
      const hasPayload =
        hasMessageBody(activeMsg.content, activeMsg.images) || activeMsg.tool_calls?.length
      if (!hasPayload) {
        // TC claims the empty placeholder like text does: the waiting row on screen
        // (dots, reasoning) stays the row its tool call opens in, reasoning included.
        clearRetry(activeMsg)
        activeKind = kind
        return activeMsg
      }
      sealActive()
    } else if (activeKind === 'tool_call') {
      // Detach from TC without sealing — TC may still have a running tool call
      activeMsg = null
      activeKind = 'idle'
    } else {
      sealActive()
    }

    // --- Create new message ---

    const msg =
      kind === 'tool_call'
        ? makeAssistantMsg(`stream-${Date.now()}`)
        : makeAssistantMsg(`stream-${Date.now()}`, { reasoning_content: '', images: [] })

    // Push into reactive list, then re-read from the array to capture the Vue Proxy
    // reference (plain objects pushed into a reactive array are only proxied on read-back).
    let list: Message[]
    if (convSwitched) {
      const targetList = getList()
      if (!targetList) return null
      list = targetList
    } else {
      list = ensureList()
    }
    list.push(msg)
    activeMsg = list[list.length - 1]!
    activeKind = kind
    syncAssistantMsgId()
    return activeMsg
  }

  // ---------------------------------------------------------------------------
  // Lookup helpers
  // ---------------------------------------------------------------------------

  /**
   * External API: returns the currently active streaming message.
   * Falls back to list search for backward compatibility (pre-existing messages
   * not yet claimed by the segment state machine).
   */
  const findMsg = (): Message | undefined => {
    const list = getList()
    if (activeMsg && list?.includes(activeMsg)) return activeMsg
    // Fallback: search the list (handles initialAssistantMsgId and external callers)
    if (!list) return undefined
    for (let i = list.length - 1; i >= 0; i--) {
      const m = list[i]!
      if (m.status === 'streaming' && m.role === 'assistant') {
        const hasRunningTC = m.tool_calls?.some((tc) => tc.status === 'running')
        if (!hasRunningTC) return m
      }
    }
    for (let i = list.length - 1; i >= 0; i--) {
      if (list[i]!.id === state.assistantMsgId) return list[i]
    }
    return undefined
  }

  const findTC = (id: string): { msg: Message; tc: ToolCallState } | undefined => {
    const list = getList()
    if (!list) return undefined
    for (let i = list.length - 1; i >= 0; i--) {
      if (list[i]!.superseded) continue
      const tc = list[i]!.tool_calls?.find((t) => t.id === id)
      if (tc) return { msg: list[i]!, tc }
    }
    return undefined
  }

  // ---------------------------------------------------------------------------
  // Terminal helpers
  // ---------------------------------------------------------------------------

  // finished: the run ended cleanly; else it was stopped or cut off.
  const closeAllStreaming = (finished = false) => {
    settleTrouble(finished)
    setStreamConnected(false)
    const list = getList()
    if (!list) return
    for (const m of list) {
      if (m.role !== 'assistant') continue
      clearRetry(m)
      if (m.status === 'streaming') {
        // Preserve the live text-channel boundary for a bubble that has not
        // painted yet. MessageBubble uses it to animate a complete late burst
        // from the shared waiting dots instead of treating it as history.
        if (m.content?.trim()) m.contentStreamEnded = true
        m.status = 'sent'
      }
      if (m.reasoningStatus === 'thinking') m.reasoningStatus = 'done'
      if (m.tool_calls) {
        for (const tc of m.tool_calls) {
          tc.awaitingResult = false
          if (tc.status === 'running') tc.status = 'done'
          // A question still open when the stream closes can no longer be answered here.
          if (tc.meta?.askUser?.status === 'pending' && tc.result === undefined) {
            const { prompt } = tc.meta.askUser
            tc.meta = {
              ...tc.meta,
              askUser: { status: 'cancelled', ...(prompt ? { prompt } : {}) },
            }
          }
        }
      }
    }
    activeMsg = null
    activeKind = 'idle'
  }

  // A stop is the user's own act, not a failure: streaming closes as on
  // RUN_FINISHED and the run-level notice says it stopped. A reply that never
  // produced anything is not persisted, so it is dropped, unless it holds the
  // run's trouble line: then it stays, as a stopped entry.
  const closeStopped = () => {
    const stopped = activeMsg?.status === 'streaming' ? activeMsg : null
    closeAllStreaming()
    if (!stopped || !isEmptySegment(stopped)) return
    if (stopped.trouble) stopped.incomplete = true
    else removeFromList(stopped)
  }

  const handleDone = () => {
    if (state.runClosed) return
    closeAllStreaming(true)
    state.runClosed = true
    config.onRunComplete()
  }

  // A text/reasoning/image event identifies its message, even when tool events
  // were interleaved. Reuse that row instead of splitting on arrival order.
  const ensureBody = (
    messageId: string | undefined,
    kind: 'text' | 'reasoning'
  ): Message | null => {
    if (state.assistantMsgId && !getList()) return null
    checkConvSwitch()
    const existing = messageId ? getList()?.find((m) => m.id === messageId) : undefined
    if (existing) {
      if (
        activeMsg &&
        activeMsg !== existing &&
        !activeMsg.sourceMessageId &&
        !hasMessageBody(activeMsg.content, activeMsg.images) &&
        !activeMsg.reasoning_content &&
        !activeMsg.tool_calls?.length
      ) {
        removeFromList(activeMsg)
      }
      if (activeMsg !== existing && activeKind !== 'tool_call') sealActive()
      activeMsg = existing
      activeKind = kind
      existing.status = 'streaming'
      existing.streamConnected = streamConnected
      syncAssistantMsgId()
      return existing
    }
    if (messageId && activeMsg?.sourceMessageId && activeMsg.sourceMessageId !== messageId) {
      if (activeKind === 'tool_call') {
        activeMsg = null
        activeKind = 'idle'
      } else sealActive()
    }
    const msg = ensureSegment(kind)
    if (msg && messageId) {
      msg.id = messageId
      msg.sourceMessageId = messageId
      restoreBodyThinking(getList()!, msg, messageId)
      syncAssistantMsgId()
    }
    return msg
  }

  const isEmptySegment = (msg: Message) =>
    !hasMessageBody(msg.content, msg.images) && !msg.reasoning_content && !msg.tool_calls?.length

  // A delivered inbox turn joins between rounds (or before a wake run's first
  // round). Replays and DB snapshots already hold it under the same id.
  const deliverInbox = (entry: InboxEntry): Message | undefined => {
    if (!entry.message) return undefined
    checkConvSwitch()
    const list = ensureList()
    const existing = entry.message_id ? list.find((m) => m.id === entry.message_id) : undefined
    if (existing) return existing
    // Notifications (e.g. a tool moved to the background finishing) render as
    // collapsed system context, not as the user's own bubble.
    const toMessage = entry.kind === 'user_message' ? sessionMessageToMessage : inboxNoticeToMessage
    const msg = toMessage(entry.message, config.getConversationId(), list.length)
    if (entry.message_id) {
      msg.id = entry.message_id
      msg.sourceMessageId = entry.message_id
    }
    msg.timestamp = entry.content_at ?? msg.timestamp
    msg.contentEnd = msg.timestamp
    msg.inboxId = entry.inbox_id
    // The next round waits below the delivered turn, even before its first event.
    let placeholder: Message | undefined
    if (
      activeMsg?.status === 'streaming' &&
      activeKind !== 'tool_call' &&
      isEmptySegment(activeMsg)
    ) {
      placeholder = activeMsg
      removeFromList(activeMsg)
    } else if (activeKind !== 'tool_call') {
      sealActive()
    }
    list.push(msg)
    const inserted = list[list.length - 1]!
    activeMsg = null
    activeKind = 'idle'
    list.push(placeholder ?? makeAssistantMsg(`stream-inbox-${entry.inbox_id}`))
    activeMsg = list[list.length - 1]!
    syncAssistantMsgId()
    return inserted
  }

  // What went wrong on the run's request path: one record for the run, shown
  // under the last row of the reply that has something on screen (an empty
  // placeholder is not shown; nor an earlier run's interrupted row, which folds
  // away under the continue), or on the run's own row while it has none.
  let trouble: RunTrouble | undefined
  // The row the record is on, and the run's stop as the server said it (run_stopped).
  let troubleRow: Message | undefined
  let runStop: RunStop | undefined
  // The last row of the reply with something on screen, if any.
  const troubleHome = (): Message | undefined => {
    const list = getList() ?? []
    const shown = (m: Message) => m.role === 'assistant' && !isInterrupted(m) && showsAnything(m)
    let lastUser = -1
    list.forEach((m, i) => m.role === 'user' && !m.hidden && (lastUser = i))
    return list.slice(lastUser + 1).findLast(shown)
  }
  // The line stays where it happened: under what its row showed by then, or, on a
  // row that showed nothing yet, above what the row goes on to show. A recovery
  // is the same line, where it was.
  const showTrouble = (next: RunTrouble, on?: Message) => {
    const list = getList() ?? []
    const msg = on ?? troubleHome() ?? activeMsg ?? ensureSegment('text')
    const { above: _, ...rest } = next
    const above = next.state === 'recovered' ? next.above : !!msg && !showsAnything(msg)
    trouble = above ? { ...rest, above } : rest
    for (const m of list) if (m !== msg && m.trouble) m.trouble = undefined
    if (msg) msg.trouble = trouble
    troubleRow = msg ?? undefined
  }
  const showsAnything = (m: Message) =>
    hasMessageBody(m.content, m.images) || !!m.tool_calls?.length || !!m.reasoning_content
  const recovered = (t: RunTrouble): RunTrouble => ({ ...t, state: 'recovered', nextAt: undefined })
  // The row the line is on, while it is still in the list.
  const lineRow = () => (troubleRow && getList()?.includes(troubleRow) ? troubleRow : undefined)
  // A run_retry put its hint on some row: the dock says the run retries.
  let retryShown = false
  const clearRetries = () => {
    retryShown = false
    for (const m of getList() ?? []) clearRetry(m)
  }
  // The run puts out something again: the dock no longer says it retries, and
  // retries that were under way served. The line stays on its row; only a row
  // gone from the list (an empty placeholder output replaced) hands it on.
  const outputAgain = (msg: Message) => {
    if (retryShown) clearRetries()
    if (!trouble) return
    const row = lineRow() ?? msg
    if (trouble.state === 'retrying') showTrouble(recovered(trouble), row)
    else if (row !== troubleRow) showTrouble(trouble, row)
  }
  // The run ended: a line still retrying becomes what the run came to. Finished
  // cleanly, its retries served (recovered; with none, there is nothing to show);
  // else it stopped there. Only the run's own record: a row that holds another
  // run's line now (a newer stream took over) is left alone.
  const settleTrouble = (finished: boolean) => {
    if (trouble?.state !== 'retrying') return
    const row = lineRow()
    const own = !!row && toRaw(row.trouble) === toRaw(trouble)
    if (row && !own) {
      trouble = undefined
      return
    }
    const home = row ?? (finished ? troubleHome() : undefined)
    if (finished && !trouble.attempts.length && !trouble.machine) {
      trouble = undefined
      if (row) row.trouble = undefined
      return
    }
    const next = finished ? recovered(trouble) : stoppedTrouble()
    if (home) showTrouble(next, home)
    else trouble = next
  }

  const discardRound = (messageId: string, preserved: boolean) => {
    checkConvSwitch()
    const list = ensureList()
    // The run's retry hint and trouble line outlive the round; its retry notice
    // may arrive before or after the discard.
    let retryHint = activeMsg?.retryHint
    for (let i = list.length - 1; messageId && i >= 0; i--) {
      const m = list[i]!
      if (m.sourceMessageId !== messageId) continue
      retryHint ??= m.retryHint
      if (preserved) supersedeMessage(m)
      else list.splice(i, 1)
    }
    reasoningOwnerId = undefined
    if (!activeMsg || activeMsg.status !== 'streaming' || !list.includes(activeMsg)) {
      list.push(makeAssistantMsg(`stream-${Date.now()}`, { reasoning_content: '', images: [] }))
      activeMsg = list[list.length - 1]!
    }
    if (retryHint) activeMsg.retryHint = retryHint
    // A removed or folded row hands the run's trouble line to its replacement.
    if (trouble && (!lineRow() || troubleRow?.superseded)) showTrouble(trouble, activeMsg)
    activeKind = 'idle'
    syncAssistantMsgId()
  }

  // Event handler

  // A DB snapshot can overtake the round boundary while reconnecting. These
  // assistant payloads are complete; tool results can still arrive afterwards.
  const isPersisted = (id: string | undefined): boolean =>
    !!id && !!getList()?.some((m) => m.sourceMessageId === id && m.dbId !== undefined)

  const handleEvent = (event: AgUiEvent) => {
    if (!streamConnected) setStreamConnected(true)
    switch (event.type) {
      case 'RUN_STARTED': {
        replyRun = event.runId
        if (event.model) state.streamModel = event.model
        if (event.mode) state.streamMode = event.mode
        if (event.mode || event.agentId) state.streamAgent = event.agentId
        if (event.mode || event.agentName !== undefined) state.streamAgentName = event.agentName
        config.onRunStarted?.(event)

        // Bind to existing streaming msg or create a placeholder
        if (!activeMsg || activeMsg.status !== 'streaming') {
          const list = getList()
          let existing: Message | undefined
          if (list) {
            for (let i = list.length - 1; i >= 0; i--) {
              if (list[i]!.role === 'assistant' && list[i]!.status === 'streaming') {
                existing = list[i]
                break
              }
            }
          }
          if (existing) {
            activeMsg = existing
          } else {
            const placeholder = makeAssistantMsg(`stream-${Date.now()}`, {
              reasoning_content: '',
              images: [],
            })
            const l = ensureList()
            l.push(placeholder)
            activeMsg = l[l.length - 1]! // re-read Proxy from reactive array
          }
          activeKind = 'idle'
          syncAssistantMsgId()
        }

        if (activeMsg) {
          activeMsg.replyRun = replyRun
          if (event.model) {
            activeMsg.model = event.model
            activeMsg.speakerModel = event.model
          }
          if (event.mode) activeMsg.mode = event.mode
          if (event.mode || event.agentId) activeMsg.agent = event.agentId
          if (event.mode || event.agentName !== undefined) activeMsg.agent_name = event.agentName
        }
        break
      }

      case 'TEXT_MESSAGE_START': {
        if (isPersisted(event.messageId)) break
        const msg = ensureBody(event.messageId, 'text')
        if (msg) msg.contentStreamEnded = false
        break
      }

      case 'REASONING_START': {
        reasoningOwnerId = event.messageId
        if (isPersisted(reasoningOwnerId)) break
        const msg = ensureBody(reasoningOwnerId, 'reasoning')
        if (msg) msg.reasoningStatus = 'thinking'
        break
      }
      case 'REASONING_MESSAGE_START': {
        if (isPersisted(reasoningOwnerId)) break
        const msg = ensureBody(reasoningOwnerId, 'reasoning')
        if (msg) msg.reasoningStatus = 'thinking'
        break
      }
      case 'REASONING_MESSAGE_CONTENT': {
        if (isPersisted(reasoningOwnerId)) break
        const msg = ensureBody(reasoningOwnerId, 'reasoning')
        if (msg) {
          outputAgain(msg)
          if (event.delta) touchContent(msg, event, replyRun)
          msg.reasoning_content = (msg.reasoning_content || '') + event.delta
          msg.reasoningStatus = 'thinking'
        }
        break
      }
      case 'REASONING_MESSAGE_END':
      case 'REASONING_END': {
        if (activeMsg && activeMsg.reasoningStatus === 'thinking') {
          activeMsg.reasoningStatus = 'done'
        }
        break
      }

      case 'TEXT_MESSAGE_CONTENT': {
        if (isPersisted(event.messageId)) break
        const msg = ensureBody(event.messageId, 'text')
        if (msg) {
          outputAgain(msg)
          msg.contentStreamEnded = false
          msg.streamConnected = streamConnected
          if (event.delta) touchContent(msg, event, replyRun)
          msg.content += event.delta
          if (msg.reasoningStatus === 'thinking') msg.reasoningStatus = 'done'
        }
        break
      }
      case 'TEXT_MESSAGE_END': {
        // End reception without sealing the tail row: kind transitions still own segmentation.
        const list = getList()
        const msg = list?.find((item) => item.id === event.messageId)
        if (!msg) break
        msg.contentStreamEnded = true
        // Text that arrived after its round's tools reclaimed the row above them. The round
        // is over, so what the run says next (a retry, the next round) belongs below them.
        if (msg === activeMsg && list!.at(-1) !== msg) sealActive()
        break
      }

      case 'TOOL_CALL_START': {
        if (
          event.parentMessageId &&
          activeMsg?.sourceMessageId &&
          event.parentMessageId !== activeMsg.sourceMessageId &&
          activeKind !== 'tool_call'
        ) {
          sealActive()
        }
        const id = toolMessageId(event.parentMessageId, event.toolCallId)
        const existing = getList()?.find((m) => m.id === id)
        if (existing) {
          activeMsg = existing
          activeKind = 'tool_call'
          syncAssistantMsgId()
          break
        }
        if (activeMsg && separatesToolPrelude(activeMsg, event)) sealActive()
        const msg = ensureSegment('tool_call')
        if (msg) {
          touchContent(msg, event, replyRun)
          msg.id = id
          msg.sourceMessageId = event.parentMessageId
          msg.tool_calls = [
            {
              contentAt: event.contentAt ?? msg.contentEnd,
              previousContentAt: event.previousContentAt,
              id: event.toolCallId,
              name: event.toolCallName || 'tool_call',
              status: 'running',
            },
          ]
          syncAssistantMsgId()
          outputAgain(msg)
        }
        break
      }

      case 'TOOL_CALL_ARGS': {
        const found = findTC(event.toolCallId)
        if (isPersisted(found?.msg.sourceMessageId)) break
        if (found) {
          const prev = typeof found.tc.args === 'string' ? found.tc.args : ''
          found.tc.args = prev + event.delta
        }
        break
      }
      case 'TOOL_CALL_END': {
        // END = args streaming finished. NOT tool completion (that's RESULT).
        const found = findTC(event.toolCallId)
        if (!found || isPersisted(found.msg.sourceMessageId)) break
        // Seal args for typewriter ordering, but keep execution visibly running.
        found.tc.awaitingResult = found.tc.result === undefined && found.tc.status !== 'error'
        if (found.tc.status === 'running') found.tc.status = 'done'
        sealMsg(found.msg)
        if (found.msg === activeMsg) {
          activeMsg = null
          activeKind = 'idle'
          syncAssistantMsgId()
        }
        break
      }
      case 'TOOL_CALL_RESULT': {
        const found = findTC(event.toolCallId)
        if (found) {
          found.tc.awaitingResult = false
          found.tc.result = event.content
          found.tc.status = 'done'
        }
        break
      }

      case 'CUSTOM': {
        if (event.name === 'image_content' && event.value) {
          const value = event.value as Record<string, string>
          if (isPersisted(value.messageId)) break
          const msg = ensureBody(value.messageId, 'text')
          if (msg) {
            outputAgain(msg)
            const src = imageSrc(event.value)
            if (src) {
              touchContent(msg, event, replyRun)
              if (!msg.images) msg.images = []
              msg.images.push(src)
            }
          }
        } else if (event.name === 'run_retry' && event.value) {
          const v = event.value as RetryInfo
          // A recovery can follow a completed tool row. Clear the previous hint
          // across segments without creating an empty reply for the clear event.
          clearRetries()
          if (v.phase === 'recovered') {
            // The computer came back and its request went through.
            if (trouble?.state === 'retrying' && trouble.machine)
              showTrouble(recovered(trouble), lineRow())
            break
          }
          // The dock's run row says it retries; the reply's line says the rest.
          const row = activeMsg || ensureSegment('text')
          if (row) row.retryHint = formatRetryHint(v)
          retryShown = !!row
          if (v.reason === 'machine_disconnected') {
            // Waiting for the user's computer: the same line, its words for the wait.
            showTrouble({
              state: 'retrying',
              channel: v.channel ?? trouble?.channel ?? '',
              ...(v.provider_id ? { channelId: v.provider_id } : {}),
              machine: v.phase === 'retrying' ? 'reconnected' : 'waiting',
              switchable: v.switchable === true,
              attempts: [...(trouble?.attempts ?? [])],
            })
            break
          }
          if (v.reason === 'request_failed') {
            const attempts = [...(trouble?.attempts ?? [])]
            if (v.error) attempts.push({ at: Date.now(), channel: v.channel ?? '', error: v.error })
            showTrouble({
              state: 'retrying',
              channel: v.channel ?? '',
              ...(v.provider_id ? { channelId: v.provider_id } : {}),
              retry: v.attempt,
              maxRetries: v.max_retries,
              nextAt: v.delay_ms ? Date.now() + v.delay_ms : undefined,
              switchable: v.switchable === true,
              attempts,
            })
          }
        } else if (event.name === 'provider_fallback' && isProviderFallbackInfo(event.value)) {
          clearRetries()
          const info = event.value
          const attempts = [...(trouble?.attempts ?? [])]
          const from = fallbackLabel(
            info.from_provider_name,
            info.from_provider_id,
            info.from_model,
            '原渠道'
          )
          if (info.error) attempts.push({ at: Date.now(), channel: from, error: info.error })
          showTrouble({
            state: 'switched',
            channel: fallbackLabel(info.to_provider_name, info.to_provider_id, info.to_model),
            ...(info.to_provider_id ? { channelId: info.to_provider_id } : {}),
            from,
            attempts,
          })
        } else if (event.name === 'run_stopped') {
          // How the run stopped on its channels; its RUN_ERROR follows.
          runStop = parseRunStop(event.value)
        } else if (event.name === 'tool_progress' && isToolProgressEvent(event.value)) {
          // 工具进度（仅 live）：传输进度，或子 agent 的轮次。结果已到就不再回退，避免迟到的进度覆盖终态
          const { tool_call_id, done, total, bytes, total_bytes, round } = event.value
          const found = findTC(tool_call_id)
          if (found && found.tc.result === undefined) {
            const progress = { done, total, bytes, total_bytes }
            found.tc.meta = {
              ...found.tc.meta,
              progress: Number.isFinite(round) ? { ...progress, round } : progress,
            }
          }
        } else if (event.name === 'ask_user_question') {
          // Live state only; the settled answers arrive with tool_result_metadata.
          const parsed = parseAskUserEvent(event.value)
          if (parsed)
            forgetSettledQuestion(config.getConversationId(), parsed.toolCallId, parsed.meta.status)
          const found = parsed && findTC(parsed.toolCallId)
          if (found) applyAskUserState(found.tc, parsed.meta)
        } else if (event.name === 'inbox_delivered' && isInboxEntry(event.value)) {
          // Insert first: an optional call would skip evaluating its arguments.
          const inserted = deliverInbox(event.value)
          config.onInboxDelivered?.(event.value, inserted)
        } else if (event.name === 'message_usage' && event.value) {
          // A round's tokens, sent as it ends; history carries the same value.
          const v = event.value as { message_id?: unknown; usage?: unknown }
          const usage = parseTokenUsage(v.usage)
          const id = typeof v.message_id === 'string' ? v.message_id : undefined
          const entry = id && getList()?.find((m) => (m.sourceMessageId ?? m.id) === id)
          if (entry && usage) entry.usage = usage
        } else if (event.name === 'reasoning_duration' && event.value) {
          // A thought's time, sent as it ends; history carries the same value.
          const v = event.value as { message_id?: unknown; duration_ms?: unknown }
          const id = typeof v.message_id === 'string' ? v.message_id : undefined
          const entry =
            id &&
            getList()?.find((m) => (m.sourceMessageId ?? m.id) === id && !!m.reasoning_content)
          if (entry && typeof v.duration_ms === 'number') entry.reasoningMs = v.duration_ms
        } else if (event.name === ROUND_DISCARD_EVENT) {
          const value = event.value as { message_id?: unknown; preserved?: unknown } | null
          if (typeof value?.message_id === 'string')
            discardRound(value.message_id, value.preserved === true)
        } else if (event.name === 'machine_mount') {
          const machineId = (event.value as { machine_id?: unknown } | null)?.machine_id
          if (typeof machineId === 'string') config.onMachineMount?.(machineId)
        } else if (event.name === 'inbox_withdrawn' && Array.isArray(event.value)) {
          const entries = event.value.filter(isInboxEntry)
          if (entries.length > 0) config.onInboxWithdrawn?.(entries)
        } else if (event.name === 'tool_result_metadata' && event.value) {
          // Display metadata uses the same contract in live events and persisted messages.
          const v = event.value as {
            tool_call_id?: string
            web_fetch?: WebFetchMeta
            tool_output?: ToolOutputMeta
            background_task?: unknown
            ask_user_question?: unknown
            subagent?: SubagentMeta
            images?: unknown
          }
          const backgroundTask = parseBackgroundTaskMeta(v.background_task)
          const askUser = parseAskUserMeta(v.ask_user_question)
          if (askUser && v.tool_call_id)
            forgetSettledQuestion(config.getConversationId(), v.tool_call_id, askUser.status)
          const images = parseToolImages(v.images)
          if (v.tool_call_id && images.length > 0) {
            const found = findTC(v.tool_call_id)
            if (found) found.tc.images = images
          }
          if (
            v.tool_call_id &&
            (v.web_fetch || v.tool_output || backgroundTask || askUser || v.subagent)
          ) {
            const found = findTC(v.tool_call_id)
            if (found) {
              found.tc.meta = {
                ...found.tc.meta,
                ...(v.web_fetch ? { webFetch: v.web_fetch } : {}),
                ...(v.tool_output ? { toolOutput: v.tool_output } : {}),
                ...(backgroundTask ? { backgroundTask } : {}),
                ...(askUser ? { askUser } : {}),
                ...(v.subagent ? { subagent: v.subagent } : {}),
              }
            }
          }
        }
        break
      }

      case 'STEP_STARTED':
      case 'STEP_FINISHED':
        config.onStep?.(event.stepName, event.type === 'STEP_STARTED')
        break

      case 'ACTIVITY_SNAPSHOT': {
        const list = getList()
        if (event.activityType === 'context_compaction' && list && isContextStart(event.content)) {
          markContextStart(list, event.content)
        }
        break
      }

      case 'RUN_FINISHED':
        closeAllStreaming(true)
        state.runClosed = true
        config.onRunComplete()
        break

      case 'RUN_ERROR': {
        if (event.code === 'cancelled') {
          // Stopped while it retried: nothing waits any more, the line ends there.
          closeStopped()
        } else {
          // Ensure we have a message to attach the error to
          if (!activeMsg || activeMsg.status !== 'streaming') {
            const placeholder = makeAssistantMsg(`stream-${Date.now()}`, {
              reasoning_content: '',
              images: [],
            })
            const l = ensureList()
            l.push(placeholder)
            activeMsg = l[l.length - 1]! // re-read Proxy from reactive array
            activeKind = 'idle'
            syncAssistantMsgId()
          }
          const errored = activeMsg
          errored.status = 'error'
          // The reply's line already says the request failed: the error as the server wrote it.
          errored.errorText = event.message
          // A run that ends in error shows it as its trouble's last attempt, on the
          // row the error is on; how it stopped is what run_stopped said, if anything.
          const last = stoppedTrouble()
          showTrouble(
            {
              ...last,
              attempts: [
                ...last.attempts,
                { at: Date.now(), channel: last.channel, error: event.message },
              ],
            },
            errored
          )
          closeAllStreaming()
          config.onRunError?.(errored)
        }

        state.runClosed = true
        config.onRunComplete()
        break
      }
    }
  }

  // The run's trouble as it stopped: the channel it stopped on and its errors,
  // nothing under way; with the stop the server named, if it named one.
  function stoppedTrouble(): RunTrouble {
    const channelId = runStop ? runStop.provider_id : trouble?.channelId
    return {
      state: 'stopped',
      ...(runStop ? { stop: runStop.kind } : {}),
      channel: runStop?.channel || trouble?.channel || '',
      ...(channelId ? { channelId } : {}),
      attempts: trouble?.attempts ?? [],
    }
  }

  // The same run streamed again after a resync: its replay rebuilds the record.
  const resetForNewStream = (assistantMsgId: string) => {
    reasoningOwnerId = undefined
    trouble = undefined
    troubleRow = undefined
    runStop = undefined
    const list = getList()
    activeMsg = list?.find((m) => m.id === assistantMsgId) ?? null
    activeKind = 'idle'
    state.assistantMsgId = assistantMsgId
    state.runClosed = false
  }

  const forceClose = () => {
    closeAllStreaming()
    state.runClosed = true
  }

  return {
    handleEvent,
    handleDone,
    setStreamConnected,
    findMsg,
    findTC,
    closeAllStreaming: () => closeAllStreaming(),
    closeStopped,
    settleTrouble,
    state,
    resetForNewStream,
    forceClose,
  }
}
