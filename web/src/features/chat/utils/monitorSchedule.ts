import type { Monitor } from '../composables/monitors'

type Schedule = Pick<Monitor, 'next_at' | 'interval_ms' | 'at' | 'expires_at'>

/**
 * When the monitor checks next, as shown: epoch ms, or 'checking' when the check that is
 * due has not concluded yet.
 *
 * Quiet checks are not reported, so the stored `next_at` may lie in the past. An interval
 * monitor then steps on by whole intervals to the first beat after `now`, capped at
 * `expires_at` as the server caps it: the last check runs at the expiry.
 */
export function monitorNextFire(m: Schedule, now: number): number | 'checking' {
  const next = Date.parse(m.next_at)
  if (next > now) return next
  if (!m.interval_ms) return 'checking'
  const beat = next + (Math.floor((now - next) / m.interval_ms) + 1) * m.interval_ms
  const last = Math.min(beat, Date.parse(m.expires_at))
  return last > now ? last : 'checking'
}

const pad = (n: number) => String(n).padStart(2, '0')
const clock = (d: Date) => `${pad(d.getHours())}:${pad(d.getMinutes())}`
// The day in characters, not 12-06: in the UI font the space before the time is too
// narrow to part two runs of digits.
const day = (d: Date) => `${d.getMonth() + 1}月${d.getDate()}日`

/** Local day and time: 12月6日 14:32. */
export function formatMonitorDateTime(ms: number): string {
  const d = new Date(ms)
  return `${day(d)} ${clock(d)}`
}

/** Local time: 14:32 on the day of `now`, 12月6日 14:32 on another. */
export function formatMonitorTime(ms: number, now: number): string {
  const d = new Date(ms)
  return d.toDateString() === new Date(now).toDateString() ? clock(d) : formatMonitorDateTime(ms)
}

/** An interval in the largest whole unit: 10 分钟, 2 小时, 1 天. */
export function formatMonitorInterval(ms: number): string {
  const units: [size: number, name: string][] = [
    [86_400_000, '天'],
    [3_600_000, '小时'],
    [60_000, '分钟'],
  ]
  const [size, name] = units.find(([size]) => ms % size === 0) ?? [1000, '秒']
  return `${Math.round(ms / size)} ${name}`
}

// A complete RFC 3339 date-time with its offset, the only form the server accepts. Its
// prefixes ("2026", "2026-12-05T09:00") parse too, as other times, so they must not pass.
const RFC3339 = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/i

/** The cadence alone: 每 10 分钟, or 定时 12月5日 09:00 (a one-time time always carries its day). */
export function monitorCadence(m: Pick<Monitor, 'interval_ms' | 'at'>): string {
  if (m.interval_ms) return `每 ${formatMonitorInterval(m.interval_ms)}`
  // A time still streaming in, or one that does not parse, names no time.
  const text = m.at ?? ''
  const at = RFC3339.test(text) ? Date.parse(text) : NaN
  return Number.isNaN(at) ? '' : `定时 ${formatMonitorDateTime(at)}`
}

/** The cadence with the next check: 每 10 分钟 · 下次 14:32, 定时 12月5日 09:00 · 检查中. A
 * one-time monitor names its next check only when a retry moved it off its time. */
export function monitorSchedule(m: Schedule, now: number): string {
  const next = monitorNextFire(m, now)
  let tail = ''
  if (next === 'checking') tail = '检查中'
  else if (m.interval_ms || next !== Date.parse(m.at ?? ''))
    tail = `下次 ${formatMonitorTime(next, now)}`
  return [monitorCadence(m), tail].filter(Boolean).join(' · ')
}
