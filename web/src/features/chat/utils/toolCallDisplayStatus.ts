import type { ToolCallState } from '@/features/chat/types'

export function toolCallDisplayStatus(tool: ToolCallState): ToolCallState['status'] {
  return tool.awaitingResult && tool.status !== 'error' ? 'running' : tool.status
}

/** What a call's status indicators show: `waiting` while it is held on the user. */
export type ToolCallIndicatorStatus = ToolCallState['status'] | 'waiting'

// Indicators only: a call held on an open question is not working, whoever asked.
// Behaviour (cursors, output reveal) keeps reading toolCallDisplayStatus.
export function toolCallIndicatorStatus(tool: ToolCallState): ToolCallIndicatorStatus {
  return tool.meta?.askUser?.status === 'pending' ? 'waiting' : toolCallDisplayStatus(tool)
}
