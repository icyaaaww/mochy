import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick } from 'vue'
import { storeToRefs } from 'pinia'
import type { WireEvent } from '@/shared/types'
import type { ActivityRun, BranchActivity } from '@/features/chat/wire'
import { showSystemNotification } from '@/shared/services/systemNotification'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { createWireReader } from '@/shared/api/sse/mochyProfile'
import { createAgUiStreamHandler } from './composables/agUiStreamHandler'
import { useChatStore } from './stores/chatStore'
import { announceQuestion, conversationRoutePath, watchRunEnds } from './attentionNotification'

vi.mock('@/shared/services/systemNotification', () => ({ showSystemNotification: vi.fn() }))

const show = vi.mocked(showSystemNotification)
const CONV = 'conv-1'

const setPage = (page: { visible: boolean; focused: boolean; path: string }) => {
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(page.visible ? 'visible' : 'hidden')
  vi.spyOn(document, 'hasFocus').mockReturnValue(page.focused)
  window.history.replaceState(null, '', page.path)
}

// ---- run ends: the account's activity feed, for every listed conversation ----

const run = (id: string, status: ActivityRun['status'], extra: Partial<ActivityRun> = {}) =>
  ({ run_id: id, session_id: CONV, status, final_message_id: 0, ...extra }) satisfies ActivityRun

let treeVersion = 0
// One feed update for a tree holding one conversation whose latest run is `latest`.
const feed = (latest?: ActivityRun, partial: Partial<BranchActivity> = {}) =>
  useChatStore().applyActivities({
    tree: {
      version: ++treeVersion,
      branches: [
        {
          running: latest?.status === 'running',
          has_unread: false,
          unread_runs: [],
          ...(latest ? { latest_run: latest } : {}),
          ...(latest?.status === 'running' ? { active_run: latest } : {}),
          session_id: CONV,
          tree_id: 'tree',
          title: '修复登录',
          last_message: '修好了。\n\n改了两处。',
          pinned: false,
          // Before the page loaded unless a test says otherwise; a fixed date would age.
          updated_at: new Date(Date.now() - 60_000).toISOString(),
          ...partial,
        },
      ],
    },
  })
const settle = () => nextTick()

let scope: ReturnType<typeof effectScope> | undefined
const startWatching = (loadedAt: number) => {
  scope = effectScope()
  scope.run(() => watchRunEnds(loadedAt))
}

// ---- questions: only a followed stream carries them ----

const followRun = () => {
  const store = useChatStore()
  if (!store.conversations.some((c) => c.id === CONV))
    store.conversations.push({ id: CONV, title: '修复登录', updatedAt: 0, unreadCount: 0 })
  store.messages[CONV] = []
  const handler = createAgUiStreamHandler({
    getConversationId: () => CONV,
    messagesMap: storeToRefs(store).messages,
    onRunComplete: vi.fn(),
  })
  const read = createWireReader()
  const apply = (...events: WireEvent[]) => {
    for (const wire of events) {
      const event = read(wire)
      if (!event) continue
      handler.handleEvent(event)
      announceQuestion(CONV, event, handler)
    }
  }
  apply({ type: 'RUN_STARTED', threadId: CONV, runId: 'run-1' })
  return { apply }
}
const tool = (id: string, name: string, args?: string): WireEvent[] => [
  { type: 'TOOL_CALL_START', toolCallId: id, toolCallName: name },
  ...(args ? [{ type: 'TOOL_CALL_ARGS' as const, toolCallId: id, delta: args }] : []),
  { type: 'TOOL_CALL_END', toolCallId: id },
]
const ask = (
  toolCallId: string,
  status: string,
  extra: Record<string, unknown> = {}
): WireEvent => ({
  type: 'CUSTOM',
  name: 'ask_user_question',
  value: { tool_call_id: toolCallId, status, ...extra },
})
const modelQuestion = (question: string) =>
  JSON.stringify({ questions: [{ question, header: '', options: [] }, { question: '第二问' }] })
