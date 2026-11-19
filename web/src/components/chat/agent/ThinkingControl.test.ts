import { mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ThinkingControl from './ThinkingControl.vue'
import { Lightbulb, LightbulbAuto, LightbulbOff } from '@/shared/icons'
import type { ThinkingLevel } from '@/features/agent/thinking'

let wrapper: VueWrapper | undefined
beforeEach(() => {
  HTMLElement.prototype.setPointerCapture = vi.fn()
})
afterEach(() => wrapper?.unmount())

function mountControl(
  props: Partial<{ modelValue: ThinkingLevel; supported: ThinkingLevel[]; modelName: string }> = {}
) {
  wrapper = mount(ThinkingControl, {
    attachTo: document.body,
    props: {
      modelValue: 'high' as ThinkingLevel,
      modelName: 'Claude Opus 5.5',
      open: false,
      'onUpdate:modelValue': (modelValue: ThinkingLevel) => wrapper!.setProps({ modelValue }),
      'onUpdate:open': (open: boolean) => wrapper!.setProps({ open }),
      ...props,
    },
  })
  return wrapper
}
const button = (w: VueWrapper) => w.get('[data-testid="thinking"]')
const isOpen = (w: VueWrapper) => button(w).attributes('aria-expanded') === 'true'
const openSlider = (w: VueWrapper) => button(w).trigger('click')

describe('ThinkingControl button', () => {
  it('the lightbulb reads the level: grey and struck through off, blue thinking, violet at the top', async () => {
    const w = mountControl({ modelValue: 'off' })
    expect(button(w).findComponent(LightbulbOff).exists()).toBe(true)
    expect(button(w).classes()).toContain('is-off')
    expect(button(w).attributes('aria-label')).toBe('思考强度：off')
    for (const level of ['low', 'medium', 'high', 'xhigh'] as const) {
      await w.setProps({ modelValue: level })
      expect(button(w).findComponent(Lightbulb).exists()).toBe(true)
      expect(button(w).classes()).not.toContain('is-off')
      expect(button(w).classes()).not.toContain('is-top')
    }
    await w.setProps({ modelValue: 'max' })
    expect(button(w).classes()).toContain('is-top')
    expect(button(w).attributes('aria-label')).toBe('思考强度：max')
    // A model whose strongest is high is at its top there.
    await w.setProps({ modelValue: 'high', supported: ['off', 'low', 'medium', 'high'] })
    expect(button(w).classes()).toContain('is-top')
    expect(button(w).attributes('aria-label')).toBe('思考强度：high')
  })

  it('a model with no thinking setting shows a grey lightbulb that says so', async () => {
    const w = mountControl({ modelValue: 'max', supported: [] })
    expect(button(w).classes()).toContain('is-unsupported')
    expect(button(w).classes()).not.toContain('is-top')
    expect(button(w).attributes('aria-label')).toBe('思考强度：当前模型不可调')
  })

  it('a click toggles the slider; nothing else is in it', async () => {
    const w = mountControl()
    expect(w.find('[data-testid="thinking-slider"]').exists()).toBe(false)
    await openSlider(w)
    expect(isOpen(w)).toBe(true)
    expect(w.find('[data-testid="thinking-slider"]').exists()).toBe(true)
    expect(w.find('[data-model]').exists()).toBe(false)
    await openSlider(w)
    expect(isOpen(w)).toBe(false)
  })

  it('from the keyboard it opens with the track focused; Escape hands focus back', async () => {
    const w = mountControl()
    button(w).element.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 0 }))
    await w.vm.$nextTick()
    await w.vm.$nextTick()
    expect(document.activeElement).toBe(w.get('[data-testid="thinking-slider"]').element)
    const closing = new KeyboardEvent('keydown', { key: 'Escape', cancelable: true })
    document.dispatchEvent(closing)
    // Consumed: closing the slider is not the first press of the double-Esc stop.
    expect(closing.defaultPrevented).toBe(true)
    await w.vm.$nextTick()
    expect(isOpen(w)).toBe(false)
    expect(document.activeElement).toBe(button(w).element)
    const idle = new KeyboardEvent('keydown', { key: 'Escape', cancelable: true })
    document.dispatchEvent(idle)
    expect(idle.defaultPrevented).toBe(false)
  })

  it.each([
    // [screen width, control's left, button's left] -> card's left on screen
    ['centred over the button where there is room', 900, 500, 500, 500 + 16 - 128],
    ['kept off the right edge', 390, 330, 330, 390 - 14 - 256],
    ['kept off the left edge', 390, 10, 10, 14],
  ] as const)('the card stands %s', async (_, screen, control, buttonLeft, cardLeft) => {
    vi.stubGlobal('innerWidth', screen)
    const rect = (left: number, width: number) =>
      ({ left, width, right: left + width, top: 0, bottom: 0, height: 0 }) as DOMRect
    const w = mountControl()
    w.element.getBoundingClientRect = () => rect(control, 32)
    button(w).element.getBoundingClientRect = () => rect(buttonLeft, 32)
    const proto = HTMLElement.prototype.getBoundingClientRect
    HTMLElement.prototype.getBoundingClientRect = function () {
      return this.classList.contains('thinking-popover') ? rect(0, 256) : proto.call(this)
    }
    try {
      await openSlider(w)
      await w.vm.$nextTick()
      const left = parseFloat((w.get('.thinking-popover').element as HTMLElement).style.left)
      expect(control + left).toBe(cardLeft)
      // It follows a resize while open: on a 320px screen it sits on the right gutter.
      vi.stubGlobal('innerWidth', 320)
      window.dispatchEvent(new Event('resize'))
      const after = parseFloat((w.get('.thinking-popover').element as HTMLElement).style.left)
      expect(control + after).toBe(Math.max(14, Math.min(cardLeft, 320 - 14 - 256)))
    } finally {
      HTMLElement.prototype.getBoundingClientRect = proto
      vi.unstubAllGlobals()
    }
  })

  it('an outside click closes it; a click inside does not', async () => {
    const w = mountControl()
    await openSlider(w)
    await w.get('.thinking-head').trigger('click')
    expect(isOpen(w)).toBe(true)
    document.body.click()
    await w.vm.$nextTick()
    expect(isOpen(w)).toBe(false)
  })
})

