import { effectScope, nextTick, ref, type EffectScope } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { STREAM_STALL_DELAY } from './messageBubble/useStreamCursor'
import {
  STALL_INDICATOR_ATTR,
  STALL_MIN_SHOW_MS,
  useStallIndicator,
  useStallPill,
} from './useStallIndicator'

let scope: EffectScope
let root: HTMLElement
let mounted = false
let tail: HTMLElement

// Lets MutationObserver records (microtasks) and post-flush watchers land.
const settle = async () => {
  await Promise.resolve()
  await nextTick()
}

function setup(armedInitially = true) {
  root = document.createElement('div')
  root.innerHTML = '<div data-index="0"><p>first</p></div><div data-index="1"><p>last</p></div>'
  tail = root.lastElementChild as HTMLElement
  document.body.append(root)
  mounted = true
  const armed = ref(armedInitially)
  const rootRef = ref<Element | null>(root)
  scope = effectScope()
  const { stalled } = scope.run(() => useStallIndicator({ root: rootRef, armed }))!
  return { stalled, armed, rootRef }
}

// Waits just short of the delay, then lets it lapse: true when it stalled only at the end.
async function stallsAfterFullDelay(stalled: { value: boolean }) {
  vi.advanceTimersByTime(STREAM_STALL_DELAY - 1)
  if (stalled.value) return false
  vi.advanceTimersByTime(1)
  return stalled.value
}

beforeEach(() => vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] }))
afterEach(() => {
  if (mounted) {
    scope.stop()
    root.remove()
    mounted = false
  }
  vi.useRealTimers()
})

describe('useStallIndicator', () => {
  it('stalls once armed output stays unchanged for the delay', async () => {
    const { stalled } = setup()
    await settle()
    expect(await stallsAfterFullDelay(stalled)).toBe(true)
  })

  it('never stalls while disarmed', async () => {
    const { stalled } = setup(false)
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY * 10)
    expect(stalled.value).toBe(false)
  })

  it('clears at once on new text and waits a full delay again', async () => {
    const { stalled } = setup()
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY)
    expect(stalled.value).toBe(true)
    tail.querySelector('p')!.firstChild!.textContent = 'last, and more'
    await settle()
    expect(stalled.value).toBe(false)
    expect(await stallsAfterFullDelay(stalled)).toBe(true)
  })

  it('counts elements a row adds or drops (markdown re-render, tool output)', async () => {
    const { stalled } = setup()
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY - 100)
    tail.append(document.createElement('pre'))
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY - 100)
    expect(stalled.value).toBe(false)
    tail.querySelector('pre')!.remove()
    await settle()
    expect(await stallsAfterFullDelay(stalled)).toBe(true)
  })

  it('keeps waiting through plan clock ticks until actual tool output arrives', async () => {
    const { stalled } = setup()
    const clock = document.createElement('span')
    clock.dataset.elapsedTime = ''
    clock.textContent = '0:00'
    root.firstElementChild?.append(clock)
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY)
    clock.textContent = '0:01'
    await settle()
    expect(stalled.value).toBe(true)
    const tick = clock.firstChild
    if (!tick) throw new Error('Missing elapsed time')
    tick.textContent = '0:02'
    await settle()
    expect(stalled.value).toBe(true)
    tail.append('tool output')
    await settle()
    expect(stalled.value).toBe(false)
  })

  it('ignores attribute-only changes (status lamps, cursor transforms, motion styles)', async () => {
    const { stalled } = setup()
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY / 2)
    tail.className = 'is-stalled'
    tail.style.transform = 'translateX(4px)'
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY / 2)
    expect(stalled.value).toBe(true)
  })

  it('ignores Vue placeholders and template whitespace', async () => {
    const { stalled } = setup()
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY / 2)
    tail.append(document.createComment('v-if'), document.createTextNode('\n  '))
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY / 2)
    expect(stalled.value).toBe(true)
  })

  it('counts a row appended at the end of the list', async () => {
    const { stalled } = setup()
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY - 100)
    const row = document.createElement('div')
    row.textContent = 'next step'
    root.append(row)
    await settle()
    expect(await stallsAfterFullDelay(stalled)).toBe(true)
  })

  it('ignores rows virtualization mounts or unmounts above the tail', async () => {
    const { stalled } = setup()
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY / 2)
    const scrolledIn = document.createElement('div')
    scrolledIn.textContent = 'history'
    root.prepend(scrolledIn)
    root.firstElementChild!.nextElementSibling!.remove()
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY / 2)
    expect(stalled.value).toBe(true)
  })

  it('ignores rows that only move (a reorder re-inserts the same nodes)', async () => {
    const { stalled } = setup()
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY / 2)
    // insertBefore of a node already in the list: one remove and one add of the same node.
    root.append(root.firstElementChild!)
    tail.append(tail.firstElementChild!)
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY / 2)
    expect(stalled.value).toBe(true)
  })

  it('does not count its own indicator showing or hiding', async () => {
    const { stalled } = setup()
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY)
    expect(stalled.value).toBe(true)
    const pill = document.createElement('div')
    pill.setAttribute(STALL_INDICATOR_ATTR, 'true')
    pill.innerHTML = '<div class="typing-dots"><span></span></div>'
    tail.append(pill)
    await settle()
    expect(stalled.value).toBe(true)
    pill.remove()
    await settle()
    expect(stalled.value).toBe(true)
  })

  it('clears at once when disarmed and restarts the full delay when re-armed', async () => {
    const { stalled, armed } = setup()
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY)
    expect(stalled.value).toBe(true)
    armed.value = false
    await settle()
    expect(stalled.value).toBe(false)
    tail.textContent = 'changed while disarmed'
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY * 2)
    expect(stalled.value).toBe(false)
    armed.value = true
    await settle()
    expect(await stallsAfterFullDelay(stalled)).toBe(true)
  })

  it('follows the list element when it is replaced', async () => {
    const { stalled, rootRef } = setup()
    await settle()
    const next = document.createElement('div')
    next.innerHTML = '<div><p>other</p></div>'
    document.body.append(next)
    rootRef.value = next
    await settle()
    vi.advanceTimersByTime(STREAM_STALL_DELAY - 100)
    next.querySelector('p')!.textContent = 'moving'
    await settle()
    expect(await stallsAfterFullDelay(stalled)).toBe(true)
    next.remove()
  })

  it('stops its timer when its scope ends', async () => {
    const { stalled } = setup()
    await settle()
    scope.stop()
    vi.advanceTimersByTime(STREAM_STALL_DELAY * 2)
    expect(stalled.value).toBe(false)
  })
})

