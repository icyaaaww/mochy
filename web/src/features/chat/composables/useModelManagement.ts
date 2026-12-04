import { computed } from 'vue'
import { useModelCatalogStore } from '@/features/provider/stores/modelCatalogStore'
import type { ImageCapabilities, ModelModalities } from '@/shared/models/imageCapabilities'

export interface Model {
  id: string
  catalogId?: string
  name: string
  description: string
  /** Context window in tokens, unset when unknown. */
  contextWindow?: number
  /** Effective proactive compaction threshold in tokens (0 = off / passive only). */
  effectiveCompactionThreshold?: number
  modalities?: ModelModalities | null
  supportsTools?: boolean
  officialImageCapabilities?: ImageCapabilities | null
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
      ...(cm.effectiveCompactionThreshold !== undefined
        ? { effectiveCompactionThreshold: cm.effectiveCompactionThreshold }
        : {}),
      ...(cm.modalities !== undefined ? { modalities: cm.modalities } : {}),
      ...(cm.supportsTools !== undefined ? { supportsTools: cm.supportsTools } : {}),
      ...(cm.officialImageCapabilities !== undefined
        ? { officialImageCapabilities: cm.officialImageCapabilities }
        : {}),
    }))
  )

  const getModelById: (id: string) => Model | undefined = catalogStore.getModelById

  const resolveModelKey = catalogStore.resolveModelKey

  return { models, getModelById, resolveModelKey }
}
