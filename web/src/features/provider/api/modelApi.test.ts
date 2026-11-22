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
  fetchModels,
  createModel,
  updateModel,
  deleteModel,
  reorderModels,
  resetModels,
  fetchModelRoute,
} from './modelApi'

// Factory for a raw snake_case API response
function apiModel(overrides: Record<string, unknown> = {}) {
  return {
    id: 'gpt-4',
    name: 'GPT-4',
    description: 'Large model',
    provider_priority_enabled: false,
    provider_priority: [
      { provider_id: 'openai', api_model_id: 'gpt-4' },
      { provider_id: 'azure', api_model_id: 'gpt-4' },
    ],
    position: 0,
    created_at: '2025-06-01T00:00:00Z',
    updated_at: '2025-06-02T12:00:00Z',
    ...overrides,
  }
}

describe('modelApi', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  describe('fetchModels', () => {
    it('maps snake_case API fields to camelCase', async () => {
      mockGet.mockResolvedValue({ data: [apiModel()] })

      const result = await fetchModels()

      expect(mockGet).toHaveBeenCalledWith('/api/v1/models')
      expect(result).toHaveLength(1)
      const m = result[0]!
      expect(m.id).toBe('gpt-4')
      expect(m.name).toBe('GPT-4')
      expect(m.description).toBe('Large model')
      expect(m.providerPriority).toEqual([
        { providerId: 'openai', apiModelId: 'gpt-4' },
        { providerId: 'azure', apiModelId: 'gpt-4' },
      ])
      expect(m.position).toBe(0)
      expect(m.createdAt).toBe('2025-06-01T00:00:00Z')
      expect(m.updatedAt).toBe('2025-06-02T12:00:00Z')
    })

    it('reads the context window, and treats 0 or a missing one as unknown', async () => {
      mockGet.mockResolvedValue({
        data: [
          apiModel({ id: 'a', context_window: 128000 }),
          apiModel({ id: 'b', context_window: 0 }),
          apiModel({ id: 'c' }),
        ],
      })

      const result = await fetchModels()

      expect(result.map((m) => m.contextWindow)).toEqual([128000, undefined, undefined])
    })

    it('handles empty response array', async () => {
      mockGet.mockResolvedValue({ data: [] })

      const result = await fetchModels()

      expect(result).toEqual([])
    })

    it('maps multiple models', async () => {
      mockGet.mockResolvedValue({
        data: [apiModel({ id: 'a', provider_priority: undefined }), apiModel({ id: 'b' })],
      })

      const result = await fetchModels()

      expect(result).toHaveLength(2)
      expect(result[0]!.providerPriority).toBeUndefined()
      expect(result[1]!.id).toBe('b')
    })
  })

  describe('createModel', () => {
    it('sends the request body and maps the response', async () => {
      const req = {
        id: 'new-model',
        name: 'New',
        description: 'Desc',
        provider_priority: [{ provider_id: 'p1', api_model_id: 'mid' }],
      }
      mockPost.mockResolvedValue({ data: apiModel({ id: 'new-model', name: 'New' }) })

      const result = await createModel(req)

      expect(mockPost).toHaveBeenCalledWith('/api/v1/models', req)
      expect(result.id).toBe('new-model')
      expect(result.createdAt).toBe('2025-06-01T00:00:00Z')
      expect(result.updatedAt).toBe('2025-06-02T12:00:00Z')
    })

    it('works without optional fields', async () => {
      const req = { id: 'minimal', name: 'Minimal' }
      mockPost.mockResolvedValue({
        data: apiModel({ id: 'minimal', name: 'Minimal', provider_priority: undefined }),
      })

      const result = await createModel(req)

      expect(result.providerPriority).toBeUndefined()
    })
  })

  describe('updateModel', () => {
    it('sends the context window, 0 to clear it, and leaves it out when unchanged', async () => {
      mockPut.mockResolvedValue({ data: apiModel() })

      await updateModel('gpt-4', { context_window: 200000 })
      await updateModel('gpt-4', { context_window: 0 })
      await updateModel('gpt-4', { name: 'Only name' })

      expect(mockPut.mock.calls.map(([, body]) => body.context_window)).toEqual([
        200000,
        0,
        undefined,
      ])
    })

    it('encodes the model ID in the URL', async () => {
      const rawId = 'gpt-4/turbo'
      mockPut.mockResolvedValue({ data: apiModel({ id: rawId }) })

      await updateModel(rawId, { name: 'Updated' })

      expect(mockPut).toHaveBeenCalledWith(
        `/api/v1/models/${encodeURIComponent(rawId)}`,
        expect.objectContaining({ name: 'Updated' })
      )
    })

    it('maps the response to camelCase', async () => {
      mockPut.mockResolvedValue({ data: apiModel({ name: 'Renamed' }) })

      const result = await updateModel('gpt-4', { name: 'Renamed', description: 'New desc' })

      expect(result.name).toBe('Renamed')
      expect(result.createdAt).toBe('2025-06-01T00:00:00Z')
    })

    it('sends provider_priority in the request', async () => {
      mockPut.mockResolvedValue({ data: apiModel() })

      const priority = [
        { providerId: 'azure', apiModelId: 'gpt-4' },
        { providerId: 'openai', apiModelId: 'gpt-4' },
      ]
      await updateModel('gpt-4', { provider_priority: priority })

      expect(mockPut).toHaveBeenCalledWith('/api/v1/models/gpt-4', {
        provider_priority: [
          { provider_id: 'azure', api_model_id: 'gpt-4' },
          { provider_id: 'openai', api_model_id: 'gpt-4' },
        ],
      })
    })
  })

  describe('deleteModel', () => {
    it('calls the correct endpoint with encoded ID', async () => {
      mockDelete.mockResolvedValue({})

      await deleteModel('model/special')

      expect(mockDelete).toHaveBeenCalledWith(
        `/api/v1/models/${encodeURIComponent('model/special')}`
      )
    })

    it('returns void', async () => {
      mockDelete.mockResolvedValue({})

      const result = await deleteModel('gpt-4')

      expect(result).toBeUndefined()
    })
  })

  describe('reorderModels', () => {
    it('sends ids array in the request body', async () => {
      mockPost.mockResolvedValue({})

      await reorderModels(['c', 'a', 'b'])

      expect(mockPost).toHaveBeenCalledWith('/api/v1/models/reorder', { ids: ['c', 'a', 'b'] })
    })

    it('sends empty array', async () => {
      mockPost.mockResolvedValue({})

      await reorderModels([])

      expect(mockPost).toHaveBeenCalledWith('/api/v1/models/reorder', { ids: [] })
    })
  })

  describe('resetModels', () => {
    it('maps the response array to camelCase', async () => {
      mockPost.mockResolvedValue({
        data: [
          apiModel({ id: 'default-1', position: 0 }),
          apiModel({ id: 'default-2', position: 1 }),
        ],
      })

      const result = await resetModels()

      expect(mockPost).toHaveBeenCalledWith('/api/v1/models/reset')
      expect(result).toHaveLength(2)
      expect(result[0]!.id).toBe('default-1')
      expect(result[0]!.createdAt).toBe('2025-06-01T00:00:00Z')
      expect(result[1]!.position).toBe(1)
    })

    it('handles empty reset response', async () => {
      mockPost.mockResolvedValue({ data: [] })

      const result = await resetModels()

      expect(result).toEqual([])
    })
  })

  describe('fetchModelRoute', () => {
    it('omits session_id when not provided and maps hops without sticky', async () => {
      mockGet.mockResolvedValue({
        data: {
          hops: [
            {
              provider_id: 'p1',
              provider_name: 'Primary',
              execution_mode: 'server',
              available: true,
            },
          ],
        },
      })

      const hops = await fetchModelRoute('claude', {
        clientExecutorId: 'exec-1',
        clientInstanceId: 'tab-1',
      })

      expect(mockGet).toHaveBeenCalledWith('/api/v1/models/claude/route', {
        params: {
          client_executor_id: 'exec-1',
          client_instance_id: 'tab-1',
        },
      })
      expect(hops).toEqual([
        {
          providerId: 'p1',
          providerName: 'Primary',
          executionMode: 'server',
          available: true,
          reason: undefined,
        },
      ])
      expect(hops[0]).not.toHaveProperty('sticky')
      expect(hops[0]).not.toHaveProperty('stickyExpiresInMs')
    })

    it('sends session_id query param and maps sticky flag and positive sticky_expires_in_ms', async () => {
      mockGet.mockResolvedValue({
        data: {
          hops: [
            {
              provider_id: 'p2',
              provider_name: 'Fallback',
              execution_mode: 'server',
              available: true,
              sticky: true,
              sticky_expires_in_ms: 45_000,
            },
            {
              provider_id: 'p1',
              provider_name: 'Primary',
              execution_mode: 'server',
              available: true,
              sticky_expires_in_ms: 0,
            },
          ],
        },
      })

      const hops = await fetchModelRoute(
        'claude',
        { clientExecutorId: 'exec-1', clientInstanceId: 'tab-1' },
        'sess-42'
      )

      expect(mockGet).toHaveBeenCalledWith('/api/v1/models/claude/route', {
        params: {
          client_executor_id: 'exec-1',
          client_instance_id: 'tab-1',
          session_id: 'sess-42',
        },
      })
      expect(hops[0]).toMatchObject({ providerId: 'p2', sticky: true, stickyExpiresInMs: 45_000 })
      expect(hops[1]).not.toHaveProperty('stickyExpiresInMs')
    })
  })
})
