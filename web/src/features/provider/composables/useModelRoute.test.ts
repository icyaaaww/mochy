import { effectScope, nextTick, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { RouteHop } from '@/features/provider/types'

const fetchModelRoute = vi.fn()
vi.mock('@/features/provider/api/modelApi', () => ({
  fetchModelRoute: (...args: unknown[]) => fetchModelRoute(...args),
}))
vi.mock('@/shared/services/clientExecutor', () => ({
  getClientExecutorContext: () => ({ clientInstanceId: 'tab-1', clientExecutorId: 'exec-1' }),
}))

const { deriveRoute, describeSkipped, useModelRoute } = await import('./useModelRoute')

const hop = (name: string, available: boolean, extra: Partial<RouteHop> = {}): RouteHop => ({
  providerId: name,
  providerName: name,
  executionMode: 'machine',
  available,
  ...extra,
})
const flush = async () => {
  await Promise.resolve()
  await nextTick()
}
function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((r) => (resolve = r))
  return { promise, resolve }
}

describe('deriveRoute: where the next request goes', () => {
  it('no channels and none of the user’s own anywhere: nothing to tell apart, nothing shown', () => {
    expect(deriveRoute([], false)).toBeNull()
  })
  it('no channels for this model while the user has their own: named the default channel', () => {
    expect(deriveRoute([], true)).toEqual({
      via: { providerId: '', providerName: '默认渠道', executionMode: 'server', available: true },
      skipped: [],
    })
  })
  it('first channel reachable: it is used, nothing skipped', () => {
    const work = hop('work', true)
    expect(deriveRoute([work, hop('tc', true)], true)).toEqual({ via: work, skipped: [] })
  })
  it('first unreachable: the next reachable one is used and the first is skipped', () => {
    const work = hop('work', false, { reason: 'machine_unavailable' })
    const tc = hop('tc', true, { executionMode: 'client' })
    expect(deriveRoute([work, tc], true)).toEqual({ via: tc, skipped: [work] })
  })
  it('none reachable: no channel, all skipped', () => {
    const hops = [hop('work', false), hop('tc', false)]
    expect(deriveRoute(hops, true)).toEqual({ skipped: hops })
  })
})

describe('describeSkipped', () => {
  it('names each skipped channel with its reason', () => {
    expect(
      describeSkipped([
        hop('work · Claude', false, { reason: 'machine_unavailable' }),
        hop('Tokencheap', false, { reason: 'client_executor_unavailable' }),
        hop('X', false),
      ])
    ).toBe('work · Claude 电脑离线或客户端过旧，Tokencheap 当前浏览器未连接，X 不可用')
  })
})

