import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  createCameraMotion,
  GLIDE_DECAY,
  releaseSpeed,
  type CameraMotion,
} from './conversationMapCameraMotion'
import type { ConversationMapCamera as Camera } from './conversationMapZoom'

const FRAME = 1000 / 60
let now = 0
let sequence = 0
let frames: Map<number, FrameRequestCallback>
function tick(time: number) {
  now = time
  const pending = [...frames.values()]
  frames.clear()
  pending.forEach((callback) => callback(time))
}

let camera: Camera
let painted: Camera[]
function setup(reducedMotion = false): CameraMotion {
  camera = { x: 0, y: 0, zoom: 1 }
  painted = []
  return createCameraMotion({
    read: () => camera,
    write: (next) => {
      camera = next
      painted.push(next)
    },
    reducedMotion: () => reducedMotion,
  })
}
/** Paints `count` frames (or until the motion rests). */
function play(count = Infinity) {
  for (let i = 0; i < count && frames.size; i++) tick(now + FRAME)
}
const steps = (values: number[]) => values.slice(1).map((v, i) => v - (values[i] ?? v))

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

describe('map camera on a spring', () => {
  it('moves a zoom step from rest without a jump and lands without overshoot', () => {
    const motion = setup()
    motion.to({ x: 100, y: -40, zoom: 1.18 })
    expect(motion.target).toEqual({ x: 100, y: -40, zoom: 1.18 })
    play()
    const xs = [0, ...painted.map((c) => c.x)]
    // First frame at most 1/6 of the way, then no single frame jumps.
    expect((xs[1] ?? 0) / 100).toBeLessThanOrEqual(1 / 6)
    expect(Math.max(...xs)).toBeLessThanOrEqual(100)
    expect(camera).toEqual({ x: 100, y: -40, zoom: 1.18 })
    expect(motion.target).toBeUndefined()
    expect(frames.size).toBe(0)
  })
  it('bends towards a new target keeping its speed', () => {
    const motion = setup()
    motion.to({ x: 100, y: 0, zoom: 1 })
    play(6)
    const before = steps(painted.map((c) => c.x)).at(-1) ?? 0
    motion.to({ x: 200, y: 0, zoom: 1 })
    play(1)
    const after = steps(painted.map((c) => c.x)).at(-1) ?? 0
    // The step changes by the push of the new target, not back to a start from rest.
    expect(after).toBeGreaterThan(before * 0.9)
    play()
    expect(camera.x).toBe(200)
  })
  it('stops where it is when grabbed', () => {
    const motion = setup()
    motion.to({ x: 100, y: 0, zoom: 1 })
    play(3)
    const held = { ...camera }
    motion.stop()
    play()
    expect(camera).toEqual(held)
    expect(frames.size).toBe(0)
  })
  it('jumps straight to the target under reduced motion', () => {
    const motion = setup(true)
    motion.to({ x: 5, y: 6, zoom: 1.5 })
    expect(camera).toEqual({ x: 5, y: 6, zoom: 1.5 })
    expect(frames.size).toBe(0)
  })
})

describe('released pan', () => {
  it('coasts on at the release speed and slows down like a scroll view', () => {
    const motion = setup()
    motion.glide({ x: 1.2, y: -0.4 })
    expect(motion.gliding).toBe(true)
    play()
    const dx = steps([0, ...painted.map((c) => c.x)])
    // The first frame carries the finger's speed (1.2px/ms over 16.7ms).
    expect(dx[0]).toBeCloseTo(1.2 * FRAME, 0)
    // Each frame keeps the same share of the last one's speed.
    expect((dx[2] ?? 0) / (dx[1] ?? 1)).toBeCloseTo(GLIDE_DECAY ** FRAME, 3)
    // It travels the speed × the decay's time constant, then rests.
    const reach = -1 / Math.log(GLIDE_DECAY)
    expect(camera.x).toBeCloseTo(1.2 * reach, -1)
    expect(camera.y).toBeCloseTo(-0.4 * reach, -1)
    expect(camera.zoom).toBe(1)
    expect(motion.gliding).toBe(false)
  })
  it('carries on from the last move when the finger lifts between frames', () => {
    const motion = setup()
    // The last move painted at 100ms; the finger lifts 8ms later.
    now = 108
    motion.glide({ x: 0.8, y: 0 }, 100)
    tick(100 + FRAME)
    // A full frame of travel at the pan's speed, not the 8ms left of it.
    expect(camera.x).toBeCloseTo(0.8 * FRAME, 0)
  })
  it('does not coast after a slow release', () => {
    const motion = setup()
    motion.glide({ x: 0.0005, y: 0 })
    expect(motion.gliding).toBe(false)
    expect(frames.size).toBe(0)
  })
  it('does not coast under reduced motion', () => {
    const motion = setup(true)
    motion.glide({ x: 1.2, y: 0 })
    expect(frames.size).toBe(0)
    expect(camera.x).toBe(0)
  })
  it('hands a glide over to a zoom step keeping its speed', () => {
    const motion = setup()
    motion.glide({ x: 1.2, y: 0 })
    play(3)
    const gliding = steps(painted.map((c) => c.x)).at(-1) ?? 0
    motion.to({ ...camera, zoom: 1.18 })
    play(1)
    const next = steps(painted.map((c) => c.x)).at(-1) ?? 0
    expect(next).toBeGreaterThan(0)
    expect(Math.abs(next - gliding)).toBeLessThan(gliding * 0.5)
  })
})

describe('release speed', () => {
  it('measures the last 100ms of the pan', () => {
    const speed = releaseSpeed(
      [
        { time: 0, x: -500, y: 0 },
        { time: 50, x: 50, y: 10 },
        { time: 100, x: 100, y: 20 },
        { time: 150, x: 150, y: 30 },
      ],
      155
    )
    expect(speed?.x).toBeCloseTo(1)
    expect(speed?.y).toBeCloseTo(0.2)
    expect(speed?.since).toBe(150)
  })
  it('releases nothing after the finger rested before lifting', () => {
    expect(
      releaseSpeed(
        [
          { time: 0, x: 0, y: 0 },
          { time: 40, x: 50, y: 0 },
        ],
        200
      )
    ).toBeUndefined()
  })
  it('releases nothing without at least two moves', () => {
    expect(releaseSpeed([], 10)).toBeUndefined()
    expect(releaseSpeed([{ time: 0, x: 0, y: 0 }], 5)).toBeUndefined()
  })
})
