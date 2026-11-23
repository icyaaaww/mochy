import { beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/shared/api/base', () => ({ chatApiClient: api }))

const prefs = await import('./preferencesApi')

beforeEach(() => {
  vi.clearAllMocks()
})

describe('preferencesApi', () => {
  it('reads all three native endpoints in parallel for wildcard topic', async () => {
    api.get.mockImplementation(async (url: string) => {
      if (url === '/api/memory/settings') return { data: { enabled: true } }
      if (url === '/api/experience/consent') return { data: { enabled: true } }
      if (url === '/api/model/settings') return { data: { manual_channel_switch: false } }
      throw new Error(`unexpected url ${url}`)
    })

    await expect(prefs.getPreferences()).resolves.toEqual({
      memory_enabled: true,
      experience_improvement_enabled: true,
      manual_channel_switch: false,
    })
    expect(api.get).toHaveBeenCalledWith('/api/memory/settings')
    expect(api.get).toHaveBeenCalledWith('/api/experience/consent')
    expect(api.get).toHaveBeenCalledWith('/api/model/settings')
  })

  it('preserves consent safety on partial failure by omitting failed domains', async () => {
    api.get.mockImplementation(async (url: string) => {
      if (url === '/api/memory/settings') return { data: { enabled: true } }
      if (url === '/api/experience/consent') throw new Error('consent unavailable')
      if (url === '/api/model/settings') return { data: { manual_channel_switch: true } }
      throw new Error(`unexpected url ${url}`)
    })

    const result = await prefs.getPreferences('*')
    expect(result).toEqual({
      memory_enabled: true,
      manual_channel_switch: true,
    })
    expect('experience_improvement_enabled' in result).toBe(false)
  })

  it('rejects when all three endpoints fail', async () => {
    api.get.mockRejectedValue(new Error('offline'))
    await expect(prefs.getPreferences('*')).rejects.toThrow('offline')
  })

  it('rejects non-boolean payloads rather than fabricating false', async () => {
    api.get.mockResolvedValue({ data: {} })
    await expect(prefs.getExperienceConsent()).rejects.toThrow('must be a boolean')
    await expect(prefs.getMemorySettings()).rejects.toThrow('must be a boolean')
    await expect(prefs.getModelSettings()).rejects.toThrow('must be a boolean')
  })

  it('reads a single topic from only its owner endpoint', async () => {
    api.get.mockResolvedValueOnce({ data: { enabled: true } })
    await expect(prefs.getPreferences('memory')).resolves.toEqual({ memory_enabled: true })
    expect(api.get).toHaveBeenLastCalledWith('/api/memory/settings')

    api.get.mockResolvedValueOnce({ data: { enabled: false } })
    await expect(prefs.getPreferences('capture')).resolves.toEqual({
      experience_improvement_enabled: false,
    })
    expect(api.get).toHaveBeenLastCalledWith('/api/experience/consent')

    api.get.mockResolvedValueOnce({ data: { manual_channel_switch: true } })
    await expect(prefs.getPreferences('model')).resolves.toEqual({
      manual_channel_switch: true,
    })
    expect(api.get).toHaveBeenLastCalledWith('/api/model/settings')
  })

  it('writes each switch directly to its owner endpoint', async () => {
    api.put.mockResolvedValueOnce({ data: { enabled: true } })
    await expect(prefs.updatePreferences({ memory_enabled: true })).resolves.toEqual({
      memory_enabled: true,
    })
    expect(api.put).toHaveBeenLastCalledWith('/api/memory/settings', { enabled: true })

    api.put.mockResolvedValueOnce({ data: { enabled: true } })
    await expect(
      prefs.updatePreferences({ experience_improvement_enabled: true })
    ).resolves.toEqual({ experience_improvement_enabled: true })
    expect(api.put).toHaveBeenLastCalledWith('/api/experience/consent', { enabled: true })

    api.put.mockResolvedValueOnce({ data: { manual_channel_switch: true } })
    await expect(prefs.updatePreferences({ manual_channel_switch: true })).resolves.toEqual({
      manual_channel_switch: true,
    })
    expect(api.put).toHaveBeenLastCalledWith('/api/model/settings', {
      manual_channel_switch: true,
    })
  })
})
