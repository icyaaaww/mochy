import type { AxiosResponse } from 'axios'
import { chatApiClient } from '@/shared/api/base'
import { getRuntimeApiOrigin } from '@/shared/api/base'
import { requestWithPolicy } from '@/shared/api/request'
import type { PreviewChunk, PreviewFile } from '../types'

const contentPath = (file: PreviewFile): string => {
  if (file.source === 'cloud-space') {
    return `/api/cloud-space/files/${encodeURIComponent(file.id)}/content`
  }
  if (file.source === 'attachment') {
    if (!file.branchId) throw new Error('Attachment preview requires a branch id')
    return `/api/branches/${encodeURIComponent(file.branchId)}/attachments/content`
  }
  if (!file.containerId) throw new Error('Container preview requires a container id')
  return `/api/environments/${encodeURIComponent(file.containerId)}/files/content`
}

const contentParams = (file: PreviewFile, download = false): Record<string, string | number> => {
  const params: Record<string, string | number> = {}
  if (file.source === 'container') params.path = file.path
  if (file.source === 'attachment' && file.ref) params.ref = file.ref
  if (download) params.download = 1
  return params
}

// A cloud-space file's signed download URL, absolute: it needs no session,
// so another program can fetch it.
export const fetchCloudDownloadUrl = async (file: PreviewFile): Promise<string> => {
  const { data } = await chatApiClient.get<{ url: string; expires_in?: number }>(
    `/api/cloud-space/files/${encodeURIComponent(file.id)}/download-url`
  )
  if (!data.url || (data.expires_in !== undefined && data.expires_in <= 0)) return ''
  return new URL(data.url, window.location.href).href
}

export const buildPreviewContentUrl = (file: PreviewFile): string => {
  const base = getRuntimeApiOrigin().replace(/\/$/, '')
  const path = `${base}${contentPath(file)}`
  const params = new URLSearchParams()
  if (file.source === 'container') params.set('path', file.path)
  if (file.source === 'attachment') {
    if (file.ref) params.set('ref', file.ref)
    if (file.previewKind === 'pdf') params.set('inline', '1')
  }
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
      const response: AxiosResponse<ArrayBuffer> = await chatApiClient.get<ArrayBuffer>(
        contentPath(file),
        {
          signal: requestSignal,
          params: contentParams(file),
          responseType: 'arraybuffer',
          headers: { Range: `bytes=${start}-${end}` },
        }
      )
      const rawBytes = new Uint8Array(response.data)
      const contentType = String(response.headers['content-type'] ?? file.contentType)
      const hasContentRange = /^bytes\s+\d+-\d+\/\d+$/i.test(
        String(response.headers['content-range'] ?? '')
      )
      if (response.status !== 206 && !hasContentRange) {
        const total = rawBytes.byteLength
        const sliceStart = Math.min(start, total)
        const sliceEnd = Math.min(end + 1, total)
        const sliced = rawBytes.slice(sliceStart, sliceEnd)
        return {
          bytes: sliced,
          contentType,
          start: sliceStart,
          end: sliced.byteLength === 0 ? sliceStart - 1 : sliceStart + sliced.byteLength - 1,
          total,
        }
      }
      const range = parseContentRange(response, start)
      return {
        bytes: rawBytes,
        contentType,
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
      const response: AxiosResponse<ArrayBuffer> = await chatApiClient.get<ArrayBuffer>(
        contentPath(file),
        {
          signal: requestSignal,
          params: contentParams(file, download),
          responseType: 'arraybuffer',
        }
      )
      const contentType = String(response.headers['content-type'] ?? file.contentType)
      return new Blob([response.data], { type: contentType })
    },
    { retryCount: 1, timeoutMs: 120000 },
    signal
  )
}
