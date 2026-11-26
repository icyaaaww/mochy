import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import RunTrouble from './RunTrouble.vue'
import TroubleAttempts from './TroubleAttempts.vue'
import type { RunTrouble as Trouble } from '@/features/chat/types'
import type { RouteHop } from '@/features/provider/types'

const hops: RouteHop[] = [
  { providerId: 'pa', providerName: 'A', executionMode: 'server', available: true },
  { providerId: 'pb', providerName: 'B', executionMode: 'server', available: true },
]

let wrapper: VueWrapper | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

function mountLine(t: Trouble, actionable = true) {
  wrapper = mount(RunTrouble, {
    props: {
      trouble: t,
      actionable,
      channels: () => Promise.resolve(hops),
    },
  })
  return wrapper
}

const title = (w: VueWrapper) => w.get('[data-run-trouble] > div').text()
// An attempt's error is a button too (a click opens it in full); the line's actions are the rest.
const actionButtons = (w: VueWrapper) => {
  const attempts = w.findAllComponents(TroubleAttempts).map((a) => a.element)
  return w
    .findAll('button')
    .filter((b) => !attempts.some((a) => a.contains(b.element)))
    .filter((b) => b.attributes('aria-expanded') === undefined || b.text().includes('指定渠道'))
    .map((b) => b.text())
}

describe('RunTrouble slow-TTFT and timeout titles', () => {
  it('renders slow-TTFT waiting notice with elapsed threshold and switch controls', async () => {
    const w = mountLine({
      state: 'retrying',
      channel: 'A',
      channelId: 'pa',
      slowTtftSec: 20,
      switchable: true,
      attempts: [],
    })

    expect(title(w)).toBe('等待首字响应较慢（已超过 20s）')
    expect(w.find('button[aria-label="展开报错"]').exists()).toBe(false)
    expect(actionButtons(w)).toEqual(['立即切换至下一渠道', '指定渠道'])

    await w
      .findAll('button')
      .find((b) => b.text() === '立即切换至下一渠道')!
      .trigger('click')
    expect(w.emitted('action')).toEqual([['switch-now']])

    await w
      .findAll('button')
      .find((b) => b.text() === '指定渠道')!
      .trigger('click')
    await flushPromises()
    await w
      .findAll('[role="option"]')
      .find((o) => o.text().startsWith('B'))!
      .trigger('click')
    expect(w.emitted('action')).toEqual([['switch-now'], ['switch-now', 'pb']])
  })

  it('hides switch buttons when slow-TTFT is not switchable or not actionable', () => {
    const unswitchable = mountLine({
      state: 'retrying',
      channel: 'A',
      slowTtftSec: 30,
      switchable: false,
      attempts: [],
    })
    expect(title(unswitchable)).toBe('等待首字响应较慢（已超过 30s）')
    expect(actionButtons(unswitchable)).toEqual([])
    unswitchable.unmount()

    const inactive = mountLine(
      {
        state: 'retrying',
        channel: 'A',
        slowTtftSec: 0,
        switchable: true,
        attempts: [],
      },
      false
    )
    expect(title(inactive)).toBe('等待首字响应较慢')
    expect(actionButtons(inactive)).toEqual([])
  })

  it('shows switch reasons for slow_ttft and first_frame_timeout', () => {
    const slowSwitched = mountLine({
      state: 'switched',
      from: 'A',
      channel: 'B',
      switchReason: 'slow_ttft',
      attempts: [],
    })
    expect(title(slowSwitched)).toBe('已从 A 切换到 B（首字较慢）')
    slowSwitched.unmount()

    const timeoutSwitched = mountLine({
      state: 'switched',
      from: 'A',
      channel: 'B',
      switchReason: 'first_frame_timeout',
      attempts: [],
    })
    expect(title(timeoutSwitched)).toBe('已从 A 切换到 B（首字超时）')
    timeoutSwitched.unmount()

    const plainSwitched = mountLine({
      state: 'switched',
      from: 'A',
      channel: 'B',
      attempts: [],
    })
    expect(title(plainSwitched)).toBe('已从 A 切换到 B')
  })

  it('shows slow-TTFT notice after computer reconnect and recovers as computer reconnect', async () => {
    const waiting = mountLine({
      state: 'retrying',
      channel: 'My Mac',
      channelId: 'pm',
      machine: 'waiting',
      slowTtftSec: 20,
      switchable: true,
      attempts: [],
    })
    expect(title(waiting)).toBe('电脑连接中断，等待重连')
    waiting.unmount()

    const w = mountLine({
      state: 'retrying',
      channel: 'My Mac',
      channelId: 'pm',
      machine: 'reconnected',
      slowTtftSec: 20,
      switchable: true,
      attempts: [],
    })
    expect(title(w)).toBe('等待首字响应较慢（已超过 20s）')
    expect(actionButtons(w)).toEqual(['立即切换至下一渠道', '指定渠道'])

    await w.setProps({
      trouble: {
        state: 'recovered',
        channel: 'My Mac',
        channelId: 'pm',
        machine: 'reconnected',
        attempts: [],
      },
    })
    await flushPromises()
    expect(title(w)).toContain('电脑连接中断后已恢复')
    expect(actionButtons(w)).toEqual([])
  })

  it('keeps prior probe errors folded during an overlaid slow-TTFT wait after switching channels', async () => {
    const w = mountLine({
      state: 'switched',
      from: 'A',
      channel: 'B',
      channelId: 'pb',
      slowTtftSec: 20,
      switchable: true,
      attempts: [{ at: 1_700_000_000_000, channel: 'A', error: '上游 503' }],
    })

    expect(title(w)).toBe('等待首字响应较慢（已超过 20s）')
    expect(actionButtons(w)).toEqual(['立即切换至下一渠道', '指定渠道'])
    const toggle = w.get('button[aria-expanded]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    // Error details stay inside the closed (inert) fold until the user expands them.
    const visibleErrors = w
      .findAll('[data-run-trouble] span, [data-run-trouble] button')
      .filter((el) => el.text().includes('上游 503') && !el.element.closest('[inert]'))
    expect(visibleErrors).toEqual([])

    await w.setProps({
      trouble: {
        state: 'switched',
        from: 'A',
        channel: 'B',
        channelId: 'pb',
        attempts: [{ at: 1_700_000_000_000, channel: 'A', error: '上游 503' }],
      },
    })
    await flushPromises()
    expect(title(w)).toContain('已从 A 切换到 B')
    expect(actionButtons(w)).toEqual([])
    expect(w.get('button[aria-expanded]').attributes('aria-expanded')).toBe('false')
  })
})
