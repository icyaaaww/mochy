import { springDriver, writeLengths, type Lengths, type SpringState } from './springAnimate'

/** One mechanism moving a shared spring. */
export interface SpringOwner {
  /** The spring reached this owner's target. */
  onRest?: () => void
  /** Another owner took the spring over; release what only this owner holds. */
  onLost?: () => void
}

/**
 * The layout spring of one group of an element's lengths (say, a shell's width),
 * shared by every mechanism that moves them. Whoever moves them next bends the same
 * motion, so a handoff between mechanisms keeps position and speed, and whether
 * anyone is moving them is one question for all of them.
 */
export interface SharedSpring {
  /**
   * Head for `target` on behalf of `owner`, carrying on from where the lengths are
   * on screen and how fast they move. `start` places lengths not moving now.
   */
  to(target: Lengths, owner: SpringOwner, start?: Lengths): void
  /** `owner` moves the spring from here on; it keeps moving until `owner` sends it on. */
  claim(owner: SpringOwner): void
  /** `owner` moves these lengths some other way from here: stop where they are. */
  takeOver(owner: SpringOwner): void
  /** If `owner` holds the spring: stop where it is and let go of it. */
  release(owner: SpringOwner): void
  /** The motion at the last painted frame; at rest, the last written lengths. */
  state(): SpringState
  /** Who moved it last and has not let go. */
  readonly owner: SpringOwner | undefined
  readonly running: boolean
}

const springs = new WeakMap<HTMLElement, Map<string, SharedSpring>>()

/** The element's spring for `group`; created on first use, written as inline px. */
export function sharedSpring(element: HTMLElement, group: string): SharedSpring {
  let groups = springs.get(element)
  if (!groups) springs.set(element, (groups = new Map()))
  const existing = groups.get(group)
  if (existing) return existing
  let owner: SpringOwner | undefined
  const driver = springDriver(writeLengths(element), {
    motion: 'layout',
    from: {},
    onRest: () => owner?.onRest?.(),
  })
  const claim = (next: SpringOwner) => {
    const previous = owner
    owner = next
    if (previous && previous !== next) previous.onLost?.()
  }
  const spring: SharedSpring = {
    to(target, next, start) {
      claim(next)
      driver.to(target, start)
    },
    claim,
    takeOver(next) {
      driver.stop()
      claim(next)
    },
    release(by) {
      if (owner !== by) return
      driver.stop()
      owner = undefined
    },
    state: () => driver.state(),
    get owner() {
      return owner
    },
    get running() {
      return driver.running
    },
  }
  groups.set(group, spring)
  return spring
}

/**
 * Layout lengths of an element as laid out, unaffected by a transform on it or an
 * ancestor (an entrance pop scales the box `getBoundingClientRect` reports).
 */
export function layoutSize(element: HTMLElement): { width: number; height: number } {
  const style = getComputedStyle(element)
  const width = parseFloat(style.width)
  const height = parseFloat(style.height)
  if (Number.isFinite(width) && Number.isFinite(height)) return { width, height }
  // Not laid out by CSS boxes here (no layout engine in tests, or display: contents).
  const rect = element.getBoundingClientRect()
  return { width: rect.width, height: rect.height }
}
