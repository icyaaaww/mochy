import { describe, expect, it } from 'vitest'
import { sessionResources } from './sessionResources'
import type { Conversation, Message } from '@/features/chat'
import type { BackgroundTask } from '@/features/chat/composables/backgroundTasks'
import type { ConversationActivity } from '@/features/chat/wire'
import { activity, agentCall, child, commandCall, reply, task } from './testSupport'

const derive = (
  messages: Message[],
  options: {
    tasks?: BackgroundTask[]
    conversations?: Conversation[]
    activities?: Record<string, ConversationActivity>
  } = {}
) =>
  sessionResources({
    messages,
    tasks: options.tasks ?? [],
    treeId: 'tree-1',
    conversations: options.conversations ?? [],
    activities: options.activities ?? {},
  })

describe('sessionResources: background tasks', () => {
  it('names a backgrounded command by its description, else by the command', () => {
    const list = derive(
      [
        reply([
          commandCall('c1', 't1', 'bun run build', '构建前端'),
          commandCall('c2', 't2', 'go test ./...'),
        ]),
      ],
      { tasks: [task({ id: 't1' }), task({ id: 't2' })] }
    )
    expect(list.map((r) => r.title)).toEqual(['go test ./...', '构建前端'])
    expect(list.every((r) => r.kind === 'task' && r.running)).toBe(true)
    expect(list[1]).toMatchObject({ taskId: 't1', key: 'task:t1' })
  })

  it('takes the state from the task list: ended, with its label', () => {
    const [failed, done] = derive(
      [reply([commandCall('c1', 't1', 'a')]), reply([commandCall('c2', 't2', 'b')])],
      { tasks: [task({ id: 't1', status: 'completed' }), task({ id: 't2', status: 'failed' })] }
    )
    expect(done).toMatchObject({ running: false, detail: '后台任务 · 已完成' })
    expect(failed).toMatchObject({ running: false, detail: '后台任务 · 失败' })
  })

  it('counts a call as running until the list knows its task', () => {
    expect(derive([reply([commandCall('c1', 't1', 'a')])])[0]).toMatchObject({ running: true })
  })

  it('says a stop is under way while the task still runs', () => {
    const [item] = derive([reply([commandCall('c1', 't1', 'a')])], {
      tasks: [task({ id: 't1', cancel_requested_at: '2026-10-24T08:01:00Z' })],
    })
    expect(item).toMatchObject({ running: true, stopping: true })
  })

  it("leaves out another branch's tasks and calls that ran in the reply", () => {
    const inline = { id: 'c0', name: 'exec_command', status: 'done' as const, args: '{"cmd":"ls"}' }
    const list = derive([reply([inline, commandCall('c1', 't1', 'mine')])], {
      tasks: [task({ id: 't1' }), task({ id: 't-other-branch' })],
    })
    expect(list.map((r) => r.taskId)).toEqual(['t1'])
  })
})

