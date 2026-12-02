import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import ImageParamsControl from './ImageParamsControl.vue'
import type { ImageCapabilities, ImageParams } from '@/shared/models/imageCapabilities'

let wrapper: VueWrapper | undefined
afterEach(() => wrapper?.unmount())

function mountControl(
  capabilities: ImageCapabilities,
  initial: ImageParams = {},
  modelName = 'GPT Image'
) {
  let latest: ImageParams = initial
  wrapper = mount(ImageParamsControl, {
    attachTo: document.body,
    props: {
      capabilities,
      modelName,
      modelValue: initial,
      open: false,
      'onUpdate:modelValue': (modelValue: ImageParams) => {
        latest = modelValue
        void wrapper?.setProps({ modelValue })
      },
      'onUpdate:open': (open: boolean) => void wrapper?.setProps({ open }),
    },
  })
  return { w: wrapper, current: () => latest }
}

describe('ImageParamsControl', () => {
  it('renders only dimensions declared by the model plus auto options and caps max_n at 4', async () => {
    const { w } = mountControl({
      aspect_ratios: ['1:1', '16:9'],
      max_n: 8,
      backgrounds: ['opaque', 'transparent'],
    })

    const trigger = w.get('[data-testid="image-params"]')
    expect(trigger.attributes('aria-label')).toBe('画图参数：自动')

    await trigger.trigger('click')
    expect(w.find('[data-testid="image-params-popover"]').exists()).toBe(true)

    expect(w.find('[aria-label="画面比例"]').exists()).toBe(true)
    expect(w.find('[aria-label="生成数量"]').exists()).toBe(true)
    expect(w.find('[aria-label="背景"]').exists()).toBe(true)
    expect(w.find('[aria-label="分辨率"]').exists()).toBe(false)
    expect(w.find('[aria-label="画质"]').exists()).toBe(false)

    // Capped at 4 even when model declares max_n: 8 -> auto + 1..4 = 5 radios
    const countRadios = w.get('[role="radiogroup"][aria-label="数量"]').findAll('[role="radio"]')
    expect(countRadios.map((r) => r.text())).toEqual(['自动', '1 张', '2 张', '3 张', '4 张'])
  })

  it('updates modelValue when options are selected and resets back to auto', async () => {
    const { w, current } = mountControl({
      aspect_ratios: ['1:1', '16:9'],
      resolutions: ['1K', '2K'],
      qualities: ['medium', 'high'],
      backgrounds: ['opaque', 'transparent'],
      max_n: 2,
    })

    const trigger = w.get('[data-testid="image-params"]')
    await trigger.trigger('click')

    const ratioButtons = w.get('[role="radiogroup"][aria-label="比例"]').findAll('[role="radio"]')
    await ratioButtons.find((b) => b.text() === '16:9')?.trigger('click')

    const bgButtons = w.get('[role="radiogroup"][aria-label="背景"]').findAll('[role="radio"]')
    await bgButtons.find((b) => b.text() === '透明')?.trigger('click')

    expect(current()).toEqual({
      aspect_ratio: '16:9',
      background: 'transparent',
    })
    expect(trigger.attributes('aria-label')).toBe('画图参数：16:9 · 透明')

    const resetBtn = w.get('[data-testid="image-params-reset"]')
    expect(resetBtn.attributes('disabled')).toBeUndefined()
    ;(resetBtn.element as HTMLElement).focus()
    await resetBtn.trigger('click')
    expect(current()).toEqual({})
    expect(trigger.attributes('aria-label')).toBe('画图参数：自动')
    // The reset button disables itself, so focus moves into the card, and Esc still returns it.
    await flushPromises()
    expect(resetBtn.attributes('disabled')).toBeDefined()
    const popover = w.get('[data-testid="image-params-popover"]').element
    expect(popover.contains(document.activeElement)).toBe(true)
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
    await flushPromises()
    expect(document.activeElement).toBe(trigger.element)
  })

  it('closes on Escape and returns focus to the trigger button', async () => {
    const { w } = mountControl({ aspect_ratios: ['1:1', '4:3'] })
    const trigger = w.get('[data-testid="image-params"]')
    await trigger.trigger('click')
    expect(w.find('[data-testid="image-params-popover"]').exists()).toBe(true)

    const radio = w.get('[role="radio"]')
    ;(radio.element as HTMLElement).focus()
    const esc = new KeyboardEvent('keydown', { key: 'Escape', cancelable: true })
    document.dispatchEvent(esc)
    await flushPromises()

    expect(esc.defaultPrevented).toBe(true)
    // The popover leaves through its transition; the trigger reports it closed at once.
    expect(trigger.attributes('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(trigger.element)
  })
})
