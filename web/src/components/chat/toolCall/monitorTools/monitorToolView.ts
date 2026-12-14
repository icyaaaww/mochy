import { monitorEndLabels, type MonitorStatus } from '@/features/chat/composables/monitors'
import { formatMonitorDateTime, monitorCadence } from '@/features/chat/utils/monitorSchedule'
import { canonicalTimeZone } from '@/shared/utils/timeZone'
import { isPlainObject } from '../toolCallFormat'

export interface MonitorToolView {
  kind: 'monitor'
  tool: 'Monitor' | 'MonitorList' | 'MonitorOutput'
  displayName: '创建 Monitor' | '查看 Monitor' | '查看 Monitor 输出'
  /** Monitor: its description. */
  context: string
  /** Monitor: its cadence; MonitorList: how many it listed; MonitorOutput: the bytes read. */
  outcome: string
  rows: { label: string; value: string; field?: 'prompt' | 'command' | 'output' }[]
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
  if (tool !== 'Monitor' && tool !== 'MonitorList' && tool !== 'MonitorOutput') return null
  const args = isPlainObject(input) ? input : {}
  const result = isPlainObject(output) ? output : {}
  if (tool === 'MonitorOutput') return outputView(result, settled)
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
  const cron = text(args.cron).trim() || undefined
  // A cron rule's zone is the one the receipt names; the argument stands in while the call
  // runs. A rule still streaming in, or a zone that is not one yet, names no cadence.
  const zone = text(result.time_zone) || text(args.timezone)
  const cronReady =
    !cron || (cron.split(/\s+/).length === 5 && (!zone || canonicalTimeZone(zone) !== ''))
  // A command with no time is a stream; only a settled call's arguments are whole.
  const stream = settled && !interval && !text(args.at) && !cron && !!text(args.command).trim()
  // A failed create made no monitor, so its header names no cadence.
  const cadence =
    (complete && !settled) || !cronReady
      ? ''
      : monitorCadence({
          interval_ms: interval,
          at: text(args.at) || undefined,
          cron,
          time_zone: zone,
          stream,
        })
  const repeats = interval !== undefined || cron !== undefined || stream
  const rows: MonitorToolView['rows'] = [
    { label: '任务', value: text(args.prompt), field: 'prompt' as const },
    { label: stream ? '命令' : '检查命令', value: text(args.command), field: 'command' as const },
    // A one-time monitor checks once, at its time.
    { label: repeats ? '首次' : '定时', value: time(result.next_fire_at) },
    { label: '到期', value: time(result.expires_at) },
  ].filter((row) => row.value.trim())
  return {
    kind: 'monitor',
    tool,
    displayName: '创建 Monitor',
    context: text(args.description),
    // An interval, cron or stream monitor told to stop after its first notice says so.
    outcome: cadence && repeats && args.recurring === false ? `${cadence} · 一次` : cadence,
    rows,
  }
}

const count = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? v : undefined)

/** The view of a MonitorOutput call: the bytes it read, and the output folded below. A
 * settled result without its text falls back to the raw result. */
function outputView(result: Record<string, unknown>, settled: boolean): MonitorToolView | null {
  if (settled && typeof result.text !== 'string') return null
  const from = count(result.from)
  const to = count(result.to)
  const rotated = count(result.rotated_bytes)
  return {
    kind: 'monitor',
    tool: 'MonitorOutput',
    displayName: '查看 Monitor 输出',
    context: '',
    outcome: from !== undefined && to !== undefined ? `字节 ${from}–${to}` : '',
    rows: [
      ...(rotated ? [{ label: '已轮转', value: `更早的 ${rotated} 字节已丢弃` }] : []),
      { label: '输出', value: text(result.text), field: 'output' as const },
    ].filter((row) => row.value.trim()),
  }
}
