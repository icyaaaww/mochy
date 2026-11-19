import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createReversibleProgress } from './reversibleProgress'

let now = 0
let sequence = 0
let frames: Map<number, FrameRequestCallback>
function tick(time: number) {
  now = time
  const pending = [...frames.values()]
  frames.clear()
  pending.forEach((callback) => callback(time))
}
function setup(reducedMotion = false) {
  const update = vi.fn(),
    complete = vi.fn()
  return {
    update,
    complete,
    motion: createReversibleProgress({
      duration: 1000,
      update,
      complete,
      reducedMotion: () => reducedMotion,
    }),
  }
}

beforeEach(() => {
  now = 0
  sequence = 0
  frames = new Map()
  vi.spyOn(performance, 'now').mockImplementation(() => now)
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    const id = ++sequence
    frames.set(id, callback)
    return id
  })
  vi.stubGlobal('cancelAnimationFrame', (id: number) => frames.delete(id))
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

const FRAME = 1000 / 60
/** Runs frames from `from` until `until` (or completion), returning each painted value. */
function run(update: ReturnType<typeof vi.fn>, from: number, until = Infinity) {
  const values: number[] = []
  for (let t = from + FRAME; frames.size && t <= until; t += FRAME) {
    tick(t)
    values.push(update.mock.lastCall?.[0] as number)
  }
  return values
}
const steps = (values: number[]) => values.slice(1).map((v, i) => v - (values[i] ?? v))

describe('reversible progress', () => {
  it('runs from rest at a constant speed over the full duration', () => {
    const { motion, update, complete } = setup()
    motion.to(1)
    tick(400)
    expect(update).toHaveBeenLastCalledWith(0.4)
    tick(1000)
    expect(update).toHaveBeenLastCalledWith(1)
    expect(complete.mock.calls).toEqual([[1]])
  })
  it('reverses from the last painted frame, turning around without a jump in speed', () => {
    const { motion, update, complete } = setup()
    motion.to(1)
    tick(400)
    motion.to(0)
    expect(update).toHaveBeenLastCalledWith(0.4)
    const values = [0.4, ...run(update, 400)]
    const speeds = steps(values)
    // It carries on forward first, then heads back: the speed passes through zero.
    expect(speeds[0]).toBeGreaterThan(0)
    expect(Math.min(...speeds)).toBeLessThan(-0.9 * FRAME * 0.001)
    // A flip in one frame would change the step by 2 × 16.7ms / 1000ms = 0.033.
    const changes = steps(speeds).map(Math.abs)
    expect(Math.max(...changes)).toBeLessThan(0.012)
    expect(values.at(-1)).toBe(0)
    expect(complete.mock.calls).toEqual([[0]])
  })
  it('spends the remaining distance plus a short turn on the way back', () => {
    const { motion, update, complete } = setup()
    motion.to(1)
    tick(400)
    motion.to(0)
    tick(800)
    expect(complete).not.toHaveBeenCalled()
    tick(900)
    expect(update).toHaveBeenLastCalledWith(0)
    expect(complete.mock.calls).toEqual([[0]])
  })
  it('handles repeated reversals and completes only the latest destination', () => {
    const { motion, update, complete } = setup()
    motion.to(1)
    tick(400)
    motion.to(0)
    tick(500)
    motion.to(1)
    tick(750)
    const value = update.mock.lastCall?.[0] as number
    expect(value).toBeGreaterThan(0.4)
    expect(value).toBeLessThan(1)
    motion.to(0)
    run(update, 750, 3000)
    expect(complete.mock.calls).toEqual([[0]])
    expect(frames.size).toBe(0)
  })
  it('ignores stale callbacks after retargeting and after disposal', () => {
    const { motion, update, complete } = setup()
    motion.to(1)
    const stale = [...frames.values()][0]
    tick(300)
    motion.to(0)
    stale?.(1000)
    expect(update).toHaveBeenLastCalledWith(0.3)
    expect(complete).not.toHaveBeenCalled()
    const stopped = [...frames.values()][0]
    motion.stop()
    stopped?.(2000)
    expect(update).toHaveBeenLastCalledWith(0.3)
    expect(complete).not.toHaveBeenCalled()
  })
  it('does not restart when requesting the current destination again', () => {
    const { motion, complete } = setup()
    motion.to(1)
    tick(400)
    motion.to(1)
    tick(1000)
    expect(complete.mock.calls).toEqual([[1]])
  })
  it('uses the scene duration, also when reversing during a departure hold', () => {
    const update = vi.fn(),
      complete = vi.fn()
    const motion = createReversibleProgress({ duration: () => 1320, update, complete })
    motion.set(1)
    motion.to(0)
    tick(220)
    expect(update.mock.lastCall?.[0]).toBeCloseTo(1100 / 1320)
    motion.to(1)
    run(update, 220)
    expect(update).toHaveBeenLastCalledWith(1)
    expect(complete.mock.calls).toEqual([[1]])
  })
  it('honors reduced motion and the latest request even before the first paint', () => {
    const { motion, update, complete } = setup(true)
    motion.to(1)
    motion.to(0)
    motion.to(1)
    tick(16)
    expect(update).toHaveBeenLastCalledWith(1)
    expect(complete.mock.calls).toEqual([[1]])
  })
})
