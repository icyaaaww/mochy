import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  useFilePreviewStore,
  MAX_BINARY_PREVIEW_BYTES,
  MAX_TEXT_BYTES,
  TEXT_CHUNK_BYTES,
} from './filePreviewStore'
import type { PreviewFile } from '../types'
import { fetchCloudDownloadUrl, fetchPreviewBlob, fetchPreviewRange } from '../api/filePreviewApi'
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
    fetchCloudDownloadUrl: vi.fn(),
    buildPreviewContentUrl: vi.fn(() => '/protected.pdf'),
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
    Object.defineProperty(URL, 'createObjectURL', {
      configurable: true,
      value: vi.fn(() => 'blob:test'),
    })
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: vi.fn() })
  })

  it('opens an empty text file without sending an invalid Range request', async () => {
    const store = useFilePreviewStore()
    await store.open(textFile(0))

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

  it('uses the protected Range-capable URL for PDF instead of fetching the whole file', async () => {
    vi.mocked(fetchPreviewRange).mockResolvedValue({
      bytes: new Uint8Array([0x25]),
      contentType: 'application/pdf',
      start: 0,
      end: 0,
      total: 1024,
    })
    const store = useFilePreviewStore()
    await store.open({
      ...textFile(1024),
      name: 'report.pdf',
      contentType: 'application/pdf',
      previewKind: 'pdf',
    })

    expect(fetchPreviewBlob).not.toHaveBeenCalled()
    expect(fetchPreviewRange).toHaveBeenCalledWith(
      expect.objectContaining({ previewKind: 'pdf' }),
      0,
      0,
      expect.any(AbortSignal)
    )
    expect(store.contentUrl).toBe('/protected.pdf')
    store.close()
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

  it('does not expose a PDF URL when the protected preflight fails', async () => {
    vi.mocked(fetchPreviewRange).mockRejectedValue(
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
  it('streams a cloud download in the browser without signing or building a Blob', async () => {
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    const store = useFilePreviewStore()
    store.currentFile = { ...textFile(100_000_000), id: 'file/1' }
    try {
      await store.download()
      expect(fetchPreviewBlob).not.toHaveBeenCalled()
      expect(fetchCloudDownloadUrl).not.toHaveBeenCalled()
      expect(click).toHaveBeenCalledOnce()
      const link = click.mock.instances[0] as unknown as HTMLAnchorElement
      expect(link.href).toContain('/api/cloud-space/files/file%2F1/content?download=1')
      expect(link.download).toBe('notes.txt')
    } finally {
      click.mockRestore()
    }
  })
  it("hands a cloud-space file's signed URL to the host's browser", async () => {
    vi.mocked(fetchCloudDownloadUrl).mockResolvedValue('http://127.0.0.1:2000/blob/f?sig=1')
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
