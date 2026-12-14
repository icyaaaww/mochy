import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { profile2 } from '@/features/chat/__tests__/profile2'
import { createPinia, setActivePinia } from 'pinia'
import { watch } from 'vue'
import { useChat } from '@/features/chat/composables/useChat'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { useDraftStore } from '@/features/chat/stores/draftStore'
import { ApiClientError } from '@/shared/api/errors'
import { DEMO_CONVERSATION_ID } from '@/shared/utils/conversationId'
import type { ImageAttachment } from '@/features/chat/types'
import type { BranchActivity, TurnInput } from '@/features/chat/wire'
import type { StreamChatCallbacks } from '@/features/chat/api/chatApi'
import { fetchSessionMessages } from '@/features/chat/api/chatApi'
import { nativeRow } from '@/features/chat/__tests__/nativeRowFixture'

// Requirements under test (a new conversation is a draft until the server's 202):
// - its first message shows in the draft; at the 202 the draft becomes that branch's
//   entry, once, with its stream and run on the real id, its working bar carried on
// - a stop before the 202 cancels a sent message by its key and shows the outcome in
//   the draft; a 202 that still comes is adopted, its run showing stopped
// - a rejected first message leaves the draft, with a row, that a retry resends in full
// - from the send to its run's end it counts as streaming (an update waits), with no idle
//   moment at the 202
// A branch run (an edit, a retry, a send from a node or the demo) is a fork until its 202:
// a layer over its source, which stays the open entry, see the describe below.

interface Sent {
  request: TurnInput
  callbacks: StreamChatCallbacks
  settle: () => void
}
const sent: Sent[] = []
const must = <T>(value: T | null | undefined): T => {
  if (value == null) throw new Error('expected a value')
  return value
}
const cancelRunAdmission = vi.hoisted(() => vi.fn(async () => {}))
const cancelRun = vi.hoisted(() => vi.fn(async () => {}))
const fetchBranchLeaf = vi.hoisted(() => vi.fn(async (id: string) => id))
vi.mock('@/features/chat/api/chatApi', () => ({
  streamChatMessage: vi.fn(
    (request: TurnInput, callbacks: StreamChatCallbacks, signal?: AbortSignal) =>
      new Promise<void>((resolve, reject) => {
        signal?.addEventListener(
          'abort',
          () => reject(new ApiClientError({ kind: 'abort', message: 'aborted', retryable: false })),
          { once: true }
        )
        sent.push({ request, callbacks, settle: resolve })
      })
  ),
  streamSessionEvents: vi.fn(async () => {}),
  fetchSessionMessages: vi.fn(async () => ({ messages: [] })),
  fetchBranchLeaf,
  fetchPendingQuestions: vi.fn(async () => []),
  fetchSessionInbox: vi.fn(async () => ({ items: [] })),
  deleteSession: vi.fn(async () => {}),
  cancelRun,
  cancelRunAdmission,
}))
vi.mock('@/features/chat/api/activityApi', () => ({
  fetchActivityPage: vi.fn(async () => ({ activities: {} })),
  fetchActivityTree: vi.fn(async () => ({})),
  setConversationRead: vi.fn(async () => {}),
}))

const accept = (index: number, branch: string, tree = 'tree_new') =>
  must(sent[index]).callbacks.onAccepted?.({ tree, branch, queued: false })
// The send's request failed before any 202.
const reject = (index: number) => {
  must(sent[index]).callbacks.onError?.('rejected')
  must(sent[index]).settle()
}

const setup = () => {
  const chat = useChat()
  const drafts = useDraftStore()
  const { key } = drafts.ensureEmptyDraft()
  drafts.open(key)
  return { chat, drafts, store: useChatStore(), key }
}

