import { computed } from 'vue'
import { storeToRefs } from 'pinia'
import { useProviderStore } from '@/features/provider/stores/providerStore'
import { useOfficialChannelStore } from '@/features/provider/stores/officialChannelStore'
import type { OfficialChannel, Provider } from '@/features/provider/types'

// One entry of the user's channel order: one of their own providers or an official channel.
export type ChannelEntry =
  | { id: string; provider: Provider; official?: undefined }
  | { id: string; provider?: undefined; official: OfficialChannel }

// The order routing uses: an official channel goes before the first own provider
// placed below it, so an own provider on the same position stays ahead; without a
// saved position it goes after every own provider. `providers` is in position order.
export const orderChannels = (
  providers: Provider[],
  officials: OfficialChannel[]
): ChannelEntry[] =>
  [
    ...providers.map((p) => ({ entry: { id: p.id, provider: p }, at: p.position, own: 0 })),
    ...officials.map((ch) => ({
      entry: { id: ch.id, official: ch },
      at: ch.position ?? Infinity,
      own: 1,
    })),
  ]
    .sort((a, b) => a.at - b.at || a.own - b.own)
    .map((x) => x.entry)

export function useChannelOrder() {
  const providerStore = useProviderStore()
  const officialStore = useOfficialChannelStore()
  const { providers } = storeToRefs(providerStore)
  const { channels } = storeToRefs(officialStore)

  const entries = computed(() => orderChannels(providers.value, channels.value))

  // Move `fromId` to where `toId` is now. The saved list holds every channel, the
  // disabled providers included, which keep their place among the others.
  const moveChannel = (fromId: string, toId: string) => {
    const ids = entries.value.map((e) => e.id)
    const from = ids.indexOf(fromId)
    const to = ids.indexOf(toId)
    if (from === -1 || to === -1 || from === to) return
    ids.splice(to, 0, ...ids.splice(from, 1))
    officialStore.applyOrder(ids)
    providerStore.saveOrder(ids)
  }

  return { entries, moveChannel }
}
