// @vitest-environment node
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { createHttpStatusError } from '@/shared/api/errors'
import { sha256Hex } from '@/shared/lib/sha256'
import type { CloudSpaceCommitRequest, UploadPlanFile, UploadPlanResponse } from '../types'

const requestUploadPlan =
  vi.fn<(path: string, files: UploadPlanFile[]) => Promise<UploadPlanResponse>>()
const commitCloudSpaceUploads = vi.fn<(payload: CloudSpaceCommitRequest) => Promise<unknown>>()
vi.mock('../api/cloudSpaceApi', () => ({
  UPLOAD_PLAN_BATCH: 3,
  requestUploadPlan: (path: string, files: UploadPlanFile[]) => requestUploadPlan(path, files),
  commitCloudSpaceUploads: (payload: CloudSpaceCommitRequest) => commitCloudSpaceUploads(payload),
}))

const uploadToPresignedUrl =
  vi.fn<
    (
      url: string,
      file: Blob,
      ct: string,
      options?: { headers?: Record<string, string>; staged?: boolean }
    ) => Promise<void>
  >()
const uploadViaBackendProxy =
  vi.fn<(file: File, path?: string, name?: string) => Promise<unknown>>()
vi.mock('@/shared/api/fileUploadApi', () => ({
  uploadToPresignedUrl: (
    url: string,
    file: Blob,
    ct: string,
    options?: { headers?: Record<string, string>; staged?: boolean }
  ) => uploadToPresignedUrl(url, file, ct, options),
  uploadViaBackendProxy: (file: File, path?: string, name?: string) =>
    uploadViaBackendProxy(file, path, name),
}))

import { useFolderUpload, UPLOAD_CONCURRENCY } from './useFolderUpload'
import { useCloudSpaceStore } from '../stores/cloudSpaceStore'
import { md5Hex } from '../lib/hashFile'

const item = (rel: string, content = rel, type = 'text/plain') => ({
  rel,
  file: new File([content], rel.split('/').pop() as string, { type }),
})

/** Plan that asks to upload everything, with a URL per rel. */
const planAll = async (_path: string, files: UploadPlanFile[]): Promise<UploadPlanResponse> => ({
  expires_in: 3600,
  files: files.map((f) => ({
    rel: f.rel,
    status: 'upload',
    s3_key: `u/1/${f.rel}`,
    upload_url: `https://put/${f.rel}`,
    content_type: f.content_type || 'application/octet-stream',
  })),
})

