import { computed } from 'vue'
import { useChannelOrder, useModelCatalogStore } from '@/features/provider'
import { useMachineStore } from '@/features/machines'
import type { ModelWorld } from './modelRules'

/**
 * What the model rules read, from the stores as they stand: the channels in the order
 * tried, the model list, the computers. Nothing is fetched here: the app loads the
 * stores, and a settings page that shows balances or computers reads them again itself.
 */
export function useModelWorld() {
  const catalog = useModelCatalogStore()
  const machines = useMachineStore()
  const { entries } = useChannelOrder()
  return computed<ModelWorld>(() => ({
    entries: entries.value,
    catalog: catalog.models,
    machines: machines.machines,
    machinesLoaded: machines.loaded,
  }))
}