const mountPrompt = {
  kind: 'mount_machine',
  question: '允许这个会话使用你的电脑吗？',
  detail: '',
  header: '使用电脑',
  options: [
    { label: '拒绝', description: '' },
    { label: '允许', description: '' },
  ],
  default: '拒绝',
}
// Each question id notifies once per tab, so every test asks a question of its own.
let questionSeq = 0
const nextQuestionId = () => `q-${++questionSeq}`

beforeEach(() => {
  show.mockResolvedValue(undefined)
  usePreferenceStore().setSystemNotifications(true)
  setPage({ visible: false, focused: false, path: conversationRoutePath(CONV) })
})

afterEach(() => {
  scope?.stop()
  scope = undefined
  window.history.replaceState(null, '', '/')
  localStorage.clear()
})

it.each(['before', 'after'])(
  'counts a finish during navigation once when the first snapshot arrives %s subscription',
  async (arrival) => {
    const loadedAt = Date.now() - 2000
    const updatedAt = new Date(loadedAt + 1000).toISOString()
    const snapshot = () => feed(run('r1', 'succeeded'), { updated_at: updatedAt })
    if (arrival === 'before') snapshot()
    startWatching(loadedAt)
    if (arrival === 'after') snapshot()
    await settle()
    expect(show).toHaveBeenCalledTimes(1)
    snapshot()
    await settle()
    expect(show).toHaveBeenCalledTimes(1)
  }
)

it('remembers a cached finish when the first snapshot only updates its title', async () => {
  feed(run('r1', 'succeeded'))
  const loadedAt = Date.now()
  startWatching(loadedAt)
  feed(run('r1', 'succeeded'), {
    title: 'renamed',
    updated_at: new Date(loadedAt + 1000).toISOString(),
  })
  await settle()
  expect(show).not.toHaveBeenCalled()
})

