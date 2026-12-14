import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AxiosError, type AxiosResponse } from 'axios'
import { chatApiClient } from '@/shared/api/base'
import type { PreviewFile } from '../types'
import { buildPreviewContentUrl, fetchCloudDownloadUrl, fetchPreviewRange } from './filePreviewApi'

const cloudFile: PreviewFile = {
  source: 'cloud-space',
  id: 'opaque/id',
  name: 'notes.txt',
  path: 'notes.txt',
  size: 12,
  contentType: 'text/plain',
  previewKind: 'text',
  previewable: true,
}

const containerFile: PreviewFile = {
  ...cloudFile,
  source: 'container',
  id: '/tmp/a b.txt',
  containerId: 'container/id',
  path: '/tmp/a b.txt',
}

describe('filePreviewApi', () => {
  beforeEach(() => vi.restoreAllMocks())

  it("reads a cloud-space file's signed download URL as an absolute URL", async () => {
    const get = vi
      .spyOn(chatApiClient, 'get')
      .mockResolvedValue({ data: { url: '/blob/f?sig=1' } } as never)
    await expect(fetchCloudDownloadUrl(cloudFile)).resolves.toBe(
      new URL('/blob/f?sig=1', window.location.href).href
    )
    expect(get).toHaveBeenCalledWith('/api/cloud-space/files/opaque%2Fid/download-url')
  })

  it('keeps Cloud and container identifiers in their own URL contracts', async () => {
    const get = vi.spyOn(chatApiClient, 'get').mockResolvedValue({
      data: new TextEncoder().encode('hello').buffer,
      headers: { 'content-range': 'bytes 0-4/12', 'content-type': 'text/plain' },
    })

    const result = await fetchPreviewRange(cloudFile, 0, 4)
    expect(result).toMatchObject({ start: 0, end: 4, total: 12 })
    expect(get).toHaveBeenCalledWith(
      '/api/cloud-space/files/opaque%2Fid/content',
      expect.objectContaining({ params: {}, headers: { Range: 'bytes=0-4' } })
    )

    await fetchPreviewRange(containerFile, 5, 9)
    expect(get).toHaveBeenLastCalledWith(
      '/api/environments/container%2Fid/files/content',
      expect.objectContaining({
        params: { path: '/tmp/a b.txt' },
        headers: { Range: 'bytes=5-9' },
      })
    )
    expect(buildPreviewContentUrl(containerFile)).toContain(
      '/api/environments/container%2Fid/files/content?path=%2Ftmp%2Fa+b.txt'
    )
  })

  it.each([
    ['forbidden', 403],
    ['preview_too_large', 413],
    ['unsupported_file_node', 415],
  ])('decodes %s from an ArrayBuffer error body', async (code, status) => {
    const data = new TextEncoder().encode(
      JSON.stringify({ error: code, message: `detail ${code}` })
    ).buffer
    vi.spyOn(chatApiClient, 'get').mockRejectedValue(
      new AxiosError('Request failed', 'ERR_BAD_REQUEST', undefined, undefined, {
        status,
        data,
      } as AxiosResponse)
    )

    await expect(fetchPreviewRange(cloudFile, 0, 10)).rejects.toMatchObject({
      name: 'ApiClientError',
      status,
      code,
      message: `detail ${code}`,
    })
  })
})
