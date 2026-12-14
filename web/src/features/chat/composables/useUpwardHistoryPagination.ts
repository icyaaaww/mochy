import { nextTick, onScopeDispose, watch, type ComputedRef, type Ref } from 'vue'
import type { Message } from '@/features/chat/types'

const DEFAULT_TOP_THRESHOLD_PX = 300

export interface UpwardHistoryPaginationOptions {
  scrollRef: Ref<HTMLElement | null>
  scope: Ref<string>
  conversationId: Ref<string | null | undefined>
  firstMessageId: () => string | undefined
  displayMessages: ComputedRef<Message[]>
  measuredHeights: Map<string, number>
  estimatedRowHeight: number
  isInitialLoad: Ref<boolean>
  historyLoading: Ref<boolean | undefined>
  atBottom: Ref<boolean>
  holdOffset: (delta: number) => void
  canLoadMore: () => boolean
  isLoadingOlder: () => boolean
  loadOlder: (conversationId: string) => Promise<boolean>
  thresholdPx?: number
}

/**
 * Triggers upward history pagination when the reader scrolls near the top of a
 * conversation, and compensates prepended virtual rows via `useHeldScrollOffset`
 * so the visible message stays anchored without a scroll jump.
 */
export function useUpwardHistoryPagination(options: UpwardHistoryPaginationOptions): void {
  const threshold = options.thresholdPx ?? DEFAULT_TOP_THRESHOLD_PX

  let prevScope = options.scope.value
  let prevFirstId = options.displayMessages.value[0]?.id

  watch(
    () =>
      [
        options.scope.value,
        options.displayMessages.value[0]?.id,
        options.displayMessages.value.length,
      ] as const,
    ([scope, firstId]) => {
      if (scope !== prevScope) {
        prevScope = scope
        prevFirstId = firstId
        return
      }
      if (prevFirstId && firstId && firstId !== prevFirstId) {
        const anchorIndex = options.displayMessages.value.findIndex((m) => m.id === prevFirstId)
        if (anchorIndex > 0 && !options.atBottom.value) {
          let delta = 0
          for (let i = 0; i < anchorIndex; i++) {
            const msg = options.displayMessages.value[i]
            delta += (msg && options.measuredHeights.get(msg.id)) ?? options.estimatedRowHeight
          }
          if (delta > 0) options.holdOffset(delta)
        }
      }
      prevFirstId = firstId
    },
    { flush: 'pre' }
  )

  const maybeLoadOlder = (onlyIfShort: boolean) => {
    if (
      options.isInitialLoad.value ||
      options.historyLoading.value ||
      !options.canLoadMore() ||
      options.isLoadingOlder()
    ) {
      return
    }
    const id = options.conversationId.value
    const el = options.scrollRef.value
    if (!id || !el) return
    if (el.scrollTop > threshold) return
    if (onlyIfShort && (el.clientHeight === 0 || el.scrollHeight > el.clientHeight)) return
    if (options.atBottom.value && el.scrollHeight > el.clientHeight + 2) return
    void options.loadOlder(id)
  }

  // Several pages can fold into one bubble. Only a new head before grouping
  // signals progress, never a tail append or the end of a failed request.
  watch(
    [
      options.scrollRef,
      options.scope,
      options.conversationId,
      options.firstMessageId,
      options.isInitialLoad,
      options.historyLoading,
      options.canLoadMore,
    ],
    async (_, __, onCleanup) => {
      let stale = false
      onCleanup(() => {
        stale = true
      })
      // The virtualizer replaces estimated heights in a follow-up patch.
      await nextTick()
      if (!stale) maybeLoadOlder(true)
    }
  )

  const onScroll = () => maybeLoadOlder(false)
  let attached: HTMLElement | null = null
  const detach = () => {
    if (!attached) return
    attached.removeEventListener('scroll', onScroll)
    attached = null
  }
  watch(
    options.scrollRef,
    (el) => {
      detach()
      if (!el) return
      attached = el
      el.addEventListener('scroll', onScroll, { passive: true })
    },
    { immediate: true }
  )
  onScopeDispose(detach)
}
