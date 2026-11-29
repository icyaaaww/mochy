import type { AguiEvent, Profile2Event, WireEvent } from '@/shared/types'
import { upcast } from '@/shared/api/sse/mochyProfile'

/**
 * profile2 feeds stream callbacks the events a server before profile 3
 * writes, as the stream's reader hands them on: each in its AG-UI 1.0 form.
 */
export const profile2 =
  (callbacks: { onEvent?: (event: AguiEvent, id?: string) => void }) =>
  (event: WireEvent, id?: string) =>
    callbacks.onEvent?.(upcast(event as Profile2Event), id)
