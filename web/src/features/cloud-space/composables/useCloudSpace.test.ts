import axios from 'axios'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { chatApiClient } from '@/shared/api/base'
import { createHttpStatusError } from '@/shared/api/errors'
import { sha256Hex } from '@/shared/lib/sha256'
import { useCloudSpace } from './useCloudSpace'

afterEach(() => vi.restoreAllMocks())

describe('useCloudSpace', () => {
  it('uploads directly via upload-plan, bare PUT, and commit when direct mode is available', async () => {
    setActivePinia(createPinia())
    const post = vi
      .spyOn(chatApiClient, 'post')
      .mockResolvedValueOnce({
        data: {
          expires_in: 300,
          files: [
            {
              rel: 'note.txt',
              status: 'upload',
              mode: 'direct',
              object_id: 'obj-1',
              upload_url: 'https://storage.example.test/put/obj-1',
              headers: { 'x-amz-checksum-sha256': 'sum' },
              content_type: 'text/plain',
            },
          ],
        },
      } as never)
      .mockResolvedValueOnce({ data: { files: [{ id: 'f1' }] } } as never)
    const put = vi.spyOn(axios, 'put').mockResolvedValue({ status: 200, data: '' } as never)
    const get = vi.spyOn(chatApiClient, 'get').mockResolvedValue({
      data: { files: [], total: 0, limit: 20, offset: 0, current_path: 'docs' },
    } as never)

    const { store, upload } = useCloudSpace()
    store.currentPath = 'docs'
    await upload(new File(['hello'], 'note.txt', { type: 'text/plain' }))

    expect(post.mock.calls[0]?.[0]).toBe('/api/cloud-space/upload-plan')
    expect(post.mock.calls[0]?.[1]).toEqual({
      path: 'docs',
      files: [
        {
          rel: 'note.txt',
          size: 5,
          sha256: sha256Hex('hello'),
          content_type: 'text/plain',
        },
      ],
    })
    expect(put).toHaveBeenCalledWith(
      'https://storage.example.test/put/obj-1',
      expect.any(File),
      expect.objectContaining({
        headers: expect.objectContaining({
          'Content-Type': 'text/plain',
          'x-amz-checksum-sha256': 'sum',
        }),
      })
    )
    expect(post.mock.calls[1]?.[0]).toBe('/api/cloud-space/commit')
    expect(post.mock.calls[1]?.[1]).toEqual({ object_ids: ['obj-1'] })
    expect(get).toHaveBeenCalledWith('/api/cloud-space/files', expect.any(Object))
  })

  it('skips PUT and commit when upload-plan reports unchanged', async () => {
    setActivePinia(createPinia())
    const post = vi.spyOn(chatApiClient, 'post').mockResolvedValueOnce({
      data: { expires_in: 300, files: [{ rel: 'note.txt', status: 'unchanged' }] },
    } as never)
    const put = vi.spyOn(axios, 'put')
    vi.spyOn(chatApiClient, 'get').mockResolvedValue({
      data: { files: [], total: 0, limit: 20, offset: 0, current_path: 'docs' },
    } as never)

    const { store, upload } = useCloudSpace()
    store.currentPath = 'docs'
    await upload(new File(['hello'], 'note.txt', { type: 'text/plain' }))

    expect(post).toHaveBeenCalledTimes(1)
    expect(put).not.toHaveBeenCalled()
  })

  it('falls back to multipart uploadCloudFile when upload-plan returns proxy mode', async () => {
    setActivePinia(createPinia())
    const post = vi
      .spyOn(chatApiClient, 'post')
      .mockResolvedValueOnce({
        data: {
          expires_in: 300,
          files: [
            { rel: 'note.txt', status: 'upload', mode: 'proxy', upload_url: '/api/signed/put/g' },
          ],
        },
      } as never)
      .mockResolvedValueOnce({ data: { id: 'f1' } } as never)
    vi.spyOn(chatApiClient, 'get').mockResolvedValue({
      data: { files: [], total: 0, limit: 20, offset: 0, current_path: 'docs' },
    } as never)

    const { store, upload } = useCloudSpace()
    store.currentPath = 'docs'
    await upload(new File(['hello'], 'note.txt', { type: 'text/plain' }))

    expect(post.mock.calls.map(([url]) => url)).toEqual([
      '/api/cloud-space/upload-plan',
      '/api/cloud-space/files',
    ])
    const form = post.mock.calls[1]?.[1] as FormData
    expect(form.get('path')).toBe('docs')
    expect((form.get('file') as File).name).toBe('note.txt')
  })

  it('does not fall back to proxy when commit fails after a successful direct PUT', async () => {
    setActivePinia(createPinia())
    const post = vi
      .spyOn(chatApiClient, 'post')
      .mockResolvedValueOnce({
        data: {
          expires_in: 300,
          files: [
            {
              rel: 'note.txt',
              status: 'upload',
              mode: 'direct',
              object_id: 'obj-1',
              upload_url: 'https://storage.example.test/put/obj-1',
              content_type: 'text/plain',
            },
          ],
        },
      } as never)
      .mockRejectedValueOnce(createHttpStatusError(500, 'Commit failed'))
    vi.spyOn(axios, 'put').mockResolvedValue({ status: 200, data: '' } as never)

    const { store, upload } = useCloudSpace()
    store.currentPath = 'docs'
    await expect(
      upload(new File(['hello'], 'note.txt', { type: 'text/plain' }))
    ).rejects.toMatchObject({
      status: 500,
    })
    expect(post.mock.calls.map(([url]) => url)).toEqual([
      '/api/cloud-space/upload-plan',
      '/api/cloud-space/commit',
    ])
  })

  it('does not resubmit a single cloud file after the upload proxy loses its response', async () => {
    setActivePinia(createPinia())
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const post = vi
      .spyOn(chatApiClient, 'post')
      .mockRejectedValueOnce(createHttpStatusError(404, 'No upload plan'))
      .mockRejectedValue(new TypeError('Connection lost'))
    const { store, upload } = useCloudSpace()
    store.currentPath = 'docs'
    await expect(upload(new File(['hello'], 'note.txt'))).rejects.toThrow('Connection lost')
    expect(post.mock.calls.map(([url]) => url)).toEqual([
      '/api/cloud-space/upload-plan',
      '/api/cloud-space/files',
    ])
    const form = post.mock.calls[1]?.[1] as FormData
    expect(form.get('path')).toBe('docs')
    expect((form.get('file') as File).name).toBe('note.txt')
  })

  it('does not fall back to proxy when upload-plan rejects the entry', async () => {
    setActivePinia(createPinia())
    const post = vi.spyOn(chatApiClient, 'post').mockResolvedValueOnce({
      data: {
        expires_in: 300,
        files: [{ rel: 'a.txt', status: 'rejected', error: 'access denied' }],
      },
    } as never)
    const { store, upload } = useCloudSpace()
    store.currentPath = '.memory'
    await expect(upload(new File(['x'], 'a.txt'))).rejects.toMatchObject({
      status: 403,
      message: 'access denied',
    })
    expect(post).toHaveBeenCalledTimes(1)
  })
})
