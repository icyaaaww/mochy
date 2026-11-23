import type { ContainerDetail, ContainerFileListResponse } from '../types'
import { chatApiClient } from '@/shared/api/base'
import { requestWithPolicy } from '@/shared/api/request'

export const fetchContainers = async (): Promise<ContainerDetail[]> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<ContainerDetail[]>('/api/environments', { signal })
      return response.data
    },
    { retryCount: 1, timeoutMs: 10000 }
  )
}

export const fetchContainerFiles = async (
  containerId: string,
  path = '/',
  limit = 100,
  cursor?: string
): Promise<ContainerFileListResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const params: Record<string, string | number> = { path, limit }
      if (cursor) params.cursor = cursor
      const response = await chatApiClient.get<ContainerFileListResponse>(
        `/api/environments/${encodeURIComponent(containerId)}/files`,
        { signal, params }
      )
      return response.data
    },
    { retryCount: 1, timeoutMs: 30000 }
  )
}

export const fetchContainerDetail = async (id: string): Promise<ContainerDetail> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<ContainerDetail>(
        `/api/environments/${encodeURIComponent(id)}`,
        { signal }
      )
      return response.data
    },
    { retryCount: 1, timeoutMs: 10000 }
  )
}
