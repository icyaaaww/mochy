import type { AguiEvent, AguiEventOf, AguiEventType } from '@/shared/types/agui'

// AG-UI 1.0 as any consumer reads it, knowing nothing of the server that
// sends it: which events the protocol describes, and the members each must
// carry. A described member of the wrong type is malformed; members the
// schema does not describe are left for the layers above.

export const isObject = (v: unknown): v is Record<string, unknown> =>
  typeof v === 'object' && v !== null && !Array.isArray(v)

type Member = 'text' | 'array' | 'object' | 'any' | 'content'

// The members each event type requires, by kind; `type` aside.
const REQUIRED: Record<AguiEventType, Record<string, Member>> = {
  TEXT_MESSAGE_START: { messageId: 'text' },
  TEXT_MESSAGE_CONTENT: { messageId: 'text', delta: 'text' },
  TEXT_MESSAGE_END: { messageId: 'text' },
  TEXT_MESSAGE_CHUNK: {},
  TOOL_CALL_START: { toolCallId: 'text', toolCallName: 'text' },
  TOOL_CALL_ARGS: { toolCallId: 'text', delta: 'text' },
  TOOL_CALL_END: { toolCallId: 'text' },
  TOOL_CALL_CHUNK: {},
  TOOL_CALL_RESULT: { messageId: 'text', toolCallId: 'text', content: 'content' },
  STATE_SNAPSHOT: { snapshot: 'any' },
  STATE_DELTA: { delta: 'array' },
  MESSAGES_SNAPSHOT: { messages: 'array' },
  ACTIVITY_SNAPSHOT: { messageId: 'text', activityType: 'text', content: 'object' },
  ACTIVITY_DELTA: { messageId: 'text', activityType: 'text', patch: 'array' },
  RAW: { event: 'any' },
  CUSTOM: { name: 'text', value: 'any' },
  RUN_STARTED: { threadId: 'text', runId: 'text' },
  RUN_FINISHED: { threadId: 'text', runId: 'text' },
  RUN_ERROR: { message: 'text' },
  STEP_STARTED: { stepName: 'text' },
  STEP_FINISHED: { stepName: 'text' },
  REASONING_START: { messageId: 'text' },
  REASONING_MESSAGE_START: { messageId: 'text' },
  REASONING_MESSAGE_CONTENT: { messageId: 'text', delta: 'text' },
  REASONING_MESSAGE_END: { messageId: 'text' },
  REASONING_MESSAGE_CHUNK: {},
  REASONING_END: { messageId: 'text' },
  REASONING_ENCRYPTED_VALUE: { subtype: 'text', entityId: 'text', encryptedValue: 'text' },
  SUBAGENT_STARTED: { subagentRunId: 'text', name: 'text' },
  SUBAGENT_FINISHED: { subagentRunId: 'text' },
  SUBAGENT_ERROR: { subagentRunId: 'text', message: 'text' },
}

const fits = (kind: Member, v: unknown): boolean => {
  switch (kind) {
    case 'text':
      return typeof v === 'string'
    case 'array':
      return Array.isArray(v)
    case 'object':
      return isObject(v)
    case 'content':
      return typeof v === 'string' || Array.isArray(v)
    case 'any':
      return v !== undefined
  }
}

/** The text members an event type requires. */
export const requiredText = (type: string): string[] =>
  Object.entries(REQUIRED[type as AguiEventType] ?? {})
    .filter(([, kind]) => kind === 'text')
    .map(([member]) => member)

/**
 * isAguiEvent: value is an event the protocol describes, carrying the
 * members its type requires with the right kinds, and a timestamp and
 * metadata of the right kinds when it has them. An event of a type the
 * protocol does not describe is not one: a consumer drops it.
 */
export const isAguiEvent = (value: unknown): value is AguiEvent => {
  if (!isObject(value) || typeof value.type !== 'string') return false
  const required = REQUIRED[value.type as AguiEventType]
  if (!required) return false
  if (value.timestamp !== undefined && typeof value.timestamp !== 'number') return false
  if (value.metadata !== undefined && !isObject(value.metadata)) return false
  return Object.entries(required).every(([member, kind]) => fits(kind, value[member]))
}

/** A run stopped on purpose before it completed: neither success nor failure. */
export const isCancelled = (event: AguiEventOf<'RUN_FINISHED'>): boolean =>
  event.outcome?.type === 'cancelled'

type ResultContent = AguiEventOf<'TOOL_CALL_RESULT'>['content']

/** Text of a tool result; parts other than text carry none. */
export const contentText = (content: ResultContent): string =>
  typeof content === 'string'
    ? content
    : content.map((part) => (part.type === 'text' ? part.text : '')).join('')

/**
 * Images of a tool result as img srcs, in part order: a URL source's link, a
 * data source as a data URL. A file source is a handle only its provider can
 * resolve, which a consumer must not fetch, so it shows nothing.
 */
export const contentImages = (content: ResultContent): string[] =>
  typeof content === 'string'
    ? []
    : content.flatMap((part) => {
        if (part.type !== 'image') return []
        const { source } = part
        if (source.type === 'url') return [source.value]
        if (source.type === 'data') return [`data:${source.mimeType};base64,${source.value}`]
        return []
      })
