// What the server's own host can do for this page (GET /api/host-ui):
// open links in its default browser, keep downloads, post notifications.
// A page shown in a window of the server's own host has it; a page in a
// browser on another device does not, and does these things itself. Until
// loaded, or if the read fails, it is unavailable and the page behaves as
// in a browser.
import { reactive } from 'vue'
import { getHostUi, type HostNotificationAccess } from '@/shared/api/hostUiApi'

export const hostUi = reactive<{ available: boolean; notifications: HostNotificationAccess }>({
  available: false,
  notifications: 'default',
})

export async function loadHostUi(): Promise<void> {
  try {
    const state = await getHostUi()
    hostUi.available = state.available
    hostUi.notifications = state.notifications ?? 'default'
  } catch (e) {
    console.warn('host-ui: unavailable', e)
  }
}
