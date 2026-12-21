import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ChatCard from './ChatCard.vue'
import { rowsOffering } from '@/test/messageMenu'
import ChatNotice from './ChatNotice.vue'
import RunActivity from './RunActivity.vue'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { mapSessionMessages } from '@/features/chat/mappers/sessionMappers'
import { nativeRow } from '@/features/chat/__tests__/nativeRowFixture'
import type { Message, ToolCallState } from '@/features/chat/types'
import type { ActivityRun, ConversationActivity } from '@/features/chat/wire'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { chatApiClient } from '@/shared/api/base'

vi.mock('@/features/chat/composables/useModelManagement', () => ({
  useModelManagement: () => ({ models: ref([]), getModelById: () => undefined }),
}))
vi.mock('@/features/agent', () => ({
  useAgentManagement: () => ({ agents: ref([]) }),
}))

const CONV = 'tree_1'
const SESSION = 'session_1'

const user = (id: string, extra: Partial<Message> = {}): Message => ({
  id,
  conversationId: CONV,
  sessionId: SESSION,
  role: 'user',
  content: `问题 ${id}`,
  timestamp: 1,
  status: 'sent',
  ...extra,
})
const assistant = (id: string, extra: Partial<Message> = {}): Message => ({
  id,
  conversationId: CONV,
  sessionId: SESSION,
  role: 'assistant',
  content: `回答 ${id}`,
  timestamp: 2,
  status: 'sent',
  ...extra,
})
const bash = (id: string, extra: Partial<ToolCallState> = {}): ToolCallState => ({
  id,
  name: 'Bash',
  args: { command: 'ls' },
  status: 'done',
  ...extra,
})
const toolMessage = (id: string, tool: ToolCallState, extra: Partial<Message> = {}) =>
  assistant(id, { content: '', tool_calls: [tool], ...extra })

const run = (status: ActivityRun['status'], session_id = SESSION): ActivityRun => ({
  run_id: 'r1',
  session_id,
  status,
  final_message_id: 0,
})
const activityOf = (overrides: Partial<ConversationActivity>): ConversationActivity => ({
  version: 1,
  running: false,
  has_unread: false,
  unread_runs: [],
  ...overrides,
})

let wrapper: ReturnType<typeof mount> | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.restoreAllMocks()
})

function setup(
  messages: Message[],
  options: {
    activity?: Partial<ConversationActivity>
    isRunning?: boolean
    isStreaming?: boolean
    merge?: boolean
    prepare?: (store: ReturnType<typeof useChatStore>) => void
  } = {}
) {
  const pinia = createPinia()
  const store = useChatStore(pinia)
  if (options.activity) store.activities[CONV] = activityOf(options.activity)
  options.prepare?.(store)
  usePreferenceStore(pinia).mergeToolCalls = options.merge ?? false
  wrapper = mount(ChatCard, {
    attachTo: document.body,
    props: {
      messages,
      conversationId: CONV,
      sessionId: SESSION,
      isRunning: options.isRunning ?? false,
      isStreaming: options.isStreaming ?? false,
    },
    global: {
      plugins: [pinia],
      stubs: {
        // The composer's send button turns into 继续 (ChatInput.test covers its own rule).
        ChatInput: {
          props: ['canContinue'],
          emits: ['continue'],
          template:
            '<button v-if="canContinue" data-testid="continue-run" @click="$emit(\'continue\')">继续</button>',
        },
        ModelAvatar: true,
        ToolCallDetailsTransition: { template: '<div><slot /></div>' },
        MdPreview: { props: ['modelValue'], template: '<p>{{ modelValue }}</p>' },
      },
    },
  })
  return wrapper
}

const continueButton = (w: ReturnType<typeof mount>) => w.find('[data-testid="continue-run"]')
// A fork (an edit, a retry, a send from a node) before its 202 whose send ended there: it
// is not the conversation's run, so nothing the conversation's own run reports is its.
const showEndedFork = (store: ReturnType<typeof useChatStore>) => {
  const fork = store.showView({ sourceId: CONV, session: SESSION, path: [], messages: [] })
  fork.timing = store.newRunTiming('分叉的发送')
  fork.timing.finishedAt = Date.now()
}

