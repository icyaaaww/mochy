import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { createWebHistory, type RouterHistory } from 'vue-router'
import { writeAppStorage } from '@/shared/lib/storage/appStorage'
import { restoreLastConversation } from './restoreLastConversation'

const histories: RouterHistory[] = []
// A cold start begins on a fresh page at `path`: one history entry, no router state.
// The rewrite is synchronous: by the time restoreLastConversation returns (before the
// router starts and before any frame), the history is what the router will read.
const coldStart = (path: string) => {
  window.history.replaceState(null, '', path)
  const start = window.history.length
  const history = createWebHistory()
  histories.push(history)
  restoreLastConversation(history)
  return { history, added: () => window.history.length - start }
}

const back = (history: RouterHistory) =>
  new Promise<string>((resolve) => {
    const stop = history.listen((to) => {
      stop()
      resolve(to)
    })
    history.go(-1)
  })

describe('restoreLastConversation', () => {
  beforeEach(() => localStorage.clear())
  afterEach(() => {
    for (const history of histories.splice(0)) history.destroy()
  })

  it('reopens the conversation left open at once, with the list underneath it', async () => {
    writeAppStorage('lastConversationId', 'session-123')
    const { history, added } = coldStart('/chat')

    // No frame or task passes: the app mounts on the conversation right after.
    expect(history.location).toBe('/chat/c/session-123')
    expect(window.location.pathname).toBe('/chat/c/session-123')
    expect(added()).toBe(1)
    // The in-app list button goes back only when the list is directly underneath.
    expect(history.state.back).toBe('/chat')

    await expect(back(history)).resolves.toBe('/chat')
  })

  it('reopens it from the site root, which redirects to the list', () => {
    writeAppStorage('lastConversationId', 'session-123')
    const { history } = coldStart('/')

    expect(history.location).toBe('/chat/c/session-123')
    expect(history.state.back).toBe('/chat')
  })

  it('opens the list when no conversation was left open', () => {
    const { history, added } = coldStart('/chat')

    expect(history.location).toBe('/chat')
    expect(added()).toBe(0)
  })

  it('leaves any other start alone', () => {
    writeAppStorage('lastConversationId', 'session-123')
    for (const path of ['/chat/c/other', '/chat/settings/display', '/chat?tab=x', '/dev/stream']) {
      const { history, added } = coldStart(path)
      expect(history.location).toBe(path)
      expect(added()).toBe(0)
    }
  })

  it('encodes the id as one path segment', () => {
    writeAppStorage('lastConversationId', 'a/b c')
    const { history } = coldStart('/chat')

    expect(history.location).toBe('/chat/c/a%2Fb%20c')
  })
})
