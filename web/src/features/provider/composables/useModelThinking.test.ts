import { nextTick, ref } from 'vue'
import { beforeEach, describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useModelCatalogStore } from '@/features/provider/stores/modelCatalogStore'
import type { CatalogModel } from '@/features/provider/types'
import { ladderOf, useModelThinking } from './useModelThinking'

const model = (id: string, over: Partial<CatalogModel> = {}): CatalogModel => ({
  id,
  name: id,
  description: '',
  providerPriorityEnabled: false,
  thinkingLevels: null,
  officialThinkingLevels: null,
  position: 0,
  createdAt: '',
  updatedAt: '',
  ...over,
})

describe('ladderOf', () => {
  it('is the user’s ladder, else the official one, else none', () => {
    const official = ['low', 'medium', 'high']
    expect(ladderOf(model('a', { officialThinkingLevels: official }))).toEqual(official)
    expect(
      ladderOf(model('a', { thinkingLevels: ['off', 'deep'], officialThinkingLevels: official }))
    ).toEqual(['off', 'deep'])
    expect(ladderOf(model('a'))).toEqual([])
  })
})

describe('useModelThinking', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('follows the chosen model, and its ladder as it is edited', async () => {
    const catalog = useModelCatalogStore()
    catalog.models = [
      model('gemini', { officialThinkingLevels: ['low', 'medium', 'high'] }),
      model('local', { thinkingLevels: ['off', 'high'] }),
    ]
    const chosen = ref('gemini')
    const levels = useModelThinking(() => chosen.value)
    expect(levels.value).toEqual(['low', 'medium', 'high'])
    chosen.value = 'local'
    await nextTick()
    expect(levels.value).toEqual(['off', 'high'])
    catalog.models[1]!.thinkingLevels = ['off', 'lite', 'deep']
    await nextTick()
    expect(levels.value).toEqual(['off', 'lite', 'deep'])
  })

  it('is empty for a model of no known family, unknown for one not in the list', () => {
    const catalog = useModelCatalogStore()
    catalog.models = [model('acme-1')]
    expect(useModelThinking(() => 'acme-1').value).toEqual([])
    expect(useModelThinking(() => 'not-loaded-yet').value).toBeUndefined()
    expect(useModelThinking(() => '').value).toBeUndefined()
  })
})
