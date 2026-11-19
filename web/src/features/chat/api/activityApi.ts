import type { TreeActivity } from '@/shared/types'
import {
  chatApiClient,
  getRuntimeApiUrl,
  isAuthEnabled,
  notifyUnauthorized,
} from '@/shared/api/base'
import { streamSse } from '@/shared/api/sse'

export type ActivitySnapshot = Record<string, TreeActivity>
export interface ActivityUpdate {
  activities: ActivitySnapshot
  snapshot?: boolean
}
export async function fetchActivity(): Promise<ActivitySnapshot> {
  return (await chatApiClient.get<{ activities: ActivitySnapshot }>('/api/v1/sessions/activity'))
    .data.activities
}
export async function markRunsRead(tree: string, runIds: string[]) {
  await chatApiClient.post(`/api/v1/sessions/${encodeURIComponent(tree)}/read`, { run_ids: runIds })
}
export async function setConversationRead(id: string, read: boolean): Promise<ActivitySnapshot> {
  return (
    await chatApiClient.put<{ activities: ActivitySnapshot }>(
      `/api/v1/sessions/${encodeURIComponent(id)}/read`,
      { read }
    )
  ).data.activities
}
/** `alive` runs on every byte received, keepalive comments included. */
export async function streamActivity(
  signal: AbortSignal,
  apply: (update: ActivityUpdate) => void,
  alive?: () => void
) {
  await streamSse(
    getRuntimeApiUrl('/api/v1/sessions/activity/events'),
    {
      method: 'GET',
      ...(isAuthEnabled && { credentials: 'include' }),
    },
    {
      signal,
      retryCount: 0,
      timeoutMs: 0,
      onUnauthorized: notifyUnauthorized,
      onChunk: alive,
      onMessage: (message) => {
        if (message.event === 'activity') apply(JSON.parse(message.data))
      },
    }
  )
}
