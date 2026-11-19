import type {
  CloudFile,
  CloudFileListResponse,
  DownloadUrlResponse,
  UploadPlanFile,
  UploadPlanResponse,
} from '../types'
import { chatApiClient } from '@/shared/api/base'
import { requestWithPolicy } from '@/shared/api/request'

export const fetchCloudFiles = async (
  query?: string,
  limit?: number,
  offset?: number,
  path?: string
): Promise<CloudFileListResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const params: Record<string, string | number> = {}
      if (query) params.q = query
      if (limit !== undefined) params.limit = limit
      if (offset !== undefined) params.offset = offset
      if (path) params.path = path
      const response = await chatApiClient.get<CloudFileListResponse>('/api/v1/cloud-space/files', {
        signal,
        params,
      })
      return response.data
    },
    { retryCount: 1, timeoutMs: 10000 }
  )
}

export const uploadCloudFile = async (file: File, path?: string): Promise<CloudFile> => {
  const formData = new FormData()
  formData.append('file', file)
  if (path) formData.append('path', path)
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.post<CloudFile>('/api/v1/cloud-space/files', formData, {
        signal,
        headers: { 'Content-Type': 'multipart/form-data' },
      })
      return response.data
    },
    { retryCount: 0, timeoutMs: 120000 }
  )
}

export const deleteCloudFile = async (id: string): Promise<void> => {
  return requestWithPolicy(
    async (signal) => {
      await chatApiClient.delete(`/api/v1/cloud-space/files/${id}`, { signal })
    },
    { retryCount: 0, timeoutMs: 10000 }
  )
}

export const getCloudFileDownloadUrl = async (id: string): Promise<DownloadUrlResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<DownloadUrlResponse>(
        `/api/v1/cloud-space/files/${id}/download-url`,
        { signal }
      )
      return response.data
    },
    { retryCount: 1, timeoutMs: 10000 }
  )
}

export const createCloudFolder = async (path: string): Promise<CloudFile> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.post<CloudFile>(
        '/api/v1/cloud-space/folders',
        { path },
        { signal }
      )
      return response.data
    },
    { retryCount: 0, timeoutMs: 10000 }
  )
}

export const deleteCloudFolder = async (id: string): Promise<void> => {
  return requestWithPolicy(
    async (signal) => {
      await chatApiClient.delete(`/api/v1/cloud-space/folders/${id}`, { signal })
    },
    { retryCount: 0, timeoutMs: 30000 }
  )
}

/** Max files per upload-plan request (mirrors the backend limit). */
export const UPLOAD_PLAN_BATCH = 1000

export const requestUploadPlan = async (
  path: string,
  files: UploadPlanFile[]
): Promise<UploadPlanResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.post<UploadPlanResponse>(
        '/api/v1/cloud-space/upload-plan',
        { path, files },
        { signal }
      )
      return response.data
    },
    { retryCount: 1, timeoutMs: 30000 }
  )
}
