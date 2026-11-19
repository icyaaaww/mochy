import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useFilePreviewStore, MAX_TEXT_BYTES, TEXT_CHUNK_BYTES } from './filePreviewStore'
import type { PreviewFile } from '../types'
import { fetchPreviewBlob, fetchPreviewRange } from '../api/filePreviewApi'

vi.mock('../api/filePreviewApi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/filePreviewApi')>()
  return {
    ...actual,
    fetchPreviewRange: vi.fn(),
    fetchPreviewBlob: vi.fn(),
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

  it('does not expose a PDF URL when the protected preflight fails', async () => {
    vi.mocked(fetchPreviewRange).mockRejectedValue(new Error('forbidden'))
    const store = useFilePreviewStore()
    await store.open({
      ...textFile(1024),
      name: 'private.pdf',
      contentType: 'application/pdf',
      previewKind: 'pdf',
    })

    expect(store.contentUrl).toBe('')
    expect(store.errorCode).toBe('forbidden')
  })
})
