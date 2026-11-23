import { shouldShowTimeSeparator } from '../utils/conversationLabels'
import { spanFields, joinedSpan } from '../utils/contentTiming'
import {
  displayRecord,
  imageSrc,
  parseAskUserMeta,
  parseBackgroundTaskMeta,
  parseSystemReminder,
} from './displayMetadata'
import { responderAvatars } from '@/features/chat/utils/responders'
import { previewMessage } from '@/features/chat/utils/conversationPreview'
import type {
  Conversation,
  ImageAttachment,
  Message,
  SubagentMeta,
  ToolCallState,
  ToolOutputMeta,
  WebFetchMeta,
} from '@/features/chat/types'
import { parseTokenUsage } from '../usage'
import type {
  BranchActivity,
  ContextStart,
  ConversationActivity,
  NativeMessageOrigin,
  NativeMessageRow,
  NativeSiblings,
  SessionMessage,
} from '@/shared/types'
import { hasMessageBody, messageUid, toolMessageId } from '@/features/chat/messageIdentity'

const BUILTIN_AGENT_PREFIX = 'builtin:'
const UNNAMED_REPLY_RE = /^v0r\d+$/
const INBOX_CLIENT_ID_RE = /^inbox_(\d+)$/

export const parseInboxClientId = (clientId: string | undefined): number | undefined => {
  if (!clientId) return undefined
  const match = INBOX_CLIENT_ID_RE.exec(clientId)
  return match?.[1] ? Number(match[1]) : undefined
}

const mapSiblings = (siblings: NativeSiblings | undefined): Message['branch'] => {
  if (!siblings || siblings.total <= 1) return undefined
  return {
    current: siblings.current,
    total: siblings.total,
    options: siblings.options.map((opt) => ({
      messageId: opt.no,
      sessionId: opt.branch_id,
    })),
  }
}

const normalizeOrigin = (origin: NativeMessageOrigin | undefined) => {
  const rawAgent = origin?.agent || origin?.agent_id
  const agent = rawAgent && !rawAgent.startsWith(BUILTIN_AGENT_PREFIX) ? rawAgent : undefined
  const agentName = agent ? origin?.agent_name || undefined : undefined
  const mode: Message['mode'] =
    origin?.mode === 'agent' ? 'agent' : origin?.mode === 'chat' ? 'chat' : undefined
  const speakerModel = origin?.model || undefined
  const model = origin?.upstream || origin?.model || undefined
  return {
    agent,
    agentName,
    mode,
    speakerModel,
    model,
    replyRun: origin?.run || undefined,
  }
}

export const extractUserAttachments = (msg: SessionMessage): ImageAttachment[] => {
  const parts = msg.user_input_multi_content || []
  return parts
    .filter(
      (part) =>
        part.type === 'image_url' &&
        (part.image?.url || part.image?.base64data || part.image?.extra?.s3_key)
    )
    .map((part) => ({
      mimeType: part.image?.mime_type || 'image/png',
      data: part.image?.base64data || '',
      url: part.image?.url,
      // The signed URL is only a preview; edits must resend the durable storage key.
      s3Key: part.image?.extra?.s3_key,
    }))
}

export const buildSessionUserDisplayContent = (msg: SessionMessage): string => {
  const rawContent = msg.content || ''
  if (rawContent.trim().length > 0) return rawContent

  const textFromParts = (msg.user_input_multi_content || [])
    .filter((part) => part.type === 'text')
    .map((part) => part.text || '')
    .join('')
    .trim()
  if (textFromParts.length > 0) return textFromParts

  return ''
}

// 后端条目（一条枝）的 run 状态，带上所在树的版本号。
export const branchToActivity = (
  branch: BranchActivity,
  version: number
): ConversationActivity => ({
  version,
  running: branch.running,
  has_unread: branch.has_unread,
  marked_unread: branch.marked_unread,
  ...(branch.read_up_to !== undefined ? { read_up_to: branch.read_up_to } : {}),
  active_run: branch.active_run,
  latest_run: branch.latest_run,
  unread_runs: branch.unread_runs ?? [],
})

