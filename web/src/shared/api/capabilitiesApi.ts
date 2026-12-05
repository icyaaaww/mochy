import { chatApiClient } from '@/shared/api/base'

export interface DeploymentCapabilities {
  form: string
  identity: string
  sandboxes: string[]
  webSearch: boolean
  blobPublicUrl: boolean
  cloudSpace: boolean
  /** The memory service runs: its sections are served. */
  memory: boolean
}

interface RawCapabilitiesResponse {
  form?: unknown
  identity?: unknown
  sandboxes?: unknown
  web_search?: unknown
  blob_public_url?: unknown
  cloud_space?: unknown
  memory?: unknown
}

export const fetchCapabilities = async (signal?: AbortSignal): Promise<DeploymentCapabilities> => {
  // /api/capabilities is unauthenticated public metadata; omit credentials so
  // cross-origin setups work cleanly with Access-Control-Allow-Origin: *.
  const response = await chatApiClient.get<RawCapabilitiesResponse>('/api/capabilities', {
    signal,
    withCredentials: false,
  })
  const data = response.data ?? {}
  return {
    form: typeof data.form === 'string' ? data.form : '',
    identity: typeof data.identity === 'string' ? data.identity : '',
    sandboxes: Array.isArray(data.sandboxes)
      ? data.sandboxes.filter((item): item is string => typeof item === 'string')
      : [],
    webSearch: data.web_search === true,
    blobPublicUrl: data.blob_public_url === true,
    // Older servers that pre-date the cloud_space flag always exposed cloud space.
    cloudSpace: typeof data.cloud_space === 'boolean' ? data.cloud_space : true,
    memory: data.memory === true,
  }
}