describe('useModelRoute: checked when there is something to send', () => {
  const model = ref('opus')
  const drafting = ref(false)
  const own = ref(true)
  let scope: ReturnType<typeof effectScope>
  let result: ReturnType<typeof useModelRoute>
  beforeEach(() => {
    fetchModelRoute.mockReset()
    fetchModelRoute.mockResolvedValue([hop('work', true)])
    model.value = 'opus'
    drafting.value = false
    own.value = true
    scope = effectScope()
    result = scope.run(() =>
      useModelRoute(
        () => model.value,
        () => drafting.value,
        () => own.value
      )
    )!
  })
  afterEach(() => {
    scope.stop()
    vi.useRealTimers()
  })

  it('asks nothing until a draft starts, then once with this tab’s executor', async () => {
    await flush()
    expect(fetchModelRoute).not.toHaveBeenCalled()
    drafting.value = true
    await flush()
    expect(fetchModelRoute).toHaveBeenCalledWith('opus', {
      clientInstanceId: 'tab-1',
      clientExecutorId: 'exec-1',
    })
    expect(result.route.value?.via?.providerName).toBe('work')
  })

  it('a model without channels reads as the default channel only while the user has their own', async () => {
    fetchModelRoute.mockResolvedValue([])
    drafting.value = true
    await flush()
    expect(result.route.value?.via?.providerName).toBe('默认渠道')
    own.value = false
    await nextTick()
    expect(result.route.value).toBeNull()
    expect(fetchModelRoute).toHaveBeenCalledTimes(1)
  })

  it('keeps the latest result after the draft is cleared, without asking again', async () => {
    drafting.value = true
    await flush()
    drafting.value = false
    await flush()
    expect(result.route.value?.via?.providerName).toBe('work')
    expect(fetchModelRoute).toHaveBeenCalledTimes(1)
  })

  it('a new draft checks again; one draft is checked once', async () => {
    drafting.value = true
    await flush()
    drafting.value = false
    await flush()
    drafting.value = true
    await flush()
    expect(fetchModelRoute).toHaveBeenCalledTimes(2)
  })

  it('a model change under a draft drops the old channel at once and checks the new model', async () => {
    drafting.value = true
    await flush()
    const pending = deferred<RouteHop[]>()
    fetchModelRoute.mockReturnValueOnce(pending.promise)
    model.value = 'sol'
    await nextTick()
    expect(result.route.value).toBeNull()
    // Says it is checking until the answer comes, so the draft's line can keep its place.
    expect(result.checking.value).toBe(true)
    expect(fetchModelRoute).toHaveBeenLastCalledWith('sol', expect.anything())
    pending.resolve([hop('azure', true)])
    await flush()
    expect(result.route.value?.via?.providerName).toBe('azure')
    expect(result.checking.value).toBe(false)
  })

  it('a failed or dropped check is not checking any more', async () => {
    fetchModelRoute.mockRejectedValueOnce(new Error('offline'))
    drafting.value = true
    await flush()
    expect(result.checking.value).toBe(false)
    const slow = deferred<RouteHop[]>()
    fetchModelRoute.mockReturnValueOnce(slow.promise)
    model.value = 'sol'
    await nextTick()
    expect(result.checking.value).toBe(true)
    // The model changes again before the answer: the old check no longer counts.
    fetchModelRoute.mockReturnValueOnce(new Promise(() => {}))
    model.value = 'luna'
    await nextTick()
    slow.resolve([hop('stale', true)])
    await flush()
    expect(result.route.value).toBeNull()
    expect(result.checking.value).toBe(true)
  })

  it('a model change without a draft clears the route and asks nothing', async () => {
    drafting.value = true
    await flush()
    drafting.value = false
    await flush()
    model.value = 'sol'
    await flush()
    expect(result.route.value).toBeNull()
    expect(fetchModelRoute).toHaveBeenCalledTimes(1)
  })

  it('an answer for a model no longer chosen is dropped', async () => {
    const slow = deferred<RouteHop[]>()
    fetchModelRoute.mockReturnValueOnce(slow.promise)
    drafting.value = true
    await nextTick()
    model.value = 'sol'
    await flush()
    slow.resolve([hop('stale', true)])
    await flush()
    expect(result.route.value?.via?.providerName).toBe('work')
  })

  it('coming back to the page checks again while drafting', async () => {
    drafting.value = true
    await flush()
    fetchModelRoute.mockResolvedValueOnce([hop('work', false), hop('tc', true)])
    window.dispatchEvent(new Event('focus'))
    await flush()
    expect(result.route.value?.skipped.map((h) => h.providerName)).toEqual(['work'])
    drafting.value = false
    await flush()
    window.dispatchEvent(new Event('focus'))
    await flush()
    expect(fetchModelRoute).toHaveBeenCalledTimes(2)
  })

  it('a failed check shows nothing rather than a guess', async () => {
    fetchModelRoute.mockRejectedValueOnce(new Error('offline'))
    drafting.value = true
    await flush()
    expect(result.route.value).toBeNull()
  })

  it('stops listening when its scope ends', async () => {
    scope.stop()
    drafting.value = true
    window.dispatchEvent(new Event('focus'))
    await flush()
    expect(fetchModelRoute).not.toHaveBeenCalled()
  })
})

