import { onUnmounted, provide, ref, watch, type InjectionKey, type Ref } from 'vue'
import { followCritically } from '@/shared/motion/spring'
import { MOTION } from '@/shared/motion/tokens'

/**
 * Stick-to-bottom state machine for a PLAIN scrollable div (no virtualization,
 * no onScrollEnd). Ported from lobe-chat's BackBottom / auto-scroll logic but
 * adapted to a native container where the only signals are scrollTop /
 * scrollHeight / clientHeight and the native 'scroll' event.
 *
 * Responsibilities:
 *  - track `atBottom` = following mode. Only a USER scroll (wheel / touch /
 *    pointer / nav key, plus the momentum that continues it) can leave or
 *    re-enter it; layout scroll events never do. A shrink-then-regrow inside
 *    one frame leaves the native offset clamped above the bottom, exactly like
 *    a manual scroll-up, so scroll events alone cannot tell intent apart.
 *    Once detached, nothing re-pins the reader until they scroll back to the
 *    bottom themselves or an explicit force/smooth return runs.
 *  - pause following during held gestures and for 150ms after the last scroll;
 *    when input ends, catch up if the user has retained following mode
 *  - distinguish a PROGRAMMATIC scrollTop write from a user scroll, so our own
 *    re-pin never (a) marks the user as scrolling and gates off the next
 *    auto-scroll, nor (b) masks a genuine user scroll-up
 *  - `pin()` re-pins to the bottom (RAF-batched), gated on
 *    `atBottom && isGenerating && !gestureActive()` so it never fights a user who
 *    scrolled up
 *  - `forceToBottom()` for explicit init / conversation switch / BackBottom.
 *    It does NOT write once and hope: the final content height is not known at
 *    call time (MdPreview parse, an H1's taller line box, a freshly-appended
 *    bubble all lay out a frame or more later), so it writes immediately and
 *    then keeps re-pinning across the next frames until scrollHeight is stable —
 *    aborting the moment the user scrolls away. This fixes "scrolled to the
 *    bottom but the last line / new bubble is half-cut".
 *  - `observeContent(el)` re-pins on async content growth (mermaid/images) that
 *    lands after the settle window (e.g. a mermaid diagram rendering late).
 *  - a re-pin after growth carries the conversation up on the layout spring: the
 *    scroll lands at once, the content is painted where it was and follows
 *    (`translate`, frame by frame, so a move every frame bends the motion instead
 *    of restarting it). Without it the page moves exactly as fast as what grew:
 *    a streaming line lands in four frames. Growth trails by no more than
 *    `followRoom`, the space under the last line, so it never slides under the
 *    dock. A row opening moves in one step and follows on the compositor instead
 *    (ChatCard, followLayout): its frame is a heavy one.
 */

/** Preserve a pinned viewport across synchronous layout measurement. */
export const captureBottomAnchorKey: InjectionKey<() => (follow?: boolean) => void> =
  Symbol('captureBottomAnchor')

/**
 * The reader opened something where it stands (a pile of pictures above the bottom):
 * stop following, as a scroll up does, so what grows there extends the page downward
 * instead of being pushed up to a pinned bottom.
 */
export const detachFromBottomKey: InjectionKey<() => void> = Symbol('detachFromBottom')

export interface UseStickToBottomOptions {
  /** The scrollable element. */
  scrollRef: Ref<HTMLElement | null>
  /** True while the assistant is generating (ChatCard's isStreaming prop). */
  isGenerating: Ref<boolean>
  /** True on mobile — widens the bottom threshold. */
  isMobile: Ref<boolean>
  /** How far (px) growth may be painted below its layout: the room under the last line. */
  followRoom?: number
  /**
   * Whether growth may trail at all. Not while something stands below what grows (the
   * waiting dots): carried with the content, it would bob as each line lands.
   */
  followsGrowth?: () => boolean
  /**
   * The rows, top to bottom. Growth is followed only as far as the topmost one on screen
   * rose: growth above the viewport moves the scroll, not what the reader sees.
   */
  followRows?: () => ArrayLike<Element> | undefined
}

