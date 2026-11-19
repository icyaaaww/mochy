import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import RunActivityVerb from './RunActivityVerb.vue'

describe('activity verb reel', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('keeps the outgoing word until the reel finishes and drains only the latest queued word', async () => {
    const wrapper = mount(RunActivityVerb, { props: { value: '吃白饭' } })
    try {
      await wrapper.setProps({ value: '偷吃token' })
      await vi.advanceTimersByTimeAsync(0)
      expect(wrapper.attributes('data-current')).toBe('吃白饭')
      expect(wrapper.attributes('data-incoming')).toBe('偷吃token')
      await wrapper.setProps({ value: '1kb大脑思考中' })
      await wrapper.setProps({ value: '手撕代码' })
      expect(wrapper.attributes('data-incoming')).toBe('偷吃token')
      await wrapper.get('.run-verb-track').trigger('animationend')
      await vi.advanceTimersByTimeAsync(0)
      expect(wrapper.attributes('data-current')).toBe('偷吃token')
      expect(wrapper.attributes('data-incoming')).toBe('手撕代码')
      await wrapper.get('.run-verb-track').trigger('animationend')
      expect(wrapper.attributes('data-current')).toBe('手撕代码')
      expect(wrapper.find('.is-flipping').exists()).toBe(false)
      expect(vi.getTimerCount()).toBe(0)
    } finally {
      wrapper.unmount()
    }
  })

  it('settles without animation events and cancels pending work when unmounted', async () => {
    const wrapper = mount(RunActivityVerb, { props: { value: '吃白饭' } })
    await wrapper.setProps({ value: '攻击你的余额' })
    await vi.advanceTimersByTimeAsync(500)
    expect(wrapper.attributes('data-current')).toBe('攻击你的余额')
    await wrapper.setProps({ value: '吃白饭' })
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(0)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('commits directly when reduced motion is enabled', async () => {
    vi.spyOn(window, 'matchMedia').mockReturnValue({
      matches: true,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    } as unknown as MediaQueryList)
    const wrapper = mount(RunActivityVerb, { props: { value: '吃白饭' } })
    try {
      await wrapper.setProps({ value: '偷吃token' })
      await vi.advanceTimersByTimeAsync(0)
      expect(wrapper.attributes('data-current')).toBe('偷吃token')
      expect(wrapper.find('.is-flipping').exists()).toBe(false)
      expect(vi.getTimerCount()).toBe(0)
    } finally {
      wrapper.unmount()
    }
  })
})
