import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import type { DeploymentCapabilities } from '@/shared/api/capabilitiesApi'

const fetchCapabilities = vi.hoisted(() => vi.fn<() => Promise<DeploymentCapabilities>>())
vi.mock('@/shared/api/capabilitiesApi', () => ({ fetchCapabilities }))

import { useCapabilitiesStore } from './capabilitiesStore'

describe('useCapabilitiesStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    fetchCapabilities.mockReset()
  })

  it('defaults cloudSpace and sandboxes to hidden before load to avoid flashing on desktop', () => {
    const store = useCapabilitiesStore()
    expect(store.cloudSpace).toBe(false)
    expect(store.sandboxes).toEqual([])
    expect(store.loaded).toBe(false)
  })

  it('populates capabilities from GET /capabilities and deduplicates subsequent loads', async () => {
    fetchCapabilities.mockResolvedValue({
      form: 'cloud',
      identity: 'oidc',
      sandboxes: ['docker'],
      webSearch: true,
      blobPublicUrl: true,
      cloudSpace: true,
    })

    const store = useCapabilitiesStore()
    await Promise.all([store.load(), store.load()])
    expect(fetchCapabilities).toHaveBeenCalledTimes(1)
    expect(store.cloudSpace).toBe(true)
    expect(store.sandboxes).toEqual(['docker'])
    expect(store.loaded).toBe(true)

    await store.load()
    expect(fetchCapabilities).toHaveBeenCalledTimes(1)

    fetchCapabilities.mockResolvedValue({
      form: 'desktop',
      identity: 'local',
      sandboxes: [],
      webSearch: false,
      blobPublicUrl: false,
      cloudSpace: false,
    })
    await store.load(true)
    expect(fetchCapabilities).toHaveBeenCalledTimes(2)
    expect(store.cloudSpace).toBe(false)
    expect(store.sandboxes).toEqual([])
  })

  it('handles fetch errors without throwing and retries on a subsequent load', async () => {
    fetchCapabilities.mockRejectedValueOnce(new Error('network down'))

    const store = useCapabilitiesStore()
    await expect(store.load()).resolves.toBeUndefined()
    expect(store.cloudSpace).toBe(false)
    expect(store.sandboxes).toEqual([])
    expect(store.loaded).toBe(false)

    fetchCapabilities.mockResolvedValueOnce({
      form: 'cloud',
      identity: 'oidc',
      sandboxes: ['docker'],
      webSearch: true,
      blobPublicUrl: true,
      cloudSpace: true,
    })
    await store.load()
    expect(fetchCapabilities).toHaveBeenCalledTimes(2)
    expect(store.cloudSpace).toBe(true)
    expect(store.sandboxes).toEqual(['docker'])
    expect(store.loaded).toBe(true)
  })
})
