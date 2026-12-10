import { describe, expect, it, vi } from 'vitest'
import { computed, effectScope, nextTick, ref } from 'vue'
import { useUpwardHistoryPagination } from './useUpwardHistoryPagination'
import type { Message } from '@/features/chat/types'

const makeMessage = (id: string): Message => ({
  id,
  conversationId: 'c1',
  role: 'user',
  content: id,
  timestamp: 1,
  status: 'sent',
})

describe('useUpwardHistoryPagination', () => {
  it('triggers loadOlder when scrolling near the top and skips while loading or initial', () => {
    const el = document.createElement('div')
    Object.defineProperty(el, 'clientHeight', { value: 600, configurable: true })
    Object.defineProperty(el, 'scrollHeight', { value: 2400, configurable: true })
    el.scrollTop = 100

    const scrollRef = ref<HTMLElement | null>(el)
    const scope = ref('shown:0')
    const conversationId = ref<string | null>('c1')
    const list = ref<Message[]>([makeMessage('m3'), makeMessage('m4')])
    const isInitialLoad = ref(true)
    const historyLoading = ref(false)
    const atBottom = ref(false)
    const canLoad = ref(true)
    const loadingOlder = ref(false)
    const loadOlder = vi.fn(async () => true)
    const holdOffset = vi.fn()

    const effect = effectScope()
    effect.run(() => {
      useUpwardHistoryPagination({
        scrollRef,
        scope,
        conversationId,
        displayMessages: computed(() => list.value),
        measuredHeights: new Map(),
        estimatedRowHeight: 160,
        isInitialLoad,
        historyLoading,
        atBottom,
        holdOffset,
        canLoadMore: () => canLoad.value,
        isLoadingOlder: () => loadingOlder.value,
        loadOlder,
      })
    })

    // Initial load ignores scroll events.
    el.dispatchEvent(new Event('scroll'))
    expect(loadOlder).not.toHaveBeenCalled()

    // Once settled and scrolled near top, triggers loadOlder.
    isInitialLoad.value = false
    el.dispatchEvent(new Event('scroll'))
    expect(loadOlder).toHaveBeenCalledTimes(1)
    expect(loadOlder).toHaveBeenCalledWith('c1')

    // Does not trigger while already loading or far from top.
    loadingOlder.value = true
    el.dispatchEvent(new Event('scroll'))
    expect(loadOlder).toHaveBeenCalledTimes(1)

    loadingOlder.value = false
    el.scrollTop = 900
    el.dispatchEvent(new Event('scroll'))
    expect(loadOlder).toHaveBeenCalledTimes(1)

    effect.stop()
  })

  it('holds the exact prepended height so the viewport stays anchored', async () => {
    const scrollRef = ref<HTMLElement | null>(null)
    const scope = ref('shown:0')
    const conversationId = ref<string | null>('c1')
    const list = ref<Message[]>([makeMessage('m3'), makeMessage('m4')])
    const measuredHeights = new Map<string, number>([['m1', 200]])
    const holdOffset = vi.fn()

    const effect = effectScope()
    effect.run(() => {
      useUpwardHistoryPagination({
        scrollRef,
        scope,
        conversationId,
        displayMessages: computed(() => list.value),
        measuredHeights,
        estimatedRowHeight: 160,
        isInitialLoad: ref(false),
        historyLoading: ref(false),
        atBottom: ref(false),
        holdOffset,
        canLoadMore: () => true,
        isLoadingOlder: () => false,
        loadOlder: async () => true,
      })
    })

    list.value = [makeMessage('m1'), makeMessage('m2'), ...list.value]
    await nextTick()

    // m1 measured 200 + m2 estimated 160 = 360.
    expect(holdOffset).toHaveBeenCalledWith(360)
    effect.stop()
  })
})
