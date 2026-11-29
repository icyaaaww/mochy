import type { Point } from './placement'

// A bubble held, or its pointer menu open, sinks a little into the list about the point
// it was asked at (MessageBubble's [data-sunk] scales it by --sink-scale). It comes back
// up to rest, never above it.

/** How far a sunk bubble gives, in px across its longer side; a small bubble no more
 * than 4%. */
const SINK_DEPTH = 8
const SINK_SCALE_MIN = 0.96

/**
 * Sinks `surface` about `at`, held within it. A `press` (a hold, once it is one) goes
 * down on the stream spring, the stiffest there is, so it answers the finger within a
 * frame. Without one it goes on the layout spring, as it comes back up.
 */
export function sink(surface: HTMLElement, at: Point, press = false) {
  const box = surface.getBoundingClientRect()
  const scale = Math.max(SINK_SCALE_MIN, 1 - SINK_DEPTH / Math.max(box.width, box.height, 1))
  const x = Math.min(Math.max(at.x, box.left), box.right) - box.left
  const y = Math.min(Math.max(at.y, box.top), box.bottom) - box.top
  surface.style.transformOrigin = `${x}px ${y}px`
  surface.style.setProperty('--sink-scale', `${scale}`)
  if (press) {
    surface.style.setProperty('--sink-duration', 'var(--motion-stream-duration)')
    surface.style.setProperty('--sink-easing', 'var(--motion-stream)')
  }
  surface.dataset.sunk = ''
}

/** Back up to rest, on the layout spring. */
export function rise(surface: HTMLElement) {
  delete surface.dataset.sunk
  surface.style.removeProperty('--sink-duration')
  surface.style.removeProperty('--sink-easing')
}
