import axios, { AxiosError, type AxiosResponse, type InternalAxiosRequestConfig } from 'axios'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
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

describe('staged attachment fallback', () => {
  const signUrl = '/api/files/presign-upload'
  const proxyUrl = '/api/files/upload'
  const urls: Array<string | undefined> = []
  let put: InternalAxiosRequestConfig
  let confirm: () => void

  beforeEach(() => {
    vi.useFakeTimers()
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    urls.length = 0
    setTransport({
      ...nativeTransport,
      adapter: async (config) => {
        urls.push(config.url)
        if (config.url === signUrl) return reply(config, presign)
        if (config.url === proxyUrl) {
          progress(config, 40, 100)
          return reply(config, { s3_key: 'proxy.jpg' })
        }
        put = config
        await new Promise<void>((resolve, reject) => {
          confirm = resolve
          config.signal?.addEventListener?.('abort', () => reject(new axios.CanceledError()))
        })
        return reply(config)
      },
    })
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('switches after 12 seconds without bytes and ignores delayed PUT progress', async () => {
    const updates = vi.fn()
    const result = uploadFileToS3(file(), undefined, undefined, { onProgress: updates })
    await vi.advanceTimersByTimeAsync(11_999)
    progress(put, 0, 100)
    expect(urls).toEqual([signUrl, presign.upload_url])
    await vi.advanceTimersByTimeAsync(1)
    expect(put.signal?.aborted).toBe(true)
    await expect(result).resolves.toEqual({ method: 'proxy', s3Key: 'proxy.jpg' })
    progress(put, 100, 100)
    expect(updates.mock.calls.flat()).toEqual([0, 0, 0, 40])
    expect(urls).toEqual([signUrl, presign.upload_url, proxyUrl])
    expect(vi.getTimerCount()).toBe(0)
  })

  it('switches after 25 seconds without new bytes even without a progress callback', async () => {
    const result = uploadFileToS3(file())
    await vi.advanceTimersByTimeAsync(11_000)
    progress(put, 1)
    await vi.advanceTimersByTimeAsync(24_999)
    progress(put, 1)
    expect(put.signal?.aborted).toBe(false)
    await vi.advanceTimersByTimeAsync(1)
    expect(put.signal?.aborted).toBe(true)
    await expect(result).resolves.toEqual({ method: 'proxy', s3Key: 'proxy.jpg' })
    expect(urls).toEqual([signUrl, presign.upload_url, proxyUrl])
  })

  it('keeps a slow direct transfer alive and waits for confirmation after the final byte', async () => {
    const result = uploadFileToS3(file())
    await vi.advanceTimersByTimeAsync(10_000)
    for (let sent = 1; sent < 10; sent++) {
      progress(put, sent, 10)
      await vi.advanceTimersByTimeAsync(24_000)
    }
    progress(put, 10, 10)
    await vi.advanceTimersByTimeAsync(119_999)
    expect(put.signal?.aborted).toBe(false)
    confirm()
    await expect(result).resolves.toEqual({ method: 'direct', s3Key: presign.s3_key })
    expect(urls).toEqual([signUrl, presign.upload_url])
    expect(vi.getTimerCount()).toBe(0)
  })

  it.each(['known', 'unknown', 'empty'])(
    'uses only the proxy key when confirmation is lost (%s size)',
    async (size) => {
      const body = size === 'empty' ? new File([], 'empty.txt') : file()
      const result = uploadFileToS3(body)
      await vi.advanceTimersByTimeAsync(0)
      if (body.size) progress(put, body.size, size === 'known' ? body.size : undefined)
      await vi.advanceTimersByTimeAsync(119_999)
      expect(put.signal?.aborted).toBe(false)
      await vi.advanceTimersByTimeAsync(1)
      expect(put.signal?.aborted).toBe(true)
      await expect(result).resolves.toEqual({ method: 'proxy', s3Key: 'proxy.jpg' })
      expect(urls).toEqual([signUrl, presign.upload_url, proxyUrl])
    }
  )

  it('does not start a proxy when removal races the timeout', async () => {
    const controller = new AbortController()
    const result = uploadFileToS3(file(), undefined, undefined, { signal: controller.signal })
    const rejected = expect(result).rejects.toBeInstanceOf(Error)
    await vi.advanceTimersByTimeAsync(0)
    put.signal?.addEventListener?.('abort', () => controller.abort())
    await vi.advanceTimersByTimeAsync(12_000)
    await rejected
    expect(urls).toEqual([signUrl, presign.upload_url])
  })

  it('never sends a request for a pre-cancelled upload', async () => {
    const controller = new AbortController()
    controller.abort()
    await expect(
      uploadFileToS3(file(), undefined, undefined, { signal: controller.signal })
    ).rejects.toMatchObject({ kind: 'abort' })
    expect(urls).toEqual([])
  })

  function failAt(
    stage: 'presign' | 'put',
    status: number,
    body: unknown = { error: 'refused', message: 'original reason' }
  ) {
    setTransport({
      ...nativeTransport,
      adapter: async (config) => {
        urls.push(config.url)
        if (config.url === proxyUrl) return reply(config, { s3_key: 'proxy.jpg' })
        if (stage === 'put' && config.url === signUrl) return reply(config, presign)
        throw new AxiosError('failed', undefined, config, undefined, {
          ...reply(config, body),
          status,
        })
      },
    })
  }

  for (const stage of ['presign', 'put'] as const) {
    it.each([401, 402, 403, 413, 429, 507])(`stops on ${stage} rejection %i`, async (status) => {
      failAt(stage, status)
      await expect(uploadFileToS3(file())).rejects.toMatchObject({
        status,
        message: 'original reason',
      })
      expect(urls).toEqual(stage === 'presign' ? [signUrl] : [signUrl, presign.upload_url])
    })
  }

  it.each(['quota_exceeded', 'file_too_large'])(
    'respects explicit %s even on a server error',
    async (code) => {
      failAt('presign', 500, { error: code, message: 'original reason' })
      await expect(uploadFileToS3(file())).rejects.toMatchObject({ code })
      expect(urls).toEqual([signUrl])
    }
  )

  it('preserves input validation errors from presign', async () => {
    failAt('presign', 400, { error: 'invalid_input', message: 'original reason' })
    await expect(uploadFileToS3(file())).rejects.toMatchObject({ code: 'invalid_input' })
    expect(urls).toEqual([signUrl])
  })

  it.each([404, 405, 501, 503])(
    'uses the proxy for unavailable presigning (%i)',
    async (status) => {
      failAt('presign', status)
      await expect(uploadFileToS3(file())).resolves.toEqual({ method: 'proxy', s3Key: 'proxy.jpg' })
      expect(urls).toEqual([signUrl, proxyUrl])
    }
  )

  it('does not resend a PUT rejected as too large in a storage XML response', async () => {
    const body = `<?xml version="1.0" encoding="UTF-8"?>
      <Error><Code>EntityTooLarge</Code><Message>Your proposed upload exceeds the maximum allowed size.</Message></Error>`
    failAt('put', 400, body)
    await expect(uploadFileToS3(file())).rejects.toMatchObject({ status: 400, cause: body })
    expect(urls).toEqual([signUrl, presign.upload_url])
  })

  it('falls back when storage cannot accept the signed request', async () => {
    failAt('put', 400, '<Error><Code>InvalidRequest</Code></Error>')
    await expect(uploadFileToS3(file())).resolves.toEqual({ method: 'proxy', s3Key: 'proxy.jpg' })
    expect(urls).toEqual([signUrl, presign.upload_url, proxyUrl])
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
