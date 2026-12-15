import { createPinia, setActivePinia } from 'pinia'
import { afterEach, expect, it, vi } from 'vitest'
import { chatApiClient } from '@/shared/api/base'
import { createHttpStatusError } from '@/shared/api/errors'
import { useCloudSpace } from './useCloudSpace'

afterEach(() => vi.restoreAllMocks())

it('does not resubmit a single cloud file after the upload proxy loses its response', async () => {
  setActivePinia(createPinia())
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  const post = vi
    .spyOn(chatApiClient, 'post')
    .mockRejectedValueOnce(createHttpStatusError(404, 'No direct uploads'))
    .mockRejectedValue(new TypeError('Connection lost'))
  const { store, upload } = useCloudSpace()
  store.currentPath = 'docs'
  await expect(upload(new File(['hello'], 'note.txt'))).rejects.toThrow('Connection lost')
  expect(post.mock.calls.map(([url]) => url)).toEqual([
    '/api/files/presign-upload',
    '/api/files/upload',
  ])
  const form = post.mock.calls[1]?.[1] as FormData
  expect(form.get('path')).toBe('docs')
  expect((form.get('file') as File).name).toBe('note.txt')
})
