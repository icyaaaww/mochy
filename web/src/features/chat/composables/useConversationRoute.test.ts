import { describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createRouter, createMemoryHistory, type Router } from 'vue-router'
import { useConversationRoute } from './useConversationRoute'

// Mount a throwaway host driven by a real (memory) router so route reads and
// router.push/replace/back run end to end — mirrors useDestinationNav.test.
function setup() {
  const activeConversationId = ref<string | null>(null)
  // selectConversation mirrors the real one: sets the active id (route → store).
  const selectConversation = vi.fn((id: string) => {
    activeConversationId.value = id
  })
  const Noop = { render: () => h('div') }
  const router: Router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/chat', name: 'chat', component: Noop },
      { path: '/chat/c/:id', name: 'conversation', component: Noop },
      { path: '/chat/settings/:section?', name: 'settings', component: Noop },
    ],
  })

  let api!: ReturnType<typeof useConversationRoute>
  const Host = defineComponent({
    setup() {
      api = useConversationRoute(activeConversationId, selectConversation)
      return () => h('div')
    },
  })

  return { activeConversationId, selectConversation, router, Host, getApi: () => api }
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

    it('REPLACES (not pushes) on local_* → real treeId so the dead local entry is dropped', async () => {
      const s = setup()
      await mountAt(s, '/chat')
      // New conversation: local id is pushed onto the stack.
      s.activeConversationId.value = 'local_123'
      await flushPromises()
      expect(s.router.currentRoute.value.params.id).toBe('local_123')
      // First message resolves the real treeId — must replace, not push.
      const replaceSpy = vi.spyOn(s.router, 'replace')
      const pushSpy = vi.spyOn(s.router, 'push')
      s.activeConversationId.value = 'tree-789'
      await flushPromises()
      expect(replaceSpy).toHaveBeenCalledTimes(1)
      expect(pushSpy).not.toHaveBeenCalled()
      expect(s.router.currentRoute.value.params.id).toBe('tree-789')
      // Back must land on the list, NOT the dead local_123 entry.
      s.router.back()
      await flushPromises()
      expect(s.router.currentRoute.value.name).toBe('chat')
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
