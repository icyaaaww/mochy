import { shouldShowTimeSeparator } from '../utils/conversationLabels'
import { timingOf, spanFields, joinedSpan } from '../utils/contentTiming'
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
  SessionMessage,
} from '@/shared/types'
import { hasMessageBody, messageUid, toolMessageId } from '@/features/chat/messageIdentity'

// 从持久化的 message.extra._display.web_fetch 取出展示用网页元数据（刷新重建通道）。
// 与后端 chat_usecase.go 的 messageDisplayKey="_display" 对应。
const extractWebFetchMeta = (msg: SessionMessage): WebFetchMeta | undefined => {
  const display = msg.extra?.['_display']
  if (!display || typeof display !== 'object') return undefined
  const wf = (display as Record<string, unknown>)['web_fetch']
  if (!wf || typeof wf !== 'object') return undefined
  return wf as WebFetchMeta
}

const extractToolOutputMeta = (msg: SessionMessage): ToolOutputMeta | undefined => {
  const display = msg.extra?.['_display']
  if (!display || typeof display !== 'object') return undefined
  const output = (display as Record<string, unknown>)['tool_output']
  return output && typeof output === 'object' ? (output as ToolOutputMeta) : undefined
}

const extractSubagentMeta = (msg: SessionMessage): SubagentMeta | undefined => {
  const display = msg.extra?.['_display']
  if (!display || typeof display !== 'object') return undefined
  const meta = (display as Record<string, unknown>)['subagent']
  return meta && typeof meta === 'object' ? (meta as SubagentMeta) : undefined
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

export const extractAssistantImages = (msg: SessionMessage): string[] =>
  imageSources(msg.assistant_output_multi_content || [])

// A tool result's images (a Read of an image) arrive as its multi-content parts.
export const extractToolImages = (msg: SessionMessage): string[] =>
  imageSources(msg.user_input_multi_content || [])

const imageSources = (parts: { type: string; image?: unknown }[]): string[] =>
  parts
    .filter((part) => part.type === 'image_url')
    .map((part) => imageSrc(part.image))
    .filter(Boolean)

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

const mapBranchInfo = (msg: SessionMessage): Message['branch'] => {
  if (!msg.branch || msg.branch.total <= 1) return undefined
  return {
    current: msg.branch.current,
    total: msg.branch.total,
    options: msg.branch.options.map((option) => ({
      messageId: option.message_id,
      sessionId: option.session_id,
    })),
  }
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
    // An older server sends none: the avatars then come from the loaded history.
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

// 后端 SessionMessage DTO -> 前端 Message ViewModel（单条直映射）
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
  const assistantImages = role === 'assistant' ? extractAssistantImages(msg) : []
  const peer = displayRecord(displayRecord(msg.extra?.['_display'])?.session_message)
  const fromSessionId = typeof peer?.from_session_id === 'string' ? peer.from_session_id : undefined
  const content =
    fromSessionId && typeof peer?.message === 'string'
      ? peer.message
      : role === 'user'
        ? buildSessionUserDisplayContent(msg)
        : msg.content ||
          (msg.assistant_output_multi_content || [])
            .filter((part) => part.type === 'text')
            .map((part) => part.text || '')
            .join('')
  const uid = messageUid(msg.extra)

  return {
    id: uid || (msg.id ? `${conversationId}-${msg.id}` : `${conversationId}-index-${index}`),
    sourceMessageId: uid,
    dbId: msg.id,
    parentDbId: msg.parent_id,
    sessionId: msg.session,
    conversationId,
    role,
    content,
    ...(role === 'user' ? { inputText: content } : {}),
    reasoning_content: msg.reasoning_content,
    reasoningStatus: msg.reasoning_content ? 'done' : undefined,
    reasoningMs: msg.reasoning_content ? reasoningMsOf(msg.extra) : undefined,
    attachments: attachments.length > 0 ? attachments : undefined,
    images: assistantImages.length > 0 ? assistantImages : undefined,
    timestamp: msg.created_at ? new Date(msg.created_at).getTime() : Date.now() - (1000 - index),
    ...spanFields(timingOf(msg.extra).body),
    speakerModel:
      typeof msg.extra?.['_speaker_model'] === 'string' ? msg.extra['_speaker_model'] : undefined,
    replyRun: typeof msg.extra?.['_reply_run'] === 'string' ? msg.extra['_reply_run'] : undefined,
    status: 'sent',
    model: msg.model,
    agent: msg.agent_id || undefined,
    mode: msg.mode,
    agent_name: msg.agent_name ?? undefined,
    branch: mapBranchInfo(msg),
    startsBranch: msg.starts_branch,
    continuesRun: msg.extra?.['_continues_run'] === true || undefined,
    fromSessionId,
    systemReminder: parseSystemReminder(displayRecord(msg.extra?.['_display'])?.system_reminder),
    inboxId: typeof msg.extra?.['_inbox_id'] === 'number' ? msg.extra['_inbox_id'] : undefined,
    incomplete: msg.extra?.['_incomplete'] === true || undefined,
    superseded: msg.extra?.['_superseded'] === true || undefined,
    usage: role === 'assistant' ? parseTokenUsage(msg.response_meta?.usage) : undefined,
  }
}

// A round's thinking time as the server recorded it; absent on older messages.
export const reasoningMsOf = (extra: Record<string, unknown> | undefined): number | undefined => {
  const ms = extra?.['_reasoning_ms']
  return typeof ms === 'number' ? ms : undefined
}

// Inbox task notifications are user-role turns
// for the model but system context for the reader: render them collapsed.
export const isInboxNotice = (msg: SessionMessage): boolean => {
  const kind = msg.extra?.['_inbox_kind']
  return kind === 'task_notification'
}

const asHiddenNotice = (mapped: Message, notice: boolean): Message => {
  mapped.hidden = true
  if (notice) mapped.notice = true
  return mapped
}

/**
 * Puts the compaction divider above the first message built from the context
 * start; replaces any earlier one. Matched by public identity, or by DB id for
 * messages saved without one.
 */
export const markContextStart = (list: Message[], start?: ContextStart): void => {
  const at = start
    ? list.findIndex((m) =>
        start.message_uid ? m.sourceMessageId === start.message_uid : m.dbId === start.message_id
      )
    : -1
  list.forEach((m, i) => {
    // Assigned on every message: a history reconcile only copies keys it carries.
    m.compactedAbove = i === at || undefined
  })
}

// 后端消息列表 → 前端 Message 列表（拆分 assistant(content+tc)、折叠 tool results）
export function mapSessionMessages(messages: SessionMessage[], conversationId: string): Message[] {
  const result: Message[] = []
  // Tool calls by id, so a tool result finds its call without scanning back. A later
  // call with the same id replaces an earlier one, as the backward scan preferred it.
  const toolCalls = new Map<string, ToolCallState>()

  for (const msg of messages) {
    const isHidden = !!msg.extra?.hidden

    // tool 消息 → 折叠到对应 tool call Message 的 result 字段
    if (msg.role === 'tool') {
      const tcId = msg.tool_call_id
      if (tcId) {
        const webFetch = extractWebFetchMeta(msg)
        const toolOutput = extractToolOutputMeta(msg)
        const display = displayRecord(msg.extra?.['_display'])
        const backgroundTask = parseBackgroundTaskMeta(display?.background_task)
        const askUser = parseAskUserMeta(display?.ask_user_question)
        const subagent = extractSubagentMeta(msg)
        const images = extractToolImages(msg)
        const tc = toolCalls.get(tcId)
        if (tc) {
          tc.result = msg.content
          if (images.length > 0) tc.images = images
          if (webFetch) tc.meta = { ...tc.meta, webFetch }
          if (toolOutput) tc.meta = { ...tc.meta, toolOutput }
          if (backgroundTask) tc.meta = { ...tc.meta, backgroundTask }
          if (askUser) tc.meta = { ...tc.meta, askUser }
          if (subagent) tc.meta = { ...tc.meta, subagent }
        }
      }
      continue
    }

    // assistant + 带 tool_calls → 拆成：文本 Message + 每个 tc 独立 Message
    if (msg.role === 'assistant' && msg.tool_calls && msg.tool_calls.length > 0) {
      const body = sessionMessageToMessage(msg, conversationId, result.length)
      const firstCall = timingOf(msg.extra).tools?.[msg.tool_calls[0]!.id]
      const separateThought =
        !!body.reasoning_content &&
        !!firstCall?.start &&
        shouldShowTimeSeparator(body, {
          timestamp: firstCall.start,
          previousContentAt: firstCall.previous,
        })
      const hasBody = hasMessageBody(body.content, body.images) || separateThought
      const ts = msg.created_at
        ? new Date(msg.created_at).getTime()
        : Date.now() - (1000 - result.length)

      // 有文本内容 → 先产出文本 Message
      if (hasBody) result.push(body)

      // 每个 tool call → 独立 Message
      // 如果 content 为空但有 reasoning，将 reasoning 附加到第一个 tool call
      for (let i = 0; i < msg.tool_calls.length; i++) {
        const tc = msg.tool_calls[i]!
        const shouldCarryReasoning = i === 0 && !hasBody && !!msg.reasoning_content
        const call: ToolCallState = {
          id: tc.id,
          name: tc.function.name,
          args: tc.function.arguments,
          status: 'done',
          notExecuted: body.superseded || undefined,
        }
        if (!body.superseded) toolCalls.set(tc.id, call)
        result.push({
          id: body.sourceMessageId
            ? toolMessageId(body.sourceMessageId, tc.id)
            : `${conversationId}-tool-${tc.id}`,
          sourceMessageId: body.sourceMessageId,
          dbId: i === 0 ? msg.id : undefined,
          parentDbId: i === 0 ? msg.parent_id : undefined,
          sessionId: msg.session,
          conversationId,
          role: 'assistant',
          content: '',
          ...(shouldCarryReasoning
            ? {
                reasoning_content: msg.reasoning_content,
                reasoningStatus: 'done' as const,
                reasoningMs: body.reasoningMs,
              }
            : {}),
          timestamp: ts,
          ...spanFields(
            shouldCarryReasoning
              ? joinedSpan(timingOf(msg.extra).body, timingOf(msg.extra).tools?.[tc.id])
              : timingOf(msg.extra).tools?.[tc.id]
          ),
          replyRun: body.replyRun,
          speakerModel: body.speakerModel,
          status: 'sent',
          model: msg.model,
          agent: msg.agent_id || undefined,
          mode: msg.mode,
          agent_name: msg.agent_name ?? undefined,
          branch: i === 0 ? mapBranchInfo(msg) : undefined,
          startsBranch: i === 0 && msg.starts_branch,
          incomplete: body.incomplete,
          superseded: body.superseded,
          usage: i === 0 && !hasBody ? body.usage : undefined,
          tool_calls: [call],
        })
      }
      continue
    }

    // user / system / 普通 assistant → 直接映射
    if (isHidden || isInboxNotice(msg)) {
      const mapped = sessionMessageToMessage(msg, conversationId, result.length)
      result.push(asHiddenNotice(mapped, isInboxNotice(msg)))
    } else {
      result.push(sessionMessageToMessage(msg, conversationId, result.length))
    }
  }

  return result
}
