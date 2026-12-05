import { onScopeDispose, ref } from 'vue'
import { defineStore } from 'pinia'
import { fetchCapabilities } from '@/shared/api/capabilitiesApi'
import { getRuntimeApiOrigin, onRuntimeApiOriginChange } from '@/shared/api/base'

// What each API origin answered last, so a reload draws the navigation it ends
// up with from the first frame instead of growing tabs a round trip later.
const LAST_KNOWN_PREFIX = 'eino_flow_ui:v1:capabilities:'
interface LastKnown {
  cloudSpace: boolean
  sandboxes: string[]
}
const lastKnownKey = (origin: string) => `${LAST_KNOWN_PREFIX}${origin}`

const readLastKnown = (origin: string): LastKnown | null => {
  try {
    const value = JSON.parse(localStorage.getItem(lastKnownKey(origin)) ?? 'null')
    return typeof value?.cloudSpace === 'boolean' &&
      Array.isArray(value.sandboxes) &&
      value.sandboxes.every((s: unknown) => typeof s === 'string')
      ? value
      : null
  } catch {
    return null
  }
}

const writeLastKnown = (origin: string, value: LastKnown) => {
  try {
    localStorage.setItem(lastKnownKey(origin), JSON.stringify(value))
  } catch {
    // Without it the next reload starts hidden, as on a first visit.
  }
}

export const useCapabilitiesStore = defineStore('capabilities', () => {
  // Hidden until this origin has answered once, so desktop never flashes
  // unavailable nav entries on its first boot.
  const lastKnown = readLastKnown(getRuntimeApiOrigin())
  const cloudSpace = ref(lastKnown?.cloudSpace ?? false)
  const sandboxes = ref<string[]>(lastKnown?.sandboxes ?? [])
  // Read where it is asked for, after load(): no navigation hangs on it.
  const memory = ref(false)
  const loaded = ref(false)

  let version = 0
  let inflight: Promise<void> | null = null

  const applyOrigin = (origin: string) => {
    version++
    inflight = null
    const cached = readLastKnown(origin)
    cloudSpace.value = cached?.cloudSpace ?? false
    sandboxes.value = cached?.sandboxes ?? []
    memory.value = false
    loaded.value = false
  }
  const stopOrigin = onRuntimeApiOriginChange(applyOrigin)
  onScopeDispose(stopOrigin, true)

  const load = async (force = false): Promise<void> => {
    if (loaded.value && !force) return
    if (inflight && !force) return inflight
    const origin = getRuntimeApiOrigin()
    const current = ++version
    const task = (async () => {
      try {
        const caps = await fetchCapabilities()
        if (current !== version || getRuntimeApiOrigin() !== origin) return
        cloudSpace.value = caps.cloudSpace
        sandboxes.value = caps.sandboxes
        memory.value = caps.memory
        loaded.value = true
        writeLastKnown(origin, { cloudSpace: caps.cloudSpace, sandboxes: caps.sandboxes })
      } catch {
        // Keep what is shown so transient boot failures never throw or flash
        // destinations; loaded stays false so a later load() retries.
      } finally {
        if (current === version) inflight = null
      }
    })()
    inflight = task
    return task
  }

  return {
    cloudSpace,
    sandboxes,
    memory,
    loaded,
    load,
  }
})
