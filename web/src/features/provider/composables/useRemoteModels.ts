import { computed, ref, onScopeDispose } from 'vue'
import { ChannelReadError, listedModels } from '../api/fetchProviderModels'
import { probeChannel } from '../api/providerApi'
import { normalizeApiError } from '@/shared/api/errors'
import type { ChannelModel, ProbeError, ProbeResult, ProbeTarget } from '../types'

const probeErrorText: Record<ProbeError['kind'], string> = {
  auth: '渠道拒绝了 Key，请检查或更换 Key',
  network: '连不上渠道的服务器',
  region: '渠道不接受来自服务器所在地区的请求',
  quota: 'Key 有效，但余额不足',
  http: '渠道返回了错误',
}

/** What a failed read of a channel's model list says to the user. */
export function remoteModelsError(error: unknown): string {
  if (error instanceof ChannelReadError) {
    const { kind, status } = error.probe
    return kind === 'http' && status
      ? `${probeErrorText.http}（HTTP ${status}）`
      : probeErrorText[kind]
  }
  const normalized = normalizeApiError(error)
  switch (normalized.kind) {
    case 'network':
      return '网络连接失败，请稍后再试'
    case 'timeout':
      return '请求超时，请稍后再试'
    case 'forbidden':
      return '没有访问权限'
    default:
      return normalized.message || '获取模型列表失败'
  }
}

/**
 * A channel's model list, read through the server. The whole read is kept too: the key's
 * check and the balance come with it.
 */
export function useRemoteModels() {
  const result = ref<ProbeResult | null>(null)
  const remoteModels = ref<ChannelModel[]>([])
  const isLoading = ref(false)
  const error = ref<string | null>(null)
  // The request itself failed: nothing is known of the channel.
  const failed = ref(false)
  let controller: AbortController | null = null

  const abort = () => {
    if (controller) {
      controller.abort()
      controller = null
    }
  }

  const fetchModels = async (target: ProbeTarget) => {
    abort()
    isLoading.value = true
    error.value = null
    failed.value = false
    result.value = null
    remoteModels.value = []

    const own = (controller = new AbortController())
    try {
      const r = await probeChannel(target, own.signal)
      if (own.signal.aborted) return
      result.value = r
      remoteModels.value = listedModels(r)
    } catch (err) {
      if (own.signal.aborted) return
      failed.value = !(err instanceof ChannelReadError)
      error.value = remoteModelsError(err)
    } finally {
      if (controller === own) {
        isLoading.value = false
        controller = null
      }
    }
  }

  const clear = () => {
    abort()
    result.value = null
    remoteModels.value = []
    isLoading.value = false
    error.value = null
    failed.value = false
  }

  onScopeDispose(abort)

  return {
    result,
    remoteModels,
    isLoading,
    error,
    failed,
    fetchModels,
    clear,
    loaded: computed(() => !!result.value || !!error.value),
  }
}