describe('useStallPill', () => {
  let pillScope: EffectScope
  const setupPill = (ownRow = false) => {
    const released = vi.fn()
    pillScope = effectScope()
    const pill = pillScope.run(() =>
      useStallPill({ opensOwnRow: () => ownRow, onRelease: released })
    )!
    return { pill, released }
  }
  afterEach(() => pillScope?.stop())

  it('holds the display for the minimum, then lets it play on under the dots', () => {
    const { pill, released } = setupPill()
    pill.show()
    expect(pill.phase.value).toBe('holding')
    expect(pill.visible.value).toBe(true)
    expect(pill.frozen.value).toBe(true)
    vi.advanceTimersByTime(STALL_MIN_SHOW_MS - 1)
    expect(pill.frozen.value).toBe(true)
    vi.advanceTimersByTime(1)
    expect(pill.phase.value).toBe('live')
    expect(pill.visible.value).toBe(true)
    expect(pill.frozen.value).toBe(false)
    expect(released).not.toHaveBeenCalled()
  })

  it('with nothing taking them away, they stay up however long the wait', () => {
    const { pill, released } = setupPill()
    pill.show()
    vi.advanceTimersByTime(STALL_MIN_SHOW_MS + 30_000)
    expect(pill.phase.value).toBe('live')
    expect(released).not.toHaveBeenCalled()
  })

  it('a departure within the minimum takes effect when the minimum ends', () => {
    const { pill, released } = setupPill()
    pill.show()
    vi.advanceTimersByTime(100)
    pill.depart()
    vi.advanceTimersByTime(STALL_MIN_SHOW_MS - 101)
    expect(pill.phase.value).toBe('holding')
    expect(released).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    expect(pill.phase.value).toBe('none')
    expect(pill.visible.value).toBe(false)
    expect(pill.frozen.value).toBe(false)
    expect(released).toHaveBeenCalledOnce()
  })

  it('a departure after the minimum takes effect at once', () => {
    const { pill, released } = setupPill()
    pill.show()
    vi.advanceTimersByTime(STALL_MIN_SHOW_MS + 500)
    pill.depart()
    expect(pill.phase.value).toBe('none')
    expect(released).toHaveBeenCalledOnce()
  })

  it('a reply opening a row of its own: no departure takes them away, only that row', () => {
    const { pill, released } = setupPill(true)
    pill.show()
    pill.depart()
    vi.advanceTimersByTime(STALL_MIN_SHOW_MS)
    expect(pill.phase.value).toBe('live')
    expect(pill.frozen.value).toBe(false)
    pill.depart()
    vi.advanceTimersByTime(5000)
    expect(pill.phase.value).toBe('live')
    expect(released).not.toHaveBeenCalled()
    pill.release()
    expect(pill.phase.value).toBe('none')
    expect(released).toHaveBeenCalledOnce()
  })

  it('released at once within the minimum, with nothing left pending', () => {
    const { pill, released } = setupPill()
    pill.show()
    pill.depart()
    pill.release()
    expect(pill.phase.value).toBe('none')
    expect(released).toHaveBeenCalledOnce()
    vi.advanceTimersByTime(STALL_MIN_SHOW_MS * 2)
    expect(pill.phase.value).toBe('none')
    expect(released).toHaveBeenCalledOnce()
  })

  it('a pending departure does not carry over to the next time they show', () => {
    const { pill, released } = setupPill()
    pill.show()
    pill.depart()
    pill.release()
    pill.show()
    vi.advanceTimersByTime(STALL_MIN_SHOW_MS)
    expect(pill.phase.value).toBe('live')
    expect(released).toHaveBeenCalledOnce()
  })

  it('nothing happens unless shown; repeated departures release once', () => {
    const { pill, released } = setupPill()
    pill.depart()
    pill.release()
    expect(pill.phase.value).toBe('none')
    expect(released).not.toHaveBeenCalled()
    pill.show()
    pill.depart()
    vi.advanceTimersByTime(STALL_MIN_SHOW_MS - 10)
    pill.depart()
    pill.show()
    vi.advanceTimersByTime(10)
    expect(pill.phase.value).toBe('none')
    expect(released).toHaveBeenCalledOnce()
  })
})
