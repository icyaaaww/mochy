import { describe, expect, it } from 'vitest'
import { browserTimeZone } from '@/shared/utils/timeZone'
import {
  cronCadence,
  formatMonitorDateTime,
  formatMonitorInterval,
  formatMonitorTime,
  monitorCadence,
  monitorNextFire,
  monitorSchedule,
} from './monitorSchedule'

const MIN = 60_000
// Local times, so the expectations hold in any time zone.
const at = (day: number, hour: number, minute: number) =>
  new Date(2026, 11, day, hour, minute).getTime()
const iso = (ms: number) => new Date(ms).toISOString()
const NOW = at(5, 14, 25)

const interval = (next: number, every = 10 * MIN, expires = at(12, 0, 0)) => ({
  next_at: iso(next),
  interval_ms: every,
  expires_at: iso(expires),
})
const once = (time: number, next = time) => ({
  next_at: iso(next),
  at: iso(time),
  expires_at: iso(at(12, 0, 0)),
})

const cron = (next: number, rule = '0 9 * * *', time_zone = browserTimeZone()) => ({
  next_at: iso(next),
  cron: rule,
  time_zone,
  expires_at: iso(at(12, 0, 0)),
})
// A zone that is not the browser's, whichever the browser's is.
const OTHER_ZONE = browserTimeZone() === 'Asia/Shanghai' ? 'America/New_York' : 'Asia/Shanghai'

describe('monitorNextFire', () => {
  it('shows a next check still ahead as stored', () => {
    expect(monitorNextFire(interval(at(5, 14, 32)), NOW)).toBe(at(5, 14, 32))
    expect(monitorNextFire(once(at(6, 9, 0)), NOW)).toBe(at(6, 9, 0))
  })

  it.each([
    ['half an interval', at(5, 14, 20), at(5, 14, 30)],
    ['one interval', at(5, 14, 15), at(5, 14, 35)],
    ['two and a half intervals', at(5, 14, 0), at(5, 14, 30)],
  ])('steps a past interval check by whole intervals past now (%s)', (_n, next, shown) => {
    expect(monitorNextFire(interval(next), NOW)).toBe(shown)
  })

  it('takes the beat after now when now falls exactly on one', () => {
    expect(monitorNextFire(interval(NOW), NOW)).toBe(NOW + 10 * MIN)
  })

  it('still shows a stepped beat that lands exactly on the expiry', () => {
    expect(monitorNextFire(interval(at(5, 14, 20), 10 * MIN, at(5, 14, 30)), NOW)).toBe(
      at(5, 14, 30)
    )
  })

  it('caps a stepped beat past the expiry at the expiry, where the last check runs', () => {
    expect(monitorNextFire(interval(at(5, 14, 20), 10 * MIN, at(5, 14, 29)), NOW)).toBe(
      at(5, 14, 29)
    )
  })

  it('says the last check is being made once the expiry itself has passed', () => {
    expect(monitorNextFire(interval(at(5, 14, 20), 10 * MIN, at(5, 14, 24)), NOW)).toBe('checking')
  })

  it('says a one-time monitor past its time is being checked', () => {
    expect(monitorNextFire(once(at(5, 14, 0)), NOW)).toBe('checking')
    expect(monitorNextFire(once(NOW), NOW)).toBe('checking')
  })
})

describe('formatMonitorTime', () => {
  it('gives the time alone on the same day and the day too on another', () => {
    expect(formatMonitorTime(at(5, 9, 5), NOW)).toBe('09:05')
    expect(formatMonitorTime(at(6, 0, 0), NOW)).toBe('12月6日 00:00')
  })
})

describe('formatMonitorInterval', () => {
  it.each([
    [MIN, '1 分钟'],
    [10 * MIN, '10 分钟'],
    [90 * MIN, '90 分钟'],
    [120 * MIN, '2 小时'],
    [1440 * MIN, '1 天'],
    [90_000, '90 秒'],
  ])('names %i ms in its largest whole unit', (ms, text) => {
    expect(formatMonitorInterval(ms)).toBe(text)
  })
})

