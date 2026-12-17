// Channel-side helpers for ModelDetailPage: reading a channel's remote model list for
// new-model channel bindings, and probing bound channels for context_window / max_output.
import { computed, reactive, ref, type Ref } from 'vue'
import {
  bindingKey,
  fetchProviderModels,
  remoteModelsError,
  type CatalogModel,
  type Provider,
} from '@/features/provider'
import { hostName } from '@/features/settings/channels/channelRules'
import type { Named } from '@/features/settings/channels/modelMatch'
import {
  freeIds,
  suggestedId,
  tokensInputValue,
  tokensLabel,
} from '@/features/settings/models/modelRules'
import type { ChannelList } from './ChannelIdSheet.vue'

export function useModelChannelTools(options: {
  creating: Ref<boolean>
  model: Ref<CatalogModel | undefined>
  providers: Ref<Provider[]>
  owned: Ref<Provider[]>
  picks: Ref<Record<string, string | null>>
  target: Ref<Named>
  applyProbedLimits: (windowText: string, maxOutput?: number) => void
}) {
  const listed = reactive<Record<string, ChannelList>>({})
  const readList = async (p: Provider, again = false) => {
    if ((p.id in listed && !again) || !hostName(p.baseUrl)) return
    const list: ChannelList = { ids: [], loading: true, error: null }
    listed[p.id] = list
    try {
      list.ids = (await fetchProviderModels({ providerId: p.id, channelId: p.channelId })).map(
        (m) => m.id
      )
    } catch (err) {
      list.error = remoteModelsError(err)
    } finally {
      list.loading = false
    }
  }

  const pickedChannels = computed(() =>
    options.creating.value ? options.owned.value.filter((p) => p.id in options.picks.value) : []
  )
  const free = (p: Provider) => freeIds(p, listed[p.id]?.ids ?? [])
  const apiIdOf = (p: Provider) =>
    (options.picks.value[p.id] ?? suggestedId(free(p), options.target.value)).trim()
  const togglePick = (p: Provider) => {
    if (p.id in options.picks.value) delete options.picks.value[p.id]
    else {
      options.picks.value[p.id] = null
      void readList(p)
    }
  }
  const setPick = (providerId: string, apiId: string) => {
    options.picks.value[providerId] = apiId
  }

  const probeableChannels = computed(() => {
    if (options.creating.value) {
      return pickedChannels.value
        .filter((p) => hostName(p.baseUrl))
        .map((p) => ({ provider: p, apiId: apiIdOf(p) }))
    }
    const current = options.model.value
    if (!current) return []
    const out: { provider: Provider; apiId: string }[] = []
    for (const p of options.providers.value) {
      if (!hostName(p.baseUrl)) continue
      const b = p.bindings.find((x) => x.modelId === current.id)
      if (b) out.push({ provider: p, apiId: bindingKey(b) })
    }
    return out
  })

  const probingLimits = ref(false)
  const probeStatus = ref('')
  const probeFromChannels = async () => {
    if (probingLimits.value || !probeableChannels.value.length) return
    probingLimits.value = true
    probeStatus.value = ''
    try {
      for (const { provider, apiId } of probeableChannels.value) {
        try {
          const list = await fetchProviderModels({
            providerId: provider.id,
            channelId: provider.channelId,
          })
          const match =
            list.find((m) => m.id === apiId) ??
            list.find((m) => m.id.toLowerCase() === apiId.toLowerCase())
          if (match?.contextWindow) {
            options.applyProbedLimits(
              tokensInputValue(match.contextWindow),
              match.maxOutput || undefined
            )
            probeStatus.value = `已从「${provider.name}」填入 ${tokensLabel(match.contextWindow)}，点击保存生效。`
            return
          }
        } catch {
          // Try the next bound channel.
        }
      }
      probeStatus.value = '已绑定渠道未返回上下文窗口信息，可手动填写。'
    } finally {
      probingLimits.value = false
    }
  }

  return {
    listed,
    readList,
    pickedChannels,
    apiIdOf,
    togglePick,
    setPick,
    probeableChannels,
    probingLimits,
    probeStatus,
    probeFromChannels,
  }
}
