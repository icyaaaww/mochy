import { vi } from 'vitest'

export interface RafClock {
  flushFrame: (deltaMs?: number) => void
  drain: (maxFrames?: number, deltaMs?: number) => void
  setReducedMotion: (reduced: boolean) => void
  rafQueue: Map<number, (ts: number) => void>
  now: () => number
  restore: () => void
}

/**
 * Deterministic fake `requestAnimationFrame` + `performance.now` + `matchMedia`
 * clock for testing spring-paced streaming and inline fade loops.
 */
export function installRafClock(): RafClock {
  let currentNow = 0
  let nextRafId = 1
  let reducedMotion = false
  const rafQueue = new Map<number, (ts: number) => void>()

  const perfSpy = vi.spyOn(performance, 'now').mockImplementation(() => currentNow)
  vi.stubGlobal('requestAnimationFrame', (cb: (ts: number) => void) => {
    const id = nextRafId++
    rafQueue.set(id, cb)
    return id
  })
  vi.stubGlobal('cancelAnimationFrame', (id: number) => {
    rafQueue.delete(id)
  })
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: reducedMotion && query === '(prefers-reduced-motion: reduce)',
    media: query,
    onchange: null,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    dispatchEvent: vi.fn(),
  }))

  const flushFrame = (deltaMs = 16) => {
    currentNow += deltaMs
    const entries = [...rafQueue.entries()]
    rafQueue.clear()
    for (const [, cb] of entries) cb(currentNow)
  }

  const drain = (maxFrames = 500, deltaMs = 16) => {
    let count = 0
    while (rafQueue.size > 0 && count++ < maxFrames) {
      flushFrame(deltaMs)
    }
  }

  const setReducedMotion = (reduced: boolean) => {
    reducedMotion = reduced
  }

  const restore = () => {
    rafQueue.clear()
    perfSpy.mockRestore()
    vi.unstubAllGlobals()
  }

  return {
    flushFrame,
    drain,
    setReducedMotion,
    rafQueue,
    now: () => currentNow,
    restore,
  }
}