describe('a run ending, from the activity feed', () => {
  beforeEach(() => startWatching(Date.now()))

  it('notifies the conversation with its last message, opening the conversation', async () => {
    feed(run('r1', 'running'))
    await settle()
    feed(run('r1', 'succeeded'))
    await settle()
    expect(show).toHaveBeenCalledTimes(1)
    expect(show).toHaveBeenCalledWith({
      title: '修复登录',
      body: '修好了。 改了两处。',
      tag: CONV,
      path: '/chat/c/conv-1',
    })
  })

  it('notifies a conversation this page never opened or streamed', async () => {
    feed()
    await settle()
    expect(useChatStore().messages[CONV]).toBeUndefined()
    feed(run('r1', 'running'))
    await settle()
    feed(run('r1', 'succeeded'))
    await settle()
    expect(show).toHaveBeenCalledTimes(1)
  })

  it('notifies a run that started and ended between two updates', async () => {
    feed(run('r0', 'succeeded'))
    await settle()
    feed(run('r1', 'succeeded'))
    await settle()
    expect(show).toHaveBeenCalledTimes(1)
  })

  it('announces nothing the first time it sees a conversation that ended before the page loaded', async () => {
    feed(run('r1', 'succeeded'), { updated_at: new Date(Date.now() - 60_000).toISOString() })
    await settle()
    feed(run('r1', 'succeeded'), { title: '改名了' })
    await settle()
    expect(show).not.toHaveBeenCalled()
  })

  it('notifies a conversation that first shows up after the page loaded, already ended', async () => {
    feed(run('r1', 'succeeded'), { updated_at: new Date(Date.now() + 1_000).toISOString() })
    await settle()
    feed(run('r1', 'succeeded'), { updated_at: new Date(Date.now() + 2_000).toISOString() })
    await settle()
    expect(show).toHaveBeenCalledTimes(1)
  })

  it('notifies each end once, and every later run that ends', async () => {
    feed(run('r1', 'running'))
    await settle()
    feed(run('r1', 'succeeded'))
    await settle()
    feed(run('r1', 'succeeded'), { title: '改名了' })
    await settle()
    expect(show).toHaveBeenCalledTimes(1)
    feed(run('r2', 'running'))
    await settle()
    feed(run('r2', 'succeeded'))
    await settle()
    expect(show).toHaveBeenCalledTimes(2)
  })

  it('says it finished when the run left no text', async () => {
    feed(run('r1', 'running'))
    await settle()
    feed(run('r1', 'succeeded'), { last_message: '' })
    await settle()
    expect(show).toHaveBeenCalledWith(expect.objectContaining({ body: '已完成' }))
  })

  it('clips a long message', async () => {
    feed(run('r1', 'running'))
    await settle()
    feed(run('r1', 'succeeded'), { last_message: '字'.repeat(300) })
    await settle()
    // The list keeps the first 100 characters; the notification shows all it has.
    expect(show).toHaveBeenCalledWith(expect.objectContaining({ body: '字'.repeat(100) }))
  })

  it('notifies a failed run with the error it stopped on', async () => {
    feed(run('r1', 'running'))
    await settle()
    const stop = {
      kind: 'exhausted',
      channel: 'A',
      provider_id: 'p',
      error: '渠道请求失败',
      at: '',
    }
    feed(run('r1', 'failed', { stop: stop as ActivityRun['stop'] }))
    await settle()
    expect(show).toHaveBeenCalledWith(
      expect.objectContaining({ body: '运行失败：渠道请求失败', tag: CONV })
    )
  })

  it('says it failed when the feed has no error text', async () => {
    feed(run('r1', 'running'))
    await settle()
    feed(run('r1', 'failed'))
    await settle()
    expect(show).toHaveBeenCalledWith(expect.objectContaining({ body: '运行失败' }))
  })

  it.each(['cancelled', 'interrupted'] as const)('stays quiet for a run that is %s', async (s) => {
    feed(run('r1', 'running'))
    await settle()
    feed(run('r1', s))
    await settle()
    expect(show).not.toHaveBeenCalled()
  })

  it('stays quiet for a sub-agent’s conversation: the run that started it reports back', async () => {
    const origin = { kind: 'agent', parent_session_id: 'parent' }
    feed(run('r1', 'running'), { origin })
    await settle()
    feed(run('r1', 'succeeded'), { origin })
    await settle()
    expect(show).not.toHaveBeenCalled()
  })

  it.each(['', 'New Chat'])('names the conversation as the list does (title %o)', async (title) => {
    feed(run('r1', 'running'), { title })
    await settle()
    feed(run('r1', 'succeeded'), { title, last_message: '' })
    await settle()
    expect(show).toHaveBeenCalledWith(expect.objectContaining({ title: '新对话' }))
  })

  it('keeps going when the browser refuses the notification', async () => {
    show.mockRejectedValue(new Error('blocked'))
    feed(run('r1', 'running'))
    await settle()
    feed(run('r1', 'succeeded'))
    await expect(settle()).resolves.toBeUndefined()
  })
})

