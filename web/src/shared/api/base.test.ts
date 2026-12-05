import { afterEach, describe, expect, it } from 'vitest'
import type { InternalAxiosRequestConfig } from 'axios'
import { chatApiClient } from './base'
import { ApiClientError } from './errors'
import { nativeTransport, setTransport } from './transport'

// Requirement under test: a JSON call that reaches a web page instead of the API (a
// proxy's page, the dev server's SPA fallback) fails like an unreachable API, so callers
// keep their last state; every other answer passes through as before.

const answer = (body: unknown, headers: Record<string, string>, status = 200) =>
  setTransport({
    ...nativeTransport,
    adapter: async (config: InternalAxiosRequestConfig) => ({
      data: body,
      status,
      statusText: 'OK',
      headers,
      config,
    }),
  })
const page = '<!doctype html><html><body><div id="app"></div></body></html>'

afterEach(() => setTransport())

describe('chatApiClient', () => {
  it('fails a JSON call answered with a web page', async () => {
    answer(page, { 'content-type': 'text/html; charset=utf-8' })

    const failure = await chatApiClient.get('/api/channels/official').catch((e: unknown) => e)

    expect(failure).toBeInstanceOf(ApiClientError)
    expect(failure).toMatchObject({ kind: 'network', status: 200, retryable: true })
  })

  it('passes a JSON answer through', async () => {
    answer(JSON.stringify({ channels: [] }), { 'content-type': 'application/json' })

    await expect(chatApiClient.get('/api/channels/official')).resolves.toMatchObject({
      data: { channels: [] },
    })
  })

  it('passes an empty answer without a content type through', async () => {
    answer('', {}, 204)

    await expect(chatApiClient.post('/api/runs/stop')).resolves.toMatchObject({ status: 204 })
  })

  it('leaves a call with its own response type alone, as a stored HTML file read as bytes', async () => {
    const bytes = new TextEncoder().encode(page).buffer
    answer(bytes, { 'content-type': 'text/html' })

    const response = await chatApiClient.get('/api/cloud-space/files/f/content', {
      responseType: 'arraybuffer',
    })

    expect(response.data).toBe(bytes)
  })
})