describe('sessionResources: sub-agents', () => {
  it("finds the sub-agent's branch from the call and takes its title and run state", () => {
    const [item] = derive([reply([agentCall('a1', { description: '查日志' })])], {
      conversations: [child('s-child', 'a1', '查网关 504 日志')],
      activities: { 's-child': activity(true) },
    })
    expect(item).toMatchObject({
      kind: 'agent',
      title: '查网关 504 日志',
      running: true,
      sessionId: 's-child',
      key: 'agent:s-child',
    })
  })

  it('ends with its last run: completed, failed, stopped or interrupted', () => {
    const endings = (['succeeded', 'failed', 'cancelled', 'interrupted'] as const).map(
      (status, i) =>
        derive([reply([agentCall(`a${i}`)])], {
          conversations: [child(`s${i}`, `a${i}`)],
          activities: { [`s${i}`]: activity(false, status) },
        })[0]!.detail
    )
    // The conversation map's words for a run's end.
    expect(endings).toEqual([
      '子 Agent · 已完成',
      '子 Agent · 失败',
      '子 Agent · 已终止',
      '子 Agent · 已终止',
    ])
  })

  it('falls back to the call before its branch is listed, and cannot be opened then', () => {
    const [item] = derive([
      reply([agentCall('a1', { description: '整理清单' }, { status: 'running' })]),
    ])
    expect(item).toMatchObject({ title: '整理清单', running: true, sessionId: undefined })
  })

  it('does not match a call of the same id from another tree', () => {
    const [item] = derive([reply([agentCall('a1')])], {
      conversations: [child('s-x', 'a1', 'x', 'tree-other')],
    })
    expect(item?.sessionId).toBeUndefined()
  })

  it('lists a sub-agent once though later calls continue it', () => {
    const list = derive(
      [reply([agentCall('a1')]), reply([agentCall('a2', { session_id: 's-child' })])],
      {
        conversations: [child('s-child', 'a1')],
        activities: { 's-child': activity(false, 'succeeded') },
      }
    )
    expect(list).toHaveLength(1)
  })

  it('lists a backgrounded Agent call once, as the sub-agent, stoppable through its task', () => {
    const list = derive([reply([agentCall('a1', {}, { taskId: 't-agent' })])], {
      tasks: [task({ id: 't-agent', tool: 'Agent' })],
      conversations: [child('s-child', 'a1', '后台子 Agent')],
      activities: { 's-child': activity(true) },
    })
    expect(list).toHaveLength(1)
    expect(list[0]).toMatchObject({ kind: 'agent', taskId: 't-agent', sessionId: 's-child' })
  })
})

describe('sessionResources: stops asked for here', () => {
  it('marks a running item stopping while its stop is pending, and a failed one', () => {
    const messages = [reply([commandCall('c1', 't1', 'a'), commandCall('c2', 't2', 'b')])]
    const [b, a] = sessionResources({
      messages,
      tasks: [task({ id: 't1' }), task({ id: 't2' })],
      conversations: [],
      activities: {},
      pending: new Set(['task:t1']),
      failed: new Set(['task:t2']),
    })
    expect(a).toMatchObject({ stopping: true })
    expect(b).toMatchObject({ stopping: false, detail: '停止失败，请重试' })
  })

  it('ignores both once the item has ended', () => {
    const [item] = sessionResources({
      messages: [reply([commandCall('c1', 't1', 'a')])],
      tasks: [task({ id: 't1', status: 'completed' })],
      conversations: [],
      activities: {},
      pending: new Set(['task:t1']),
      failed: new Set(['task:t1']),
    })
    expect(item).toMatchObject({ stopping: false, detail: '后台任务 · 已完成' })
  })
})

it('puts the newest first, tasks and sub-agents together', () => {
  const list = derive(
    [
      reply([commandCall('c1', 't1', 'first')]),
      reply([agentCall('a1', { description: 'second' })]),
    ],
    { tasks: [task({ id: 't1' })] }
  )
  expect(list.map((r) => r.title)).toEqual(['second', 'first'])
})

it('is empty for a conversation that started nothing', () => {
  expect(derive([])).toEqual([])
  expect(derive([reply([])])).toEqual([])
})

