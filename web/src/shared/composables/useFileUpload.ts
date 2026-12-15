import { normalizeApiError, type ApiClientError } from '../api/errors'
import {
  requestPresignedUrl,
  uploadToPresignedUrl,
  uploadViaBackendProxy,
  type UploadOptions,
} from '../api/fileUploadApi'

export interface UploadResult {
  s3Key: string
  method: 'direct' | 'proxy'
}

function canUseProxy({ kind, status, code, cause }: ApiClientError, stage: 'presign' | 'put') {
  if (kind === 'abort' || kind === 'unauthorized' || kind === 'forbidden') return false
  if (code === 'file_too_large' || code === 'quota_exceeded') return false
  if (!status) return true
  if ([402, 413, 429, 507].includes(status)) return false
  // S3 reports an oversized PUT as HTTP 400 with an XML error body.
  if (stage === 'put' && status === 400 && typeof cause === 'string') {
    const xml = new DOMParser().parseFromString(cause, 'application/xml')
    return xml.querySelector('Error > Code')?.textContent?.trim() !== 'EntityTooLarge'
  }
  // A signed PUT can fail because the storage route rejects its signature or
  // headers. The API's own input errors still apply to a multipart upload.
  return stage === 'put' || [404, 405, 408].includes(status) || status >= 500 || kind === 'network'
}

export async function uploadFileToS3(
  file: File,
  path?: string,
  filename?: string,
  options: UploadOptions = {}
): Promise<UploadResult> {
  const name = filename || file.name
  let stage: 'presign' | 'put' = 'presign'
  options.onProgress?.(0)
  try {
    const signed = await requestPresignedUrl(name, file.type, path, options.signal)
    if (signed?.upload_url && signed.s3_key) {
      stage = 'put'
      await uploadToPresignedUrl(signed.upload_url, file, file.type, { ...options, staged: true })
      return { s3Key: signed.s3_key, method: 'direct' }
    }
  } catch (e) {
    const error = normalizeApiError(e)
    if (options.signal?.aborted || !canUseProxy(error, stage)) throw error
    console.warn(`[upload] ${stage} failed, falling back to proxy`, error.status ?? error.kind)
  }

  // The staged object is committed only on first use of its key. Even if the
  // PUT response was lost, only return the proxy key and let the stage expire.
  options.onProgress?.(0)
  options.signal?.throwIfAborted()
  const { s3_key } = await uploadViaBackendProxy(file, path, name, options)
  return { s3Key: s3_key, method: 'proxy' }
}
