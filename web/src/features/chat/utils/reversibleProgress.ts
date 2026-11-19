import { SPRINGS } from '@/shared/motion/tokens'

/**
 * How quickly a reversed playhead turns around (ms): the layout spring's time
 * constant. Its speed relaxes from where it was to the new direction at this rate.
 */
const TURN = SPRINGS.layout.response / (2 * Math.PI)

interface Course {
  start: number
  from: number
  /** Playhead speed at `start` and the one it settles to (progress per ms). */
  v0: number
  v1: number
  instant: boolean
}

const sample = (course: Course, time: number) => {
  const t = Math.max(0, time - course.start)
  const relax = Math.exp(-t / TURN)
  return {
    value: course.from + course.v1 * t + (course.v0 - course.v1) * TURN * (1 - relax),
    speed: course.v1 + (course.v0 - course.v1) * relax,
  }
}

/**
 * A reversible playhead from 0 to 1 at a constant speed (a full run takes
 * `duration`). Reversing it mid-run carries on from the last painted frame with
 * its speed: the playhead slows, turns and heads back, so whatever it drives
 * turns around without its speed flipping in one frame. From rest it starts at
 * full speed, as before; time is spent only on the remaining distance.
 */
export function createReversibleProgress(options: {
  duration: number | (() => number)
  update: (value: number) => void
  complete: (value: 0 | 1) => void
  reducedMotion?: () => boolean
}) {
  let value = 0
  let frame = 0
  let generation = 0
  let destination: 0 | 1 = 0
  let course: Course | undefined
  let painted = 0

  function stop() {
    cancelAnimationFrame(frame)
    frame = 0
    generation++
    course = undefined
  }
  function set(next: number) {
    stop()
    value = Math.max(0, Math.min(1, next))
    options.update(value)
  }
  function to(next: 0 | 1) {
    if (frame && destination === next) return
    const running = frame && course ? sample(course, painted) : undefined
    stop()
    destination = next
    const fullDuration =
      typeof options.duration === 'function' ? options.duration() : options.duration
    const instant = !!options.reducedMotion?.() || !fullDuration
    const speed = instant ? 0 : (next ? 1 : -1) / fullDuration
    course = running
      ? { start: painted, from: running.value, v0: running.speed, v1: speed, instant }
      : { start: performance.now(), from: value, v0: speed, v1: speed, instant }
    painted = course.start
    const token = generation
    const current = course
    const tick = (now: number) => {
      if (token !== generation) return
      painted = now
      const raw = sample(current, now).value
      const reached = current.instant || (next ? raw >= 1 : raw <= 0)
      value = reached ? next : Math.max(0, Math.min(1, raw))
      options.update(value)
      if (!reached) frame = requestAnimationFrame(tick)
      else {
        frame = 0
        course = undefined
        options.complete(next)
      }
    }
    frame = requestAnimationFrame(tick)
  }
  return { set, to, stop }
}
