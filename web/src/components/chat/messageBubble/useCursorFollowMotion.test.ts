import { afterEach, describe, expect, it, vi } from 'vitest'
import { effectScope, ref } from 'vue'
import { STREAM_CURSOR_MOVE_DURATION, useCursorFollowMotion } from './useCursorFollowMotion'

function setup() {
  let now = 0
  let id = 0
  const frames = new Map<number, FrameRequestCallback>()
  vi.spyOn(performance, 'now').mockImplementation(() => now)
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    frames.set(++id, callback)
    return id
  })
  vi.stubGlobal('cancelAnimationFrame', (key: number) => frames.delete(key))
  const el = document.createElement('span')
  const scope = effectScope()
  const motion = scope.run(() => useCursorFollowMotion(ref(el)))
  if (!motion) throw Error('missing scope')
  const step = (delta: number) => {
    now += delta
    const callbacks = [...frames.values()]
    frames.clear()
    callbacks.forEach((callback) => callback(now))
  }
  const position = () => {
    const match = /translate3d\(([-\d.e]+)px, ([-\d.e]+)px, 0\)/.exec(el.style.transform)
    if (!match) throw Error('cursor was never painted')
    return { x: Number(match[1]), y: Number(match[2]) }
  }
  return { motion, step, scope, frames, position }
}
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('continuous cursor following', () => {
  it('places the first position instantly without a frame loop', () => {
    const { motion, frames, position, scope } = setup()
    motion.place(12, 5, true)
    expect(position()).toEqual({ x: 12, y: 5 })
    expect(motion.moving.value).toBe(false)
    expect(frames.size).toBe(0)
    scope.stop()
  })

  it('never moves backwards, overshoots or restarts while forward targets interrupt it', () => {
    const { motion, step, position, scope } = setup()
    motion.place(0, 5, true)
    let previous = 0
    for (let target = 14; target <= 280; target += 14) {
      const before = position()
      motion.place(target, 5)
      expect(position()).toEqual(before)
      expect(motion.moving.value).toBe(true)
      for (let i = 0; i < 4; i++) {
        step(8)
        const { x, y } = position()
        expect(x).toBeGreaterThanOrEqual(previous)
        expect(x).toBeLessThanOrEqual(target)
        expect(y).toBe(5)
        previous = x
      }
    }
    step(STREAM_CURSOR_MOVE_DURATION)
    expect(position()).toEqual({ x: 280, y: 5 })
    expect(motion.moving.value).toBe(false)
    scope.stop()
  })

  it('travels continuously and settles within the move duration on whole pixels', () => {
    const { motion, step, frames, position, scope } = setup()
    motion.place(0, 0, true)
    motion.place(14.4, 0)
    const path: number[] = []
    for (let t = 0; t < STREAM_CURSOR_MOVE_DURATION && frames.size; t += 16) {
      step(16)
      path.push(position().x)
    }
    expect(path.length).toBeGreaterThan(2)
    expect(path[0]).toBeGreaterThan(0)
    expect(path[0]).toBeLessThan(14.4)
    expect(frames.size).toBe(0)
    expect(position()).toEqual({ x: 14, y: 0 })
    expect(motion.moving.value).toBe(false)
    scope.stop()
  })

  it('ignores sub-pixel re-measures of a resting cursor', () => {
    const { motion, frames, scope } = setup()
    motion.place(20, 4, true)
    motion.place(20.2, 4.1)
    expect(frames.size).toBe(0)
    expect(motion.moving.value).toBe(false)
    scope.stop()
  })

  it('follows a move onto a new line and snaps for instant placement', () => {
    const { motion, step, frames, position, scope } = setup()
    motion.place(220, 5, true)
    motion.place(16, 27)
    step(30)
    const mid = position()
    expect(mid.x).toBeGreaterThan(16)
    expect(mid.x).toBeLessThan(220)
    expect(mid.y).toBeGreaterThan(5)
    expect(mid.y).toBeLessThan(27)
    motion.place(60, 27, true)
    expect(position()).toEqual({ x: 60, y: 27 })
    expect(frames.size).toBe(0)
    expect(motion.moving.value).toBe(false)
    scope.stop()
  })

  it('handles a stalled frame clock without crossing the target', () => {
    const { motion, step, position, scope } = setup()
    motion.place(0, 0, true)
    motion.place(40, 0)
    step(1000)
    expect(position()).toEqual({ x: 40, y: 0 })
    expect(motion.moving.value).toBe(false)
    scope.stop()
  })

  it('cancels its pending frame on disposal', () => {
    const { motion, frames, scope } = setup()
    motion.place(0, 0, true)
    motion.place(74, 27)
    expect(frames.size).toBe(1)
    scope.stop()
    expect(frames.size).toBe(0)
  })
})