describe('a new conversation’s first message', () => {
  beforeEach(() => {
    sent.length = 0
    setActivePinia(createPinia())
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })
  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
    sessionStorage.clear()
  })

  it('shows in the draft until the 202, then the draft is the branch: one entry, its stream on the real id', async () => {
    const { chat, drafts, store, key } = setup()
    const sending = chat.sendMessage({ text: 'replace id' })
    // Before the 202 nothing is an entry: the bubble is the draft's and nothing streams.
    expect(chat.activeConversationId.value).toBeNull()
    expect(drafts.get(key)?.messages.map((m) => m.content)).toEqual(['replace id'])
    expect(drafts.get(key)?.pending).toBeDefined()
    expect(chat.conversations.value.some((c) => c.id === key)).toBe(false)
    expect(chat.messages.value[key]).toBeUndefined()
    expect(store.streamingIds).toEqual([])

    accept(0, 'session_1', 'tree_1')
    expect(chat.activeConversationId.value).toBe('session_1')
    expect(drafts.get(key)).toBeUndefined()
    expect(drafts.adopted[key]).toBe('session_1')
    expect(drafts.rows).toEqual([])
    expect(chat.conversations.value.filter((c) => c.id === 'session_1')).toMatchObject([
      { treeId: 'tree_1', sessionId: 'session_1', title: 'New Chat' },
    ])
    expect(chat.messages.value.session_1?.map((m) => m.content)).toEqual(['replace id'])
    expect(store.isConversationStreaming('session_1')).toBe(true)

    // The run's events land on the branch, even with another conversation open.
    const { callbacks } = must(sent[0])
    profile2(callbacks)({ type: 'RUN_STARTED', threadId: 'tree_1', runId: 'run_1' })
    profile2(callbacks)({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'a', delta: 'first' })
    await chat.selectConversation('capability-demo')
    profile2(callbacks)({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'a', delta: ' second' })
    expect(chat.messages.value.session_1?.at(-1)?.content).toBe('first second')
    profile2(callbacks)({ type: 'RUN_FINISHED', threadId: 'tree_1', runId: 'run_1' })
    callbacks.onDone?.()
    must(sent[0]).settle()
    await sending
    expect(chat.conversations.value.find((c) => c.id === 'session_1')?.title).toBe('replace id')
  })

  it('carries its working bar on as the branch’s run: one object, its start and retries kept', async () => {
    const { chat, drafts, store, key } = setup()
    const sending = chat.sendMessage({ text: 'first' })
    const bar = must(drafts.get(key)?.timing)
    must(sent[0]).callbacks.onRetry?.()
    expect(bar.reconnecting).toBe(true)
    accept(0, 'session_1')
    expect(store.runTiming('session_1')).toBe(bar)
    expect(bar.reconnecting).toBe(true)
    const { callbacks } = must(sent[0])
    profile2(callbacks)({ type: 'RUN_STARTED', threadId: 'tree_new', runId: 'run_1' })
    expect(bar.reconnecting).toBeUndefined()
    callbacks.onRetry?.()
    expect(store.runTiming('session_1')?.reconnecting).toBe(true)
    must(sent[0]).settle()
    await sending
  })

  it('counts as streaming from the send to its run’s end, with no idle moment at the 202', async () => {
    const { chat, store } = setup()
    const seen: boolean[] = []
    watch(
      () => store.isStreaming,
      (on) => seen.push(on),
      { flush: 'sync' }
    )
    const sending = chat.sendMessage({ text: 'first' })
    expect(store.isStreaming).toBe(true)
    accept(0, 'session_1')
    expect(store.isStreaming).toBe(true)
    const { callbacks } = must(sent[0])
    profile2(callbacks)({ type: 'RUN_STARTED', threadId: 'tree_new', runId: 'run_1' })
    profile2(callbacks)({ type: 'RUN_FINISHED', threadId: 'tree_new', runId: 'run_1' })
    callbacks.onDone?.()
    must(sent[0]).settle()
    await sending
    expect(seen).toEqual([true, false])
  })

  it('keeps what is typed meanwhile, which moves to the branch', async () => {
    const { chat, store, key } = setup()
    const sending = chat.sendMessage({ text: 'first' })
    store.setDraft(key, 'and then')
    accept(0, 'session_1')
    expect(store.drafts).toEqual({ session_1: 'and then' })
    must(sent[0]).settle()
    await sending
  })

  it('a draft left before its 202 becomes its branch without taking the screen back', async () => {
    const { chat, drafts, key } = setup()
    chat.conversations.value.push({ id: 'other', title: 'o', updatedAt: 0, unreadCount: 0 })
    const sending = chat.sendMessage({ text: 'first' })
    drafts.close()
    await chat.selectConversation('other')
    accept(0, 'session_1')
    expect(chat.activeConversationId.value).toBe('other')
    expect(drafts.adopted[key]).toBe('session_1')
    expect(chat.conversations.value.some((c) => c.id === 'session_1')).toBe(true)
    must(sent[0]).settle()
    await sending
  })

  it('stopped once sent, cancels it by its key and keeps the message in the draft', async () => {
    const { chat, drafts, key } = setup()
    const sending = chat.sendMessage({ text: 'stop me' })
    const runId = must(sent[0]).request.runId
    chat.stopStreaming()
    expect(drafts.get(key)?.timing?.stopping).toBe(true)
    await sending
    expect(cancelRunAdmission).toHaveBeenCalledWith(runId, expect.any(Function))
    const draft = must(drafts.get(key))
    expect(draft.pending).toBeUndefined()
    expect(draft.messages).toMatchObject([{ content: 'stop me', status: 'sent' }])
    expect(draft.timing?.finishedAt).toBeDefined()
    expect(drafts.rows.map((row) => row.id)).toEqual([key])
  })

  it('stopped once sent, shows a stop the server has not confirmed', async () => {
    cancelRunAdmission.mockRejectedValueOnce(new Error('offline'))
    const { chat, drafts, key } = setup()
    const sending = chat.sendMessage({ text: 'stop me' })
    chat.stopStreaming()
    await sending
    expect(drafts.get(key)?.messages.at(-1)).toMatchObject({ role: 'assistant', status: 'error' })
    expect(drafts.get(key)?.messages.at(-1)?.errorText).toContain('停止尚未确认')
  })

  it('a 202 that comes after the stop is still adopted, its run showing stopped', async () => {
    const { chat, drafts, store, key } = setup()
    const sending = chat.sendMessage({ text: 'stop me' })
    chat.stopStreaming()
    accept(0, 'session_1')
    expect(drafts.adopted[key]).toBe('session_1')
    expect(store.runTiming('session_1')?.stopping).toBe(true)
    await sending
    expect(store.isConversationStreaming('session_1')).toBe(false)
    expect(chat.messages.value.session_1?.map((m) => m.content)).toEqual(['stop me'])
  })

  it('rejected, stays a draft with a row; a retry resends it in full', async () => {
    const { chat, drafts, key } = setup()
    const sending = chat.sendMessage({ text: '本地问题' })
    must(sent[0]).callbacks.onError?.('Load failed')
    must(sent[0]).settle()
    await sending
    const failed = drafts.get(key)?.messages.find((m) => m.status === 'error')
    expect(failed?.errorText).toContain('Load failed')
    expect(drafts.get(key)?.pending).toBeUndefined()
    expect(drafts.rows.map((row) => row.id)).toEqual([key])

    const retry = chat.regenerateMessage(key, must(failed).id, {
      kind: 'temporary',
      chat: false,
      model: 'gpt-x',
    })
    expect(sent).toHaveLength(2)
    expect(must(sent[1]).request.regenerate).toBeFalsy()
    expect(must(sent[1]).request.sessionId).toBeUndefined()
    expect(JSON.stringify(must(sent[1]).request.messages[0]?.content)).toContain('本地问题')
    // The resend starts the exchange over.
    expect(drafts.get(key)?.messages.map((m) => m.content)).toEqual(['本地问题'])
    must(sent[1]).settle()
    await retry
  })
})

