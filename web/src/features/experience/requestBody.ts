import { redactSecrets } from '@/shared/experience/types'
import type { JsonValue, RunAgentInput } from '@/shared/types'
import { readThinking } from '@/features/agent/thinking'

// One comparison for "is this the request that was recorded": client replay
// checks every non-GET body against its api_request / stream_open body, and a
// backend replay checks the run the page posts against the recorded run
// request. Both normalize, then report the first path that differs.
//
// Normalization drops only what a replayed page cannot reproduce and the
// server does not act on: values minted per page instance (run and message
// ids, the client executor, AskUserQuestion's per-tab client id and report
// counter) and credentials the recording masked. Everything a person chose
// (messages, model parameters, branch start, answers, queued turns) stays.

/**
 * What the backend parses a run input back to, in AG-UI terms: ids the client
 * mints (run, message, client executor) and fields it does not record (machine
 * mount) dropped, unset and empty values as the canonical request omits them.
 */
export function canonicalRunInput(input: RunAgentInput): Record<string, JsonValue> {
  const props = input.forwardedProps ?? {}
  const out: Record<string, JsonValue> = {}
  if (input.threadId) out.threadId = input.threadId
  if (input.sessionId) out.sessionId = input.sessionId
  if (input.regenerate) out.regenerate = true
  if (input.branchParentMessageId !== undefined)
    out.branchParentMessageId = input.branchParentMessageId
  if (input.branchFromRoot) out.branchFromRoot = true
  if (input.continue) out.continue = true
  if (input.switchChannel) out.switchChannel = true
  if (input.channel) out.channel = input.channel
  out.messages = (input.messages ?? []).map((m) => ({
    role: m.role,
    content: (typeof m.content === 'string'
      ? [{ type: 'text', text: m.content }]
      : m.content.map((part) =>
          Object.fromEntries(Object.entries(part).filter(([, v]) => v !== undefined))
        )) as JsonValue,
  }))
  const forwarded: Record<string, JsonValue> = {}
  for (const key of ['model', 'agent', 'mode', 'system_prompt'] as const)
    if (props[key]) forwarded[key] = props[key]
  // As the backend parses it: a switch from before levels is the level it meant.
  if (props.thinking != null) forwarded.thinking = readThinking(props.thinking)
  const agent = props.agent_config as Record<string, JsonValue> | undefined
  if (agent)
    forwarded.agent_config = {
      system_prompt: agent.system_prompt ?? '',
      tools: agent.tools ?? [],
      skills: agent.skills ?? [],
    }
  out.forwardedProps = forwarded
  return out
}

/** The first path where two normalized values differ. */
function firstDifference(a: JsonValue, b: JsonValue, path: string): string | undefined {
  if (Array.isArray(a) && Array.isArray(b)) {
    if (a.length !== b.length) return `${path}.length`
    for (let i = 0; i < a.length; i++) {
      const found = firstDifference(a[i] as JsonValue, b[i] as JsonValue, `${path}[${i}]`)
      if (found) return found
    }
    return undefined
  }
  const isObject = (v: JsonValue) => !!v && typeof v === 'object' && !Array.isArray(v)
  if (isObject(a) && isObject(b)) {
    const x = a as Record<string, JsonValue>
    const y = b as Record<string, JsonValue>
    for (const key of new Set([...Object.keys(x), ...Object.keys(y)])) {
      const found = firstDifference(x[key] as JsonValue, y[key] as JsonValue, `${path}.${key}`)
      if (found) return found
    }
    return undefined
  }
  return a === b ? undefined : path || '.'
}

const valueAt = (value: JsonValue, path: string) =>
  path
    .split(/\.|\[(\d+)\]/)
    .filter(Boolean)
    .reduce<JsonValue | undefined>(
      (v, key) => (v && typeof v === 'object' ? (v as Record<string, JsonValue>)[key] : undefined),
      value
    )

/** Where `actual` departs from `expected`: "path：发送 X，录制 Y", or undefined when equal. */
export function mismatch(actual: JsonValue, expected: JsonValue): string | undefined {
  const path = firstDifference(actual, expected, '')
  if (!path) return undefined
  const show = (value: JsonValue) => JSON.stringify(valueAt(value, path)) ?? '无'
  return `${path}：发送 ${show(actual)}，录制 ${show(expected)}`
}

const RUN_PATH = /^\/api\/v1\/chat$/
const PRESENCE_PATH = /^\/api\/v1\/sessions\/[^/]+\/questions\/[^/]+\/presence$/

/** A request body as the recording keeps it: parsed JSON with credentials masked, else raw text. */
function recorded(text: string): JsonValue {
  try {
    return redactSecrets(JSON.parse(text)) as JsonValue
  } catch {
    return text
  }
}

/** A body with the values a replayed page instance cannot reproduce removed. */
function normalized(path: string, text: string): JsonValue {
  const value = recorded(text)
  if (!value || typeof value !== 'object' || Array.isArray(value)) return value
  if (RUN_PATH.test(path)) return canonicalRunInput(value as unknown as RunAgentInput)
  if (PRESENCE_PATH.test(path)) {
    const { client: _client, seq: _seq, ...rest } = value
    return rest
  }
  return value
}

/**
 * Where a request body sent to `path` departs from the recorded one; undefined
 * when they are the same request.
 */
export function bodyMismatch(path: string, sent: string, recordedBody: string) {
  return mismatch(normalized(path, sent), normalized(path, recordedBody))
}
