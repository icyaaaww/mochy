import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

// Mock the API layers so the stores don't hit a real backend
vi.mock('@/features/provider/api/modelApi', () => ({
  fetchModels: vi.fn(async () => []),
  createModel: vi.fn(async (req: { id: string; name: string; description?: string }) => ({
    id: req.id,
    name: req.name,
    description: req.description ?? '',
    providerPriorityEnabled: false,
    position: 0,
    createdAt: '2025-01-01T00:00:00Z',
    updatedAt: '2025-01-01T00:00:00Z',
  })),
  updateModel: vi.fn(
    async (
      id: string,
      req: {
        name?: string
        description?: string
        provider_priority_enabled?: boolean
        provider_priority?: string[]
      }
    ) => ({
      id,
      name: req.name ?? '',
      description: req.description ?? '',
      providerPriorityEnabled: req.provider_priority_enabled ?? false,
      providerPriority: req.provider_priority,
      position: 0,
      createdAt: '2025-01-01T00:00:00Z',
      updatedAt: '2025-01-01T00:00:00Z',
    })
  ),
  deleteModel: vi.fn(async () => undefined),
  reorderModels: vi.fn(async () => undefined),
  resetModels: vi.fn(async () => []),
}))

vi.mock('@/features/provider/api/providerApi', () => ({
  fetchProviders: vi.fn(async () => []),
  createProvider: vi.fn(),
  updateProvider: vi.fn(),
  deleteProvider: vi.fn(async () => undefined),
  reorderProviders: vi.fn(async () => undefined),
  resetProviders: vi.fn(async () => []),
  addBinding: vi.fn(async () => undefined),
  updateBinding: vi.fn(async () => undefined),
  deleteBinding: vi.fn(async () => undefined),
  fetchRequestFormats: vi.fn(async () => []),
  fetchOfficialChannels: vi.fn(async () => []),
}))

import { useModelManagement } from './useModelManagement'
import { useModelCatalogStore } from '@/features/provider/stores/modelCatalogStore'

describe('useModelManagement', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  describe('models computed', () => {
    it('maps CatalogModel to Model', async () => {
      const catalogStore = useModelCatalogStore()
      await catalogStore.addModel('gpt-4', { name: 'GPT-4', description: 'A large model' })

      const { models } = useModelManagement()

      expect(models.value).toHaveLength(1)
      const m = models.value[0]!
      expect(m.id).toBe('gpt-4')
      expect(m.name).toBe('GPT-4')
      expect(m.description).toBe('A large model')
    })

    it('carries the context window from the catalog', () => {
      const catalogStore = useModelCatalogStore()
      catalogStore.models = [
        {
          id: 'windowed',
          name: 'W',
          description: '',
          providerPriorityEnabled: false,
          contextWindow: 200000,
          thinkingLevels: null,
          officialThinkingLevels: null,
          position: 0,
          createdAt: '',
          updatedAt: '',
        },
      ]

      const { models } = useModelManagement()

      expect(models.value[0]!.contextWindow).toBe(200000)
    })

    it('returns empty array when catalog is empty', () => {
      const { models } = useModelManagement()

      expect(models.value).toEqual([])
    })

    it('reacts to catalog changes', async () => {
      const catalogStore = useModelCatalogStore()
      const { models } = useModelManagement()

      expect(models.value).toHaveLength(0)

      await catalogStore.addModel('m1', { name: 'Model 1', description: '' })
      expect(models.value).toHaveLength(1)

      await catalogStore.addModel('m2', { name: 'Model 2', description: '' })
      expect(models.value).toHaveLength(2)
    })
  })

  describe('getModelById', () => {
    it('returns the model when it exists', async () => {
      const catalogStore = useModelCatalogStore()
      await catalogStore.addModel('find-me', { name: 'Found', description: 'Desc' })
      const { getModelById } = useModelManagement()

      const m = getModelById('find-me')

      expect(m?.id).toBe('find-me')
    })

    it('returns undefined when not found', () => {
      const { getModelById } = useModelManagement()

      expect(getModelById('ghost')).toBeUndefined()
    })
  })
})
