import { mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, ref } from 'vue'
import { afterEach, describe, expect, it } from 'vitest'
import RoutingDurationField from './RoutingDurationField.vue'
import {
  ROUTING_POLICY_BOUNDS,
  SLOW_TTFT_PRESETS,
  STICKY_TTL_PRESETS,
  type DurationDraftValue,
} from '@/features/provider/routingPolicy'

let wrapper: VueWrapper | undefined

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

const radioByText = (w: VueWrapper, groupLabel: string, label: string) => {
  const match = w
    .get(`[role="radiogroup"][aria-label="${groupLabel}"]`)
    .findAll('[role="radio"]')
    .find((el) => el.text() === label)
  if (!match) throw new Error(`radio not found: ${groupLabel} / ${label}`)
  return match
}

describe('RoutingDurationField', () => {
  it('initializes preset chips, non-preset custom inputs, and raw invalid drafts', () => {
    wrapper = mount(RoutingDurationField, {
      props: {
        modelValue: 300,
        presets: STICKY_TTL_PRESETS,
        bounds: ROUTING_POLICY_BOUNDS.stickyTtlSec,
        allowMinutes: true,
        groupLabel: '缓存粘性窗口',
        inputLabel: '自定义缓存粘性窗口',
        unitLabel: '缓存粘性窗口单位',
      },
    })
    expect(radioByText(wrapper, '缓存粘性窗口', '5 分钟（默认）').attributes('aria-checked')).toBe(
      'true'
    )
    expect(radioByText(wrapper, '缓存粘性窗口', '自定义').attributes('aria-checked')).toBe('false')
    expect(wrapper.find('input[aria-label="自定义缓存粘性窗口"]').exists()).toBe(false)
    wrapper.unmount()

    wrapper = mount(RoutingDurationField, {
      props: {
        modelValue: 45,
        presets: STICKY_TTL_PRESETS,
        bounds: ROUTING_POLICY_BOUNDS.stickyTtlSec,
        allowMinutes: true,
        groupLabel: '缓存粘性窗口',
        inputLabel: '自定义缓存粘性窗口',
        unitLabel: '缓存粘性窗口单位',
      },
    })
    expect(radioByText(wrapper, '缓存粘性窗口', '自定义').attributes('aria-checked')).toBe('true')
    expect(
      (wrapper.get('input[aria-label="自定义缓存粘性窗口"]').element as HTMLInputElement).value
    ).toBe('45')
    expect(radioByText(wrapper, '缓存粘性窗口单位', '秒').attributes('aria-checked')).toBe('true')
    expect(
      wrapper.get('input[aria-label="自定义缓存粘性窗口"]').attributes('aria-invalid')
    ).toBeUndefined()
    wrapper.unmount()

    wrapper = mount(RoutingDurationField, {
      props: {
        modelValue: 120,
        presets: STICKY_TTL_PRESETS,
        bounds: ROUTING_POLICY_BOUNDS.stickyTtlSec,
        allowMinutes: true,
        groupLabel: '缓存粘性窗口',
        inputLabel: '自定义缓存粘性窗口',
        unitLabel: '缓存粘性窗口单位',
      },
    })
    expect(
      (wrapper.get('input[aria-label="自定义缓存粘性窗口"]').element as HTMLInputElement).value
    ).toBe('2')
    expect(radioByText(wrapper, '缓存粘性窗口单位', '分钟').attributes('aria-checked')).toBe('true')
    wrapper.unmount()

    wrapper = mount(RoutingDurationField, {
      props: {
        modelValue: { raw: '9999', unit: 'min' },
        presets: STICKY_TTL_PRESETS,
        bounds: ROUTING_POLICY_BOUNDS.stickyTtlSec,
        allowMinutes: true,
        groupLabel: '缓存粘性窗口',
        inputLabel: '自定义缓存粘性窗口',
        unitLabel: '缓存粘性窗口单位',
      },
    })
    expect(radioByText(wrapper, '缓存粘性窗口', '自定义').attributes('aria-checked')).toBe('true')
    expect(
      (wrapper.get('input[aria-label="自定义缓存粘性窗口"]').element as HTMLInputElement).value
    ).toBe('9999')
    expect(radioByText(wrapper, '缓存粘性窗口单位', '分钟').attributes('aria-checked')).toBe('true')
    expect(wrapper.get('input[aria-label="自定义缓存粘性窗口"]').attributes('aria-invalid')).toBe(
      'true'
    )
  })

  it('collapses custom editor and selects preset when modelValue updates externally to a preset', async () => {
    wrapper = mount(RoutingDurationField, {
      props: {
        modelValue: { raw: '15', unit: 'sec' },
        presets: STICKY_TTL_PRESETS,
        bounds: ROUTING_POLICY_BOUNDS.stickyTtlSec,
        allowMinutes: true,
        groupLabel: '缓存粘性窗口',
        inputLabel: '自定义缓存粘性窗口',
        unitLabel: '缓存粘性窗口单位',
      },
    })
    expect(wrapper.find('input[aria-label="自定义缓存粘性窗口"]').exists()).toBe(true)
    expect(wrapper.get('input[aria-label="自定义缓存粘性窗口"]').attributes('aria-invalid')).toBe(
      'true'
    )

    await wrapper.setProps({ modelValue: 300 })

    expect(wrapper.find('input[aria-label="自定义缓存粘性窗口"]').exists()).toBe(false)
    expect(radioByText(wrapper, '缓存粘性窗口', '5 分钟（默认）').attributes('aria-checked')).toBe(
      'true'
    )
    expect(radioByText(wrapper, '缓存粘性窗口', '自定义').attributes('aria-checked')).toBe('false')
  })

  it('emits raw drafts on invalid live input, never emits NaN, and keeps custom input open while typing a preset prefix', async () => {
    const model = ref<DurationDraftValue>(25)
    const emitted: DurationDraftValue[] = []

    const Host = defineComponent({
      components: { RoutingDurationField },
      setup() {
        const onUpdate = (v: DurationDraftValue) => {
          emitted.push(v)
          model.value = v
        }
        return {
          model,
          onUpdate,
          presets: SLOW_TTFT_PRESETS,
          bounds: ROUTING_POLICY_BOUNDS.slowTtftSec,
        }
      },
      template: `
        <RoutingDurationField
          :model-value="model"
          :presets="presets"
          :bounds="bounds"
          group-label="慢首字响应阈值"
          input-label="自定义慢首字响应阈值"
          @update:model-value="onUpdate"
        />
      `,
    })
    wrapper = mount(Host)

    const input = wrapper.get('input[aria-label="自定义慢首字响应阈值"]')
    expect((input.element as HTMLInputElement).value).toBe('25')

    await input.setValue('')
    expect(model.value).toEqual({ raw: '' })
    expect(input.attributes('aria-invalid')).toBe('true')

    await input.setValue('12.5')
    expect(model.value).toEqual({ raw: '12.5' })
    expect(input.attributes('aria-invalid')).toBe('true')

    await input.setValue('3')
    expect(model.value).toEqual({ raw: '3' })
    expect(input.attributes('aria-invalid')).toBe('true')

    // Typing "10" (a preset value) while heading to "105" must not collapse the editor mid-typing.
    await input.setValue('10')
    expect(model.value).toBe(10)
    expect(input.attributes('aria-invalid')).toBeUndefined()
    expect(wrapper.find('input[aria-label="自定义慢首字响应阈值"]').exists()).toBe(true)

    await input.setValue('105')
    expect(model.value).toBe(105)
    expect(input.attributes('aria-invalid')).toBeUndefined()

    await radioByText(wrapper, '慢首字响应阈值', '30 秒').trigger('click')
    expect(model.value).toBe(30)
    expect(wrapper.find('input[aria-label="自定义慢首字响应阈值"]').exists()).toBe(false)
    expect(emitted.every((v) => typeof v !== 'number' || !Number.isNaN(v))).toBe(true)
  })

  it('preserves typed unit and text in live mode when switching units or typing a minute multiple in seconds', async () => {
    const model = ref<DurationDraftValue>(300)

    const Host = defineComponent({
      components: { RoutingDurationField },
      setup: () => ({
        model,
        presets: STICKY_TTL_PRESETS,
        bounds: ROUTING_POLICY_BOUNDS.stickyTtlSec,
      }),
      template: `
        <RoutingDurationField
          v-model="model"
          :presets="presets"
          :bounds="bounds"
          allow-minutes
          group-label="缓存粘性窗口"
          input-label="自定义缓存粘性窗口"
          unit-label="缓存粘性窗口单位"
        />
      `,
    })
    wrapper = mount(Host)

    await radioByText(wrapper, '缓存粘性窗口', '自定义').trigger('click')
    const input = wrapper.get('input[aria-label="自定义缓存粘性窗口"]')
    expect((input.element as HTMLInputElement).value).toBe('5')
    expect(radioByText(wrapper, '缓存粘性窗口单位', '分钟').attributes('aria-checked')).toBe('true')

    await input.setValue('9999')
    expect(model.value).toEqual({ raw: '9999', unit: 'min' })
    expect(input.attributes('aria-invalid')).toBe('true')

    await radioByText(wrapper, '缓存粘性窗口单位', '秒').trigger('click')
    expect(model.value).toEqual({ raw: '599940', unit: 'sec' })

    // Typing "120" in seconds stays in seconds rather than flipping to "2" minutes mid-typing.
    await input.setValue('120')
    expect(model.value).toBe(120)
    expect((input.element as HTMLInputElement).value).toBe('120')
    expect(radioByText(wrapper, '缓存粘性窗口单位', '秒').attributes('aria-checked')).toBe('true')
  })

  it('offers minutes only for whole minutes, so a unit switch never changes the value', async () => {
    // The parent's draft: every emitted value becomes the model, as in live mode.
    const emitted: DurationDraftValue[] = []
    const w = mount(RoutingDurationField, {
      props: {
        modelValue: 90,
        presets: STICKY_TTL_PRESETS,
        bounds: ROUTING_POLICY_BOUNDS.stickyTtlSec,
        allowMinutes: true,
        groupLabel: '缓存粘性窗口',
        inputLabel: '自定义缓存粘性窗口',
        unitLabel: '缓存粘性窗口单位',
        'onUpdate:modelValue': (v: DurationDraftValue) => {
          emitted.push(v)
          void wrapper?.setProps({ modelValue: v })
        },
      },
    })
    wrapper = w
    const input = w.get('input[aria-label="自定义缓存粘性窗口"]')
    const text = () => (input.element as HTMLInputElement).value
    const unitRadio = (label: string) => radioByText(w, '缓存粘性窗口单位', label)
    const unitIs = (label: string) => unitRadio(label).attributes('aria-checked') === 'true'

    // 90 s is no whole number of minutes: 分钟 stays in place but cannot be chosen.
    expect(text()).toBe('90')
    expect(unitIs('秒')).toBe(true)
    expect(unitRadio('分钟').attributes('disabled')).toBeDefined()
    // Only 分钟 is veiled; 秒 stays the live choice.
    expect(unitRadio('秒').attributes('disabled')).toBeUndefined()
    await unitRadio('分钟').trigger('click')
    expect(unitIs('秒')).toBe(true)
    expect(text()).toBe('90')
    expect(emitted).toEqual([])

    // A whole number of minutes converts exactly both ways and changes nothing.
    await input.setValue('120')
    expect(emitted).toEqual([120])
    expect(unitRadio('分钟').attributes('disabled')).toBeUndefined()
    await unitRadio('分钟').trigger('click')
    expect(unitIs('分钟')).toBe(true)
    expect(text()).toBe('2')
    await unitRadio('秒').trigger('click')
    expect(unitIs('秒')).toBe(true)
    expect(text()).toBe('120')
    expect(emitted).toEqual([120])
    expect(w.props('modelValue')).toBe(120)

    // Typing seconds that are not whole minutes takes the switch away again.
    await input.setValue('150')
    expect(unitRadio('分钟').attributes('disabled')).toBeDefined()
    expect(emitted).toEqual([120, 150])
  })

  it('disables minutes for fractional, negative, and zero seconds while keeping empty input switchable', async () => {
    const w = mount(RoutingDurationField, {
      props: {
        modelValue: 90,
        presets: STICKY_TTL_PRESETS,
        bounds: ROUTING_POLICY_BOUNDS.stickyTtlSec,
        allowMinutes: true,
        groupLabel: '缓存粘性窗口',
        inputLabel: '自定义缓存粘性窗口',
        unitLabel: '缓存粘性窗口单位',
      },
    })
    wrapper = w
    const input = w.get('input[aria-label="自定义缓存粘性窗口"]')
    const unitRadio = (label: string) => radioByText(w, '缓存粘性窗口单位', label)

    for (const invalid of ['90.5', '-30', '0']) {
      await input.setValue(invalid)
      expect(unitRadio('分钟').attributes('disabled')).toBeDefined()
      await unitRadio('分钟').trigger('click')
      expect(unitRadio('秒').attributes('aria-checked')).toBe('true')
    }

    await input.setValue('')
    expect(unitRadio('分钟').attributes('disabled')).toBeUndefined()

    await input.setValue('120')
    expect(unitRadio('分钟').attributes('disabled')).toBeUndefined()
    await unitRadio('分钟').trigger('click')
    expect(unitRadio('分钟').attributes('aria-checked')).toBe('true')
    expect((input.element as HTMLInputElement).value).toBe('2')
  })

  it('applies the value the field shows in applyMode, with or without a unit switch', async () => {
    const w = mount(RoutingDurationField, {
      props: {
        modelValue: 90,
        presets: STICKY_TTL_PRESETS,
        bounds: ROUTING_POLICY_BOUNDS.stickyTtlSec,
        allowMinutes: true,
        applyMode: true,
        label: '缓存粘性窗口',
        groupLabel: '缓存粘性窗口',
        inputLabel: '自定义缓存粘性窗口',
        unitLabel: '缓存粘性窗口单位',
      },
    })
    wrapper = w
    const input = w.get('input[aria-label="自定义缓存粘性窗口"]')
    const text = () => (input.element as HTMLInputElement).value
    const unitRadio = (label: string) => radioByText(w, '缓存粘性窗口单位', label)
    const apply = () =>
      w
        .findAll('button')
        .find((b) => b.text() === '应用')
        ?.trigger('click')

    expect(unitRadio('分钟').attributes('disabled')).toBeDefined()
    await unitRadio('分钟').trigger('click')
    expect(text()).toBe('90')
    expect(w.emitted('update:modelValue')).toBeUndefined()
    await apply()
    expect(w.emitted('update:modelValue')).toEqual([[90]])

    await input.setValue('120')
    await unitRadio('分钟').trigger('click')
    expect(text()).toBe('2')
    await unitRadio('秒').trigger('click')
    expect(text()).toBe('120')
    await unitRadio('分钟').trigger('click')
    expect(w.emitted('update:modelValue')).toEqual([[90]])
    await apply()
    expect(w.emitted('update:modelValue')).toEqual([[90], [120]])
  })

  it('waits for explicit apply in applyMode and emits raw draft on invalid apply', async () => {
    wrapper = mount(RoutingDurationField, {
      props: {
        modelValue: 300,
        presets: STICKY_TTL_PRESETS,
        bounds: ROUTING_POLICY_BOUNDS.stickyTtlSec,
        allowMinutes: true,
        applyMode: true,
        label: '缓存粘性窗口',
        groupLabel: '缓存粘性窗口',
        inputLabel: '自定义缓存粘性窗口',
        unitLabel: '缓存粘性窗口单位',
      },
    })

    await radioByText(wrapper, '缓存粘性窗口', '自定义').trigger('click')
    await radioByText(wrapper, '缓存粘性窗口单位', '秒').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()

    const input = wrapper.get('input[aria-label="自定义缓存粘性窗口"]')
    await input.setValue('15')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()

    const applyButton = wrapper.findAll('button').find((b) => b.text() === '应用')
    expect(applyButton).toBeDefined()
    await applyButton?.trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([[{ raw: '15', unit: 'sec' }]])
    expect(input.attributes('aria-invalid')).toBe('true')

    await input.setValue('45')
    expect(input.attributes('aria-invalid')).toBeUndefined()
    expect(wrapper.emitted('update:modelValue')).toHaveLength(1)

    await input.trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('update:modelValue')).toEqual([[{ raw: '15', unit: 'sec' }], [45]])
  })
})
