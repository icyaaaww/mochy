import { afterEach, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { removeAppStorage, writeAppStorage } from '@/shared/lib/storage/appStorage'
import { writeJsonCache } from '@/shared/lib/storage/jsonCache'
import { writeComposerDrafts } from '@/features/chat/composerDraftStorage'
import { writeStoredDrafts } from '@/features/chat/draftStorage'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { useDraftStore } from '@/features/chat/stores/draftStore'

vi.mock('@/features/auth/api/authApi', () => ({
  getUserInfo: async () => ({ sub: 'writer' }),
}))
vi.mock('@/shared/api/hostUiApi', () => ({ getHostUi: async () => ({}) }))
vi.mock('@/shared/api/capabilitiesApi', () => ({ fetchCapabilities: async () => ({}) }))
vi.mock('@/features/experience/preferencesSync', () => ({ startPreferencesSync: vi.fn() }))
vi.mock('@/layout/ChatLayout.vue', () => ({
  default: {
    setup() {
      useDraftStore().open('note')
      return () => null
    },
  },
}))

afterEach(() => {
  vi.unstubAllEnvs()
  vi.unstubAllGlobals()
  document.body.replaceChildren()
  history.replaceState(null, '', '/')
  localStorage.clear()
  sessionStorage.clear()
})

it('restores the composer and draft row on the first page after signing back in', async () => {
  vi.stubEnv('VITE_ENABLE_AUTH', 'true')
  vi.stubEnv('VITE_ENABLE_CLIENT_EXECUTOR', 'false')
  vi.stubGlobal('requestIdleCallback', vi.fn())
  document.body.innerHTML = '<div id="app"></div>'
  history.replaceState(null, '', '/chat/draft/note')

  writeJsonCache('authUser', { sub: 'writer' })
  writeComposerDrafts({ note: 'unfinished' })
  writeStoredDrafts([{ key: 'note', listedAt: 123 }])
  // An expired login leaves the owner but no cached identity.
  writeAppStorage('accountOwner', 'writer')
  removeAppStorage('authUser')

  await import('./main')
  const { default: router } = await import('./router')
  await router.isReady()
  await nextTick()

  expect(useChatStore().drafts.note).toBe('unfinished')
  expect(useDraftStore().rows).toMatchObject([
    { id: 'note', updatedAt: 123, lastMessage: { content: 'unfinished' } },
  ])
})
