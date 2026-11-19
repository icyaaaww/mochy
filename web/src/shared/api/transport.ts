import axios, { type AxiosAdapter } from 'axios'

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

export const transportFetch: typeof fetch = (input, init) => current().fetch(input, init)
export const transportAdapter: AxiosAdapter = (config) => current().adapter(config)
