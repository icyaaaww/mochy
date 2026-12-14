import { afterEach, describe, expect, it, vi } from 'vitest'
import { saveOnHost } from '@/shared/api/hostUiApi'
import { hostUi } from '@/shared/services/hostUi'
import {
  blobFromDataUrl,
  defaultImageFilename,
  extensionForImageMime,
  prefetchImageBlob,
  saveImage,
  saveImageFromBlob,
} from './saveImage'

vi.mock('@/shared/api/hostUiApi', () => ({ saveOnHost: vi.fn(), getHostUi: vi.fn() }))

const TINY_PNG_BASE64 =
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII='
const TINY_PNG_DATA_URL = `data:image/png;base64,${TINY_PNG_BASE64}`

describe('saveImage helpers', () => {
  afterEach(() => {
    hostUi.available = false
    vi.clearAllMocks()
    vi.useRealTimers()
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('resolves file extensions and filenames from MIME types', () => {
    expect(extensionForImageMime('image/jpeg; charset=utf-8')).toBe('jpg')
    expect(extensionForImageMime('image/webp')).toBe('webp')
    expect(extensionForImageMime(undefined)).toBe('png')
    expect(defaultImageFilename('image/webp', 'render.old')).toBe('render.webp')
  })

  it('decodes base64 data URLs synchronously into a Blob', async () => {
    const decoded = blobFromDataUrl(TINY_PNG_DATA_URL)
    expect(decoded).not.toBeNull()
    expect(decoded?.mimeType).toBe('image/png')
    expect(decoded?.blob.size).toBeGreaterThan(0)

    const prefetched = await prefetchImageBlob(TINY_PNG_DATA_URL, { baseName: 'hero' })
    expect(prefetched?.filename).toBe('hero.png')
    expect(prefetched?.mimeType).toBe('image/png')
  })

  it('fetches remote images during prefetchImageBlob and returns null on failure', async () => {
    const blob = new Blob([new Uint8Array([1, 2, 3])], { type: 'image/webp' })
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        blob: () => Promise.resolve(blob),
        headers: new Headers({ 'content-type': 'image/webp' }),
      })
    )
    const prefetched = await prefetchImageBlob('https://cdn.example.test/out.webp')
    expect(prefetched?.mimeType).toBe('image/webp')
    expect(prefetched?.filename).toBe('mochy-image.webp')

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false }))
    expect(await prefetchImageBlob('https://cdn.example.test/expired.webp')).toBeNull()
  })

  it('saves both preloaded and fetched images through the host when available', async () => {
    hostUi.available = true
    const blob = new Blob(['image'], { type: 'image/webp' })
    vi.mocked(saveOnHost).mockResolvedValue(undefined)
    const fetchImage = vi.fn().mockResolvedValue({ ok: true, blob: async () => blob })
    vi.stubGlobal('fetch', fetchImage)

    await expect(
      saveImage('/photo', { preloadedBlob: blob, filename: 'photo.webp' })
    ).resolves.toBe('downloaded')
    expect(fetchImage).not.toHaveBeenCalled()
    expect(saveOnHost).toHaveBeenCalledWith('photo.webp', blob)
    await expect(saveImage('/photo')).resolves.toBe('downloaded')
    expect(saveOnHost).toHaveBeenLastCalledWith('mochy-image.webp', blob)
    expect(saveOnHost).toHaveBeenCalledTimes(2)
  })

  it('reports failed reads and writes instead of opening a link in the host window', async () => {
    hostUi.available = true
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false }))
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    await expect(saveImage('/expired')).rejects.toThrow()
    expect(saveOnHost).not.toHaveBeenCalled()
    vi.mocked(saveOnHost).mockRejectedValueOnce(new Error('disk full'))
    await expect(saveImage(TINY_PNG_DATA_URL)).rejects.toThrow('disk full')
    expect(click).not.toHaveBeenCalled()
  })

  it('invokes navigator.share synchronously before awaiting when preloadedBlob is provided on touch devices', async () => {
    const callOrder: string[] = []
    const shareMock = vi.fn().mockImplementation(() => {
      callOrder.push('share-called')
      return Promise.resolve()
    })
    const canShareMock = vi.fn().mockReturnValue(true)

    vi.stubGlobal('matchMedia', vi.fn().mockReturnValue({ matches: true }))
    Object.defineProperty(navigator, 'share', { value: shareMock, configurable: true })
    Object.defineProperty(navigator, 'canShare', { value: canShareMock, configurable: true })

    const blob = new Blob([new Uint8Array([1, 2, 3])], { type: 'image/png' })
    const pending = saveImage('https://cdn.example.test/pic.png', {
      preloadedBlob: blob,
      filename: 'pic.png',
    })
    // Must already be invoked synchronously inside the user gesture before microtasks flush.
    callOrder.push('after-sync-call')

    expect(callOrder).toEqual(['share-called', 'after-sync-call'])
    expect(await pending).toBe('shared')
  })

  it('returns cancelled when the user dismisses the native share sheet', async () => {
    const abortErr = new DOMException('Cancelled', 'AbortError')
    vi.stubGlobal('matchMedia', vi.fn().mockReturnValue({ matches: true }))
    Object.defineProperty(navigator, 'share', {
      value: vi.fn().mockRejectedValue(abortErr),
      configurable: true,
    })
    Object.defineProperty(navigator, 'canShare', {
      value: vi.fn().mockReturnValue(true),
      configurable: true,
    })

    const blob = new Blob([new Uint8Array([1])], { type: 'image/png' })
    await expect(saveImageFromBlob(blob, 'a.png')).resolves.toBe('cancelled')
  })

  it('falls back to desktop anchor download when not on touch / share unavailable', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('matchMedia', vi.fn().mockReturnValue({ matches: false }))
    Object.defineProperty(navigator, 'share', { value: undefined, configurable: true })
    Object.defineProperty(navigator, 'canShare', { value: undefined, configurable: true })

    // jsdom has no object URLs.
    const createObjectURL = vi.fn(() => 'blob:mock-1')
    const revokeObjectURL = vi.fn()
    vi.stubGlobal(
      'URL',
      class extends URL {
        static createObjectURL = createObjectURL
        static revokeObjectURL = revokeObjectURL
      }
    )
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    const blob = new Blob([new Uint8Array([9, 8])], { type: 'image/png' })
    const outcome = await saveImageFromBlob(blob, 'download.png')

    expect(outcome).toBe('downloaded')
    expect(createObjectURL).toHaveBeenCalledWith(blob)
    expect(clickSpy).toHaveBeenCalledOnce()
    vi.runAllTimers()
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:mock-1')
  })

  it('opens image directly on touch platforms instead of async-fetching into a fake download when preloadedBlob is missing', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    vi.stubGlobal('matchMedia', vi.fn().mockReturnValue({ matches: true }))
    Object.defineProperty(navigator, 'share', { value: vi.fn(), configurable: true })
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    const outcome = await saveImage('https://cdn.example.test/pic.png')
    expect(outcome).toBe('opened')
    expect(fetchMock).not.toHaveBeenCalled()
    expect(clickSpy).toHaveBeenCalledOnce()
  })
})
