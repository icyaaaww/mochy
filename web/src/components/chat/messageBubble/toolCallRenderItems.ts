import type { ToolCallState } from '@/features/chat/types'
import { isEditToolName, isReadToolName, isWriteToolName } from '../toolCall/toolCallFriendly'

export type ToolCallGroupKind = 'edit' | 'read' | 'write'

export interface SingleToolCallRenderItem {
  kind: 'single'
  id: string
  toolCall: ToolCallState
}

export interface GroupToolCallRenderItem {
  kind: ToolCallGroupKind
  id: string
  toolCalls: ToolCallState[]
  animateInitialFileList: boolean
}

export type ToolCallRenderItem = SingleToolCallRenderItem | GroupToolCallRenderItem

export type ToolCallRunInput = Pick<ToolCallState, 'id' | 'name' | 'status'>

function groupKindOf(toolCall: Pick<ToolCallState, 'name'>): ToolCallGroupKind | null {
  if (isEditToolName(toolCall.name)) return 'edit'
  if (isReadToolName(toolCall.name)) return 'read'
  if (isWriteToolName(toolCall.name)) return 'write'
  return null
}

const runId = (kind: ToolCallGroupKind, firstToolCallId: string) =>
  `${kind}-group-${firstToolCallId}`

/** Consecutive file tools of one kind, each run keyed by its kind and first call. */
function fileRuns<T extends Pick<ToolCallState, 'id' | 'name'>>(toolCalls: readonly T[]) {
  const runs: { kind: ToolCallGroupKind | null; first: T; calls: T[] }[] = []
  for (const toolCall of toolCalls) {
    const kind = groupKindOf(toolCall)
    const last = runs.at(-1)
    if (kind && last?.kind === kind) last.calls.push(toolCall)
    else runs.push({ kind, first: toolCall, calls: [toolCall] })
  }
  return runs
}

/**
 * A bubble's tool calls as it renders them: a run of file tools of one kind is one group
 * card, any other call its own card. A lone file tool keeps its run's key, so it stays
 * mounted when it grows into a group.
 */
export function groupToolCalls(toolCalls: readonly ToolCallState[]): ToolCallRenderItem[] {
  return fileRuns(toolCalls).map(({ kind, first, calls }): ToolCallRenderItem => {
    if (!kind) return { kind: 'single', id: first.id, toolCall: first }
    const id = runId(kind, first.id)
    return calls.length === 1
      ? { kind: 'single', id, toolCall: first }
      : { kind, id, toolCalls: calls, animateInitialFileList: false }
  })
}

/** The groups in `toolCalls` that were a single file tool in `previous`. */
export function singleToGroupRunIds(
  toolCalls: readonly ToolCallRunInput[],
  previous: readonly ToolCallRunInput[]
): Set<string> {
  const runIds = (calls: readonly ToolCallRunInput[], grouped: boolean) =>
    fileRuns(calls).flatMap(({ kind, first, calls: run }) => {
      const isGroup = run.length > 1
      return kind && isGroup === grouped ? [runId(kind, first.id)] : []
    })
  const singles = new Set(runIds(previous, false))
  return new Set(runIds(toolCalls, true).filter((id) => singles.has(id)))
}
