import { computed } from 'vue'
import { useModelCatalogStore } from '@/features/provider/stores/modelCatalogStore'
import type { CatalogModel } from '@/features/provider/types'

/** The ladder a request for the model chooses from: the user's own, else the official one. */
export const ladderOf = (m: Pick<CatalogModel, 'thinkingLevels' | 'officialThinkingLevels'>) =>
  m.thinkingLevels ?? m.officialThinkingLevels ?? []

/**
 * The thinking levels the chosen model takes, least first, as its model list entry holds
 * them: the user's ladder, else the family's official one; empty for a model with neither.
 * Undefined while the model is not in the list (it may still be loading), when every
 * level is offered and the backend moves a request to the nearest one it takes.
 */
export function useModelThinking(model: () => string) {
  const catalog = useModelCatalogStore()
  return computed(() => {
    const m = catalog.getModelById(model())
    return m ? ladderOf(m) : undefined
  })
}
