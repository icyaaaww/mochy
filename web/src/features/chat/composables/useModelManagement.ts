import { computed } from 'vue'
import { useModelCatalogStore } from '@/features/provider/stores/modelCatalogStore'

export interface Model {
  id: string
  name: string
  description: string
  /** Context window in tokens, unset when unknown. */
  contextWindow?: number
}

export function useModelManagement() {
  const catalogStore = useModelCatalogStore()

  const models = computed<Model[]>(() =>
    catalogStore.models.map((cm) => ({
      id: cm.id,
      name: cm.name,
      description: cm.description,
      contextWindow: cm.contextWindow,
    }))
  )

  const getModelById = (id: string): Model | undefined => {
    return models.value.find((m) => m.id === id)
  }

  return { models, getModelById }
}
