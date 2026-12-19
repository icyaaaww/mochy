import type { ToolCallState } from '../types'

export const TODO_WRITE_TOOL_NAMES = new Set([
  'update_plan',
  'todowrite',
  'todo_write',
  'todo-write',
  'todo.write',
])

export function normalizeToolName(name: string): string {
  return name.trim().replace(/\s+/g, '').toLowerCase()
}

export function isTodoWriteToolName(name: string): boolean {
  return TODO_WRITE_TOOL_NAMES.has(normalizeToolName(name))
}

function isPlainRecord(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === 'object' && !Array.isArray(value)
}

/**
 * A failed tool reaches the model as `{"error": msg}` (the backend's toolErrorHandler).
 * Accepts either a parsed object or a raw JSON string.
 */
export function extractToolResultError(result: unknown): string {
  let parsed = result
  if (typeof parsed === 'string') {
    const trimmed = parsed.trim()
    if (!trimmed.startsWith('{') || !trimmed.endsWith('}')) return ''
    try {
      parsed = JSON.parse(trimmed)
    } catch {
      return ''
    }
  }
  if (!isPlainRecord(parsed) || Object.keys(parsed).length !== 1) return ''
  const value = parsed.error
  return typeof value === 'string' ? value.trim() : ''
}

export function isToolCallFailed(tc: ToolCallState): boolean {
  return tc.status === 'error' || !!tc.error || extractToolResultError(tc.result).length > 0
}
