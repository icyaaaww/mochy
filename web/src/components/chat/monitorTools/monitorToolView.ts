import { monitorEndLabels, type MonitorStatus } from '@/features/chat/composables/monitors'
import { formatMonitorDateTime, monitorCadence } from '@/features/chat/utils/monitorSchedule'
import { isPlainObject } from '../toolCallFormat'

export interface MonitorToolView {
  kind: 'monitor'
  tool: 'Monitor' | 'MonitorList'
  displayName: '创建 Monitor' | '查看 Monitor'
  /** Monitor: its description. */
  context: string
  /** Monitor: its cadence; MonitorList: how many it listed. */
  outcome: string
  rows: { label: string; value: string; field?: 'prompt' | 'command' }[]
}

const text = (v: unknown) => (typeof v === 'string' ? v : '')
const time = (v: unknown) => {
  const ms = Date.parse(text(v))
  return Number.isNaN(ms) ? '' : formatMonitorDateTime(ms)
}
const statusLabel = (status: string) =>
  status === 'active'
    ? '运行中'
    : (monitorEndLabels[status as Exclude<MonitorStatus, 'active'>] ?? status)

/**
 * The view of a Monitor or MonitorList call, or null for any other tool. A settled call
 * whose result lacks its contract (a task id; a monitors list) is null too, so the card
 * falls back to the raw result. `settled` and `complete` are the card's judgement: a
 * complete call that did not settle failed (a call error, or an {error} result).
 */
export function buildMonitorToolView(
  tool: string,
  input: unknown,
  output: unknown,
  settled: boolean,
  complete: boolean
): MonitorToolView | null {
  if (tool !== 'Monitor' && tool !== 'MonitorList') return null
  const args = isPlainObject(input) ? input : {}
  const result = isPlainObject(output) ? output : {}
  if (tool === 'MonitorList') {
    if (settled && !Array.isArray(result.monitors)) return null
    const entries = Array.isArray(result.monitors) ? result.monitors.filter(isPlainObject) : []
    return {
      kind: 'monitor',
      tool,
      displayName: '查看 Monitor',
      context: '',
      outcome: Array.isArray(result.monitors) ? `${entries.length} 个` : '',
      rows: entries.map((e) => ({
        label: text(e.description) || text(e.task_id),
        value: [
          statusLabel(text(e.status)),
          typeof e.fires === 'number' ? `已触发 ${e.fires} 次` : '',
          text(e.last_error),
        ]
          .filter(Boolean)
          .join(' · '),
      })),
    }
  }
  if (settled && !text(result.task_id)) return null
  const interval =
    typeof args.interval_ms === 'number' && args.interval_ms > 0 ? args.interval_ms : undefined
  // A failed create made no monitor, so its header names no cadence.
  const cadence =
    complete && !settled
      ? ''
      : monitorCadence({ interval_ms: interval, at: text(args.at) || undefined })
  const rows: MonitorToolView['rows'] = [
    { label: '任务', value: text(args.prompt), field: 'prompt' as const },
    { label: '检查命令', value: text(args.command), field: 'command' as const },
    // A one-time monitor checks once, at its time.
    { label: interval ? '首次' : '定时', value: time(result.next_fire_at) },
    { label: '到期', value: time(result.expires_at) },
  ].filter((row) => row.value.trim())
  return {
    kind: 'monitor',
    tool,
    displayName: '创建 Monitor',
    context: text(args.description),
    // An interval monitor told to stop after its first notice says so.
    outcome: cadence && interval && args.recurring === false ? `${cadence} · 一次` : cadence,
    rows,
  }
}
