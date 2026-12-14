import { saveOnHost } from '@/shared/api/hostUiApi'
import { hostUi } from '@/shared/services/hostUi'

export interface PrefetchedImageBlob {
  blob: Blob
  mimeType: string
  filename: string
}

export type SaveImageOutcome = 'shared' | 'downloaded' | 'cancelled' | 'opened'

const MIME_EXTENSIONS: Record<string, string> = {
  'image/png': 'png',
  'image/jpeg': 'jpg',
  'image/jpg': 'jpg',
  'image/webp': 'webp',
  'image/gif': 'gif',
  'image/avif': 'avif',
  'image/bmp': 'bmp',
}

export const extensionForImageMime = (mimeType?: string): string => {
  if (!mimeType) return 'png'
  const normalized = mimeType.split(';')[0]?.trim().toLowerCase() ?? ''
  return MIME_EXTENSIONS[normalized] ?? 'png'
}

export const defaultImageFilename = (mimeType?: string, baseName = 'mochy-image'): string => {
  const safeBase = baseName.replace(/\.[^.]+$/, '') || 'mochy-image'
  return `${safeBase}.${extensionForImageMime(mimeType)}`
}

const DATA_URL_RE = /^data:([^;,]+);base64,(.+)$/

export const blobFromDataUrl = (dataUrl: string): { blob: Blob; mimeType: string } | null => {
  const match = DATA_URL_RE.exec(dataUrl)
  const base64 = match?.[2]
  if (!match || !base64) return null
  const mimeType = match[1] || 'image/png'
  try {
    const binary = atob(base64)
    const bytes = new Uint8Array(binary.length)
    for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i)
    return { blob: new Blob([bytes], { type: mimeType }), mimeType }
  } catch {
    return null
  }
}

export const prefetchImageBlob = async (
  src: string,
  options?: { signal?: AbortSignal; baseName?: string; mimeType?: string }
): Promise<PrefetchedImageBlob | null> => {
  if (!src) return null
  if (src.startsWith('data:')) {
    const decoded = blobFromDataUrl(src)
    if (!decoded) return null
    return {
      blob: decoded.blob,
      mimeType: decoded.mimeType,
      filename: defaultImageFilename(decoded.mimeType, options?.baseName),
    }
  }
  try {
    const response = await fetch(src, { signal: options?.signal })
    if (!response.ok) return null
    const blob = await response.blob()
    const mimeType = blob.type || options?.mimeType || 'image/png'
    return {
      blob,
      mimeType,
      filename: defaultImageFilename(mimeType, options?.baseName),
    }
  } catch {
    return null
  }
}

export const prefersNativeShare = (): boolean => {
  if (hostUi.available) return false
  if (typeof navigator === 'undefined' || typeof navigator.share !== 'function') return false
  if (typeof window === 'undefined') return false
  const coarse = window.matchMedia?.('(pointer: coarse)')?.matches ?? false
  const ios =
    /iPad|iPhone|iPod/.test(navigator.userAgent) ||
    (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)
  return coarse || ios
}

export const canShareImageFile = (file: File): boolean => {
  if (typeof navigator === 'undefined' || typeof navigator.share !== 'function') return false
  if (typeof navigator.canShare === 'function') {
    try {
      return navigator.canShare({ files: [file] })
    } catch {
      return false
    }
  }
  return true
}

export const triggerBlobDownload = (blob: Blob, filename: string): void => {
  const objectUrl = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = objectUrl
  link.download = filename
  link.rel = 'noopener'
  document.body.append(link)
  link.click()
  link.remove()
  setTimeout(() => URL.revokeObjectURL(objectUrl), 1000)
}

/**
 * Saves an already-fetched Blob. On iOS/mobile touch devices, calls navigator.share
 * synchronously inside the click gesture stack before any await so Safari PWA does
 * not reject the share sheet with NotAllowedError.
 */
export const saveImageFromBlob = (
  blob: Blob,
  filename: string,
  mimeType?: string
): Promise<SaveImageOutcome> => {
  const resolvedMime = mimeType || blob.type || 'image/png'
  const resolvedName = filename || defaultImageFilename(resolvedMime)
  if (hostUi.available) return saveOnHost(resolvedName, blob).then(() => 'downloaded' as const)
  if (prefersNativeShare()) {
    const file = new File([blob], resolvedName, { type: resolvedMime })
    if (canShareImageFile(file)) {
      // Invoke navigator.share synchronously before any await to preserve the user gesture.
      return navigator.share({ files: [file] }).then(
        () => 'shared' as const,
        (err: unknown) => {
          if (err instanceof DOMException && err.name === 'AbortError') return 'cancelled' as const
          triggerBlobDownload(blob, resolvedName)
          return 'downloaded' as const
        }
      )
    }
  }
  triggerBlobDownload(blob, resolvedName)
  return Promise.resolve('downloaded')
}

export const saveImage = (
  src: string,
  options?: { preloadedBlob?: Blob | null; filename?: string; mimeType?: string }
): Promise<SaveImageOutcome> => {
  if (options?.preloadedBlob) {
    return saveImageFromBlob(
      options.preloadedBlob,
      options.filename || defaultImageFilename(options.mimeType || options.preloadedBlob.type),
      options.mimeType
    )
  }
  if (src.startsWith('data:')) {
    const decoded = blobFromDataUrl(src)
    if (decoded) {
      return saveImageFromBlob(
        decoded.blob,
        options?.filename || defaultImageFilename(decoded.mimeType),
        decoded.mimeType
      )
    }
  }
  const openDirect = (): SaveImageOutcome => {
    const link = document.createElement('a')
    link.href = src
    link.download = options?.filename || defaultImageFilename(options?.mimeType)
    link.target = '_blank'
    link.rel = 'noopener noreferrer'
    document.body.append(link)
    link.click()
    link.remove()
    return 'opened'
  }
  // On iOS / coarse-touch Web Share platforms, an async fetch breaks the user gesture
  // stack and `a[download]` is a no-op; open the image directly instead of claiming downloaded.
  if (prefersNativeShare()) return Promise.resolve(openDirect())
  return prefetchImageBlob(src, { mimeType: options?.mimeType }).then((prefetched) => {
    if (prefetched) {
      return saveImageFromBlob(prefetched.blob, options?.filename || prefetched.filename)
    }
    // The desktop window cannot open a new tab or handle a download link.
    if (hostUi.available) throw new Error('Image unavailable for download')
    return openDirect()
  })
}