// 后端条目（一条枝）-> 前端 Conversation ViewModel。run 状态另存在 chatStore.activities。
export const branchToConversation = (branch: BranchActivity): Conversation => {
  const { session_id, tree_id, title, last_message, pinned, updated_at, origin, group } = branch
  const updatedAt = new Date(updated_at).getTime()
  return {
    ...(origin ? { origin } : {}),
    ...(group ? { group, primary: !!branch.primary } : {}),
    avatars: branch.responders?.length ? responderAvatars(branch.responders) : undefined,
    id: session_id,
    treeId: tree_id,
    sessionId: session_id,
    title,
    pinned,
    updatedAt,
    unreadCount: 0,
    lastMessage: last_message
      ? previewMessage({
          id: `last-${session_id}`,
          conversationId: session_id,
          role: 'assistant',
          content: last_message,
          timestamp: updatedAt,
        })
      : undefined,
  }
}

const asHiddenNotice = (mapped: Message, notice: boolean): Message => {
  mapped.hidden = true
  if (notice) mapped.notice = true
  return mapped
}

// Live agui.InboxEntry.message -> Message ViewModel (used by live inbox_delivered events).
export const inboxNoticeToMessage = (
  msg: SessionMessage,
  conversationId: string,
  index: number
): Message => asHiddenNotice(sessionMessageToMessage(msg, conversationId, index), true)

export const sessionMessageToMessage = (
  msg: SessionMessage,
  conversationId: string,
  index: number
): Message => {
  const role = (msg.role === 'tool' ? 'assistant' : msg.role) as Message['role']
  const attachments = role === 'user' ? extractUserAttachments(msg) : []
  const display = displayRecord(msg.extra?.['_display'])
  const peer = displayRecord(display?.session_message)
  const fromSessionId = typeof peer?.from_session_id === 'string' ? peer.from_session_id : undefined
  const content =
    fromSessionId && typeof peer?.message === 'string'
      ? peer.message
      : role === 'user'
        ? buildSessionUserDisplayContent(msg)
        : msg.content || ''
  const uid = messageUid(msg.extra)
  const dbId = typeof msg.id === 'number' ? msg.id : undefined

  return {
    id: uid || (dbId ? `${conversationId}-${dbId}` : `${conversationId}-index-${index}`),
    sourceMessageId: uid,
    dbId,
    parentDbId: msg.parent_id,
    sessionId: msg.session,
    conversationId,
    role,
    content,
    ...(role === 'user' ? { inputText: content } : {}),
    attachments: attachments.length > 0 ? attachments : undefined,
    timestamp: msg.created_at ? new Date(msg.created_at).getTime() : Date.now() - (1000 - index),
    status: 'sent',
    model: msg.model,
    agent: msg.agent_id || undefined,
    mode: msg.mode,
    agent_name: msg.agent_name ?? undefined,
    startsBranch: msg.starts_branch,
    continuesRun: msg.extra?.['_continues_run'] === true || undefined,
    fromSessionId,
    systemReminder: parseSystemReminder(display?.system_reminder),
    incomplete: msg.extra?.['_incomplete'] === true || undefined,
    superseded: msg.extra?.['_superseded'] === true || undefined,
    usage: role === 'assistant' ? parseTokenUsage(msg.response_meta?.usage) : undefined,
  }
}

/**
 * Puts the compaction divider above the first message built from the context
 * start; replaces any earlier one. Matched by public identity, or by DB id for
 * messages saved without one.
 */
export const markContextStart = (list: Message[], start?: ContextStart | null): void => {
  const at = start
    ? list.findIndex((m) => (start.uid ? m.sourceMessageId === start.uid : m.dbId === start.no))
    : -1
  list.forEach((m, i) => {
    // Assigned on every message: a history reconcile only copies keys it carries.
    m.compactedAbove = i === at || undefined
  })
}

