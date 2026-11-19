import { springProgress, springVelocity } from '@/shared/motion/spring'
import { MOTION, type MotionName } from '@/shared/motion/tokens'
import type { ConversationMapCamera as Camera } from './conversationMapZoom'

type Axis = keyof Camera
const AXES: readonly Axis[] = ['x', 'y', 'zoom']
type Speed = Record<Axis, number>
const REST: Speed = { x: 0, y: 0, zoom: 0 }

/**
 * Per ms, the share of its speed a released pan keeps: the deceleration of a native
 * scroll view (UIScrollView's normal rate), so a flung map coasts like a page does.
 */
export const GLIDE_DECAY = 0.998
const GLIDE_TIME = -1 / Math.log(GLIDE_DECAY)
// Close enough to rest: within these of the target and moving less than that per frame.
const SETTLED: Speed = { x: 0.25, y: 0.25, zoom: 0.0005 }

type Course =
  | { kind: 'spring'; start: number; from: Camera; speed: Speed; to: Camera; motion: MotionName }
  | { kind: 'glide'; start: number; from: Camera; speed: Speed }

export interface CameraMotion {
  /** Head for `target` on `motion`'s spring, carrying on from where the camera is and how fast it moves. */
  to(target: Camera, motion?: MotionName): void
  /**
   * Coast at `speed` (px/ms), slowing down as a scroll view does, from the camera as
   * it was at `since` (the pan's last move), so the coast carries on from that frame.
   */
  glide(speed: { x: number; y: number }, since?: number): void
  /** Stop where it is (the camera is grabbed or set some other way). */
  stop(): void
  /** Where a spring is heading; unset while gliding or at rest. */
  readonly target: Camera | undefined
  /** A released pan is coasting. */
  readonly gliding: boolean
}

/** One axis on a spring from `from` at `speed` towards `to`, `t` ms in: [position, speed]. */
function springAxis(motion: MotionName, t: number, from: number, speed: number, to: number) {
  // Linear in the start: the response to the start offset plus the one to the start speed.
  const spring = MOTION[motion].spring
  const rest = springProgress(spring, t) - 1
  const push = springProgress(spring, t, 1) - 1 - rest
  const restSpeed = springVelocity(spring, t)
  const pushSpeed = springVelocity(spring, t, 1) - restSpeed
  const offset = from - to
  return [to - offset * rest + speed * push, -offset * restSpeed + speed * pushSpeed] as const
}

function sample(course: Course, time: number): { at: Camera; speed: Speed; done: boolean } {
  const t = Math.max(0, time - course.start)
  if (course.kind === 'glide') {
    const decay = Math.exp(-t / GLIDE_TIME)
    const at = { ...course.from }
    const speed = { ...REST }
    for (const axis of ['x', 'y'] as const) {
      at[axis] += course.speed[axis] * GLIDE_TIME * (1 - decay)
      speed[axis] = course.speed[axis] * decay
    }
    // Done once what is left to coast is under half a pixel.
    const done = Math.hypot(speed.x, speed.y) * GLIDE_TIME < 0.5
    return { at, speed, done }
  }
  const at = { ...course.to }
  const speed = { ...REST }
  let done = true
  for (const axis of AXES) {
    const [p, v] = springAxis(
      course.motion,
      t,
      course.from[axis],
      course.speed[axis],
      course.to[axis]
    )
    at[axis] = p
    speed[axis] = v
    if (Math.abs(p - course.to[axis]) >= SETTLED[axis] || Math.abs(v) * 16 >= SETTLED[axis])
      done = false
  }
  return { at: done ? { ...course.to } : at, speed: done ? { ...REST } : speed, done }
}

/**
 * The map camera's own motion: discrete moves (zoom buttons, the minimap, centring)
 * on a spring and a released pan coasting to a stop. Each new motion carries on from
 * the camera's position and speed at the last painted frame, so one never jumps or
 * stops dead into the next. `read` gives the camera at rest (it may have been set
 * since); `write` paints one frame of it.
 */
export function createCameraMotion(options: {
  read: () => Camera
  write: (camera: Camera) => void
  reducedMotion: () => boolean
}): CameraMotion {
  let course: Course | undefined
  let painted = 0
  let frame = 0

  const tick = (now: number) => {
    frame = 0
    if (!course) return
    painted = now
    const { at, done } = sample(course, now)
    if (done) course = undefined
    options.write(at)
    if (!done) frame = requestAnimationFrame(tick)
  }
  // The camera and its speed at the last painted frame, and that frame's time.
  const current = () => {
    if (!course) return { at: options.read(), speed: { ...REST }, time: performance.now() }
    return { ...sample(course, painted), time: painted }
  }
  const run = (next: Course) => {
    course = next
    painted = next.start
    frame ||= requestAnimationFrame(tick)
  }
  const stop = () => {
    cancelAnimationFrame(frame)
    frame = 0
    course = undefined
  }

  return {
    to(target, motion = 'layout') {
      if (options.reducedMotion()) {
        stop()
        options.write({ ...target })
        return
      }
      const { at, speed, time } = current()
      run({ kind: 'spring', start: time, from: at, speed, to: { ...target }, motion })
    },
    glide(speed, since) {
      const { at, time } = current()
      if (options.reducedMotion() || Math.hypot(speed.x, speed.y) * GLIDE_TIME < 0.5) {
        stop()
        return
      }
      run({ kind: 'glide', start: since ?? time, from: at, speed: { ...speed, zoom: 0 } })
    },
    stop,
    get target() {
      return course?.kind === 'spring' ? { ...course.to } : undefined
    },
    get gliding() {
      return course?.kind === 'glide'
    },
  }
}

export interface PanSample {
  time: number
  x: number
  y: number
}

/**
 * How fast a pan was moving when the finger lifted at `time` (px/ms), from its
 * moves in the 100ms before, and when it last moved. A finger that rested before
 * lifting releases nothing.
 */
export function releaseSpeed(samples: PanSample[], time: number) {
  const recent = samples.filter((sample) => sample.time >= time - 100)
  const first = recent[0],
    last = recent.at(-1)
  if (!first || !last || time - last.time > 50 || last.time - first.time < 8) return undefined
  const span = last.time - first.time
  return { x: (last.x - first.x) / span, y: (last.y - first.y) / span, since: last.time }
}
