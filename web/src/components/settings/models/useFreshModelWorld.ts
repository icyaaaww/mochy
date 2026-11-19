import { useModelWorld } from '@/features/settings/models/useModelWorld'
import { useRefreshOnOpen } from '../ui/useRefreshOnOpen'

/** The model world for a settings page, its balances and computers read again on open. */
export function useFreshModelWorld() {
  useRefreshOnOpen()
  return useModelWorld()
}
