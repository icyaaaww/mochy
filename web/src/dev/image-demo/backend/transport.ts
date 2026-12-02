import axios, {
  AxiosError,
  AxiosHeaders,
  type AxiosAdapter,
  type AxiosProgressEvent,
  type AxiosResponse,
  type InternalAxiosRequestConfig,
} from 'axios'
import { nativeTransport, type Transport } from '@/shared/api/transport'
import type { DemoRequest, DemoResponse } from './http'

export type DemoHandler = (req: DemoRequest) => Promise<DemoResponse>

/** A write the app sent, or a run stream it followed, as the guide's request log shows it. */
export interface DemoWrite {
  method: string
  path: string
  body?: unknown
}

// A JSON answer takes this long, so loading states show as they would.
const LATENCY_MS = 80
// A history read loads the whole conversation and signs every image in it, so it takes
// longer: long enough to see 刷新中… on an expired image before the new link arrives.
export const HISTORY_LATENCY_MS = 600

const latencyOf = (req: DemoRequest) =>
  req.method === 'GET' && req.path.endsWith('/messages') ? HISTORY_LATENCY_MS : LATENCY_MS

const isApi = (url: URL) => url.pathname.startsWith('/api/')
const isRunStream = (url: URL) => /^\/api\/branches\/[^/]+\/events$/.test(url.pathname)

const parseJson = (text: string): unknown => {
  try {
    return JSON.parse(text)
  } catch {
    return text
  }
}

const describe = (body: unknown): unknown => {
  if (!(body instanceof FormData)) return body
  const file = body.get('file')
  return file instanceof File ? { file: file.name, size: file.size, type: file.type } : {}
}

const abortError = () => new DOMException('The operation was aborted.', 'AbortError')

const delay = (ms: number, signal?: AbortSignal | null) =>
  new Promise<void>((resolve, reject) => {
    if (signal?.aborted) return reject(abortError())
    const timer = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort)
      resolve()
    }, ms)
    const onAbort = () => {
      clearTimeout(timer)
      reject(abortError())
    }
    signal?.addEventListener('abort', onAbort, { once: true })
  })

/**
 * The application's transport with every `/api/*` request answered by `handle`;
 * anything else (blob:, data:, Vite module URLs) goes to the native implementation.
 */
export function createDemoTransport(handle: DemoHandler, onWrite: (write: DemoWrite) => void) {
  // A stream answers at once; anything else after its latency.
  const dispatch = async (
    req: DemoRequest,
    url: URL,
    signal?: AbortSignal | null
  ): Promise<DemoResponse> => {
    // A stream follow shows where it resumed: a reconnect names the last event it read.
    const resumed = req.headers['last-event-id']
    if (req.method !== 'GET' || isRunStream(url))
      onWrite({
        method: req.method,
        path: url.pathname + url.search,
        body: resumed ? { 'Last-Event-ID': resumed } : describe(req.body),
      })
    let res: DemoResponse
    try {
      res = await handle(req)
    } catch (error) {
      console.error('[image-demo] handler failed', req.method, req.path, error)
      res = { status: 500, json: { error: String(error) } }
    }
    if (!res.stream) await delay(latencyOf(req), signal)
    return res
  }

  const demoFetch: typeof fetch = async (input, init) => {
    const href = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    const url = new URL(href, location.href)
    if (!isApi(url)) return nativeTransport.fetch(input, init)
    const method = (init?.method ?? (input instanceof Request ? input.method : 'GET')).toUpperCase()
    const body = typeof init?.body === 'string' ? parseJson(init.body) : undefined
    const headers = Object.fromEntries(new Headers(init?.headers).entries())
    const res = await dispatch(
      { method, path: url.pathname, query: url.searchParams, headers, body },
      url,
      init?.signal
    )
    if (res.stream)
      return new Response(res.stream, {
        status: res.status,
        headers: { 'content-type': 'text/event-stream' },
      })
    if (res.json === undefined) return new Response(null, { status: res.status })
    return new Response(JSON.stringify(res.json), {
      status: res.status,
      headers: { 'content-type': 'application/json' },
    })
  }

  // Multipart uploads report progress over a short while, as a real upload does.
  const reportUpload = async (config: InternalAxiosRequestConfig, total: number) => {
    const onProgress = config.onUploadProgress
    for (const share of [0.25, 0.6, 1]) {
      await delay(180, config.signal as AbortSignal | undefined)
      const progress: AxiosProgressEvent = {
        loaded: Math.round(total * share),
        total,
        progress: share,
        bytes: Math.round(total * 0.3),
        lengthComputable: true,
        upload: true,
      }
      onProgress?.(progress)
    }
  }

  const adapter: AxiosAdapter = async (config) => {
    const url = new URL(axios.getUri(config), location.href)
    if (!isApi(url)) return nativeTransport.adapter(config)
    const method = (config.method ?? 'get').toUpperCase()
    const data: unknown = config.data
    const body = typeof data === 'string' ? parseJson(data) : data
    const headers: Record<string, string> = {}
    for (const [name, value] of Object.entries(AxiosHeaders.from(config.headers).toJSON()))
      if (typeof value === 'string') headers[name.toLowerCase()] = value
    const signal = config.signal as AbortSignal | undefined
    try {
      if (body instanceof FormData) {
        const file = body.get('file')
        await reportUpload(config, file instanceof File ? file.size : 1)
      }
      const res = await dispatch(
        { method, path: url.pathname, query: url.searchParams, headers, body },
        url,
        signal
      )
      const response: AxiosResponse = {
        data: res.json === undefined ? '' : structuredClone(res.json),
        status: res.status,
        statusText: String(res.status),
        headers: new AxiosHeaders({ 'content-type': 'application/json' }),
        config,
        request: {},
      }
      const valid = config.validateStatus ?? ((status: number) => status >= 200 && status < 300)
      if (!valid(res.status))
        throw new AxiosError(
          `Request failed with status code ${res.status}`,
          res.status >= 500 ? AxiosError.ERR_BAD_RESPONSE : AxiosError.ERR_BAD_REQUEST,
          config,
          {},
          response
        )
      return response
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError')
        throw new axios.CanceledError(undefined, undefined, config)
      throw error
    }
  }

  return { fetch: demoFetch, adapter } satisfies Transport
}
