// @vitest-environment node
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it, vi } from 'vitest'
import { NOTIFICATION_OPEN_MESSAGE } from './systemNotification'

// public/notification-sw.js runs in the service worker; here it runs against a
// fake worker scope that records what a click does.
const source = readFileSync(
  fileURLToPath(new URL('../../../public/notification-sw.js', import.meta.url)),
  'utf8'
)

interface FakeWindow {
  visibilityState: 'visible' | 'hidden'
  focus: ReturnType<typeof vi.fn>
  postMessage: ReturnType<typeof vi.fn>
}

const fakeWindow = (visibilityState: FakeWindow['visibilityState']): FakeWindow => {
  const w: FakeWindow = { visibilityState, focus: vi.fn(), postMessage: vi.fn() }
  w.focus.mockResolvedValue(w)
  return w
}

async function click(windows: FakeWindow[], data: unknown) {
  let onClick: ((event: unknown) => void) | undefined
  const clients = {
    matchAll: vi.fn().mockResolvedValue(windows),
    openWindow: vi.fn().mockResolvedValue(null),
  }
  const self = {
    clients,
    addEventListener: (type: string, listener: (event: unknown) => void) => {
      if (type === 'notificationclick') onClick = listener
    },
  }
  new Function('self', source)(self)
  const close = vi.fn()
  let done: Promise<unknown> = Promise.resolve()
  onClick?.({ notification: { close, data }, waitUntil: (p: Promise<unknown>) => (done = p) })
  await done
  return { close, clients }
}

describe('a notification click in the service worker', () => {
  it('brings the visible window forward and tells it the path', async () => {
    const hidden = fakeWindow('hidden')
    const visible = fakeWindow('visible')
    const { close, clients } = await click([hidden, visible], { path: '/chat/c/conv-1' })
    expect(close).toHaveBeenCalled()
    expect(visible.focus).toHaveBeenCalled()
    expect(visible.postMessage).toHaveBeenCalledWith({
      type: NOTIFICATION_OPEN_MESSAGE,
      path: '/chat/c/conv-1',
    })
    expect(hidden.postMessage).not.toHaveBeenCalled()
    expect(clients.openWindow).not.toHaveBeenCalled()
  })

  it('uses a background window when none is visible', async () => {
    const hidden = fakeWindow('hidden')
    await click([hidden], { path: '/chat/c/conv-1' })
    expect(hidden.focus).toHaveBeenCalled()
    expect(hidden.postMessage).toHaveBeenCalledWith(
      expect.objectContaining({ path: '/chat/c/conv-1' })
    )
  })

  it('still tells the window when focusing it gives nothing back', async () => {
    const w = fakeWindow('visible')
    w.focus.mockResolvedValue(null)
    await click([w], { path: '/chat/c/conv-1' })
    expect(w.postMessage).toHaveBeenCalled()
  })

  it('opens the app at the path when no window is open', async () => {
    const { clients } = await click([], { path: '/chat/c/conv-1' })
    expect(clients.openWindow).toHaveBeenCalledWith('/chat/c/conv-1')
  })

  it('opens the chat list for a notification without a path', async () => {
    const { clients } = await click([], undefined)
    expect(clients.openWindow).toHaveBeenCalledWith('/chat')
  })
})
