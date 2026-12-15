import axios, { type AxiosAdapter, type AxiosProgressEvent } from 'axios'

// The single application I/O seam. Every fetch (SSE included) and both axios
// clients go through it. Request policy, stream decoding, adapters and all
// chat state stay shared; only the implementation below this line differs.
export interface Transport {
  fetch: typeof fetch
  adapter: AxiosAdapter
}
export type TransportDecorator = (inner: Transport) => Transport

// Lazy so tests that stub the global fetch / axios defaults keep working.
export const nativeTransport: Transport = {
  fetch: (input, init) => fetch(input, init),
  adapter: (config) => axios.getAdapter(axios.defaults.adapter)(config),
}

let implementation: Transport = nativeTransport
const decorators: TransportDecorator[] = []
let composed: Transport | undefined

function current(): Transport {
  // Decorators always wrap whichever implementation is active, so install order
  // between replay/fixture implementations and recording does not matter.
  return (composed ??= decorators.reduce((inner, decorate) => decorate(inner), implementation))
}

/** Replace the implementation under the seam (replay, fixtures, replay-instance forwarding). */
export function setTransport(next?: Transport): void {
  implementation = next ?? nativeTransport
  composed = undefined
}

/** Wrap the seam (recording). Returns a disposer. */
export function decorateTransport(decorator: TransportDecorator): () => void {
  decorators.push(decorator)
  composed = undefined
  return () => {
    const index = decorators.indexOf(decorator)
    if (index >= 0) decorators.splice(index, 1)
    composed = undefined
  }
}

// Idle-timeout reset callbacks keyed by the request's inner AbortSignal.
type ProgressListener = (upload?: AxiosProgressEvent) => void
const progressListeners = new WeakMap<AbortSignal, ProgressListener>()

/** Register an idle-timeout reset callback for a request's inner AbortSignal. */
export function registerRequestProgress(signal: AbortSignal, touch: ProgressListener): () => void {
  progressListeners.set(signal, touch)
  return () => {
    if (progressListeners.get(signal) === touch) {
      progressListeners.delete(signal)
    }
  }
}

/** Reset the idle timeout associated with `signal`, if any. */
export function touchRequestProgress(signal?: AbortSignal | null): void {
  if (!signal) return
  progressListeners.get(signal)?.()
}

export const transportFetch: typeof fetch = async (input, init) => {
  const signal = init?.signal ?? (input instanceof Request ? input.signal : undefined)
  const response = await current().fetch(input, init)
  touchRequestProgress(signal)
  return response
}

export const transportAdapter: AxiosAdapter = (config) => {
  const signal = config.signal as AbortSignal | undefined
  if (!signal || !progressListeners.has(signal)) {
    return current().adapter(config)
  }
  const onDownloadProgress = config.onDownloadProgress
  const onUploadProgress = config.onUploadProgress
  return current().adapter({
    ...config,
    onDownloadProgress: (progressEvent) => {
      touchRequestProgress(signal)
      onDownloadProgress?.(progressEvent)
    },
    // Upload progress counts toward the idle timeout whether or not the caller
    // watches it. Only a request with a body gets the listener: on XHR an
    // upload listener makes even a simple cross-origin GET preflight.
    ...(config.data !== undefined
      ? {
          onUploadProgress: (progressEvent) => {
            // A throttled callback may arrive after abort or after the next route took over.
            const touch = progressListeners.get(signal)
            if (!touch || signal.aborted) return
            touch(progressEvent)
            onUploadProgress?.(progressEvent)
          },
        }
      : {}),
  })
}
