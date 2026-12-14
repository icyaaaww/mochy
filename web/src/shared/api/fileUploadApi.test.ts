import axios, { AxiosError, type AxiosResponse, type InternalAxiosRequestConfig } from 'axios'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { uploadFileToS3 } from '@/shared/composables/useFileUpload'
import { chatApiClient } from './base'
import { UPLOAD_IDLE_MS, uploadToPresignedUrl, uploadViaBackendProxy } from './fileUploadApi'
import { nativeTransport, setTransport } from './transport'

const reply = (config: InternalAxiosRequestConfig, data: unknown = {}): AxiosResponse => ({
  config,
  data,
  status: 200,
  statusText: 'OK',
  headers: {},
})
const presign = { upload_url: 'https://storage.test/photo.jpg', s3_key: 'photo.jpg' }
const file = () => new File(['image bytes'], 'photo.jpg', { type: 'image/jpeg' })
const progress = (config: InternalAxiosRequestConfig, loaded: number, total?: number) =>
  config.onUploadProgress?.({ loaded, total, bytes: loaded, lengthComputable: total !== undefined })

afterEach(() => {
  setTransport()
  delete chatApiClient.defaults.headers.common.Authorization
})

describe('image upload transport', () => {
  it('reports real direct-upload progress without sending API credentials to object storage', async () => {
    chatApiClient.defaults.headers.common.Authorization = 'Bearer test-api-only'
    const updates = vi.fn()
    let confirm!: () => void
    setTransport({
      ...nativeTransport,
      adapter: async (config) => {
        if (config.url === '/api/files/presign-upload') {
          expect(config.headers.get('Authorization')).toBe('Bearer test-api-only')
          return reply(config, presign)
        }
        expect(config.url).toBe(presign.upload_url)
        expect(config.headers.get('Authorization')).toBeUndefined()
        expect(config.headers.get('Content-Type')).toBe('image/jpeg')
        progress(config, 4, 16)
        progress(config, 16, 16)
        await new Promise<void>((resolve) => (confirm = resolve))
        return reply(config)
      },
    })
    let finished = false
    const result = uploadFileToS3(file(), undefined, undefined, { onProgress: updates }).then(
      (r) => {
        finished = true
        return r
      }
    )
    await vi.waitFor(() => expect(updates.mock.calls.map(([p]) => p)).toEqual([0, 25, 100]))
    expect(finished).toBe(false)
    confirm()
    await expect(result).resolves.toEqual({ s3Key: 'photo.jpg', method: 'direct' })
  })

  it('resets progress on proxy fallback and reports unknown lengths without a fake percentage', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const updates = vi.fn()
    setTransport({
      ...nativeTransport,
      adapter: async (config) => {
        if (config.url === '/api/files/presign-upload') return reply(config, presign)
        if (config.url === presign.upload_url) {
          progress(config, 75, 100)
          throw new Error('CORS failure')
        }
        expect(config.url).toBe('/api/files/upload')
        progress(config, 30)
        progress(config, 50, 100)
        return reply(config, { s3_key: 'proxy.jpg' })
      },
    })
    await expect(
      uploadFileToS3(file(), undefined, undefined, { onProgress: updates })
    ).resolves.toEqual({
      s3Key: 'proxy.jpg',
      method: 'proxy',
    })
    expect(updates.mock.calls.map(([p]) => p)).toEqual([0, 75, 0, null, 50])
  })

  it('does not start a proxy upload after the user removes an in-flight image', async () => {
    const controller = new AbortController()
    const urls: string[] = []
    setTransport({
      ...nativeTransport,
      adapter: async (config) => {
        urls.push(config.url!)
        if (config.url === '/api/files/presign-upload') return reply(config, presign)
        return new Promise((_resolve, reject) => {
          config.signal?.addEventListener?.('abort', () => reject(new axios.CanceledError()))
        })
      },
    })
    const result = uploadFileToS3(file(), undefined, undefined, { signal: controller.signal })
    const rejected = expect(result).rejects.toBeInstanceOf(Error)
    await vi.waitFor(() => expect(urls).toContain(presign.upload_url))
    controller.abort()
    await rejected
    expect(urls.some((url) => url.includes('/api/files/upload'))).toBe(false)
  })

  it('preserves the backend rejection reason after both upload routes fail', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    setTransport({
      ...nativeTransport,
      adapter: async (config) => {
        if (config.url === '/api/files/presign-upload') return reply(config, presign)
        if (config.url === presign.upload_url) throw new Error('Network failure')
        throw new AxiosError(
          'Request failed with status code 413',
          'ERR_BAD_REQUEST',
          config,
          undefined,
          {
            ...reply(config, { error: 'file too large: max 104857600 bytes' }),
            status: 413,
          }
        )
      },
    })
    await expect(uploadFileToS3(file())).rejects.toThrow('file too large: max 104857600 bytes')
  })
})

describe('uploads without a progress callback', () => {
  afterEach(() => vi.useRealTimers())

  // Both routes a folder upload takes, called without onProgress.
  for (const [route, upload] of [
    ['direct', () => uploadToPresignedUrl(presign.upload_url, file(), 'image/jpeg')],
    ['proxy', () => uploadViaBackendProxy(file(), 'docs')],
  ] as const) {
    it(`a ${route} upload runs as long as bytes keep going out, and ends ${UPLOAD_IDLE_MS / 1000}s after they stop`, async () => {
      vi.useFakeTimers()
      let sent: InternalAxiosRequestConfig | undefined
      setTransport({
        ...nativeTransport,
        adapter: (config) => {
          sent = config
          return new Promise((_, reject) =>
            (config.signal as AbortSignal).addEventListener('abort', () =>
              reject(new axios.CanceledError(undefined, undefined, config))
            )
          )
        },
      })
      const result = upload().then(
        () => 'resolved',
        (error: unknown) => error
      )
      await vi.advanceTimersByTimeAsync(0)
      // Ten minutes in all, a progress event every minute.
      for (let minute = 1; minute <= 10; minute++) {
        await vi.advanceTimersByTimeAsync(60_000)
        progress(sent!, minute * 1000, 10_000)
      }
      expect((sent!.signal as AbortSignal).aborted).toBe(false)
      await vi.advanceTimersByTimeAsync(UPLOAD_IDLE_MS - 1)
      expect((sent!.signal as AbortSignal).aborted).toBe(false)
      await vi.advanceTimersByTimeAsync(1)
      expect(await result).toMatchObject({ kind: 'timeout' })
    })
  }
})
