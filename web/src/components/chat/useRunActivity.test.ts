import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, ref } from 'vue'
import type { LocalRunTiming } from '@/features/chat/types'
import { formatRunElapsed, useRunActivity, WAITING_PHRASES } from './useRunActivity'

describe('local run activity', () => {
  const scopes: ReturnType<typeof effectScope>[] = []
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(10000)
  })
  afterEach(() => {
    scopes.splice(0).forEach((scope) => scope.stop())
    vi.restoreAllMocks()
    vi.useRealTimers()
  })
  function setup() {
    const timing = ref<LocalRunTiming | null>({
      runId: 1,
      requestId: 1,
      conversationId: 'a',
      startedAt: Date.now(),
      actorName: '代码助手',
    })
    const retry = ref('')
    const scope = effectScope()
    scopes.push(scope)
    const state = scope.run(() =>
      useRunActivity(
        () => timing.value,
        () => retry.value
      )
    )!
    return { timing, retry, ...state }
  }

  it('says a sent stop at once, over reconnecting and compacting, until the run ends', () => {
    const state = setup()
    const run = state.timing.value as LocalRunTiming
    run.stopping = true
    run.phase = 'compacting'
    state.retry.value = 'reconnecting'
    expect(state.running.value).toBe(true)
    expect(state.label.value).toBe('代码助手 正在停止...')
    run.finishedAt = Date.now()
    expect(state.label.value).toBe('本轮用时')
  })

  it('shows immediately and remains visible for the entire run', async () => {
    const state = setup()
    expect(state.visible.value).toBe(true)
    expect(WAITING_PHRASES).toContain(state.verb.value)
    expect(state.label.value).toBe(`代码助手 正在${state.verb.value}...`)
    await vi.advanceTimersByTimeAsync(5000)
    expect(state.visible.value).toBe(true)
    expect(state.elapsed.value).toBe('0:05')
  })

  it('shuffles complete rounds without repeats, changes every ten seconds and prioritizes reconnection', async () => {
    const state = setup()
    const seen = new Set<string>()
    let previous = ''
    for (let i = 0; i < WAITING_PHRASES.length; i++) {
      const phrase = state.verb.value
      expect(WAITING_PHRASES).toContain(phrase)
      expect(seen.has(phrase)).toBe(false)
      seen.add(phrase)
      expect(state.label.value).toBe(`代码助手 正在${phrase}...`)
      await vi.advanceTimersByTimeAsync(9750)
      expect(state.label.value).toContain(phrase)
      await vi.advanceTimersByTimeAsync(250)
      previous = phrase
    }
    expect(state.verb.value).not.toBe(previous)
    const resumed = state.verb.value
    state.retry.value = '连接中断，正在重连…'
    await nextTick()
    expect(state.label.value).toBe('代码助手 正在重连...')
    expect(state.visible.value).toBe(true)
    state.retry.value = ''
    await nextTick()
    expect(state.label.value).toBe(`代码助手 正在${resumed}...`)
  })

  it('names the compaction phase while it lasts; reconnection still takes precedence', async () => {
    const state = setup()
    state.timing.value = { ...state.timing.value!, phase: 'compacting' }
    await nextTick()
    expect(state.compacting.value).toBe(true)
    expect(state.label.value).toBe('代码助手 正在压缩上下文...')
    state.retry.value = '请求失败，正在重试...'
    expect(state.verb.value).toBe('重连')
    state.retry.value = ''
    state.timing.value = { ...state.timing.value!, phase: undefined }
    await nextTick()
    expect(state.compacting.value).toBe(false)
    expect(WAITING_PHRASES).toContain(state.verb.value)
    state.timing.value = { ...state.timing.value!, phase: 'compacting', finishedAt: Date.now() }
    expect(state.compacting.value).toBe(false)
  })

  it('randomizes the first phrase instead of always starting with the same one', () => {
    const random = vi.spyOn(Math, 'random').mockReturnValue(0)
    const first = setup().verb.value
    random.mockReturnValue(0.999)
    expect(setup().verb.value).not.toBe(first)
  })

  it('catches up after background throttling, freezes at completion and resets on the next run', async () => {
    const state = setup()
    vi.setSystemTime(85000)
    await vi.advanceTimersByTimeAsync(250)
    expect(state.elapsed.value).toBe('1:15')
    state.timing.value!.finishedAt = 85000
    await nextTick()
    expect(state.label.value).toBe('本轮用时')
    await vi.advanceTimersByTimeAsync(60000)
    expect(state.elapsed.value).toBe('1:15')
    expect(vi.getTimerCount()).toBe(0)
    state.timing.value = { runId: 2, requestId: 2, conversationId: 'a', startedAt: Date.now() }
    await nextTick()
    expect(state.elapsed.value).toBe('0:00')
    expect(state.visible.value).toBe(true)
    state.timing.value = null
    await nextTick()
    expect(state.visible.value).toBe(false)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('disposes the clock and formats hour boundaries without wrapping', () => {
    setup()
    scopes[0]!.stop()
    expect(vi.getTimerCount()).toBe(0)
    expect(formatRunElapsed(-2000)).toBe('0:00')
    expect(formatRunElapsed(3599999)).toBe('59:59')
    expect(formatRunElapsed(3600000)).toBe('1:00:00')
  })

  it('uses the dedicated image-generation verb when activityKind is image', () => {
    const state = setup()
    state.timing.value = {
      runId: 3,
      requestId: 3,
      conversationId: 'a',
      startedAt: Date.now(),
      actorName: 'GPT Image',
      activityKind: 'image',
    }
    expect(state.verb.value).toBe('画图')
    expect(state.label.value).toBe('GPT Image 正在画图...')
  })
})
