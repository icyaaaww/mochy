import { ref } from 'vue'
import { defineStore } from 'pinia'
import { fetchCapabilities } from '@/shared/api/capabilitiesApi'

export const useCapabilitiesStore = defineStore('capabilities', () => {
  // Default hidden before load so desktop never flashes unavailable nav entries on boot.
  const cloudSpace = ref(false)
  const sandboxes = ref<string[]>([])
  const loaded = ref(false)

  let version = 0
  let inflight: Promise<void> | null = null

  const load = async (force = false): Promise<void> => {
    if (loaded.value && !force) return
    if (inflight && !force) return inflight
    const current = ++version
    const task = (async () => {
      try {
        const caps = await fetchCapabilities()
        if (current !== version) return
        cloudSpace.value = caps.cloudSpace
        sandboxes.value = caps.sandboxes
        loaded.value = true
      } catch {
        // Keep hidden defaults so transient boot failures never throw or flash
        // unavailable destinations; loaded stays false so a later load() retries.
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
    loaded,
    load,
  }
})
