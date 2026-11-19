import { watch, type Ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { isEphemeralConversationId } from '@/features/chat/composables/useChat'
import { backInApp } from '@/shared/composables/useNativeTraversal'

// Binds the open-conversation identity to the URL so the browser history stack
// carries a conversation layer (enables PWA back-gesture / back-button).
//
//   /chat          → list   (activeConversationId === null)
//   /chat/c/:id    → conversation :id open
//   /chat/settings, /chat/models → overlay destinations; the underlying
//                    activeConversationId is intentionally left untouched.
//
// Two-way sync with compare-before-act on both sides so neither watcher echoes
// the other into a loop. Extracted from ChatLayout so the invariants are unit-
// testable (mirrors useDestinationNav).
export function useConversationRoute(
  activeConversationId: Ref<string | null>,
  selectConversation: (id: string) => void | Promise<void>
) {
  const route = useRoute()
  const router = useRouter()

  // route → store: the URL is the source of truth for which conversation is open.
  // Only the chat/conversation routes drive the store; destination routes (settings/
  // models) are ignored so the conversation underneath them survives.
  watch(
    [() => route.name, () => route.params.id],
    ([name, idParam]) => {
      if (name === 'conversation') {
        const id = String(idParam)
        if (id && id !== activeConversationId.value) selectConversation(id)
      } else if (name === 'chat') {
        if (activeConversationId.value !== null) activeConversationId.value = null
      }
    },
    { immediate: true }
  )

  // store → route: keep the URL following the active conversation. Symmetric to
  // the route → store side: while on a destination overlay (settings/models) the
  // route is owned by destination nav, so a store change (e.g. a cold-start
  // restore that sets the active id) updates state silently without yanking the
  // user off the settings page onto the conversation.
  watch(activeConversationId, (id, prev) => {
    if (route.name !== 'conversation' && route.name !== 'chat') return
    if (id === null) {
      if (route.name !== 'chat') router.push({ name: 'chat' })
      return
    }
    if (route.name === 'conversation' && route.params.id === id) return
    // local_* → the branch's id (see useChat onRunStarted): REPLACE so the dead
    // id is not left on the stack for a back-gesture to land on.
    const target = { name: 'conversation' as const, params: { id } }
    if (prev && isEphemeralConversationId(prev) && !isEphemeralConversationId(id)) {
      router.replace(target)
    } else {
      router.push(target)
    }
  })

  // Opening a conversation pushes a history entry so a back gesture returns to
  // wherever the user came from (list, or the previous conversation).
  const openConversation = (id: string) => router.push({ name: 'conversation', params: { id } })

  // The explicit list button always reveals the list, even after switching chats
  // or arriving from settings. Native browser gestures still follow history.
  const goBack = () => {
    if (router.options.history.state?.back === '/chat') {
      backInApp(router)
    } else {
      router.push({ name: 'chat' })
    }
  }

  return { openConversation, goBack }
}