describe('useModelRoute: branch-aware sessionId and refresh', () => {
  const model = ref('opus')
  const drafting = ref(false)
  const own = ref(true)
  const sessionId = ref<string | undefined>('sess-1')
  let scope: ReturnType<typeof effectScope>
  let result: ReturnType<typeof useModelRoute>

  beforeEach(() => {
    fetchModelRoute.mockReset()
    fetchModelRoute.mockResolvedValue([hop('fallback', true, { sticky: true })])
    model.value = 'opus'
    drafting.value = false
    own.value = true
    sessionId.value = 'sess-1'
    scope = effectScope()
    result = scope.run(() =>
      useModelRoute(
        () => model.value,
        () => drafting.value,
        () => own.value,
        () => sessionId.value
      )
    )!
  })
  afterEach(() => {
    scope.stop()
    vi.useRealTimers()
  })

  it('passes sessionId to fetchModelRoute and rechecks when switching branch under a draft', async () => {
    drafting.value = true
    await flush()
    expect(fetchModelRoute).toHaveBeenLastCalledWith(
      'opus',
      { clientInstanceId: 'tab-1', clientExecutorId: 'exec-1' },
      'sess-1'
    )
    expect(result.route.value?.via?.sticky).toBe(true)

    fetchModelRoute.mockResolvedValueOnce([hop('primary', true)])
    sessionId.value = 'sess-2'
    await flush()
    expect(fetchModelRoute).toHaveBeenLastCalledWith(
      'opus',
      { clientInstanceId: 'tab-1', clientExecutorId: 'exec-1' },
      'sess-2'
    )
    expect(result.route.value?.via?.providerName).toBe('primary')
    expect(result.route.value?.via?.sticky).toBeUndefined()
  })

  it('clears the cached route on branch change without drafting, and refreshes on demand while drafting', async () => {
    drafting.value = true
    await flush()
    drafting.value = false
    await flush()
    sessionId.value = 'sess-2'
    await flush()
    expect(result.route.value).toBeNull()
    expect(fetchModelRoute).toHaveBeenCalledTimes(1)

    drafting.value = true
    await flush()
    expect(fetchModelRoute).toHaveBeenCalledTimes(2)
    fetchModelRoute.mockResolvedValueOnce([hop('sticky-b', true, { sticky: true })])
    await result.refresh()
    expect(fetchModelRoute).toHaveBeenCalledTimes(3)
    expect(result.route.value?.via).toMatchObject({ providerName: 'sticky-b', sticky: true })
  })

  it('automatically refreshes an open draft once after stickyExpiresInMs elapses and flips back to primary', async () => {
    vi.useFakeTimers()
    fetchModelRoute.mockResolvedValueOnce([
      hop('fallback', true, { sticky: true, stickyExpiresInMs: 10_000 }),
    ])
    drafting.value = true
    await flush()

    expect(fetchModelRoute).toHaveBeenCalledTimes(1)
    expect(result.route.value?.via).toMatchObject({
      providerName: 'fallback',
      sticky: true,
      stickyExpiresInMs: 10_000,
    })

    fetchModelRoute.mockResolvedValueOnce([hop('primary', true)])
    await vi.advanceTimersByTimeAsync(10_000)
    expect(fetchModelRoute).toHaveBeenCalledTimes(1)

    await vi.advanceTimersByTimeAsync(250)
    await flush()
    expect(fetchModelRoute).toHaveBeenCalledTimes(2)
    expect(result.route.value?.via?.providerName).toBe('primary')
    expect(result.route.value?.via?.sticky).toBeUndefined()

    // No further polling once the primary channel is active.
    await vi.advanceTimersByTimeAsync(60_000)
    expect(fetchModelRoute).toHaveBeenCalledTimes(2)
  })

  it('clears a pending sticky expiry timer when drafting ends, branch switches, or scope disposes', async () => {
    vi.useFakeTimers()
    fetchModelRoute.mockResolvedValueOnce([
      hop('fallback', true, { sticky: true, stickyExpiresInMs: 5_000 }),
    ])
    drafting.value = true
    await flush()
    expect(fetchModelRoute).toHaveBeenCalledTimes(1)

    drafting.value = false
    await flush()
    await vi.advanceTimersByTimeAsync(10_000)
    expect(fetchModelRoute).toHaveBeenCalledTimes(1)

    fetchModelRoute.mockResolvedValueOnce([
      hop('fallback', true, { sticky: true, stickyExpiresInMs: 5_000 }),
    ])
    drafting.value = true
    await flush()
    expect(fetchModelRoute).toHaveBeenCalledTimes(2)

    fetchModelRoute.mockResolvedValueOnce([hop('primary', true)])
    sessionId.value = 'sess-2'
    await flush()
    expect(fetchModelRoute).toHaveBeenCalledTimes(3)
    await vi.advanceTimersByTimeAsync(10_000)
    expect(fetchModelRoute).toHaveBeenCalledTimes(3)

    fetchModelRoute.mockResolvedValueOnce([
      hop('fallback-2', true, { sticky: true, stickyExpiresInMs: 5_000 }),
    ])
    sessionId.value = 'sess-3'
    await flush()
    expect(fetchModelRoute).toHaveBeenCalledTimes(4)
    scope.stop()
    await vi.advanceTimersByTimeAsync(10_000)
    expect(fetchModelRoute).toHaveBeenCalledTimes(4)
  })
})
