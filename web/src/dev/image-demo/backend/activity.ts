import { previewOf } from './nodes'
import { sseEvent, textStream, type TextSink } from './http'
import type { Branch, Conversations, Tree } from './conversations'

// The account's activity feed (GET /api/activity/list and the /api/activity/stream SSE):
// one snapshot on connect, then each changed tree whole, with a keepalive every 2 s.
const KEEPALIVE_MS = 2000

export function createActivity(convos: Conversations) {
  const sinks = new Set<TextSink>()

  const responders = (branch: Branch) => {
    const seen = new Map<string, { mode?: string; model?: string; agent_id?: string }>()
    for (const row of convos.path(branch)) {
      const origin = row.node.origin
      if (row.node.role !== 'assistant' || !origin?.model) continue
      const responder = {
        ...(origin.mode ? { mode: origin.mode } : {}),
        model: origin.model,
        ...(origin.agent ? { agent_id: origin.agent } : {}),
      }
      seen.set(JSON.stringify(responder), responder)
    }
    return [...seen.values()]
  }

  const item = (tree: Tree, branch: Branch, grouped: boolean) => {
    const last = [...convos.path(branch)].reverse().find((r) => r.node.role !== 'tool')
    return {
      branch_id: branch.id,
      tree_id: tree.id,
      title: branch.title,
      last_message: previewOf(last),
      pinned: branch.pinned,
      created_at: branch.createdAt,
      updated_at: branch.updatedAt,
      status: branch.activeRun ? 'active' : 'idle',
      responders: responders(branch),
      // A fork that has not grown a line of its own lists under its tree's first branch.
      ...(grouped
        ? { group: '0', ...(tree.branches[0] === branch.id ? { primary: true } : {}) }
        : {}),
      path_end: branch.head,
      marked_unread: branch.markedUnread,
      running: !!branch.activeRun,
      has_unread: branch.markedUnread || branch.unreadRuns.length > 0,
      read_up_to: branch.readUpTo,
      ...(branch.activeRun ? { active_run: branch.activeRun } : {}),
      ...(branch.latestRun ? { latest_run: branch.latestRun } : {}),
      unread_runs: branch.unreadRuns,
    }
  }

  const treeView = (tree: Tree) => {
    const listed = tree.branches.flatMap((id) => {
      const branch = convos.branch(id)
      return branch ? [branch] : []
    })
    if (listed.length === 0) return { deleted: true, version: tree.version, branches: [] }
    return {
      version: tree.version,
      branches: listed.map((b) => item(tree, b, listed.length > 1)),
    }
  }

  const snapshot = () => ({
    trees: Object.fromEntries(
      [...convos.trees.values()]
        .filter((tree) => tree.branches.some((id) => !convos.branches.get(id)?.deleted))
        .map((tree) => [tree.id, treeView(tree)])
    ),
  })

  return {
    snapshot,
    /** Publishes `tree` whole after any change to it. */
    touch(tree: Tree) {
      tree.version++
      const frame = sseEvent('trees', { trees: { [tree.id]: treeView(tree) } })
      for (const sink of sinks) sink.push(frame)
    },
    stream: () =>
      textStream((sink) => {
        sink.push(sseEvent('snapshot', snapshot()))
        sinks.add(sink)
        const timer = setInterval(() => sink.push(': keepalive\n\n'), KEEPALIVE_MS)
        return () => {
          clearInterval(timer)
          sinks.delete(sink)
        }
      }),
  }
}

export type Activity = ReturnType<typeof createActivity>
