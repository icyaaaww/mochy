import { beforeEach, expect, it, vi } from 'vitest'

const mockGet = vi.fn()
const mockPut = vi.fn()

vi.mock('@/shared/api/base', () => ({
  chatApiClient: {
    get: (...args: unknown[]) => mockGet(...args),
    put: (...args: unknown[]) => mockPut(...args),
  },
}))

import { fetchSearchSettings, updateSearchSettings } from './searchSettingsApi'

const answer = {
  method: 'auto',
  model: '',
  provider: '',
  fetch_method: 'auto',
  fetch_provider: '',
  keys: { brave: false, deepseek: false, exa: true, firecrawl: false, jina: false, tavily: false },
  deployment: '',
  deployment_fetch: '',
  providers: ['brave', 'deepseek', 'exa', 'firecrawl', 'tavily'],
  fetch_providers: ['deepseek', 'exa', 'firecrawl', 'jina', 'tavily'],
}

beforeEach(() => vi.clearAllMocks())

it('reads the settings from /api/tools/web-settings', async () => {
  mockGet.mockResolvedValue({ data: answer })
  await expect(fetchSearchSettings()).resolves.toEqual(answer)
  expect(mockGet).toHaveBeenCalledWith('/api/tools/web-settings')
})

it('writes the whole choice with only the keys to change, and returns what the server holds', async () => {
  const saved = { ...answer, method: 'provider', provider: 'exa' }
  mockPut.mockResolvedValue({ data: saved })
  const body = {
    method: 'provider' as const,
    model: '',
    provider: 'exa',
    fetch_method: 'provider' as const,
    fetch_provider: 'jina',
    keys: { exa: '' },
  }
  await expect(updateSearchSettings(body)).resolves.toEqual(saved)
  expect(mockPut).toHaveBeenCalledWith('/api/tools/web-settings', body)
})

it('passes a rejected save to the caller', async () => {
  mockPut.mockRejectedValue(new Error('invalid_web_settings'))
  await expect(
    updateSearchSettings({
      method: 'auto',
      model: '',
      provider: '',
      fetch_method: 'auto',
      fetch_provider: '',
    })
  ).rejects.toThrow('invalid_web_settings')
})
