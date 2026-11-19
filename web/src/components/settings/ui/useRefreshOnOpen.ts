import { onMounted } from 'vue'
import { useOfficialChannelStore } from '@/features/provider'
import { useMachineStore } from '@/features/machines'

/**
 * An official channel's balance and a computer's state change by the minute: a settings
 * page that shows them reads them again when it opens.
 */
export function useRefreshOnOpen() {
  const officials = useOfficialChannelStore()
  const machines = useMachineStore()
  onMounted(() => {
    void officials.loadFromApi()
    void machines.load()
  })
}
