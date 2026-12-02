import { onMounted } from 'vue'
import { useOfficialChannelStore } from '@/features/provider'
import { useMachineStore } from '@/features/machines'

/**
 * An official channel's balance and a computer's state change by the minute: whatever
 * shows them reads them again when it opens.
 */
export function refreshBalancesAndComputers() {
  void useOfficialChannelStore().loadFromApi()
  void useMachineStore().load()
}

/** A settings page that shows balances or computers reads them again when it opens. */
export function useRefreshOnOpen() {
  onMounted(refreshBalancesAndComputers)
}
