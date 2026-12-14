import { computed, onScopeDispose, ref, watch, type Ref } from 'vue'
import { searchActivity } from '@/features/chat/api/activityApi'
import type { ActivityFeedState } from '@/features/chat/composables/useConversationActivity'
import { branchToActivity, branchToConversation } from '@/features/chat/mappers/sessionMappers'
import { useChatStore } from '@/features/chat/stores/chatStore'
import type { Conversation } from '@/features/chat/types'
import type { BranchActivity, ConversationActivity } from '@/features/chat/wire'

const SEARCH_DEBOUNCE_MS = 200
const SEARCH_LIMIT = 100

export type SidebarSearchError = 'offline' | 'failed' | null

export interface SidebarSearchOptions {
  query: Ref<string>
  collapsed: () => boolean
  hideSubagents: Ref<boolean>
  activeId: () => string | null
  feedState: () => ActivityFeedState
  debounceMs?: number
}

/**
 * Drives server-side sidebar search (`GET /api/activity/search?q=`) with debounce and
 * abort-on-change, returning flat conversations/activities respecting `hideSubagents`
 * and recording branch->tree mappings so `selectConversation` can hydrate out-of-window trees.
 */
export function useSidebarSearch(options: SidebarSearchOptions) {
  const chatStore = useChatStore()
  const debounceMs = options.debounceMs ?? SEARCH_DEBOUNCE_MS
  const rawResults = ref<Conversation[]>([])
  const resultActivities = ref<Record<string, ConversationActivity>>({})
  const resultBranches = ref<Record<string, BranchActivity>>({})
  const loading = ref(false)
  const error = ref<SidebarSearchError>(null)

  let timer: ReturnType<typeof setTimeout> | undefined
  let controller: AbortController | undefined
  let disposed = false

  const clearPending = () => {
    if (timer !== undefined) clearTimeout(timer)
    timer = undefined
    controller?.abort()
    controller = undefined
  }

  const resetResults = () => {
    rawResults.value = []
    resultActivities.value = {}
    resultBranches.value = {}
    loading.value = false
    error.value = null
  }

  const searching = computed(() => !options.collapsed() && options.query.value.trim().length > 0)

  const results = computed(() =>
    rawResults.value.filter(
      (c) => !options.hideSubagents.value || !c.origin || c.id === options.activeId()
    )
  )

  const runSearch = async (trimmed: string) => {
    const current = new AbortController()
    controller = current
    try {
      const branches = await searchActivity(trimmed, SEARCH_LIMIT, current.signal)
      if (disposed || current.signal.aborted || options.query.value.trim() !== trimmed) return
      const nextConversations: Conversation[] = []
      const nextActivities: Record<string, ConversationActivity> = {}
      const nextBranches: Record<string, BranchActivity> = {}
      for (const branch of branches) {
        if (!branch.session_id) continue
        nextConversations.push(branchToConversation(branch))
        nextActivities[branch.session_id] = branchToActivity(branch, 0)
        nextBranches[branch.session_id] = branch
      }
      rawResults.value = nextConversations
      resultActivities.value = nextActivities
      resultBranches.value = nextBranches
      error.value = null
    } catch {
      if (disposed || current.signal.aborted) return
      rawResults.value = []
      resultActivities.value = {}
      resultBranches.value = {}
      const offline =
        options.feedState() === 'offline' ||
        (typeof navigator !== 'undefined' && navigator.onLine === false)
      error.value = offline ? 'offline' : 'failed'
    } finally {
      if (!disposed && controller === current) {
        controller = undefined
        loading.value = false
      }
    }
  }

  watch(
    [() => options.query.value.trim(), options.collapsed],
    ([trimmed, collapsed]) => {
      clearPending()
      if (!trimmed || collapsed) {
        resetResults()
        return
      }
      loading.value = true
      error.value = null
      timer = setTimeout(() => {
        timer = undefined
        void runSearch(trimmed)
      }, debounceMs)
    },
    { immediate: true }
  )

  onScopeDispose(() => {
    disposed = true
    clearPending()
  })

  const selectResult = (id: string) => {
    const branch = resultBranches.value[id]
    if (!branch) return
    chatStore.recordBranchTree(branch.session_id, branch.tree_id)
  }

  return {
    searching,
    results,
    resultActivities,
    loading,
    error,
    selectResult,
  }
}
