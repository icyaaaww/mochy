import type { PageResolver } from '../pages'
import FeaturesPage from './FeaturesPage.vue'
import FeaturesRoutingPage from './FeaturesRoutingPage.vue'

/** Features's pages: the overview; 渠道切换与路由策略 (routing). */
export function useFeaturePages(): PageResolver {
  return ([sub]) => {
    if (sub === 'routing') {
      return {
        key: 'features/routing',
        title: '渠道切换与路由策略',
        depth: 2,
        backLabel: '功能',
        component: FeaturesRoutingPage,
      }
    }
    return {
      key: 'features',
      title: '功能',
      depth: 1,
      component: FeaturesPage,
    }
  }
}
