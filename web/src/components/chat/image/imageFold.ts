import { computed, inject, provide, type ComputedRef, type InjectionKey } from 'vue'
import { latestTurnIds, type TurnRow } from '@/features/chat/utils/turns'

/** A message's images get a fold control once there are more than this many. */
export const FOLD_AFTER = 3

interface LatestTurn {
  ids: ReadonlySet<string>
  /** The turn began while the conversation was open: a reader saw the boundary move. */
  live: boolean
}

/** Where a message's images stand among the turns. */
export interface MessageTurn {
  /** They belong to an earlier turn, so they open folded. */
  older: ComputedRef<boolean>
  /** The latest turn began while the conversation was open, not with its history. */
  live: ComputedRef<boolean>
}

const latestTurnKey: InjectionKey<ComputedRef<LatestTurn>> = Symbol('imageLatestTurn')
const messageTurnKey: InjectionKey<MessageTurn> = Symbol('imageMessageTurn')

/**
 * The chat card names the messages of the latest turn, from the rows it shows. A new
 * turn moves this boundary, so the images of every earlier turn open folded. `isLive`
 * says whether a row arrived after the conversation opened.
 */
export function provideLatestTurn<T extends TurnRow>(
  messages: () => readonly T[],
  isLive: (message: T) => boolean
) {
  provide(
    latestTurnKey,
    computed(() => {
      const rows = messages()
      const ids = latestTurnIds(rows)
      const first = rows.find((row) => ids.has(row.id))
      return { ids, live: !!first && isLive(first) }
    })
  )
}

/** A message row tells its images where they stand among the turns. */
export function provideMessageTurn(messageId: () => string) {
  const latest = inject(latestTurnKey, null)
  provide(messageTurnKey, {
    older: computed(() => latest !== null && !latest.value.ids.has(messageId())),
    live: computed(() => latest?.value.live ?? false),
  })
}

/** Where these images stand among the turns; null outside a chat card (open, static). */
export function injectMessageTurn(): MessageTurn | null {
  return inject(messageTurnKey, null)
}
