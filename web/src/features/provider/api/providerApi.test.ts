import { beforeEach, describe, expect, it, vi } from 'vitest'

// Mock chatApiClient before importing the module under test
const mockGet = vi.fn()
const mockPost = vi.fn()
const mockPut = vi.fn()
const mockDelete = vi.fn()

vi.mock('@/shared/api/base', () => ({
  chatApiClient: {
    get: (...args: unknown[]) => mockGet(...args),
    post: (...args: unknown[]) => mockPost(...args),
    put: (...args: unknown[]) => mockPut(...args),
    delete: (...args: unknown[]) => mockDelete(...args),
  },
}))

import {
  fetchProviders,
  createProvider,
  updateProvider,
  deleteProvider,
  reorderProviders,
  resetProviders,
  addBinding,
  updateBinding,
  deleteBinding,
  fetchRequestFormats,
  fetchOfficialChannels,
} from './providerApi'

// Factory for a raw snake_case API binding
function apiBinding(overrides: Record<string, unknown> = {}) {
  return {
    model_id: 'gpt-4',
    override_api_id: undefined,
    supported_formats: ['OpenAI'],
    ...overrides,
  }
}

// Factory for a raw snake_case API provider
function apiProvider(overrides: Record<string, unknown> = {}) {
  return {
    id: 'prov-1',
    name: 'OpenAI',
    enabled: true,
    execution_mode: 'server',
    base_url: 'https://api.openai.com/v1',
    has_api_key: true,
    supported_formats: ['OpenAI'],
    endpoints: {},
    bindings: [apiBinding()],
    position: 0,
    created_at: '2025-06-01T00:00:00Z',
    updated_at: '2025-06-02T12:00:00Z',
    ...overrides,
  }
}

