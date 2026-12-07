import { describe, expect, it } from 'vitest'
import type { Message } from '../types'
import { systemNoticeLabel } from './systemNotice'

const message = (overrides: Partial<Message>): Message => ({
  id: 'm',
  conversationId: 'c',
  role: 'user',
  content: '',
  timestamp: 0,
  status: 'sent',
  hidden: true,
  ...overrides,
})
const notice = (content: string, overrides: Partial<Message> = {}) =>
  message({ notice: true, content, ...overrides })

describe('systemNoticeLabel', () => {
  it.each([
    ['completed', '后台任务已完成'],
    ['failed', '后台任务失败'],
    ['cancelled', '后台任务已取消'],
    ['timed_out', '后台任务已超时'],
    ['interrupted', '后台任务已中断'],
  ] as const)('labels a %s task notification by its display projection', (status, label) => {
    const systemReminder = { type: 'background_task', task_id: 't', status, output: '' } as const
    expect(systemNoticeLabel(notice('anything', { systemReminder }))).toBe(label)
  })

  it.each([
    ['fired', 'Monitor 已触发：CI 状态'],
    ['check_failing', 'Monitor 已停止（检查连续失败）：CI 状态'],
    ['environment_gone', 'Monitor 已停止（环境已不可用）：CI 状态'],
    ['exited', 'Monitor 已停止（命令已退出）：CI 状态'],
  ] as const)('labels a monitor %s notice with its reason and description', (status, label) => {
    const systemReminder = {
      type: 'monitor',
      monitor_id: 'm1',
      description: 'CI 状态',
      status,
      output: '',
      exit: 0,
    } as const
    expect(systemNoticeLabel(notice('anything', { systemReminder }))).toBe(label)
  })

  it('says an exited stream without an exit code lost its process, not that its command exited', () => {
    const systemReminder = {
      type: 'monitor',
      monitor_id: 'm1',
      description: 'QQ',
      status: 'exited',
      output: '',
    } as const
    expect(systemNoticeLabel(notice('anything', { systemReminder }))).toBe(
      'Monitor 已停止（进程已丢失）：QQ'
    )
  })

  it('names a monitor notice without a description by its id', () => {
    const systemReminder = {
      type: 'monitor',
      monitor_id: 'm1',
      description: '',
      status: 'fired',
      output: '',
    } as const
    expect(systemNoticeLabel(notice('anything', { systemReminder }))).toBe('Monitor 已触发：m1')
  })

  it('labels a command that may be waiting for input', () => {
    const systemReminder = { type: 'background_task_input', task_id: 't', tail: '' } as const
    expect(systemNoticeLabel(notice('anything', { systemReminder }))).toBe('后台命令可能在等待输入')
  })

  it.each([
    [{ added: ['sql', 'pdf'] }, '已新增 Skill：sql、pdf'],
    [{ updated: ['deploy'] }, 'Skill 已更新：deploy'],
    [{ removed: ['legacy'] }, '已移除 Skill：legacy'],
    [
      { added: ['sql'], updated: ['pdf'], removed: ['old'] },
      'Skill 已变更：新增 sql；更新 pdf；移除 old',
    ],
    [{}, 'Skill 已更新'],
  ])('labels a skill_update notice before generic notice fallback: %j', (changes, label) => {
    const systemReminder = { type: 'skill_update' as const, ...changes }
    expect(
      systemNoticeLabel(notice('<system-reminder>raw</system-reminder>', { systemReminder }))
    ).toBe(label)
  })

  it.each([
    ['completed', '后台任务已完成'],
    ['failed', '后台任务失败'],
    ['cancelled', '后台任务已取消'],
    ['timed_out', '后台任务已超时'],
    ['interrupted', '后台任务已中断'],
    ['running', '后台任务通知'],
    ['exploded', '后台任务通知'],
  ])(
    'labels a boolean-marker task notification with status %s on plain output',
    (status, label) => {
      const systemReminder = {
        type: 'task_notification',
        status,
        source: 'background_task:t',
      } as const
      expect(systemNoticeLabel(notice('plain task output', { systemReminder }))).toBe(label)
    }
  )

  it.each([
    [
      '<system-reminder kind="task_notification" status="failed">\nx\n</system-reminder>',
      '后台任务失败',
    ],
    ['  <system-reminder status="timed_out">x</system-reminder>', '后台任务已超时'],
    // Still running (an awaiting-input notice saved without its projection), unknown, or absent.
    ['<system-reminder status="running">x</system-reminder>', '后台任务通知'],
    ['<system-reminder status="exploded">x</system-reminder>', '后台任务通知'],
    ['<system-reminder kind="task_notification">x</system-reminder>', '后台任务通知'],
  ])('reads an older notification from its wrapper: %s', (content, label) => {
    expect(systemNoticeLabel(notice(content))).toBe(label)
  })

  it('takes the status from the wrapper, not from the task output inside it', () => {
    const content =
      '<system-reminder kind="task_notification">\nstatus="failed"\n</system-reminder>'
    expect(systemNoticeLabel(notice(content))).toBe('后台任务通知')
  })

  it('shows a notification without the wrapper as raw text', () => {
    expect(systemNoticeLabel(notice('original notice'))).toBeUndefined()
  })

  it.each([
    ['<todo_reminder>\nuse TodoWrite\n</todo_reminder>', '已提醒 Agent 更新待办'],
    ['根据用户云空间记忆文件 /memory/MEMORY.md 自动注入\n\n# Memory', '已载入记忆'],
    ['<subagent-context>\nAnother agent started you\n</subagent-context>', '已附上委派说明'],
    ['<environment_hint>\nchanged\n</environment_hint>', '系统提示'],
    ['<hint mode="x">a</hint>\n', '系统提示'],
  ])('labels injected context: %s', (content, label) => {
    expect(systemNoticeLabel(message({ content }))).toBe(label)
  })

  it.each([
    ['plain text', 'Focused environment changed to sandbox-2.'],
    ['an unclosed tag', '<hint>\nno end'],
    ['mismatched tags', '<a>x</b>'],
    ['text after the tag', '<a>x</a> trailing'],
    ['empty', ''],
  ])('falls back to raw text for %s', (_, content) => {
    expect(systemNoticeLabel(message({ content }))).toBeUndefined()
  })

  it('leaves ordinary messages alone, even when they look like context', () => {
    expect(
      systemNoticeLabel(message({ hidden: false, content: '<todo_reminder>x</todo_reminder>' }))
    ).toBeUndefined()
    expect(
      systemNoticeLabel(
        message({
          hidden: false,
          systemReminder: { type: 'background_task', task_id: 't', status: 'failed', output: '' },
        })
      )
    ).toBeUndefined()
    expect(
      systemNoticeLabel(
        message({
          hidden: false,
          systemReminder: { type: 'task_notification', status: 'completed' },
        })
      )
    ).toBeUndefined()
  })
})
