import axios, { type AxiosProgressEvent } from 'axios'
import { chatApiClient } from './base'
import { requestWithPolicy } from './request'
import { transportAdapter } from './transport'

export interface UploadOptions {
  onProgress?: (percent: number | null) => void
  signal?: AbortSignal
}

const reportProgress = (onProgress: UploadOptions['onProgress']) =>
  onProgress
    ? ({ loaded, total }: AxiosProgressEvent) =>
        onProgress(total ? Math.min(100, Math.floor((loaded / total) * 100)) : null)
    : undefined

interface PresignedUrlResponse {
  upload_url: string
  s3_key: string
  expires_in: number
}

interface UploadToS3Response {
  s3_key: string
  meta: { name: string; size: number; content_type: string }
}

export const requestPresignedUrl = async (
  filename: string,
  contentType: string,
  path?: string,
  signal?: AbortSignal
): Promise<PresignedUrlResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const body: Record<string, string> = { filename, content_type: contentType }
      if (path) body.path = path
      const response = await chatApiClient.post<PresignedUrlResponse>(
        '/api/v1/files/presign-upload',
        body,
        { signal }
      )
      return response.data
    },
    { retryCount: 0, timeoutMs: 10000 },
    signal
  )
}

export const uploadToPresignedUrl = async (
  uploadUrl: string,
  file: File | Blob,
  contentType: string,
  options: UploadOptions = {}
): Promise<void> => {
  await requestWithPolicy(
    async (signal) => {
      // Use the bare client: signed object-storage URLs must not receive API credentials.
      await axios.put(uploadUrl, file, {
        adapter: transportAdapter,
        headers: { 'Content-Type': contentType },
        signal,
        onUploadProgress: reportProgress(options.onProgress),
      })
    },
    { retryCount: 0, timeoutMs: 120000 },
    options.signal
  )
}

export const uploadViaBackendProxy = async (
  file: File,
  path?: string,
  filename?: string,
  options: UploadOptions = {}
): Promise<UploadToS3Response> => {
  const formData = new FormData()
  formData.append('file', file, filename || file.name)
  if (path) formData.append('path', path)
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.post<UploadToS3Response>(
        '/api/v1/files/upload-to-s3',
        formData,
        {
          signal,
          headers: { 'Content-Type': 'multipart/form-data' },
          onUploadProgress: reportProgress(options.onProgress),
        }
      )
      return response.data
    },
    { retryCount: 0, timeoutMs: 120000 },
    options.signal
  )
}
