import type { Conversation } from '@/features/chat'
import type { ConversationActivity } from '@/shared/types'
import { SHELL_CHROME } from '@/shared/theme/shell'
import { conversationTitle } from '@/features/chat/utils/conversationPreview'
import { runStatusState, type AgentState } from './agentState'

// The collapsed footprint: the shell chrome plus the avatar column (with its status slot).
export const collapsedConversationSidebarWidth = (compact: boolean) =>
  SHELL_CHROME + (compact ? 56 : 64)
// The other workspace lists collapse to their icon column alone.
export const collapsedWorkspaceSidebarWidth = SHELL_CHROME + 56

// Single source for row geometry: the row box renders this height and the virtual list uses it
// (plus the gap) as its stride. rem, so rows still scale with the root font size.
export const conversationRowHeightRem = (compact: boolean) => (compact ? 2.75 : 3.5)
export const conversationRowGapRem = 0.125
// The row time's size (meta: digits and a short date); the pinned-time measure
// must render in the same one.
export const conversationTimeClass = 'text-meta'

// A branch listed under its line's row: one line and a small avatar, so a
// shorter stride than either row density.
export const nestedConversationRowHeightRem = 2

/** One line of work: its row and the branches listed under it, newest first. */
export interface ConversationLine {
  key: string
  head: Conversation
  branches: Conversation[]
  // The line's newest activity, which orders it.
  updatedAt: number
}

// Entries in list order (newest first) into lines: the server names each entry's
// line within its tree and marks the line's row. An entry without a line is a
// line of its own, and so is a pinned one the server has not yet made a row (its
// pin is still saving); a line whose row is not listed is led by its newest
// entry. Lines keep the order of their first entry.
export const conversationLines = (entries: readonly Conversation[]): ConversationLine[] => {
  const lines = new Map<string, ConversationLine>()
  for (const entry of entries) {
    const alone = !entry.group || (entry.pinned && !entry.primary)
    const key = alone ? entry.id : `${entry.treeId}:${entry.group}`
    const line = lines.get(key)
    if (!line) {
      lines.set(key, { key, head: entry, branches: [], updatedAt: entry.updatedAt })
      continue
    }
    line.updatedAt = Math.max(line.updatedAt, entry.updatedAt)
    if (entry.primary && !line.head.primary) {
      line.branches.unshift(line.head)
      line.head = entry
    } else {
      line.branches.push(entry)
    }
  }
  return [...lines.values()]
}

// What a folded line still shows under its row: branches running, unread or open.
export const branchStaysVisible = (
  branch: Conversation,
  activity: ConversationActivity | undefined,
  activeId: string | null
) => branch.id === activeId || !!activity?.running || !!activity?.has_unread

// The avatar: running works; otherwise the newest unread run says how it ended, and once
// read the symbol rests. The open conversation's ending shows in its own timing row, and
// is read on arrival: a flash of ✓ here would only repeat it.
export const conversationAgentState = (
  activity: ConversationActivity | undefined,
  active: boolean
): AgentState => {
  if (activity?.running) return 'working'
  if (active) return 'rest'
  return runStatusState(activity?.unread_runs.at(-1)?.status)
}

// Who started a sub-agent conversation: the branch whose run started it, by its
// title when listed, else the spawning agent.
export const subagentStarter = (conversation: Conversation, entries: readonly Conversation[]) => {
  const origin = conversation.origin
  const parent = origin?.parent_session_id
  const listed = parent ? entries.find((c) => c.id === parent) : undefined
  return listed ? conversationTitle(listed) : (origin?.spawned_by_agent_name ?? '')
}

// The branch an Agent call ran its sub-agent on: the one it continued, or the
// entry whose origin names the call. Found through the branch itself, so a call
// that moved to the background before its branch existed still finds it. A
// provider's call ids are unique only within one reply, so the call is matched
// within the tree it was made in.
export const subagentBranchId = (
  call: { id: string; treeId?: string; continuedSessionId: string },
  entries: readonly Conversation[]
) =>
  call.continuedSessionId ||
  (call.id && call.treeId
    ? entries.find(
        (c) =>
          c.origin?.spawned_by_tool_call_id === call.id && c.origin.parent_tree_id === call.treeId
      )?.id
    : '') ||
  ''

export const formatTime = (timestamp: number) => {
  const date = new Date(timestamp)
  const now = new Date()
  const diff = now.getTime() - date.getTime()

  if (diff < 86400000 && now.getDate() === date.getDate()) {
    return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  }
  return date.toLocaleDateString([], { month: 'short', day: 'numeric' })
}
