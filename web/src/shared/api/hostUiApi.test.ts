import { beforeEach, describe, expect, it, vi } from 'vitest'

// Requirements under test: each host-screen call reaches its route with the
// documented body, hands back what the server answered, and lets failures
// reach the caller.

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('@/shared/api/base', () => ({ chatApiClient: api }))
const host = await import('./hostUiApi')

beforeEach(() => {
  vi.clearAllMocks()
})

describe('host screen API', () => {
  it('reads whether the caller has a screen and its notification access', async () => {
    api.get.mockResolvedValue({ data: { available: true, notifications: 'granted' } })
    await expect(host.getHostUi()).resolves.toEqual({ available: true, notifications: 'granted' })
    expect(api.get).toHaveBeenCalledWith('/api/host-ui')
    api.get.mockResolvedValue({ data: { available: false } })
    await expect(host.getHostUi()).resolves.toEqual({ available: false, notifications: undefined })
    api.get.mockRejectedValue(new Error('down'))
    await expect(host.getHostUi()).rejects.toThrow('down')
  })

  it('asks the host to open a URL', async () => {
    api.post.mockResolvedValue({ data: undefined })
    await host.openOnHost('https://example.com')
    expect(api.post).toHaveBeenCalledWith('/api/host-ui/open', { url: 'https://example.com' })
  })

  it('hands a file over under its name', async () => {
    api.post.mockResolvedValue({ data: '' })
    const blob = new Blob(['png'], { type: 'image/png' })
    await expect(host.saveOnHost('chat.png', blob)).resolves.toBeUndefined()
    expect(api.post).toHaveBeenCalledWith('/api/host-ui/downloads', blob, {
      params: { name: 'chat.png' },
      headers: { 'Content-Type': 'image/png' },
    })
    await host.saveOnHost('raw', new Blob(['x']))
    expect(api.post.mock.calls[1]?.[2]).toEqual({
      params: { name: 'raw' },
      headers: { 'Content-Type': 'application/octet-stream' },
    })
  })

  it('posts a notification and asks for access', async () => {
    const notice = { title: 't', body: 'b', tag: 'g', path: '/chat/c/1' }
    api.post.mockResolvedValue({ data: undefined })
    await host.notifyOnHost(notice)
    expect(api.post).toHaveBeenCalledWith('/api/host-ui/notifications', notice)
    api.post.mockResolvedValue({ data: { notifications: 'denied' } })
    await expect(host.requestHostNotifications()).resolves.toBe('denied')
    expect(api.post).toHaveBeenLastCalledWith('/api/host-ui/notifications/access')
  })
})
