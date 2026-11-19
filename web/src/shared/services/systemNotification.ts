// System notifications for this device. Shown through the service worker where
// there is one (Chrome on Android and iOS home-screen apps only accept that),
// otherwise from the page. A click brings the app forward and opens the
// notification's path in place, without a reload.

export interface SystemNotice {
  title: string
  body: string
  // A newer notice with the same tag replaces the older one, across tabs too.
  tag: string
  // The in-app path a click opens.
  path: string
}

// The message public/notification-sw.js posts to the window it brought forward.
export const NOTIFICATION_OPEN_MESSAGE = 'mochy:notification-open'

let open: ((path: string) => void) | undefined

// Safari on iPhone has no Notification outside a home-screen app.
const systemNotificationSupported = () => typeof Notification !== 'undefined'

export type SystemNotificationAccess = NotificationPermission | 'unsupported'

export const systemNotificationAccess = (): SystemNotificationAccess =>
  systemNotificationSupported() ? Notification.permission : 'unsupported'

// Must run inside the user's click: browsers ignore a request made later.
export async function requestSystemNotificationAccess(): Promise<SystemNotificationAccess> {
  if (!systemNotificationSupported()) return 'unsupported'
  if (Notification.permission !== 'default') return Notification.permission
  return Notification.requestPermission()
}

// Only the app page installs this; until then nothing is shown, so a page that
// cannot open a conversation (a replay frame) never notifies.
export function installSystemNotifications(openPath: (path: string) => void) {
  open = openPath
  navigator.serviceWorker?.addEventListener('message', (event: MessageEvent) => {
    const data = event.data as { type?: unknown; path?: unknown } | null
    if (data?.type === NOTIFICATION_OPEN_MESSAGE && typeof data.path === 'string') open?.(data.path)
  })
}

export async function showSystemNotification(notice: SystemNotice): Promise<void> {
  if (!open || systemNotificationAccess() !== 'granted') return
  const options: NotificationOptions = {
    body: notice.body,
    tag: notice.tag,
    icon: '/icon-192.png',
    data: { path: notice.path },
  }
  const registration = await navigator.serviceWorker?.getRegistration()
  if (registration?.active) {
    await registration.showNotification(notice.title, options)
    return
  }
  const shown = new Notification(notice.title, options)
  shown.onclick = () => {
    window.focus()
    shown.close()
    open?.(notice.path)
  }
}
