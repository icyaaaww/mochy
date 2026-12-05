import { beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/shared/api/base', () => ({ chatApiClient: api }))

import { fetchCapabilities } from './capabilitiesApi'

describe('capabilitiesApi', () => {
  beforeEach(() => {
    api.get.mockReset()
  })

  it('fetches GET /api/capabilities and parses desktop flags with cloud_space disabled', async () => {
    api.get.mockResolvedValue({
      data: {
        form: 'desktop',
        identity: 'local',
        sandboxes: [],
        web_search: true,
        blob_public_url: false,
        cloud_space: false,
      },
    })

    const caps = await fetchCapabilities()
    expect(api.get).toHaveBeenCalledWith('/api/capabilities', {
      signal: undefined,
      withCredentials: false,
    })
    expect(caps).toEqual({
      form: 'desktop',
      identity: 'local',
      sandboxes: [],
      webSearch: true,
      blobPublicUrl: false,
      cloudSpace: false,
      memory: false,
    })
  })

  it('parses cloud deployment flags with cloud_space and sandboxes enabled', async () => {
    const controller = new AbortController()
    api.get.mockResolvedValue({
      data: {
        form: 'cloud',
        identity: 'oidc',
        sandboxes: ['docker'],
        web_search: false,
        blob_public_url: true,
        cloud_space: true,
        memory: true,
      },
    })

    const caps = await fetchCapabilities(controller.signal)
    expect(api.get).toHaveBeenCalledWith('/api/capabilities', {
      signal: controller.signal,
      withCredentials: false,
    })
    expect(caps).toEqual({
      form: 'cloud',
      identity: 'oidc',
      sandboxes: ['docker'],
      webSearch: false,
      blobPublicUrl: true,
      cloudSpace: true,
      memory: true,
    })
  })

  it('defaults cloudSpace to true when an older server omits cloud_space', async () => {
    api.get.mockResolvedValue({
      data: {
        form: 'single',
        sandboxes: ['docker', 123],
      },
    })

    const caps = await fetchCapabilities()
    expect(caps.cloudSpace).toBe(true)
    expect(caps.sandboxes).toEqual(['docker'])
    expect(caps.webSearch).toBe(false)
    // Without the flag memory is not known to run: nothing reads its sections.
    expect(caps.memory).toBe(false)
  })
})