describe('ThinkingControl slider', () => {
  const slider = (w: VueWrapper) => w.get('[data-testid="thinking-slider"]')
  const title = (w: VueWrapper) => w.get('[data-testid="thinking-title"]').text()
  const chosen = (w: VueWrapper) => w.emitted('update:modelValue')?.map(([level]) => level)
  // jsdom lays nothing out: a 268px track, 28px high, so of the seven levels every model
  // may take, notch i sits at 14 + i * 40px.
  function layOut(w: VueWrapper) {
    slider(w).element.getBoundingClientRect = () =>
      ({ left: 0, top: 0, width: 268, height: 28, right: 268, bottom: 28 }) as DOMRect
  }
  async function press(w: VueWrapper, type: string, clientX: number) {
    slider(w).element.dispatchEvent(new MouseEvent(type, { bubbles: true, clientX, button: 0 }))
    await w.vm.$nextTick()
  }
  const at = (notch: number) => 14 + notch * 40
  const sparks = (w: VueWrapper) => Number(w.get('[data-sparks]').attributes('data-sparks'))

  it('the card heads with the bulb, the level over the model name, and the reset', async () => {
    const w = mountControl({ modelValue: 'medium' })
    await openSlider(w)
    const head = w.get('.thinking-head')
    expect(head.element.children[0]!.classList).toContain('thinking-icon')
    expect(head.get('.thinking-title').text()).toBe('mediumClaude Opus 5.5')
    expect(w.get('[data-testid="thinking-model"]').text()).toBe('Claude Opus 5.5')
    expect(head.element.children[2]!).toBe(w.get('[data-testid="thinking-reset"]').element)
    expect(head.findComponent(Lightbulb).exists()).toBe(true)
    await w.setProps({ modelValue: 'off' })
    expect(head.findComponent(LightbulbOff).exists()).toBe(true)
  })

  it('always has a thumb, at the chosen level', async () => {
    const w = mountControl()
    await openSlider(w)
    expect(w.find('.thinking-thumb').exists()).toBe(true)
    expect(slider(w).attributes('aria-valuenow')).toBe('4')
    expect(title(w)).toBe('high')
  })

  it("names a model's own levels by their words, as they are sent", async () => {
    const w = mountControl({ modelValue: 'deep', supported: ['off', 'lite', 'deep'] })
    await openSlider(w)
    expect(title(w)).toBe('deep')
    expect(w.findAll('.thinking-notch').map((n) => n.attributes('data-level'))).toEqual([
      'off',
      'lite',
      'deep',
    ])
    expect(slider(w).attributes('aria-valuetext')).toBe('deep')
    expect(button(w).attributes('aria-label')).toBe('思考强度：deep')
  })

  it('the reset goes back to the default level, and rests while already there', async () => {
    const w = mountControl({ modelValue: 'max' })
    await openSlider(w)
    const reset = () => w.get('[data-testid="thinking-reset"]')
    expect(reset().attributes('aria-label')).toBe('恢复默认档位（high）')
    expect(reset().attributes('disabled')).toBeUndefined()
    await reset().trigger('click')
    expect(chosen(w)).toEqual(['high'])
    expect(title(w)).toBe('high')
    expect(reset().attributes('disabled')).toBeDefined()
    // Still open: the reset is a choice like any other.
    expect(isOpen(w)).toBe(true)
  })

  it('the reset goes to the model’s nearest to high when its ladder has no high', async () => {
    // medium and xhigh are both a step from high: the tie goes to the stronger.
    const w = mountControl({ modelValue: 'off', supported: ['off', 'medium', 'xhigh', 'max'] })
    await openSlider(w)
    const reset = () => w.get('[data-testid="thinking-reset"]')
    expect(reset().attributes('aria-label')).toBe('恢复默认档位（xhigh）')
    await reset().trigger('click')
    expect(chosen(w)).toEqual(['xhigh'])
    expect(reset().attributes('disabled')).toBeDefined()
  })

  it('the reset rests while the level shown already is its target', async () => {
    // Stored xhigh on a ladder topped by high is high: already the target.
    const w = mountControl({ modelValue: 'xhigh', supported: ['off', 'low', 'medium', 'high'] })
    await openSlider(w)
    expect(w.get('[data-testid="thinking-reset"]').attributes('disabled')).toBeDefined()
  })

  it('the off title is grey, like the bulb; a level that thinks is not', async () => {
    const w = mountControl({ modelValue: 'off' })
    await openSlider(w)
    const strong = () => w.get('[data-testid="thinking-title"]')
    expect(strong().classes()).toContain('is-off')
    await w.setProps({ modelValue: 'low' })
    expect(strong().classes()).not.toContain('is-off')
    // Under auto resting on off, the title is auto's, not grey.
    await w.setProps({ modelValue: 'off' })
    await w.get('[data-testid="thinking-auto"]').trigger('click')
    expect(strong().classes()).not.toContain('is-off')
  })

  it('a stored level the model lacks shows as its nearest, with nothing said, and steps from there', async () => {
    const w = mountControl({ modelValue: 'xhigh', supported: ['off', 'low', 'medium', 'high'] })
    await openSlider(w)
    expect(title(w)).toBe('high')
    expect(w.get('[data-testid="thinking-model"]').text()).toBe('Claude Opus 5.5')
    expect(slider(w).attributes('aria-valuenow')).toBe('3')
    expect(slider(w).attributes('aria-valuetext')).toBe('high')
    expect(button(w).attributes('aria-label')).toBe('思考强度：high')
    await slider(w).trigger('keydown', { key: 'ArrowLeft' })
    expect(chosen(w)).toEqual(['medium'])
  })

  it('a word of another ladder shows as the model’s nearest to high', async () => {
    const w = mountControl({ modelValue: 'deep', supported: ['off', 'low', 'medium'] })
    await openSlider(w)
    expect(title(w)).toBe('medium')
    expect(w.get('[data-testid="thinking-model"]').text()).toBe('Claude Opus 5.5')
  })

  it('a press lands on the notch under it, a drag follows it', async () => {
    const w = mountControl()
    await openSlider(w)
    layOut(w)
    await press(w, 'pointerdown', at(1))
    await press(w, 'pointermove', at(3) + 6)
    await press(w, 'pointermove', at(6) + 30)
    await press(w, 'pointerup', at(6) + 30)
    // Moving after the release chooses nothing.
    await press(w, 'pointermove', at(0))
    expect(chosen(w)).toEqual(['minimal', 'medium', 'max'])
    expect(slider(w).attributes('aria-valuetext')).toBe('max')
    expect(slider(w).attributes('aria-valuenow')).toBe('6')
    // Choosing never closes it.
    expect(isOpen(w)).toBe(true)
  })

  it("lays the model's own levels evenly end to end, its strongest at the right", async () => {
    const places = (w: VueWrapper) =>
      w
        .findAll('.thinking-notch')
        .map((n) => [
          n.attributes('data-level'),
          Number((n.element as HTMLElement).style.getPropertyValue('--notch')),
        ])
    const w = mountControl({
      modelValue: 'max',
      supported: ['off', 'low', 'medium', 'high'],
    })
    await openSlider(w)
    expect(places(w)).toEqual([
      ['off', 0],
      ['low', 1 / 3],
      ['medium', 2 / 3],
      ['high', 1],
    ])
    // Its strongest is at the right end, so its thumb sits there like Ultra's would.
    expect(slider(w).attributes('style')).toContain('--thinking-at: 1')
    expect(slider(w).attributes('aria-valuemax')).toBe('3')
    await w.setProps({ supported: ['off', 'high'] })
    expect(places(w)).toEqual([
      ['off', 0],
      ['high', 1],
    ])
    await w.setProps({ supported: ['low', 'medium', 'high', 'xhigh', 'max'] })
    expect(places(w).map(([, at]) => at)).toEqual([0, 0.25, 0.5, 0.75, 1])
  })

  it("a press lands on the nearest of the model's own notches", async () => {
    const w = mountControl({ supported: ['off', 'low', 'medium', 'high'] })
    await openSlider(w)
    layOut(w)
    // Four notches over the same 240px run: 0, 80, 160, 240.
    await press(w, 'pointerdown', 14 + 70)
    await press(w, 'pointerup', 14 + 70)
    await press(w, 'pointerdown', 14 + 240)
    await press(w, 'pointerup', 14 + 240)
    await press(w, 'pointerdown', 14)
    await press(w, 'pointerup', 14)
    expect(chosen(w)).toEqual(['low', 'high', 'off'])
  })

  it('shows the level the chosen model answers with, keeping the choice', async () => {
    const w = mountControl({
      modelValue: 'max',
      supported: ['off', 'low', 'medium', 'high'],
    })
    await openSlider(w)
    expect(title(w)).toBe('high')
    await w.setProps({ supported: ['low', 'medium', 'high', 'xhigh', 'max'] })
    expect(title(w)).toBe('max')
    expect(chosen(w)).toBeUndefined()
  })

  it('arrows step through the levels the model takes', async () => {
    const w = mountControl({ supported: ['low', 'medium', 'high', 'xhigh', 'max'] })
    await openSlider(w)
    await slider(w).trigger('keydown', { key: 'ArrowRight' })
    await slider(w).trigger('keydown', { key: 'End' })
    await slider(w).trigger('keydown', { key: 'ArrowLeft' })
    await slider(w).trigger('keydown', { key: 'Home' })
    // Past the lightest there is nowhere to go: nothing changes.
    await slider(w).trigger('keydown', { key: 'ArrowLeft' })
    expect(chosen(w)).toEqual(['xhigh', 'max', 'xhigh', 'low'])
  })

  it('a model with no thinking setting keeps the thumb where it was, out of reach', async () => {
    const w = mountControl({ modelValue: 'medium', supported: [] })
    await openSlider(w)
    layOut(w)
    expect(title(w)).toBe('medium')
    expect(w.get('[data-testid="thinking-title"]').classes()).toContain('is-off')
    expect(w.text()).toContain('当前模型不支持调整思考')
    expect(w.get('[data-testid="thinking-reset"]').attributes('disabled')).toBeDefined()
    expect(slider(w).attributes('aria-disabled')).toBe('true')
    expect(slider(w).attributes('tabindex')).toBe('-1')
    expect(slider(w).attributes('aria-valuenow')).toBe('3')
    expect(w.find('.thinking-thumb').exists()).toBe(true)
    await press(w, 'pointerdown', at(6))
    await slider(w).trigger('keydown', { key: 'ArrowRight' })
    expect(chosen(w)).toBeUndefined()
  })

  it('sparks go by place on the track: more further right, the most at any strongest level', async () => {
    const w = mountControl({ modelValue: 'off' })
    await openSlider(w)
    const counts: number[] = []
    for (const level of ['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'] as const) {
      await w.setProps({ modelValue: level })
      counts.push(sparks(w))
    }
    expect(counts[0]).toBe(0)
    counts.slice(1).forEach((n, i) => expect(n).toBeGreaterThan(counts[i]!))
    const most = counts.at(-1)!
    // A model whose strongest is high, or a switch, streams as many as Ultra at its right end.
    await w.setProps({ modelValue: 'high', supported: ['off', 'low', 'medium', 'high'] })
    expect(sparks(w)).toBe(most)
    await w.setProps({ supported: ['off', 'high'] })
    expect(sparks(w)).toBe(most)
    // The lightest a model can do, at the left end, still streams a few unless it is off.
    await w.setProps({
      modelValue: 'low',
      supported: ['low', 'medium', 'high', 'xhigh', 'max'],
    })
    expect(sparks(w)).toBeGreaterThan(0)
    expect(sparks(w)).toBeLessThan(counts[1]!)
    // A model with no levels: the grey track is still.
    await w.setProps({ supported: [] })
    expect(sparks(w)).toBe(0)
  })

  it('violet only at the right end: any model at its strongest, blue everywhere else', async () => {
    const violet = () => {
      const title = w.get('[data-testid="thinking-title"]').classes().includes('is-ultra')
      // The fill and the level read the same.
      expect(slider(w).classes().includes('is-top')).toBe(title)
      return title
    }
    const w = mountControl({ modelValue: 'high' })
    await openSlider(w)
    for (const level of ['low', 'medium', 'high', 'xhigh'] as const) {
      await w.setProps({ modelValue: level })
      expect(violet()).toBe(false)
    }
    await w.setProps({ modelValue: 'max' })
    expect(violet()).toBe(true)
    // Gemini's high, Qwen's high: their right ends.
    await w.setProps({ modelValue: 'high', supported: ['off', 'low', 'medium', 'high'] })
    expect(violet()).toBe(true)
    await w.setProps({ supported: ['off', 'high'] })
    expect(violet()).toBe(true)
    await w.setProps({ modelValue: 'off' })
    expect(violet()).toBe(false)
    await w.setProps({ modelValue: 'max', supported: [] })
    expect(violet()).toBe(false)
  })

  it('a press on the track never starts a text selection', async () => {
    const w = mountControl()
    await openSlider(w)
    layOut(w)
    const down = new MouseEvent('pointerdown', {
      bubbles: true,
      cancelable: true,
      clientX: at(2),
      button: 0,
    })
    slider(w).element.dispatchEvent(down)
    expect(down.defaultPrevented).toBe(true)
    // It still takes focus, for the arrows.
    expect(document.activeElement).toBe(slider(w).element)
  })

  it('a press on a track that cannot move starts no text selection either', async () => {
    const w = mountControl({ supported: [] })
    await openSlider(w)
    layOut(w)
    const down = new MouseEvent('pointerdown', {
      bubbles: true,
      cancelable: true,
      clientX: at(3),
      button: 0,
    })
    slider(w).element.dispatchEvent(down)
    expect(down.defaultPrevented).toBe(true)
    expect(chosen(w)).toBeUndefined()
    // It takes no focus from the press: it has no arrows to take.
    expect(slider(w).attributes('data-pointer')).toBeUndefined()
  })

  it('a press focuses the track without a ring; the first key brings the ring back', async () => {
    const w = mountControl()
    await openSlider(w)
    layOut(w)
    expect(slider(w).attributes('data-pointer')).toBeUndefined()
    await press(w, 'pointerdown', at(2))
    await press(w, 'pointerup', at(2))
    expect(slider(w).attributes('data-pointer')).toBeDefined()
    await slider(w).trigger('keydown', { key: 'ArrowRight' })
    expect(slider(w).attributes('data-pointer')).toBeUndefined()
    await press(w, 'pointerdown', at(1))
    expect(slider(w).attributes('data-pointer')).toBeDefined()
    // Leaving the track forgets how it was focused.
    await slider(w).trigger('blur')
    expect(slider(w).attributes('data-pointer')).toBeUndefined()
  })

  it('a drag released past the slider leaves it open; the next click outside closes it', async () => {
    const w = mountControl()
    await openSlider(w)
    layOut(w)
    await press(w, 'pointerdown', at(1))
    await press(w, 'pointermove', at(6) + 400)
    document.body.dispatchEvent(new MouseEvent('pointerup', { bubbles: true }))
    await press(w, 'lostpointercapture', 0)
    // The release's click lands on whatever lies under the pointer, outside it.
    document.body.click()
    await w.vm.$nextTick()
    expect(isOpen(w)).toBe(true)
    expect(chosen(w)).toEqual(['minimal', 'max'])
    // The next click outside comes with its own press out there.
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    document.body.click()
    await w.vm.$nextTick()
    expect(isOpen(w)).toBe(false)
  })

  it('a drag that ends with no click does not shield a later click outside', async () => {
    const w = mountControl()
    await openSlider(w)
    layOut(w)
    await press(w, 'pointerdown', at(1))
    await press(w, 'lostpointercapture', 0)
    // No click came; the next press outside starts afresh and its click closes it.
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    document.body.click()
    await w.vm.$nextTick()
    expect(isOpen(w)).toBe(false)
  })

  it('reaching Ultra says what it costs for a moment, where the model name sits', async () => {
    vi.useFakeTimers()
    try {
      const w = mountControl({ modelValue: 'xhigh' })
      await openSlider(w)
      await slider(w).trigger('keydown', { key: 'ArrowRight' })
      expect(w.get('[data-testid="thinking-ultra-note"]').text()).toBe('使用额度消耗更快')
      expect(w.find('[data-testid="thinking-model"]').exists()).toBe(false)
      expect(w.get('[data-testid="thinking-title"]').classes()).toContain('is-ultra')
      await vi.advanceTimersByTimeAsync(2400)
      expect(w.find('[data-testid="thinking-ultra-note"]').exists()).toBe(false)
      expect(w.get('[data-testid="thinking-model"]').text()).toBe('Claude Opus 5.5')
      // Opening it already at Ultra says nothing.
      await openSlider(w)
      await openSlider(w)
      expect(w.find('[data-testid="thinking-ultra-note"]').exists()).toBe(false)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('ThinkingControl auto', () => {
  const auto = (w: VueWrapper) => w.get('[data-testid="thinking-auto"]')
  const title = (w: VueWrapper) => w.get('[data-testid="thinking-title"]').text()
  const chosen = (w: VueWrapper) => w.emitted('update:modelValue')?.map(([level]) => level)
  const slider = (w: VueWrapper) => w.get('[data-testid="thinking-slider"]')

  it('the card’s bulb switches to auto, and back to the level the thumb rests on', async () => {
    const w = mountControl({ modelValue: 'medium' })
    await openSlider(w)
    expect(auto(w).attributes('aria-pressed')).toBe('false')
    expect(auto(w).attributes('aria-label')).toBe('medium，点击切换为自动思考')
    await auto(w).trigger('click')
    expect(chosen(w)).toEqual(['auto'])
    expect(title(w)).toBe('auto')
    expect(auto(w).attributes('aria-pressed')).toBe('true')
    expect(auto(w).findComponent(LightbulbAuto).exists()).toBe(true)
    expect(button(w).findComponent(LightbulbAuto).exists()).toBe(true)
    expect(button(w).attributes('aria-label')).toBe('思考强度：auto')
    expect(w.get('[data-testid="thinking-model"]').text()).toBe('由 Claude Opus 5.5 自行决定')
    // The thumb stays where it was, dimmed; the slider says so.
    expect(slider(w).classes()).toContain('is-auto')
    expect(slider(w).attributes('aria-valuenow')).toBe('3')
    expect(slider(w).attributes('aria-valuetext')).toBe('auto（停在 medium）')
    await auto(w).trigger('click')
    expect(chosen(w)).toEqual(['auto', 'medium'])
    expect(title(w)).toBe('medium')
  })

  it('a level chosen on the slider leaves auto', async () => {
    const w = mountControl({ modelValue: 'auto' })
    await openSlider(w)
    // Nothing chosen before auto: the thumb rests on the default.
    expect(slider(w).attributes('aria-valuenow')).toBe('4')
    await slider(w).trigger('keydown', { key: 'ArrowLeft' })
    expect(chosen(w)).toEqual(['medium'])
    expect(auto(w).attributes('aria-pressed')).toBe('false')
  })

  it('the reset goes from auto to the default level', async () => {
    const w = mountControl({ modelValue: 'auto' })
    await openSlider(w)
    const reset = w.get('[data-testid="thinking-reset"]')
    expect(reset.attributes('disabled')).toBeUndefined()
    await reset.trigger('click')
    expect(chosen(w)).toEqual(['high'])
  })

  it('auto under no sparks and no violet, even resting at the strongest', async () => {
    const w = mountControl({ modelValue: 'max' })
    await openSlider(w)
    await auto(w).trigger('click')
    expect(Number(w.get('[data-sparks]').attributes('data-sparks'))).toBe(0)
    expect(slider(w).classes()).not.toContain('is-top')
  })

  it('a model with no thinking setting has no auto either', async () => {
    const w = mountControl({ modelValue: 'auto', supported: [] })
    await openSlider(w)
    expect(auto(w).attributes('disabled')).toBeDefined()
    expect(auto(w).attributes('aria-pressed')).toBe('false')
    expect(button(w).attributes('aria-label')).toBe('思考强度：当前模型不可调')
  })
})
