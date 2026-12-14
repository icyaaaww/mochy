import { fetchWithPolicy, type FetchPolicy } from '@/shared/api/request'
import { SseParser } from '@/shared/api/sse/parser'
import type { SseMessage } from '@/shared/api/sse/types'

export interface StreamSseOptions extends FetchPolicy {
  onChunk?: (chunk: string) => void
  onMessage?: (message: SseMessage) => void
  onComplete?: () => void
  onOpen?: () => void
  onResponse?: (response: Response) => Promise<boolean>
}

export const streamSse = async (
  url: string,
  init: RequestInit,
  options?: StreamSseOptions
): Promise<void> => {
  const response = await fetchWithPolicy(url, init, options)
  try {
    if (await options?.onResponse?.(response)) return
  } catch (error) {
    if (!response.body?.locked) void response.body?.cancel().catch(() => {})
    throw error
  }

  const reader = response.body?.getReader()
  if (!reader) {
    throw new Error('Response body is not readable')
  }

  // Connect abort signal directly to stream reader so abort works
  // after fetchWithPolicy resolves (its internal listener is already cleaned up).
  const signal = options?.signal
  let aborted = false
  const onAbort = () => {
    aborted = true
    void reader.cancel().catch(() => {})
  }
  signal?.addEventListener('abort', onAbort, { once: true })

  // Handle race: signal may have fired between fetchWithPolicy return and listener registration
  if (signal?.aborted) {
    signal.removeEventListener('abort', onAbort)
    await reader.cancel()
    throw new DOMException('The operation was aborted.', 'AbortError')
  }

  const parser = new SseParser()
  const decoder = new TextDecoder()

  try {
    options?.onOpen?.()
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      const chunk = decoder.decode(value, { stream: true })
      options?.onChunk?.(chunk)

      const messages = parser.push(chunk)
      messages.forEach((message) => {
        options?.onMessage?.(message)
      })
    }

    if (aborted) {
      throw new DOMException('The operation was aborted.', 'AbortError')
    }

    const tailChunk = decoder.decode()
    if (tailChunk) {
      options?.onChunk?.(tailChunk)
      parser.push(tailChunk).forEach((message) => {
        options?.onMessage?.(message)
      })
    }

    parser.flush().forEach((message) => {
      options?.onMessage?.(message)
    })

    options?.onComplete?.()
  } catch (error) {
    // A failed callback leaves the underlying HTTP connection reading indefinitely.
    // A broken stream may reject cancellation too; preserve the original failure.
    if (!aborted) void reader.cancel().catch(() => {})
    throw error
  } finally {
    signal?.removeEventListener('abort', onAbort)
  }
}
