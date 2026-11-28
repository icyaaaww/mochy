import { describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia, storeToRefs } from 'pinia'
import { createRouter, createMemoryHistory, type Router } from 'vue-router'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { useDraftStore } from '@/features/chat/stores/draftStore'
import { useConversationRoute } from './useConversationRoute'

// Mount a throwaway host driven by a real (memory) router so route reads and
// router.push/replace/back run end to end — mirrors useDestinationNav.test.
// The layout is the phone's unless a test says desktop: there /chat is the list.
function setup(onDesktop = false) {
  setActivePinia(createPinia())
  // The store's own id: a draft opened from the route clears it, as it does there.
  const chat = useChatStore()
  const { activeConversationId } = storeToRefs(chat)
  const desktop = ref(onDesktop)
  // selectConversation mirrors the real one: opens the entry (route → store), which lets
  // a fork shown over the entry left (or over this one, opened again) go.
  const selectConversation = vi.fn((id: string) => chat.setActiveConversation(id))
  const Noop = { render: () => h('div') }
  const router: Router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/chat', name: 'chat', component: Noop },
      { path: '/chat/c/:id', name: 'conversation', component: Noop },
      { path: '/chat/draft/:key', name: 'draft', component: Noop },
      { path: '/chat/settings/:section?', name: 'settings', component: Noop },
    ],
  })

  let api!: ReturnType<typeof useConversationRoute>
  const Host = defineComponent({
    setup() {
      api = useConversationRoute(activeConversationId, selectConversation, desktop)
      return () => h('div')
    },
  })

  return {
    chat,
    activeConversationId,
    selectConversation,
    desktop,
    drafts: useDraftStore(),
    router,
    Host,
    getApi: () => api,
  }
}

async function mountAt(s: ReturnType<typeof setup>, path: string) {
  await s.router.push(path)
  await s.router.isReady()
  mount(s.Host, { global: { plugins: [s.router] } })
  await nextTick()
}

