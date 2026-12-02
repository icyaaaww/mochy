import type {
  ActivityRun,
  NativeMessageNode,
  NativeMessagePart,
  NativeMessageRow,
  ResolvedAttachment,
} from '@/shared/types'
import {
  formatAttachmentUri,
  parseAttachmentUri,
  type AttachmentRef,
} from '@/shared/uri/resourceUri'
import type { FileStore } from './files'

// Trees, their branches and rows. A branch is its head row: its path is the parent
// chain from there, so a fork shares every row above where it forked.
export interface Branch {
  id: string
  tree: string
  title: string
  head: number
  createdAt: string
  updatedAt: string
  pinned: boolean
  deleted: boolean
  activeRun?: ActivityRun
  latestRun?: ActivityRun
  unreadRuns: ActivityRun[]
  markedUnread: boolean
  readUpTo: number
}

export interface Tree {
  id: string
  title: string
  rows: Map<number, NativeMessageRow>
  nextNo: number
  version: number
  branches: string[]
  createdAt: string
}

export interface ConversationsSnapshot {
  trees: Tree[]
  branches: Branch[]
}

const TITLE_RUNES = 15

// An attachment reference starts where no longer scheme name or path runs into it, and
// runs over what a node id or '/' can be (resourceuri.FindAttachments).
const ATTACHMENT_RUN = /(?<![A-Za-z0-9+./-])attachment:\/[A-Za-z0-9_/-]*/gi

/** The attachment references `text` names, each once, in the order they first appear. */
export const findAttachments = (text: string): AttachmentRef[] => {
  const seen = new Map<string, AttachmentRef>()
  for (const [run] of text.matchAll(ATTACHMENT_RUN)) {
    const ref = parseAttachmentUri(run)
    if (ref) seen.set(formatAttachmentUri(ref), ref)
  }
  return [...seen.values()]
}

/** The stored image (it has a key) `ref` names among `rows`, or undefined. */
export const imageOn = (rows: readonly NativeMessageRow[], ref: AttachmentRef) => {
  const canonical = formatAttachmentUri(ref)
  const part = rows
    .find((r) => r.node.id === ref.node)
    ?.node.parts?.find((p) => p.t === 'image' && p.ref === canonical)
  return part?.key ? part : undefined
}

/** The tree title the server derives from its first turn. */
export const titleOf = (text: string) => {
  const runes = [...text.trim()]
  if (runes.length === 0) return '新对话'
  return runes.length > TITLE_RUNES ? `${runes.slice(0, TITLE_RUNES).join('')}...` : text.trim()
}