export interface UseStickToBottomResult {
  atBottom: Ref<boolean>
  arrivedBottom: Ref<boolean>
  smoothToBottom: () => void
  cancelSmooth: () => void
  pin: (opts?: { requireGenerating?: boolean }) => void
  forceToBottom: () => void
  start: () => void
  observeContent: (el: HTMLElement | null) => void
  /** Detach from following the bottom without scrolling (e.g. reader opened an inline fold). */
  detach: () => void
  /**
   * Before a synchronous layout change: returns the restore to call once it has
   * rendered; `follow: false` when the caller moves the content itself.
   * Returns `true` iff the viewport was pinned to the bottom.
   */
  captureBottomAnchor: () => (follow?: boolean) => boolean
}

const DESKTOP_THRESHOLD = 200
const MOBILE_THRESHOLD = 400
// Keep native momentum part of the current input until scrolling goes idle.
const SCROLL_IDLE_MS = 150
// Max frames forceToBottom keeps re-pinning while content height settles. ~20
// frames ≈ 320ms — long enough for MdPreview/H1/new-bubble layout, short enough
// to feel instant. The loop also exits early once scrollHeight stops growing.
const SETTLE_MAX_FRAMES = 20
// A user scrolling down onto a streaming tail lands at the bottom measured
// before this frame's growth; ~2 lines of slack still counts as arriving.
const REATTACH_SLACK = 48

const hasRaf = typeof requestAnimationFrame === 'function'

/** Vertical translation of a computed `transform` (`matrix()` / `matrix3d()`). */
function translateY(transform: string | undefined): number {
  const match = transform?.match(/^matrix(3d)?\((.+)\)$/)
  if (!match) return 0
  const values = (match[2] ?? '').split(',')
  return parseFloat(values[match[1] ? 13 : 5] ?? '') || 0
}

/** Pure, unit-testable bottom test. */
export function computeAtBottom(
  scrollTop: number,
  scrollHeight: number,
  clientHeight: number,
  threshold: number
): boolean {
  return scrollHeight - scrollTop - clientHeight <= threshold
}

