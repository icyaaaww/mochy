import type { AxiosResponse } from 'axios'
import { chatApiClient } from '@/shared/api/base'
import { getChatApiBase } from '@/shared/api/base'
import { requestWithPolicy } from '@/shared/api/request'
import type { PreviewChunk, PreviewFile } from '../types'

export class PreviewApiError extends Error {
  constructor(
    public readonly code: string,
    public readonly detail: string
  ) {
    super(code)
    this.name = 'PreviewApiError'
  }
}

const decodeErrorResponse = (error: unknown): never => {
  const response = (error as { response?: { data?: unknown } })?.response
  let data = response?.data
  const isBinary =
    data !== null && typeof data === 'object' && ('byteLength' in data || ArrayBuffer.isView(data))
  if (isBinary) {
    try {
      const bytes = ArrayBuffer.isView(data)
        ? new Uint8Array(data.buffer, data.byteOffset, data.byteLength)
        : new Uint8Array(data as ArrayBuffer)
      data = JSON.parse(new TextDecoder().decode(bytes)) as unknown
    } catch {
      throw error
    }
  }
  if (data && typeof data === 'object') {
    const body = data as { error?: unknown; message?: unknown }
    if (typeof body.error === 'string') {
      throw new PreviewApiError(
        body.error,
        typeof body.message === 'string' ? body.message : body.error
      )
    }
  }
  throw error
}

const contentPath = (file: PreviewFile): string => {
  if (file.source === 'cloud-space') {
    return `/api/cloud-space/files/${encodeURIComponent(file.id)}/content`
  }
  if (!file.containerId) throw new Error('Container preview requires a container id')
  return `/api/environments/${encodeURIComponent(file.containerId)}/files/content`
}

const contentParams = (file: PreviewFile, download = false): Record<string, string | number> => {
  const params: Record<string, string | number> = {}
  if (file.source === 'container') params.path = file.path
  if (download) params.download = 1
  return params
}

// A cloud-space file's signed download URL, absolute: it needs no session,
// so another program can fetch it.
export const fetchCloudDownloadUrl = async (file: PreviewFile): Promise<string> => {
  const response = await chatApiClient.get<{ url: string }>(
    `/api/cloud-space/files/${encodeURIComponent(file.id)}/download-url`
  )
  return new URL(response.data.url, window.location.href).href
}

export const buildPreviewContentUrl = (file: PreviewFile): string => {
  const base = getChatApiBase().replace(/\/$/, '')
  const path = `${base}${contentPath(file)}`
  const params = new URLSearchParams()
  if (file.source === 'container') params.set('path', file.path)
  const query = params.toString()
  return query ? `${path}?${query}` : path
}

const parseContentRange = (
  response: AxiosResponse<ArrayBuffer>,
  requestedStart: number
): Pick<PreviewChunk, 'start' | 'end' | 'total'> => {
  const header = String(response.headers['content-range'] ?? '')
  const match = /^bytes\s+(\d+)-(\d+)\/(\d+)$/i.exec(header)
  if (match) {
    return {
      start: Number(match[1]),
      end: Number(match[2]),
      total: Number(match[3]),
    }
  }

  const length = response.data.byteLength
  const total = Number(response.headers['content-length'] ?? length)
  return {
    start: requestedStart,
    end: length === 0 ? requestedStart - 1 : requestedStart + length - 1,
    total: Math.max(total, requestedStart + length),
  }
}

export const fetchPreviewRange = async (
  file: PreviewFile,
  start: number,
  end: number,
  signal?: AbortSignal
): Promise<PreviewChunk> => {
  return requestWithPolicy(
    async (requestSignal) => {
      const response: AxiosResponse<ArrayBuffer> = await chatApiClient
        .get<ArrayBuffer>(contentPath(file), {
          signal: requestSignal,
          params: contentParams(file),
          responseType: 'arraybuffer',
          headers: { Range: `bytes=${start}-${end}` },
        })
        .catch(decodeErrorResponse)
      const range = parseContentRange(response, start)
      return {
        bytes: new Uint8Array(response.data),
        contentType: String(response.headers['content-type'] ?? file.contentType),
        ...range,
      }
    },
    { retryCount: 1, timeoutMs: 30000 },
    signal
  )
}

export const fetchPreviewBlob = async (
  file: PreviewFile,
  download = false,
  signal?: AbortSignal
): Promise<Blob> => {
  return requestWithPolicy(
    async (requestSignal) => {
      const response: AxiosResponse<ArrayBuffer> = await chatApiClient
        .get<ArrayBuffer>(contentPath(file), {
          signal: requestSignal,
          params: contentParams(file, download),
          responseType: 'arraybuffer',
        })
        .catch(decodeErrorResponse)
      const contentType = String(response.headers['content-type'] ?? file.contentType)
      return new Blob([response.data], { type: contentType })
    },
    { retryCount: 1, timeoutMs: 120000 },
    signal
  )
}
