import { inject, provide, type InjectionKey } from 'vue'

export interface ChatPaginationHost {
  loadMoreSessions: () => Promise<void>
  loadOlderMessages: (conversationId: string) => Promise<boolean>
}

export const chatPaginationKey: InjectionKey<ChatPaginationHost> = Symbol('chat-pagination')

export function provideChatPagination(host: ChatPaginationHost): void {
  provide(chatPaginationKey, host)
}

export function injectChatPagination(): ChatPaginationHost | undefined {
  return inject(chatPaginationKey, undefined)
}
