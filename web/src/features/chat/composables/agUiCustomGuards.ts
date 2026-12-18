import type { ContextStart, NativeContextNotice, NativeSkillChanges } from '@/features/chat/wire'
import type { ToolProgressMeta } from '@/features/chat/types'

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value)

const stringList = (value: unknown): string[] | undefined => {
  if (!Array.isArray(value)) return undefined
  const names = value.filter((item): item is string => typeof item === 'string' && item.length > 0)
  return names.length > 0 ? names : undefined
}

const parseSkillChanges = (value: unknown): NativeSkillChanges | undefined => {
  if (!isRecord(value)) return undefined
  const added = stringList(value.added)
  const updated = stringList(value.updated)
  const removed = stringList(value.removed)
  if (!added && !updated && !removed) return undefined
  return {
    ...(added ? { added } : {}),
    ...(updated ? { updated } : {}),
    ...(removed ? { removed } : {}),
  }
}

export const isToolProgressEvent = (
  value: unknown
): value is ToolProgressMeta & { tool_call_id: string } => {
  if (!isRecord(value) || typeof value.tool_call_id !== 'string') return false
  return ['done', 'total', 'bytes', 'total_bytes'].every((key) => Number.isFinite(value[key]))
}

// Live SSE compaction_started / ACTIVITY_SNAPSHOT (context_compaction) emit
// { message_id, message_uid?, summary? }.
export const parseContextCompaction = (value: unknown): ContextStart | undefined =>
  isRecord(value) &&
  typeof value.message_id === 'number' &&
  (value.message_uid === undefined || typeof value.message_uid === 'string') &&
  (value.summary === undefined || typeof value.summary === 'string')
    ? {
        no: value.message_id,
        ...(value.message_uid ? { uid: value.message_uid } : {}),
        ...(value.summary ? { summary: value.summary } : {}),
      }
    : undefined

export const parseContextNotice = (value: unknown): NativeContextNotice | undefined => {
  if (!isRecord(value)) return undefined
  const id = typeof value.id === 'string' && value.id.length > 0 ? value.id : undefined
  if (!id || value.kind !== 'skill_update' || typeof value.text !== 'string') return undefined
  const afterNo =
    typeof value.after_no === 'number' && Number.isFinite(value.after_no)
      ? value.after_no
      : undefined
  const createdAt =
    typeof value.created_at === 'string' && value.created_at.length > 0
      ? value.created_at
      : undefined
  const skills = parseSkillChanges(value.skills)
  return {
    id,
    kind: 'skill_update',
    ...(afterNo !== undefined ? { after_no: afterNo } : {}),
    ...(createdAt ? { created_at: createdAt } : {}),
    ...(skills ? { skills } : {}),
    text: value.text,
  }
}

export interface ParsedContextState {
  instructionsHash: string
  epochHasMemory: boolean
}

export const parseContextState = (value: unknown): ParsedContextState | undefined => {
  if (!isRecord(value)) return undefined
  const hash = value.instructions_hash
  if (typeof hash !== 'string' || hash.length === 0) return undefined
  return {
    instructionsHash: hash,
    epochHasMemory: value.epoch_has_memory === true,
  }
}
