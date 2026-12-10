import { computed, nextTick, onMounted, watch, type Ref } from 'vue'
import { injectChatPagination } from '@/features/chat/composables/chatPaginationContext'
import { useChatStore } from '@/features/chat/stores/chatStore'

const LOAD_MORE_LOOKAHEAD = 5
const LOAD_MORE_THRESHOLD_PX = 240

export interface SidebarLoadMoreOptions {
  listElement: Ref<HTMLElement | null>
  collapsed: () => boolean
  searching: Ref<boolean>
  itemCount: () => number
  conversationCount: () => number
  totalSize: () => number
  lastVisibleIndex: () => number
}

/**
 * Triggers bottom activity pagination both near scroll bottom and automatically when
 * client-side filtering (e.g. `hideSubagents`) leaves fewer items than the viewport.
 */
export function useSidebarLoadMore(options: SidebarLoadMoreOptions) {
  const chatStore = useChatStore()
  const paginationHost = injectChatPagination()
  const hasMoreSessions = computed(() => chatStore.hasMoreActivities)
  const loadingMoreSessions = computed(() => chatStore.isLoadingMoreActivities)

  let fillPending = false
  let fillInFlight = false
  let lastFilledKey = ''

  const currentFillKey = () => `${options.conversationCount()}:${options.itemCount()}`

  const canLoadMore = () =>
    !options.collapsed() &&
    !options.searching.value &&
    hasMoreSessions.value &&
    !loadingMoreSessions.value &&
    !fillInFlight

  const triggerLoadMore = () => {
    if (!paginationHost || fillInFlight) return
    lastFilledKey = currentFillKey()
    fillInFlight = true
    void Promise.resolve(paginationHost.loadMoreSessions()).finally(() => {
      fillInFlight = false
    })
  }

  const onListScroll = () => {
    if (!canLoadMore()) return
    const total = options.itemCount()
    if (total === 0) return
    const el = options.listElement.value
    const viewport = el ? el.clientHeight || el.offsetHeight : 0
    const totalSize = options.totalSize()
    const nearBottomByOffset =
      !!el && totalSize > 0 && totalSize - (el.scrollTop + viewport) <= LOAD_MORE_THRESHOLD_PX
    if (nearBottomByOffset || options.lastVisibleIndex() >= total - LOAD_MORE_LOOKAHEAD) {
      triggerLoadMore()
    }
  }

  const checkFillViewport = () => {
    if (fillPending) return
    fillPending = true
    void nextTick(() => {
      fillPending = false
      if (!canLoadMore()) return
      if (currentFillKey() === lastFilledKey) return
      const el = options.listElement.value
      const viewport = el ? el.clientHeight || el.offsetHeight : 0
      if (!el || viewport <= 0) return
      if (Math.max(el.scrollHeight, options.totalSize()) <= viewport + LOAD_MORE_THRESHOLD_PX) {
        triggerLoadMore()
      }
    })
  }

  watch(hasMoreSessions, (more) => {
    if (!more) lastFilledKey = ''
  })

  watch(
    [
      options.itemCount,
      options.conversationCount,
      hasMoreSessions,
      options.collapsed,
      options.searching,
    ],
    () => void checkFillViewport()
  )
  onMounted(() => void checkFillViewport())

  return { loadingMoreSessions, onListScroll }
}
