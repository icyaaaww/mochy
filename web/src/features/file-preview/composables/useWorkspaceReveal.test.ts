import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope } from 'vue'
import { useWorkspaceReveal } from './useWorkspaceReveal'

// Frames by hand: each `frame()` runs the pending callbacks at the next 60Hz tick.
let now = 0
let pending: Array<(t: number) => void> = []
const frame = () => {
  now += 1000 / 60
  const run = pending
  pending = []
  for (const cb of run) cb(now)
}
const frames = (n: number) => {
  for (let i = 0; i < n; i++) frame()
}
beforeEach(() => {
  now = 0
  pending = []
  vi.spyOn(performance, 'now').mockImplementation(() => now)
  vi.stubGlobal('requestAnimationFrame', (cb: (t: number) => void) => pending.push(cb))
  vi.stubGlobal('cancelAnimationFrame', () => {
    pending = []
  })
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

const setup = () => {
  const onHidden = vi.fn()
  const root = document.createElement('div')
  const scope = effectScope()
  const reveal = scope.run(() => useWorkspaceReveal(onHidden)) as ReturnType<
    typeof useWorkspaceReveal
  >
  reveal.setRoot(root)
  const value = () => Number(root.style.getPropertyValue('--workspace-reveal'))
  return { onHidden, reveal, value, scope }
}

describe('useWorkspaceReveal: one spring for the pane and the chat yielding to it', () => {
  it('starts out of view and slides in gradually, never jumping in', () => {
    const { reveal, value, onHidden } = setup()
    expect(value()).toBe(0)
    reveal.reveal(true, false)
    frame()
    expect(value()).toBe(0)
    const seen: number[] = []
    for (let i = 0; i < 40; i++) {
      frame()
      seen.push(value())
    }
    // The first moving frame covers at most a sixth of the way; it then only rises.
    expect(seen[0]).toBeGreaterThan(0)
    expect(seen[0]).toBeLessThanOrEqual(1 / 6)
    for (let i = 1; i < seen.length; i++) expect(seen[i]).toBeGreaterThanOrEqual(seen[i - 1] ?? 0)
    expect(value()).toBe(1)
    expect(onHidden).not.toHaveBeenCalled()
  })

  it('lets the pane go only once it is all the way out', () => {
    const { reveal, value, onHidden } = setup()
    reveal.reveal(true, true)
    expect(value()).toBe(1)
    reveal.reveal(false, false)
    frames(10)
    expect(value()).toBeGreaterThan(0)
    expect(onHidden).not.toHaveBeenCalled()
    frames(40)
    expect(value()).toBe(0)
    expect(onHidden).toHaveBeenCalledOnce()
  })

  it('turning back mid-way carries on from where it is, without letting go', () => {
    const { reveal, value, onHidden } = setup()
    reveal.reveal(true, true)
    reveal.reveal(false, false)
    frames(6)
    const before = value()
    reveal.reveal(true, false)
    frame()
    // Still heading out for a moment (its speed carries on), never a jump.
    expect(Math.abs(value() - before)).toBeLessThan(0.1)
    frames(60)
    expect(value()).toBe(1)
    expect(onHidden).not.toHaveBeenCalled()
  })

  it('lands at once when asked (reduced motion, mobile) and lets go right away', () => {
    const { reveal, value, onHidden } = setup()
    reveal.reveal(true, true)
    expect(value()).toBe(1)
    reveal.reveal(false, true)
    expect(value()).toBe(0)
    expect(onHidden).toHaveBeenCalledOnce()
    expect(pending).toHaveLength(0)
  })

  it('stops with its scope', () => {
    const { reveal, scope } = setup()
    reveal.reveal(true, false)
    scope.stop()
    expect(pending).toHaveLength(0)
  })
})
