import { computed, onScopeDispose, ref, watch, type Ref } from 'vue'
import { getActivePinia } from 'pinia'
import type { Message } from '../types'
import type { ConversationActivity } from '@/features/chat/wire'
import { markRunsRead } from '../api/activityApi'
import { useChatStore } from '../stores/chatStore'

// Receipt policy belongs to the conversation feature. Renderers supply observations.
export function useConversationReadReceipt(options: {
  conversationId: Ref<string | null | undefined>
  treeId?: Ref<string | null | undefined>
  sessionId: Ref<string | undefined>
  activity: Ref<ConversationActivity | undefined>
  arrivedBottom: Ref<boolean>
  generating: Ref<boolean>
  enabled: Ref<boolean>
  hydrating: Ref<boolean>
  messages: Ref<Message[]>
  bubblesPending: Ref<boolean>
  renderPending: Ref<boolean>
}) {
  const resolveTreeId = (conversationId: string): string => {
    if (options.treeId?.value) return options.treeId.value
    if (getActivePinia()) {
      const tree = useChatStore().treeIdOf(conversationId)
      if (tree) return tree
    }
    return conversationId
  }
  const pendingReads = new Set<string>()
  const acknowledged = new Set<string>()
  const visible = ref(document.visibilityState === 'visible')
  const observedRun = ref<{ id: string; uninterrupted: boolean }>()
  const viewedRuns = ref(new Set<string>())
  let readTimer: ReturnType<typeof setTimeout> | undefined
  let readRetry: ReturnType<typeof setTimeout> | undefined
  let readGeneration = 0
  let disposed = false
  watch(
    [options.conversationId, options.sessionId],
    () => {
      readGeneration++
      acknowledged.clear()
      pendingReads.clear()
      observedRun.value = undefined
      viewedRuns.value.clear()
      if (readTimer) clearTimeout(readTimer)
      if (readRetry) clearTimeout(readRetry)
    },
    { flush: 'sync' }
  )
  // Live messages do not necessarily have database IDs yet. Keep proof that
  // this branch's run was watched without leaving the conversation or page.
  watch(
    [
      options.activity,
      options.generating,
      options.enabled,
      visible,
      options.hydrating,
      options.sessionId,
    ],
    () => {
      const run = options.activity.value?.active_run
      if (
        options.generating.value &&
        !options.hydrating.value &&
        run &&
        run.session_id === options.sessionId.value &&
        run.run_id !== observedRun.value?.id
      ) {
        observedRun.value = { id: run.run_id, uninterrupted: true }
      }
      if ((!options.enabled.value || !visible.value) && observedRun.value) {
        observedRun.value.uninterrupted = false
      }
    },
    { immediate: true, flush: 'sync' }
  )
  const renderReady = computed(
    () =>
      options.enabled.value &&
      visible.value &&
      !options.hydrating.value &&
      !options.generating.value &&
      !options.bubblesPending.value &&
      !options.renderPending.value
  )
  const readReady = computed(() => renderReady.value && options.arrivedBottom.value)
  watch(
    [readReady, observedRun],
    () => {
      const run = observedRun.value
      if (readReady.value && run?.uninterrupted) viewedRuns.value.add(run.id)
    },
    { flush: 'post' }
  )
  const readableRuns = computed(() => {
    const ids = new Set(options.messages.value.map((m) => m.dbId).filter(Boolean))
    return (options.activity.value?.unread_runs ?? []).filter(
      (run) =>
        run.session_id === options.sessionId.value &&
        (viewedRuns.value.has(run.run_id) ||
          (readReady.value && (run.final_message_id === 0 || ids.has(run.final_message_id))))
    )
  })
  const read = async () => {
    if (disposed || !renderReady.value || !options.conversationId.value) return
    const runIds = readableRuns.value
      .map((r) => r.run_id)
      .filter((id) => !pendingReads.has(id) && !acknowledged.has(id))
    if (!runIds.length) return
    const treeId = resolveTreeId(options.conversationId.value)
    const generation = readGeneration
    runIds.forEach((id) => pendingReads.add(id))
    try {
      await markRunsRead(treeId, runIds)
      if (generation === readGeneration) runIds.forEach((id) => acknowledged.add(id))
    } catch {
      if (!disposed && generation === readGeneration) {
        if (readRetry) clearTimeout(readRetry)
        readRetry = setTimeout(() => void read(), 3000)
      }
    } finally {
      if (generation === readGeneration) runIds.forEach((id) => pendingReads.delete(id))
    }
  }
  // Allow a short dwell after renderer readiness. A status packet may precede
  // Vue's final render or a queued typewriter channel.
  watch(
    [renderReady, readableRuns],
    () => {
      if (readTimer) clearTimeout(readTimer)
      if (renderReady.value) readTimer = setTimeout(() => void read(), 250)
    },
    { immediate: true, flush: 'post' }
  )
  const onVisibility = () => {
    visible.value = document.visibilityState === 'visible'
  }
  document.addEventListener('visibilitychange', onVisibility)
  onScopeDispose(() => {
    disposed = true
    readGeneration++
    document.removeEventListener('visibilitychange', onVisibility)
    if (readTimer) clearTimeout(readTimer)
    if (readRetry) clearTimeout(readRetry)
  })
}
