// One request to the simulated backend, whichever client (fetch or axios) sent it.
export interface DemoRequest {
  method: string
  /** The URL path, `/api/...`. */
  path: string
  query: URLSearchParams
  headers: Record<string, string>
  /** Parsed JSON, FormData for multipart, undefined when there is none. */
  body: unknown
}

export interface DemoResponse {
  status: number
  json?: unknown
  /** An SSE body (text/event-stream). */
  stream?: ReadableStream<Uint8Array>
}

export const json = (value: unknown, status = 200): DemoResponse => ({ status, json: value })
export const noContent = (): DemoResponse => ({ status: 204 })
export const failure = (status: number, error: string, code?: string): DemoResponse => ({
  status,
  json: { error, ...(code ? { code } : {}) },
})
export const sse = (stream: ReadableStream<Uint8Array>): DemoResponse => ({ status: 200, stream })

export interface TextSink {
  push(text: string): void
  close(): void
  /** Ends the stream with a read error, as a dropped connection does. */
  fail(): void
  readonly closed: boolean
}

/** A text stream fed by `open`; the disposer it returns runs when either side closes it. */
export function textStream(open: (sink: TextSink) => (() => void) | void) {
  const encoder = new TextEncoder()
  let dispose: (() => void) | void
  let closed = false
  return new ReadableStream<Uint8Array>({
    start(controller) {
      const sink: TextSink = {
        push: (text) => {
          if (!closed) controller.enqueue(encoder.encode(text))
        },
        close: () => {
          if (closed) return
          closed = true
          dispose?.()
          controller.close()
        },
        fail: () => {
          if (closed) return
          closed = true
          dispose?.()
          controller.error(new TypeError('network error'))
        },
        get closed() {
          return closed
        },
      }
      dispose = open(sink)
      // `open` may have closed the stream before its disposer existed.
      if (closed) dispose?.()
    },
    cancel() {
      closed = true
      dispose?.()
    },
  })
}

/** One SSE frame of `event`; `id` is the cursor a reconnect resumes after. */
export const sseData = (event: unknown, id?: string) =>
  `${id ? `id: ${id}\n` : ''}data: ${JSON.stringify(event)}\n\n`
export const sseEvent = (name: string, data: unknown) =>
  `event: ${name}\ndata: ${JSON.stringify(data)}\n\n`

/** The JSON in a request body, or undefined. */
export function bodyOf<T = Record<string, unknown>>(req: DemoRequest): T {
  const body = req.body
  return (body && typeof body === 'object' && !(body instanceof FormData) ? body : {}) as T
}
