import { defineStore } from 'pinia'
import { ref } from 'vue'

// A preview ID cannot become active again. Chat results and manual
// revocations must invalidate the same cards and in-flight lists.
export const usePreviewRevocations = defineStore('previewRevocations', () => {
  const revokedPreviewIds = ref<Record<string, boolean>>({})
  function markInactive(id: string) {
    revokedPreviewIds.value[id] = true
  }
  return { revokedPreviewIds, markInactive }
})
