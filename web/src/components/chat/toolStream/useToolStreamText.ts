import { computed, onScopeDispose, ref, shallowRef, watch, type ComputedRef } from 'vue'
import {
  STREAM_SPRING,
  lagNeed,
  stepStreamFollow,
  type StreamLagMark,
} from '@/components/chat/messageBubble/useStreamingText'
import {
  STREAM_REVEAL_DURATION,
  fadeOpacity,
} from '@/components/chat/messageBubble/useSmoothStreamPresentation'

export interface StreamFadeRun {
  start: number
  end: number
  opacity: number
}

export interface StreamTextSlice {
  start: number
  text: string
  opacity: number
}

export interface UseToolStreamTextOptions {
  streaming?: () => boolean
  finish?: () => boolean
  pace?: boolean | (() => boolean)
  budgetMs?: number
}

export interface UseToolStreamTextResult {
  text: ComputedRef<string>
  runs: ComputedRef<readonly StreamFadeRun[]>
  pending: ComputedRef<boolean>
  complete: ComputedRef<boolean>
}

interface InternalFadeRun {
  start: number
  end: number
  born: number
  frameAge: number
}

const segmenter =
  typeof Intl.Segmenter === 'function'
    ? new Intl.Segmenter(undefined, { granularity: 'grapheme' })
    : undefined

function segmentGraphemes(text: string): string[] {
  if (!text) return []
  if (segmenter) {
    const out: string[] = []
    for (const part of segmenter.segment(text)) out.push(part.segment)
    return out
  }
  return [...text]
}

const reducedMotion = () =>
  typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches

const hasRaf = () => typeof requestAnimationFrame === 'function'

/**
 * Split `text[from, to)` into contiguous slices paired with their active fade opacity.
 * Settled regions outside any active fade run carry `opacity: 1`.
 */
export function sliceStreamRuns(
  text: string,
  runs: readonly StreamFadeRun[],
  from = 0,
  to = text.length
): StreamTextSlice[] {
  const startBound = Math.max(0, from)
  const endBound = Math.min(text.length, to)
  if (startBound >= endBound) return []
  if (!runs.length) {
    return [{ start: startBound, text: text.slice(startBound, endBound), opacity: 1 }]
  }

  const intersecting = runs
    .filter((run) => run.end > startBound && run.start < endBound)
    .sort((a, b) => a.start - b.start)

  if (!intersecting.length) {
    return [{ start: startBound, text: text.slice(startBound, endBound), opacity: 1 }]
  }

  const slices: StreamTextSlice[] = []
  let cursor = startBound
  for (const run of intersecting) {
    const s = Math.max(cursor, run.start)
    const e = Math.min(endBound, run.end)
    if (e <= s) continue
    if (s > cursor) {
      slices.push({ start: cursor, text: text.slice(cursor, s), opacity: 1 })
    }
    slices.push({
      start: s,
      text: text.slice(s, e),
      opacity: Math.min(1, Math.max(0, run.opacity)),
    })
    cursor = e
  }
  if (cursor < endBound) {
    slices.push({ start: cursor, text: text.slice(cursor, endBound), opacity: 1 })
  }
  return slices
}

/**
 * Opacity for a file line's gutter number when a newly streamed line enters.
 * Settled lines and line 1 (`lineStart <= 0`) return `undefined` so existing
 * gutters never re-fade on intra-line appends.
 */
export function lineNumberOpacity(
  lineStart: number,
  runs: readonly StreamFadeRun[]
): number | undefined {
  if (lineStart <= 0 || !runs.length) return undefined
  for (const run of runs) {
    if (run.opacity < 1 && lineStart >= run.start && lineStart < run.end) {
      return run.opacity
    }
  }
  return undefined
}

/**
 * View-only streaming text smoother for tool bubbles: paces prefix extensions
 * on a critically damped spring when streaming, and animates newly revealed
 * substrings via frame-driven inline fade runs that disappear once settled.
 */
