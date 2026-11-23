import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

type Module = typeof import('./systemNotification')

const hostApi = vi.hoisted(() => ({
  notifyOnHost: vi.fn(),
  requestHostNotifications: vi.fn(),
  getHostUi: vi.fn(),
  openOnHost: vi.fn(),
  saveOnHost: vi.fn(),
}))
vi.mock('@/shared/api/hostUiApi', () => hostApi)

// The page's view of the server's own screen, from the module load gave.
const hostScreen = async (notifications: 'default' | 'granted' | 'denied' | 'unsupported') => {
  const { hostUi } = await import('@/shared/services/hostUi')
  hostUi.available = true
  hostUi.notifications = notifications
  return hostUi
}

// A browser's Notification: the permission it holds and every one the page made.
class FakeNotification {
  static permission: NotificationPermission = 'granted'
  static requestPermission = vi.fn<() => Promise<NotificationPermission>>()
  static made: FakeNotification[] = []
  onclick: (() => void) | null = null
  close = vi.fn()
  constructor(
    public title: string,
    public options: NotificationOptions
  ) {
    FakeNotification.made.push(this)
  }
}

const notice = { title: '修复登录', body: '好了', tag: 'conv-1', path: '/chat/c/conv-1' }

let swListeners: ((event: MessageEvent) => void)[] = []
const serviceWorker = (registration?: { active?: object; showNotification?: unknown }) => {
  swListeners = []
  Object.defineProperty(navigator, 'serviceWorker', {
    configurable: true,
    value: {
      getRegistration: vi.fn().mockResolvedValue(registration),
      addEventListener: (_: string, listener: (event: MessageEvent) => void) =>
        swListeners.push(listener),
    },
  })
}

// The module keeps whether the page installed it; each test starts from a fresh one.
const load = async (): Promise<Module> => {
  vi.resetModules()
  return import('./systemNotification')
}

beforeEach(() => {
  FakeNotification.permission = 'granted'
  FakeNotification.made = []
  vi.stubGlobal('Notification', FakeNotification)
  serviceWorker(undefined)
})

afterEach(() => {
  vi.unstubAllGlobals()
  Reflect.deleteProperty(navigator, 'serviceWorker')
})

describe('showing a notification', () => {
  it('shows nothing until the app page installs it', async () => {
    const { showSystemNotification } = await load()
    await showSystemNotification(notice)
    expect(FakeNotification.made).toHaveLength(0)
  })

  it.each(['default', 'denied'] as const)('shows nothing while permission is %s', async (p) => {
    const m = await load()
    m.installSystemNotifications(vi.fn())
    FakeNotification.permission = p
    await m.showSystemNotification(notice)
    expect(FakeNotification.made).toHaveLength(0)
  })

  it('shows it through the service worker when one is active', async () => {
    const showNotification = vi.fn().mockResolvedValue(undefined)
    serviceWorker({ active: {}, showNotification })
    const m = await load()
    m.installSystemNotifications(vi.fn())
    await m.showSystemNotification(notice)
    expect(showNotification).toHaveBeenCalledWith('修复登录', {
      body: '好了',
      tag: 'conv-1',
      icon: '/icon-192.png',
      data: { path: '/chat/c/conv-1' },
    })
    expect(FakeNotification.made).toHaveLength(0)
  })

  it('shows it from the page without an active service worker; a click opens its path', async () => {
    serviceWorker({ showNotification: vi.fn() })
    const focus = vi.spyOn(window, 'focus').mockImplementation(() => {})
    const open = vi.fn()
    const m = await load()
    m.installSystemNotifications(open)
    await m.showSystemNotification(notice)
    const [shown] = FakeNotification.made
    expect(shown).toMatchObject({ title: '修复登录', options: { body: '好了', tag: 'conv-1' } })
    shown?.onclick?.()
    expect(focus).toHaveBeenCalled()
    expect(shown?.close).toHaveBeenCalled()
    expect(open).toHaveBeenCalledWith('/chat/c/conv-1')
  })

  it('shows it from the page where there is no service worker at all', async () => {
    Reflect.deleteProperty(navigator, 'serviceWorker')
    const m = await load()
    m.installSystemNotifications(vi.fn())
    await m.showSystemNotification(notice)
    expect(FakeNotification.made).toHaveLength(1)
  })
})