export function useStickToBottom(opts: UseStickToBottomOptions): UseStickToBottomResult {
  const { scrollRef, isGenerating, isMobile, followRoom = 0, followsGrowth, followRows } = opts

  const atBottom = ref(true)
  const arrivedBottom = ref(true)
  let smoothRaf: number | null = null
  let smoothActive = false

  let idleTimer: ReturnType<typeof setTimeout> | null = null
  let rafId: number | null = null
  let settleRaf: number | null = null
  let ro: ResizeObserver | null = null
  let observedContent: HTMLElement | null = null
  let originalTop = ''
  let paintOffset = 0

  const releasePaintOffset = () => {
    if (observedContent && paintOffset !== 0) observedContent.style.top = originalTop
    paintOffset = 0
  }

  const alignBottomPaint = (viewport: HTMLElement) => {
    const content = observedContent
    if (!content?.isConnected || viewport.scrollHeight <= viewport.clientHeight) {
      releasePaintOffset()
      return
    }
    const style = getComputedStyle(viewport)
    const bottom =
      viewport.getBoundingClientRect().bottom -
      (parseFloat(style.borderBottomWidth) || 0) -
      (parseFloat(style.paddingBottom) || 0)
    // Native scroll offsets are quantized to device pixels, whereas line boxes
    // retain fractional CSS pixels. Cancel only the remaining subpixel paint
    // error; leave layout dimensions and the normal scrolling range untouched.
    // Use relative positioning, not a transform: independently rasterized
    // descendants can still wobble by a device pixel under a fractional
    // compositor translation, even when their DOM rectangles stay fixed.
    const offset = bottom - content.getBoundingClientRect().bottom + paintOffset
    if (Math.abs(offset) > 1 || originalTop || getComputedStyle(content).position !== 'relative') {
      releasePaintOffset()
      return
    }
    paintOffset = offset
    content.style.top = offset === 0 ? originalTop : `${offset}px`
  }

  const reducedMotion = window.matchMedia?.('(prefers-reduced-motion: reduce)')
  // Where the content is painted below its layout (px) and how fast that closes
  // (px/ms), stepped each frame on the layout spring for the distance left. As
  // `translate` it composes with the keyboard motion's `transform` (followLayout).
  let offset = 0
  let velocity = 0
  let followFrame: number | undefined
  let followAt = 0
  const paintFollow = () =>
    observedContent?.style.setProperty('translate', Math.abs(offset) < 0.25 ? '' : `0 ${offset}px`)
  const releaseFollow = () => {
    if (followFrame !== undefined) cancelAnimationFrame(followFrame)
    followFrame = undefined
    offset = velocity = 0
    observedContent?.style.removeProperty('translate')
  }
  const stepFollow = (now: number) => {
    followFrame = undefined
    const dt = Math.max(0, now - followAt)
    followAt = now
    ;[offset, velocity] = followCritically(
      MOTION.layout.spring.response,
      offset,
      velocity,
      0,
      dt,
      0.25
    )
    if (!offset) return releaseFollow()
    paintFollow()
    followFrame = requestAnimationFrame(stepFollow)
  }
  /** The layout rose `grown` px: paint it where it was, at most the room below, and follow. */
  const followMove = (grown: number) => {
    if (!offset && grown < 0.5) return
    offset = Math.min(offset + grown, Math.max(offset, followRoom))
    paintFollow()
    if (followFrame !== undefined || !hasRaf) return
    followAt = performance.now()
    followFrame = requestAnimationFrame(stepFollow)
  }

  // Scroll events are asynchronous and multiple writes in one paint can coalesce
  // into one event. Match the latest resulting position instead of counting
  // writes, so a leftover count cannot swallow the user's next upward scroll.
  let programmaticTarget: number | null = null
  let lastPinnedPosition: { top: number; range: number } | null = null
  // The anchor row and its top on screen as last pinned, in layout (no follow translate).
  let anchorAt: { el: Element; top: number } | null = null
  // The reader moved: where the view was last pinned, and on what, no longer holds.
  const forgetPin = () => {
    lastPinnedPosition = null
    anchorAt = null
    releasePaintOffset()
  }
  // Laid out within the content, less the scroll: a row opening paints the content off
  // its layout (followLayout), which must not count as the row moving.
  const anchorTop = (el: HTMLElement, row: Element) =>
    row.getBoundingClientRect().top -
    (observedContent?.getBoundingClientRect().top ?? 0) -
    el.scrollTop
  /** Where the topmost row on screen is as pinned now; returns how far the old one rose since. */
  const recordAnchor = (el: HTMLElement) => {
    const rose = anchorAt?.el.isConnected ? anchorAt.top - anchorTop(el, anchorAt.el) : undefined
    const top = el.getBoundingClientRect().top
    const row = Array.from(followRows?.() ?? []).find((r) => r.getBoundingClientRect().bottom > top)
    anchorAt = row && observedContent ? { el: row, top: anchorTop(el, row) } : null
    return rose
  }

  // A held drag/pan can pause longer than the scroll-event idle window.
  let pointerPress: { id: number; x: number; y: number; dragging: boolean } | null = null
  let touchMoved = false
  let touchY: number | null = null
  // The last scroll input was a lifted pan, so its momentum may still be coasting.
  // Not timed: iOS coasts off the main thread, and a busy page can go longer than
  // any idle window between scroll events while the list is still moving.
  let flinging = false
  type InputIntent = 'up' | 'down' | 'position' | null
  let inputIntent: InputIntent = null

  const gestureHeld = () => pointerPress?.dragging === true || touchMoved
  const gestureActive = () => idleTimer !== null || gestureHeld()
  const direction = (delta: number): InputIntent => (delta < 0 ? 'up' : delta > 0 ? 'down' : null)

  const threshold = () => (isMobile.value ? MOBILE_THRESHOLD : DESKTOP_THRESHOLD)

  const recomputeArrived = (el: HTMLElement) => {
    arrivedBottom.value = computeAtBottom(el.scrollTop, el.scrollHeight, el.clientHeight, 2)
  }

  const recomputeAtBottom = (el: HTMLElement) => {
    recomputeArrived(el)
    atBottom.value = computeAtBottom(el.scrollTop, el.scrollHeight, el.clientHeight, threshold())
  }

  /** Open (or extend) the user-gesture window; it also closes the follow gate. */
  const markScrolling = () => {
    if (idleTimer) clearTimeout(idleTimer)
    idleTimer = setTimeout(() => {
      idleTimer = null
      if (!gestureHeld()) inputIntent = null
      // Growth may have finished while input held the gate closed. Resume a
      // retained follow intent without waiting for another resize or token.
      pin({ requireGenerating: false })
    }, SCROLL_IDLE_MS)
  }

  const isLayoutClamp = (el: HTMLElement) => {
    const range = el.scrollHeight - el.clientHeight
    return (
      lastPinnedPosition !== null &&
      range < lastPinnedPosition.range &&
      el.scrollTop < lastPinnedPosition.top &&
      Math.abs(el.scrollTop - Math.max(0, range)) <= 1
    )
  }

  const handleScroll = () => {
    const el = scrollRef.value
    if (!el) return

    const target = programmaticTarget
    programmaticTarget = null
    // Our own write already set arrival. Its echo can measure growth that the
    // observer corrects in this same frame; re-measuring would flash BackBottom.
    if (target !== null && Math.abs(el.scrollTop - target) < 1) {
      return
    }

    // Strict arrival tracks the real offset for every other scroll.
    recomputeArrived(el)

    if (smoothActive) return

    if (gestureActive()) {
      // Input establishes intent. Layout changes cannot turn an upward gesture
      // into a downward one, or invalidate arrival using an obsolete gap.
      if (inputIntent === 'up') atBottom.value = false
      else if (inputIntent === 'down') {
        if (computeAtBottom(el.scrollTop, el.scrollHeight, el.clientHeight, REATTACH_SLACK))
          atBottom.value = true
      } else if (inputIntent === 'position') {
        // Scrollbar presses and focus navigation choose a position directly.
        atBottom.value = arrivedBottom.value
      }
      markScrolling()
      forgetPin()
      return
    }

    // Layout can maintain following, but cannot reattach a history reader.
    if (!atBottom.value) return
    if (isLayoutClamp(el)) {
      lastPinnedPosition = { top: el.scrollTop, range: el.scrollHeight - el.clientHeight }
      if (followRows) recordAnchor(el)
      alignBottomPaint(el)
      return
    }
    const near = computeAtBottom(el.scrollTop, el.scrollHeight, el.clientHeight, threshold())
    if (isGenerating.value || (near && lastPinnedPosition !== null)) writeToBottom(el)
    else if (!near) atBottom.value = false
  }

  // The keyboard motion (useVisualViewport) relays out once, then paints the
  // content lower than its layout with a transform that eases back to zero.
  // Transformed boxes still extend the scroll range, so while it plays the
  // browser's bottom lies below the real end of the conversation. Writing there
  // throws the last bubble above the composer, and it drops back once the
  // transform is gone. Land on the laid-out bottom instead.
  const settleAboveTransformedOverflow = (viewport: HTMLElement) => {
    const content = observedContent
    if (!content?.isConnected) return
    const shift = translateY(getComputedStyle(content).transform)
    if (shift <= 0.5) return
    const style = getComputedStyle(viewport)
    const bottom =
      viewport.getBoundingClientRect().bottom -
      (parseFloat(style.borderBottomWidth) || 0) -
      (parseFloat(style.paddingBottom) || 0)
    const past = bottom - (content.getBoundingClientRect().bottom - shift)
    if (past > 0.5) viewport.scrollTop = Math.max(0, viewport.scrollTop - past)
  }

  /**
   * Instant write that registers itself as programmatic. With `follow`, the content
   * is painted where it was and carried to where the write put it.
   */
  const writeToBottom = (el: HTMLElement, follow = false) => {
    // A follow paints the content off its layout, extending the range; measure the
    // layout alone. It is painted back below, in this same task.
    observedContent?.style.removeProperty('translate')
    const pinnedBefore = lastPinnedPosition
    const previous = el.scrollTop
    const range = el.scrollHeight - el.clientHeight
    // A completed tool can shrink before the next tool enters. The browser
    // clamps scrollTop immediately but delivers its scroll event next frame,
    // when the new row may already be growing. Even an unchanged write here
    // must acknowledge that pending clamp rather than pause following as if
    // the user scrolled. Only accept a shrink from our last pinned position.
    const clampedByLayout = isLayoutClamp(el)
    // scrollHeight/clientHeight are rounded integers; the real scroll range
    // can be fractional. Let the browser clamp to its actual bottom instead of
    // subtracting rounded metrics or leaving a <1px gap during each new line.
    el.scrollTop = el.scrollHeight
    settleAboveTransformedOverflow(el)
    // An unchanged/clamped write generates no event. Preserve an earlier
    // pending target rather than classifying the next manual scroll as ours.
    if (el.scrollTop !== previous || clampedByLayout) programmaticTarget = el.scrollTop
    lastPinnedPosition = { top: el.scrollTop, range }
    alignBottomPaint(el)
    arrivedBottom.value = true
    // Growth since the reader last saw it pinned (a shrink and regrow within one
    // frame nets out) pushes everything above it up as fast as what grew: that is
    // followed. A shrink is a block folding on its own spring; what is below it stays.
    let grown = el.scrollTop - (pinnedBefore?.top ?? previous)
    // Only what the scroll moved AND the topmost row on screen rose by: a row above the
    // viewport re-measured (the list's own sizes settling) moves the scroll, a fold
    // above in a page that cannot scroll moves the row, and neither shows growth.
    const rose = followRows ? recordAnchor(el) : undefined
    if (rose !== undefined) grown = Math.min(grown, rose)
    if (follow && grown > 0 && !reducedMotion?.matches && followsGrowth?.() !== false)
      followMove(grown)
    else paintFollow()
  }

  const gateOpen = (requireGenerating: boolean) =>
    !smoothActive &&
    atBottom.value &&
    (!requireGenerating || isGenerating.value) &&
    !gestureActive()

  const captureBottomAnchor = () => {
    const viewport = scrollRef.value
    // Capture before Vue patches the tool. Reading the collapsed natural size
    // can clamp scrollTop before WAAPI restores the animation's starting size.
    const pinned =
      viewport &&
      gateOpen(false) &&
      (viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop <= 1 ||
        // A reverse click can land between an animated layout and its observer.
        // Keep the existing pin if the user has not moved since our last write.
        (lastPinnedPosition !== null && Math.abs(viewport.scrollTop - lastPinnedPosition.top) <= 1))
    return (follow = true) => {
      if (!pinned || scrollRef.value !== viewport || !gateOpen(false)) return false
      writeToBottom(viewport, follow)
      // The temporary native clamp can queue a scroll event even if the final
      // position equals the original. Acknowledge that event as our own write.
      programmaticTarget = viewport.scrollTop
      atBottom.value = true
      return true
    }
  }
  provide(captureBottomAnchorKey, captureBottomAnchor)

  /**
   * Re-pin to bottom IF the gate is open. RAF-batched: at most one scrollTop
   * write per frame however many times it's called. Used on content growth.
   */
  const pin = (pinOpts?: { requireGenerating?: boolean }) => {
    const requireGenerating = pinOpts?.requireGenerating ?? true
    if (!gateOpen(requireGenerating)) return
    if (rafId != null) return
    if (!hasRaf) {
      const el = scrollRef.value
      if (el) writeToBottom(el, true)
      return
    }
    rafId = requestAnimationFrame(() => {
      rafId = null
      const el = scrollRef.value
      if (!el) return
      // Re-check at flush time — state may have changed since scheduling (user
      // could have grabbed the scrollbar between the schedule and this frame).
      if (!gateOpen(requireGenerating)) return
      writeToBottom(el, true)
    })
  }

  /**
   * Unconditional scroll to bottom (bypasses the gate) that SETTLES: it writes
   * to the bottom now and keeps re-pinning over the next frames until the
   * content height stops growing, so async layout (MdPreview parse, an H1's
   * taller line, a just-appended bubble) can't leave the last line half-cut.
   *
   * Uses instant writes, NOT smooth scroll: a smooth scrollTo locks its target
   * at the (not-yet-final) height when it starts AND emits a storm of scroll
   * events at intermediate positions that look like user input and gate off
   * the follow-up re-pins.
   *
   * Aborts as soon as a user gesture takes control.
   */
  const forceToBottom = () => {
    if (smoothActive) return
    const el = scrollRef.value
    if (!el) return

    if (settleRaf != null && hasRaf) cancelAnimationFrame(settleRaf)
    settleRaf = null

    writeToBottom(el)
    atBottom.value = true // optimistic: hide BackBottom immediately

    if (!hasRaf) return

    let frames = 0
    let lastHeight = el.scrollHeight
    let stableFrames = 0
    const step = () => {
      settleRaf = null
      const node = scrollRef.value
      if (!node) return
      // Bail if the user grabbed the scrollbar mid-settle — don't fight them.
      if (gestureActive()) return
      writeToBottom(node)
      const h = node.scrollHeight
      // Two consecutive stable frames → layout settled, stop early.
      stableFrames = h === lastHeight ? stableFrames + 1 : 0
      lastHeight = h
      frames += 1
      if (stableFrames >= 2 || frames >= SETTLE_MAX_FRAMES) return
      settleRaf = requestAnimationFrame(step)
    }
    settleRaf = requestAnimationFrame(step)
  }

  const cancelSmooth = () => {
    smoothActive = false
    if (smoothRaf != null && hasRaf) cancelAnimationFrame(smoothRaf)
    smoothRaf = null
  }

  // The reader takes over: no way back to the bottom is left waiting to write.
  const stopReturning = () => {
    cancelSmooth()
    if (settleRaf != null && hasRaf) cancelAnimationFrame(settleRaf)
    settleRaf = null
    if (rafId != null && hasRaf) cancelAnimationFrame(rafId)
    rafId = null
  }

  // What a scroll up does to following, without the scroll: a follow motion already
  // running still plays to its end.
  const detach = () => {
    stopReturning()
    atBottom.value = false
    forgetPin()
  }
  provide(detachFromBottomKey, detach)

  const beginInput = (intent: InputIntent) => {
    inputIntent = intent
    flinging = false
    stopReturning()
    markScrolling()
  }

  const interrupt = (event: Event) => {
    if (event.type === 'wheel') {
      const wheel = event as WheelEvent
      const intent = direction(wheel.deltaY)
      if (intent && !wheel.ctrlKey) beginInput(intent)
    } else if (event.type === 'keydown') {
      const key = event as KeyboardEvent
      if (
        (key.target as Element | null)?.closest?.(
          'input, textarea, select, [contenteditable="true"]'
        )
      )
        return
      if (['ArrowUp', 'PageUp', 'Home'].includes(key.key)) beginInput('up')
      else if (['ArrowDown', 'PageDown', 'End'].includes(key.key)) beginInput('down')
      else if (key.key === ' ') {
        // Space on a focused button presses it instead of scrolling.
        if (!(key.target as Element | null)?.closest?.('button, summary, [role="button"]'))
          beginInput(key.shiftKey ? 'up' : 'down')
      } else if (key.key === 'Tab') beginInput('position')
    } else if (event.type === 'pointerdown') {
      const pointer = event as PointerEvent
      if (pointer.pointerType !== 'mouse' || pointer.button !== 0) return
      inputIntent = null
      pointerPress = {
        id: pointer.pointerId,
        x: pointer.clientX,
        y: pointer.clientY,
        dragging: event.target === scrollRef.value,
      }
      if (pointerPress.dragging) beginInput('position')
    } else if (event.type === 'touchstart') {
      inputIntent = null
      flinging = false // a finger on the list stops its momentum
      touchY = (event as TouchEvent).touches[0]?.clientY ?? null
      touchMoved = false
    } else if (event.type === 'touchmove') {
      const y = (event as TouchEvent).touches[0]?.clientY
      if (y === undefined || touchY === null) return
      const intent = direction(touchY - y)
      touchY = y
      if (intent) {
        touchMoved = true
        beginInput(intent)
      }
    }
  }

  // Selection drags and their release can leave the scroller.
  const movePointer = (event: PointerEvent) => {
    if (!pointerPress || event.pointerId !== pointerPress.id || !(event.buttons & 1)) return
    if (
      !pointerPress.dragging &&
      Math.hypot(event.clientX - pointerPress.x, event.clientY - pointerPress.y) < 4
    )
      return
    const intent = direction(event.clientY - pointerPress.y)
    pointerPress.x = event.clientX
    pointerPress.y = event.clientY
    pointerPress.dragging = true
    beginInput(intent ?? inputIntent)
  }

  const releasePointer = () => {
    // A final native scroll event may arrive after release.
    if (pointerPress?.dragging) markScrolling()
    pointerPress = null
  }
  // Momentum keeps scrolling after a pan lifts; keep that continuation the
  // user's. A plain tap opens no window for the layout its click triggers.
  const releaseTouch = () => {
    if (touchMoved) {
      markScrolling()
      flinging = true
    }
    touchMoved = false
    touchY = null
  }

  // A tap on the bottom button lands outside the scroller, so iOS keeps
  // decelerating the fling, and scrollTop writes do not cancel it: the leftover
  // velocity carries the view off the bottom again. Disabling scrolling for a
  // frame drops it. Only after a touch fling: a classic scrollbar would give up
  // its gutter for that frame.
  const stopMomentum = (el: HTMLElement) => {
    if (!flinging || !hasRaf) return
    flinging = false
    const overflow = el.style.overflowY
    el.style.overflowY = 'hidden'
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        el.style.overflowY = overflow
      })
    )
  }

  const smoothToBottom = () => {
    const el = scrollRef.value
    if (!el) return
    stopMomentum(el)
    cancelSmooth()
    if (!hasRaf || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) {
      forceToBottom()
      return
    }
    if (settleRaf != null) cancelAnimationFrame(settleRaf)
    if (rafId != null) cancelAnimationFrame(rafId)
    settleRaf = rafId = null
    releasePaintOffset()
    smoothActive = true
    const initialTop = el.scrollTop
    const distance = Math.max(0, el.scrollHeight - el.clientHeight - initialTop)
    const duration = Math.min(650, Math.max(300, distance * 0.18))
    let started: number | undefined
    const step = (now: number) => {
      if (!smoothActive || scrollRef.value !== el) {
        cancelSmooth()
        return
      }
      started ??= now
      const progress = Math.min(1, (now - started) / duration)
      const ease = 1 - Math.pow(1 - progress, 3)
      const target = Math.max(0, el.scrollHeight - el.clientHeight)
      el.scrollTop = initialTop + (target - initialTop) * ease
      programmaticTarget = el.scrollTop
      recomputeArrived(el)
      if (progress < 1) {
        smoothRaf = requestAnimationFrame(step)
      } else {
        cancelSmooth()
        if (idleTimer) clearTimeout(idleTimer)
        idleTimer = null
        inputIntent = null
        forceToBottom()
      }
    }
    smoothRaf = requestAnimationFrame(step)
  }

  const start = () => {
    const el = scrollRef.value
    if (!el) return
    el.addEventListener('scroll', handleScroll, { passive: true })
    for (const type of ['wheel', 'touchstart', 'touchmove', 'pointerdown', 'keydown'])
      el.addEventListener(type, interrupt, { passive: true })
    for (const type of ['touchend', 'touchcancel'])
      el.addEventListener(type, releaseTouch, { passive: true })
    for (const type of ['pointerup', 'pointercancel'])
      window.addEventListener(type, releasePointer, { passive: true })
    window.addEventListener('pointermove', movePointer, { passive: true })
    recomputeAtBottom(el)
  }

  /** Re-pin on async content growth (mermaid render, late images). Not gated on
   *  generating, so it also keeps a resting view stuck when a block expands. */
  const observeContent = (el: HTMLElement | null) => {
    if (!el || typeof ResizeObserver === 'undefined') return
    ro?.disconnect()
    releasePaintOffset()
    releaseFollow()
    observedContent = el
    originalTop = el.style.top
    let previousViewportHeight = scrollRef.value?.clientHeight ?? 0
    ro = new ResizeObserver((entries = []) => {
      // ResizeObserver runs after layout, before paint. Deferring this write to
      // RAF would paint the taller reasoning block first, pushing the waiting
      // bubble down, then pull it back up next frame. Follow the measured height
      // in this same paint; changing scrollTop does not resize the observed box.
      const viewport = scrollRef.value
      if (!viewport) return
      recomputeArrived(viewport)
      const viewportResized = entries.some((entry) => entry.target === viewport)
      const contentResized = entries.some((entry) => entry.target === observedContent)
      // A keyboard resize follows only an already pinned viewport. The wider
      // content-growth threshold must not pull someone reading history down.
      const wasPinned = viewport.scrollHeight - viewport.scrollTop - previousViewportHeight <= 1
      previousViewportHeight = viewport.clientHeight
      if (gateOpen(false) && (!viewportResized || contentResized || wasPinned)) {
        // The keyboard motion moves the content for a viewport change itself.
        writeToBottom(viewport, !viewportResized)
      }
    })
    ro.observe(el)
    if (scrollRef.value) ro.observe(scrollRef.value)
  }

  // When generation finishes, the final block (often an H1 / heading whose line
  // box is taller than a normal line) lays out a frame or two later. If we were
  // stuck to the bottom, settle onto it so that last line isn't half-cut.
  watch(isGenerating, (gen, was) => {
    if (was && !gen && gateOpen(false)) {
      forceToBottom()
    }
  })

  onUnmounted(() => {
    cancelSmooth()
    releasePaintOffset()
    releaseFollow()
    const el = scrollRef.value
    if (el) {
      el.removeEventListener('scroll', handleScroll)
      for (const type of ['wheel', 'touchstart', 'touchmove', 'pointerdown', 'keydown'])
        el.removeEventListener(type, interrupt)
      for (const type of ['touchend', 'touchcancel']) el.removeEventListener(type, releaseTouch)
    }
    for (const type of ['pointerup', 'pointercancel'])
      window.removeEventListener(type, releasePointer)
    window.removeEventListener('pointermove', movePointer)
    if (idleTimer) clearTimeout(idleTimer)
    if (rafId != null && hasRaf) cancelAnimationFrame(rafId)
    if (settleRaf != null && hasRaf) cancelAnimationFrame(settleRaf)
    ro?.disconnect()
    idleTimer = null
    rafId = null
    settleRaf = null
    ro = null
  })

  return {
    atBottom,
    arrivedBottom,
    smoothToBottom,
    cancelSmooth,
    pin,
    forceToBottom,
    start,
    observeContent,
    detach,
    captureBottomAnchor,
  }
}