export function createConversations(files: FileStore) {
  const trees = new Map<string, Tree>()
  const branches = new Map<string, Branch>()

  const newBranch = (id: string, tree: Tree, head: number, at: string): Branch => {
    const branch: Branch = {
      id,
      tree: tree.id,
      title: tree.title,
      head,
      createdAt: at,
      updatedAt: at,
      pinned: false,
      deleted: false,
      unreadRuns: [],
      markedUnread: false,
      readUpTo: 0,
    }
    branches.set(id, branch)
    tree.branches.push(id)
    return branch
  }

  const createTree = (branchId: string, title: string, at = new Date().toISOString()) => {
    const tree: Tree = {
      id: `tree_${branchId}`,
      title,
      rows: new Map(),
      nextNo: 1,
      version: 1,
      branches: [],
      createdAt: at,
    }
    trees.set(tree.id, tree)
    return newBranch(branchId, tree, 0, at)
  }

  // Every branch is made inside its tree, which is never removed.
  const treeOf = (branch: Branch) => trees.get(branch.tree) as Tree

  /** A new branch of `source`'s tree that continues from row `atNo` (0: from the root). */
  const fork = (source: Branch, atNo: number, id: string) =>
    newBranch(id, treeOf(source), atNo, new Date().toISOString())

  const append = (branch: Branch, node: NativeMessageNode, at = new Date().toISOString()) => {
    const tree = treeOf(branch)
    const row: NativeMessageRow = {
      no: tree.nextNo++,
      parent_no: branch.head,
      branch_id: branch.id,
      created_at: at,
      starts_branch: false,
      node,
    }
    tree.rows.set(row.no, row)
    branch.head = row.no
    branch.updatedAt = at
    return row
  }

  const pathOf = (tree: Tree, head: number): NativeMessageRow[] => {
    const out: NativeMessageRow[] = []
    for (let no = head; no > 0; ) {
      const row = tree.rows.get(no)
      if (!row) break
      out.push(row)
      no = row.parent_no
    }
    return out.reverse()
  }

  const path = (branch: Branch) => pathOf(treeOf(branch), branch.head)

  // An image part as a read shows it: signed now; one that cannot be signed keeps its
  // identity without a URL.
  const signed = (part: NativeMessagePart): NativeMessagePart => {
    if (part.t !== 'image' || !part.key) return part
    const { url: _stored, ...rest } = part
    const url = files.sign(part.key)
    return url ? { ...rest, url } : rest
  }

  const resolvedOf = (part: NativeMessagePart): ResolvedAttachment => {
    const url = files.sign(part.key ?? '')
    return {
      key: part.key ?? '',
      mime: part.mime ?? '',
      ...(url ? { url } : {}),
      ...(part.source_ref ? { source_ref: part.source_ref } : {}),
      origin_key: part.origin_key ?? '',
    }
  }

  // What the references an assistant row writes in its text show: images on the row's
  // own path (itself and its ancestors), never a sibling branch's (rowAttachments).
  const attachmentsOf = (tree: Tree, row: NativeMessageRow) => {
    if (row.node.role !== 'assistant') return undefined
    const text = (row.node.parts ?? [])
      .map((p) => (p.t === 'text' ? (p.text ?? '') : ''))
      .join('\n')
    const refs = findAttachments(text)
    if (!refs.length) return undefined
    const path = pathOf(tree, row.no)
    const out: Record<string, ResolvedAttachment> = {}
    for (const ref of refs) {
      const part = imageOn(path, ref)
      if (part) out[formatAttachmentUri(ref)] = resolvedOf(part)
    }
    return Object.keys(out).length ? out : undefined
  }

  // Rows as a read returns them: siblings across the tree, image URLs signed now.
  const present = (tree: Tree, rows: NativeMessageRow[]): NativeMessageRow[] => {
    const all = [...tree.rows.values()]
    const groups = new Map<string, NativeMessageRow[]>()
    for (const row of all) {
      const key = `${row.parent_no}:${row.node.role}`
      groups.set(key, [...(groups.get(key) ?? []), row])
    }
    return rows.map((row) => {
      const group = groups.get(`${row.parent_no}:${row.node.role}`) ?? [row]
      const resolved = attachmentsOf(tree, row)
      return {
        ...row,
        node: {
          ...row.node,
          parts: row.node.parts?.map(signed),
          view: { ...row.node.view, ...(resolved ? { resolved_attachments: resolved } : {}) },
        },
        ...(group.length > 1
          ? {
              starts_branch: true,
              siblings: {
                current: group.indexOf(row) + 1,
                total: group.length,
                options: group.map((r) => ({ no: r.no, branch_id: r.branch_id })),
              },
            }
          : {}),
      }
    })
  }

  return {
    trees,
    branches,
    snapshot: (): ConversationsSnapshot => ({
      trees: [...trees.values()],
      branches: [...branches.values()],
    }),
    restore(snapshot: ConversationsSnapshot) {
      for (const tree of snapshot.trees) trees.set(tree.id, tree)
      // A run in progress does not survive the reload: its branch reads as stopped.
      for (const branch of snapshot.branches)
        branches.set(branch.id, {
          ...branch,
          activeRun: undefined,
          latestRun: branch.activeRun
            ? { ...branch.activeRun, status: 'interrupted' }
            : branch.latestRun,
        })
    },
    createTree,
    fork,
    append,
    path,
    /** The rows a fork of `branch` at row `no` continues from: `no` and its ancestors. */
    pathTo: (branch: Branch, no: number) => pathOf(treeOf(branch), no),
    treeOf,
    branch: (id: string) => {
      const branch = branches.get(id)
      return branch && !branch.deleted ? branch : undefined
    },
    row: (branch: Branch, no: number) => treeOf(branch).rows.get(no),
    /** What each of `refs` shows on `branch`'s path; a reference that does not resolve is left out. */
    resolve(branch: Branch, refs: AttachmentRef[]) {
      const path = pathOf(treeOf(branch), branch.head)
      const out: Record<string, ResolvedAttachment> = {}
      for (const ref of refs) {
        const part = imageOn(path, ref)
        if (part) out[formatAttachmentUri(ref)] = resolvedOf(part)
      }
      return out
    },
    branchMessages: (branch: Branch) => ({
      branch_id: branch.id,
      tree_id: branch.tree,
      messages: present(treeOf(branch), path(branch)),
      context_start: null,
    }),
    treeMessages(tree: Tree) {
      const rows = present(
        tree,
        [...tree.rows.values()].sort((a, b) => a.no - b.no)
      )
      const byBranch = new Map<string, NativeMessageRow[]>()
      for (const row of rows)
        byBranch.set(row.branch_id, [...(byBranch.get(row.branch_id) ?? []), row])
      return {
        tree_id: tree.id,
        branches: [...byBranch].map(([branch_id, messages]) => ({ branch_id, messages })),
      }
    },
  }
}

export type Conversations = ReturnType<typeof createConversations>
