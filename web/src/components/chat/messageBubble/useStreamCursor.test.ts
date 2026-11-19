import { afterEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, ref } from 'vue'
import { MOTION } from '@/shared/motion/tokens'
import { CURSOR_EXIT_DURATION, STREAM_STALL_DELAY, useStreamCursor } from './useStreamCursor'

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

function setup() {
  vi.useFakeTimers()
  const receiving = ref(true)
  const pending = ref(false)
  const displayed = ref('已经显示')
  const scope = effectScope()
  const cursor = scope.run(() => useStreamCursor({ receiving, pending, displayed }))
  if (!cursor) throw new Error('Cursor scope failed')
  return { receiving, pending, displayed, scope, cursor }
}

describe('stream cursor lifecycle', () => {
  it('only stalls after sustained idle reception, and clears immediately on disconnect', () => {
    const { cursor, receiving, scope } = setup()
    vi.advanceTimersByTime(STREAM_STALL_DELAY - 1)
    expect(cursor.stalled.value).toBe(false)
    vi.advanceTimersByTime(1)
    expect(cursor.stalled.value).toBe(true)
    receiving.value = false
    expect(cursor.stalled.value).toBe(false)
    expect(cursor.exiting.value).toBe(true)
    expect(cursor.visible.value).toBe(true)
    vi.advanceTimersByTime(CURSOR_EXIT_DURATION)
    expect(cursor.visible.value).toBe(false)
    vi.advanceTimersByTime(2000)
    expect(cursor.stalled.value).toBe(false)
    scope.stop()
  })

  it('keeps a normal cursor through the buffered tail and final Markdown commit', async () => {
    const { cursor, receiving, pending, displayed, scope } = setup()
    pending.value = true
    receiving.value = false
    vi.advanceTimersByTime(2000)
    expect(cursor.visible.value).toBe(true)
    expect(cursor.stalled.value).toBe(false)
    displayed.value += '最后一个字'
    pending.value = false
    expect(cursor.visible.value).toBe(true)
    cursor.trackRenderedHtml('<p>已经显示</p>')
    expect(cursor.visible.value).toBe(true)
    await nextTick()
    await nextTick()
    expect(cursor.exiting.value).toBe(true)
    expect(cursor.visible.value).toBe(true)
    vi.advanceTimersByTime(CURSOR_EXIT_DURATION)
    expect(cursor.visible.value).toBe(false)
    scope.stop()
  })

  it('stays hidden when a settled message is rewritten in place', async () => {
    const { cursor, receiving, displayed, scope } = setup()
    receiving.value = false
    vi.advanceTimersByTime(CURSOR_EXIT_DURATION)
    expect(cursor.visible.value).toBe(false)
    displayed.value = '同步后的完整内容'
    cursor.trackRenderedHtml('<p>同步后的完整内容</p>')
    expect(cursor.visible.value).toBe(false)
    await nextTick()
    await nextTick()
    expect(cursor.exiting.value).toBe(false)
    expect(cursor.visible.value).toBe(false)
    scope.stop()
  })

  it('does not treat gaps between chunks or pending Markdown as a stalled stream', async () => {
    const { cursor, pending, displayed, scope } = setup()
    vi.advanceTimersByTime(500)
    pending.value = true
    vi.advanceTimersByTime(1000)
    expect(cursor.stalled.value).toBe(false)
    displayed.value += '新字'
    pending.value = false
    vi.advanceTimersByTime(1000)
    expect(cursor.stalled.value).toBe(false)
    cursor.trackRenderedHtml('<p>已经显示</p>')
    await nextTick()
    await nextTick()
    vi.advanceTimersByTime(STREAM_STALL_DELAY)
    expect(cursor.stalled.value).toBe(true)
    scope.stop()
  })

  it('ignores an older render completion and cancels idle work on unmount', async () => {
    const { cursor, receiving, displayed, scope } = setup()
    receiving.value = false
    displayed.value += '一'
    cursor.trackRenderedHtml('<p>已经显示</p>')
    displayed.value += '二'
    await nextTick()
    await nextTick()
    expect(cursor.visible.value).toBe(true)
    cursor.trackRenderedHtml('<p>已经显示</p>')
    await nextTick()
    await nextTick()
    expect(cursor.exiting.value).toBe(true)
    expect(cursor.visible.value).toBe(true)
    vi.advanceTimersByTime(CURSOR_EXIT_DURATION)
    expect(cursor.visible.value).toBe(false)
    receiving.value = true
    scope.stop()
    vi.advanceTimersByTime(STREAM_STALL_DELAY)
    expect(cursor.stalled.value).toBe(false)
  })
  it('cancels the exit when new text arrives and never exits a historical cursor', () => {
    const { cursor, receiving, pending, scope } = setup()
    receiving.value = false
    expect(cursor.exiting.value).toBe(true)
    vi.advanceTimersByTime(200)
    pending.value = true
    expect(cursor.exiting.value).toBe(false)
    vi.advanceTimersByTime(CURSOR_EXIT_DURATION)
    expect(cursor.visible.value).toBe(true)
    scope.stop()

    const history = effectScope()
    const historical = history.run(() =>
      useStreamCursor({
        receiving: ref(false),
        pending: ref(false),
        displayed: ref('历史消息'),
      })
    )
    expect(historical?.visible.value).toBe(false)
    expect(historical?.exiting.value).toBe(false)
    history.stop()
  })

  it('skips the exit for reduced motion and clears its timer on unmount', () => {
    vi.stubGlobal('matchMedia', () => ({ matches: true }))
    const { cursor, receiving, scope } = setup()
    receiving.value = false
    expect(cursor.visible.value).toBe(false)
    expect(cursor.exiting.value).toBe(false)
    scope.stop()
    vi.stubGlobal('matchMedia', () => ({ matches: false }))
    const normal = setup()
    normal.receiving.value = false
    expect(normal.cursor.exiting.value).toBe(true)
    normal.scope.stop()
    expect(vi.getTimerCount()).toBe(0)
  })
  it('waits for glyph fade and cursor travel before starting the exit', () => {
    vi.useFakeTimers()
    const scope = effectScope()
    const motionPending = ref(true)
    const cursor = scope.run(() =>
      useStreamCursor({
        receiving: ref(false),
        pending: ref(false),
        displayed: ref('最后一个字'),
        motionPending,
      })
    )
    expect(cursor?.visible.value).toBe(true)
    expect(cursor?.exiting.value).toBe(false)
    motionPending.value = false
    expect(cursor?.exiting.value).toBe(true)
    vi.advanceTimersByTime(CURSOR_EXIT_DURATION)
    expect(cursor?.visible.value).toBe(false)
    scope.stop()
  })

  describe('handoff to a successor (a tool call right after the text)', () => {
    function handoffSetup() {
      vi.useFakeTimers()
      const receiving = ref(true)
      const pending = ref(false)
      const handedOff = ref(false)
      const scope = effectScope()
      const cursor = scope.run(() =>
        useStreamCursor({ receiving, pending, displayed: ref('先看一下日志'), handedOff })
      )!
      return { receiving, pending, handedOff, scope, cursor }
    }

    it('fades from the handoff on instead of playing the exit', () => {
      const { receiving, pending, handedOff, scope, cursor } = handoffSetup()
      // The successor arrives while the tail is still typing.
      pending.value = true
      handedOff.value = true
      receiving.value = false
      expect(cursor.handingOff.value).toBe(true)
      expect(cursor.exiting.value).toBe(false)
      expect(cursor.visible.value).toBe(true)
      // The tail lands within the fade: no exit after it, gone when the fade ends.
      vi.advanceTimersByTime(100)
      pending.value = false
      expect(cursor.exiting.value).toBe(false)
      vi.advanceTimersByTime(MOTION.fade.duration - 100)
      expect(cursor.visible.value).toBe(false)
      expect(cursor.handingOff.value).toBe(false)
      scope.stop()
    })

    it('turns an exit that began in the same tick into the handoff fade', () => {
      const { receiving, handedOff, scope, cursor } = handoffSetup()
      receiving.value = false
      expect(cursor.exiting.value).toBe(true)
      handedOff.value = true
      expect(cursor.exiting.value).toBe(false)
      expect(cursor.handingOff.value).toBe(true)
      vi.advanceTimersByTime(MOTION.fade.duration)
      expect(cursor.visible.value).toBe(false)
      scope.stop()
    })

    it('is gone after the fade even while a long tail keeps typing', () => {
      const { receiving, pending, handedOff, scope, cursor } = handoffSetup()
      pending.value = true
      handedOff.value = true
      receiving.value = false
      vi.advanceTimersByTime(MOTION.fade.duration)
      expect(cursor.visible.value).toBe(false)
      // The tail landing later neither brings it back nor plays the exit.
      pending.value = false
      expect(cursor.exiting.value).toBe(false)
      expect(cursor.visible.value).toBe(false)
      expect(vi.getTimerCount()).toBe(0)
      scope.stop()
    })

    it('stays gone when the handoff signal drops after the fade began', () => {
      const { receiving, pending, handedOff, scope, cursor } = handoffSetup()
      pending.value = true
      handedOff.value = true
      receiving.value = false
      // A stop right after: the signal falls, the tail lands; no exit, no comeback.
      handedOff.value = false
      pending.value = false
      expect(cursor.exiting.value).toBe(false)
      vi.advanceTimersByTime(MOTION.fade.duration)
      expect(cursor.visible.value).toBe(false)
      expect(vi.getTimerCount()).toBe(0)
      scope.stop()
    })

    it('keeps the full exit when the reply ends with nothing after it', () => {
      const { receiving, scope, cursor } = handoffSetup()
      receiving.value = false
      expect(cursor.exiting.value).toBe(true)
      expect(cursor.handingOff.value).toBe(false)
      vi.advanceTimersByTime(CURSOR_EXIT_DURATION - 1)
      expect(cursor.visible.value).toBe(true)
      vi.advanceTimersByTime(1)
      expect(cursor.visible.value).toBe(false)
      scope.stop()
    })

    it('disappears at once for reduced motion, and never fades a settled cursor', () => {
      vi.stubGlobal('matchMedia', () => ({ matches: true }))
      const { receiving, handedOff, scope, cursor } = handoffSetup()
      handedOff.value = true
      receiving.value = false
      expect(cursor.handingOff.value).toBe(false)
      expect(cursor.visible.value).toBe(false)
      scope.stop()
      vi.stubGlobal('matchMedia', () => ({ matches: false }))

      const settled = effectScope()
      const historical = settled.run(() =>
        useStreamCursor({
          receiving: ref(false),
          pending: ref(false),
          displayed: ref('历史消息'),
          handedOff: ref(true),
        })
      )!
      expect(historical.handingOff.value).toBe(false)
      expect(historical.visible.value).toBe(false)
      settled.stop()
      expect(vi.getTimerCount()).toBe(0)
    })
  })

  it('reports typing while text is queued or rendering, and idles once it lands', async () => {
    const { cursor, pending, displayed, scope } = setup()
    expect(cursor.typing.value).toBe(false)
    pending.value = true
    expect(cursor.typing.value).toBe(true)
    displayed.value += '字'
    pending.value = false
    expect(cursor.typing.value).toBe(true)
    cursor.trackRenderedHtml('<p>已经显示字</p>')
    await nextTick()
    await nextTick()
    expect(cursor.typing.value).toBe(false)
    expect(cursor.visible.value).toBe(true)
    scope.stop()
  })
})