describe('a click handled by the service worker', () => {
  it('opens the path it names in this page', async () => {
    const open = vi.fn()
    const m = await load()
    m.installSystemNotifications(open)
    const message = (data: unknown) =>
      swListeners.forEach((listener) => listener(new MessageEvent('message', { data })))
    message({ type: m.NOTIFICATION_OPEN_MESSAGE, path: '/chat/c/conv-1' })
    message({ type: 'other', path: '/chat/c/conv-2' })
    message({ type: m.NOTIFICATION_OPEN_MESSAGE })
    message(null)
    expect(open).toHaveBeenCalledTimes(1)
    expect(open).toHaveBeenCalledWith('/chat/c/conv-1')
  })
})

describe('asking for permission', () => {
  it('reports a browser without notifications as unsupported', async () => {
    vi.stubGlobal('Notification', undefined)
    const m = await load()
    expect(m.systemNotificationAccess()).toBe('unsupported')
    expect(await m.requestSystemNotificationAccess()).toBe('unsupported')
  })

  it('asks the browser only while it has not decided', async () => {
    FakeNotification.permission = 'default'
    FakeNotification.requestPermission.mockResolvedValue('granted')
    const m = await load()
    expect(await m.requestSystemNotificationAccess()).toBe('granted')
    expect(FakeNotification.requestPermission).toHaveBeenCalledTimes(1)
  })

  it.each(['granted', 'denied'] as const)('does not ask again once %s', async (p) => {
    FakeNotification.permission = p
    const m = await load()
    expect(await m.requestSystemNotificationAccess()).toBe(p)
    expect(FakeNotification.requestPermission).not.toHaveBeenCalled()
  })
})

describe("on the screen of the server's own host", () => {
  beforeEach(() => {
    hostApi.notifyOnHost.mockReset().mockResolvedValue(undefined)
    hostApi.requestHostNotifications.mockReset()
  })

  it("reports and asks for the host's access, not the web view's", async () => {
    vi.stubGlobal('Notification', undefined)
    const m = await load()
    const ui = await hostScreen('default')
    expect(m.systemNotificationAccess()).toBe('default')
    hostApi.requestHostNotifications.mockResolvedValue('granted')
    expect(await m.requestSystemNotificationAccess()).toBe('granted')
    expect(ui.notifications).toBe('granted')
    expect(m.systemNotificationAccess()).toBe('granted')
  })

  it('has the server post it once granted, and nothing before', async () => {
    const m = await load()
    m.installSystemNotifications(vi.fn())
    const ui = await hostScreen('denied')
    await m.showSystemNotification(notice)
    expect(hostApi.notifyOnHost).not.toHaveBeenCalled()
    ui.notifications = 'granted'
    await m.showSystemNotification(notice)
    expect(hostApi.notifyOnHost).toHaveBeenCalledWith(notice)
    expect(FakeNotification.made).toHaveLength(0)
  })

  it('treats a notification the host could not post as not shown', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const m = await load()
    m.installSystemNotifications(vi.fn())
    await hostScreen('granted')
    hostApi.notifyOnHost.mockRejectedValueOnce(new Error('no notification center'))
    await expect(m.showSystemNotification(notice)).resolves.toBeUndefined()
    expect(warn).toHaveBeenCalled()
    warn.mockRestore()
  })

  it('reports a host that cannot post notifications as unsupported', async () => {
    const m = await load()
    await hostScreen('unsupported')
    expect(m.systemNotificationAccess()).toBe('unsupported')
  })

  it('opens the path a click on the host sends this window, from this origin only', async () => {
    const open = vi.fn()
    const m = await load()
    m.installSystemNotifications(open)
    const data = { type: m.NOTIFICATION_OPEN_MESSAGE, path: '/chat/c/conv-3' }
    window.dispatchEvent(new MessageEvent('message', { data, origin: 'https://evil.example' }))
    expect(open).not.toHaveBeenCalled()
    window.dispatchEvent(new MessageEvent('message', { data, origin: window.location.origin }))
    expect(open).toHaveBeenCalledWith('/chat/c/conv-3')
  })
})
