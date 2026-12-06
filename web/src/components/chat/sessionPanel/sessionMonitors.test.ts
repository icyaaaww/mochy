import { describe, expect, it } from 'vitest'
import { monitorRows } from './sessionMonitors'
import { monitor } from './testSupport'

const NOW = new Date(2026, 11, 5, 14, 25).getTime()
const next = new Date(2026, 11, 5, 14, 32).toISOString()
const none = new Set<string>()

describe('monitorRows', () => {
  it('reads an active monitor as cadence and next check, command and fires', () => {
    const rows = monitorRows(
      [monitor({ id: 'm1', description: 'CI 状态', next_at: next, has_command: true, fires: 3 })],
      NOW,
      none,
      none
    )
    expect(rows).toEqual({
      active: [
        {
          id: 'm1',
          title: 'CI 状态',
          schedule: '每 10 分钟 · 下次 14:32',
          detail: '带检查命令 · 已触发 3 次',
          cancelFailed: false,
          active: true,
          stopping: false,
        },
      ],
      ended: [],
    })
  })

  it('carries the last error', () => {
    const rows = monitorRows([monitor({ id: 'm1', last_error: 'exit 2' })], NOW, none, none)
    expect(rows.active[0]).toMatchObject({ error: 'exit 2', detail: '无检查命令 · 已触发 0 次' })
  })

  it('says a cancel is under way, or failed', () => {
    const list = [monitor({ id: 'm1' }), monitor({ id: 'm2' })]
    const rows = monitorRows(list, NOW, new Set(['m1']), new Set(['m2']))
    expect(rows.active.map((r) => [r.detail, r.stopping, r.cancelFailed])).toEqual([
      ['正在取消…', true, false],
      ['取消失败，请重试', false, true],
    ])
  })

  it('names a monitor without a description by its id', () => {
    const rows = monitorRows([monitor({ id: 'm1', description: '' })], NOW, none, none)
    expect(rows.active[0]?.title).toBe('m1')
  })

  it.each([
    ['done', '已完成'],
    ['expired', '已过期'],
    ['cancelled', '已取消'],
    ['check_failing', '检查连续失败'],
    ['environment_gone', '环境已不可用'],
    ['branch_deleted', '对话已删除'],
    ['failed', '失败'],
    ['exited', '命令已退出'],
  ] as const)('folds a %s monitor into the ended with its reason', (status, label) => {
    const rows = monitorRows([monitor({ id: 'm1', status, fires: 1 })], NOW, new Set(['m1']), none)
    expect(rows.active).toEqual([])
    expect(rows.ended[0]).toMatchObject({
      schedule: `${label} · 每 10 分钟`,
      detail: '无检查命令 · 已触发 1 次',
      active: false,
      stopping: false,
    })
  })

  it('reads a stream as running on, without a check command or a next check', () => {
    const stream = { interval_ms: undefined, stream: true, has_command: true, next_at: '' }
    const rows = monitorRows(
      [
        monitor({ id: 'm1', ...stream, fires: 4 }),
        monitor({ id: 'm2', ...stream, status: 'exited', fires: 9 }),
      ],
      NOW,
      none,
      none
    )
    expect(rows.active[0]).toMatchObject({ schedule: '持续运行', detail: '已触发 4 次' })
    expect(rows.ended[0]).toMatchObject({ schedule: '命令已退出', detail: '已触发 9 次' })
  })

  it('reads an ended one-time monitor with its time', () => {
    const at = new Date(2026, 11, 5, 9, 0).toISOString()
    const rows = monitorRows(
      [monitor({ id: 'm1', status: 'done', interval_ms: undefined, at })],
      NOW,
      none,
      none
    )
    expect(rows.ended[0]?.schedule).toBe('已完成 · 定时 12月5日 09:00')
  })
})
