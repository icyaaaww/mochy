import { describe, expect, it } from 'vitest'
import { buildFriendlyToolView } from '../toolCallFriendly'
import { buildMonitorToolView } from './monitorToolView'

const done = { status: 'done', resultAvailable: true } as const
const running = { status: 'running' } as const
// Local times, so the expectations hold in any time zone.
const local = (day: number, hour: number, minute: number) =>
  new Date(2026, 11, day, hour, minute).toISOString()
const create = {
  description: 'CI 状态',
  prompt: '检查失败的任务并修复',
  interval_ms: 600_000,
  command: 'gh run list --limit 1',
}
const created = {
  task_id: 'm0123456789abcdef0123456789abcdef',
  next_fire_at: local(5, 14, 32),
  expires_at: local(12, 14, 22),
}

describe('Monitor friendly view', () => {
  it('shows what it was asked to watch while it runs', () => {
    expect(buildFriendlyToolView('Monitor', create, undefined, running)).toEqual({
      kind: 'monitor',
      tool: 'Monitor',
      displayName: '创建 Monitor',
      context: 'CI 状态',
      outcome: '每 10 分钟',
      rows: [
        { label: '任务', value: '检查失败的任务并修复', field: 'prompt' },
        { label: '检查命令', value: 'gh run list --limit 1', field: 'command' },
      ],
    })
  })

  it('adds the first check and the expiry once created', () => {
    const view = buildFriendlyToolView('Monitor', create, created, done)
    expect(view).toMatchObject({
      rows: [
        { label: '任务' },
        { label: '检查命令' },
        { label: '首次', value: '12月5日 14:32' },
        { label: '到期', value: '12月12日 14:22' },
      ],
    })
  })

  it('reads a one-time monitor without a command as its time', () => {
    const args = { description: '提醒', prompt: '看看部署', at: local(6, 9, 0) }
    expect(buildFriendlyToolView('Monitor', args, created, done)).toMatchObject({
      outcome: '定时 12月6日 09:00',
      rows: [{ label: '任务' }, { label: '定时' }, { label: '到期' }],
    })
  })

  it('says an interval monitor stops after its first notice', () => {
    expect(
      buildFriendlyToolView('Monitor', { ...create, recurring: false }, undefined, running)
    ).toMatchObject({ outcome: '每 10 分钟 · 一次' })
  })

  it.each(['2026-12-05', '2026-12-05T0', '2026-12-05T09:0'])(
    'names no time while the one-time time still streams in (%s)',
    (partial) => {
      const args = { description: '提醒', prompt: '看看部署', at: partial }
      expect(buildFriendlyToolView('Monitor', args, undefined, running)).toMatchObject({
        context: '提醒',
        outcome: '',
      })
    }
  )

  it.each([0, -600_000])('takes no cadence from a non-positive interval (%i)', (interval_ms) => {
    const args = { ...create, interval_ms, recurring: false }
    expect(buildFriendlyToolView('Monitor', args, undefined, running)).toMatchObject({
      outcome: '',
    })
  })

  it('falls back to the time when the interval is not positive', () => {
    const args = { ...create, interval_ms: 0, at: local(6, 9, 0) }
    expect(buildFriendlyToolView('Monitor', args, undefined, running)).toMatchObject({
      outcome: '定时 12月6日 09:00',
    })
  })

  it('keeps the view of a refused create, for the failure bar, with no cadence', () => {
    const view = buildFriendlyToolView('Monitor', create, { error: 'interval too short' }, done)
    expect(view).toMatchObject({ kind: 'monitor', context: 'CI 状态', outcome: '' })
  })

  it('names no cadence when the call itself failed', () => {
    const failed = { status: 'error', errorAvailable: true } as const
    expect(buildFriendlyToolView('Monitor', create, undefined, failed)).toMatchObject({
      kind: 'monitor',
      outcome: '',
    })
  })

  it('falls back to the raw view for a result without a task id', () => {
    expect(buildFriendlyToolView('Monitor', create, { ok: true }, done)).toBeNull()
  })

  it('skips times that do not parse', () => {
    const view = buildMonitorToolView(
      'Monitor',
      create,
      { task_id: 'm1', expires_at: 'x' },
      true,
      true
    )
    expect(view?.rows.map((row) => row.label)).toEqual(['任务', '检查命令'])
  })
})

describe('MonitorList friendly view', () => {
  it('counts an empty list', () => {
    expect(buildFriendlyToolView('MonitorList', {}, { monitors: [] }, done)).toEqual({
      kind: 'monitor',
      tool: 'MonitorList',
      displayName: '查看 Monitor',
      context: '',
      outcome: '0 个',
      rows: [],
    })
  })

  it('lists each monitor with its state, fires and last error', () => {
    const monitors = [
      { task_id: 'm1', description: 'CI 状态', status: 'active', fires: 2, last_error: '' },
      {
        task_id: 'm2',
        description: '',
        status: 'check_failing',
        fires: 0,
        last_error: 'exit 127',
      },
      { task_id: 'm3', description: '部署', status: 'environment_gone', fires: 1 },
      { task_id: 'm4', description: '旧的', status: 'later_status' },
    ]
    expect(buildFriendlyToolView('MonitorList', {}, { monitors }, done)).toMatchObject({
      outcome: '4 个',
      rows: [
        { label: 'CI 状态', value: '运行中 · 已触发 2 次' },
        { label: 'm2', value: '检查连续失败 · 已触发 0 次 · exit 127' },
        { label: '部署', value: '环境已不可用 · 已触发 1 次' },
        { label: '旧的', value: 'later_status' },
      ],
    })
  })

  it('has no count before the result', () => {
    expect(buildFriendlyToolView('MonitorList', {}, undefined, running)).toMatchObject({
      outcome: '',
      rows: [],
    })
  })

  it('falls back to the raw view for a result without a list', () => {
    expect(buildFriendlyToolView('MonitorList', {}, { items: [] }, done)).toBeNull()
  })
})

it('builds nothing for another tool', () => {
  expect(buildMonitorToolView('monitor', {}, {}, false, false)).toBeNull()
  expect(buildMonitorToolView('CronList', {}, {}, false, false)).toBeNull()
})
