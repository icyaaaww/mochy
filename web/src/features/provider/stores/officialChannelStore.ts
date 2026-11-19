import { ref } from 'vue'
import { defineStore } from 'pinia'
import { fetchOfficialChannels } from '@/features/provider/api/providerApi'
import type { OfficialChannel } from '@/features/provider/types'

// The deployment's channels and this user's balance and position on each; empty
// where the deployment configures none. Their order is saved by the provider store.
export const useOfficialChannelStore = defineStore('officialChannel', () => {
  const channels = ref<OfficialChannel[]>([])
  // A load has finished, with or without channels: until then an id may still be one.
  const loaded = ref(false)

  const loadFromApi = async () => {
    try {
      channels.value = await fetchOfficialChannels()
    } catch (err) {
      console.warn('Failed to load official channels:', err)
    } finally {
      loaded.value = true
    }
  }

  // Mirror a saved order, as the server stores it: each channel's index in `ids`.
  const applyOrder = (ids: string[]) => {
    for (const ch of channels.value) {
      const idx = ids.indexOf(ch.id)
      ch.position = idx === -1 ? null : idx
    }
  }

  return { channels, loaded, loadFromApi, applyOrder }
})