describe('sessionResources: history above the loaded page', () => {
  const page = (
    messages: Message[],
    options: {
      tasks?: BackgroundTask[]
      conversations?: Conversation[]
      activities?: Record<string, ConversationActivity>
    }
  ) =>
    sessionResources({
      messages,
      tasks: options.tasks ?? [],
      treeId: 'tree-1',
      branchId: 'thread-1',
      conversations: options.conversations ?? [],
      activities: options.activities ?? {},
    })

  it("lists the branch's own tasks whose calls are not loaded, below the loaded ones", () => {
    const list = page([reply([commandCall('c2', 't2', 'loaded')])], {
      tasks: [
        task({ id: 't1', call_id: 'c1', session_id: 'thread-1' }),
        task({ id: 't2', call_id: 'c2', session_id: 'thread-1' }),
        task({ id: 't-other', call_id: 'c9', session_id: 'thread-other' }),
      ],
    })
    expect(list.map((r) => r.taskId)).toEqual(['t2', 't1'])
    expect(list[1]).toMatchObject({ kind: 'task', running: true, key: 'task:t1' })
    expect(list[1]!.title).not.toBe('')
  })

  it('does not hide an older task whose call id was reused in another turn', () => {
    const list = page([reply([commandCall('c1', 't2', 'loaded')])], {
      tasks: [
        task({ id: 't1', call_id: 'c1', session_id: 'thread-1' }),
        task({ id: 't2', call_id: 'c1', session_id: 'thread-1' }),
      ],
    })
    expect(list.map((r) => r.taskId)).toEqual(['t2', 't1'])
  })

  it("lists the branch's sub-agents whose calls are not loaded, with their run state", () => {
    const list = page([reply([])], {
      conversations: [
        child('s-old', 'a-old', '早先的子 Agent'),
        {
          ...child('s-elsewhere', 'a-x'),
          origin: { kind: 'agent', parent_session_id: 'thread-2' },
        },
      ],
      activities: { 's-old': activity(true) },
    })
    expect(list).toHaveLength(1)
    expect(list[0]).toMatchObject({
      kind: 'agent',
      title: '早先的子 Agent',
      running: true,
      sessionId: 's-old',
    })
  })

  it('lists a backgrounded sub-agent above the page once, stoppable through its task', () => {
    const list = page([], {
      tasks: [
        task({
          id: 't-agent',
          call_id: 'a-old',
          tool: 'Agent',
          session_id: 's-old',
          cancel_requested_at: '2026-10-24T08:01:00Z',
        }),
      ],
      conversations: [child('s-old', 'a-old', '后台子 Agent')],
      activities: { 's-old': activity(true) },
    })
    expect(list).toHaveLength(1)
    expect(list[0]).toMatchObject({
      kind: 'agent',
      taskId: 't-agent',
      sessionId: 's-old',
      stopping: true,
    })
  })

  it.each(['completed', 'running'] as const)(
    'stops a foreground continuation by branch despite an old %s task',
    (status) => {
      const list = page([], {
        tasks: [
          task({
            id: 'old',
            tool: 'Agent',
            session_id: 's-old',
            status,
            cancel_requested_at: '2026-10-24T08:01:00Z',
          }),
        ],
        conversations: [child('s-old', 'a1')],
        activities: {
          's-old': {
            ...activity(true),
            active_run: {
              run_id: 'next',
              session_id: 's-old',
              status: 'running',
              final_message_id: 0,
            },
          },
        },
      })
      expect(list).toHaveLength(1)
      expect(list[0]).toMatchObject({
        running: true,
        sessionId: 's-old',
        taskId: undefined,
        stopping: false,
      })
    }
  )

  it('uses the latest continuation once, with its own task', () => {
    const list = page([reply([agentCall('a2', { session_id: 's-child' }, { taskId: 't2' })])], {
      tasks: [task({ id: 't2', tool: 'Agent', call_id: 'a2', session_id: 's-child' })],
      conversations: [child('s-child', 'a1')],
    })
    expect(list.map((r) => [r.key, r.taskId])).toEqual([['agent:s-child', 't2']])
  })

  it('interleaves older commands with sub-agents by time', () => {
    const list = page([], {
      tasks: [task({ id: 't1', session_id: 'thread-1' })],
      conversations: [
        child('older', 'a1'),
        { ...child('newer', 'a2'), updatedAt: Date.parse('2026-10-24T08:02:00Z') },
      ],
    })
    expect(list.map((r) => r.key)).toEqual(['agent:newer', 'task:t1', 'agent:older'])
  })

  it('adds nothing when the loaded messages hold every call', () => {
    const messages = [reply([agentCall('a1'), commandCall('c1', 't1', 'cmd')])]
    const options = {
      tasks: [task({ id: 't1', call_id: 'c1', session_id: 'thread-1' })],
      conversations: [child('s-child', 'a1', 'child')],
    }
    expect(page(messages, options)).toEqual(derive(messages, options))
  })
})