describe('monitorCadence and monitorSchedule', () => {
  it('reads an interval monitor as its cadence and next check', () => {
    expect(monitorCadence({ interval_ms: 10 * MIN })).toBe('每 10 分钟')
    expect(monitorSchedule(interval(at(5, 14, 32)), NOW)).toBe('每 10 分钟 · 下次 14:32')
    expect(monitorSchedule(interval(at(6, 8, 0), 120 * MIN), NOW)).toBe(
      '每 2 小时 · 下次 12月6日 08:00'
    )
  })

  it('names the last check at the expiry once no whole beat is left', () => {
    expect(monitorSchedule(interval(at(5, 14, 20), 10 * MIN, at(5, 14, 29)), NOW)).toBe(
      '每 10 分钟 · 下次 14:29'
    )
  })

  it('reads a one-time monitor as its day and time', () => {
    expect(monitorCadence({ at: iso(at(5, 18, 0)) })).toBe('定时 12月5日 18:00')
    expect(monitorSchedule(once(at(5, 18, 0)), NOW)).toBe('定时 12月5日 18:00')
  })

  it('says a one-time monitor past its time is being checked', () => {
    expect(monitorSchedule(once(at(5, 14, 0)), NOW)).toBe('定时 12月5日 14:00 · 检查中')
  })

  it('names the retry of a one-time monitor that moved off its time', () => {
    expect(monitorSchedule(once(at(5, 14, 0), at(5, 14, 26)), NOW)).toBe(
      '定时 12月5日 14:00 · 下次 14:26'
    )
  })

  it('reads a stream as running on, with no next check and no expiry to show', () => {
    expect(monitorCadence({ stream: true })).toBe('持续运行')
    expect(monitorSchedule({ stream: true, next_at: '', expires_at: '' }, NOW)).toBe('持续运行')
    expect(monitorSchedule({ stream: true, next_at: '', expires_at: iso(at(6, 0, 0)) }, NOW)).toBe(
      '持续运行'
    )
  })

  it('has no cadence without either source', () => {
    expect(monitorCadence({})).toBe('')
  })

  it.each([
    '2026-12-05T0',
    '2026-12-05T09:0',
    'tomorrow',
    '2',
    '2026',
    '2026-12',
    '2026-12-05',
    '2026-12-05T09:00',
    '2026-12-05T09:00:00',
    '2026-12-05T09:00:00+08',
  ])('names no time for one that is not a complete time with its offset yet (%s)', (partial) => {
    expect(monitorCadence({ at: partial })).toBe('')
  })

  it.each([
    ['an offset', '2026-12-05T09:00:00+08:00', Date.UTC(2026, 11, 5, 1, 0)],
    ['fractional seconds and Z', '2026-12-05T09:00:00.123Z', Date.UTC(2026, 11, 5, 9, 0, 0, 123)],
    ['a lower-case t and z', '2026-12-05t09:00:00z', Date.UTC(2026, 11, 5, 9, 0)],
  ])('names a complete time with %s in local time', (_n, text, ms) => {
    expect(monitorCadence({ at: text })).toBe(`定时 ${formatMonitorDateTime(ms)}`)
  })
})

describe('cron monitors', () => {
  it.each([
    ['0 9 * * *', '每天 09:00'],
    ['30 18 * * *', '每天 18:30'],
    ['5 7 * * 1-5', '工作日 07:05'],
    ['0  9 * * 1-5', '工作日 09:00'],
    ['0 9 * * MON-FRI', '0 9 * * MON-FRI'],
    ['*/15 9-17 * * 1-5', '*/15 9-17 * * 1-5'],
    ['0 9,18 * * *', '0 9,18 * * *'],
    ['0 9 1 * *', '0 9 1 * *'],
    ['0 9 * * 1-6', '0 9 * * 1-6'],
    ['  0 9 * * *  ', '每天 09:00'],
    ['75 9 * * *', '75 9 * * *'],
    ['0 24 * * *', '0 24 * * *'],
    ['0 99 * * 1-5', '0 99 * * 1-5'],
    ['  */5 * * * *  ', '*/5 * * * *'],
  ])('reads %s as %s', (rule, text) => {
    expect(cronCadence(rule, browserTimeZone())).toBe(text)
  })

  it("notes the rule's zone when it is not the browser's", () => {
    expect(cronCadence('0 9 * * *', OTHER_ZONE)).toBe(`每天 09:00（${OTHER_ZONE}）`)
    expect(cronCadence('*/5 * * * *', OTHER_ZONE)).toBe(`*/5 * * * *（${OTHER_ZONE}）`)
    expect(cronCadence('0 9 * * *', '')).toBe('每天 09:00')
  })

  it('reads the zone as the browser does: its own zone in another case is no other zone', () => {
    expect(cronCadence('0 9 * * *', browserTimeZone().toLowerCase())).toBe('每天 09:00')
  })

  it('notes no zone the browser does not know', () => {
    expect(cronCadence('0 9 * * *', 'Mars/Olympus')).toBe('每天 09:00')
  })

  it("shows the server's next check, never one worked out here", () => {
    expect(monitorNextFire(cron(at(6, 9, 0)), NOW)).toBe(at(6, 9, 0))
    expect(monitorSchedule(cron(at(6, 9, 0)), NOW)).toBe('每天 09:00 · 下次 12月6日 09:00')
    expect(monitorSchedule(cron(at(5, 18, 0), '0 18 * * 1-5'), NOW)).toBe(
      '工作日 18:00 · 下次 18:00'
    )
  })

  it('says a cron monitor past its next check is being checked', () => {
    expect(monitorNextFire(cron(at(5, 9, 0)), NOW)).toBe('checking')
    expect(monitorNextFire(cron(NOW), NOW)).toBe('checking')
    expect(monitorSchedule(cron(at(5, 9, 0)), NOW)).toBe('每天 09:00 · 检查中')
  })
})
