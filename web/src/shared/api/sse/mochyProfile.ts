import type { AguiEvent, AguiEventOf } from '@/shared/types/agui'
import type { Profile2Event, WireEvent } from '@/shared/types'
import { isAguiEvent, isObject, requiredText } from './agui'

// The server's AG-UI 1.0 profile (profile 3, asked for with ?profile=3):
// what Mochy adds to the protocol travels as metadata under mochy. keys and
// as mochy.-prefixed CUSTOM events. A stream that does not say it is
// profile 3 — an older server, an older recording — is profile 2, which
// upcast turns into what profile 3 sends for it.

/** The query value that asks the native stream for profile 3. */
export const PROFILE = '3'

const PREFIX = 'mochy.'

const META = {
  profile: 'mochy.profile',
  sessionId: 'mochy.sessionId',
  execId: 'mochy.execId',
  agentId: 'mochy.agentId',
  agentName: 'mochy.agentName',
  mode: 'mochy.mode',
  model: 'mochy.model',
  runKind: 'mochy.runKind',
  imageParams: 'mochy.imageParams',
  startedAt: 'mochy.startedAt',
  resumeCursor: 'mochy.resumeCursor',
  liveCursor: 'mochy.liveCursor',
  roundAfter: 'mochy.roundAfter',
  previousContentAt: 'mochy.previousContentAt',
  display: 'mochy.display',
  images: 'mochy.images',
} as const

/** What RUN_STARTED tells about the run beyond the protocol's ids. */
export interface RunInfo {
  sessionId?: string
  execId?: string
  agentId?: string
  agentName?: string
  mode?: 'agent' | 'chat'
  model?: string
  /** Server run kind (e.g. 'compact' for manual compaction). */
  runKind?: string
  /** Image-generation parameters the user chose for the run, as the server sent them. */
  imageParams?: unknown
  /** Original run start time (RFC 3339), unchanged on resume. */
  startedAt?: string
  /** Resume streams: the cursor ("gen.offset") the server resumes from. */
  resumeCursor?: string
  /** Resume streams: the cursor at the stream head when resume began. Present when the
   * cursor was retained; its presence promises a replay_end marker. */
  liveCursor?: string
  /** Round resumes only: the message of the round the run ended last. History without
   * it was read before that round ended, so the streamed round does not follow it. */
  roundAfter?: string
}

const str = (v: unknown): string | undefined => (typeof v === 'string' ? v : undefined)
const num = (v: unknown): number | undefined => (typeof v === 'number' ? v : undefined)

export const runInfo = (event: AguiEventOf<'RUN_STARTED'>): RunInfo => {
  const m = event.metadata ?? {}
  const mode = m[META.mode]
  return {
    sessionId: str(m[META.sessionId]),
    execId: str(m[META.execId]),
    agentId: str(m[META.agentId]),
    agentName: str(m[META.agentName]),
    mode: mode === 'agent' || mode === 'chat' ? mode : undefined,
    model: str(m[META.model]),
    runKind: str(m[META.runKind]),
    imageParams: m[META.imageParams],
    startedAt: str(m[META.startedAt]),
    resumeCursor: str(m[META.resumeCursor]),
    liveCursor: str(m[META.liveCursor]),
    roundAfter: str(m[META.roundAfter]),
  }
}

/** The name of one of Mochy's CUSTOM events, without its prefix; undefined for others'. */
export const mochyName = (event: AguiEventOf<'CUSTOM'>): string | undefined =>
  event.name.startsWith(PREFIX) ? event.name.slice(PREFIX.length) : undefined

/** When the content before this event's was produced, for the gap between them. */
export const previousContentAt = (event: AguiEvent): number | undefined =>
  num(event.metadata?.[META.previousContentAt])

/** A tool result's display metadata, shaped as its message's display in history. */
export const toolResultDisplay = (
  event: AguiEventOf<'TOOL_CALL_RESULT'>
): Record<string, unknown> | undefined => {
  const display: unknown = event.metadata?.[META.display]
  return isObject(display) ? display : undefined
}