export function useToolStreamText(
  source: () => string,
  options?: UseToolStreamTextOptions
): UseToolStreamTextResult {
  const initial = source()
  const display = ref(initial)
  const runs = shallowRef<readonly StreamFadeRun[]>([])
  const pending = ref(false)

  let ingested = initial
  let queue: string[] = []
  let ingestedCount = segmentGraphemes(initial).length
  let releasedCount = ingestedCount
  let position = ingestedCount
  let speed = 0
  let marks: StreamLagMark[] = []
  let fadeRuns: InternalFadeRun[] = []

  let rafId: number | null = null
  let lastTs = 0

  const isStreaming = () => options?.streaming?.() ?? false
  const isFinished = () => options?.finish?.() ?? false
  const paceEnabled = () => {
    if (options?.pace === undefined) return !!options?.streaming
    return typeof options.pace === 'function' ? options.pace() : options.pace
  }

  const stop = () => {
    if (rafId !== null && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(rafId)
    }
    rafId = null
    lastTs = 0
  }

  const syncRuns = (now: number) => {
    const active: InternalFadeRun[] = []
    const exposed: StreamFadeRun[] = []
    for (const run of fadeRuns) {
      const age = Math.max(now - run.born, run.frameAge)
      if (age >= STREAM_REVEAL_DURATION) continue
      active.push(run)
      exposed.push({
        start: run.start,
        end: run.end,
        opacity: fadeOpacity(age),
      })
    }
    fadeRuns = active
    if (exposed.length > 0 || runs.value.length > 0) {
      runs.value = exposed
    }
  }

  const addFadeRun = (start: number, end: number, now: number) => {
    if (end <= start) return
    fadeRuns.push({ start, end, born: now, frameAge: 0 })
  }

  const snap = (next: string) => {
    stop()
    ingested = next
    display.value = next
    queue = []
    marks = []
    fadeRuns = []
    if (runs.value.length > 0) runs.value = []
    ingestedCount = releasedCount = position = segmentGraphemes(next).length
    speed = 0
    if (pending.value) pending.value = false
  }

  const snapPrefixWithFade = (next: string) => {
    const prevLen = display.value.length
    ingested = next
    display.value = next
    queue = []
    marks = []
    ingestedCount = releasedCount = position = segmentGraphemes(next).length
    speed = 0
    if (pending.value) pending.value = false
    if (next.length > prevLen) {
      const now = performance.now()
      addFadeRun(prevLen, next.length, now)
      syncRuns(now)
    }
  }

  const releaseCount = (dt: number, elapsed: number): number => {
    const len = queue.length
    if (len === 0) return 0
    if (isFinished()) {
      position = ingestedCount
      speed = 0
      return len
    }
    const need = lagNeed(marks, position, releasedCount, elapsed)
    const [nextPos, nextSpeed] = stepStreamFollow({
      position,
      speed,
      ingested: ingestedCount,
      released: releasedCount,
      dt,
      elapsed,
      need,
      budgetMs: options?.budgetMs,
    })
    const n = Math.min(Math.floor(nextPos) - releasedCount, STREAM_SPRING.MAX_CHARS_PER_FRAME, len)
    position = Math.min(nextPos, releasedCount + n + 1)
    speed = nextSpeed
    return n
  }

  const tick = (ts: number) => {
    rafId = null
    const elapsed = lastTs ? Math.max(0, ts - lastTs) : 16
    const frameAdvance = lastTs ? Math.max(0, ts - lastTs) : 0
    const dt = Math.min(elapsed, STREAM_SPRING.DT_CAP)
    lastTs = ts

    for (const run of fadeRuns) {
      run.frameAge += frameAdvance
    }

    const now = performance.now()
    if (queue.length > 0) {
      const n = releaseCount(dt, elapsed)
      if (n > 0) {
        const start = display.value.length
        display.value += queue.splice(0, n).join('')
        const end = display.value.length
        releasedCount += n
        position = Math.max(position, releasedCount)
        while (marks[0] && marks[0].upTo <= releasedCount) marks.shift()
        addFadeRun(start, end, now)
        if (queue.length === 0) {
          speed = 0
          if (pending.value) pending.value = false
        }
      }
    }

    syncRuns(now)

    if (queue.length > 0 || fadeRuns.length > 0) {
      schedule()
    } else {
      lastTs = 0
    }
  }

  const schedule = () => {
    if (rafId !== null) return
    if (!hasRaf() || reducedMotion()) {
      snap(ingested)
      return
    }
    rafId = requestAnimationFrame(tick)
  }

  watch(
    () => [source(), isStreaming(), isFinished(), paceEnabled()] as const,
    ([next, streaming, finish, pace]) => {
      if (reducedMotion() || !hasRaf()) {
        if (next !== display.value || queue.length > 0 || fadeRuns.length > 0) {
          snap(next)
        } else {
          ingested = next
        }
        return
      }

      if (next === ingested) {
        if (queue.length > 0 && (finish || !pace)) {
          snapPrefixWithFade(next)
          if (fadeRuns.length > 0) schedule()
        } else if (queue.length > 0) {
          schedule()
        }
        return
      }

      if (!next.startsWith(ingested)) {
        snap(next)
        return
      }

      const shouldPace = pace && (streaming || queue.length > 0) && !finish
      if (!shouldPace) {
        snapPrefixWithFade(next)
        if (fadeRuns.length > 0) schedule()
        return
      }

      const added = next.slice(ingested.length)
      const tail = queue.pop()
      const segmentInput = tail !== undefined ? tail + added : added
      for (const g of segmentGraphemes(segmentInput)) queue.push(g)
      ingested = next
      ingestedCount = releasedCount + queue.length
      marks.push({
        upTo: ingestedCount,
        remainingMs: options?.budgetMs || STREAM_SPRING.MAX_LAG_MS,
      })
      if (queue.length > 0 && !pending.value) pending.value = true
      schedule()
    }
  )

  onScopeDispose(() => {
    stop()
    queue = []
    marks = []
    fadeRuns = []
  })

  return {
    text: computed(() => display.value),
    runs: computed(() => runs.value),
    pending: computed(() => pending.value),
    complete: computed(() => !isStreaming() && !pending.value),
  }
}
