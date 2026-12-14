import { computed, ref, watch, type Ref } from 'vue'
import type { ConversationActivity } from '@/features/chat/wire'

export interface BubbleRenderState {
  units: string[]
  pending: boolean
}

export function useRenderedActivity(options: {
  conversationId: Ref<string | null | undefined>
  sessionId: Ref<string | undefined>
  activity: Ref<ConversationActivity | undefined>
  arrivedBottom: Ref<boolean>
  generating: Ref<boolean>
  hydrating: Ref<boolean>
  renderKeys: Ref<string[]>
  // A virtualized list mounts only some rows. Only a mounted row can still be
  // rendering; only rows that arrived after load are new to the reader.
  mountedKeys: Ref<string[]>
  liveKeys: Ref<string[]>
  displayPreference: Ref<unknown>
}) {
  const { mountedKeys, liveKeys } = options
  const rendered = ref<Record<string, BubbleRenderState>>({})
  const count = ref(0)
  const completed = ref(false)
  const seen = new Set<string>()
  let awayRun: string | undefined
  let rebase = true
  const units = computed(() =>
    liveKeys.value.flatMap((key) =>
      (rendered.value[key]?.units ?? []).map((unit) => `${key}:${unit}`)
    )
  )
  const pending = computed(() =>
    mountedKeys.value.some((key) => !rendered.value[key] || rendered.value[key]?.pending)
  )
  const update = (key: string | undefined, state: BubbleRenderState) => {
    if (key) rendered.value[key] = state
  }
  const baseline = () => {
    seen.clear()
    units.value.forEach((key) => seen.add(key))
  }
  watch(
    [options.conversationId, options.sessionId],
    () => {
      count.value = 0
      completed.value = false
      awayRun = undefined
      rebase = true
      seen.clear()
    },
    { flush: 'sync' }
  )
  watch(
    options.renderKeys,
    (keys) => {
      const keep = new Set(keys)
      for (const key of Object.keys(rendered.value)) if (!keep.has(key)) delete rendered.value[key]
    },
    { flush: 'post' }
  )
  watch(
    options.displayPreference,
    () => {
      rebase = true
    },
    { flush: 'sync' }
  )
  watch(
    [units, options.arrivedBottom, options.generating, options.hydrating, options.activity],
    () => {
      if (options.hydrating.value || rebase || options.arrivedBottom.value) {
        baseline()
        if (!options.hydrating.value) rebase = false
        if (options.arrivedBottom.value) {
          count.value = 0
          completed.value = false
          awayRun = undefined
        }
        return
      }
      const activity = options.activity.value
      const active = activity?.active_run?.run_id
      if (options.generating.value) {
        if (active && active !== awayRun) {
          awayRun = active
          completed.value = false
        }
        awayRun ??= active ?? 'local'
        for (const key of units.value)
          if (!seen.has(key)) {
            seen.add(key)
            count.value++
          }
      }
      if (awayRun && !options.generating.value && activity?.latest_run) {
        const run = activity.latest_run
        if (awayRun === 'local' || awayRun === run.run_id) {
          completed.value = run.status === 'succeeded'
          if (!completed.value) count.value = 0
        }
      }
    },
    { flush: 'post' }
  )

  // A mounted row still typing out or settling its layout.
  const stillRendering = (key: string) => !!rendered.value[key]?.pending
  return { count, completed, update, pending, stillRendering }
}