/** A tool result's image items with their storage keys and refs; its content carries only URLs. */
export const toolResultImages = (event: AguiEventOf<'TOOL_CALL_RESULT'>): unknown =>
  event.metadata?.[META.images]

const isProfile3 = (event: WireEvent): boolean =>
  (event as { metadata?: Record<string, unknown> }).metadata?.[META.profile] === Number(PROFILE)

const defined = (fields: Record<string, unknown>): Record<string, unknown> =>
  Object.fromEntries(Object.entries(fields).filter(([, v]) => v !== undefined))

/** The ids of the run a stream carries, from its RUN_STARTED. */
export interface RunIds {
  threadId: string
  runId: string
}

// Profile 3 writes a member 1.0 requires even when the event has none for
// it, as an empty string.
const filled = (event: Record<string, unknown>): AguiEvent => {
  for (const member of requiredText(String(event.type))) event[member] ??= ''
  return event as AguiEvent
}

// image_content and message_display name their message message_id in profile 3,
// as the server's other CUSTOM values do.
const MESSAGE_ID_VALUES = new Set(['image_content', 'message_display'])
const messageIdValue = (value: unknown): unknown => {
  if (!isObject(value) || !('messageId' in value)) return value
  const { messageId, ...rest } = value
  return { ...rest, message_id: messageId }
}

/**
 * upcast is what profile 3 sends for a profile 2 event of the run `ids`
 * names. A profile 2 frame's timestamp is when the server wrote it, which
 * profile 3 does not send: its timestamp is the content time.
 */
export const upcast = (
  event: Profile2Event,
  ids: RunIds = { threadId: '', runId: '' }
): AguiEvent => {
  const { contentAt: at, previousContentAt: previous, ...rest } = event
  const base = defined({
    timestamp: at,
    metadata: previous === undefined ? undefined : { [META.previousContentAt]: previous },
  })
  delete (rest as { timestamp?: unknown }).timestamp
  switch (rest.type) {
    case 'RUN_STARTED': {
      const {
        sessionId,
        execId,
        agentId,
        agentName,
        mode,
        model,
        runKind,
        imageParams,
        startedAt,
        ...run
      } = rest
      const { resumeCursor, liveCursor, roundAfter, protocolVersion: _protocol, ...ids } = run
      return filled({
        ...ids,
        protocolVersion: '1.0',
        ...base,
        metadata: defined({
          [META.profile]: Number(PROFILE),
          [META.sessionId]: sessionId,
          [META.execId]: execId,
          [META.agentId]: agentId,
          [META.agentName]: agentName,
          [META.mode]: mode,
          [META.model]: model,
          [META.runKind]: runKind,
          [META.imageParams]: imageParams,
          [META.startedAt]: startedAt,
          [META.resumeCursor]: resumeCursor,
          [META.liveCursor]: liveCursor,
          [META.roundAfter]: roundAfter,
        }),
      })
    }
    case 'RUN_ERROR':
      if (rest.code === 'cancelled')
        return { type: 'RUN_FINISHED', ...ids, outcome: { type: 'cancelled' }, ...base }
      return filled({ ...rest, ...base })
    case 'CUSTOM': {
      const value = MESSAGE_ID_VALUES.has(rest.name) ? messageIdValue(rest.value) : rest.value
      return filled({ ...rest, name: PREFIX + rest.name, value: value ?? {}, ...base })
    }
    default:
      return filled({ ...rest, ...base })
  }
}

/**
 * A reader for one stream: its RUN_STARTED says whether it is profile 3,
 * and the events of a profile 2 stream are upcast. What AG-UI 1.0 does not
 * describe, or describes with members of the wrong kind, reads as nothing.
 */
export const createWireReader = () => {
  let profile3 = false
  let ids: RunIds = { threadId: '', runId: '' }
  return (event: WireEvent): AguiEvent | undefined => {
    if (event.type === 'RUN_STARTED') {
      profile3 = isProfile3(event)
      ids = { threadId: event.threadId, runId: event.runId ?? '' }
    }
    const read: unknown = profile3 ? event : upcast(event as Profile2Event, ids)
    return isAguiEvent(read) ? read : undefined
  }
}
