import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import BackToBottomButton from './BackToBottomButton.vue'

const button = (props: { count?: number; completed?: boolean; waiting?: boolean }) =>
  mount(BackToBottomButton, { props }).get('button')

describe('BackToBottomButton', () => {
  it('says the run is waiting on the user, in words and a symbol of its own', () => {
    const el = button({ waiting: true })
    expect(el.attributes('data-bottom-state')).toBe('waiting')
    expect(el.attributes('aria-label')).toBe('等待你回应，回到底部')
    expect(el.find('.bottom-button-waiting').exists()).toBe(true)
  })

  it('puts waiting above new bubbles and completion', () => {
    expect(button({ waiting: true, count: 3 }).attributes('data-bottom-state')).toBe('waiting')
    expect(button({ waiting: true, completed: true }).attributes('data-bottom-state')).toBe(
      'waiting'
    )
  })

  it('keeps the existing states when nothing waits', () => {
    expect(button({}).attributes('aria-label')).toBe('回到底部')
    expect(button({ count: 2 }).attributes('aria-label')).toBe('2 个新气泡，回到底部')
    expect(button({ completed: true }).attributes('aria-label')).toBe('已完成，回到底部')
  })

  it('activates on click', async () => {
    const wrapper = mount(BackToBottomButton, { props: { waiting: true } })
    await wrapper.get('button').trigger('click')
    expect(wrapper.emitted('activate')).toHaveLength(1)
  })

  describe('a press', () => {
    // The button drawn at 100..144 x 500..548.
    const setup = () => {
      const wrapper = mount(BackToBottomButton)
      const el = wrapper.get('button').element
      el.getBoundingClientRect = () => ({ left: 100, right: 144, top: 500, bottom: 548 }) as DOMRect
      const pointer = (type: string, pointerType: string, x = 120, y = 520) =>
        el.dispatchEvent(
          Object.assign(new Event(type, { bubbles: true }), { pointerType, clientX: x, clientY: y })
        )
      // A pointer's click counts 1; a keyboard's (Enter/Space) counts 0.
      const click = (detail = 1) =>
        el.dispatchEvent(new MouseEvent('click', { bubbles: true, detail }))
      const activations = () => wrapper.emitted('activate')?.length ?? 0
      return { pointer, click, activations }
    }

    it('activates a touch tap whose click iOS dropped', () => {
      const { pointer, activations } = setup()
      pointer('pointerdown', 'touch')
      pointer('pointerup', 'touch')
      expect(activations()).toBe(1)
    })

    it('activates a touch tap once when its click does come', () => {
      const { pointer, click, activations } = setup()
      pointer('pointerdown', 'touch')
      pointer('pointerup', 'touch')
      click()
      expect(activations()).toBe(1)
    })

    it('activates a pen tap the same way', () => {
      const { pointer, click, activations } = setup()
      pointer('pointerdown', 'pen')
      pointer('pointerup', 'pen')
      click()
      expect(activations()).toBe(1)
    })

    it('activates each of several taps once', () => {
      const { pointer, click, activations } = setup()
      for (const clicked of [true, false, true]) {
        pointer('pointerdown', 'touch')
        pointer('pointerup', 'touch')
        if (clicked) click()
      }
      expect(activations()).toBe(3)
    })

    it('leaves a mouse press to its click', () => {
      const { pointer, click, activations } = setup()
      pointer('pointerdown', 'mouse')
      pointer('pointerup', 'mouse')
      expect(activations()).toBe(0)
      click()
      expect(activations()).toBe(1)
    })

    it('ignores a touch lifted off the button', () => {
      const { pointer, activations } = setup()
      pointer('pointerdown', 'touch')
      pointer('pointerup', 'touch', 120, 600)
      expect(activations()).toBe(0)
    })

    it.each([
      ['whose click came', true],
      ['whose click iOS dropped', false],
    ])('activates a keyboard click after a touch tap %s', (_case, clicked) => {
      const { pointer, click, activations } = setup()
      pointer('pointerdown', 'touch')
      pointer('pointerup', 'touch')
      if (clicked) click()
      click(0)
      expect(activations()).toBe(2)
    })
  })
})
