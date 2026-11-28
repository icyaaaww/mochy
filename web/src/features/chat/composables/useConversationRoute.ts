import { computed, watch, type Ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { useDraftStore } from '@/features/chat/stores/draftStore'
import { backInApp } from '@/shared/composables/useNativeTraversal'

// Binds what the content shows to the URL so the browser history stack carries a
// conversation layer (enables PWA back-gesture / back-button).
//
//   /chat              → the list; on desktop, where something is always shown beside
//                        it, it is replaced by the empty new-conversation draft
//   /chat/c/:id        → conversation :id open (the view over it, a branch run before the
//                        server names its branch included: it has no address of its own)
//   /chat/draft/:key   → new-conversation draft :key open (activeConversationId === null);
//                        a key whose first message opened a branch is replaced by it
//   /chat/settings, /chat/models → overlay destinations; what is open underneath is
//                    intentionally left untouched.
//
// Two-way sync with compare-before-act on both sides so neither watcher echoes
// the other into a loop. Extracted from ChatLayout so the invariants are unit-
// testable (mirrors useDestinationNav).
export function useConversationRoute(
  activeConversationId: Ref<string | null>,
  selectConversation: (id: string) => void | Promise<void>,
  desktop: Ref<boolean>
) {
  const route = useRoute()
  const router = useRouter()
  const chat = useChatStore()
  const drafts = useDraftStore()
  const conversation = (id: string) => ({ name: 'conversation' as const, params: { id } })
  const draft = (key: string) => ({ name: 'draft' as const, params: { key } })

  // route → store: the URL is the source of truth for what is open. Only the chat
  // routes drive the store; destination routes (settings/models) are ignored so what
  // is open underneath them survives.
  watch(
    [() => route.name, () => route.params.id, () => route.params.key, desktop],
    ([name, idParam, keyParam]) => {
      if (name === 'conversation') {
        const id = String(idParam)
        // The previous release kept a new conversation's unsent text under a local_ address:
        // it carries over into a draft, which takes that address's place.
        if (id.startsWith('local_')) {
          if (!chat.drafts[id]) return void router.replace({ name: 'chat' })
          const { key } = drafts.create()
          chat.moveComposer(id, key)
          return void router.replace(draft(key))
        }
        drafts.close()
        if (id && id !== activeConversationId.value) selectConversation(id)
      } else if (name === 'draft') {
        const key = String(keyParam)
        const branch = drafts.adopted[key]
        if (branch) router.replace(conversation(branch))
        else drafts.open(key)
      } else if (name === 'chat') {
        if (activeConversationId.value !== null) chat.setActiveConversation(null)
        if (!desktop.value) return drafts.close()
        const { key } = drafts.ensureEmptyDraft()
        drafts.open(key)
        router.replace(draft(key))
      }
    },
    { immediate: true }
  )

  // Where what is shown lives: an entry at its address, a new conversation's draft at its
  // own, nothing at the list. Leaving an overlay returns here.
  const shownLocation = computed(() => {
    const entry = activeConversationId.value
    if (entry !== null) return conversation(entry)
    return drafts.openKey === null ? { name: 'chat' as const } : draft(drafts.openKey)
  })

  // store → route: keep the URL following what is open. Symmetric to the route →
  // store side: while on a destination overlay (settings/models) the route is owned
  // by destination nav, so a store change (e.g. a cold-start restore that sets the
  // active id) updates state silently without yanking the user off the settings page.
  watch(shownLocation, (to) => {
    const name = route.name
    if (name !== 'conversation' && name !== 'chat' && name !== 'draft') return
    if (to.name === 'conversation') {
      const { id } = to.params
      if (name === 'conversation' && route.params.id === id) return
      // A draft's first message named its branch: REPLACE, so a back gesture does not
      // land on the spent draft. A view's branch is pushed over the entry it showed over.
      if (name === 'draft' && drafts.adopted[String(route.params.key)] === id) router.replace(to)
      else router.push(to)
    } else if (to.name === 'draft') {
      const { key } = to.params
      // /chat on desktop is already being replaced by this draft.
      if (name === 'draft' ? route.params.key === key : name === 'chat' && desktop.value) return
      router.push(to)
    } else if (name !== 'chat') {
      router.push(to)
    }
  })

  // Opening a conversation pushes a history entry so a back gesture returns to
  // wherever the user came from (list, or the previous conversation). An entry a view
  // shows over is at its address already, where the router drops the push: it is opened
  // again here, which shows it itself.
  const openConversation = (id: string) => {
    if (id === activeConversationId.value && chat.viewOf(id)) void selectConversation(id)
    return router.push(conversation(id))
  }
  const openDraft = (key: string) => router.push(draft(key))

  // The explicit list button always reveals the list, even after switching chats
  // or arriving from settings. Native browser gestures still follow history.
  const goBack = () => {
    if (router.options.history.state?.back === '/chat') {
      backInApp(router)
    } else {
      router.push({ name: 'chat' })
    }
  }

  return { openConversation, openDraft, goBack, shownLocation }
}
