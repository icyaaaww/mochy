import { computed, onScopeDispose, ref, watch, type Ref } from 'vue'
import { chatApiClient } from '@/shared/api/base'
import { useChatStore } from '../stores/chatStore'

const RETRY_MS = 3000

/**
 * A list the server keeps per conversation tree, read from `/api/trees/{tree}/{collection}`
 * (whose answer carries it in the field of the same name) and cancelled item by item.
 *
 * The tree is the given one, else the store's record for the conversation, else the
 * conversation itself. The list is read again on any activity of the conversation, on
 * focus and on reconnect, and 3 s after a failed read. Only the newest read for the
 * current tree lands. With `active`, nothing is read while it is false.
 */
export function useTreeList<T extends { id: string }, C extends string, Extra = unknown>(
  conversationId: Ref<string | null | undefined>,
  collection: C,
  options: {
    treeId?: Ref<string | null | undefined>
    active?: Ref<boolean>
    query?: () => string
  } = {}
) {
  const store = useChatStore()
  const snapshot = ref() as Ref<(Record<C, T[]> & Extra) | undefined>
  const items = computed<T[]>(() => snapshot.value?.[collection] ?? [])
  const resolvedTreeId = computed(() => {
    const id = conversationId.value
    if (!id) return undefined
    return options.treeId?.value || store.treeIdOf(id) || id
  })
  const isActive = () => options.active?.value ?? true
  const base = (tree: string) =>
    `/api/trees/${encodeURIComponent(tree)}/${encodeURIComponent(collection)}`
  let generation = 0
  let disposed = false
  let retry: ReturnType<typeof setTimeout> | undefined
  const refresh = async () => {
    const tree = resolvedTreeId.value
    const current = ++generation
    if (retry) clearTimeout(retry)
    if (!tree) {
      snapshot.value = undefined
      return
    }
    try {
      const response = await chatApiClient.get<Record<C, T[]> & Extra>(
        base(tree) + (options.query?.() ?? '')
      )
      if (!disposed && current === generation && tree === resolvedTreeId.value) {
        snapshot.value = response.data
      }
    } catch {
      if (!disposed && current === generation && isActive())
        retry = setTimeout(() => void refresh(), RETRY_MS)
    }
  }
  const refreshIfActive = () => {
    if (isActive()) void refresh()
  }
  /** Takes the server's answer for the item in place, then reads the list again. */
  const cancel = async (id: string) => {
    const tree = resolvedTreeId.value
    if (!tree) return
    const response = await chatApiClient.post<T>(`${base(tree)}/${encodeURIComponent(id)}/cancel`)
    if (disposed || tree !== resolvedTreeId.value) return
    const index = items.value.findIndex((item) => item.id === id)
    if (index >= 0) items.value[index] = response.data
    else items.value.push(response.data)
    void refresh()
  }
  if (options.query)
    watch(options.query, (query) => {
      if (query) refreshIfActive()
    })
  watch(resolvedTreeId, () => {
    snapshot.value = undefined
    refreshIfActive()
  })
  watch(
    isActive,
    (on) => {
      if (on) void refresh()
      else {
        // An inactive list stops reading: a pending answer or retry no longer applies.
        generation++
        if (retry) clearTimeout(retry)
      }
    },
    { immediate: true }
  )
  watch(
    () => (conversationId.value ? store.activities[conversationId.value]?.version : undefined),
    refreshIfActive
  )
  window.addEventListener('focus', refreshIfActive)
  window.addEventListener('online', refreshIfActive)
  onScopeDispose(() => {
    disposed = true
    generation++
    if (retry) clearTimeout(retry)
    window.removeEventListener('focus', refreshIfActive)
    window.removeEventListener('online', refreshIfActive)
  })
  return { items, snapshot, refresh, cancel }
}
