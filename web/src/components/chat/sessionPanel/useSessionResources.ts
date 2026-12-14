import { computed, reactive, watch, type Ref } from 'vue'
import { storeToRefs } from 'pinia'
import { useRouter } from 'vue-router'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { useBackgroundTasks } from '@/features/chat/composables/backgroundTasks'
import { useMonitors } from '@/features/chat/composables/monitors'
import { cancelRun, type Conversation, type Message } from '@/features/chat'
import { sessionResources, type SessionResource } from './sessionResources'
import { monitorRows, type MonitorRow } from './sessionMonitors'

/** The open branch's background tasks and sub-agents, live, with Stop and Open, and the
 * conversation's monitors with Cancel, read while the panel is `open`.
 * Also provides the task list to the tool cards below, so it is fetched once. */
export function useSessionResources(input: {
  conversationId: Ref<string | null | undefined>
  conversation: Ref<Conversation | undefined>
  messages: Ref<readonly Message[]>
  open: Ref<boolean>
}) {
  const store = useChatStore()
  const { conversations, activities } = storeToRefs(store)
  const router = useRouter()
  const treeId = computed(
    () => input.conversation.value?.treeId ?? store.treeIdOf(input.conversationId.value)
  )
  const background = useBackgroundTasks(input.conversationId, treeId, input.open)
  // Child activity may change without a version bump on the parent.
  watch(
    () =>
      input.open.value &&
      background.agents.value
        .map((a) => activities.value[a.session_id]?.active_run?.run_id ?? '')
        .join(','),
    (next, prev) => {
      if (next !== false && prev !== false && next !== prev) void background.refresh()
    }
  )
  const pending = reactive(new Set<string>())
  const failed = reactive(new Set<string>())
  // Only supplement a partial branch. A map view holds the whole path to its chosen node.
  const olderBranch = computed(() => {
    const id = input.conversationId.value
    return id && store.hasMoreMessages[id] && !store.showsView(id)
      ? input.conversation.value?.sessionId || id
      : undefined
  })
  const items = computed<SessionResource[]>(() =>
    sessionResources({
      messages: input.messages.value,
      tasks: background.tasks.value,
      agents: background.agents.value,
      treeId: treeId.value,
      branchId: olderBranch.value,
      conversations: conversations.value,
      activities: activities.value,
      pending,
      failed,
    })
  )
  // Once it has ended, neither a stop under way nor a failed one applies; a sub-agent
  // continued later runs again under the same key.
  watch(items, (list, previous) => {
    const live = new Set(
      list.filter((item) => item.running).map((item) => item.activeId ?? item.key)
    )
    for (const item of previous) {
      const key = item.activeId ?? item.key
      if (live.has(key)) continue
      pending.delete(key)
      failed.delete(key)
    }
  })
  const running = computed(() => items.value.filter((item) => item.running))
  const ended = computed(() => items.value.filter((item) => !item.running))

  async function stop(item: SessionResource) {
    const key = item.activeId ?? item.key
    pending.add(key)
    failed.delete(key)
    try {
      // A backgrounded Agent call stops with its task; one still in the run, by its branch.
      if (item.taskId) await background.cancel(item.taskId)
      else if (item.sessionId) {
        if (item.activeId) await cancelRun(item.sessionId, item.activeId)
        else await cancelRun(item.sessionId)
        await background.refresh()
      }
    } catch {
      pending.delete(key)
      failed.add(key)
    }
  }
  function open(item: SessionResource) {
    if (item.sessionId) void router.push({ name: 'conversation', params: { id: item.sessionId } })
  }

  const monitorList = useMonitors(input.conversationId, treeId, input.open)
  const cancelling = reactive(new Set<string>())
  const cancelFailed = reactive(new Set<string>())
  // A failed cancel is told until the list is read again, which shows where the monitor stands.
  watch(monitorList.monitors, () => cancelFailed.clear())
  const monitors = computed(() =>
    monitorRows(monitorList.monitors.value, monitorList.now.value, cancelling, cancelFailed)
  )
  // A cancel answers with the monitor's ended state, so its row leaves the active once it lands.
  async function cancelMonitor(row: MonitorRow) {
    cancelling.add(row.id)
    cancelFailed.delete(row.id)
    try {
      await monitorList.cancel(row.id)
    } catch {
      cancelFailed.add(row.id)
    } finally {
      cancelling.delete(row.id)
    }
  }
  return { running, ended, stop, open, monitors, cancelMonitor }
}
