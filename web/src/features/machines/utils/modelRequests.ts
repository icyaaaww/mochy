import type { UserMachine } from '../types'

// Whether a computer can send a provider's model requests right now. Its
// client's capability is only known while it is online.
export type ModelRequestState = 'ready' | 'offline' | 'upgrade'

export const modelRequestState = (m: UserMachine): ModelRequestState => {
  if (!m.online) return 'offline'
  return m.supports_model_requests ? 'ready' : 'upgrade'
}

export const modelRequestStateLabel: Record<ModelRequestState, string> = {
  ready: '在线',
  offline: '离线',
  upgrade: '需升级客户端',
}
