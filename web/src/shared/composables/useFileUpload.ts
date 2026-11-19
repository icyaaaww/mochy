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

export async function uploadFileToS3(
  file: File,
  path?: string,
  filename?: string,
  options: UploadOptions = {}
): Promise<UploadResult> {
  const name = filename || file.name
  options.onProgress?.(0)
  try {
    const { upload_url, s3_key } = await requestPresignedUrl(name, file.type, path, options.signal)
    await uploadToPresignedUrl(upload_url, file, file.type, options)
    return { s3Key: s3_key, method: 'direct' }
  } catch (e) {
    if (options.signal?.aborted) throw e
    console.warn('[upload] direct S3 upload failed, falling back to proxy', e)
    options.onProgress?.(0)
    const { s3_key } = await uploadViaBackendProxy(file, path, name, options)
    return { s3Key: s3_key, method: 'proxy' }
  }
}
