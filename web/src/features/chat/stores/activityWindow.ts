import { branchToActivity, branchToConversation } from '@/features/chat/mappers/sessionMappers'
import type { Conversation } from '@/features/chat/types'
import type { BranchActivity, ConversationActivity, TreeActivity } from '@/features/chat/wire'

/** Updates an existing conversation row in place from a mapped branch entry. */
export const syncConversationFromBranch = (
  conversation: Conversation,
  mapped: Conversation,
  treeId: string,
  opts: { keepPin: boolean; streaming: boolean }
): void => {
  conversation.origin = mapped.origin
  conversation.group = mapped.group
  conversation.primary = mapped.primary
  conversation.treeId = treeId
  // A reply still streaming is not on the server yet: keep what this tab shows.
  if (mapped.avatars) conversation.avatars = mapped.avatars
  conversation.title = mapped.title
  if (!opts.keepPin) conversation.pinned = mapped.pinned
  conversation.updatedAt = Math.max(conversation.updatedAt, mapped.updatedAt)
  if (!opts.streaming) conversation.lastMessage = mapped.lastMessage
}

export interface TreeSortKey {
  pinned: boolean
  maxUpdatedAt: string
  treeId: string
}

export interface ActivityPageOptions {
  nextCursor?: string
  isHead?: boolean
}

export const ACTIVITY_PAGE_LIMIT = 50
export const ACTIVITY_STREAM_MAX_LIMIT = 200