// 原生后端消息列表 → 前端 Message 列表（直接映射 wire.Node：拆分 assistant(content+tc)、折叠 tool_result）
export function mapSessionMessages(rows: NativeMessageRow[], conversationId: string): Message[] {
  const result: Message[] = []
  // Tool calls by id, so a tool result finds its call without scanning back. A later
  // call with the same id replaces an earlier one, as the backward scan preferred it.
  const toolCalls = new Map<string, ToolCallState>()

  for (const row of rows) {
    const { node } = row
    const parts = node.parts ?? []
    const display = displayRecord(node.display)
    const extraValues = displayRecord(node.extras?.values)

    // tool 消息 → 折叠到对应 tool call Message 的 result 字段
    if (node.role === 'tool') {
      const resultPart = parts.find((part) => part.t === 'tool_result')
      const tcId = resultPart?.call
      if (tcId) {
        const tc = toolCalls.get(tcId)
        if (tc) {
          if (!tc.name && resultPart?.name) tc.name = resultPart.name
          tc.result =
            resultPart?.text ??
            parts
              .filter((part) => part.t === 'text')
              .map((part) => part.text ?? '')
              .join('')
          const images = parts
            .filter((part) => part.t === 'image')
            .map(imageSrc)
            .filter(Boolean)
          if (images.length > 0) tc.images = images
          const webFetch = displayRecord(display?.web_fetch) as WebFetchMeta | undefined
          const toolOutput = displayRecord(display?.tool_output) as ToolOutputMeta | undefined
          const backgroundTask = parseBackgroundTaskMeta(display?.background_task)
          const askUser = parseAskUserMeta(display?.ask_user_question)
          const subagent = displayRecord(display?.subagent) as SubagentMeta | undefined
          if (webFetch || toolOutput || backgroundTask || askUser || subagent) {
            tc.meta = {
              ...tc.meta,
              ...(webFetch ? { webFetch } : {}),
              ...(toolOutput ? { toolOutput } : {}),
              ...(backgroundTask ? { backgroundTask } : {}),
              ...(askUser ? { askUser } : {}),
              ...(subagent ? { subagent } : {}),
            }
          }
        }
      }
      continue
    }

    const origin = normalizeOrigin(node.origin)
    const parentDbId = row.parent_no || undefined
    const branch = mapSiblings(row.siblings)
    const ts = row.created_at
      ? new Date(row.created_at).getTime()
      : Date.now() - (1000 - result.length)

    if (node.role === 'assistant') {
      const textParts: string[] = []
      const reasoningParts: string[] = []
      const images: string[] = []
      const calls: Array<{ id: string; name: string; args: string }> = []
      for (const part of parts) {
        if (part.t === 'text' && part.text) textParts.push(part.text)
        else if (part.t === 'reasoning' && part.text) reasoningParts.push(part.text)
        else if (part.t === 'image') {
          const src = imageSrc(part)
          if (src) images.push(src)
        } else if (part.t === 'tool_call' && part.call) {
          calls.push({ id: part.call, name: part.name ?? '', args: part.args ?? '' })
        }
      }
      const content = textParts.join('')
      const reasoningContent = reasoningParts.length > 0 ? reasoningParts.join('') : undefined
      const reasoningMs =
        reasoningContent && node.reasoning_ms && node.reasoning_ms > 0
          ? node.reasoning_ms
          : undefined
      const uid = node.id && !UNNAMED_REPLY_RE.test(node.id) ? node.id : undefined
      const usage = parseTokenUsage(node.usage)
      const body: Message = {
        id:
          uid ||
          (row.no ? `${conversationId}-${row.no}` : `${conversationId}-index-${result.length}`),
        sourceMessageId: uid,
        dbId: row.no,
        parentDbId,
        sessionId: row.branch_id,
        conversationId,
        role: 'assistant',
        content,
        reasoning_content: reasoningContent,
        reasoningStatus: reasoningContent ? 'done' : undefined,
        reasoningMs,
        images: images.length > 0 ? images : undefined,
        timestamp: ts,
        ...spanFields(node.timing?.body),
        speakerModel: origin.speakerModel,
        replyRun: origin.replyRun,
        status: 'sent',
        model: origin.model,
        agent: origin.agent,
        mode: origin.mode,
        agent_name: origin.agentName,
        branch,
        startsBranch: row.starts_branch,
        continuesRun: node.continues_run || undefined,
        incomplete: node.incomplete || undefined,
        superseded: node.superseded || undefined,
        usage,
      }

      if (calls.length > 0) {
        const firstCall = node.timing?.tools?.[calls[0]!.id]
        const separateThought =
          !!body.reasoning_content &&
          !!firstCall?.start &&
          shouldShowTimeSeparator(body, {
            timestamp: firstCall.start,
            previousContentAt: firstCall.previous,
          })
        const hasBody = hasMessageBody(body.content, body.images) || separateThought
        if (hasBody) result.push(body)

        for (let i = 0; i < calls.length; i++) {
          const tc = calls[i]!
          const shouldCarryReasoning = i === 0 && !hasBody && !!reasoningContent
          const call: ToolCallState = {
            id: tc.id,
            name: tc.name,
            args: tc.args,
            status: 'done',
            notExecuted: node.superseded || undefined,
          }
          if (!node.superseded) toolCalls.set(tc.id, call)
          result.push({
            id: uid ? toolMessageId(uid, tc.id) : `${conversationId}-tool-${tc.id}`,
            sourceMessageId: uid,
            dbId: i === 0 ? row.no : undefined,
            parentDbId: i === 0 ? parentDbId : undefined,
            sessionId: row.branch_id,
            conversationId,
            role: 'assistant',
            content: '',
            ...(shouldCarryReasoning
              ? {
                  reasoning_content: reasoningContent,
                  reasoningStatus: 'done' as const,
                  reasoningMs,
                }
              : {}),
            timestamp: ts,
            ...spanFields(
              shouldCarryReasoning
                ? joinedSpan(node.timing?.body, node.timing?.tools?.[tc.id])
                : node.timing?.tools?.[tc.id]
            ),
            replyRun: origin.replyRun,
            speakerModel: origin.speakerModel,
            status: 'sent',
            model: origin.model,
            agent: origin.agent,
            mode: origin.mode,
            agent_name: origin.agentName,
            branch: i === 0 ? branch : undefined,
            startsBranch: i === 0 && row.starts_branch,
            incomplete: node.incomplete || undefined,
            superseded: node.superseded || undefined,
            usage: i === 0 && !hasBody ? usage : undefined,
            tool_calls: [call],
          })
        }
        continue
      }

      result.push(extraValues?.hidden === true ? asHiddenNotice(body, false) : body)
      continue
    }

    // user / system / injection → 直接映射
    const role: Message['role'] = node.role === 'system' ? 'system' : 'user'
    const attachments: ImageAttachment[] =
      role === 'user'
        ? parts
            .filter((part) => part.t === 'image' && (part.url || part.data || part.key))
            .map((part) => ({
              mimeType: part.mime || 'image/png',
              data: part.data || '',
              url: part.url,
              // The signed URL is only a preview; edits must resend the durable storage key.
              s3Key: part.key,
            }))
        : []
    const text = parts
      .filter((part) => part.t === 'text')
      .map((part) => part.text ?? '')
      .join('')
    const peer = displayRecord(display?.session_message)
    const fromSessionId =
      typeof peer?.from_session_id === 'string' ? peer.from_session_id : undefined
    const content = fromSessionId && typeof peer?.message === 'string' ? peer.message : text
    const uid = node.client_id || undefined
    const inboxId = parseInboxClientId(node.client_id)
    const sysReminderRaw = display?.system_reminder
    const isTaskNotice =
      extraValues?.['_inbox_kind'] === 'task_notification' ||
      sysReminderRaw === true ||
      !!displayRecord(sysReminderRaw)
    const isHidden = extraValues?.hidden === true || node.role === 'injection' || isTaskNotice

    const mapped: Message = {
      id:
        uid ||
        (row.no ? `${conversationId}-${row.no}` : `${conversationId}-index-${result.length}`),
      sourceMessageId: uid,
      dbId: row.no,
      parentDbId,
      sessionId: row.branch_id,
      conversationId,
      role,
      content,
      ...(role === 'user' ? { inputText: content } : {}),
      attachments: attachments.length > 0 ? attachments : undefined,
      timestamp: ts,
      ...spanFields(node.timing?.body),
      replyRun: origin.replyRun,
      status: 'sent',
      model: origin.model,
      agent: origin.agent,
      mode: origin.mode,
      agent_name: origin.agentName,
      branch,
      startsBranch: row.starts_branch,
      continuesRun: node.continues_run || undefined,
      fromSessionId,
      systemReminder: parseSystemReminder(sysReminderRaw),
      inboxId,
      incomplete: node.incomplete || undefined,
      superseded: node.superseded || undefined,
    }
    result.push(isHidden ? asHiddenNotice(mapped, isTaskNotice) : mapped)
  }

  return result
}
