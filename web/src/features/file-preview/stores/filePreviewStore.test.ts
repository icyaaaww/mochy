import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  useFilePreviewStore,
  MAX_BINARY_PREVIEW_BYTES,
  MAX_TEXT_BYTES,
  TEXT_CHUNK_BYTES,
} from './filePreviewStore'
import type { PreviewFile } from '../types'
import {
  fetchCloudDownloadTarget,
  fetchPreviewBlob,
  fetchPreviewRange,
  invalidateCloudPreviewUrl,
  loadPdfPreview,
} from '../api/filePreviewApi'
import { hostUi } from '@/shared/services/hostUi'
import { ApiClientError } from '@/shared/api/errors'

const hostApi = vi.hoisted(() => ({ saveOnHost: vi.fn(), openOnHost: vi.fn(), getHostUi: vi.fn() }))
vi.mock('@/shared/api/hostUiApi', () => hostApi)

vi.mock('../api/filePreviewApi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/filePreviewApi')>()
  return {
    ...actual,
    fetchPreviewRange: vi.fn(),
    fetchPreviewBlob: vi.fn(),
    fetchCloudDownloadTarget: vi.fn(),
    invalidateCloudPreviewUrl: vi.fn(),
    loadPdfPreview: vi.fn(),
  }
})

const textFile = (size: number): PreviewFile => ({
  source: 'cloud-space',
  id: 'file-1',
  name: 'notes.txt',
  path: 'notes.txt',
  size,
  contentType: 'text/plain',
  previewKind: 'text',
  previewable: true,
})

