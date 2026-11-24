import { computed } from 'vue'
import { useModelCatalogStore } from '@/features/provider/stores/modelCatalogStore'

export interface Model {
  id: string
  catalogId?: string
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
      ...(cm.catalogId ? { catalogId: cm.catalogId } : {}),
      name: cm.name,
      description: cm.description,
      contextWindow: cm.contextWindow,
    }))
  )

  const getModelById: (id: string) => Model | undefined = catalogStore.getModelById

  const resolveModelKey = catalogStore.resolveModelKey

  return { models, getModelById, resolveModelKey }
}
