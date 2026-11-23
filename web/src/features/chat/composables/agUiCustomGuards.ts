import type { ContextStart } from '@/shared/types'
import type { ToolProgressMeta } from '@/features/chat/types'

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value)

export const isToolProgressEvent = (
  value: unknown
): value is ToolProgressMeta & { tool_call_id: string } => {
  if (!isRecord(value) || typeof value.tool_call_id !== 'string') return false
  return ['done', 'total', 'bytes', 'total_bytes'].every((key) => Number.isFinite(value[key]))
}

// Live SSE ACTIVITY_SNAPSHOT (context_compaction) emits { message_id, message_uid? }.
export const parseContextCompaction = (value: unknown): ContextStart | undefined =>
  isRecord(value) &&
  typeof value.message_id === 'number' &&
  (value.message_uid === undefined || typeof value.message_uid === 'string')
    ? { no: value.message_id, ...(value.message_uid ? { uid: value.message_uid } : {}) }
    : undefined

export const parseContextStateHash = (value: unknown): string | undefined => {
  if (!isRecord(value)) return undefined
  const hash = value.instructions_hash
  return typeof hash === 'string' && hash.length > 0 ? hash : undefined
}
