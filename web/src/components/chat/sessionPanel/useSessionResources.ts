import { computed, reactive, watch, type Ref } from 'vue'
import { storeToRefs } from 'pinia'
import { useRouter } from 'vue-router'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { useBackgroundTasks } from '@/features/chat/composables/backgroundTasks'
import { cancelRun, type Conversation, type Message } from '@/features/chat'
import { sessionResources, type SessionResource } from './sessionResources'

/** The open branch's background tasks and sub-agents, live, with Stop and Open.
 * Also provides the task list to the tool cards below, so it is fetched once. */
export function useSessionResources(input: {
  conversationId: Ref<string | null | undefined>
  conversation: Ref<Conversation | undefined>
  messages: Ref<readonly Message[]>
}) {
  const store = useChatStore()
  const { conversations, activities } = storeToRefs(store)
  const router = useRouter()
  const background = useBackgroundTasks(input.conversationId)
  const treeId = computed(
    () =>
      input.conversation.value?.treeId ??
      conversations.value.find((c) => c.id === input.conversationId.value)?.treeId
  )
  const pending = reactive(new Set<string>())
  const failed = reactive(new Set<string>())
  const items = computed<SessionResource[]>(() =>
    sessionResources({
      messages: input.messages.value,
      tasks: background.tasks.value,
      treeId: treeId.value,
      conversations: conversations.value,
      activities: activities.value,
      pending,
      failed,
    })
  )
  // Once it has ended, neither a stop under way nor a failed one applies; a sub-agent
  // continued later runs again under the same key.
  watch(items, (list) => {
    for (const item of list) {
      if (item.running) continue
      pending.delete(item.key)
      failed.delete(item.key)
    }
  })
  const running = computed(() => items.value.filter((item) => item.running))
  const ended = computed(() => items.value.filter((item) => !item.running))

  async function stop(item: SessionResource) {
    pending.add(item.key)
    failed.delete(item.key)
    try {
      // A backgrounded Agent call stops with its task; one still in the run, by its branch.
      if (item.taskId) await background.cancel(item.taskId)
      else if (item.sessionId) await cancelRun(item.sessionId)
    } catch {
      pending.delete(item.key)
      failed.add(item.key)
    }
  }
  function open(item: SessionResource) {
    if (item.sessionId) void router.push({ name: 'conversation', params: { id: item.sessionId } })
  }
  return { running, ended, stop, open }
}