describe('继续按钮：出现', () => {
  it('末尾是出错的回复', () => {
    const w = setup([user('u1'), assistant('a1', { status: 'error', content: '抱歉，出错了' })], {
      activity: { latest_run: run('failed') },
    })
    expect(continueButton(w).exists()).toBe(true)
    expect(w.text()).toContain('本轮运行失败')
  })

  it('末尾是停止时被截断的回复（重载后带 _incomplete）', () => {
    const w = setup([user('u1'), assistant('a1', { content: '半截', incomplete: true })], {
      activity: { latest_run: run('cancelled') },
    })
    expect(continueButton(w).exists()).toBe(true)
    expect(w.text()).toContain('本轮已停止')
  })

  it('末尾是还没有结果的 tool call', () => {
    const w = setup([user('u1'), toolMessage('t1', bash('c1'))])
    expect(continueButton(w).exists()).toBe(true)
  })

  it('末尾是已有结果的 tool call（步骤之间停下）', () => {
    const w = setup([user('u1'), toolMessage('t1', bash('c1', { result: 'ok' }))])
    expect(continueButton(w).exists()).toBe(true)
  })

  it('末尾是用户消息', () => {
    const w = setup([user('u1')])
    expect(continueButton(w).exists()).toBe(true)
  })

  it('刷新后历史末尾带 incomplete 标记，不依赖最近一次 run', () => {
    const messages = mapSessionMessages(
      [
        nativeRow({ no: 1, role: 'user', text: '问题', branch_id: SESSION }),
        nativeRow({
          no: 2,
          parent_no: 1,
          role: 'assistant',
          text: '被截断的回答',
          branch_id: SESSION,
          incomplete: true,
        }),
      ],
      CONV
    )
    // The latest run of the tree belongs to another branch and succeeded.
    const w = setup(messages, { activity: { latest_run: run('succeeded', 'session_other') } })
    expect(continueButton(w).exists()).toBe(true)
  })

  it('末尾的隐藏通知被跳过，按最后一条可见消息判断', () => {
    const w = setup([user('u1'), user('n1', { hidden: true })])
    expect(continueButton(w).exists()).toBe(true)
  })

  it('后台任务仍在运行时，与该提示同一行显示', async () => {
    vi.spyOn(chatApiClient, 'get').mockResolvedValue({
      data: { tasks: [{ id: 'task', tool: 'Bash', status: 'running' }] },
    })
    const w = setup([user('u1'), toolMessage('t1', bash('c1', { result: 'ok' }))], {
      activity: { latest_run: run('succeeded') },
    })
    await flushPromises()
    expect(w.text()).toContain('后台任务仍在运行')
    expect(continueButton(w).exists()).toBe(true)
  })

  it('点击发出 continue 事件', async () => {
    const w = setup([user('u1')])
    await continueButton(w).trigger('click')
    expect(w.emitted('continue')).toHaveLength(1)
  })
})

describe('继续按钮：不出现', () => {
  // A fork (an edit, a retry, a send from a node) before its 202 shows over the branch;
  // nothing of it is stored, so a continue has no branch to go on from.
  it('分叉显示在会话上，即使末尾是出错的回复', () => {
    const w = setup([user('u1'), assistant('a1', { status: 'error' })], {
      prepare: (store) =>
        store.showView({ sourceId: CONV, session: SESSION, path: [], messages: [] }),
    })
    expect(continueButton(w).exists()).toBe(false)
  })

  it('正常结束：末尾是完整的纯文字回复', () => {
    const w = setup([user('u1'), assistant('a1')], { activity: { latest_run: run('succeeded') } })
    expect(continueButton(w).exists()).toBe(false)
  })

  it('文字已完整输出，用户恰好在收尾前点了停止', () => {
    const w = setup([user('u1'), assistant('a1')], { activity: { latest_run: run('cancelled') } })
    expect(w.text()).toContain('本轮已停止')
    expect(continueButton(w).exists()).toBe(false)
  })

  it('完整回复之后只跟着隐藏通知', () => {
    const w = setup([user('u1'), assistant('a1'), user('n1', { hidden: true })])
    expect(continueButton(w).exists()).toBe(false)
  })

  it('当前会话正在生成', () => {
    const w = setup([user('u1'), assistant('a1', { status: 'streaming', content: '' })], {
      isStreaming: true,
      isRunning: true,
    })
    expect(continueButton(w).exists()).toBe(false)
  })

  it('另一个分支正在运行（整棵树有活跃 run）', () => {
    const w = setup([user('u1'), assistant('a1', { status: 'error', content: '出错' })], {
      activity: { running: true, active_run: run('running', 'session_other') },
    })
    expect(continueButton(w).exists()).toBe(false)
  })
})

