import type { Message, MessageBranchInfo } from '../types'
import type { ModelResolver } from '@/shared/lib/modelRef'
import {
  conversationLabels,
  isTightlyFollowedByTool,
  type ConversationLabel,
} from './conversationLabels'
import type { ChatVirtualRow } from './todoChapters'

/** Shared pure layout derivation for both live visible rows and share-export rows. */
export function computeVisibleRowLabels(
  rows: readonly ChatVirtualRow[],
  superseded: ReadonlySet<Message> | undefined,
  resolveModel: ModelResolver
): Array<ConversationLabel | undefined> {
  return conversationLabels(
    rows.map((row) => (row.kind === 'message' ? row.msg : row.labelSource)),
    superseded,
    resolveModel
  )
}

export function isVisibleRowFollowedByTool(
  rows: readonly ChatVirtualRow[],
  labels: readonly (ConversationLabel | undefined)[],
  idx: number,
  options: {
    hideTimestamp: boolean
    hideRetries: boolean
    hasDivider: boolean
    endsWithMarkdownImage: (msg: Message | undefined) => boolean
  }
): boolean {
  const cur = rows[idx]
  const next = rows[idx + 1]
  if (cur?.kind !== 'message' || next?.kind !== 'message') return false
  return isTightlyFollowedByTool(cur.msg, next.msg, labels[idx + 1], {
    hideTimestamp: options.hideTimestamp,
    hideRetries: options.hideRetries,
    hasDivider: options.hasDivider,
    endsWithImage: options.endsWithMarkdownImage(cur.msg),
  })
}

const isSkippedRunNotice = (row: ChatVirtualRow | undefined): boolean =>
  !row || (row.kind === 'message' && !!row.msg.hidden && !!row.msg.continuesRun)

const isAssistantVisibleRow = (row: ChatVirtualRow | undefined): boolean =>
  !!row && (row.kind === 'chapter' || (row.kind === 'message' && row.msg.role === 'assistant'))

export function isVisibleAssistantRunEnd(rows: readonly ChatVirtualRow[], idx: number): boolean {
  const row = rows[idx]
  if (!isAssistantVisibleRow(row)) return false
  let next = idx + 1
  while (next < rows.length && isSkippedRunNotice(rows[next])) next++
  return !isAssistantVisibleRow(rows[next])
}

/** True when nothing except trailing continuesRun hidden notices follows `idx`. */
export function isLatestVisibleRun(rows: readonly ChatVirtualRow[], idx: number): boolean {
  let next = idx + 1
  while (next < rows.length && isSkippedRunNotice(rows[next])) next++
  return next >= rows.length
}

export function visibleRowBranchInfo(
  rows: readonly ChatVirtualRow[],
  idx: number,
  branchesByTurn: ReadonlyMap<string, MessageBranchInfo>
): MessageBranchInfo | undefined {
  const row = rows[idx]
  if (!row) return undefined
  if (row.kind === 'message' && row.msg.role === 'user') return row.msg.branch
  if (!isVisibleAssistantRunEnd(rows, idx)) return undefined
  const keyId = row.kind === 'chapter' ? row.chapter.lastMessageId : row.msg.id
  return branchesByTurn.get(keyId)
}
