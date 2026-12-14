import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { defineComponent, h, nextTick, provide, ref, type Ref } from 'vue'
import { provideRetainedRow, provideRetainedStateStore } from '../retainedState'
import {
  toolBubbleEnteringKey,
  useToolAutoDisclosure,
  type ToolAutoDetails,
} from './useToolAutoDisclosure'

type Disclosure = ReturnType<typeof useToolAutoDisclosure>

// Mounts the composable alone; with `scope`, under a store as a chat card provides it.
function setup(
  mode: Ref<ToolAutoDetails>,
  options: { expandedByDefault?: boolean; scope?: Ref<string>; entering?: Ref<boolean> } = {}
) {
  const shown = ref(true)
  const state: { current?: Disclosure } = {}
  const Probe = defineComponent({
    setup() {
      if (options.scope) provideRetainedRow(options.scope.value)
      state.current = useToolAutoDisclosure(() => mode.value, options.expandedByDefault)
      return () => null
    },
  })
  const Host = defineComponent({
    setup() {
      if (options.scope) provideRetainedStateStore()
      // The bubble provides it; inject never sees a component's own provides.
      if (options.entering) provide(toolBubbleEnteringKey, options.entering)
      return () => (shown.value ? h(Probe, { key: options.scope?.value }) : null)
    },
  })
  const wrapper = mount(Host)
  const hide = async () => {
    shown.value = false
    await nextTick()
  }
  const show = async () => {
    shown.value = true
    await nextTick()
  }
  const remount = async () => {
    await hide()
    await show()
  }
  return { wrapper, hide, show, remount, get: () => state.current! }
}

describe('useToolAutoDisclosure on a fresh mount', () => {
  it('follows the default when no automatic mode applies', () => {
    const closed = setup(ref<ToolAutoDetails>(undefined)).get()
    expect([closed.expanded.value, closed.visible.value, closed.managed.value]).toEqual([
      false,
      false,
      false,
    ])
    expect(closed.liveContent.value).toBe(false)
    const open = setup(ref<ToolAutoDetails>(undefined), { expandedByDefault: true }).get()
    expect([open.expanded.value, open.visible.value, open.managed.value]).toEqual([
      true,
      true,
      false,
    ])
  })

  it('shows the active tail and ignores toggles while expanded', () => {
    const d = setup(ref<ToolAutoDetails>('expanded'), { expandedByDefault: true }).get()
    expect([d.expanded.value, d.visible.value, d.managed.value, d.liveContent.value]).toEqual([
      false,
      true,
      true,
      true,
    ])
    d.toggle()
    expect(d.expanded.value).toBe(false)
  })

  it('opens the active tail only once its card has landed', () => {
    const entering = ref(true)
    const d = setup(ref<ToolAutoDetails>('expanded'), { entering }).get()
    expect(d.visible.value).toBe(false)
    entering.value = false
    expect(d.visible.value).toBe(true)
  })

  it('starts a collapsed call folded even when expanded by default, and lets the reader open it', () => {
    const d = setup(ref<ToolAutoDetails>('collapsed'), { expandedByDefault: true }).get()
    expect([d.expanded.value, d.visible.value, d.managed.value, d.liveContent.value]).toEqual([
      false,
      false,
      true,
      false,
    ])
    d.toggle()
    expect(d.visible.value).toBe(true)
  })

  it('folds a manual opening when the mode changes and keeps live content until the leave ends', async () => {
    const mode = ref<ToolAutoDetails>('collapsed')
    const d = setup(mode).get()
    d.toggle()
    mode.value = 'expanded'
    expect([d.expanded.value, d.liveContent.value]).toEqual([false, true])
    mode.value = 'collapsed'
    expect(d.visible.value).toBe(false)
    expect(d.liveContent.value).toBe(true)
    d.afterLeave()
    expect(d.liveContent.value).toBe(false)
  })

  it('returns to the default when automatic mode is switched off', () => {
    const mode = ref<ToolAutoDetails>('collapsed')
    const d = setup(mode, { expandedByDefault: true }).get()
    mode.value = undefined
    expect([d.expanded.value, d.managed.value]).toEqual([true, true])
  })
})

describe('useToolAutoDisclosure across a remount', () => {
  it("restores the reader's opening under the same scope", async () => {
    const mode = ref<ToolAutoDetails>('collapsed')
    const probe = setup(mode, { scope: ref('tc:a') })
    probe.get().toggle()
    await probe.remount()
    expect(probe.get().visible.value).toBe(true)
    expect(probe.get().managed.value).toBe(true)
  })

  it('starts from the default under a fresh scope', async () => {
    const scope = ref('tc:a')
    const probe = setup(ref<ToolAutoDetails>('collapsed'), { scope })
    probe.get().toggle()
    await probe.hide()
    scope.value = 'tc:b'
    await probe.show()
    expect(probe.get().visible.value).toBe(false)
  })

  it('applies a mode change that happened while unmounted, as a mounted call would have', async () => {
    const mode = ref<ToolAutoDetails>('expanded')
    const probe = setup(mode, { scope: ref('tc:a') })
    probe.get().expanded.value = true // e.g. the reader opened the raw view mid-run
    await probe.hide()
    mode.value = 'collapsed'
    await probe.show()
    expect(probe.get().expanded.value).toBe(false)
    expect(probe.get().visible.value).toBe(false)
  })

  it('does not replay live content: a remounted fold has no leave to wait for', async () => {
    const mode = ref<ToolAutoDetails>('expanded')
    const probe = setup(mode, { scope: ref('tc:a') })
    mode.value = 'collapsed'
    expect(probe.get().liveContent.value).toBe(true)
    await probe.remount()
    expect(probe.get().liveContent.value).toBe(false)
  })
})
