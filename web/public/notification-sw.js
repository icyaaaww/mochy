// Imported by the generated service worker (vite.config.ts, workbox.importScripts).
// A notification click brings an open app window forward and tells it which path
// to open (src/shared/services/systemNotification.ts); a reload would lose the
// chat state. With no window open, it opens one at that path.
self.addEventListener('notificationclick', (event) => {
  event.notification.close()
  const path = (event.notification.data && event.notification.data.path) || '/chat'
  event.waitUntil(
    self.clients.matchAll({ type: 'window' }).then((windows) => {
      const target = windows.find((w) => w.visibilityState === 'visible') || windows[0]
      if (!target) return self.clients.openWindow(path)
      return target.focus().then((focused) => {
        ;(focused || target).postMessage({ type: 'mochy:notification-open', path })
      })
    })
  )
})
