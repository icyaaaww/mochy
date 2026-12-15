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

// Server uploads and the wait for storage to acknowledge the last byte.
export const UPLOAD_IDLE_MS = 120_000
const DIRECT_START_MS = 12_000
const DIRECT_STALL_MS = 25_000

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
        '/api/files/presign-upload',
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
  options: UploadOptions & { staged?: boolean } = {}
): Promise<void> => {
  // Folder grants PUT through the server. Only staged attachments have a
  // separate storage route we can abandon without committing a second copy.
  let sent = 0
  const uploadIdleMs = ({ loaded, total }: AxiosProgressEvent) => {
    if (loaded <= sent) return undefined
    sent = loaded
    return loaded >= (total || file.size) ? UPLOAD_IDLE_MS : DIRECT_STALL_MS
  }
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
    options.staged && file.size > 0
      ? { timeoutMs: DIRECT_START_MS, uploadIdleMs }
      : { timeoutMs: UPLOAD_IDLE_MS },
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
      const response = await chatApiClient.post<UploadToS3Response>('/api/files/upload', formData, {
        signal,
        headers: { 'Content-Type': 'multipart/form-data' },
        onUploadProgress: reportProgress(options.onProgress),
      })
      return response.data
    },
    { retryCount: 0, timeoutMs: UPLOAD_IDLE_MS },
    options.signal
  )
}