describe('a question waiting on the user, from a followed stream', () => {
  it('notifies a model question with its first question, under a tag of its own', () => {
    const id = nextQuestionId()
    const { apply } = followRun()
    apply(...tool(id, 'AskUserQuestion', modelQuestion('用哪个数据库？')), ask(id, 'pending'))
    expect(show).toHaveBeenCalledWith({
      title: '修复登录',
      body: '用哪个数据库？',
      tag: `question:${id}`,
      path: '/chat/c/conv-1',
    })
  })

  it('notifies an authorization prompt with the server’s question', () => {
    const id = nextQuestionId()
    const { apply } = followRun()
    apply(...tool(id, 'Bash', '{"command":"ls"}'), ask(id, 'pending', { prompt: mountPrompt }))
    expect(show).toHaveBeenCalledWith(
      expect.objectContaining({ body: '允许这个会话使用你的电脑吗？', tag: `question:${id}` })
    )
  })

  it('says it waits for the user when the question cannot be read', () => {
    const id = nextQuestionId()
    const { apply } = followRun()
    apply(...tool(id, 'AskUserQuestion', '{"questions": ['), ask(id, 'pending'))
    expect(show).toHaveBeenCalledWith(expect.objectContaining({ body: '正在等待你的回复' }))
  })

  it('clips a long question', () => {
    const id = nextQuestionId()
    const { apply } = followRun()
    apply(...tool(id, 'AskUserQuestion', modelQuestion('字'.repeat(300))), ask(id, 'pending'))
    expect(show).toHaveBeenCalledWith(expect.objectContaining({ body: `${'字'.repeat(120)}…` }))
  })

  it('notifies once, however often the question is pending again', () => {
    const id = nextQuestionId()
    const { apply } = followRun()
    apply(...tool(id, 'AskUserQuestion'), ask(id, 'pending', { expires_in_ms: 30000 }))
    apply(ask(id, 'pending'), ask(id, 'pending', { engaged: true }))
    expect(show).toHaveBeenCalledTimes(1)
  })

  it('does not notify later a question the user already saw', () => {
    const id = nextQuestionId()
    const { apply } = followRun()
    setPage({ visible: true, focused: true, path: conversationRoutePath(CONV) })
    apply(...tool(id, 'AskUserQuestion'), ask(id, 'pending'))
    setPage({ visible: false, focused: false, path: conversationRoutePath(CONV) })
    apply(ask(id, 'pending'))
    expect(show).not.toHaveBeenCalled()
  })

  it.each(['answered', 'timed_out', 'cancelled', 'superseded'])(
    'stays quiet for a question that is %s',
    (status) => {
      const id = nextQuestionId()
      const { apply } = followRun()
      apply(...tool(id, 'AskUserQuestion'), ask(id, status))
      expect(show).not.toHaveBeenCalled()
    }
  )

  it('stays quiet for a call that already has its result', () => {
    const id = nextQuestionId()
    const { apply } = followRun()
    apply(...tool(id, 'AskUserQuestion'), {
      type: 'TOOL_CALL_RESULT',
      toolCallId: id,
      content: '{}',
    })
    apply(ask(id, 'pending'))
    expect(show).not.toHaveBeenCalled()
  })

  it('stays quiet for a call it never saw', () => {
    const { apply } = followRun()
    apply(ask(nextQuestionId(), 'pending'))
    expect(show).not.toHaveBeenCalled()
  })

  it('does not report a run’s end itself: the activity feed does', () => {
    const { apply } = followRun()
    apply({ type: 'RUN_FINISHED', threadId: CONV, runId: 'run-1' })
    apply({ type: 'RUN_ERROR', message: '渠道请求失败' })
    expect(show).not.toHaveBeenCalled()
  })
})

describe('whether to notify', () => {
  beforeEach(() => startWatching(Date.now()))

  const endOneRun = async () => {
    feed(run('r1', 'running'))
    await settle()
    feed(run('r1', 'succeeded'))
    await settle()
  }

  it('stays quiet while notifications are off', async () => {
    usePreferenceStore().setSystemNotifications(false)
    await endOneRun()
    const id = nextQuestionId()
    followRun().apply(...tool(id, 'AskUserQuestion'), ask(id, 'pending'))
    expect(show).not.toHaveBeenCalled()
  })

  it('stays quiet while the user looks at that conversation', async () => {
    setPage({ visible: true, focused: true, path: conversationRoutePath(CONV) })
    await endOneRun()
    const id = nextQuestionId()
    followRun().apply(...tool(id, 'AskUserQuestion'), ask(id, 'pending'))
    expect(show).not.toHaveBeenCalled()
  })

  it.each([
    ['the tab is hidden', { visible: false, focused: false, path: '/chat/c/conv-1' }],
    ['another window has focus', { visible: true, focused: false, path: '/chat/c/conv-1' }],
    ['another conversation is open', { visible: true, focused: true, path: '/chat/c/conv-2' }],
    ['the settings are open', { visible: true, focused: true, path: '/chat/settings' }],
  ])('notifies when %s', async (_, page) => {
    setPage(page)
    await endOneRun()
    expect(show).toHaveBeenCalledTimes(1)
  })

  it('opens a conversation whose id needs escaping', () => {
    expect(conversationRoutePath('a/b')).toBe('/chat/c/a%2Fb')
  })
})
