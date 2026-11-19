import { inject, provide, type InjectionKey } from 'vue'
import type { ChatActions } from '@/features/experience/actions'

export type { ChatActions }

// The chat shell's one set of user actions. Components take these instead of
// calling the composables behind them, so a click and its replay run the same
// handler.
export const chatActionsKey: InjectionKey<ChatActions> = Symbol('chat-actions')

export function provideChatActions(actions: ChatActions) {
  provide(chatActionsKey, actions)
}

export function injectChatActions(): ChatActions | undefined {
  return inject(chatActionsKey, undefined)
}
