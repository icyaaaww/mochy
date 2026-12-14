import type { NativeMessageNode, NativeMessageView } from '@/features/chat/wire'
import { displayRecord } from './displayMetadata'

// A row from a server before view (behind this build mid-release, or rolled back) or
// from a recording of one has none: derive it as the client did before. Removal
// should follow an explicit recording-format migration or end-of-support decision
// once pre-view servers and pre-view recordings are no longer supported (alongside
// the "without a view" tests).
const UNNAMED_REPLY_RE = /^v0r\d+$/
const INBOX_CLIENT_ID_RE = /^inbox_([1-9]\d*)$/

const derivedView = (node: NativeMessageNode): NativeMessageView => {
  const view: NativeMessageView = {}
  if (node.role === 'assistant') {
    if (node.id && !UNNAMED_REPLY_RE.test(node.id)) view.uid = node.id
  } else if (node.role === 'user' || node.role === 'tool') {
    if (node.client_id) view.uid = node.client_id
  }
  if (node.role === 'user') {
    const reminder = displayRecord(node.display)?.system_reminder
    if (reminder === true || !!displayRecord(reminder)) view.notice = true
    const seq = INBOX_CLIENT_ID_RE.exec(node.client_id ?? '')?.[1]
    if (seq) view.inbox_seq = Number(seq)
  }
  return view
}

/** What a history row means: the server's view of it, derived the old way when absent. */
export const nodeView = (node: NativeMessageNode): NativeMessageView =>
  node.view ?? derivedView(node)
