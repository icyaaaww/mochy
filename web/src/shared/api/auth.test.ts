import axios, { type AxiosAdapter, type InternalAxiosRequestConfig } from 'axios'
import { afterEach, beforeAll, expect, it, vi } from 'vitest'
import { UPLOAD_IDLE_MS } from '@/shared/api/fileUploadApi'

let adapter: AxiosAdapter
let uploadAvatar: (file: File) => Promise<void>

beforeAll(async () => {
  // authClient copies the default adapter when the module creates it.
  const original = axios.defaults.adapter
  axios.defaults.adapter = (config) => adapter(config)
  ;({ uploadAvatar } = await import('./auth'))
  axios.defaults.adapter = original
})

afterEach(() => vi.useRealTimers())

it(`an avatar upload runs as long as bytes keep going out, and ends ${UPLOAD_IDLE_MS / 1000}s after they stop`, async () => {
  vi.useFakeTimers()
  let sent: InternalAxiosRequestConfig | undefined
  adapter = (config) => {
    sent = config
    return new Promise((_, reject) =>
      (config.signal as AbortSignal).addEventListener('abort', () =>
        reject(new axios.CanceledError(undefined, undefined, config))
      )
    )
  }
  const result = uploadAvatar(new File(['x'], 'me.png', { type: 'image/png' })).then(
    () => 'resolved',
    (error: unknown) => error
  )
  await vi.advanceTimersByTimeAsync(0)
  // Five minutes in all, a progress event every minute.
  for (let minute = 1; minute <= 5; minute++) {
    await vi.advanceTimersByTimeAsync(60_000)
    sent!.onUploadProgress?.({ loaded: minute, total: 5, bytes: 1, lengthComputable: true })
  }
  expect((sent!.signal as AbortSignal).aborted).toBe(false)
  await vi.advanceTimersByTimeAsync(UPLOAD_IDLE_MS - 1)
  expect((sent!.signal as AbortSignal).aborted).toBe(false)
  await vi.advanceTimersByTimeAsync(1)
  expect(await result).toMatchObject({ kind: 'timeout' })
})

it('an avatar upload sends the file as a multipart form', async () => {
  let sent: InternalAxiosRequestConfig | undefined
  adapter = (config) => {
    sent = config
    return Promise.resolve({ data: {}, status: 200, statusText: 'OK', headers: {}, config })
  }
  const file = new File(['x'], 'me.png', { type: 'image/png' })
  await uploadAvatar(file)
  expect(sent!.data).toBeInstanceOf(FormData)
  expect((sent!.data as FormData).get('file')).toBeInstanceOf(File)
})

it('a failed avatar upload fails once with a normalized error', async () => {
  const sends = vi.fn()
  adapter = (config) => {
    sends()
    return Promise.reject(new axios.AxiosError('Network Error', 'ERR_NETWORK', config))
  }
  await expect(uploadAvatar(new File(['x'], 'me.png'))).rejects.toMatchObject({ kind: 'network' })
  expect(sends).toHaveBeenCalledTimes(1)
})
