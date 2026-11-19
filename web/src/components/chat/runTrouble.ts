import type { InjectionKey } from 'vue'
import type { Message } from '@/features/chat/types'
import type { RouteHop } from '@/features/provider/types'

export type RunTroubleAction = 'switch-now' | 'continue' | 'switch-continue' | 'open-channels'

/** What a reply's trouble line asks of the page: an action, or a channel to go to. */
export interface RunTroubleHost {
  /** For the message's trouble. channel: the provider the user picked; none means the next one. */
  act: (action: RunTroubleAction, message: Message, channel?: string) => void
  /** Whether the message's trouble belongs to the run the page can act on now. */
  actionable: (message: Message) => boolean
  /** The channels the reply's model can go to, in order. */
  channels: (message: Message) => Promise<RouteHop[]>
}

export const RUN_TROUBLE: InjectionKey<RunTroubleHost> = Symbol('run-trouble')