describe('会话排队的消息', () => {
  const queue = (store: ReturnType<typeof useChatStore>) =>
    store.addQueuedInput(CONV, {
      localId: 'q1',
      text: '排队的那句',
      status: 'queued',
      deliver: 'next_call',
    })

  it('列在会话自己的视图里', () => {
    const w = setup([user('u1')], { prepare: queue })
    expect(w.text()).toContain('排队的那句')
  })

  it('分叉显示在会话上时不列出，分叉走后回来', async () => {
    let store: ReturnType<typeof useChatStore> | undefined
    const w = setup([user('u1')], {
      prepare: (s) => {
        store = s
        queue(s)
        showEndedFork(s)
      },
    })
    expect(w.find('[aria-label="排队消息"]').exists()).toBe(false)
    expect(w.text()).not.toContain('排队的那句')
    store?.leaveView()
    await flushPromises()
    expect(w.text()).toContain('排队的那句')
  })
})

describe('已中断的输出折叠', () => {
  const interrupted = () => [
    user('u1'),
    assistant('a1', { content: '半截的开头', incomplete: true }),
    assistant('a2', { content: '重新生成的完整回答' }),
  ]
  const bubble = (w: ReturnType<typeof mount>, id: string) =>
    w.get(`[data-message-id="${id}"] .flow-root > div:last-child`)

  it('继续之后，半截消息折叠成“已中断的输出”，新内容接在后面', async () => {
    const w = setup(interrupted())
    const toggle = w.get('[data-testid="superseded-toggle"]')
    expect(toggle.text()).toBe('已中断的输出')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(bubble(w, 'a1').isVisible()).toBe(false)
    expect(bubble(w, 'a2').isVisible()).toBe(true)
    expect(bubble(w, 'a2').text()).toContain('重新生成的完整回答')

    await toggle.trigger('click')
    expect(toggle.text()).toBe('收起')
    expect(bubble(w, 'a1').isVisible()).toBe(true)
    expect(bubble(w, 'a1').text()).toContain('半截的开头')
  })

  it('点击继续时就折叠：新的占位一出现，旧的半截即收起', () => {
    const w = setup(
      [
        user('u1'),
        assistant('a1', { status: 'error', content: '出错' }),
        assistant('a2', { status: 'streaming', content: '' }),
      ],
      { isStreaming: true, isRunning: true }
    )
    expect(w.get('[data-testid="superseded-toggle"]').text()).toBe('已中断的输出')
  })

  it('一段中断输出的多行（文字 + tool call）共用一个折叠开关', () => {
    const w = setup(
      [
        user('u1'),
        assistant('a1', { content: '先看看', incomplete: true, sourceMessageId: 'm1' }),
        toolMessage('t1', bash('c1'), { incomplete: true, sourceMessageId: 'm1' }),
        assistant('a2', { content: '新的回答' }),
      ],
      { merge: true }
    )
    expect(w.findAll('[data-testid="superseded-toggle"]')).toHaveLength(1)
    expect(bubble(w, 'a1').isVisible()).toBe(false)
    expect(bubble(w, 't1').isVisible()).toBe(false)
    // The interrupted tool call does not merge into the regenerated reply.
    expect(bubble(w, 'a2').text()).toContain('新的回答')
    expect(bubble(w, 'a2').find('.tool-header').exists()).toBe(false)
  })

  it('刷新恢复的已替换输出立即折叠，展开后标出未执行的工具', async () => {
    const w = setup(
      mapSessionMessages(
        [
          nativeRow({ no: 1, role: 'user', text: 'q' }),
          nativeRow({
            no: 2,
            role: 'assistant',
            id: 'old',
            incomplete: true,
            superseded: true,
            parts: [
              { t: 'reasoning', text: 'thought' },
              { t: 'text', text: 'half' },
              { t: 'tool_call', call: 'call', name: 'Read', args: '{"pa' },
            ],
          }),
        ],
        CONV
      ),
      { isStreaming: true, isRunning: true }
    )
    const toggle = w.get('[data-testid="superseded-toggle"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    await toggle.trigger('click')
    expect(w.text()).toContain('half')
    expect(w.text()).toContain('未执行 · 参数未完成')
  })

  it('还没继续时不折叠', () => {
    const w = setup([user('u1'), assistant('a1', { content: '半截', incomplete: true })])
    expect(w.find('[data-testid="superseded-toggle"]').exists()).toBe(false)
  })

  it('用户直接接着发了消息，不折叠', () => {
    const w = setup([
      user('u1'),
      assistant('a1', { content: '半截', incomplete: true }),
      user('u2'),
      assistant('a2'),
    ])
    expect(w.find('[data-testid="superseded-toggle"]').exists()).toBe(false)
  })
})

describe('没有结果的 tool call', () => {
  const header = (w: ReturnType<typeof mount>) => w.get('.tool-header')

  it('没有活跃 run 时显示“已中止”', () => {
    const w = setup([user('u1'), toolMessage('t1', bash('c1'))])
    expect(header(w).attributes('data-status')).toBe('aborted')
    expect(header(w).text()).toContain('已中止')
  })

  it('另一个分支在跑时仍算运行中，不显示“已中止”', () => {
    const w = setup([user('u1'), toolMessage('t1', bash('c1'))], {
      activity: { running: true, active_run: run('running', 'session_other') },
    })
    expect(header(w).text()).not.toContain('已中止')
  })

  it('有结果的 tool call 照常显示已完成', () => {
    const w = setup([user('u1'), toolMessage('t1', bash('c1', { result: 'ok' }))])
    expect(header(w).attributes('data-status')).toBe('done')
    expect(header(w).text()).not.toContain('已中止')
  })

  it('失败的 tool call 仍显示失败', () => {
    const w = setup([user('u1'), toolMessage('t1', bash('c1', { status: 'error', error: 'x' }))])
    expect(header(w).attributes('data-status')).toBe('error')
    expect(header(w).text()).not.toContain('已中止')
  })
})

// The turn being written has nothing to retry yet; finished turns above keep retry
// while it streams (a retry there runs as another branch).
describe('重试与进行中的回复', () => {
  const retryOn = (w: ReturnType<typeof mount>) => rowsOffering(w, 'retry')

  it('流式进行中：正在写的那条不给重试，上面已完成的照常给', async () => {
    const w = setup(
      [user('u1'), assistant('a1'), user('u2'), assistant('a2', { status: 'streaming' })],
      { isStreaming: true }
    )
    expect(await retryOn(w)).toEqual(['a1'])
  })

  it('结束后最后一条也给重试', async () => {
    const w = setup([user('u1'), assistant('a1'), user('u2'), assistant('a2')])
    expect(await retryOn(w)).toEqual(['a1', 'a2'])
  })
})

describe('断网提示', () => {
  const streamingRun = (reconnecting: boolean) => (store: ReturnType<typeof useChatStore>) => {
    const { requestId } = store.beginStreamingRequest(CONV)
    store.setRunReconnecting(requestId, reconnecting)
  }
  const banner = (w: ReturnType<typeof mount>) => w.find('.connection-banner')

  it('设备在线时，消息流重连不显示断网提示', () => {
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(true)
    const w = setup([user('u1'), assistant('a1', { status: 'streaming' })], {
      isStreaming: true,
      prepare: streamingRun(true),
    })
    expect(banner(w).exists()).toBe(false)
    expect(w.find('.run-activity').attributes('title')).not.toContain('重连')
  })

  it('设备断网时显示提示，Agent 状态不写重连', () => {
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)
    const w = setup([user('u1'), assistant('a1', { status: 'streaming' })], {
      isStreaming: true,
      prepare: streamingRun(true),
    })
    expect(banner(w).exists()).toBe(true)
    expect(banner(w).text()).toBe('网络已断开，请检查网络连接')
    expect(banner(w).attributes('role')).toBe('status')
    expect(w.getComponent(ChatNotice).props('kind')).toBe('connection')
    expect(w.find('.run-activity').attributes('title')).not.toContain('重连')
  })

  it('连接正常时不出现', () => {
    const w = setup([user('u1'), assistant('a1', { status: 'streaming' })], {
      isStreaming: true,
      prepare: streamingRun(false),
    })
    expect(banner(w).exists()).toBe(false)
  })

  it('没有正在运行的消息时，断网也显示提示', () => {
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)
    expect(banner(setup([])).exists()).toBe(true)
  })

  it('随设备断网出现，联网后即使消息流仍在重连也消失', async () => {
    const online = vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(true)
    const w = setup([user('u1'), assistant('a1', { status: 'streaming' })], {
      isStreaming: true,
      prepare: streamingRun(true),
    })
    expect(banner(w).exists()).toBe(false)

    online.mockReturnValue(false)
    window.dispatchEvent(new Event('offline'))
    await w.vm.$nextTick()
    expect(banner(w).exists()).toBe(true)

    online.mockReturnValue(true)
    window.dispatchEvent(new Event('online'))
    await vi.waitFor(() => expect(banner(w).exists()).toBe(false))
  })
})