const ZERO_TIME_KEY = '0000-00-00T00:00:00000000000'
const ISO_TS_RE =
  /^(\d{4})-(\d{2})-(\d{2})[T ](\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?(Z|([+-])(\d{2}):?(\d{2}))$/i

/**
 * Formats an RFC3339 / ISO timestamp into the fixed-width 28-char UTC nanosecond key
 * `YYYY-MM-DDTHH:MM:SSnnnnnnnnn`, matching backend `sessionTimeKey` ordering.
 */
export const sessionTimeKey = (updatedAt: string): string => {
  const match = ISO_TS_RE.exec(updatedAt.trim())
  if (match) {
    const [, year, month, day, hour, minute, second, frac, tz, tzSign, tzHour, tzMin] = match
    const nanos = (frac ?? '').slice(0, 9).padEnd(9, '0')
    if (tz === 'Z' || tz === 'z' || (tzHour === '00' && tzMin === '00')) {
      return `${year}-${month}-${day}T${hour}:${minute}:${second}${nanos}`
    }
    const baseMs = Date.UTC(
      Number(year),
      Number(month) - 1,
      Number(day),
      Number(hour),
      Number(minute),
      Number(second)
    )
    const offsetMin = Number(tzHour) * 60 + Number(tzMin)
    const utcMs = baseMs + (tzSign === '+' ? -offsetMin : offsetMin) * 60_000
    if (!Number.isFinite(utcMs)) return ZERO_TIME_KEY
    const iso = new Date(utcMs).toISOString()
    return iso.length === 24 ? `${iso.slice(0, 19)}${nanos}` : ZERO_TIME_KEY
  }
  const ms = Date.parse(updatedAt)
  if (!Number.isFinite(ms)) return ZERO_TIME_KEY
  const iso = new Date(ms).toISOString()
  return iso.length === 24 ? `${iso.slice(0, 19)}${iso.slice(20, 23)}000000` : ZERO_TIME_KEY
}

/**
 * Matches the backend tree sort key `(any_branch_pinned DESC, max_last_activity_at DESC, tree_id DESC)`.
 * Returns null for deleted or empty trees.
 */
export const treeSortKey = (treeId: string, tree: TreeActivity | undefined): TreeSortKey | null => {
  if (!tree || tree.deleted || tree.branches.length === 0) return null
  let pinned = false
  let maxUpdatedAt = ''
  for (const branch of tree.branches) {
    if (branch.pinned) pinned = true
    const key = sessionTimeKey(branch.updated_at)
    if (key > maxUpdatedAt) maxUpdatedAt = key
  }
  return {
    pinned,
    maxUpdatedAt: maxUpdatedAt || ZERO_TIME_KEY,
    treeId,
  }
}

export const branchSortKey = (treeId: string, branch: BranchActivity): TreeSortKey => ({
  pinned: branch.pinned,
  maxUpdatedAt: sessionTimeKey(branch.updated_at),
  treeId,
})

/**
 * Positive when `a` ranks higher (closer to the top of the list) than `b`,
 * negative when `a` ranks lower (older / further down), 0 when equal.
 */
export const compareTreeRank = (a: TreeSortKey, b: TreeSortKey): number => {
  if (a.pinned !== b.pinned) return a.pinned ? 1 : -1
  if (a.maxUpdatedAt !== b.maxUpdatedAt) return a.maxUpdatedAt > b.maxUpdatedAt ? 1 : -1
  if (a.treeId !== b.treeId) return a.treeId > b.treeId ? 1 : -1
  return 0
}

/** True when a tree with `key` lies inside the continuous top window `[top .. tail]`. */
export const isTreeInWindow = (key: TreeSortKey | null, tail: TreeSortKey | null): boolean => {
  if (!key) return false
  if (!tail) return true
  return compareTreeRank(key, tail) >= 0
}

/** True when an individual branch row lies inside the continuous top window `[top .. tail]`. */
export const isBranchInWindow = (
  treeId: string,
  branch: BranchActivity,
  tail: TreeSortKey | null
): boolean => isTreeInWindow(branchSortKey(treeId, branch), tail)

/**
 * Lowest-ranked (tail) sort key among the trees returned in `pageTrees`.
 * Uses each incoming page tree directly (falling back to `ledger` only when `unchanged: true`)
 * so live SSE frames bumping a tree in `ledger` cannot skew the page's authoritative boundary.
 */
export const computePageTail = (
  pageTrees: Record<string, TreeActivity>,
  ledger: Record<string, TreeActivity>
): TreeSortKey | null => {
  let tail: TreeSortKey | null = null
  for (const [treeId, incoming] of Object.entries(pageTrees)) {
    const source = incoming.unchanged ? ledger[treeId] : incoming
    const key = treeSortKey(treeId, source)
    if (!key) continue
    if (!tail || compareTreeRank(key, tail) < 0) tail = key
  }
  return tail
}

/**
 * True when a previously held tree with `key` falls inside the authoritative range of a page:
 * - head page (`isHead: true`): `[top .. pageTail]` (or everything when `pageTail === null`)
 * - continuation page (`isHead: false`): `(prevTail .. pageTail]` (or everything `< prevTail` when `pageTail === null`)
 */
export const isTreeInPageRange = (
  key: TreeSortKey | null,
  isHead: boolean,
  prevTail: TreeSortKey | null,
  pageTail: TreeSortKey | null
): boolean => {
  if (!key) return false
  if (isHead) {
    return pageTail === null || compareTreeRank(key, pageTail) >= 0
  }
  if (prevTail !== null && compareTreeRank(key, prevTail) >= 0) return false
  return pageTail === null || compareTreeRank(key, pageTail) >= 0
}

/** Builds `{ limit, known }` for POST /api/activity/stream from the current window. */
export const buildActivityStreamParams = (
  ledger: Record<string, TreeActivity>,
  windowTail: TreeSortKey | null
): { limit: number; known: Record<string, number> } => {
  const inWindow = rankedWindowTrees(ledger, windowTail)
  const limit = Math.min(ACTIVITY_STREAM_MAX_LIMIT, Math.max(ACTIVITY_PAGE_LIMIT, inWindow.length))
  const known: Record<string, number> = {}
  for (const entry of inWindow.slice(0, ACTIVITY_STREAM_MAX_LIMIT)) {
    known[entry.treeId] = entry.tree.version
  }
  return { limit, known }
}

const rankedWindowTrees = (
  ledger: Record<string, TreeActivity>,
  windowTail: TreeSortKey | null
): Array<{ treeId: string; tree: TreeActivity; key: TreeSortKey }> => {
  const inWindow: Array<{ treeId: string; tree: TreeActivity; key: TreeSortKey }> = []
  for (const [treeId, tree] of Object.entries(ledger)) {
    const key = treeSortKey(treeId, tree)
    if (!key || !isTreeInWindow(key, windowTail)) continue
    inWindow.push({ treeId, tree, key })
  }
  inWindow.sort((a, b) => compareTreeRank(b.key, a.key))
  return inWindow
}

/** Selects up to 200 top-window non-deleted trees and their tail key for local cache persistence. */
export const selectCacheableWindowTrees = (
  ledger: Record<string, TreeActivity>,
  windowTail: TreeSortKey | null
): { trees: Record<string, TreeActivity>; windowTail: TreeSortKey | null } => {
  const ranked = rankedWindowTrees(ledger, windowTail)
  const slice = ranked.slice(0, ACTIVITY_STREAM_MAX_LIMIT)
  const trees: Record<string, TreeActivity> = {}
  for (const entry of slice) trees[entry.treeId] = entry.tree
  const truncated = ranked.length > ACTIVITY_STREAM_MAX_LIMIT
  const cachedTail = windowTail !== null || truncated ? (slice.at(-1)?.key ?? windowTail) : null
  return { trees, windowTail: cachedTail }
}

export interface ReconciledPage {
  updatedTrees: Set<string>
  deletedTrees: string[]
  tombstonedTrees: Array<{ treeId: string; old: TreeActivity }>
  forgottenTrees: Array<{ treeId: string; old: TreeActivity }>
  nextCursor: string | undefined
  pageTail: TreeSortKey | null
}

/**
 * Merges an authoritative activity page into `ledger`, reporting updated, deleted,
 * tombstoned (full-snapshot absent), and forgotten (partial-range absent) trees.
 */
export const reconcileActivityPageLedger = (
  ledger: Record<string, TreeActivity>,
  pageTrees: Record<string, TreeActivity>,
  opts: ActivityPageOptions,
  prevTail: TreeSortKey | null,
  base: Map<string, number>
): ReconciledPage => {
  const isHead = opts.isHead ?? false
  const updatedTrees = new Set<string>()
  const deletedTrees: string[] = []
  for (const [treeId, incoming] of Object.entries(pageTrees)) {
    if (incoming.unchanged) continue
    if (incoming.version <= (ledger[treeId]?.version ?? -1)) continue
    ledger[treeId] = incoming
    updatedTrees.add(treeId)
    if (incoming.deleted) deletedTrees.push(treeId)
  }
  const nextCursor = opts.nextCursor || undefined
  const pageTail = nextCursor
    ? (computePageTail(pageTrees, ledger) ?? (isHead ? null : prevTail))
    : null
  const isFullSnapshot = isHead && !nextCursor
  const tombstonedTrees: Array<{ treeId: string; old: TreeActivity }> = []
  const forgottenTrees: Array<{ treeId: string; old: TreeActivity }> = []
  for (const [treeId, old] of Object.entries(ledger)) {
    if (pageTrees[treeId] || old.deleted || old.version !== base.get(treeId)) continue
    const key = treeSortKey(treeId, old)
    if (!isFullSnapshot && !isTreeInPageRange(key, isHead, prevTail, pageTail)) continue
    if (isFullSnapshot) tombstonedTrees.push({ treeId, old })
    else {
      delete ledger[treeId]
      forgottenTrees.push({ treeId, old })
    }
  }
  return { updatedTrees, deletedTrees, tombstonedTrees, forgottenTrees, nextCursor, pageTail }
}

/** Populates ledger, branch->tree index, and entry activities from cached top-window trees. */
export const hydrateLedgerFromCache = (
  trees: Record<string, TreeActivity>,
  ledger: Record<string, TreeActivity>,
  activities: Record<string, ConversationActivity>,
  recordBranchTree: (branchId: string, treeId: string | undefined) => void,
  settleEnded: (id: string, activity: ConversationActivity) => ConversationActivity
): void => {
  for (const [treeId, tree] of Object.entries(trees)) {
    if (tree.deleted || !Array.isArray(tree.branches)) continue
    ledger[treeId] = tree
    for (const branch of tree.branches) {
      recordBranchTree(branch.session_id, treeId)
      activities[branch.session_id] = settleEnded(
        branch.session_id,
        branchToActivity(branch, tree.version)
      )
    }
  }
}

/** True when a branch exists in `ledger` and ranks below `windowTail` (outside the window). */
export const isBranchOutsideWindow = (
  branchId: string,
  treeId: string | undefined,
  ledger: Record<string, TreeActivity>,
  windowTail: TreeSortKey | null
): boolean => {
  if (!treeId || windowTail === null) return false
  const tree = ledger[treeId]
  if (!tree || tree.deleted) return false
  const branch = tree.branches.find((b) => b.session_id === branchId)
  if (!branch) return !isTreeInWindow(treeSortKey(treeId, tree), windowTail)
  return !isBranchInWindow(treeId, branch, windowTail)
}

export interface ProjectTreeContext {
  conversations: { value: Conversation[] }
  activities: { value: Record<string, ConversationActivity> }
  windowTail: TreeSortKey | null
  deletedConversationIds: ReadonlySet<string>
  pendingPins: ReadonlySet<string>
  recordBranchTree: (branchId: string, treeId: string | undefined) => void
  settleEnded: (id: string, activity: ConversationActivity) => ConversationActivity
  keepsEntry: (id: string) => boolean
  isStreaming: (id: string) => boolean
  /** Rows the caller says are gone, dropped in the same write. */
  isGone?: (conversation: Conversation) => boolean
}

export interface ProjectedTree {
  treeId: string
  tree: TreeActivity
  updateExisting: boolean
}

/**
 * Projects non-deleted ledger trees' branches into `activities` and windowed
 * `conversations`, and drops the rows `isGone` names: one lookup index and
 * at most one write to it, however many trees a page holds.
 */
export const projectTreeBranches = (trees: ProjectedTree[], ctx: ProjectTreeContext): void => {
  const current = ctx.conversations.value
  const byId = new Map(current.map((c) => [c.id, c]))
  const added: Conversation[] = []
  const listed = new Set<string>()
  const visible = new Set<string>()
  for (const { treeId, tree, updateExisting } of trees) {
    for (const branch of tree.branches) {
      if (ctx.deletedConversationIds.has(branch.session_id)) continue
      listed.add(branch.session_id)
      ctx.recordBranchTree(branch.session_id, treeId)
      if (updateExisting || !ctx.activities.value[branch.session_id]) {
        ctx.activities.value[branch.session_id] = ctx.settleEnded(
          branch.session_id,
          branchToActivity(branch, tree.version)
        )
      }
      if (isBranchInWindow(treeId, branch, ctx.windowTail) || ctx.keepsEntry(branch.session_id)) {
        visible.add(branch.session_id)
        const mapped = branchToConversation(branch)
        const existing = byId.get(mapped.id)
        if (!existing) {
          added.push(mapped)
          byId.set(mapped.id, mapped)
        } else if (updateExisting) {
          syncConversationFromBranch(existing, mapped, treeId, {
            keepPin: ctx.pendingPins.has(mapped.id),
            streaming: ctx.isStreaming(mapped.id),
          })
        }
      }
    }
  }
  // Every tree has placed its rows first, so a row one tree no longer lists but another
  // of this page does stays, whichever comes first.
  const projected = new Set(trees.map((t) => t.treeId))
  const kept = current.filter((conversation) => {
    if (ctx.isGone?.(conversation)) return false
    if (!conversation.treeId || !projected.has(conversation.treeId)) return true
    if (!listed.has(conversation.id)) {
      const stale = ctx.activities.value[conversation.id]
      if (stale) ctx.activities.value[conversation.id] = { ...stale, running: false }
    }
    return visible.has(conversation.id) || ctx.keepsEntry(conversation.id)
  })
  if (added.length === 0 && kept.length === current.length) return
  ctx.conversations.value = [...kept, ...added]
}

/** Removes a deleted branch from its ledger tree so cached trees cannot resurrect it on reload. */
export const removeBranchFromLedger = (
  ledger: Record<string, TreeActivity>,
  branchId: string,
  treeId?: string
): void => {
  if (treeId) {
    const tree = ledger[treeId]
    if (!tree || tree.deleted) return
    const rest = tree.branches.filter((b) => b.session_id !== branchId)
    if (rest.length === 0) delete ledger[treeId]
    else if (rest.length !== tree.branches.length) ledger[treeId] = { ...tree, branches: rest }
    return
  }
  for (const [id, tree] of Object.entries(ledger)) {
    if (tree.deleted || !tree.branches.some((b) => b.session_id === branchId)) continue
    const rest = tree.branches.filter((b) => b.session_id !== branchId)
    if (rest.length === 0) delete ledger[id]
    else ledger[id] = { ...tree, branches: rest }
  }
}
