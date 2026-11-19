import { beforeEach, describe, expect, it, vi } from 'vitest'
import { chatApiClient } from '@/shared/api/base'
import type { PreviewFile } from '../types'
import { buildPreviewContentUrl, fetchPreviewRange, PreviewApiError } from './filePreviewApi'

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

  it('keeps Cloud and container identifiers in their own URL contracts', async () => {
    const get = vi.spyOn(chatApiClient, 'get').mockResolvedValue({
      data: new TextEncoder().encode('hello').buffer,
      headers: { 'content-range': 'bytes 0-4/12', 'content-type': 'text/plain' },
    })

    const result = await fetchPreviewRange(cloudFile, 0, 4)
    expect(result).toMatchObject({ start: 0, end: 4, total: 12 })
    expect(get).toHaveBeenCalledWith(
      '/api/v1/cloud-space/files/opaque%2Fid/content',
      expect.objectContaining({ params: {}, headers: { Range: 'bytes=0-4' } })
    )

    await fetchPreviewRange(containerFile, 5, 9)
    expect(get).toHaveBeenLastCalledWith(
      '/api/v1/containers/container%2Fid/files/content',
      expect.objectContaining({
        params: { path: '/tmp/a b.txt' },
        headers: { Range: 'bytes=5-9' },
      })
    )
    expect(buildPreviewContentUrl(containerFile)).toContain(
      '/api/v1/containers/container%2Fid/files/content?path=%2Ftmp%2Fa+b.txt'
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
    vi.spyOn(chatApiClient, 'get').mockRejectedValue({ response: { status, data } })

    await expect(fetchPreviewRange(cloudFile, 0, 10)).rejects.toMatchObject({
      cause: expect.any(PreviewApiError),
    })
    await expect(fetchPreviewRange(cloudFile, 0, 10)).rejects.toMatchObject({
      cause: expect.objectContaining({ code, detail: `detail ${code}` }),
    })
  })
})
