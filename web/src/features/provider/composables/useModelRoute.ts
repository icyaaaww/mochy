import { computed, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { fetchModelRoute } from '@/features/provider/api/modelApi'
import { routeHopReasonLabel, type RouteHop } from '@/features/provider/types'
import { getClientExecutorContext } from '@/shared/services/clientExecutor'

/** Where the next request goes: the channel it will use, and the ones it will skip first. */
export interface NextRoute {
  /** Undefined when no channel can carry it now. */
  via?: RouteHop
  skipped: RouteHop[]
}

/** The server's own channel, used when a model has none the user configured. */
const defaultChannel: RouteHop = {
  providerId: '',
  providerName: '默认渠道',
  executionMode: 'server',
  available: true,
}

/**
 * The first reachable channel carries the request; those before it are skipped. A model
 * with no channels goes to the default channel, which is only worth naming once the user
 * has channels of their own to tell it apart from.
 */
export function deriveRoute(hops: RouteHop[], ownChannels: boolean): NextRoute | null {
  if (!hops.length) return ownChannels ? { via: defaultChannel, skipped: [] } : null
  const index = hops.findIndex((hop) => hop.available)
  return index < 0 ? { skipped: hops } : { via: hops[index], skipped: hops.slice(0, index) }
}

/** "work · Claude 电脑离线或客户端过旧，Tokencheap 当前浏览器未连接" */
export const describeSkipped = (hops: RouteHop[]): string =>
  hops
    .map((h) => `${h.providerName} ${h.reason ? routeHopReasonLabel[h.reason] : '不可用'}`)
    .join('，')

/**
 * The route of the latest check for the chosen model. Checked when a draft starts, when
 * the model changes under a draft, and when the page comes back to the front (a computer
 * may have come online meanwhile).
 */
export function useModelRoute(
  model: () => string,
  hasDraft: () => boolean,
  ownChannels: () => boolean
) {
  const hops = shallowRef<RouteHop[] | null>(null)
  const route = computed(() => (hops.value ? deriveRoute(hops.value, ownChannels()) : null))
  /** A check for the current model is on its way. */
  const checking = ref(false)
  let seq = 0

  const refresh = async () => {
    const id = model()
    if (!id || !hasDraft()) return
    const current = ++seq
    checking.value = true
    try {
      const result = await fetchModelRoute(id, getClientExecutorContext())
      if (current === seq) hops.value = result
    } catch {
      if (current === seq) hops.value = null
    } finally {
      if (current === seq) checking.value = false
    }
  }

  watch(
    [model, hasDraft],
    ([id, drafting], [prevId, wasDrafting]) => {
      // Another model's channel must never show under this one.
      if (id !== prevId) {
        seq++
        hops.value = null
        checking.value = false
      }
      if (drafting && (!wasDrafting || id !== prevId)) void refresh()
    },
    { immediate: true }
  )

  const onVisible = () => {
    if (document.visibilityState === 'visible') void refresh()
  }
  window.addEventListener('focus', onVisible)
  document.addEventListener('visibilitychange', onVisible)
  onScopeDispose(() => {
    window.removeEventListener('focus', onVisible)
    document.removeEventListener('visibilitychange', onVisible)
  })

  return { route, checking }
}