describe('providerApi', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  describe('fetchProviders', () => {
    it('maps snake_case provider fields to camelCase', async () => {
      mockGet.mockResolvedValue({ data: [apiProvider()] })

      const result = await fetchProviders()

      expect(mockGet).toHaveBeenCalledWith('/api/v1/providers')
      expect(result).toHaveLength(1)
      const p = result[0]!
      expect(p.id).toBe('prov-1')
      expect(p.name).toBe('OpenAI')
      expect(p.enabled).toBe(true)
      expect(p.executionMode).toBe('server')
      expect(p.baseUrl).toBe('https://api.openai.com/v1')
      expect(p.hasApiKey).toBe(true)
      expect(p.supportedFormats).toEqual(['OpenAI'])
      expect(p.endpoints).toEqual({})
      expect(p.position).toBe(0)
      expect(p.createdAt).toBe('2025-06-01T00:00:00Z')
      expect(p.updatedAt).toBe('2025-06-02T12:00:00Z')
    })

    it('defaults legacy responses to server execution and maps client execution', async () => {
      mockGet.mockResolvedValue({
        data: [
          apiProvider({ execution_mode: undefined }),
          apiProvider({ execution_mode: 'client' }),
        ],
      })

      const result = await fetchProviders()

      expect(result.map((provider) => provider.executionMode)).toEqual(['server', 'client'])
    })

    it('maps the computer a machine provider is bound to', async () => {
      mockGet.mockResolvedValue({
        data: [
          apiProvider({ execution_mode: 'machine', machine_id: 'm-1' }),
          apiProvider({ execution_mode: 'server', machine_id: '' }),
        ],
      })

      const [bound, server] = await fetchProviders()

      expect(bound).toMatchObject({ executionMode: 'machine', machineId: 'm-1' })
      expect(server!.machineId).toBe('')
    })

    it('maps inline images, defaulting older responses to off', async () => {
      mockGet.mockResolvedValue({
        data: [apiProvider({ inline_images: true }), apiProvider({ inline_images: undefined })],
      })

      const result = await fetchProviders()

      expect(result.map((p) => p.inlineImages)).toEqual([true, false])
    })

    it('maps nested binding fields to camelCase', async () => {
      mockGet.mockResolvedValue({
        data: [
          apiProvider({
            bindings: [
              apiBinding({
                model_id: 'claude-3',
                override_api_id: 'custom-id',
                supported_formats: ['Anthropic', 'OpenAI'],
              }),
            ],
          }),
        ],
      })

      const result = await fetchProviders()
      const binding = result[0]!.bindings[0]!

      expect(binding.modelId).toBe('claude-3')
      expect(binding.overrideApiId).toBe('custom-id')
      expect(binding.supportedFormats).toEqual(['Anthropic', 'OpenAI'])
    })

    it('handles null bindings array gracefully', async () => {
      mockGet.mockResolvedValue({
        data: [apiProvider({ bindings: null })],
      })

      const result = await fetchProviders()

      expect(result[0]!.bindings).toEqual([])
    })

    it('handles empty provider list', async () => {
      mockGet.mockResolvedValue({ data: [] })

      const result = await fetchProviders()

      expect(result).toEqual([])
    })

    it('handles provider with empty bindings', async () => {
      mockGet.mockResolvedValue({ data: [apiProvider({ bindings: [] })] })

      const result = await fetchProviders()

      expect(result[0]!.bindings).toEqual([])
    })
  })

  describe('createProvider', () => {
    it('sends the request body and maps the response', async () => {
      const req = {
        id: 'new-prov',
        name: 'Custom',
        enabled: true,
        execution_mode: 'client' as const,
        base_url: 'https://custom.ai/v1',
        api_key: 'sk-123',
        supported_formats: ['OpenAI'],
      }
      mockPost.mockResolvedValue({
        data: apiProvider({ id: 'new-prov', name: 'Custom', base_url: 'https://custom.ai/v1' }),
      })

      const result = await createProvider(req)

      expect(mockPost).toHaveBeenCalledWith('/api/v1/providers', req)
      expect(result.id).toBe('new-prov')
      expect(result.baseUrl).toBe('https://custom.ai/v1')
      expect(result.createdAt).toBe('2025-06-01T00:00:00Z')
    })
  })

  describe('updateProvider', () => {
    it('sends partial update with encoded ID', async () => {
      const id = 'prov/special'
      mockPut.mockResolvedValue({ data: apiProvider({ id, name: 'Renamed' }) })

      const result = await updateProvider(id, { name: 'Renamed' })

      expect(mockPut).toHaveBeenCalledWith(`/api/v1/providers/${encodeURIComponent(id)}`, {
        name: 'Renamed',
      })
      expect(result.name).toBe('Renamed')
    })

    it('sends base_url and api_key fields', async () => {
      mockPut.mockResolvedValue({ data: apiProvider() })

      await updateProvider('prov-1', {
        base_url: 'https://new.api.com',
        api_key: 'sk-new',
        execution_mode: 'client',
        supported_formats: ['Anthropic'],
      })

      expect(mockPut).toHaveBeenCalledWith('/api/v1/providers/prov-1', {
        base_url: 'https://new.api.com',
        api_key: 'sk-new',
        execution_mode: 'client',
        supported_formats: ['Anthropic'],
      })
    })

    it('handles enabled-only update', async () => {
      mockPut.mockResolvedValue({ data: apiProvider({ enabled: false }) })

      const result = await updateProvider('prov-1', { enabled: false })

      expect(mockPut).toHaveBeenCalledWith('/api/v1/providers/prov-1', { enabled: false })
      expect(result.enabled).toBe(false)
    })
  })

  describe('deleteProvider', () => {
    it('calls the correct endpoint with encoded ID', async () => {
      mockDelete.mockResolvedValue({})

      await deleteProvider('prov/x')

      expect(mockDelete).toHaveBeenCalledWith(`/api/v1/providers/${encodeURIComponent('prov/x')}`)
    })

    it('returns void', async () => {
      mockDelete.mockResolvedValue({})

      const result = await deleteProvider('prov-1')

      expect(result).toBeUndefined()
    })
  })

  describe('reorderProviders', () => {
    it('sends ids array', async () => {
      mockPost.mockResolvedValue({})

      await reorderProviders(['c', 'a', 'b'])

      expect(mockPost).toHaveBeenCalledWith('/api/v1/providers/reorder', { ids: ['c', 'a', 'b'] })
    })
  })

  describe('fetchOfficialChannels', () => {
    it('gets the official endpoint and returns its channels', async () => {
      const channel = {
        id: 'managed:official',
        name: '官方渠道',
        label: '官方',
        models: ['deepseek-v4.1-flash'],
        balance: 8.42,
        position: null,
      }
      mockGet.mockResolvedValue({ data: { channels: [channel] } })

      const result = await fetchOfficialChannels()

      expect(mockGet).toHaveBeenCalledWith('/api/v1/providers/official')
      expect(result).toEqual([channel])
    })

    it('returns an empty list when none is configured', async () => {
      mockGet.mockResolvedValue({ data: { channels: [] } })

      expect(await fetchOfficialChannels()).toEqual([])
    })
  })

  describe('resetProviders', () => {
    it('maps response array to camelCase', async () => {
      mockPost.mockResolvedValue({
        data: [apiProvider({ id: 'd1' }), apiProvider({ id: 'd2' })],
      })

      const result = await resetProviders()

      expect(mockPost).toHaveBeenCalledWith('/api/v1/providers/reset')
      expect(result).toHaveLength(2)
      expect(result[0]!.id).toBe('d1')
      expect(result[1]!.id).toBe('d2')
    })
  })

  describe('fetchRequestFormats', () => {
    it('returns the formats array from the response', async () => {
      mockGet.mockResolvedValue({ data: { formats: ['OpenAI', 'Anthropic', 'Google'] } })

      const result = await fetchRequestFormats()

      expect(mockGet).toHaveBeenCalledWith('/api/v1/request-formats')
      expect(result).toEqual(['OpenAI', 'Anthropic', 'Google'])
    })

    it('handles empty formats', async () => {
      mockGet.mockResolvedValue({ data: { formats: [] } })

      const result = await fetchRequestFormats()

      expect(result).toEqual([])
    })
  })

  // --- Binding CRUD ---

  describe('addBinding', () => {
    it('calls the correct URL with encoded provider ID', async () => {
      mockPost.mockResolvedValue({})
      const req = { model_id: 'gpt-4', override_api_id: 'custom', supported_formats: ['OpenAI'] }

      await addBinding('prov/1', req)

      expect(mockPost).toHaveBeenCalledWith(
        `/api/v1/providers/${encodeURIComponent('prov/1')}/bindings`,
        req
      )
    })

    it('works without optional override_api_id', async () => {
      mockPost.mockResolvedValue({})
      const req = { model_id: 'gpt-4' }

      await addBinding('prov-1', req)

      expect(mockPost).toHaveBeenCalledWith('/api/v1/providers/prov-1/bindings', req)
    })
  })

  describe('updateBinding', () => {
    it('calls the correct URL with encoded provider and model IDs and override query param', async () => {
      mockPut.mockResolvedValue({})
      const req = { supported_formats: ['Anthropic'] }

      await updateBinding('prov/1', 'model/2', 'new-id', req)

      expect(mockPut).toHaveBeenCalledWith(
        `/api/v1/providers/${encodeURIComponent('prov/1')}/bindings/${encodeURIComponent('model/2')}?override_api_id=new-id`,
        req
      )
    })

    it('sends partial updates without override_api_id query param', async () => {
      mockPut.mockResolvedValue({})

      await updateBinding('prov-1', 'gpt-4', '', { supported_formats: ['OpenAI'] })

      expect(mockPut).toHaveBeenCalledWith('/api/v1/providers/prov-1/bindings/gpt-4', {
        supported_formats: ['OpenAI'],
      })
    })
  })

  describe('deleteBinding', () => {
    it('calls the correct URL with encoded IDs', async () => {
      mockDelete.mockResolvedValue({})

      await deleteBinding('prov/1', 'model/2')

      expect(mockDelete).toHaveBeenCalledWith(
        `/api/v1/providers/${encodeURIComponent('prov/1')}/bindings/${encodeURIComponent('model/2')}`
      )
    })

    it('returns void', async () => {
      mockDelete.mockResolvedValue({})

      const result = await deleteBinding('prov-1', 'gpt-4')

      expect(result).toBeUndefined()
    })
  })
})
