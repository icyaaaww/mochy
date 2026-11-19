import { useModelCatalogStore } from '@/features/provider'
import type { PageResolver } from '../pages'
import ModelsPage from './ModelsPage.vue'
import ModelDetailPage from './ModelDetailPage.vue'

/** 模型's pages: the list; 添加模型 (new); a model (its id). */
export function useModelPages(): PageResolver {
  const catalog = useModelCatalogStore()
  return ([id]) => {
    if (!id)
      return {
        key: 'models',
        title: '模型',
        depth: 1,
        component: ModelsPage,
        add: { label: '添加模型', to: ['new'] },
      }
    if (id === 'new')
      return {
        key: 'models/new',
        title: '添加模型',
        depth: 2,
        backLabel: '模型',
        component: ModelDetailPage,
      }
    return {
      key: `models/${id}`,
      title: catalog.getModelById(id)?.name ?? id,
      depth: 2,
      backLabel: '模型',
      component: ModelDetailPage,
      props: { id },
    }
  }
}
