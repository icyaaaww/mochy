import { chatApiClient } from '@/shared/api/base'

// Whether the server's own host lets it post notifications; unsupported
// when it cannot post any.
export type HostNotificationAccess = 'default' | 'granted' | 'denied' | 'unsupported'

export interface HostUiState {
  available: boolean
  // Present only while available.
  notifications?: HostNotificationAccess
}

export interface HostNotice {
  title: string
  body: string
  tag: string
  // A page of this app, such as /chat/<id>.
  path: string
}

// What the server's own screen offers this caller; available is false on a
// server that pages reach from other devices.
export const getHostUi = async (): Promise<HostUiState> => {
  const response = await chatApiClient.get<HostUiState>('/api/host-ui')
  return { available: !!response.data?.available, notifications: response.data?.notifications }
}

// Opens an absolute http(s) URL in the host's default browser.
export const openOnHost = async (url: string): Promise<void> => {
  await chatApiClient.post('/api/host-ui/open', { url })
}

// Keeps blob in the host's downloads folder under a name like name.
export const saveOnHost = async (name: string, blob: Blob): Promise<void> => {
  await chatApiClient.post('/api/host-ui/downloads', blob, {
    params: { name },
    headers: { 'Content-Type': blob.type || 'application/octet-stream' },
  })
}

export const notifyOnHost = async (notice: HostNotice): Promise<void> => {
  await chatApiClient.post('/api/host-ui/notifications', notice)
}

// Asks the person at the host; answers their choice.
export const requestHostNotifications = async (): Promise<HostNotificationAccess> => {
  const response = await chatApiClient.post<{ notifications: HostNotificationAccess }>(
    '/api/host-ui/notifications/access'
  )
  return response.data?.notifications ?? 'default'
}
