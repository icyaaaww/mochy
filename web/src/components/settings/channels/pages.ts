import { useOfficialChannelStore, useProviderStore } from '@/features/provider'
import type { PageResolver } from '../pages'
import ChannelsPage from './ChannelsPage.vue'
import ChannelPresetPicker from './ChannelPresetPicker.vue'
import ChannelNewPage from './ChannelNewPage.vue'
import ChannelDetailPage from './ChannelDetailPage.vue'
import ChannelModelsPage from './ChannelModelsPage.vue'

/**
 * 渠道's pages: the list; 添加渠道, first which channel (new), then its form (new/<known
 * channel's id>, or new/custom for any other service); a channel (its id, own or
 * official); and the channel's 选择模型 (id/models).
 */
export function useChannelPages(): PageResolver {
  const providers = useProviderStore()
  const officials = useOfficialChannelStore()
  const nameOf = (id: string) =>
    providers.providers.find((p) => p.id === id)?.name ??
    officials.channels.find((c) => c.id === id)?.name ??
    '渠道'

  return ([id, sub]) => {
    if (!id)
      return {
        key: 'channels',
        title: '渠道',
        depth: 1,
        component: ChannelsPage,
        add: { label: '添加渠道', to: ['new'] },
      }
    if (id === 'new' && !sub)
      return {
        key: 'channels/new',
        title: '添加渠道',
        depth: 2,
        backLabel: '渠道',
        component: ChannelPresetPicker,
      }
    if (id === 'new')
      return {
        key: `channels/new/${sub}`,
        title: sub === 'custom' ? '其他服务' : '添加渠道',
        depth: 3,
        backLabel: '添加渠道',
        component: ChannelNewPage,
        props: sub === 'custom' ? {} : { presetId: sub },
      }
    if (sub === 'models')
      return {
        key: `channels/${id}/models`,
        title: '选择模型',
        depth: 3,
        backLabel: nameOf(id),
        component: ChannelModelsPage,
        props: { id },
      }
    return {
      key: `channels/${id}`,
      title: nameOf(id),
      depth: 2,
      backLabel: '渠道',
      component: ChannelDetailPage,
      props: { id },
    }
  }
}
