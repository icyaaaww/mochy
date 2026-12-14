import { collapseConversationTools } from './collapseConversationTools'
import type { Message } from '@/features/chat/types'
import type {
  BranchActivity,
  NativeMessageRow,
  SessionMessagesResponse,
} from '@/features/chat/wire'
import { mapSessionMessages } from '@/features/chat/mappers/sessionMappers'
import { conversationDisplayMessages } from './conversationDisplayMessages'
import { liveNodeId, type ConversationMapNode } from './conversationMapLayout'

export interface ConversationTreeTarget {
  sessionId: string
  messages: Message[]
  anchor?: number
  branch: boolean
}
export interface ConversationTree {
  nodes: ConversationMapNode[]
  targets: Record<string, ConversationTreeTarget>
}

/** The run a branch's map state follows: the one writing it, else its last. */
export const liveRun = (branch: BranchActivity) =>
  branch.running ? branch.active_run : branch.latest_run

/**
 * Add a stable, display-only tail for runs that have started before a message is
 * persisted. A branch with no persisted message of its own yet (a retry, until its
 * first reply is saved) grows from its path's end.
 */
export function addLiveRunPlaceholders(
  tree: ConversationTree,
  branches: BranchActivity[],
  conversationId: string
): ConversationTree {
  const nodes = [...tree.nodes]
  const targets = { ...tree.targets }
  for (const branch of branches) {
    const run = liveRun(branch)
    if (!run) continue
    const live = { sessionId: branch.session_id, runId: run.run_id, status: run.status }
    const persistedId =
      run.status !== 'running' && run.final_message_id > 0
        ? Object.entries(tree.targets).find(
            ([, target]) =>
              target.sessionId === branch.session_id && target.anchor === run.final_message_id
          )?.[0]
        : undefined
    const persisted = persistedId ? nodes.findIndex((node) => node.id === persistedId) : -1
    if (persisted >= 0) {
      nodes[persisted] = { ...nodes[persisted]!, live }
      continue
    }
    const tail =
      Object.entries(tree.targets)
        .filter(([, target]) => target.sessionId === branch.session_id && !target.branch)
        .sort(([, a], [, b]) => (b.anchor ?? -1) - (a.anchor ?? -1))[0] ??
      (branch.path_end
        ? Object.entries(tree.targets).find(([, target]) => target.anchor === branch.path_end)
        : undefined)
    if (!tail) continue
    const [tailId, tailTarget] = tail
    const id = liveNodeId(live)
    const timestamp = nodes.find((node) => node.id === tailId)?.message.timestamp ?? 0
    nodes.push({
      id,
      parentId: tailId,
      summary: run.status === 'running' ? '生成中' : '没有新的回复',
      message: {
        id,
        conversationId,
        sessionId: branch.session_id,
        role: 'assistant',
        content: '',
        timestamp,
        status: run.status === 'running' ? 'streaming' : run.status === 'failed' ? 'error' : 'sent',
      },
      orderTimestamp: timestamp + 1,
      live,
    })
    // The branch's tail: opening it enters the run; a retry or fork continues the
    // persisted prefix without writing the placeholder.
    targets[id] = {
      sessionId: branch.session_id,
      get messages() {
        return tailTarget.messages
      },
      anchor: tailTarget.anchor,
      branch: false,
    }
  }
  return { nodes, targets }
}

/** Read a complete, flat snapshot once. Role-specific switcher options are not
 * a tree index: a user continuation and an assistant continuation can be siblings.
 */
export async function loadConversationTree(
  conversationId: string,
  sessionId: string,
  fetchTree: (id: string) => Promise<SessionMessagesResponse>,
  options: { mergeTools: boolean }
): Promise<ConversationTree> {
  return buildConversationTree(
    conversationId,
    sessionId,
    (await fetchTree(conversationId)).messages,
    options
  )
}

export function buildConversationTree(
  conversationId: string,
  sessionId: string,
  rows: NativeMessageRow[],
  options: { mergeTools: boolean }
): ConversationTree {
  const persisted = rows.filter((row) => row.no > 0)
  const rawById = new Map(persisted.map((row) => [row.no, row]))
  const parents = new Set(persisted.map((row) => row.parent_no))
  const pathTo = (no: number) => {
    const path: NativeMessageRow[] = []
    let row = rawById.get(no)
    while (row) {
      path.push(row)
      row = row.parent_no > 0 ? rawById.get(row.parent_no) : undefined
    }
    return path.reverse()
  }
  const leaves = persisted.filter((row) => !parents.has(row.no))
  // Prefer the current path for shared targets; rendering identities are stable.
  leaves.sort(
    (a, b) => Number(b.branch_id === sessionId) - Number(a.branch_id === sessionId) || a.no - b.no
  )
  const nodes = new Map<string, ConversationMapNode>()
  const targets: ConversationTree['targets'] = {}
  const anchors = new Map<string, number>()
  for (const leaf of leaves) {
    const raw = pathTo(leaf.no)
    const messages = mapSessionMessages(raw, conversationId)
    const visible = conversationDisplayMessages(messages, options.mergeTools)
    const messageIndices = new Map(messages.map((message, i) => [message.id, i]))
    const rawIndices = new Map(raw.map((row, i) => [row.no, i]))
    const toolIndices = new Map(
      raw.flatMap((row, i) =>
        (row.node.parts ?? []).flatMap((part) =>
          part.t === 'tool_call' && part.call ? [[part.call, i] as const] : []
        )
      )
    )
    // Resolve tool-result tails once instead of rescanning/searching the path per node.
    const resultEnds = raw.map((_, i) => i)
    for (let i = raw.length - 2; i >= 0; i--) {
      if (raw[i + 1]?.node.role === 'tool') resultEnds[i] = resultEnds[i + 1]!
    }
    visible.forEach((message, i) => {
      if (nodes.has(message.id)) return
      const next = visible[i + 1]
      const end = next ? messageIndices.get(next.id)! : messages.length
      const last = messages[end - 1]
      const rawIndex =
        last?.dbId !== undefined
          ? rawIndices.get(last.dbId)
          : toolIndices.get(last?.tool_calls?.[0]?.id ?? '')
      const rawEnd = resultEnds[rawIndex ?? -1] ?? -1
      const anchor = raw[rawEnd]?.no
      nodes.set(message.id, {
        id: message.id,
        parentId: visible[i - 1]?.id ?? null,
        summary:
          message.content ||
          message.errorText ||
          message.tool_calls?.map((t) => t.name).join(' · ') ||
          '消息',
        message,
      })
      if (anchor !== undefined) anchors.set(message.id, anchor)
      targets[message.id] = {
        sessionId: leaf.branch_id || sessionId,
        // Reconstruct only the selected history. Eager prefixes retain O(n²)
        // message references for a long conversation even before any click.
        get messages() {
          return anchor === undefined
            ? []
            : mapSessionMessages(pathTo(anchor), conversationId).slice(0, end)
        },
        anchor,
        branch: rawEnd < raw.length - 1,
      }
    })
  }
  return {
    nodes: collapseConversationTools(
      [...nodes.values()].sort((a, b) => (anchors.get(a.id) ?? 0) - (anchors.get(b.id) ?? 0))
    ),
    targets,
  }
}