describe('useConversationRoute', () => {
  describe('route → store', () => {
    it('selects the conversation named in the URL on mount', async () => {
      const s = setup()
      await mountAt(s, '/chat/c/abc')
      expect(s.selectConversation).toHaveBeenCalledWith('abc')
      expect(s.activeConversationId.value).toBe('abc')
    })

    it('selects on later navigation to a different conversation', async () => {
      const s = setup()
      await mountAt(s, '/chat')
      await s.router.push('/chat/c/xyz')
      await flushPromises()
      expect(s.selectConversation).toHaveBeenCalledWith('xyz')
    })

    it('opens the draft named in the URL; an unknown key as a new empty draft', async () => {
      const s = setup()
      await mountAt(s, '/chat/c/abc')
      await s.router.push('/chat/draft/from-a-reload')
      await flushPromises()
      expect(s.drafts.openKey).toBe('from-a-reload')
      expect(s.drafts.get('from-a-reload')?.messages).toEqual([])
      expect(s.activeConversationId.value).toBeNull()
      await s.router.push('/chat/c/abc')
      await flushPromises()
      expect(s.drafts.openKey).toBeNull()
    })

    // The previous release kept a new conversation's unsent text under a local_ address,
    // which no conversation answers to now.
    it('carries the previous release’s unsent new-conversation text into a draft, in its place', async () => {
      const s = setup()
      s.chat.setDraft('local_1700000000000', 'unsent before the update')
      await mountAt(s, '/chat/c/local_1700000000000')
      await flushPromises()
      const key = s.drafts.openKey
      expect(key).not.toBeNull()
      expect(s.router.currentRoute.value.fullPath).toBe(`/chat/draft/${key}`)
      expect(s.chat.drafts).toEqual({ [`${key}`]: 'unsent before the update' })
      expect(s.drafts.rows.map((row) => row.id)).toEqual([key])
      expect(s.selectConversation).not.toHaveBeenCalled()
    })

    it('a previous release’s new-conversation address with nothing kept opens /chat', async () => {
      const s = setup()
      await mountAt(s, '/chat/c/local_1700000000000')
      await flushPromises()
      expect(s.router.currentRoute.value.fullPath).toBe('/chat')
      expect(s.drafts.rows).toEqual([])
      expect(s.selectConversation).not.toHaveBeenCalled()
    })

    it('on the phone, /chat is the list: nothing is open', async () => {
      const s = setup()
      await mountAt(s, '/chat/draft/k-1')
      await s.router.push('/chat')
      await flushPromises()
      expect(s.router.currentRoute.value.name).toBe('chat')
      expect(s.drafts.openKey).toBeNull()
    })

    it('on desktop, /chat shows the empty draft beside the list, in place of /chat', async () => {
      const s = setup(true)
      await mountAt(s, '/chat/c/abc')
      await s.router.push('/chat')
      await flushPromises()
      const key = s.drafts.openKey
      expect(key).not.toBeNull()
      expect(s.router.currentRoute.value.fullPath).toBe(`/chat/draft/${key}`)
      s.router.back()
      await flushPromises()
      expect(s.router.currentRoute.value.params.id).toBe('abc')
      // The same empty draft comes back, never a pile of them.
      await s.router.push('/chat')
      await flushPromises()
      expect(s.drafts.openKey).toBe(key)
    })

    it('crossing to desktop on the list opens the empty draft there', async () => {
      const s = setup()
      await mountAt(s, '/chat')
      s.desktop.value = true
      await flushPromises()
      expect(s.router.currentRoute.value.name).toBe('draft')
    })

    it('clears the active conversation when navigating to the list', async () => {
      const s = setup()
      await mountAt(s, '/chat/c/abc')
      expect(s.activeConversationId.value).toBe('abc')
      await s.router.push('/chat')
      await flushPromises()
      expect(s.activeConversationId.value).toBeNull()
    })

    it('does not touch the store on destination routes (overlay survives)', async () => {
      const s = setup()
      await mountAt(s, '/chat/c/abc')
      s.selectConversation.mockClear()
      await s.router.push('/chat/settings')
      await flushPromises()
      // settings is an overlay; the underlying conversation must stay open.
      expect(s.selectConversation).not.toHaveBeenCalled()
      expect(s.activeConversationId.value).toBe('abc')
    })
  })

  describe('store → route', () => {
    it('routes to the conversation URL when the active id is set', async () => {
      const s = setup()
      await mountAt(s, '/chat')
      s.activeConversationId.value = 'conv-1'
      await flushPromises()
      expect(s.router.currentRoute.value.name).toBe('conversation')
      expect(s.router.currentRoute.value.params.id).toBe('conv-1')
    })

    it('routes back to the list when the active id is cleared', async () => {
      const s = setup()
      await mountAt(s, '/chat/c/conv-1')
      s.activeConversationId.value = null
      await flushPromises()
      expect(s.router.currentRoute.value.name).toBe('chat')
    })

    it('on desktop, the open conversation going away (a delete) leaves the empty draft', async () => {
      const s = setup(true)
      await mountAt(s, '/chat/c/conv-1')
      s.activeConversationId.value = null
      await flushPromises()
      expect(s.router.currentRoute.value.name).toBe('draft')
      expect(s.drafts.openKey).toBe(s.router.currentRoute.value.params.key)
    })

    it('REPLACES (not pushes) a draft with the branch its first message opened', async () => {
      const s = setup()
      await mountAt(s, '/chat')
      s.getApi().openDraft(s.drafts.ensureEmptyDraft().key)
      await flushPromises()
      const key = String(s.router.currentRoute.value.params.key)
      expect(s.drafts.openKey).toBe(key)
      // The 202 names the branch: the draft is spent and the branch is open.
      const replaceSpy = vi.spyOn(s.router, 'replace')
      const pushSpy = vi.spyOn(s.router, 'push')
      s.drafts.adopt(key, 'tree-789')
      s.activeConversationId.value = 'tree-789'
      await flushPromises()
      expect(replaceSpy).toHaveBeenCalledTimes(1)
      expect(pushSpy).not.toHaveBeenCalled()
      expect(s.router.currentRoute.value.params.id).toBe('tree-789')
      // Back lands on the list the draft was opened from, not the spent draft.
      s.router.back()
      await flushPromises()
      expect(s.router.currentRoute.value.name).toBe('chat')
    })

    it('stays where the user went when a draft left behind is adopted', async () => {
      const s = setup()
      await mountAt(s, '/chat/draft/k-1')
      await s.router.push('/chat/c/other')
      await flushPromises()
      s.drafts.adopt('k-1', 'tree-789')
      await flushPromises()
      expect(s.router.currentRoute.value.params.id).toBe('other')
      // Back onto the spent draft opens what it became.
      s.router.back()
      await flushPromises()
      expect(s.router.currentRoute.value.fullPath).toBe('/chat/c/tree-789')
    })

    // A fork (an edit, a retry, a send from a node) is a layer over the conversation it
    // came from, which stays open at its own address until the server names the branch.
    describe.each([
      ['on the phone', false],
      ['on desktop', true],
    ])('a fork %s', (_, onDesktop) => {
      const openFork = async () => {
        const s = setup(onDesktop)
        await mountAt(s, '/chat/c/before')
        await s.router.push('/chat/c/source')
        await flushPromises()
        s.chat.showView({ sourceId: 'source', path: [], messages: [] })
        await flushPromises()
        return s
      }
      const at = (s: ReturnType<typeof setup>) => s.router.currentRoute.value.fullPath

      it('stays at its source’s address, with no history entry of its own', async () => {
        const s = await openFork()
        expect(at(s)).toBe('/chat/c/source')
        expect(s.getApi().shownLocation.value).toEqual({
          name: 'conversation',
          params: { id: 'source' },
        })
        s.router.back()
        await flushPromises()
        expect(at(s)).toBe('/chat/c/before')
      })

      it('pushes its branch over the source at the 202, back returning to the source', async () => {
        const s = await openFork()
        // The 202 makes the branch what is open (useChat's adoption).
        s.chat.setActiveConversation('branch')
        await flushPromises()
        expect(at(s)).toBe('/chat/c/branch')
        s.router.back()
        await flushPromises()
        expect(at(s)).toBe('/chat/c/source')
        expect(s.activeConversationId.value).toBe('source')
        expect(s.chat.viewOf('source')).toBeUndefined()
      })

      it('is still shown on leaving settings for its source’s address', async () => {
        const s = await openFork()
        s.selectConversation.mockClear()
        await s.router.push('/chat/settings')
        // What leaving settings returns to (leaveDestination).
        await s.router.push(s.getApi().shownLocation.value)
        await flushPromises()
        expect(at(s)).toBe('/chat/c/source')
        expect(s.chat.viewOf('source')).toBeDefined()
        expect(s.selectConversation).not.toHaveBeenCalled()
      })

      it.each(['/chat/c/elsewhere', '/chat'])(
        'goes once %s opens; coming back shows the source itself',
        async (away) => {
          const s = await openFork()
          await s.router.push(away)
          await flushPromises()
          expect(s.chat.viewOf('source')).toBeUndefined()
          s.router.back()
          await flushPromises()
          expect(at(s)).toBe('/chat/c/source')
          expect(s.activeConversationId.value).toBe('source')
          expect(s.chat.viewOf('source')).toBeUndefined()
        }
      )

      it('gives way to its source when the source’s own row is opened', async () => {
        const s = await openFork()
        s.selectConversation.mockClear()
        await s.getApi().openConversation('source')
        await flushPromises()
        expect(s.selectConversation).toHaveBeenCalledWith('source')
        expect(s.activeConversationId.value).toBe('source')
        expect(s.chat.viewOf('source')).toBeUndefined()
        expect(at(s)).toBe('/chat/c/source')
        s.router.back()
        await flushPromises()
        expect(at(s)).toBe('/chat/c/before')
      })
    })

    it('places what is shown: a conversation at its address, a new draft at its own, nothing at the list', async () => {
      const s = setup()
      await mountAt(s, '/chat/c/abc')
      expect(s.getApi().shownLocation.value).toEqual({
        name: 'conversation',
        params: { id: 'abc' },
      })
      s.drafts.open('k-1')
      expect(s.getApi().shownLocation.value).toEqual({ name: 'draft', params: { key: 'k-1' } })
      s.drafts.close()
      expect(s.getApi().shownLocation.value).toEqual({ name: 'chat' })
    })

    it('does not leave a destination route when the active id is set (cold-start restore)', async () => {
      const s = setup()
      // Boot straight onto a settings deep link, then a cold-start restore sets
      // the last conversation into the store. The user must stay on settings.
      await mountAt(s, '/chat/settings/usage')
      s.activeConversationId.value = 'tree-restored'
      await flushPromises()
      expect(s.router.currentRoute.value.name).toBe('settings')
      expect(s.activeConversationId.value).toBe('tree-restored')
    })

    it('does not leave a destination route when the active id is cleared', async () => {
      const s = setup()
      await mountAt(s, '/chat/settings/usage')
      s.activeConversationId.value = null
      await flushPromises()
      expect(s.router.currentRoute.value.name).toBe('settings')
    })

    it('pushes (keeps a back entry) between two real conversations', async () => {
      const s = setup()
      await mountAt(s, '/chat')
      s.activeConversationId.value = 'real-A'
      await flushPromises()
      const pushSpy = vi.spyOn(s.router, 'push')
      s.activeConversationId.value = 'real-B'
      await flushPromises()
      expect(pushSpy).toHaveBeenCalled()
      // Back returns to conversation A (push semantics, not replace).
      s.router.back()
      await flushPromises()
      expect(s.router.currentRoute.value.params.id).toBe('real-A')
    })
  })

  describe('openConversation / goBack', () => {
    it('openConversation pushes the conversation route', async () => {
      const s = setup()
      await mountAt(s, '/chat')
      s.getApi().openConversation('abc')
      await flushPromises()
      expect(s.router.currentRoute.value.name).toBe('conversation')
      expect(s.router.currentRoute.value.params.id).toBe('abc')
    })

    it('goBack reuses the previous list entry when one exists', async () => {
      const s = setup()
      await mountAt(s, '/chat')
      s.getApi().openConversation('abc')
      await flushPromises()
      s.getApi().goBack()
      await flushPromises()
      expect(s.router.currentRoute.value.name).toBe('chat')
    })

    it('goBack falls back to the list when deep-linked straight into a conversation', async () => {
      const s = setup()
      // Deep link: conversation is the first (bottom) entry, no list beneath it.
      await mountAt(s, '/chat/c/abc')
      const backSpy = vi.spyOn(s.router, 'back')
      s.getApi().goBack()
      await flushPromises()
      expect(backSpy).not.toHaveBeenCalled()
      expect(s.router.currentRoute.value.name).toBe('chat')
    })

    it('the list button reveals the list rather than the previously visited conversation', async () => {
      const s = setup()
      await mountAt(s, '/chat/c/first')
      s.getApi().openConversation('second')
      await flushPromises()
      s.getApi().goBack()
      await flushPromises()
      expect(s.router.currentRoute.value.name).toBe('chat')
    })
  })
})
