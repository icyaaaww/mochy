import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ChannelPicker from './ChannelPicker.vue'
import type { RouteHop } from '@/features/provider/types'

// "指定渠道": the reply's model's channels in order, to go to one of them.

const hop = (
  providerId: string,
  providerName: string,
  extra: Partial<RouteHop> = {}
): RouteHop => ({
  providerId,
  providerName,
  executionMode: 'server',
  available: true,
  ...extra,
})

let wrapper: VueWrapper | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

async function openPicker(
  hops: RouteHop[],
  props: { current?: string; currentId?: string; failed?: string[] } = {}
) {
  wrapper = mount(ChannelPicker, {
    props: { load: () => Promise.resolve(hops), failed: [], ...props },
  })
  await wrapper.get('button[aria-haspopup="listbox"]').trigger('click')
  await flushPromises()
  return wrapper
}

const options = (w: VueWrapper) =>
  w.findAll('[role="option"]').map((o) => ({
    name: o.find('.truncate').text(),
    note: o.findAll('span')[1]?.text() ?? '',
    disabled: o.attributes('disabled') !== undefined,
  }))

describe('ChannelPicker', () => {
  it('notes the channel in use, the ones that just failed, and why one cannot be reached', async () => {
    const w = await openPicker(
      [
        hop('pa', 'A'),
        hop('pb', 'B'),
        hop('pc', 'C', { available: false, reason: 'machine_unavailable' }),
        hop('pd', 'D', { available: false }),
        hop('pe', 'E'),
      ],
      { current: 'A', failed: ['A', 'B'] }
    )
    expect(options(w)).toEqual([
      { name: 'A', note: '当前', disabled: true },
      { name: 'B', note: '刚失败', disabled: false },
      { name: 'C', note: '电脑离线或客户端过旧', disabled: true },
      { name: 'D', note: '不可用', disabled: true },
      { name: 'E', note: '', disabled: false },
    ])
  })

  it('picking a channel gives its provider id and closes the list', async () => {
    const w = await openPicker([hop('pa', 'A'), hop('pb', 'B')], { current: 'A' })
    await w.findAll('[role="option"]')[1]!.trigger('click')
    expect(w.emitted('pick')).toEqual([['pb']])
    // The list leaves on its transition.
    await vi.waitFor(() => expect(w.find('[role="option"]').exists()).toBe(false))
  })

  it('the channel in use can not be picked', async () => {
    const w = await openPicker([hop('pa', 'A'), hop('pb', 'B')], { current: 'A' })
    await w.findAll('[role="option"]')[0]!.trigger('click')
    expect(w.emitted('pick')).toBeUndefined()
  })

  it('the provider id decides which is in use: names are not unique', async () => {
    const w = await openPicker([hop('p1', '同名'), hop('p2', '同名')], {
      current: '同名',
      currentId: 'p2',
    })
    expect(options(w).map((o) => [o.note, o.disabled])).toEqual([
      ['', false],
      ['当前', true],
    ])
    expect(w.findAll('[role="option"]').map((o) => o.attributes('aria-selected'))).toEqual([
      'false',
      'true',
    ])
  })

  it('with no provider id, the name decides', async () => {
    const w = await openPicker([hop('p1', 'A'), hop('p2', 'B')], { current: 'B' })
    expect(options(w).map((o) => o.note)).toEqual(['', '当前'])
  })

  it('a model with no channels says so', async () => {
    const w = await openPicker([])
    expect(w.text()).toContain('这个模型没有可选的渠道')
  })
})
