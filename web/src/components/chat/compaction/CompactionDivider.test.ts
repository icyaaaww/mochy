import { defineComponent, h, provide, ref } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import CompactionDivider from './CompactionDivider.vue'
import { detachFromBottomKey } from '../messageBubble/useStickToBottom'
import { provideRetainedStateStore } from '../retainedState'

describe('CompactionDivider', () => {
  it('renders a non-clickable working state while compacting', () => {
    const wrapper = mount(CompactionDivider, {
      props: { state: 'compacting', summary: 'ignored while compacting' },
    })
    const root = wrapper.get('[data-testid="compaction-divider"]')
    expect(root.attributes('data-divider-state')).toBe('compacting')
    expect(root.text()).toContain('正在压缩中')
    expect(wrapper.find('[data-testid="compaction-divider-toggle"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="compaction-summary-panel"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('renders a static non-clickable separator when completed without a summary', () => {
    const wrapper = mount(CompactionDivider, {
      props: { state: 'completed', summary: '   ' },
    })
    const root = wrapper.get('[data-testid="compaction-divider"]')
    expect(root.attributes('data-divider-state')).toBe('completed')
    expect(root.text()).toContain('上下文已压缩')
    expect(wrapper.find('[data-testid="compaction-divider-toggle"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="compaction-summary-panel"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('toggles the summary panel when completed with summary and detaches from bottom on open', async () => {
    const detach = vi.fn()
    const wrapper = mount(CompactionDivider, {
      props: { state: 'completed', summary: 'Prior summary text\nLine 2' },
      global: {
        provide: {
          [detachFromBottomKey as symbol]: detach,
        },
      },
    })
    const toggle = wrapper.get('[data-testid="compaction-divider-toggle"]')
    const panel = wrapper.get('[data-testid="compaction-summary-panel"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(toggle.attributes('aria-controls')).toBe(panel.attributes('id'))
    expect(panel.attributes('inert')).toBeDefined()
    expect(panel.element.textContent).toBe('Prior summary text\nLine 2')

    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect(panel.attributes('inert')).toBeUndefined()
    expect(detach).toHaveBeenCalledOnce()

    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(panel.attributes('inert')).toBeDefined()
    expect(detach).toHaveBeenCalledOnce()
    wrapper.unmount()
  })

  it('promotes in-place from compacting to expandable completed state', async () => {
    const wrapper = mount(CompactionDivider, {
      props: { state: 'compacting' },
    })
    expect(wrapper.find('[data-testid="compaction-divider-toggle"]').exists()).toBe(false)

    await wrapper.setProps({ state: 'completed', summary: 'Committed summary' })
    const toggle = wrapper.get('[data-testid="compaction-divider-toggle"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    await toggle.trigger('click')
    expect(wrapper.get('[data-testid="compaction-summary-panel"]').text()).toBe('Committed summary')
    wrapper.unmount()
  })

  it('retains open state across virtualizer unmount and remount via rowKey', async () => {
    const mounted = ref(true)
    const Host = defineComponent({
      setup() {
        provideRetainedStateStore()
        provide(detachFromBottomKey, () => {})
        return () =>
          mounted.value
            ? h(CompactionDivider, {
                state: 'completed',
                summary: 'Retained summary',
                rowKey: 'row-42',
              })
            : null
      },
    })
    const wrapper = mount(Host)
    await wrapper.get('[data-testid="compaction-divider-toggle"]').trigger('click')
    expect(
      wrapper.get('[data-testid="compaction-divider-toggle"]').attributes('aria-expanded')
    ).toBe('true')

    mounted.value = false
    await wrapper.vm.$nextTick()
    expect(wrapper.find('[data-testid="compaction-divider"]').exists()).toBe(false)

    mounted.value = true
    await wrapper.vm.$nextTick()
    expect(
      wrapper.get('[data-testid="compaction-divider-toggle"]').attributes('aria-expanded')
    ).toBe('true')
    wrapper.unmount()
  })
})