// A branch run before its 202 goes from the view over the entry it came from, which stays
// the open entry, at its address and with its composer.
// - no row and no address of its own before the 202; at the 202, shown, the branch is the
//   open entry, named and faced as its source (the feed's row, if first, keeps its name);
//   a send meanwhile has no branch to queue on and goes back to the source's composer
// - left, it stops being shown: settled it is gone, in flight it runs on and becomes its
//   branch unseen; the source then shows itself as it was, its history not read again
// - ended without a 202, its user turn goes back to the source's composer when it goes,
//   whichever comes first: left while shown, or failing unseen; once, and not for a retry
// - a branch switch on its path opens the sibling as from the source; one resolving to the
//   source shows the source itself; one resolving after a fork opened leaves the fork shown
// - stopped or rejected once sent, it stays shown with its outcome; a retry or an edit of
//   its own exchange resends it from the same point, one on its path forks the same branch
//   there
// - failing unseen, it goes, what its user turn said back in the source's composer
// - it goes with its source when that is deleted, here or by the feed
// - from the demo it starts a new tree; a retry or an edit of a demo message inside it cuts
//   its path
// - a stop names what is shown: under a fork, the fork's send
describe('a branch run before its 202', () => {
  beforeEach(() => {
    sent.length = 0
    setActivePinia(createPinia())
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })
  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
    sessionStorage.clear()
  })

  const avatars = [{ type: 'model' as const, id: 'model-a' }]
  const turn = { conversationId: 'source', timestamp: 1 }
  // An entry with a stored exchange, open, and another entry to leave it for.
  const openSource = async () => {
    const chat = useChat()
    const store = useChatStore()
    chat.conversations.value.push(
      {
        id: 'source',
        treeId: 'tree_s',
        sessionId: 'source',
        title: 'Source',
        updatedAt: 0,
        unreadCount: 0,
        avatars,
      },
      { id: 'other', title: 'Other', updatedAt: 0, unreadCount: 0 }
    )
    chat.messages.value.source = [
      { ...turn, id: 'q', dbId: 1, role: 'user', content: 'asked' },
      { ...turn, id: 'a', dbId: 2, parentDbId: 1, role: 'assistant', content: 'answered' },
    ]
    // What the server holds for the source, should anything read it again.
    vi.mocked(fetchSessionMessages).mockImplementation(async (session) => ({
      messages:
        session === 'source'
          ? [
              nativeRow({ no: 1, role: 'user', text: 'asked', client_id: 'q' }),
              nativeRow({ no: 2, parent_no: 1, role: 'assistant', text: 'answered', id: 'a' }),
            ]
          : [],
    }))
    await chat.selectConversation('source')
    return { chat, store, drafts: useDraftStore() }
  }
  // An edit of the source's question forks it from the root.
  const editSource = async (attachments?: ImageAttachment[]) => {
    const opened = await openSource()
    const listed = opened.chat.conversations.value.map((c) => c.id)
    const editing = opened.chat.editMessage(
      'source',
      'q',
      'asked again',
      { kind: 'temporary', chat: false, model: 'gpt-x' },
      attachments
    )
    return { ...opened, editing, listed }
  }
  const shown = (chat: ReturnType<typeof useChat>) =>
    chat.displayMessages('source')?.map((m) => m.content)
  // The feed's word on the source's tree: these branches of it.
  const feed = (...branches: Partial<BranchActivity>[]) => ({
    tree_s: {
      version: 2,
      branches: branches.map((branch) => ({
        session_id: 'source',
        tree_id: 'tree_s',
        title: 'Source',
        last_message: '',
        pinned: false,
        updated_at: new Date(1).toISOString(),
        running: false,
        has_unread: false,
        unread_runs: [],
        ...branch,
      })),
    },
  })

  it('shows over its source with no row; at its 202 it is the open branch', async () => {
    const { chat, store, drafts, editing, listed } = await editSource()
    expect(chat.activeConversationId.value).toBe('source')
    expect(shown(chat)).toEqual(['asked again'])
    // The source's own messages stay as they are, and nothing is listed for the fork.
    expect(chat.messages.value.source?.map((m) => m.content)).toEqual(['asked', 'answered'])
    expect(chat.conversations.value.map((c) => c.id)).toEqual(listed)
    expect(drafts.rows).toEqual([])
    expect(chat.isConversationRunning('source')).toBe(true)
    expect(must(sent[0]).request).toMatchObject({
      threadId: 'tree_s',
      sessionId: 'source',
      branchFromRoot: true,
    })

    accept(0, 'branch_1', 'tree_s')
    expect(chat.activeConversationId.value).toBe('branch_1')
    expect(store.viewOf('source')).toBeUndefined()
    expect(chat.conversations.value.find((c) => c.id === 'branch_1')).toMatchObject({
      title: 'Source',
      avatars,
    })
    expect(chat.messages.value.branch_1?.map((m) => m.content)).toEqual(['asked again'])
    expect(store.isConversationStreaming('branch_1')).toBe(true)
    must(sent[0]).settle()
    await editing
  })

  it('at a 202 the feed beat, is the feed’s one row: its name, the source’s faces', async () => {
    const { chat, store, editing } = await editSource()
    store.applyActivities(feed({}, { session_id: 'branch_1', title: 'Named by the server' }))
    accept(0, 'branch_1', 'tree_s')
    expect(chat.activeConversationId.value).toBe('branch_1')
    expect(chat.conversations.value.filter((c) => c.id === 'branch_1')).toMatchObject([
      { title: 'Named by the server', avatars },
    ])
    must(sent[0]).settle()
    await editing
  })

  it('a send while it still awaits its 202 goes back to the source’s composer', async () => {
    const { chat, store, editing } = await editSource()
    await chat.sendMessage({ text: 'meanwhile' })
    expect(sent).toHaveLength(1)
    expect(store.composerRestores.source?.map((r) => r.text)).toEqual(['meanwhile'])
    expect(shown(chat)).toEqual(['asked again'])
    must(sent[0]).settle()
    await editing
  })

  it('left in flight, runs on unseen and becomes its branch without moving the view', async () => {
    const { chat, store, editing } = await editSource()
    await chat.selectConversation('other')
    expect(store.viewOf('source')).toBeUndefined()
    accept(0, 'branch_1', 'tree_s')
    expect(chat.activeConversationId.value).toBe('other')
    expect(chat.conversations.value.some((c) => c.id === 'branch_1')).toBe(true)
    must(sent[0]).settle()
    await editing
    // Back at its source, the source shows itself.
    await chat.selectConversation('source')
    expect(shown(chat)).toEqual(['asked', 'answered'])
  })

  it('back at its source after its 202, the source shows as it was, not read again', async () => {
    const { chat, editing } = await editSource()
    const reads = () =>
      vi.mocked(fetchSessionMessages).mock.calls.filter(([session]) => session === 'source')
    const before = reads().length
    accept(0, 'branch_1', 'tree_s')
    must(sent[0]).settle()
    await editing
    await chat.selectConversation('source')
    expect(shown(chat)).toEqual(['asked', 'answered'])
    expect(reads()).toHaveLength(before)
  })

  it('rejected while shown, then left: gone, its user turn back in the source’s composer', async () => {
    const image = { mimeType: 'image/png', data: 'AA==' }
    const { chat, store, editing } = await editSource([image])
    reject(0)
    await editing
    expect(shown(chat)?.at(0)).toBe('asked again')
    expect(store.composerRestores.source).toBeUndefined()
    await chat.selectConversation('other')
    expect(store.composerRestores.source).toEqual([{ text: 'asked again', attachments: [image] }])
    await chat.selectConversation('source')
    expect(store.viewOf('source')).toBeUndefined()
    expect(shown(chat)).toEqual(['asked', 'answered'])
    expect(store.composerRestores.source).toHaveLength(1)
  })

  it('stopped once sent, then its source opened again: its user turn back in the composer', async () => {
    const { chat, store, editing } = await editSource()
    chat.stopStreaming()
    await editing
    await chat.selectConversation('source')
    expect(store.composerRestores.source?.map((r) => r.text)).toEqual(['asked again'])
  })

  it('a failed retry, left while shown, gives nothing back: it has no user turn', async () => {
    const { chat, store } = await openSource()
    const retry = chat.regenerateMessage('source', 'a', {
      kind: 'temporary',
      chat: false,
      model: 'gpt-x',
    })
    reject(0)
    await retry
    await chat.selectConversation('other')
    expect(store.composerRestores.source).toBeUndefined()
  })

  it('a branch switch on its path opens the sibling; one resolving to the source shows it', async () => {
    const { chat, store, editing } = await editSource()
    await chat.switchMessageBranch('source', 'sibling')
    expect(chat.activeConversationId.value).toBe('sibling')
    expect(store.viewOf('source')).toBeUndefined()
    must(sent[0]).settle()
    await editing

    await chat.selectConversation('source')
    const again = chat.editMessage('source', 'q', 'once more', {
      kind: 'temporary',
      chat: false,
      model: 'gpt-x',
    })
    expect(shown(chat)).toEqual(['once more'])
    fetchBranchLeaf.mockResolvedValueOnce('source')
    await chat.switchMessageBranch('source', 'sibling')
    expect(chat.activeConversationId.value).toBe('source')
    expect(shown(chat)).toEqual(['asked', 'answered'])
    must(sent[1]).settle()
    await again
  })

  it('a branch switch still resolving when a fork opens leaves the fork shown', async () => {
    const { chat } = await openSource()
    let resolveLeaf: (id: string) => void = () => {}
    fetchBranchLeaf.mockImplementationOnce(() => new Promise((resolve) => (resolveLeaf = resolve)))
    const switching = chat.switchMessageBranch('source', 'sibling')
    const editing = chat.editMessage('source', 'q', 'asked again', {
      kind: 'temporary',
      chat: false,
      model: 'gpt-x',
    })
    resolveLeaf('sibling')
    await switching
    expect(chat.activeConversationId.value).toBe('source')
    expect(shown(chat)).toEqual(['asked again'])
    accept(0, 'branch_1', 'tree_s')
    expect(chat.activeConversationId.value).toBe('branch_1')
    must(sent[0]).settle()
    await editing
  })

  it('stopped once sent, stays shown with the stop; a resend branches at the same point', async () => {
    const { chat, store, editing } = await editSource()
    const runId = must(sent[0]).request.runId
    chat.stopStreaming()
    expect(cancelRunAdmission).toHaveBeenCalledWith(runId, expect.any(Function))
    await editing
    expect(store.viewOf('source')?.pending).toBeUndefined()
    expect(shown(chat)).toEqual(['asked again'])
    const resend = chat.sendMessage({ text: 'asked again' })
    expect(must(sent[1]).request).toMatchObject({ sessionId: 'source', branchFromRoot: true })
    must(sent[1]).settle()
    await resend
  })

  it('rejected, shows its error; a retry of its own exchange resends it in full', async () => {
    const { chat, editing } = await editSource()
    reject(0)
    await editing
    const failed = must(chat.displayMessages('source')?.find((m) => m.status === 'error'))
    const retry = chat.regenerateMessage('source', failed.id, {
      kind: 'temporary',
      chat: false,
      model: 'gpt-x',
    })
    expect(must(sent[1]).request).toMatchObject({ sessionId: 'source', branchFromRoot: true })
    expect(must(sent[1]).request.regenerate).toBeFalsy()
    expect(JSON.stringify(must(sent[1]).request.messages)).toContain('asked again')
    expect(shown(chat)).toEqual(['asked again'])
    must(sent[1]).settle()
    await retry
  })

  it('rejected, an edit of its own turn resends it in full from the same point', async () => {
    const { chat, editing } = await editSource()
    reject(0)
    await editing
    const own = must(chat.displayMessages('source')?.find((m) => m.role === 'user'))
    const edit = chat.editMessage('source', own.id, 'asked a third time', {
      kind: 'temporary',
      chat: false,
      model: 'gpt-x',
    })
    expect(must(sent[1]).request).toMatchObject({
      threadId: 'tree_s',
      sessionId: 'source',
      branchFromRoot: true,
    })
    expect(JSON.stringify(must(sent[1]).request.messages)).toContain('asked a third time')
    expect(shown(chat)).toEqual(['asked a third time'])
    must(sent[1]).settle()
    await edit
  })

  // A send from a node of the map goes from the node's branch; a fork of it that failed
  // goes on from that branch.
  const failedNodeSend = async () => {
    const opened = await openSource()
    opened.chat.selectMapTarget('source', {
      sessionId: 'session_old',
      messages: opened.chat.messages.value.source?.slice(0, 2) ?? [],
      anchor: 2,
      branch: true,
    })
    const sending = opened.chat.sendMessage({ text: 'from the node' })
    expect(must(sent[0]).request).toMatchObject({
      sessionId: 'session_old',
      branchParentMessageId: 2,
    })
    reject(0)
    await sending
    return opened
  }

  it('a retry of a message on its path forks the same branch at that message', async () => {
    const { chat } = await failedNodeSend()
    const retry = chat.regenerateMessage('source', 'a', {
      kind: 'temporary',
      chat: false,
      model: 'gpt-x',
    })
    expect(must(sent[1]).request).toMatchObject({
      sessionId: 'session_old',
      branchParentMessageId: 1,
      regenerate: true,
    })
    expect(shown(chat)).toEqual(['asked', ''])
    must(sent[1]).settle()
    await retry
  })

  it('an edit of a message on its path forks the same branch where that message hangs', async () => {
    const { chat } = await failedNodeSend()
    const edit = chat.editMessage('source', 'q', 'asked from the root', {
      kind: 'temporary',
      chat: false,
      model: 'gpt-x',
    })
    expect(must(sent[1]).request).toMatchObject({
      threadId: 'tree_s',
      sessionId: 'session_old',
      branchFromRoot: true,
    })
    expect(shown(chat)).toEqual(['asked from the root'])
    expect(chat.messages.value.source?.map((m) => m.content)).toEqual(['asked', 'answered'])
    must(sent[1]).settle()
    await edit
  })

  it('failing unseen, it goes and gives its user turn back to its source’s composer', async () => {
    const image = { mimeType: 'image/png', data: 'AA==' }
    const { chat, store, editing } = await editSource([image])
    await chat.selectConversation('other')
    reject(0)
    await editing
    expect(store.composerRestores.source).toEqual([{ text: 'asked again', attachments: [image] }])

    // A retry has no user turn to give back.
    await chat.selectConversation('source')
    const retry = chat.regenerateMessage('source', 'a', {
      kind: 'temporary',
      chat: false,
      model: 'gpt-x',
    })
    await chat.selectConversation('other')
    reject(1)
    await retry
    expect(store.composerRestores.source).toHaveLength(1)
  })

  it.each([
    ['here', (chat: ReturnType<typeof useChat>) => chat.deleteConversation('source')],
    [
      'by the feed',
      () => useChatStore().applyActivities({ tree_s: { version: 2, deleted: true, branches: [] } }),
    ],
  ])('goes with its source when that is deleted %s', async (_, remove) => {
    const { chat, store, editing } = await editSource()
    await remove(chat)
    expect(store.viewOf('source')).toBeUndefined()
    expect(chat.activeConversationId.value).toBeNull()
    reject(0)
    await editing
    // Nothing is kept under the deleted entry.
    expect(store.composerRestores.source).toBeUndefined()
  })

  it('from the demo, starts a tree of its own, which takes the demo’s row', async () => {
    const chat = useChat()
    await chat.selectConversation(DEMO_CONVERSATION_ID)
    const demo = chat.messages.value[DEMO_CONVERSATION_ID]?.length ?? 0
    const sending = chat.sendMessage({ text: 'hi' })
    // The demo's path is shown, never sent.
    expect(must(sent[0]).request.sessionId).toBeUndefined()
    expect(must(sent[0]).request.messages).toHaveLength(1)
    expect(chat.displayMessages(DEMO_CONVERSATION_ID)).toHaveLength(demo + 1)
    expect(chat.messages.value[DEMO_CONVERSATION_ID]).toHaveLength(demo)
    accept(0, 'session_1')
    expect(chat.activeConversationId.value).toBe('session_1')
    expect(chat.conversations.value.some((c) => c.id === DEMO_CONVERSATION_ID)).toBe(false)
    must(sent[0]).settle()
    await sending
  })

  it('a retry of a demo message inside a failed demo fork shows the path up to it', async () => {
    const chat = useChat()
    await chat.selectConversation(DEMO_CONVERSATION_ID)
    const demo = chat.messages.value[DEMO_CONVERSATION_ID] ?? []
    const question = must(demo[0])
    const sending = chat.sendMessage({ text: 'hi' })
    reject(0)
    await sending
    const retry = chat.regenerateMessage(DEMO_CONVERSATION_ID, must(demo.at(-1)).id)
    expect(JSON.stringify(must(sent[1]).request.messages)).toContain(question.content)
    expect(chat.displayMessages(DEMO_CONVERSATION_ID)?.map((m) => m.content)).toEqual([
      question.content,
    ])
    expect(chat.messages.value[DEMO_CONVERSATION_ID]).toHaveLength(demo.length)
    must(sent[1]).settle()
    await retry
  })

  it('an edit of a demo message inside a failed demo fork shows the path up to it', async () => {
    const chat = useChat()
    await chat.selectConversation(DEMO_CONVERSATION_ID)
    const demo = chat.messages.value[DEMO_CONVERSATION_ID] ?? []
    const question = must(demo.find((m) => m.role === 'user'))
    const sending = chat.sendMessage({ text: 'hi' })
    reject(0)
    await sending
    const edit = chat.editMessage(DEMO_CONVERSATION_ID, question.id, 'asked of the demo')
    expect(must(sent[1]).request.sessionId).toBeUndefined()
    expect(JSON.stringify(must(sent[1]).request.messages)).toContain('asked of the demo')
    expect(chat.displayMessages(DEMO_CONVERSATION_ID)?.map((m) => m.content)).toEqual([
      ...demo.slice(0, demo.indexOf(question)).map((m) => m.content),
      'asked of the demo',
    ])
    expect(chat.messages.value[DEMO_CONVERSATION_ID]).toHaveLength(demo.length)
    must(sent[1]).settle()
    await edit
  })

  it('a stop names what is shown: under a fork, its send, not the source’s run', async () => {
    const { chat, store, editing } = await editSource()
    store.applyActivities(feed({ running: true }))
    chat.stopStreaming('source')
    expect(cancelRunAdmission).toHaveBeenCalledWith(
      must(sent[0]).request.runId,
      expect.any(Function)
    )
    expect(cancelRun).not.toHaveBeenCalled()
    await editing
    // The fork's send ended: the source's own run is not what is shown.
    expect(chat.isConversationRunning('source')).toBe(false)
  })
})
