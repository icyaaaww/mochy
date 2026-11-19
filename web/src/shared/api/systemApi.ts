import { chatApiClient } from '@/shared/api/base'

export const fetchBackendVersion = async (): Promise<string> => {
  try {
    const response = await chatApiClient.get<{ version: string }>('/api/health', {
      timeout: 3000,
    })
    const version = response.data?.version
    if (!version || version === 'dev') return 'dev'
    return version.slice(0, 7)
  } catch {
    return '--'
  }
}