describe('file preview store', () => {
  beforeEach(() => {
    vi.mocked(fetchPreviewRange).mockReset()
    vi.mocked(fetchPreviewBlob).mockReset()
    vi.mocked(fetchCloudDownloadTarget).mockReset()
    vi.mocked(invalidateCloudPreviewUrl).mockReset()
    vi.mocked(loadPdfPreview).mockReset()
    Object.defineProperty(URL, 'createObjectURL', {
      configurable: true,
      value: vi.fn(() => 'blob:test'),
    })
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: vi.fn() })
  })

  it('opens an empty text file without sending an invalid Range request', async () => {
    const store = useFilePreviewStore()
    await store.open(textFile(0))

    expect(invalidateCloudPreviewUrl).toHaveBeenCalledWith('file-1')
    expect(fetchPreviewRange).not.toHaveBeenCalled()
    expect(store.text).toBe('')
    expect(store.encoding).toBe('utf-8')
    expect(store.errorMessage).toBe('')
  })

  it('loads text in 256 KiB ranges and stops at the 2 MiB preview limit', async () => {
    vi.mocked(fetchPreviewRange).mockImplementation(async (_file, start, end) => ({
      bytes: new Uint8Array(end - start + 1).fill(97),
      contentType: 'text/plain',
      start,
      end,
      total: MAX_TEXT_BYTES + TEXT_CHUNK_BYTES,
    }))
    const store = useFilePreviewStore()
    await store.open(textFile(MAX_TEXT_BYTES + TEXT_CHUNK_BYTES))
    expect(fetchPreviewRange).toHaveBeenCalledWith(
      expect.anything(),
      0,
      TEXT_CHUNK_BYTES - 1,
      expect.any(AbortSignal)
    )

    while (store.hasMore) await store.loadMore()

    expect(store.loadedBytes).toBe(MAX_TEXT_BYTES)
    expect(store.isTruncated).toBe(true)
    expect(fetchPreviewRange).toHaveBeenCalledTimes(MAX_TEXT_BYTES / TEXT_CHUNK_BYTES)
  })

  it('names text in an encoding it cannot decode, keeping nothing of it', async () => {
    vi.mocked(fetchPreviewRange).mockResolvedValue({
      bytes: new Uint8Array([0xff]),
      contentType: 'text/plain',
      start: 0,
      end: 0,
      total: 1,
    })
    const store = useFilePreviewStore()
    await store.open(textFile(1))

    expect(store.errorCode).toBe('unsupported_text_encoding')
    expect(store.errorMessage).toBe('This text encoding is not supported.')
    expect(store.text).toBe('')
    expect(store.loadedBytes).toBe(0)
  })

  it('releases an image Blob URL when switching files or closing', async () => {
    vi.mocked(fetchPreviewBlob).mockResolvedValue(new Blob(['image'], { type: 'image/png' }))
    const store = useFilePreviewStore()
    await store.open({
      ...textFile(5),
      name: 'image.png',
      contentType: 'image/png',
      previewKind: 'image',
    })
    expect(store.blobUrl).toBe('blob:test')

    await store.open(textFile(0))
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:test')
    store.close()
    expect(store.currentFile).toBeNull()
  })

  it('uses the stream URL when loadPdfPreview returns a Range-capable stream', async () => {
    vi.mocked(loadPdfPreview).mockResolvedValue({
      kind: 'stream',
      total: 1024,
      url: '/protected.pdf',
    })
    const store = useFilePreviewStore()
    await store.open({
      ...textFile(1024),
      name: 'report.pdf',
      contentType: 'application/pdf',
      previewKind: 'pdf',
    })

    expect(loadPdfPreview).toHaveBeenCalledWith(
      expect.objectContaining({ previewKind: 'pdf' }),
      MAX_BINARY_PREVIEW_BYTES,
      expect.any(AbortSignal)
    )
    expect(store.contentUrl).toBe('/protected.pdf')
    expect(store.blobUrl).toBe('')
    store.close()
    expect(store.contentUrl).toBe('')
  })

  it('creates and revokes a blob URL when loadPdfPreview returns a direct Blob', async () => {
    vi.mocked(loadPdfPreview).mockResolvedValue({
      kind: 'blob',
      blob: new Blob(['%PDF-1.7'], { type: 'application/pdf' }),
    })
    const store = useFilePreviewStore()
    await store.open({
      ...textFile(1024),
      name: 'report.pdf',
      contentType: 'application/pdf',
      previewKind: 'pdf',
    })

    expect(store.blobUrl).toBe('blob:test')
    expect(store.contentUrl).toBe('blob:test')
    expect(store.loadedBytes).toBe(8)
    expect(store.totalBytes).toBe(8)

    store.close()
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:test')
    expect(store.blobUrl).toBe('')
    expect(store.contentUrl).toBe('')
  })

  it('refuses a container binary over the preview limit without fetching it', async () => {
    const store = useFilePreviewStore()
    await store.open({
      ...textFile(MAX_BINARY_PREVIEW_BYTES + 1),
      source: 'container',
      containerId: 'c-1',
      name: 'big.png',
      contentType: 'image/png',
      previewKind: 'image',
    })

    expect(fetchPreviewBlob).not.toHaveBeenCalled()
    expect(store.errorCode).toBe('preview_too_large')
    expect(store.errorMessage).toBe('This file is too large to preview.')
  })

  it('does not expose a PDF URL when PDF preview loading fails', async () => {
    vi.mocked(loadPdfPreview).mockRejectedValue(
      new ApiClientError({
        kind: 'forbidden',
        status: 403,
        code: 'forbidden',
        message: 'access denied',
      })
    )
    const store = useFilePreviewStore()
    await store.open({
      ...textFile(1024),
      name: 'private.pdf',
      contentType: 'application/pdf',
      previewKind: 'pdf',
    })

    expect(store.contentUrl).toBe('')
    expect(store.errorCode).toBe('forbidden')
    expect(store.errorMessage).toBe('access denied')
  })

  it("has the server keep a downloaded file in its host's downloads folder", async () => {
    const blob = new Blob(['data'], { type: 'text/plain' })
    vi.mocked(fetchPreviewBlob).mockResolvedValue(blob)
    hostApi.saveOnHost.mockReset().mockResolvedValue(undefined)
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    const store = useFilePreviewStore()
    store.currentFile = { ...textFile(4), source: 'container', containerId: 'c-1' }
    hostUi.available = true
    try {
      await store.download()
      expect(hostApi.saveOnHost).toHaveBeenCalledWith('notes.txt', blob)
      expect(click).not.toHaveBeenCalled()
      hostApi.saveOnHost.mockRejectedValueOnce(new Error('disk full'))
      await expect(store.download()).rejects.toThrow('disk full')
    } finally {
      hostUi.available = false
    }
    await store.download()
    expect(click).toHaveBeenCalledOnce()
    expect(hostApi.saveOnHost).toHaveBeenCalledTimes(2)
    click.mockRestore()
  })

  it('downloads a cloud file directly when signed URL is direct and falls back to content stream on proxy', async () => {
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    const store = useFilePreviewStore()
    store.currentFile = { ...textFile(100_000_000), id: 'file/1' }
    try {
      vi.mocked(fetchCloudDownloadTarget).mockResolvedValueOnce({
        url: 'https://storage.example.test/bucket/file-1?sig=1',
        mode: 'direct',
        expiresIn: 300,
      })
      await store.download()
      expect(fetchPreviewBlob).not.toHaveBeenCalled()
      expect(fetchCloudDownloadTarget).toHaveBeenCalledTimes(1)
      expect(click).toHaveBeenCalledTimes(1)
      const directLink = click.mock.instances[0] as unknown as HTMLAnchorElement
      expect(directLink.href).toBe('https://storage.example.test/bucket/file-1?sig=1')
      expect(directLink.download).toBe('notes.txt')

      vi.mocked(fetchCloudDownloadTarget).mockResolvedValueOnce({
        url: 'http://localhost/api/blob/file-1?sig=1',
        mode: 'proxy',
        expiresIn: 300,
      })
      await store.download()
      expect(click).toHaveBeenCalledTimes(2)
      const fallbackLink = click.mock.instances[1] as unknown as HTMLAnchorElement
      expect(fallbackLink.href).toContain('/api/cloud-space/files/file%2F1/content?download=1')
    } finally {
      click.mockRestore()
    }
  })

  it("hands a cloud-space file's signed URL to the host's browser", async () => {
    vi.mocked(fetchCloudDownloadTarget).mockResolvedValue({
      url: 'http://127.0.0.1:2000/blob/f?sig=1',
      mode: 'proxy',
      expiresIn: 60,
    })
    hostApi.openOnHost.mockReset().mockResolvedValue(undefined)
    hostApi.saveOnHost.mockReset()
    const store = useFilePreviewStore()
    store.currentFile = textFile(4)
    hostUi.available = true
    try {
      await store.download()
    } finally {
      hostUi.available = false
    }
    expect(hostApi.openOnHost).toHaveBeenCalledWith('http://127.0.0.1:2000/blob/f?sig=1')
    expect(fetchPreviewBlob).not.toHaveBeenCalled()
    expect(hostApi.saveOnHost).not.toHaveBeenCalled()
  })
})