describe('useFolderUpload', () => {
  const reload = vi.fn(async () => undefined)

  beforeEach(() => {
    setActivePinia(createPinia())
    requestUploadPlan.mockReset().mockImplementation(planAll)
    commitCloudSpaceUploads.mockReset().mockResolvedValue({ files: [] })
    uploadToPresignedUrl.mockReset().mockResolvedValue(undefined)
    uploadViaBackendProxy.mockReset().mockResolvedValue({})
    reload.mockClear()
  })

  it('sends hashed files (md5 and sha256) relative to the current directory and PUTs each one', async () => {
    useCloudSpaceStore().currentPath = 'docs'
    const { uploadItems } = useFolderUpload(reload)
    const result = await uploadItems([
      item('proj/a.txt', 'hello'),
      item('proj/src/中文 b.md', 'x', ''),
    ])

    expect(requestUploadPlan).toHaveBeenCalledTimes(1)
    const [path, files] = requestUploadPlan.mock.calls[0] ?? []
    expect(path).toBe('docs')
    expect(files).toEqual([
      {
        rel: 'proj/a.txt',
        size: 5,
        md5: '5d41402abc4b2a76b9719d911017c592',
        sha256: sha256Hex('hello'),
        content_type: 'text/plain',
      },
      {
        rel: 'proj/src/中文 b.md',
        size: 1,
        md5: await md5Hex(new Blob(['x'])),
        sha256: sha256Hex('x'),
        content_type: undefined,
      },
    ])
    expect(uploadToPresignedUrl.mock.calls.map((c) => [c[0], c[2]])).toEqual([
      ['https://put/proj/a.txt', 'text/plain'],
      ['https://put/proj/src/中文 b.md', 'application/octet-stream'],
    ])
    expect(commitCloudSpaceUploads).not.toHaveBeenCalled()
    expect(result).toMatchObject({ total: 2, uploaded: 2, skipped: 0, failed: 0 })
  })

  it('PUTs staged direct entries with headers and batch-commits object_ids', async () => {
    requestUploadPlan.mockImplementation(async (_p, files) => ({
      expires_in: 600,
      files: files.map((f, idx) => ({
        rel: f.rel,
        status: 'upload',
        mode: 'direct',
        object_id: `obj-${idx + 1}`,
        upload_url: `https://s3.example.test/${f.rel}`,
        headers: { 'x-amz-checksum-sha256': `sum-${idx + 1}` },
        content_type: f.content_type || 'application/octet-stream',
      })),
    }))
    const { uploadItems } = useFolderUpload(reload)
    const result = await uploadItems([item('a.txt', 'a'), item('b.txt', 'b')])

    expect(uploadToPresignedUrl).toHaveBeenCalledWith(
      'https://s3.example.test/a.txt',
      expect.any(File),
      'text/plain',
      { headers: { 'x-amz-checksum-sha256': 'sum-1' }, staged: true }
    )
    expect(commitCloudSpaceUploads).toHaveBeenCalledTimes(1)
    expect(commitCloudSpaceUploads).toHaveBeenCalledWith({
      object_ids: expect.arrayContaining(['obj-1', 'obj-2']),
    })
    expect(result).toMatchObject({ total: 2, uploaded: 2, skipped: 0, failed: 0 })
  })

  it('does not fall back to proxy on non-retryable direct PUT errors or commit failures', async () => {
    requestUploadPlan.mockImplementation(async (_p, files) => ({
      expires_in: 600,
      files: files.map((f, idx) => ({
        rel: f.rel,
        status: 'upload',
        mode: 'direct',
        object_id: `obj-${idx + 1}`,
        upload_url: `https://s3.example.test/${f.rel}`,
        content_type: 'text/plain',
      })),
    }))
    uploadToPresignedUrl
      .mockRejectedValueOnce(createHttpStatusError(403, 'Forbidden'))
      .mockResolvedValueOnce(undefined)
    commitCloudSpaceUploads.mockRejectedValueOnce(createHttpStatusError(500, 'Commit failed'))

    const { uploadItems } = useFolderUpload(reload)
    const result = await uploadItems([item('denied.txt', 'a'), item('commit-fail.txt', 'b')])

    expect(uploadViaBackendProxy).not.toHaveBeenCalled()
    expect(commitCloudSpaceUploads).toHaveBeenCalledWith({ object_ids: ['obj-2'] })
    expect(result).toMatchObject({ total: 2, uploaded: 0, skipped: 0, failed: 2 })
  })

  it('skips unchanged files and does not reload when nothing was uploaded', async () => {
    requestUploadPlan.mockImplementation(async (_p, files) => ({
      expires_in: 1,
      files: files.map((f) => ({ rel: f.rel, status: 'unchanged' as const })),
    }))
    const { uploadItems } = useFolderUpload(reload)
    const result = await uploadItems([item('a'), item('b')])
    expect(uploadToPresignedUrl).not.toHaveBeenCalled()
    expect(result).toMatchObject({ uploaded: 0, skipped: 2, failed: 0 })
    expect(reload).not.toHaveBeenCalled()
  })

  it('splits large selections into plan batches and reloads exactly once', async () => {
    const items = Array.from({ length: 7 }, (_, i) => item(`f${i}.txt`))
    const store = useCloudSpaceStore()
    store.page = 3
    const { uploadItems } = useFolderUpload(reload)
    const result = await uploadItems(items)
    expect(requestUploadPlan.mock.calls.map((c) => c[1].length)).toEqual([3, 3, 1])
    expect(result.uploaded).toBe(7)
    expect(reload).toHaveBeenCalledTimes(1)
    expect(store.page).toBe(1)
  })

  it('never exceeds the PUT concurrency limit', async () => {
    let inFlight = 0
    let peak = 0
    uploadToPresignedUrl.mockImplementation(async () => {
      inFlight++
      peak = Math.max(peak, inFlight)
      await new Promise((r) => setTimeout(r, 5))
      inFlight--
    })
    const { uploadItems } = useFolderUpload(reload)
    await uploadItems(Array.from({ length: 3 }, (_, i) => item(`f${i}`)))
    expect(peak).toBeLessThanOrEqual(UPLOAD_CONCURRENCY)
    expect(peak).toBeGreaterThan(1)
  })

  it('retries a failed PUT once before giving up on direct upload', async () => {
    uploadToPresignedUrl.mockRejectedValueOnce(new Error('503')).mockResolvedValue(undefined)
    const { uploadItems } = useFolderUpload(reload)
    const result = await uploadItems([item('a.txt')])
    expect(uploadToPresignedUrl).toHaveBeenCalledTimes(2)
    expect(uploadViaBackendProxy).not.toHaveBeenCalled()
    expect(result.uploaded).toBe(1)
  })

  it('falls back to the backend proxy only when it keeps the same key', async () => {
    uploadToPresignedUrl.mockRejectedValue(new Error('cors'))
    useCloudSpaceStore().currentPath = 'base'
    const { uploadItems } = useFolderUpload(reload)
    const result = await uploadItems([item('proj/ok-file.txt'), item('proj/名字 with space.txt')])
    expect(uploadViaBackendProxy).toHaveBeenCalledTimes(1)
    const [, path, name] = uploadViaBackendProxy.mock.calls[0] ?? []
    expect([path, name]).toEqual(['base/proj', 'ok-file.txt'])
    expect(result).toMatchObject({ uploaded: 1, failed: 1 })
  })

  it('refuses the proxy fallback when the current folder would be renamed', async () => {
    uploadToPresignedUrl.mockRejectedValue(new Error('cors'))
    useCloudSpaceStore().currentPath = '文档'
    const { uploadItems } = useFolderUpload(reload)
    const result = await uploadItems([item('plain.txt')])
    expect(uploadViaBackendProxy).not.toHaveBeenCalled()
    expect(result).toMatchObject({ uploaded: 0, failed: 1 })
  })

  it('counts rejected entries as failures', async () => {
    requestUploadPlan.mockImplementation(async (_p, files) => ({
      expires_in: 1,
      files: files.map((f) => ({ rel: f.rel, status: 'rejected' as const, error: 'invalid path' })),
    }))
    const { uploadItems } = useFolderUpload(reload)
    const result = await uploadItems([item('x')])
    expect(result).toMatchObject({ uploaded: 0, failed: 1 })
    expect(uploadToPresignedUrl).not.toHaveBeenCalled()
  })

  it('uses the proxy per file when upload-plan is unavailable', async () => {
    requestUploadPlan.mockRejectedValue(new Error('404'))
    const { uploadItems } = useFolderUpload(reload)
    const result = await uploadItems([item('a.txt'), item('dir/b.txt')])
    expect(uploadViaBackendProxy.mock.calls.map((c) => [c[1], c[2]])).toEqual([
      [undefined, 'a.txt'],
      ['dir', 'b.txt'],
    ])
    expect(result.uploaded).toBe(2)
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('tracks isUploading and ignores empty or overlapping calls', async () => {
    let release!: () => void
    uploadToPresignedUrl.mockImplementation(() => new Promise<void>((r) => (release = r)))
    const { uploadItems, isUploading } = useFolderUpload(reload)
    await uploadItems([])
    expect(requestUploadPlan).not.toHaveBeenCalled()

    const first = uploadItems([item('a')])
    await vi.waitFor(() => expect(uploadToPresignedUrl).toHaveBeenCalled())
    expect(isUploading.value).toBe(true)
    await uploadItems([item('b')])
    expect(requestUploadPlan).toHaveBeenCalledTimes(1)
    release()
    await first
    expect(isUploading.value).toBe(false)
  })
})