// Floating glass header islands always let messages scroll through behind them;
// only the bottom composer edge carries the scroll-fade mask.
describe('标题栏下的消息', () => {
  it('悬浮玻璃顶栏下消息区仅保留底部输入框淡出遮罩，顶部无渐隐裁切', () => {
    const w = setup([user('u1'), assistant('a1')])
    expect(w.get('[data-keyboard-scroll]').classes()).toContain('chat-scroll-fade')

    const sfc = readFileSync(resolve(__dirname, 'ChatCard.vue'), 'utf8')
    const block = sfc.match(/\.chat-scroll-fade\s*\{[^}]+\}/)?.[0] ?? ''
    expect(block).not.toContain('--fade-top')
    expect(block).toMatch(/mask-image:\s*linear-gradient\(\s*#000\b/)
  })
})

describe('计时行的 Agent 状态', () => {
  const row = (w: ReturnType<typeof mount>) => w.getComponent(RunActivity).props()

  it.each(['succeeded', 'failed', 'interrupted', 'cancelled'] as const)(
    '本分支上一轮 %s：把服务端状态交给计时行',
    (status) => {
      const w = setup([user('u1'), assistant('a1')], { activity: { latest_run: run(status) } })
      expect(row(w).runStatus).toBe(status)
    }
  )

  it('别的分支上的 run 不算本分支的结局', () => {
    const w = setup([user('u1'), assistant('a1')], {
      activity: { latest_run: run('failed', 'session_other') },
    })
    expect(row(w).runStatus).toBeUndefined()
  })

  it('生成中不报结局，由计时自己显示工作中', () => {
    const w = setup([user('u1'), assistant('a1')], {
      activity: { latest_run: run('failed') },
      isStreaming: true,
    })
    expect(row(w).runStatus).toBeUndefined()
  })

  it('后台任务仍在运行时不报这一轮已结束', async () => {
    vi.spyOn(chatApiClient, 'get').mockResolvedValue({
      data: { tasks: [{ id: 'task', tool: 'Bash', status: 'running' }] },
    })
    const w = setup([user('u1'), assistant('a1')], { activity: { latest_run: run('succeeded') } })
    await flushPromises()
    expect(row(w).notice).toBe('后台任务仍在运行')
    expect(row(w).runStatus).toBeUndefined()
  })

  it('分叉显示在会话上时，计时行是分叉这次发送的，不是会话自己的运行', () => {
    const w = setup([user('u1')], {
      isStreaming: true,
      prepare: (store) => {
        store.beginStreamingRequest(CONV, '会话自己的运行')
        const fork = store.showView({ sourceId: CONV, session: SESSION, path: [], messages: [] })
        fork.timing = store.newRunTiming('分叉的发送')
      },
    })
    expect(row(w).timing?.actorName).toBe('分叉的发送')
  })

  it('地图节点显示在会话上、还没从它发出时，计时行是会话自己的运行', () => {
    const w = setup([user('u1')], {
      isStreaming: true,
      prepare: (store) => {
        store.beginStreamingRequest(CONV, '会话自己的运行')
        store.showView({ sourceId: CONV, session: SESSION, path: [], messages: [] })
      },
    })
    expect(row(w).timing?.actorName).toBe('会话自己的运行')
  })

  it('分叉显示在会话上、发送被拒时，计时行不报会话上一轮的结局', () => {
    const w = setup([user('u1'), assistant('a1', { status: 'error', content: '出错' })], {
      activity: { latest_run: run('cancelled') },
      prepare: showEndedFork,
    })
    // The dock reports the fork's own send; its error bubble says how that ended.
    expect(row(w).runStatus).toBeUndefined()
    expect(row(w).notice).toBe('')
  })

  it('分叉显示在会话上时，不报会话的后台任务', async () => {
    vi.spyOn(chatApiClient, 'get').mockResolvedValue({
      data: { tasks: [{ id: 'task', tool: 'Bash', status: 'running' }] },
    })
    const w = setup([user('u1'), assistant('a1')], { prepare: showEndedFork })
    await flushPromises()
    expect(row(w).notice).toBe('')
  })

  it('有待回答的提问时报等待，答完即撤', async () => {
    const asking = (status: 'pending' | 'answered') =>
      toolMessage('t1', bash('c1', { name: 'AskUserQuestion', meta: { askUser: { status } } }))
    const w = setup([user('u1'), asking('pending')], { isRunning: true })
    expect(row(w).waiting).toBe(true)
    await w.setProps({ messages: [user('u1'), asking('answered')] })
    expect(row(w).waiting).toBe(false)
  })
})
