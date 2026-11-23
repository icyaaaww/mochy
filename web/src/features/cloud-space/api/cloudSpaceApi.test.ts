import { beforeEach, describe, expect, it, vi } from 'vitest'
import { chatApiClient } from '@/shared/api/base'
import {
  createCloudFolder,
  deleteCloudFile,
  deleteCloudFolder,
  fetchCloudFiles,
  getCloudFileDownloadUrl,
  requestUploadPlan,
  uploadCloudFile,
} from './cloudSpaceApi'

describe('cloudSpaceApi', () => {
  beforeEach(() => vi.restoreAllMocks())

  it('calls native /api/cloud-space/files for list, upload, delete, and download-url', async () => {
    const get = vi.spyOn(chatApiClient, 'get').mockResolvedValue({
      data: { files: [], total: 0, limit: 20, offset: 0, current_path: 'docs' },
    } as never)
    const post = vi.spyOn(chatApiClient, 'post').mockResolvedValue({
      data: {
        id: 'f1',
        name: 'a.txt',
        path: 'docs/a.txt',
        is_dir: false,
        size: 1,
        content_type: 'text/plain',
        created_at: '',
      },
    } as never)
    const del = vi.spyOn(chatApiClient, 'delete').mockResolvedValue({ data: undefined } as never)

    await fetchCloudFiles('notes', 20, 40, 'docs')
    expect(get).toHaveBeenCalledWith(
      '/api/cloud-space/files',
      expect.objectContaining({ params: { q: 'notes', limit: 20, offset: 40, path: 'docs' } })
    )

    const file = new File(['x'], 'a.txt', { type: 'text/plain' })
    await uploadCloudFile(file, 'docs')
    expect(post).toHaveBeenCalledWith(
      '/api/cloud-space/files',
      expect.any(FormData),
      expect.objectContaining({ headers: { 'Content-Type': 'multipart/form-data' } })
    )

    await deleteCloudFile('file-id')
    expect(del).toHaveBeenCalledWith('/api/cloud-space/files/file-id', expect.any(Object))

    get.mockResolvedValueOnce({ data: { url: '/api/blob/x?sig=1', expires_in: 300 } } as never)
    await expect(getCloudFileDownloadUrl('file-id')).resolves.toEqual({
      url: '/api/blob/x?sig=1',
      expires_in: 300,
    })
    expect(get).toHaveBeenLastCalledWith(
      '/api/cloud-space/files/file-id/download-url',
      expect.any(Object)
    )
  })

  it('calls native /api/cloud-space/folders and /api/cloud-space/upload-plan', async () => {
    const post = vi.spyOn(chatApiClient, 'post').mockResolvedValue({
      data: {
        id: 'd1',
        name: 'docs',
        path: 'docs/',
        is_dir: true,
        size: 0,
        content_type: '',
        created_at: '',
      },
    } as never)
    const del = vi.spyOn(chatApiClient, 'delete').mockResolvedValue({ data: undefined } as never)

    await createCloudFolder('docs')
    expect(post).toHaveBeenCalledWith(
      '/api/cloud-space/folders',
      { path: 'docs' },
      expect.any(Object)
    )

    await deleteCloudFolder('dir-id')
    expect(del).toHaveBeenCalledWith('/api/cloud-space/folders/dir-id', expect.any(Object))

    const files = [{ rel: 'a.txt', size: 1, md5: '0'.repeat(32) }]
    post.mockResolvedValueOnce({ data: { files: [], expires_in: 600 } } as never)
    await requestUploadPlan('docs', files)
    expect(post).toHaveBeenLastCalledWith(
      '/api/cloud-space/upload-plan',
      { path: 'docs', files },
      expect.any(Object)
    )
  })
})
