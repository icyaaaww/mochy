import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'
import { useModelCatalogStore } from '@/features/provider/stores/modelCatalogStore'
import { useModelManagement } from './useModelManagement'

describe('useModelManagement', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('exposes catalogId and resolves both model keys and catalog IDs reactively', () => {
    const catalog = useModelCatalogStore()
    catalog.models = [
      {
        id: 'claude-sonnet',
        catalogId: 'mdl_123',
        name: 'Claude Sonnet',
        description: 'Fast',
        contextWindow: 200_000,
      },
    ] as typeof catalog.models

    const { models, getModelById, resolveModelKey } = useModelManagement()
    expect(models.value).toEqual([
      {
        id: 'claude-sonnet',
        catalogId: 'mdl_123',
        name: 'Claude Sonnet',
        description: 'Fast',
        contextWindow: 200_000,
      },
    ])
    expect(getModelById('claude-sonnet')?.name).toBe('Claude Sonnet')
    expect(getModelById('mdl_123')?.id).toBe('claude-sonnet')
    expect(getModelById('')).toBeUndefined()
    expect(resolveModelKey('mdl_123')).toBe('claude-sonnet')
    expect(resolveModelKey('unknown-model')).toBe('unknown-model')
    expect(resolveModelKey(undefined)).toBeUndefined()
  })
})
